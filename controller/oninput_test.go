// SPDX-License-Identifier: MIT

package controller

import (
	"bytes"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/internal/leakcheck"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rt"
)

// appHoldOnInput is an OnInput that does not return before gate closes.
func appHoldOnInput(gate <-chan struct{}) { <-gate }

// TestOnInput: OnInput is called for other input data, with Input
// returning it, not while the frames repeat it, and when the AR ended,
// with the inputs' IOPS bad.
func TestOnInput(t *testing.T) {
	type seen struct {
		data []byte
		iops uint8
	}
	n := newNet(t)
	c, _ := n.controller()
	dev, _ := n.device(devIP)
	calls := make(chan seen, 256)
	ready := make(chan struct{})
	var cd *Device
	cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel(), DataHoldFactor: 1000, WatchdogFactor: 1000, OnInput: func() {
		<-ready
		b, iops, _ := cd.Input(1, 1)
		calls <- seen{b, iops}
	}})
	if err != nil {
		t.Fatal(err)
	}
	close(ready)
	waitState(t, cd, StateRunning, rowsBound)
	want := func(what string, data []byte, iops uint8) {
		t.Helper()
		for end := time.After(rowsBound); ; {
			select {
			case s := <-calls:
				if s.iops == iops && bytes.Equal(s.data, data) {
					return
				}
			case <-end:
				t.Fatalf("%s: no OnInput with % x %#x", what, data, iops)
			}
		}
	}
	v := []byte{1, 2, 3, 4, 5, 6, 7, 8}
	if err := dev.SetInput(1, 1, v, pnio.IOxSGood); err != nil {
		t.Fatal(err)
	}
	want("other data", v, pnio.IOxSGood)
	if err := dev.SetInput(1, 1, v, pnio.IOxSBad); err != nil {
		t.Fatal(err)
	}
	want("other IOPS", v, pnio.IOxSBad)
	if err := dev.SetInput(1, 1, v, pnio.IOxSGood); err != nil {
		t.Fatal(err)
	}
	want("IOPS good again", v, pnio.IOxSGood)

	// The same data again: once the frames repeat, no call is added.
	total := func() uint64 { s := cd.Stats().OnInput; return s.Delivered + s.Dropped }
	frames := func(k uint64) {
		from := cd.Stats().Consumer.Received
		eventually(t, rowsBound, "input frames", func() bool { return cd.Stats().Consumer.Received >= from+k })
	}
	frames(3)
	before := total()
	frames(5)
	if got := total(); got != before {
		t.Fatalf("%d calls while the inputs repeat", got-before)
	}

	if err := cd.Close(); err != nil {
		t.Fatal(err)
	}
	want("the AR's end", v, pnio.IOxSBad)
}

// TestStoreInputsChanged: what makes OnInput due, frame by frame.
func TestStoreInputsChanged(t *testing.T) {
	k := subKey{1, 1}
	out := subKey{2, 1}
	d := &Device{inputs: map[subKey]*ioData{k: {data: make([]byte, 2)}}, iocs: map[subKey]uint8{}}
	a := &arState{proper: map[subKey]bool{k: true}, inLayout: rt.Layout{
		Objects: []rt.Object{{Slot: 1, Subslot: 1, Offset: 0, Length: 2}}, IOCS: []rt.Status{{Slot: out.slot, Subslot: out.subslot, Offset: 3}}}}
	const run = rt.DefaultDataStatus
	for _, tc := range []struct {
		what string
		c    []byte
		s    rt.DataStatus
		want bool
	}{
		{"the first frame", []byte{0, 0, 0, 0}, run, true},
		{"the same", []byte{0, 0, 0, 0}, run, false},
		{"data", []byte{0, 1, 0, 0}, run, true},
		{"IOPS", []byte{0, 1, 0x80, 0}, run, true},
		{"IOCS", []byte{0, 1, 0x80, 0x80}, run, true},
		{"the same again", []byte{0, 1, 0x80, 0x80}, run, false},
		{"STOP", []byte{0, 1, 0x80, 0x80}, run &^ rt.ProviderRun, true},
		{"RUN", []byte{0, 1, 0x80, 0x80}, run, true},
		{"station problem", []byte{0, 1, 0x80, 0x80}, run &^ rt.StationOK, true},
		{"backup without data", []byte{9, 9, 0, 0}, rt.ProviderRun, true},
		{"backup without data again", []byte{8, 8, 0, 0}, rt.ProviderRun, false},
	} {
		if got := d.storeInputs(a, tc.c, tc.s); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.what, got, tc.want)
		}
	}
	if b, iops, _ := d.Input(1, 1); !bytes.Equal(b, []byte{0, 1}) || iops != pnio.IOxSGood {
		t.Fatalf("input % x %#x", b, iops)
	}
}

