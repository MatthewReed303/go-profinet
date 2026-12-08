// SPDX-License-Identifier: MIT

//go:build interop

package interop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
)

// pnet starts the p-net device and waits until it serves RPC. pn_dev opens
// its RPC socket some time after the start event; in one CI run of about
// 150 it never did (every Connect was answered with ICMP port unreachable
// while DCP and LLDP worked), so a p-net that has not opened its port after
// 15 s is restarted once.
func pnet(e *env, station string) string {
	return pnetImage(e, station, "pnet", "p-net")
}

// pnetImage starts the p-net image of adapter (profinet-interop-ADAPTER),
// recorded in the results as peer.
func pnetImage(e *env, station, adapter, peer string) string {
	img := image(adapter)
	e.result.peer(peer, img, "device")
	for attempt := 1; ; attempt++ {
		c := e.start("pnet", img, 10, "device", "--station", station)
		e.waitEvent(c, 30*time.Second, "start", func(m map[string]any) bool { return m["event"] == "start" })
		if e.udpListening(c, rpc.Port, 15*time.Second) {
			return c
		}
		if attempt == 2 {
			e.t.Fatalf("p-net did not open its RPC port %d (twice)", rpc.Port)
		}
		e.t.Logf("p-net did not open its RPC port %d within 15 s: restarting it", rpc.Port)
		_, _ = docker(context.Background(), "rm", "-f", c)
	}
}

// udpListening waits until a UDP socket of the container is bound to port.
func (e *env) udpListening(container string, port int, timeout time.Duration) bool {
	pattern := fmt.Sprintf(":%04X ", port)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		out, err := docker(context.Background(), "exec", container, "cat", "/proc/net/udp")
		if err == nil && strings.Contains(string(out), pattern) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return false
}

