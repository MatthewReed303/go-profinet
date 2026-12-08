// SPDX-License-Identifier: MIT

// Command otfnode is go-profinet's side of the interoperability tests: it
// runs in a Linux container on the same network as a reference stack of
// otfabric/profinet-interop and acts as IO-Controller, IO-Device or DCP
// tool on a real interface (AF_PACKET), printing JSON. The interop tests
// (build tag interop) build it and start it.
//
//	otfnode controller -i eth0 -station NAME -model FILE [flags]
//	otfnode device     -i eth0 -station NAME [-model FILE] [-gsdml-out FILE]
//	otfnode dcp        -i eth0 identify|get|set-name|set-ip|signal|reset ...
//	otfnode lldp       -i eth0 -wait 12s
//	otfnode mrp        -role manager|client [-ports ringA,ringB]
//
// A model FILE is a model.Device in JSON or a GSDML file.
package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/controller"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/device"
	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/gsdml"
	"github.com/otfabric/go-profinet/internal/hook"
	"github.com/otfabric/go-profinet/l2"
	"github.com/otfabric/go-profinet/l2/osport"
	"github.com/otfabric/go-profinet/lldp"
	"github.com/otfabric/go-profinet/model"
	"github.com/otfabric/go-profinet/pcap"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
)

func main() {
	if len(os.Args) < 2 {
		fail(errors.New("usage: otfnode controller|device|dcp|lldp|mrp [flags]"))
	}
	var err error
	switch os.Args[1] {
	case "controller":
		err = runController(os.Args[2:])
	case "device":
		err = runDevice(os.Args[2:])
	case "dcp":
		err = runDCP(os.Args[2:])
	case "lldp":
		err = runLLDP(os.Args[2:])
	case "mrp":
		err = runMRP(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	emit(map[string]any{"event": "error", "error": err.Error()})
	os.Exit(1)
}

var outMu sync.Mutex

func emit(v any) {
	outMu.Lock()
	defer outMu.Unlock()
	b, _ := json.Marshal(v)
	_, _ = os.Stdout.Write(append(b, '\n'))
}

// tappedPort records every frame sent and received into a pcap file.
type tappedPort struct {
	l2.Port
	w *pcap.Writer
}

func (p *tappedPort) ReadFrame(ctx context.Context, b []byte) (int, error) {
	n, err := p.Port.ReadFrame(ctx, b)
	if err == nil {
		_ = p.w.WriteFrame(time.Now(), b[:n])
	}
	return n, err
}

func (p *tappedPort) WriteFrame(ctx context.Context, b []byte) error {
	err := p.Port.WriteFrame(ctx, b)
	if err == nil {
		_ = p.w.WriteFrame(time.Now(), ethernet.Pad(append([]byte(nil), b...), 0))
	}
	return err
}

func openPort(iface, pcapFile string) (*l2.Mux, func(), error) {
	p, err := osport.Open(iface, osport.Options{})
	if err != nil {
		return nil, nil, err
	}
	port := p
	var f *os.File
	if pcapFile != "" {
		if f, err = os.Create(filepath.Clean(pcapFile)); err != nil {
			_ = p.Close()
			return nil, nil, err
		}
		w, err := pcap.NewWriter(f)
		if err != nil {
			_ = p.Close()
			return nil, nil, err
		}
		port = &tappedPort{Port: p, w: w}
	}
	mux := l2.NewMux(port)
	return mux, func() {
		_ = mux.Close()
		_ = p.Close()
		if f != nil {
			_ = f.Close()
		}
	}, nil
}

func loadModel(path, dap string) (*model.Device, error) {
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(strings.ToLower(path), ".xml") {
		doc, err := gsdml.ParseBytes(b)
		if err != nil {
			return nil, err
		}
		return gsdml.ToModel(doc, dap)
	}
	var m model.Device
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, m.Validate()
}

// ifaceSuite returns the first IPv4 suite of the interface.
func ifaceSuite(name string) dcp.IPSuite {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return dcp.IPSuite{}
	}
	addrs, _ := ifi.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			ip, _ := netip.AddrFromSlice(n.IP.To4())
			mask, _ := netip.AddrFromSlice(net.IP(n.Mask).To4())
			return dcp.IPSuite{Addr: ip, Mask: mask, Gateway: netip.IPv4Unspecified()}
		}
	}
	return dcp.IPSuite{}
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// parseAddr parses slot:subslot[:index[:hex]].
func parseAddr(s string, parts int) (slot, subslot uint16, index pnio.Index, data []byte, err error) {
	f := strings.Split(s, ":")
	if len(f) < parts {
		return 0, 0, 0, nil, fmt.Errorf("%q: want %d fields", s, parts)
	}
	num := func(x string) (uint16, error) {
		v, err := strconv.ParseUint(x, 0, 16)
		return uint16(v), err
	}
	if slot, err = num(f[0]); err != nil {
		return
	}
	if subslot, err = num(f[1]); err != nil {
		return
	}
	if len(f) > 2 {
		var v uint16
		if v, err = num(f[2]); err != nil {
			return
		}
		index = pnio.Index(v)
	}
	if len(f) > 3 {
		data, err = hex.DecodeString(f[3])
	}
	return
}