// TestInputFrameAfterTeardown: a frame that was being handled when the AR
// ended does not make the inputs' IOPS good again, nor OnInput due.
func TestInputFrameAfterTeardown(t *testing.T) {
	n := newNet(t)
	c, _ := n.controller()
	n.device(devIP)
	cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel()})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, cd, StateRunning, rowsBound)
	cd.mu.Lock()
	a := cd.ar
	cd.mu.Unlock()
	if a == nil {
		t.Fatal("no AR")
	}
	frame := bytes.Repeat([]byte{pnio.IOxSGood}, int(a.inLayout.DataLength))
	if err := cd.Close(); err != nil {
		t.Fatal(err)
	}
	if cd.storeInputs(a, frame, rt.DefaultDataStatus&^rt.StationOK) {
		t.Fatal("a frame of an ended AR makes OnInput due")
	}
	if _, iops, _ := cd.Input(1, 1); iops != pnio.IOxSBad {
		t.Fatalf("IOPS %#x after the AR ended", iops)
	}
}

// TestOnInputBlockedAcrossReconnects (C1, C5, C6, C11): while OnInput
// blocks, the device reconnects, its inputs are stored and OnState is
// called; the blocked call stays the only one, and the changes are merged
// into one call and counted. Close abandons it within its bound and
// nothing else is left.
func TestOnInputBlockedAcrossReconnects(t *testing.T) {
	before := leakcheck.Snapshot()
	gate, in := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	isCallback := func(g leakcheck.Goroutine) bool { return strings.Contains(g.Stack, "controller.appHoldOnInput") }
	var calls, states atomic.Int32
	t.Run("reconnects", func(t *testing.T) {
		defer func() {
			if t.Failed() {
				release()
			}
		}()
		c, c1, _, d1, _ := ctrlTwo(t, func(*Config) {}, DeviceConfig{
			OnState: func(State, State, error) { states.Add(1) },
			OnInput: func() {
				if calls.Add(1) == 1 {
					close(in)
				}
				appHoldOnInput(gate)
			}}, DeviceConfig{})
		entered(t, in, "OnInput")
		for i := range 4 {
			was := states.Load()
			if ok, st := restarts(c1, d1); !ok {
				t.Fatalf("generation %d: no reconnect while OnInput blocks: in %s", i, st)
			}
			v := []byte{byte(i), 2, 3, 4, 5, 6, 7, 8}
			if err := d1.SetInput(1, 1, v, pnio.IOxSGood); err != nil {
				t.Fatal(err)
			}
			eventually(t, rowsBound, "the input", func() bool { b, _, _ := c1.Input(1, 1); return bytes.Equal(b, v) })
			eventually(t, rowsBound, "OnState", func() bool { return states.Load() > was })
		}
		if _, cbs := leakcheck.Abandoned(before, 0, isCallback); len(cbs) != 1 {
			t.Fatalf("%d goroutines in OnInput", len(cbs))
		}
		if s := c1.Stats().OnInput; s.Dropped == 0 || s.Delivered != 0 || s.Abandoned != 0 {
			t.Fatalf("OnInput %+v while it blocks", s)
		}
		start := time.Now()
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 50*time.Millisecond+2*time.Second {
			t.Fatalf("Close took %s", took)
		}
		if s := c1.Stats().OnInput; s.Abandoned != 1 {
			t.Fatalf("OnInput after Close %+v, want the call abandoned", s)
		}
	})
	if leaked, cbs := leakcheck.Abandoned(before, leakcheck.Grace, isCallback); len(leaked) != 0 || len(cbs) != 1 {
		release()
		t.Fatalf("after Close: %d callbacks, leaked %s", len(cbs), leakcheck.Report(leaked))
	}
	release()
	if left := leakcheck.Wait(before, leakcheck.Grace); len(left) != 0 {
		t.Fatalf("after OnInput returned: %s", leakcheck.Report(left))
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("%d calls, want none after Close", n)
	}
}