// TestPnetController: go-profinet as IO-Controller of p-net.
func TestPnetController(t *testing.T) {
	e := newEnv(t)
	dev := pnet(e, "pnet-dut")
	stop := e.capture(dev, "pnet-controller.pcap")
	im1 := pnio.IM1{TagFunction: "otf function", TagLocation: "otf location"}
	im1Hex := hex.EncodeToString(im1.Append(nil))
	out := e.otf("ctrl", 2, 90*time.Second, "controller", "-station", "pnet-dut", "-model", "/otfnode-testdata/pnet-model.json",
		"-implicit", "0:1:0xAFF0", "-implicit", "0:1:0xF821", "-read", "0:1:0xF821", "-wm", "1:1:124:0a0b0c0d", "-wm", "2:1:125:00000003", "-read", "1:1:124",
		"-write", "0:1:0xAFF1:"+im1Hex, "-read", "0:1:0xAFF1",
		"-im0", "-param", "1:1:123:01020304", "-read", "1:1:123", "-write", "2:1:125:00000002", "-read", "2:1:125",
		"-read", "0:1:0xF000", "-read", "0:0x8001:0x802A", "-read", "0:1:0xF841", "-read", "1:1:0x7777", "-write", "1:1:0x7777:00", "-diag",
		"-read", "2:1:0x8029",
		"-output", "1:1:0:5a", "-output", "2:1:0:1122334455667788", "-duration", "4s")
	r := report(t, out)
	e.expect("DCP Identify by name, Connect, PrmEnd, ApplicationReady (RT_CLASS_1 legacy)", r["running"] == true, "running=%v error=%v", r["running"], r["error"])
	if r["running"] != true {
		return
	}
	im0, _ := r["im0"].(map[string]any)
	e.expect("Read I&M0", im0 != nil && im0["OrderID"] == "12345 Abcdefghijk" && im0["VendorID"] == 1171.0, "%v", im0)
	recs, _ := r["records"].([]any)
	byKey := map[string]map[string]any{}
	for _, x := range recs {
		m := x.(map[string]any)
		byKey[fmt.Sprintf("%v %v/%v/%v", m["op"], m["slot"], m["subslot"], m["index"])] = m
	}
	e.expect("Parameter write before PrmEnd, read back", byKey["read 1/1/123"]["data"] == "01020304", "%v", byKey["read 1/1/123"])
	e.expect("Write record in Data, read back", byKey["write 2/1/125"]["error"] == nil && byKey["read 2/1/125"]["data"] == "00000002", "%v %v", byKey["write 2/1/125"], byKey["read 2/1/125"])
	real := str(byKey["read 0/1/61440"]["data"])
	e.expect("RealIdentificationData (0xF000)", strings.HasPrefix(real, "0013") && strings.Contains(real, "00000032") && strings.Contains(real, "00000040"), "%s", real)
	pd, _ := hex.DecodeString(str(byKey["read 0/32769/32810"]["data"]))
	blk, _, err := pnio.ReadBlock(pd)
	port, perr := pnio.DecodePDPortDataReal(blk)
	e.expect("PDPortDataReal (0x802A) decoded", err == nil && perr == nil && port.Subslot == 0x8001 && strings.HasPrefix(port.OwnPortID, "port-001"), "%+v %v %v %v", port, err, perr, byKey["read 0/32769/32810"])
	rd, _ := hex.DecodeString(str(byKey["read 0/1/63553"]["data"]))
	ports, err := pnio.DecodePDRealData(rd)
	e.expect("PDRealData (0xF841) decoded", err == nil && len(ports) >= 1 && ports[0].Subslot == 0x8001, "%+v %v %v", ports, err, byKey["read 0/1/63553"])
	e.expect("Read of an unknown index answers a PNIORW read error", strings.HasPrefix(str(byKey["read 1/1/30583"]["status"]), "DE 80"), "%v", byKey["read 1/1/30583"])
	e.expect("Write of an invalid index is rejected with a PNIO status", strings.HasPrefix(str(byKey["write 1/1/30583"]["status"]), "DF 80"), "%v", byKey["write 1/1/30583"])
	impl, _ := r["implicit"].([]any)
	implData := map[float64]string{}
	for _, x := range impl {
		m := x.(map[string]any)
		implData[m["index"].(float64)] = str(m["data"])
	}
	e.expect("ReadImplicit of I&M0 (no AR)", len(impl) == 2 && strings.HasPrefix(implData[0xAFF0], "00200038"), "%v", impl)
	// APIData: p-net has API 0 alone.
	apis := func(h string) ([]uint32, error) {
		b, err := hex.DecodeString(h)
		if err != nil {
			return nil, err
		}
		blk, _, err := pnio.ReadBlock(b)
		if err != nil {
			return nil, err
		}
		d, err := pnio.DecodeAPIData(blk)
		return d.APIs, err
	}
	a, err := apis(implData[0xF821])
	e.expect("APIData (0xF821) by ReadImplicit (no AR) decoded: API 0", err == nil && slices.Equal(a, []uint32{0}), "%v %v %s", a, err, implData[0xF821])
	a, err = apis(str(byKey["read 0/1/63521"]["data"]))
	e.expect("APIData (0xF821) in the AR decoded: API 0", err == nil && slices.Equal(a, []uint32{0}), "%v %v %v", a, err, byKey["read 0/1/63521"])
	// RecordOutputDataObjectElement (0x8029) as p-net writes it
	// (pf_put_output_data): p-net reports substitute values as inactive
	// whatever the status (its "ToDo: Support substitution values") and a
	// SubstituteValue block of mode 0 with the same data item.
	od, odErr := func() (pnio.RecordOutputData, error) {
		b, err := hex.DecodeString(str(byKey["read 2/1/32809"]["data"]))
		if err != nil {
			return pnio.RecordOutputData{}, err
		}
		blk, _, err := pnio.ReadBlock(b)
		if err != nil {
			return pnio.RecordOutputData{}, err
		}
		return pnio.DecodeRecordOutputData(blk)
	}()
	e.expect("RecordOutputDataObjectElement (0x8029) of p-net decoded: 8 octets of output data and a SubstituteValue block (mode zero)",
		odErr == nil && od.SubstituteActive == 0 && len(od.IOCS) == 1 && len(od.IOPS) == 1 && len(od.Data) == 8 && od.Substitute != nil && od.Substitute.Mode == pnio.SubstituteZero && len(od.Substitute.Data) == 8,
		"%+v %+v %v %v", od, od.Substitute, odErr, byKey["read 2/1/32809"])
	wmr, _ := r["writeMultiple"].(map[string]any)
	e.expect("WriteMultiple of two records", wmr != nil && wmr["error"] == nil && fmt.Sprint(wmr["status"]) == "[OK OK]" && byKey["read 1/1/124"]["data"] == "0a0b0c0d", "%v %v", wmr, byKey["read 1/1/124"])
	e.expect("Write I&M1 in the AR, read it back", byKey["write 0/1/45041"]["error"] == nil && byKey["read 0/1/45041"]["data"] == im1Hex, "%v %v", byKey["write 0/1/45041"], byKey["read 0/1/45041"])
	e.expect("Read diagnosis (0xF80C)", r["diagnosisError"] == nil, "%v", r["diagnosisError"])
	stats, _ := r["stats"].(map[string]any)
	cons, _ := stats["Consumer"].(map[string]any)
	e.expect("Cyclic input data (consumer)", cons["Received"].(float64) > 100 && cons["Malformed"] == 0.0 && cons["Expired"] == 0.0, "%v", cons)
	prov, _ := stats["Provider"].(map[string]any)
	e.expect("Cyclic output data (provider)", prov["Sent"].(float64) > 100 && prov["SendErrors"] == 0.0, "%v", prov)
	in, _ := r["inputs"].(map[string]any)
	echo, _ := in["2:1"].(map[string]any)
	e.expect("Echo module returns our outputs", echo != nil && echo["iops"] == 128.0 && echo["data"] != "0000000000000000", "%v", echo)
	evs := e.events(dev)
	for _, ev := range []string{"connect", "prmend", "appready-confirmed", "write", "read"} {
		e.expect("p-net reports "+ev, hasEvent(evs, ev), "events %d", len(evs))
	}
	e.expect("Release ends the AR at p-net", e.eventually(dev, 5*time.Second, named("release", "closed")), "")
	e.oracles(stop())
}

