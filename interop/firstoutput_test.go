// SPDX-License-Identifier: MIT

//go:build interop

package interop

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The first-output campaign (docs/research/FIRST-OUTPUT-DELAY.md): the
// controller starts its output frames late, a configurable time after the
// ApplicationReady, as CODESYS did in issue #148; the devices are p-net,
// pnio-rs. The data hold time is
// 8 ms × 32 = 256 ms (otfnode's defaults: send clock 1 ms, reduction ratio
// 8, data hold factor 32), the CM activity timeout 10 s (the controller's
// default, CMIActivityTimeoutFactor 100). go-profinet's own device is
// covered by the in-memory tests (controller/firstoutput_test.go): in the
// matrix it would count as a peer. Only the go-profinet controller
// can hold its outputs back (an unexported hook), so the reverse direction,
// an independent controller that starts late against go-profinet's device,
// is not covered.

// foCase is one delay of the sweep.
type foCase struct {
	name  string
	delay time.Duration
	// records reads records while the outputs are held back.
	records bool
}

var foCases = []foCase{
	{"4xDHT", time.Second, false},
	{"12xDHT-records", 3 * time.Second, true},
	{"beyond-CMI", 12 * time.Second, false},
}

// foTiming is what the capture shows of one AR: the times, relative to the
// device's ApplicationReady request, of the controller's confirmation and
// of the first cyclic frame of each side.
type foTiming struct {
	appReady, confirm, firstOutput, firstInput float64 // seconds; -1: none
	// abort is the device's first alarm frame before the controller's
	// Release (an RTA ERR when it aborts).
	abort           float64
	outputs, inputs int
}

func (t foTiming) String() string {
	f := func(v float64) string {
		if v < 0 {
			return "none"
		}
		return fmt.Sprintf("%.3f s", v)
	}
	return fmt.Sprintf("ApplicationReady confirmed after %s; first output frame %s, first input frame %s, first alarm frame of the device %s after the ApplicationReady (%d output, %d input frames)",
		f(t.confirm), f(t.firstOutput), f(t.firstInput), f(t.abort), t.outputs, t.inputs)
}

// foTimes reads the timing from a capture: ctrl and dev are the MAC
// addresses of the two sides.
func (e *env) foTimes(pcap, ctrl, dev string) foTiming {
	t := foTiming{appReady: -1, confirm: -1, firstOutput: -1, firstInput: -1, abort: -1}
	when := func(f fieldFrame) float64 {
		if v := f.Fields["frame.time_epoch"]; len(v) == 1 {
			x, _ := strconv.ParseFloat(v[0], 64)
			return x
		}
		return -1
	}
	release := -1.0
	for _, f := range e.tsharkFields(pcap, "pn_io.block_type == 0x0112 || pn_io.block_type == 0x8112 || pn_io.block_type == 0x0114", "frame.time_epoch", "pn_io.block_type") {
		bt := f.Fields["pn_io.block_type"]
		switch {
		case len(bt) > 0 && bt[0] == "0x0114" && release < 0:
			release = when(f)
		case len(bt) > 0 && bt[0] == "0x0112" && t.appReady < 0:
			t.appReady = when(f)
		case len(bt) > 0 && bt[0] == "0x8112" && t.confirm < 0:
			t.confirm = when(f)
		}
	}
	if t.appReady < 0 {
		return t
	}
	if t.confirm >= 0 {
		t.confirm -= t.appReady
	}
	// Cyclic frames (below 0xF800) and the alarm frames (0xFC01, 0xFE01).
	for _, f := range e.tsharkFields(pcap, "pn_rt.frame_id < 0xf800 || pn_rt.frame_id == 0xfc01 || pn_rt.frame_id == 0xfe01", "frame.time_epoch", "eth.src", "pn_rt.frame_id") {
		src := f.Fields["eth.src"]
		at := when(f) - t.appReady
		// tshark prints the FrameID in decimal.
		var id uint64
		if v := f.Fields["pn_rt.frame_id"]; len(v) == 1 {
			id, _ = strconv.ParseUint(v[0], 0, 16)
		}
		alarm := id >= 0xf800
		switch {
		case alarm:
			// p-net confirms the Release with an RTA ERR too: only an
			// alarm before the controller's Release counts.
			if len(src) == 1 && strings.EqualFold(src[0], dev) && at > 0 && t.abort < 0 && (release < 0 || when(f) < release) {
				t.abort = at
			}
		case len(src) == 1 && strings.EqualFold(src[0], ctrl):
			t.outputs++
			if t.firstOutput < 0 {
				t.firstOutput = at
			}
		case len(src) == 1 && strings.EqualFold(src[0], dev):
			t.inputs++
			if t.firstInput < 0 {
				t.firstInput = at
			}
		}
	}
	return t
}

// foRun runs the controller against station with the case's delay and
// returns its report and the timing of the capture.
func (e *env) foRun(dev, devMAC, station, model string, c foCase, extra ...string) (map[string]any, foTiming) {
	file := "first-output-" + c.name + ".pcap"
	stop := e.capture(dev, file)
	args := []string{"controller", "-station", station, "-model", model, "-first-output-delay", c.delay.String(),
		"-duration", (c.delay + 3*time.Second).String()}
	args = append(args, extra...)
	if c.records {
		args = append(args, "-im0", "-read", "0:1:0xAFF0", "-read", "0:1:0xAFF0", "-read", "0:1:0xAFF0")
	}
	r := report(e.t, e.otf("ctrl-"+c.name, 2, c.delay+2*time.Minute, args...))
	pcap := stop()
	return r, e.foTimes(pcap, e.mac(2), devMAC)
}