// TestCloseFromOnInput (C2, C4): OnInput may use the device and close it
// or its controller, which does not wait for the call it is made from.
func TestCloseFromOnInput(t *testing.T) {
	const closeTimeout = 5 * time.Second
	for _, which := range []string{"Device", "Controller"} {
		t.Run(which, func(t *testing.T) {
			n := newNet(t)
			c, _ := n.controller(func(cfg *Config) { cfg.CloseTimeout = closeTimeout })
			n.device(devIP)
			ready, returned := make(chan struct{}), make(chan time.Duration, 1)
			var once sync.Once
			var cd *Device
			cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel(), OnInput: func() {
				once.Do(func() {
					<-ready
					_, _, _ = cd.Input(1, 1)
					_ = cd.SetOutput(2, 1, make([]byte, 4), pnio.IOxSGood)
					_, _ = cd.State()
					_ = cd.Stats()
					start := time.Now()
					if which == "Device" {
						_ = cd.Close()
					} else {
						_ = c.Close()
					}
					returned <- time.Since(start)
				})
			}})
			if err != nil {
				t.Fatal(err)
			}
			close(ready)
			select {
			case took := <-returned:
				if took >= closeTimeout/2 {
					t.Fatalf("Close from OnInput took %s (CloseTimeout %s)", took, closeTimeout)
				}
			case <-time.After(3 * closeTimeout):
				t.Fatal("Close from OnInput did not return")
			}
		})
	}
}

// TestOnInputFailures (C8, C10): an OnInput that panics or ends its
// goroutine is counted, and the next change is delivered.
func TestOnInputFailures(t *testing.T) {
	for name, fail := range map[string]func(){"panic": func() { panic("callback") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			n := newNet(t)
			c, _ := n.controller()
			dev, _ := n.device(devIP)
			cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel(), OnInput: fail})
			if err != nil {
				t.Fatal(err)
			}
			waitState(t, cd, StateRunning, rowsBound)
			for i := range byte(3) {
				was := cd.Stats().OnInput.Failed
				if err := dev.SetInput(1, 1, []byte{i + 1, 0, 0, 0, 0, 0, 0, 0}, pnio.IOxSGood); err != nil {
					t.Fatal(err)
				}
				eventually(t, rowsBound, "the failed call", func() bool { return cd.Stats().OnInput.Failed > was })
			}
			if s := cd.Stats().OnInput; s.Delivered != 0 {
				t.Fatalf("OnInput %+v", s)
			}
		})
	}
}

// TestAddDeviceRefusedLeavesNoGoroutine: an AddDevice that fails starts no
// delivery goroutine.
func TestAddDeviceRefusedLeavesNoGoroutine(t *testing.T) {
	n := newNet(t)
	c, _ := n.controller()
	cfg := DeviceConfig{StationName: "dut", Model: testModel(), OnInput: func() {}, OnState: func(State, State, error) {}}
	if _, err := c.AddDevice(cfg); err != nil {
		t.Fatal(err)
	}
	queues := func() (k int) {
		for _, g := range leakcheck.Snapshot() {
			if strings.Contains(g.Stack, "internal/guard.(*Queue") {
				k++
			}
		}
		return k
	}
	// Many more than the queues of the controller and its one device, whose
	// goroutines may still be starting.
	const refused = 100
	for range refused {
		if _, err := c.AddDevice(cfg); err == nil {
			t.Fatal("a device added twice")
		}
	}
	if k := queues(); k >= refused {
		t.Fatalf("%d delivery goroutines after %d refused calls", k, refused)
	}
}