// apiIOLink is the API of IO-Link (0x4E01), the non-zero API of the
// p-net scenario.
const apiIOLink = 0x4E01

// TestPnetAPI: go-profinet as IO-Controller of p-net with the IO module's
// submodule in API 0x4E01 and the rest in API 0 (pnet-model-api.json).
// p-net, built with PNET_MAX_API=2 (profinet-interop v0.12.0), creates the
// API the Connect expects (pf_cmdev.c, pf_cmdev_exp_apis_configure) and
// checks the API of every Read and Write against its APIs (pf_cmrpc.c:
// invalid area/API, 0xB4, for one it does not have). Its sample
// application keys its records by slot and subslot, not by API.
func TestPnetAPI(t *testing.T) {
	e := newEnv(t)
	dev := pnet(e, "pnet-api")
	stop := e.capture(dev, "pnet-api.pcap")
	at := func(rec string) string { return fmt.Sprintf("%#x@%s", apiIOLink, rec) }
	out := e.otf("ctrl", 2, 90*time.Second, "controller", "-station", "pnet-api", "-model", "/otfnode-testdata/pnet-model-api.json",
		"-param", "1:1:123:01020304", "-read", at("1:1:123"),
		"-write", at("1:1:124:0a0b0c0d"), "-read", at("1:1:124"),
		"-implicit", "0:1:0xF821", "-read", "0:1:0xF821", "-read", "0:1:0xE001", "-read", at("1:1:0xF000"),
		"-read", at("1:1:0xC001"), "-read", at("1:1:0x8001"), "-read", "1:1:0xC001", "-read", "1:1:0x8001",
		"-output", "1:1:0:5a", "-output", "2:1:0:1122334455667788", "-duration", "4s")
	r := report(t, out)
	e.expect("Connect with a submodule in API 0x4E01 (two APIs in the expected configuration and the IOCRs), PrmEnd, ApplicationReady", r["running"] == true, "running=%v error=%v", r["running"], r["error"])
	if r["running"] != true {
		return
	}
	recs, _ := r["records"].([]any)
	byKey := map[string]map[string]any{}
	for _, x := range recs {
		m := x.(map[string]any)
		api, _ := m["api"].(float64)
		byKey[fmt.Sprintf("%v %#x/%v/%v/%v", m["op"], uint32(api), m["slot"], m["subslot"], m["index"])] = m
	}
	t.Logf("records %v", byKey)
	e.expect("Parameter write before PrmEnd in API 0x4E01, read back in API 0x4E01", byKey["read 0x4e01/1/1/123"]["data"] == "01020304", "%v", byKey["read 0x4e01/1/1/123"])
	e.expect("Write record in Data in API 0x4E01, read back", byKey["write 0x4e01/1/1/124"]["error"] == nil && byKey["read 0x4e01/1/1/124"]["data"] == "0a0b0c0d", "%v %v", byKey["write 0x4e01/1/1/124"], byKey["read 0x4e01/1/1/124"])
	apis := func(h string) ([]uint32, error) {
		b, err := hex.DecodeString(h)
		if err != nil {
			return nil, err
		}
		blk, _, err := pnio.ReadBlock(b)
		if err != nil {
			return nil, err
		}
		d, err := pnio.DecodeAPIData(blk)
		return d.APIs, err
	}
	impl, _ := r["implicit"].([]any)
	var implicitAPIData string
	if len(impl) == 1 {
		implicitAPIData = str(impl[0].(map[string]any)["data"])
	}
	a, err := apis(implicitAPIData)
	e.expect("APIData (0xF821) by ReadImplicit decoded: APIs 0 and 0x4E01", err == nil && slices.Equal(a, []uint32{0, apiIOLink}), "%v %v %v", a, err, impl)
	a, err = apis(str(byKey["read 0x0/0/1/63521"]["data"]))
	e.expect("APIData (0xF821) in the AR decoded: APIs 0 and 0x4E01", err == nil && slices.Equal(a, []uint32{0, apiIOLink}), "%v %v %v", a, err, byKey["read 0x0/0/1/63521"])
	// RealIdentificationData: 0xE001 for the AR, 0xF000 for the API the
	// read names (Wireshark's pn_io_index table: "RealIdentificationData
	// for one AR", "... for one API").
	ident := func(key string) (map[uint32]string, error) {
		b, err := hex.DecodeString(str(byKey[key]["data"]))
		if err != nil {
			return nil, err
		}
		blk, _, err := pnio.ReadBlock(b)
		if err != nil {
			return nil, err
		}
		d, err := pnio.DecodeIdentificationData(blk)
		out := map[uint32]string{}
		for _, a := range d.APIs {
			for _, sl := range a.Slots {
				for _, sm := range sl.Submodules {
					out[a.API] += fmt.Sprintf("%d/%d:%#x/%#x ", sl.Slot, sm.Subslot, sl.IdentNumber, sm.IdentNumber)
				}
			}
		}
		return out, err
	}
	const ioModule = "1/1:0x32/0x132 "
	ar, err := ident("read 0x0/0/1/57345")
	e.expect("RealIdentificationData for the AR (0xE001) decoded: the IO module in API 0x4E01, the DAP and the echo module in API 0", err == nil && len(ar) == 2 && ar[apiIOLink] == ioModule && strings.Contains(ar[0], "2/1:0x40/0x140"), "%v %v", ar, err)
	one, err := ident("read 0x4e01/1/1/61440")
	e.expect("RealIdentificationData for API 0x4E01 (0xF000) decoded: the IO module alone", err == nil && len(one) == 1 && one[apiIOLink] == ioModule, "%v %v", one, err)
	slot, err := ident("read 0x4e01/1/1/49153")
	e.expect("RealIdentificationData for slot 1 in API 0x4E01 (0xC001) decoded: the IO module alone", err == nil && len(slot) == 1 && slot[apiIOLink] == ioModule, "%v %v", slot, err)
	sub, err := ident("read 0x4e01/1/1/32769")
	e.expect("RealIdentificationData for subslot 1/1 in API 0x4E01 (0x8001) decoded: the IO module alone", err == nil && len(sub) == 1 && sub[apiIOLink] == ioModule, "%v %v", sub, err)
	// The same reads in API 0, which has no submodule at slot 1: p-net
	// answers with a record of no data, not a refusal
	// (pf_put_real_ident_data, src/common/pf_block_writer.c: "Nothing was
	// inserted!! Report a NULL record"). go-profinet's controller returns
	// it as an empty record.
	for _, k := range []string{"read 0x0/1/1/49153", "read 0x0/1/1/32769"} {
		what := "slot 1 (0xC001)"
		if strings.HasSuffix(k, "32769") {
			what = "subslot 1/1 (0x8001)"
		}
		e.expect("RealIdentificationData in API 0 for "+what+", where API 0 has no submodule: answered with no record data",
			byKey[k] != nil && byKey[k]["error"] == nil && byKey[k]["data"] == "", "%v", byKey[k])
	}
	stats, _ := r["stats"].(map[string]any)
	cons, _ := stats["Consumer"].(map[string]any)
	prov, _ := stats["Provider"].(map[string]any)
	e.expect("Cyclic data with submodules of two APIs", cons["Received"].(float64) > 100 && cons["Malformed"] == 0.0 && cons["Expired"] == 0.0 && prov["Sent"].(float64) > 100 && prov["SendErrors"] == 0.0, "%v %v", cons, prov)
	in, _ := r["inputs"].(map[string]any)
	// The IO module's input in API 0x4E01: p-net's sample application
	// counts its one octet up at each data update (samples/pn_dev/app_data.c,
	// app_data_get_input_data: inputdata[0] = counter++, bit 7 the button)
	// and sets its IOPS good, so the data go-profinet consumes changes.
	io, _ := in["1:1"].(map[string]any)
	values, _ := io["values"].(float64)
	e.expect("Inputs of the submodule in API 0x4E01 (slot 1, subslot 1): IOPS good, one octet, changing while the AR runs",
		io != nil && io["iops"] == 128.0 && len(str(io["data"])) == 2 && values > 1, "%v", io)
	echo, _ := in["2:1"].(map[string]any)
	e.expect("Echo module (API 0) returns our outputs next to a submodule of API 0x4E01", echo != nil && echo["iops"] == 128.0 && echo["data"] != "0000000000000000", "%v", echo)
	e.expect("Release ends the AR at p-net", e.eventually(dev, 5*time.Second, named("release", "closed")), "")
	pcap := stop()
	e.oracles(pcap)
	// The values tshark decodes from the record requests and responses of
	// indexes 123 and 124 (the parameter write, the Write in Data and the
	// reads): each IODHeader names API 0x4E01, slot 1, subslot 1.
	fr := e.tsharkFields(pcap, "pn_io.index == 0x007b || pn_io.index == 0x007c", "pn_io.api", "pn_io.slot_nr", "pn_io.subslot_nr")
	e.expect("tshark fields: records 123 and 124 written and read in API 0x00004e01, slot 1, subslot 1", len(fr) >= 8 && !slices.ContainsFunc(fr, func(f fieldFrame) bool {
		return !allEqual(f.Fields["pn_io.api"], "0x00004e01") || !allEqual(f.Fields["pn_io.slot_nr"], "0x0001") || !allEqual(f.Fields["pn_io.subslot_nr"], "0x0001")
	}), "%+v", fr)
	// The Connect request: its expected configuration and IOCRs name both
	// APIs.
	fr = e.tsharkFields(pcap, "dcerpc.pkt_type == 0 && dcerpc.opnum == 0 && pn_io.iocr_type", "pn_io.api")
	// The identification requests: tshark decodes the header's API of each.
	idr := e.tsharkFields(pcap, "dcerpc.pkt_type == 0 && (pn_io.index == 0xc001 || pn_io.index == 0x8001)", "pn_io.api", "pn_io.index")
	reqs := map[string]bool{}
	for _, f := range idr {
		reqs[strings.Join(f.Fields["pn_io.api"], ",")+" "+strings.Join(f.Fields["pn_io.index"], ",")] = true
	}
	e.expect("tshark fields: the 0xC001 and 0x8001 requests in APIs 0x00004e01 and 0", len(idr) == 4 && reqs["0x00004e01 0xc001"] && reqs["0x00004e01 0x8001"] && reqs["0x00000000 0xc001"] && reqs["0x00000000 0x8001"], "%v %+v", reqs, idr)
	e.expect("tshark fields: the Connect request names APIs 0x00000000 and 0x00004e01", len(fr) == 1 &&
		slices.Contains(fr[0].Fields["pn_io.api"], "0x00004e01") && slices.Contains(fr[0].Fields["pn_io.api"], "0x00000000"), "%+v", fr)

	// A Read in an API p-net does not have, in an AR of its own and not
	// captured: p-net answers it with an RPC response without NDR data
	// (no PNIOStatus), which tshark reports as malformed. Its
	// pf_cmrpc_rm_read_ind sets "invalid area/API" (0xB4) for it, but
	// only the branch of a valid request writes the PNIOStatus into the
	// response.
	out = e.otf("ctrl-api", 2, 90*time.Second, "controller", "-station", "pnet-api", "-model", "/otfnode-testdata/pnet-model-api.json",
		"-read", "0x4E02@1:1:123", "-duration", "1s")
	r = report(t, out)
	recs, _ = r["records"].([]any)
	var bad map[string]any
	if len(recs) == 1 {
		bad = recs[0].(map[string]any)
	}
	if strings.Contains(str(bad["error"]), "NDR response of 0 octets") {
		e.result.deviation("Read in an API the device does not have (0x4E02)",
			"p-net answers with an RPC response without NDR data, no PNIOStatus (pf_cmrpc.c, pf_cmrpc_rm_read_ind: the invalid area/API branch, 0xB4, writes no response); go-profinet reports it as malformed: "+str(bad["error"]))
	} else {
		e.expect("Read in an API the device does not have (0x4E02): refused", strings.HasPrefix(str(bad["status"]), "DE 80 B4"), "%v", bad)
	}
}