// splitAPI splits the API off a record address "API@slot:subslot:index":
// without "@" the API is 0.
func splitAPI(s string) (uint32, string, error) {
	a, rest, ok := strings.Cut(s, "@")
	if !ok {
		return 0, s, nil
	}
	v, err := strconv.ParseUint(a, 0, 32)
	if err != nil {
		return 0, "", fmt.Errorf("%q: API: %w", s, err)
	}
	return uint32(v), rest, nil
}

// parseRecord parses "[API@]slot:subslot:index[:hex]".
func parseRecord(s string, parts int) (controller.Record, []byte, error) {
	api, rest, err := splitAPI(s)
	if err != nil {
		return controller.Record{}, nil, err
	}
	slot, sub, idx, data, err := parseAddr(rest, parts)
	return controller.Record{API: api, Slot: slot, Subslot: sub, Index: idx}, data, err
}

// recordResult is the report entry of a record operation; it names the
// API when it is not 0.
func recordResult(op string, rec controller.Record) map[string]any {
	r := map[string]any{"slot": rec.Slot, "subslot": rec.Subslot, "index": uint16(rec.Index)}
	if op != "" {
		r["op"] = op
	}
	if rec.API != 0 {
		r["api"] = rec.API
	}
	return r
}

func runController(args []string) error {
	fs := flag.NewFlagSet("controller", flag.ExitOnError)
	iface := fs.String("i", "eth0", "interface")
	station := fs.String("station", "", "station name of the device")
	modelFile := fs.String("model", "", "expected configuration (model JSON or GSDML)")
	dap := fs.String("dap", "", "GSDML device access point ID")
	advanced := fs.Bool("advanced", false, "advanced startup with RTClass 2")
	rr := uint16Flag(fs, "rr", 8, "reduction ratio (send clock 1 ms)")
	// 32 cycles (256 ms at 8 ms) rather than the library's 10: the peers
	// run their watchdogs on a general-purpose OS in a container on a
	// shared CI runner, and p-net runs its watchdog on the thread that
	// also serves RPC, so a long stall there fires its overdue watchdog
	// ticks before it reads the frames that arrived meanwhile (it aborted
	// an AR with "consumer DHT expired" once in a hundred CI runs, in the
	// middle of a WriteMultiple). The tests check interoperability, not
	// real-time behaviour.
	dhf := uint16Flag(fs, "dhf", 32, "data hold factor")
	dur := fs.Duration("duration", 3*time.Second, "how long to run the AR")
	timeout := fs.Duration("timeout", 30*time.Second, "how long to wait for Running")
	reconnectMin := fs.Duration("reconnect-min", 0, "shortest wait between connection attempts (0: the library's default)")
	slots := fs.String("slots", "", "comma-separated slots to expect besides the DAP (shared device); default: all")
	im0 := fs.Bool("im0", false, "read I&M0")
	diag := fs.Bool("diag", false, "read the device diagnosis")
	alarms := fs.Int("wait-alarms", 0, "wait for this many alarms")
	pcapFile := fs.String("pcap", "", "write the frames to this pcap file")
	assignIP := fs.String("assign-ip", "", "assign this IP/prefix with DCP before connecting")
	firstOutput := fs.Duration("first-output-delay", 0, "send no output frame until this long after the ApplicationReady (the first-output campaign; 0: from the Connect)")
	var outputs, reads, writes, params, implicit, wm, reparam multi
	fs.Var(&outputs, "output", "slot:subslot:0:hex output data (repeatable)")
	fs.Var(&reads, "read", "[API@]slot:subslot:index record to read while running (repeatable)")
	fs.Var(&writes, "write", "[API@]slot:subslot:index:hex record to write while running (repeatable)")
	fs.Var(&params, "param", "slot:subslot:index:hex parameter written before PrmEnd (repeatable)")
	fs.Var(&implicit, "implicit", "[API@]slot:subslot:index record to read with ReadImplicit, outside the AR (repeatable)")
	fs.Var(&wm, "wm", "slot:subslot:index:hex record of one WriteMultiple call while running (repeatable)")
	fs.Var(&reparam, "reparam", "slot:subslot:index:hex parameter of one re-parameterization (PrmBegin ... PrmEnd) while running (repeatable)")
	_ = fs.Parse(args)
	m, err := loadModel(*modelFile, *dap)
	if err != nil {
		return fmt.Errorf("model: %w", err)
	}
	if *slots != "" {
		var nums []uint16
		for s := range strings.SplitSeq(*slots, ",") {
			n, err := strconv.ParseUint(strings.TrimSpace(s), 0, 16)
			if err != nil {
				return fmt.Errorf("slots: %w", err)
			}
			nums = append(nums, uint16(n))
		}
		m = m.WithSlots(nums...)
	}
	mux, closePort, err := openPort(*iface, *pcapFile)
	if err != nil {
		return err
	}
	defer closePort()
	ctrl, err := controller.New(controller.Config{Mux: mux, StationName: "otf-controller", ListenPacket: listenPacket(*iface)})
	if err != nil {
		return err
	}
	defer func() { _ = ctrl.Close() }()
	var alarmMu sync.Mutex
	var gotAlarms []map[string]any
	alarmCh := make(chan struct{}, 64)
	cfg := controller.DeviceConfig{
		StationName: *station, Model: m, Advanced: *advanced, ReductionRatio: *rr,
		DataHoldFactor: *dhf, WatchdogFactor: *dhf, ReconnectMin: *reconnectMin, ReconnectMax: max(2*time.Second, *reconnectMin),
		OnState: func(from, to controller.State, err error) {
			e := map[string]any{"event": "state", "from": from.String(), "to": to.String()}
			if err != nil {
				e["error"] = err.Error()
			}
			emit(e)
		},
		OnAlarm: func(a controller.AlarmEvent) {
			n := a.Notification
			e := map[string]any{"event": "alarm", "type": n.Type.String(), "slot": n.Slot, "subslot": n.Subslot, "high": n.High,
				"usi": n.USI, "data": hex.EncodeToString(n.Data), "sequence": n.Sequence()}
			emit(e)
			alarmMu.Lock()
			gotAlarms = append(gotAlarms, e)
			alarmMu.Unlock()
			alarmCh <- struct{}{}
		},
	}
	if *assignIP != "" {
		pfx, err := netip.ParsePrefix(*assignIP)
		if err != nil {
			return err
		}
		mask := net.CIDRMask(pfx.Bits(), 32)
		ma, _ := netip.AddrFromSlice(mask)
		cfg.IP = dcp.IPSuite{Addr: pfx.Addr(), Mask: ma, Gateway: netip.IPv4Unspecified()}
		cfg.AssignIP = true
	}
	for _, p := range params {
		slot, sub, idx, data, err := parseAddr(p, 4)
		if err != nil {
			return err
		}
		cfg.Parameters = append(cfg.Parameters, controller.Parameter{Slot: slot, Subslot: sub, Index: idx, Data: data})
	}
	if *firstOutput > 0 {
		hook.ControllerFirstOutputDelay(ctrl, *firstOutput)
	}
	d, err := ctrl.AddDevice(cfg)
	if err != nil {
		return err
	}
	report := map[string]any{"event": "report", "station": *station}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if err := d.WaitState(ctx, controller.StateRunning); err != nil {
		st, last := d.State()
		report["running"] = false
		report["state"] = st.String()
		if last != nil {
			report["error"] = last.Error()
		}
		emit(report)
		return nil
	}
	report["running"] = true
	report["mac"] = d.MAC().String()
	report["ip"] = d.IP().Addr.String()
	if diff := d.ModuleDiff(); diff != nil {
		report["moduleDiff"] = diff
	}
	for _, o := range outputs {
		slot, sub, _, data, err := parseAddr(o, 4)
		if err != nil {
			return err
		}
		if err := d.SetOutput(slot, sub, data, pnio.IOxSGood); err != nil {
			return err
		}
	}
	rctx, rcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer rcancel()
	if *im0 {
		v, err := d.ReadIM0(rctx)
		if err != nil {
			report["im0Error"] = err.Error()
		} else {
			report["im0"] = v
		}
	}
	if len(wm) > 0 {
		var items []controller.WriteItem
		for _, w := range wm {
			slot, sub, idx, data, err := parseAddr(w, 4)
			if err != nil {
				return err
			}
			items = append(items, controller.WriteItem{Record: controller.Record{Slot: slot, Subslot: sub, Index: idx}, Data: data})
		}
		sts, err := d.WriteMultiple(rctx, items)
		r := map[string]any{}
		if err != nil {
			r["error"] = err.Error()
		}
		var ss []string
		for _, s := range sts {
			ss = append(ss, s.String())
		}
		r["status"] = ss
		report["writeMultiple"] = r
	}
	var results []map[string]any
	if len(reparam) > 0 {
		var ps []controller.Parameter
		for _, w := range reparam {
			slot, sub, idx, data, err := parseAddr(w, 4)
			if err != nil {
				return err
			}
			ps = append(ps, controller.Parameter{Slot: slot, Subslot: sub, Index: idx, Data: data})
		}
		start := time.Now()
		r := map[string]any{"op": "reparameterize", "parameters": len(ps)}
		if err := d.Reparameterize(rctx, ps); err != nil {
			r["error"] = err.Error()
		} else {
			r["ms"] = time.Since(start).Milliseconds()
		}
		st, _ := d.State()
		r["state"] = st.String()
		results = append(results, r)
	}
	for _, w := range writes {
		rec, data, err := parseRecord(w, 4)
		if err != nil {
			return err
		}
		r := recordResult("write", rec)
		if err := d.WriteRecord(rctx, rec, data); err != nil {
			r["error"] = err.Error()
			if se, ok := errors.AsType[*pnio.StatusError](err); ok {
				r["status"] = se.Status.String()
			}
		}
		results = append(results, r)
	}
	for _, rd := range reads {
		rec, _, err := parseRecord(rd, 3)
		if err != nil {
			return err
		}
		r := recordResult("read", rec)
		v, err := d.ReadRecord(rctx, rec, 0)
		if err != nil {
			r["error"] = err.Error()
			if se, ok := errors.AsType[*pnio.StatusError](err); ok {
				r["status"] = se.Status.String()
			}
		} else {
			r["data"] = hex.EncodeToString(v)
		}
		results = append(results, r)
	}
	report["records"] = results
	var implicitResults []map[string]any
	for _, rd := range implicit {
		rec, _, err := parseRecord(rd, 3)
		if err != nil {
			return err
		}
		r := recordResult("", rec)
		ip := d.IP().Addr
		rc := controller.NewRecordClient(ctrl.RPC(), &net.UDPAddr{IP: ip.AsSlice(), Port: rpc.Port}, pnio.ObjectUUID(max(m.Identity.Instance, 1), m.Identity.DeviceID, m.Identity.VendorID))
		v, err := rc.Read(rctx, rpc.NilUUID, rec, 0)
		if err != nil {
			r["error"] = err.Error()
		} else {
			r["data"] = hex.EncodeToString(v)
		}
		implicitResults = append(implicitResults, r)
	}
	report["implicit"] = implicitResults
	if *diag {
		v, err := d.ReadDiagnosis(rctx)
		if err != nil {
			report["diagnosisError"] = err.Error()
		} else {
			report["diagnosis"] = v
		}
	}
	// The inputs are sampled while the AR runs: "values" counts the
	// distinct input data seen of each submodule, so that a report shows
	// whether the device's data changed.
	seen := map[string]map[string]bool{}
	sample := func() {
		m.Each(func(p model.PluggedSubmodule) {
			if p.Submodule.InputLen == 0 {
				return
			}
			if v, _, ok := d.Input(p.Slot, p.Submodule.Subslot); ok {
				k := fmt.Sprintf("%d:%d", p.Slot, p.Submodule.Subslot)
				if seen[k] == nil {
					seen[k] = map[string]bool{}
				}
				seen[k][hex.EncodeToString(v)] = true
			}
		})
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(*dur)
	for waiting := *alarms; waiting > 0; {
		select {
		case <-alarmCh:
			waiting--
		case <-tick.C:
			sample()
		case <-deadline:
			waiting = 0
			deadline = nil
		}
	}
	for deadline != nil {
		select {
		case <-tick.C:
			sample()
		case <-deadline:
			deadline = nil
		}
	}
	sample()
	inputs := map[string]any{}
	m.Each(func(p model.PluggedSubmodule) {
		if p.Submodule.InputLen == 0 {
			return
		}
		k := fmt.Sprintf("%d:%d", p.Slot, p.Submodule.Subslot)
		v, iops, _ := d.Input(p.Slot, p.Submodule.Subslot)
		inputs[k] = map[string]any{"data": hex.EncodeToString(v), "iops": iops, "values": len(seen[k])}
	})
	report["inputs"] = inputs
	st, last := d.State()
	report["state"] = st.String()
	if last != nil {
		report["lastError"] = last.Error()
	}
	stats := d.Stats()
	report["stats"] = stats
	alarmMu.Lock()
	report["alarms"] = gotAlarms
	alarmMu.Unlock()
	emit(report)
	return d.Close()
}

// otfHandler reports the device's events as JSON.
type otfHandler struct {
	device.NopHandler
}

func (otfHandler) StateChanged(ar device.ARInfo, from, to device.ARState) {
	e := map[string]any{"event": "ar", "ar": ar.UUID.String(), "type": ar.Type.String(), "from": from.String(), "to": to.String(), "controller": ar.ControllerName}
	if to == device.ARStateClosed {
		e["reason"] = ar.CloseReason.String()
	}
	emit(e)
}

func (otfHandler) WriteRecord(_ context.Context, r device.RecordRequest, data []byte) error {
	emit(map[string]any{"event": "write", "slot": r.Slot, "subslot": r.Subslot, "index": uint16(r.Index), "data": hex.EncodeToString(data)})
	if r.Modeled {
		return nil
	}
	return device.RecordError(pnio.RWInvalidIndex, 0)
}

func (otfHandler) AlarmAck(_ device.ARInfo, a pnio.AlarmAck) {
	emit(map[string]any{"event": "alarm-ack", "type": a.Type.String(), "status": a.Status.String()})
}

func (otfHandler) Signal() { emit(map[string]any{"event": "signal"}) }

func (otfHandler) ResetToFactory(mode uint16) dcp.BlockError {
	emit(map[string]any{"event": "reset", "mode": mode})
	return dcp.BlockErrorNone
}

func (otfHandler) NameChanged(name string, permanent bool) {
	emit(map[string]any{"event": "name", "name": name, "permanent": permanent})
}

func (otfHandler) IPChanged(s dcp.IPSuite, permanent bool) {
	emit(map[string]any{"event": "ip", "ip": s.String(), "permanent": permanent})
}

// defaultModel is the device otfnode serves when no model is given: the
// examples' device with an IO module in slot 3.
func defaultModel() *model.Device {
	return &model.Device{
		Identity: model.Identity{VendorID: 0xF000, DeviceID: 0x0101, VendorName: "OT Fabric", TypeOfStation: "go-profinet interop device",
			Family: "Interop", OrderID: "OTF-INTEROP-1", SerialNumber: "0001", HardwareRevision: 1,
			SoftwareRevision: pnio.SoftwareRevision{Prefix: 'V', FunctionalEnhance: 1}},
		Capabilities: model.Capabilities{MaxARs: 2, MinDeviceInterval: 32, ConformanceClass: "B", Ports: 1, LLDP: true},
		DAP:          model.StandardDAP("go-profinet interop DAP", 0x00000100, 1),
		Slots: []model.Slot{
			{Number: 1, Module: model.Module{Name: "8 octets in", IdentNumber: 0x10, Submodules: []model.Submodule{{Name: "Inputs", IdentNumber: 0x11, Subslot: 1, InputLen: 8}}}},
			{Number: 2, Module: model.Module{Name: "4 octets out", IdentNumber: 0x20, Submodules: []model.Submodule{{Name: "Outputs", IdentNumber: 0x21, Subslot: 1, OutputLen: 4,
				Records: []model.Record{{Index: 0x0010, Name: "Mode", Length: 2, Default: []byte{0, 1}}}}}}},
			{Number: 3, Module: model.Module{Name: "2 in 2 out", IdentNumber: 0x30, Submodules: []model.Submodule{{Name: "IO", IdentNumber: 0x31, Subslot: 1, InputLen: 2, OutputLen: 2}}}},
		},
	}
}

func runDevice(args []string) error {
	fs := flag.NewFlagSet("device", flag.ExitOnError)
	iface := fs.String("i", "eth0", "interface")
	station := fs.String("station", "otf-device", "station name")
	modelFile := fs.String("model", "", "device model (model JSON or GSDML); default: the built-in interop device")
	devDAP := fs.String("dap", "", "the GSDML device access point ID of -model (default: the first)")
	gsdmlOut := fs.String("gsdml-out", "", "write the device's GSDML to this file and continue")
	pcapFile := fs.String("pcap", "", "write the frames to this pcap file")
	alarmAfter := fs.Duration("alarm-after", 0, "raise a diagnosis on slot 1 this long after the AR reaches Data")
	acceptIP := fs.Bool("apply-ip", true, "apply DCP Set IP to the interface (needs CAP_NET_ADMIN)")
	hello := uint32Flag(fs, "hello", 0, "DCP Hello mode: 0 off, 1 on link up, 2 on link up after a delay")
	community := fs.String("snmp", "", "serve SNMP (v1/v2c, UDP 161) with this read community")
	lldpEvery := fs.Duration("lldp-interval", 0, "LLDP transmit interval (0: the default, 5 s)")
	_ = fs.Parse(args)
	m := defaultModel()
	if *modelFile != "" {
		var err error
		if m, err = loadModel(*modelFile, *devDAP); err != nil {
			return err
		}
	}
	m.Capabilities.DCPHello = *hello != 0
	if *gsdmlOut != "" {
		doc, err := gsdml.FromModel(m, gsdml.GenerateOptions{SupervisorAR: true})
		if err != nil {
			return err
		}
		b, err := gsdml.Marshal(doc)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Clean(*gsdmlOut), b, 0o600); err != nil {
			return err
		}
	}
	mux, closePort, err := openPort(*iface, *pcapFile)
	if err != nil {
		return err
	}
	defer closePort()
	cfg := device.Config{Model: m, Mux: mux, StationName: *station, IP: ifaceSuite(*iface), Handler: otfHandler{}, Logger: profinet.NopLogger(), ListenPacket: listenPacket(*iface),
		Hello: dcp.HelloMode(*hello), LLDPInterval: *lldpEvery}
	if *community != "" {
		cfg.SNMP = &device.SNMPConfig{Community: *community, Contact: "otfabric interop", Location: "profinet-interop"}
	}
	if *acceptIP {
		cfg.ApplyIP = func(s dcp.IPSuite, _ bool) error { return setIP(*iface, s) }
	}
	dev, err := device.New(cfg)
	if err != nil {
		return err
	}
	defer func() { _ = dev.Close() }()
	emit(map[string]any{"event": "start", "station": *station, "mac": mux.HardwareAddr().String(), "ip": cfg.IP.Addr.String()})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	var n byte
	alarmed := false
	var dataSince time.Time
	lastOut := map[string]string{}
	for {
		select {
		case <-ctx.Done():
			emit(map[string]any{"event": "stop"})
			return nil
		case <-t.C:
		}
		n++
		m.Each(func(p model.PluggedSubmodule) {
			s := p.Submodule
			if s.InputLen > 0 {
				v := make([]byte, s.InputLen)
				for i := range v {
					v[i] = n + byte(i)
				}
				_ = dev.SetInput(p.Slot, s.Subslot, v, pnio.IOxSGood)
			}
			if s.OutputLen > 0 {
				if v, iops, ok := dev.Output(p.Slot, s.Subslot); ok && iops == pnio.IOxSGood {
					k := fmt.Sprintf("%d:%d", p.Slot, s.Subslot)
					if h := hex.EncodeToString(v); lastOut[k] != h {
						lastOut[k] = h
						emit(map[string]any{"event": "output", "slot": p.Slot, "subslot": s.Subslot, "data": h})
					}
				}
			}
		})
		inData := false
		for _, a := range dev.ARs() {
			if a.State == device.ARStateData && a.Type == pnio.ARTypeIOCARSingle {
				inData = true
			}
		}
		switch {
		case !inData:
			dataSince = time.Time{}
		case dataSince.IsZero():
			dataSince = time.Now()
		case *alarmAfter > 0 && !alarmed && time.Since(dataSince) > *alarmAfter:
			alarmed = true
			err := dev.AddDiagnosis(ctx, 1, 1, pnio.DiagnosisItem{ChannelNumber: 1, ChannelProperties: pnio.ChanDirInput | 4, ErrorType: pnio.ChannelErrLineBreak})
			e := map[string]any{"event": "diagnosis-sent"}
			if err != nil {
				e["error"] = err.Error()
			}
			emit(e)
		}
	}
}

