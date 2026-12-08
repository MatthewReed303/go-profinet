// SPDX-License-Identifier: MIT

//go:build interop

package interop

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/pnio"
)

// profinet-rs (pasrom/profinet-rs) is a Rust port of profinet-py: its
// protocol engine follows profinet-py and its golden vectors come from
// profinet-py, so it is not independent of profinet-py (the capability
// document says so: upstream.derivedFrom). It is a separate peer for what
// it does differently from profinet-py: one ExpectedSubmoduleBlockReq per
// slot in the Connect, a submodule without process data as an input of
// length 0 with an IOCS in both IOCRs for an input/output submodule, the
// DCP Set lock (RejectDCPsetRequests) in the IO AR and the Device-Access
// AR, parameterisation records written between Connect and PrmEnd, and
// RPC responses matched by activity UUID and sequence number.
//
// The profinet-rs adapter sends a frame to its own MAC every 20 ms (its
// quiet-network tick, see tickNote); each test records it.

// prsReport is the controller report of the profinet-rs adapter.
type prsReport struct {
	Steps []struct {
		Step  string `json:"step"`
		OK    bool   `json:"ok"`
		Value any    `json:"value"`
		Error string `json:"error"`
	} `json:"steps"`
	Inputs map[string]struct {
		Data   string  `json:"data"`
		Frames float64 `json:"frames"`
		Values float64 `json:"values"`
	} `json:"inputs"`
	Alarms      []map[string]any `json:"alarms"`
	Warnings    []map[string]any `json:"warnings"`
	Lines       []map[string]any `json:"lines"`
	CaptureTick map[string]any   `json:"captureTick"`
}

// tickNote describes the adapter's quiet-network tick (profinet-interop
// contract 1.8): a frame the adapter sends to its own MAC so that
// profinet-rs's libpcap reads return on a quiet veth network. It does not
// reach the device, but it wakes profinet-rs's reads, so each test records
// it in the evidence of its first check.
func tickNote(tick map[string]any) string {
	if tick == nil {
		return "capture tick: not reported"
	}
	if tick["active"] != true {
		return fmt.Sprintf("capture tick: off (%v ms, error %v)", tick["intervalMs"], tick["error"])
	}
	return fmt.Sprintf("capture tick: active, every %v ms, %v frames", tick["intervalMs"], tick["frames"])
}

func (r *prsReport) step(name string) (ok bool, value any, err string, found bool) {
	for _, s := range r.Steps {
		if s.Step == name {
			return s.OK, s.Value, s.Error, true
		}
	}
	return false, nil, "", false
}

func (r *prsReport) ok(name string) bool { ok, _, _, _ := r.step(name); return ok }

func (r *prsReport) val(name string) string { _, v, _, _ := r.step(name); return str(v) }

func (r *prsReport) errOf(name string) string { _, _, e, _ := r.step(name); return e }

func parsePrs(t *testing.T, out []byte) *prsReport {
	t.Helper()
	var r prsReport
	if err := json.Unmarshal(lastLine(out), &r); err != nil {
		t.Fatalf("profinet-rs output: %v\n%s", err, out)
	}
	return &r
}