// TestPnetReparameterize: go-profinet's controller tries to
// re-parameterize p-net in Data (PrmBegin, a write, PrmEnd). p-net (the
// pinned tree) answers any DControl whose ControlCommand is not PrmEnd
// with DD 81 14 08 (faulty IODControlReq, ControlCommand), so its
// parameter begin-end machine is never reached: not applicable, and the
// AR must run on with the old value.
func TestPnetReparameterize(t *testing.T) {
	e := newEnv(t)
	dev := pnet(e, "pnet-dut")
	stop := e.capture(dev, "pnet-reparameterize.pcap")
	out := e.otf("ctrl", 2, 90*time.Second, "controller", "-station", "pnet-dut", "-model", "/otfnode-testdata/pnet-model.json",
		"-param", "1:1:123:01020304", "-reparam", "1:1:123:05060708", "-read", "1:1:123", "-duration", "2s")
	r := report(t, out)
	if r["running"] != true {
		t.Fatalf("not running: %v", r["error"])
	}
	var re, rd map[string]any
	for _, x := range r["records"].([]any) {
		m := x.(map[string]any)
		switch m["op"] {
		case "reparameterize":
			re = m
		case "read":
			rd = m
		}
	}
	if re != nil && re["error"] == nil {
		e.expect("Re-parameterization in Data (p-net)", rd != nil && rd["data"] == "05060708", "%v %v", re, rd)
	} else {
		e.result.na("Re-parameterization in Data (p-net)", "p-net refuses PrmBegin: every DControl but PrmEnd is answered DD 81 14 08 (pf_cmrpc.c checks ControlCommand == PrmEnd); "+str(re["error"]))
		e.expect("A refused PrmBegin leaves the AR running with its parameters (p-net)", re != nil && re["state"] == "Running" && rd != nil && rd["data"] == "01020304",
			"%v %v", re, rd)
	}
	e.oracles(stop())
}