func runDCP(args []string) error {
	fs := flag.NewFlagSet("dcp", flag.ExitOnError)
	iface := fs.String("i", "eth0", "interface")
	wait := fs.Duration("wait", 2*time.Second, "identify wait")
	mac := fs.String("mac", "", "target MAC")
	station := fs.String("station", "", "target station (resolved with Identify)")
	permanent := fs.Bool("permanent", false, "permanent instead of temporary")
	_ = fs.Parse(args)
	if fs.NArg() < 1 {
		return errors.New("dcp: operation required")
	}
	mux, closePort, err := openPort(*iface, "")
	if err != nil {
		return err
	}
	defer closePort()
	c, err := dcp.NewClient(mux, dcp.ClientOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = c.Close() }()
	ctx := context.Background()
	target := func() (ethernet.MAC, error) {
		if *mac != "" {
			return ethernet.ParseMAC(*mac)
		}
		id, err := c.IdentifyName(ctx, *station, *wait)
		return id.MAC, err
	}
	op := fs.Arg(0)
	res := map[string]any{"event": "dcp", "op": op}
	switch op {
	case "identify":
		f := dcp.FilterAll()
		if *station != "" {
			f = dcp.FilterName(*station)
		}
		ids, err := c.Identify(ctx, f, dcp.IdentifyOptions{Wait: *wait, ResponseDelay: 10})
		if err != nil {
			return err
		}
		res["devices"] = ids
	case "get":
		m, err := target()
		if err != nil {
			return err
		}
		id, err := c.GetIdentity(ctx, m)
		if err != nil {
			res["error"] = err.Error()
		}
		res["identity"] = id
	case "set-name":
		m, err := target()
		if err != nil {
			return err
		}
		if err := c.SetName(ctx, m, fs.Arg(1), *permanent); err != nil {
			res["error"] = err.Error()
		}
	case "set-ip":
		m, err := target()
		if err != nil {
			return err
		}
		pfx, err := netip.ParsePrefix(fs.Arg(1))
		if err != nil {
			return err
		}
		ma, _ := netip.AddrFromSlice(net.CIDRMask(pfx.Bits(), 32))
		if err := c.SetIP(ctx, m, dcp.IPSuite{Addr: pfx.Addr(), Mask: ma, Gateway: netip.IPv4Unspecified()}, *permanent); err != nil {
			res["error"] = err.Error()
		}
	case "signal":
		m, err := target()
		if err != nil {
			return err
		}
		if err := c.Signal(ctx, m); err != nil {
			res["error"] = err.Error()
		}
	case "reset":
		m, err := target()
		if err != nil {
			return err
		}
		if err := c.ResetToFactory(ctx, m, dcp.ResetCommunication); err != nil {
			res["error"] = err.Error()
		}
	default:
		return fmt.Errorf("dcp: unknown operation %q", op)
	}
	emit(res)
	return nil
}

func runLLDP(args []string) error {
	fs := flag.NewFlagSet("lldp", flag.ExitOnError)
	iface := fs.String("i", "eth0", "interface")
	wait := fs.Duration("wait", 12*time.Second, "how long to listen")
	_ = fs.Parse(args)
	mux, closePort, err := openPort(*iface, "")
	if err != nil {
		return err
	}
	defer closePort()
	a, err := lldp.NewAgent(mux, lldp.AgentOptions{Interval: -1})
	if err != nil {
		return err
	}
	defer a.Close()
	time.Sleep(*wait)
	var out []map[string]any
	for _, n := range a.Neighbors() {
		out = append(out, map[string]any{"mac": n.MAC.String(), "chassis": n.Frame.ChassisString(), "port": n.Frame.PortString(), "ttl": n.Frame.TTL,
			"systemDescription": n.Frame.SystemDescription, "portStatus": n.Frame.PortStatus, "chassisMac": n.Frame.ChassisMAC, "alias": n.Alias()})
	}
	emit(map[string]any{"event": "lldp", "neighbors": out})
	return nil
}