// foStats returns the controller's connection and abort counts.
func foStats(r map[string]any) (connects, aborts float64) {
	s, _ := r["stats"].(map[string]any)
	connects, _ = s["Connects"].(float64)
	aborts, _ = s["Aborts"].(float64)
	return connects, aborts
}

// foSurvived: the controller connected once, nothing aborted the AR and it
// still runs at the end.
func foSurvived(r map[string]any) bool {
	connects, aborts := foStats(r)
	return r["running"] == true && connects == 1 && aborts == 0 && r["state"] == "Running" && r["lastError"] == nil
}

func foDetail(r map[string]any, tm foTiming) string {
	connects, aborts := foStats(r)
	return fmt.Sprintf("running=%v state=%v connects=%v aborts=%v lastError=%v; %s", r["running"], r["state"], connects, aborts, r["lastError"], tm)
}

// foRecords: every record read while the outputs were held back was
// answered.
func foRecords(r map[string]any) bool {
	recs, _ := r["records"].([]any)
	for _, x := range recs {
		if m, _ := x.(map[string]any); m == nil || m["error"] != nil {
			return false
		}
	}
	_, im0 := r["im0"].(map[string]any)
	return len(recs) == 3 && im0
}

// foCMIAbort: the device aborted the AR with "CM initiator activity
// timeout" (ERR-RTA, CF 81 FD 06) about the activity timeout (10 s) after
// the ApplicationReady, before any output frame, and the controller
// connected again.
func foCMIAbort(r map[string]any, tm foTiming) bool {
	connects, aborts := foStats(r)
	return strings.Contains(str(r["lastError"]), "CF 81 FD 06") && aborts >= 1 && connects >= 2 &&
		tm.abort > 9.8 && tm.abort < 10.5 && (tm.firstOutput < 0 || tm.firstOutput > tm.abort)
}

// foExpect checks one case: within the activity timeout the AR survives
// the late outputs; beyond it the device either aborts at the activity
// timeout (cmiAbort) or keeps the AR.
func (e *env) foExpect(peer string, c foCase, r map[string]any, tm foTiming, aborted, cmiAbort bool, detail string) {
	what := fmt.Sprintf("%s, first output %s after the ApplicationReady (%s)", peer, c.delay, c.name)
	if c.delay >= 10*time.Second && cmiAbort {
		e.expect(what+": the device aborts the AR at the CM activity timeout (10 s), before any output frame", foCMIAbort(r, tm), "%s", detail)
		return
	}
	e.expect(what+": the capture shows the delay", foHeld(tm, c.delay), "%s", detail)
	e.expect(what+": the AR survives", foSurvived(r) && !aborted && tm.abort < 0, "%s", detail)
	if c.records {
		e.expect(what+": the records read while the outputs are held back are answered", foRecords(r), "%v", r["records"])
	}
}

// foHeld: the capture shows the first output frame no earlier than the
// delay after the ApplicationReady (less 50 ms for the capture's and the
// scheduler's clocks), and some output frames after it.
func foHeld(tm foTiming, delay time.Duration) bool {
	return tm.firstOutput >= delay.Seconds()-0.05 && tm.outputs > 0
}

// TestFirstOutputPnet: go-profinet's controller starts its outputs late
// against p-net.
func TestFirstOutputPnet(t *testing.T) {
	e := newEnv(t)
	dev := pnet(e, "pnet-dut")
	devMAC := str(e.waitEvent(dev, 30*time.Second, "start", named("start"))["mac"])
	for _, c := range foCases {
		mark := len(e.events(dev))
		r, tm := e.foRun(dev, devMAC, "pnet-dut", "/otfnode-testdata/pnet-model.json", c, "-output", "1:1:0:5a")
		evs := e.events(dev)[mark:]
		// p-net reports an ABORT event at the end of every AR, the
		// controller's Release included: one before the Release is an abort.
		aborted := false
		var names []string
		for _, ev := range evs {
			names = append(names, str(ev["event"]))
		}
		for _, name := range names {
			if name == "release" {
				break
			}
			aborted = aborted || name == "abort"
		}
		detail := foDetail(r, tm) + fmt.Sprintf("; p-net events %v", names)
		e.foExpect("p-net", c, r, tm, aborted, true, detail)
	}
}

// TestFirstOutputPnioRs: the same against pnio-rs (advanced startup).
func TestFirstOutputPnioRs(t *testing.T) {
	e := newEnv(t)
	img := image("pnio-rs")
	e.result.peer("pnio-rs", img, "device")
	dev := e.start("pniors", img, 30, "device", "--station", "pnio-dut")
	devMAC := str(e.waitEvent(dev, 30*time.Second, "start", named("start"))["mac"])
	e.waitEvent(dev, 30*time.Second, "Idle", func(m map[string]any) bool { return m["event"] == "ar-state" })
	for _, c := range foCases {
		mark := len(e.events(dev))
		r, tm := e.foRun(dev, devMAC, "pnio-dut", "/gsdml-testdata/pnio-rs_sample-16real-32bool.xml", c, "-advanced", "-output", "4:1:0:a5a5a5a5")
		var states []string
		for _, ev := range e.events(dev)[mark:] {
			if ev["event"] == "ar-state" {
				states = append(states, str(ev["state"]))
			}
		}
		detail := foDetail(r, tm) + fmt.Sprintf("; pnio-rs AR states %v", states)
		// pnio-rs keeps the AR beyond the activity timeout: it does not
		// bound the wait for the first output frame (observed, 0.1.0).
		e.foExpect("pnio-rs", c, r, tm, false, false, detail)
	}
}