// TestPnetLegacyAndAdvanced connects in both startup modes.
func TestPnetStartupModes(t *testing.T) {
	e := newEnv(t)
	pnet(e, "pnet-dut")
	for _, mode := range []string{"legacy", "advanced"} {
		args := []string{"controller", "-station", "pnet-dut", "-model", "/otfnode-testdata/pnet-model.json", "-duration", "1s"}
		if mode == "advanced" {
			args = append(args, "-advanced")
		}
		r := report(t, e.otf("ctrl-"+mode, 2, 60*time.Second, args...))
		e.expect("Startup "+mode+" (RTClass "+map[string]string{"legacy": "1", "advanced": "2"}[mode]+")", r["running"] == true, "%v", r["error"])
	}
	// A 1 ms cycle (reduction ratio 1).
	r := report(t, e.otf("ctrl-1ms", 2, 60*time.Second, "controller", "-station", "pnet-dut", "-model", "/otfnode-testdata/pnet-model.json", "-rr", "1", "-dhf", "50", "-duration", "3s"))
	e.expect("1 ms cycle", r["running"] == true && r["state"] == "Running", "%v %v %v", r["running"], r["state"], r["stats"])
}

// TestPnetAlarms: p-net raises a process alarm and a diagnosis (its
// button 2); the controller receives and acknowledges them.
func TestPnetAlarms(t *testing.T) {
	e := newEnv(t)
	dev := pnet(e, "pnet-dut")
	ctrl := e.startOTF("ctrl", 2, "controller", "-station", "pnet-dut", "-model", "/otfnode-testdata/pnet-model.json", "-duration", "25s", "-wait-alarms", "2")
	e.waitEvent(ctrl, 60*time.Second, "Running", func(m map[string]any) bool { return m["event"] == "state" && m["to"] == "Running" })
	time.Sleep(time.Second)
	// Button 2 steps through process alarm, diagnosis add, update and
	// removal, logbook entry, ... (one action per press).
	for range 4 {
		e.exec(dev, "profinet-interop", "button2")
		time.Sleep(1500 * time.Millisecond)
	}
	r := e.waitEvent(ctrl, 40*time.Second, "report", func(m map[string]any) bool { return m["event"] == "report" })
	al, _ := r["alarms"].([]any)
	var types []string
	for _, a := range al {
		types = append(types, str(a.(map[string]any)["type"]))
	}
	joined := strings.Join(types, ",")
	e.expect("Process alarm received and acknowledged", strings.Contains(joined, "Process"), "alarms %v", types)
	e.expect("Diagnosis alarm received and acknowledged", strings.Contains(joined, "Diagnosis"), "alarms %v", types)
	e.expect("p-net confirms the AlarmAck", e.eventually(dev, 5*time.Second, named("alarm-ack-confirmed", "alarm-confirmed")), "")
	e.expect("AR survives the alarms", r["state"] == "Running", "%v", r["state"])
}