// TestProfinetRsController: profinet-rs as IO-Controller of go-profinet's
// IO-Device, configured from the GSDML the device generates: records over
// a Device-Access AR, ReadImplicit, then a cyclic IOCARSingle AR that
// writes a parameterisation record before PrmEnd and drives the first
// output octet.
func TestProfinetRsController(t *testing.T) {
	e := newEnv(t)
	img := image("profinet-rs")
	e.result.peer("profinet-rs", img, "controller")
	dev := e.startOTF("dut", 20, "device", "-station", "otf-dut", "-gsdml-out", "/share/otf-dut.xml", "-alarm-after", "1s")
	e.waitEvent(dev, 30*time.Second, "start", named("start"))
	stop := e.capture(dev, "profinet-rs-controller.pcap")
	r := parsePrs(t, e.run("prs", img, 3, 3*time.Minute, "controller", "--station", "otf-dut",
		"--read", "0:1:0xAFF0", "--write", "2:1:0x10:0005", "--read", "2:1:0x10", "--read", "1:1:0x7777",
		"--implicit", "0:1:0xAFF0",
		"--gsdml", "/share/otf-dut.xml", "--duration", "3", "--cycle-ms", "32", "--watchdog-factor", "10",
		"--initial-level", "0xa5", "--prm-write", "2:1:0x10:0007"))
	e.expect("DCP discovery by profinet-rs", r.ok("discover"), "%s; %v", tickNote(r.CaptureTick), r.Steps)
	e.expect("Device-Access AR (IOSAR) opened by profinet-rs", r.ok("device-access"), "%s", r.errOf("device-access"))
	e.expect("Read I&M0 over the Device-Access AR", r.ok("read 0:1:0xAFF0") && strings.HasPrefix(r.val("read 0:1:0xAFF0"), "00200038"), "%s %s", r.val("read 0:1:0xAFF0"), r.errOf("read 0:1:0xAFF0"))
	e.expect("Write and read a user record", r.ok("write 2:1:0x10:0005") && r.val("read 2:1:0x10") == "0005", "%s %s", r.val("read 2:1:0x10"), r.errOf("write 2:1:0x10:0005"))
	e.expect("Invalid index answered with PNIO status DE 80 B0 (invalid index)", !r.ok("read 1:1:0x7777") && strings.HasPrefix(r.errOf("read 1:1:0x7777"), "PNIO DE80B0"), "%s", r.errOf("read 1:1:0x7777"))
	e.expect("Release of the Device-Access AR", r.ok("device-access-release"), "%s", r.errOf("device-access-release"))
	e.expect("ReadImplicit I&M0", r.ok("implicit 0:1:0xAFF0") && strings.HasPrefix(r.val("implicit 0:1:0xAFF0"), "00200038"), "%s %s", r.val("implicit 0:1:0xAFF0"), r.errOf("implicit 0:1:0xAFF0"))
	e.expect("GSDML generated by go-profinet parsed by profinet-rs; cyclic AR (IOCARSingle) established", r.ok("start-cyclic"), "%s", r.errOf("start-cyclic"))
	in := r.Inputs["1:1"]
	e.expect("Cyclic inputs at profinet-rs: 8 octets that change", len(in.Data) == 16 && in.Values > 1, "%+v", r.Inputs)
	_, statsV, _, _ := r.step("cyclic-stats")
	stats, _ := statsV.(map[string]any)
	e.expect("Cyclic statistics without missed frames", r.ok("cyclic-stats") && stats["missed"] == 0.0 && stats["rx"].(float64) > 50, "%v", stats)
	e.expect("Diagnosis alarm received by profinet-rs", func() bool {
		for _, a := range r.Alarms {
			if a["type"] == "device_alarm" && a["name"] == "Diagnosis" {
				return true
			}
		}
		return false
	}(), "%v", r.Alarms)
	evs := e.events(dev)
	writes := []string{}
	for _, ev := range evs {
		if ev["event"] == "write" {
			writes = append(writes, fmt.Sprintf("%v:%v:%v=%v", ev["slot"], ev["subslot"], ev["index"], ev["data"]))
		}
	}
	e.expect("Parameterisation record 2:1:0x10 = 0007 written to the device (--prm-write)", strings.Contains(strings.Join(writes, ","), "2:1:16=0007"), "%v", writes)
	var arTypes []string
	for _, ev := range evs {
		if ev["event"] == "ar" && ev["to"] == "Data" {
			arTypes = append(arTypes, str(ev["type"]))
		}
	}
	e.expect("IOSAR (Device-Access) and IOCARSingle ARs from profinet-rs", strings.Contains(strings.Join(arTypes, ","), "IOSAR") && strings.Contains(strings.Join(arTypes, ","), "IOCARSingle"), "%v", arTypes)
	e.expect("Diagnosis alarm acknowledged by profinet-rs", hasEvent(evs, "alarm-ack") && hasEvent(evs, "diagnosis-sent"), "%v", last(evs, "alarm-ack"))
	prsShutdown(e, r, evs)
	pcap := stop()
	prsPrmOrder(e, pcap)
	prsOutputRecordWire(e, pcap)
	e.oracles(pcap)
	// What profinet-rs does differently from profinet-py, as tshark
	// decodes it: one ExpectedSubmoduleBlockReq (0x0104) per slot, each
	// with one API. NumberOfAPIs occurs in the two IOCRBlockReqs too.
	fr := e.tsharkFields(pcap, "dcerpc.pkt_type == 0 && dcerpc.opnum == 0 && pn_io.iocr_type", "pn_io.block_type", "pn_io.number_of_apis", "pn_io.slot_nr")
	esb, apis := 0, []string{}
	if len(fr) == 1 {
		for _, b := range fr[0].Fields["pn_io.block_type"] {
			if b == "0x0104" {
				esb++
			}
		}
		apis = fr[0].Fields["pn_io.number_of_apis"]
	}
	e.expect("tshark fields: profinet-rs's Connect has one ExpectedSubmoduleBlockReq per slot (slots 0 to 3), each with one API", len(fr) == 1 && esb == 4 && len(apis) == 6 && allEqual(apis, "1"), "%d %v %+v", esb, apis, fr)
}

// prsShutdown checks profinet-rs's takeover and commanded safe shutdown of
// the cyclic AR, in order: profinet-rs reads RecordOutputDataObjectElement
// (0x8029) before it drives the output, the device applies the commanded
// output A5, then the safe image 00 (the last output it applies),
// profinet-rs reads the safe image back through 0x8029 with substitute
// values inactive, and the AR closes by release, not by abort. No error, no
// lost AR and no process that had to be killed.
func prsShutdown(e *env, r *prsReport, evs []map[string]any) {
	e.expect("profinet-rs reads the output state (0x8029) before it takes over", !hasWarning(r, "output_record_not_provided"), "%v", r.Warnings)
	var seq []string
	for _, ev := range evs {
		if ev["event"] == "output" && ev["slot"] == 2.0 && ev["subslot"] == 1.0 {
			if d := str(ev["data"]); len(seq) == 0 || seq[len(seq)-1] != d {
				seq = append(seq, d)
			}
		}
	}
	a5 := -1
	for i, d := range seq {
		if d == "a5000000" {
			a5 = i
			break
		}
	}
	e.expect("Device applies profinet-rs's output A5, then the safe image 00 as its last output", a5 >= 0 && a5 < len(seq)-1 && seq[len(seq)-1] == "00000000", "%v", seq)
	lastOut, closed, reason := -1, -1, ""
	for i, ev := range evs {
		switch {
		case ev["event"] == "output" && ev["slot"] == 2.0 && ev["subslot"] == 1.0:
			lastOut = i
		case ev["event"] == "ar" && ev["type"] == "IOCARSingle" && ev["to"] == "Closed":
			closed, reason = i, str(ev["reason"])
		}
	}
	e.expect("Cyclic AR (IOCARSingle) closed by profinet-rs's release after the safe image", closed > lastOut && reason == pnio.AbortReason(0).String(), "closed at %d after output %d, reason %q", closed, lastOut, reason)
	var unexpected []map[string]any
	for _, l := range r.Lines {
		switch l["type"] {
		case "error", "refused", "transport_error", "ar_lost", "alarm":
			unexpected = append(unexpected, l)
		}
	}
	e.expect("Safe shutdown without errors", len(unexpected) == 0, "%v", unexpected)
	var safe map[string]any
	for _, l := range r.Lines {
		if l["type"] == "safe_shutdown" {
			safe = l
		}
	}
	_, stopV, _, found := r.step("stop-cyclic")
	stopM, _ := stopV.(map[string]any)
	// The read back record: RecordOutputDataObjectElement of 2:1 with
	// substitute values inactive, IOCS and IOPS GOOD and the safe image.
	rb, _ := hex.DecodeString(str(safe["readback_hex"]))
	blk, _, err := pnio.ReadBlock(rb)
	var od pnio.RecordOutputData
	if err == nil {
		od, err = pnio.DecodeRecordOutputData(blk)
	}
	e.expect("Safe output image read back by the controller (0x8029)", found && safe["verified_safe"] == true && stopM["exit"] == 0.0 && r.ok("stop-cyclic") && err == nil &&
		od.SubstituteActive == 0 && bytes.Equal(od.IOCS, []byte{pnio.IOxSGood}) && bytes.Equal(od.IOPS, []byte{pnio.IOxSGood}) && bytes.Equal(od.Data, []byte{0, 0, 0, 0}),
		"safe %v stop %v record %+v %v", safe, stopM, od, err)
}