// TestPnetDCP: go-profinet's DCP requester against p-net's responder.
func TestPnetDCP(t *testing.T) {
	e := newEnv(t)
	dev := pnet(e, "pnet-dut")
	ids := last(jsonLines(e.otf("ident", 3, time.Minute, "dcp", "identify")), "dcp")
	devs, _ := ids["devices"].([]any)
	found := false
	for _, d := range devs {
		m := d.(map[string]any)
		if m["nameOfStation"] == "pnet-dut" && m["vendorId"] == 1171.0 && m["deviceId"] == 2.0 {
			found = true
		}
	}
	e.expect("DCP Identify all", found, "%v", devs)
	get := last(jsonLines(e.otf("get", 3, time.Minute, "dcp", "-station", "pnet-dut", "get")), "dcp")
	id, _ := get["identity"].(map[string]any)
	e.expect("DCP Get (all blocks)", get["error"] == nil && id["nameOfStation"] == "pnet-dut", "%v", get)
	set := last(jsonLines(e.otf("setname", 3, time.Minute, "dcp", "-station", "pnet-dut", "set-name", "pnet-renamed")), "dcp")
	e.expect("DCP Set NameOfStation (temporary)", set["error"] == nil, "%v", set)
	ids = last(jsonLines(e.otf("ident2", 3, time.Minute, "dcp", "-station", "pnet-renamed", "identify")), "dcp")
	devs, _ = ids["devices"].([]any)
	e.expect("DCP Identify by the new name", len(devs) == 1, "%v", devs)
	back := last(jsonLines(e.otf("setname2", 3, time.Minute, "dcp", "-station", "pnet-renamed", "set-name", "pnet-dut")), "dcp")
	e.expect("DCP Set NameOfStation back", back["error"] == nil, "%v", back)
	sig := last(jsonLines(e.otf("signal", 3, time.Minute, "dcp", "-station", "pnet-dut", "signal")), "dcp")
	e.expect("DCP Signal", sig["error"] == nil, "%v", sig)
	time.Sleep(time.Second)
	e.expect("p-net flashes its LED on Signal", hasEvent(e.events(dev), "signal"), "")
	ip := last(jsonLines(e.otf("setip", 3, time.Minute, "dcp", "-station", "pnet-dut", "set-ip", e.ip(11)+"/24")), "dcp")
	e.expect("DCP Set IP (temporary)", ip["error"] == nil, "%v", ip)
	get = last(jsonLines(e.otf("get2", 3, time.Minute, "dcp", "-station", "pnet-dut", "get")), "dcp")
	id, _ = get["identity"].(map[string]any)
	ipm, _ := id["ip"].(map[string]any)
	e.expect("DCP Get reflects the new IP", str(ipm["Addr"]) == e.ip(11), "%v", id["ip"])
	rst := last(jsonLines(e.otf("reset", 3, time.Minute, "dcp", "-station", "pnet-dut", "reset")), "dcp")
	e.expect("DCP ResetToFactory (communication)", rst["error"] == nil, "%v", rst)
	time.Sleep(time.Second)
	ids = last(jsonLines(e.otf("ident3", 3, time.Minute, "dcp", "identify")), "dcp")
	devs, _ = ids["devices"].([]any)
	nameless := false
	for _, d := range devs {
		if m := d.(map[string]any); m["nameOfStation"] == "" && m["vendorId"] == 1171.0 {
			nameless = true
		}
	}
	e.expect("Reset clears the station name", nameless, "%v", devs)
}