// hasWarning reports whether profinet-rs printed a warning line with code.
func hasWarning(r *prsReport, code string) bool {
	for _, w := range r.Warnings {
		if w["code"] == code {
			return true
		}
	}
	return false
}

// prsPrmOrder checks from the capture that profinet-rs writes the
// parameterisation record of --prm-write in the cyclic AR between its
// Connect and its PrmEnd: the Connect with IOCRs, the Write of 2:1:0x10 and
// the Control with PrmEnd carry the same ARUUID, in that order.
func prsPrmOrder(e *env, pcap string) {
	fr := e.tsharkFields(pcap, "dcerpc.pkt_type == 0 && pn_io.ar_uuid", "dcerpc.opnum", "pn_io.ar_uuid", "pn_io.iocr_type", "pn_io.index", "pn_io.slot_nr", "pn_io.control_command.prmend")
	first := func(f fieldFrame, k string) string {
		if v := f.Fields[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	ar, connect, write, prmEnd := "", -1, -1, -1
	for _, f := range fr {
		switch {
		case first(f, "dcerpc.opnum") == "0" && first(f, "pn_io.iocr_type") != "":
			ar, connect, write, prmEnd = first(f, "pn_io.ar_uuid"), f.Frame, -1, -1
		case ar == "" || first(f, "pn_io.ar_uuid") != ar:
		case first(f, "dcerpc.opnum") == "3" && first(f, "pn_io.index") == "0x0010" && first(f, "pn_io.slot_nr") == "0x0002" && write < 0:
			write = f.Frame
		case first(f, "dcerpc.opnum") == "4" && first(f, "pn_io.control_command.prmend") == "1" && prmEnd < 0:
			prmEnd = f.Frame
		}
	}
	e.expect("tshark fields: parameterisation record written in the cyclic AR between Connect and PrmEnd (same ARUUID)", ar != "" && connect < write && write < prmEnd, "AR %s: Connect %d, Write %d, PrmEnd %d", ar, connect, write, prmEnd)
}

// prsOutputRecordWire checks, as tshark decodes them, go-profinet's
// answers to profinet-rs's reads of RecordOutputDataObjectElement (0x8029):
// each carries SubstituteActiveFlag, the three lengths and a SubstituteValue
// block with SubstitutionMode 0 (zero); the last, the safe-shutdown read
// back, has SubstituteActiveFlag 0.
func prsOutputRecordWire(e *env, pcap string) {
	fr := e.tsharkFields(pcap, "dcerpc.pkt_type == 2 && pn_io.substitute_active_flag", "pn_io.substitute_active_flag", "pn_io.length_iocs", "pn_io.length_iops", "pn_io.length_data", "pn_io.substitutionmode")
	ok := len(fr) >= 2
	for _, f := range fr {
		if len(f.Fields["pn_io.length_iocs"]) != 1 || f.Fields["pn_io.length_iocs"][0] != "1" || len(f.Fields["pn_io.length_iops"]) != 1 || f.Fields["pn_io.length_iops"][0] != "1" ||
			len(f.Fields["pn_io.length_data"]) != 1 || f.Fields["pn_io.length_data"][0] != "4" || len(f.Fields["pn_io.substitutionmode"]) != 1 || f.Fields["pn_io.substitutionmode"][0] != "0x0000" {
			ok = false
		}
	}
	last := ""
	if len(fr) > 0 && len(fr[len(fr)-1].Fields["pn_io.substitute_active_flag"]) == 1 {
		last = fr[len(fr)-1].Fields["pn_io.substitute_active_flag"][0]
	}
	e.expect("tshark fields: go-profinet's RecordOutputDataObjectElement (0x8029) answers with a SubstituteValue block (mode zero); the safe-shutdown read back has substitute values inactive", ok && last == "0x0000", "%+v", fr)
}

// TestProfinetRsRejectDCPSet: profinet-rs sets RejectDCPsetRequests in the
// IO AR and in the Device-Access AR; while either exists go-profinet's
// device refuses a DCP Set with "SET not possible by local reasons", and
// accepts it again once the AR is gone.
func TestProfinetRsRejectDCPSet(t *testing.T) {
	e := newEnv(t)
	img := image("profinet-rs")
	e.result.peer("profinet-rs", img, "controller")
	dev := e.startOTF("dut", 20, "device", "-station", "otf-dut", "-gsdml-out", "/share/otf-dut.xml")
	e.waitEvent(dev, 30*time.Second, "start", named("start"))
	setName := func(name string) map[string]any {
		return last(jsonLines(e.otf("set-"+name, 4, time.Minute, "dcp", "-station", "otf-dut", "set-name", "otf-dut")), "dcp")
	}
	// inData waits for the n-th AR of a type to reach Data: profinet-rs's
	// cyclic session first reads the device's slots over a Device-Access
	// AR (IOSAR) of its own.
	inData := func(typ string, n int) {
		t.Helper()
		if !until(time.Minute, func() bool {
			c := 0
			for _, m := range e.events(dev) {
				if m["event"] == "ar" && m["to"] == "Data" && m["type"] == typ {
					c++
				}
			}
			return c >= n
		}) {
			t.Fatalf("no %d. %s in Data", n, typ)
		}
	}
	ctrl := e.start("prs-io", img, 3, "controller", "--station", "otf-dut", "--gsdml", "/share/otf-dut.xml", "--duration", "8",
		"--cycle-ms", "32", "--watchdog-factor", "10", "--reject-dcp-set")
	inData("IOCARSingle", 1)
	io := setName("io")
	e.expect("DCP Set refused while profinet-rs's IO AR sets RejectDCPsetRequests", strings.Contains(str(io["error"]), "SET not possible by local reasons"), "%v", io)
	waitExit(t, ctrl, 2*time.Minute)
	r := parsePrs(t, logs(ctrl))
	e.expect("IO AR with RejectDCPsetRequests established", r.ok("start-cyclic"), "%s; %s", tickNote(r.CaptureTick), r.errOf("start-cyclic"))
	da := e.start("prs-da", img, 3, "controller", "--station", "otf-dut", "--device-access-reject-dcp-set", "--read", "0:1:0xAFF0", "--hold", "6")
	inData("IOSAR", 2)
	got := setName("da")
	e.expect("DCP Set refused while profinet-rs's Device-Access AR sets RejectDCPsetRequests", strings.Contains(str(got["error"]), "SET not possible by local reasons"), "%v", got)
	waitExit(t, da, 2*time.Minute)
	r = parsePrs(t, logs(da))
	e.expect("Device-Access AR with RejectDCPsetRequests: I&M0 read and released", r.ok("read 0:1:0xAFF0") && r.ok("device-access-release"), "%v", r.Steps)
	after := setName("after")
	e.expect("DCP Set accepted once the ARs are gone", after != nil && after["error"] == nil, "%v", after)
}

// TestProfinetRsDCP: profinet-rs's DCP commands against go-profinet's
// responder.
func TestProfinetRsDCP(t *testing.T) {
	e := newEnv(t)
	img := image("profinet-rs")
	e.result.peer("profinet-rs", img, "dcp-tool")
	dev := e.startOTF("dut", 20, "device", "-station", "otf-dut")
	start := e.waitEvent(dev, 30*time.Second, "start", named("start"))
	mac := str(start["mac"])
	stop := e.capture(dev, "profinet-rs-dcp.pcap")
	dcp := func(name string, args ...string) (bool, map[string]any) {
		var d struct {
			Steps []struct {
				OK    bool   `json:"ok"`
				Value any    `json:"value"`
				Error string `json:"error"`
			} `json:"steps"`
			CaptureTick map[string]any `json:"captureTick"`
		}
		out := e.run(name, img, 3, 2*time.Minute, append([]string{"dcp"}, args...)...)
		if err := json.Unmarshal(lastLine(out), &d); err != nil || len(d.Steps) == 0 {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		v, _ := d.Steps[0].Value.(map[string]any)
		if v == nil {
			v = map[string]any{"value": d.Steps[0].Value, "error": d.Steps[0].Error}
		}
		v["captureTick"] = tickNote(d.CaptureTick)
		return d.Steps[0].OK, v
	}
	ok, v := dcp("ident", "identify")
	e.expect("DCP Identify all", ok && strings.Contains(str(v["value"]), "otf-dut"), "%s; %v", v["captureTick"], v["value"])
	ok, v = dcp("setname", "set-name", "rs-renamed", "--mac", mac)
	e.expect("DCP Set NameOfStation", ok, "%v", v)
	e.expect("Device applies the name", e.eventually(dev, 5*time.Second, func(m map[string]any) bool { return m["event"] == "name" && m["name"] == "rs-renamed" }), "")
	ok, v = dcp("setip", "set-ip", e.ip(21), "255.255.255.0", "0.0.0.0", "--mac", mac)
	e.expect("DCP Set IP", ok, "%v", v)
	ok, v = dcp("reset", "reset", "--mac", mac, "--mode", "communication")
	e.expect("DCP ResetToFactory (reset communication parameters)", ok, "%v", v)
	e.expect("Device reports the reset", e.eventually(dev, 5*time.Second, named("reset")), "")
	// profinet-rs sends Control/Signal with BlockQualifier 0x0001 and the
	// duration in 100 ms units as the value (0x001E for its 3 s). Wireshark's
	// dissector names one SignalValue, 0x0100 "Flash Once"; profinet-py
	// sends 0x0100 and calls it the only value IEC 61158-6-10 defines.
	// go-profinet accepts 0x0100 only and refuses the other with "SET not
	// possible"; it is not widened for this peer. Likely a profinet-rs
	// encoding defect; IEC 61158-6-10 itself is not public and was not read
	// (profinet-interop waiver profinet-rs-signal-value).
	ok, v = dcp("signal", "signal", "--mac", mac)
	e.result.deviation("DCP Signal by profinet-rs", "profinet-rs sends Control/Signal with BlockQualifier 0x0001 and SignalValue 0x001E (a duration in 100 ms units); Wireshark names only 0x0100 (Flash Once), which profinet-py sends and go-profinet accepts; go-profinet answers SET not possible. Likely a profinet-rs encoding defect (IEC 61158-6-10 not read)")
	e.expect("DCP Signal with SignalValue 0x001E refused with SET not possible", !ok && v["dcp_error"] == 5.0, "%v", v)
	e.oracles(stop())
}

// waitExit waits until a detached container has exited.
func waitExit(t *testing.T, container string, timeout time.Duration) {
	t.Helper()
	if !until(timeout, func() bool {
		out, err := docker(t.Context(), "inspect", "-f", "{{.State.Running}}", container)
		return err == nil && strings.TrimSpace(string(out)) == "false"
	}) {
		t.Fatalf("%s did not exit within %s", container, timeout)
	}
}

// logs returns the stdout of a container.
func logs(container string) []byte {
	out, _ := docker(context.Background(), "logs", container)
	return out
}