// TestPnetLLDP: go-profinet's LLDP agent receives p-net's announcements.
func TestPnetLLDP(t *testing.T) {
	e := newEnv(t)
	pnet(e, "pnet-dut")
	if !e.forwardLLDP() {
		e.result.na("LLDP neighbor (p-net)", "the Docker bridge does not forward 01:80:C2:00:00:0E and its group_fwd_mask cannot be set here")
		t.Skip("bridge does not forward LLDP")
	}
	l := last(jsonLines(e.otf("lldp", 3, time.Minute, "lldp", "-wait", "12s")), "lldp")
	ns, _ := l["neighbors"].([]any)
	ok := false
	for _, n := range ns {
		m := n.(map[string]any)
		if strings.HasPrefix(str(m["port"]), "port-001") {
			ok = true
			e.expect("LLDP PNIO PortStatus TLV", m["portStatus"] != nil, "%v", m)
			e.expect("LLDP PNIO ChassisMAC TLV", m["chassisMac"] != nil, "%v", m)
		}
	}
	e.expect("LLDP neighbor (p-net)", ok, "%v", ns)
}

// TestPnetConfigurationMismatch: negative tests of the expected
// configuration. A module p-net does not have in slot 2: the p-net sample
// application plugs whatever module the controller expects (it logs
// "unknown") and reports no ModuleDiff, so the AR runs; this is recorded as
// p-net's behaviour. A model with another DeviceID: the controller must
// refuse the device before it connects.
func TestPnetConfigurationMismatch(t *testing.T) {
	e := newEnv(t)
	pnet(e, "pnet-dut")
	b, err := os.ReadFile(filepath.Join(testdata, "pnet-model.json"))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, edit func(m map[string]any)) string {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		edit(m)
		out, _ := json.Marshal(m)
		if err := os.WriteFile(filepath.Join(e.share, name), out, 0o644); err != nil {
			t.Fatal(err)
		}
		return "/share/" + name
	}
	wrongModule := write("wrong-module.json", func(m map[string]any) {
		m["slots"].([]any)[1].(map[string]any)["module"].(map[string]any)["identNumber"] = 0x41
	})
	wrongDevice := write("wrong-device.json", func(m map[string]any) {
		m["identity"].(map[string]any)["deviceId"] = 0x77
	})
	e.result.peer("p-net", image("pnet"), "device")
	r := report(t, e.otf("module", 2, 90*time.Second, "controller", "-station", "pnet-dut", "-model", wrongModule, "-duration", "1s"))
	e.expect("Unexpected module in slot 2: p-net plugs it (no ModuleDiff), the AR runs", r["running"] == true && r["moduleDiff"] == nil, "running=%v diff=%v", r["running"], r["moduleDiff"])
	r = report(t, e.otf("device", 2, 90*time.Second, "controller", "-station", "pnet-dut", "-model", wrongDevice, "-timeout", "5s"))
	e.expect("Model of another DeviceID: the controller refuses the device", r["running"] == false && strings.Contains(str(r["error"]), "device"), "running=%v error=%v", r["running"], r["error"])
}

// allEqual reports whether vs has values and every one is v.
func allEqual(vs []string, v string) bool {
	return len(vs) > 0 && !slices.ContainsFunc(vs, func(s string) bool { return s != v })
}
