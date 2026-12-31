// SPDX-License-Identifier: MIT

package device

import (
	"bytes"
	"context"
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

// appHoldOnOutput is an OnOutput that does not return before gate closes.
func appHoldOnOutput(gate <-chan struct{}) { <-gate }

// outputAR establishes an AR whose controller sends no output frame by
// itself and returns the provider of its output frames.
func outputAR(t *testing.T, d *Device, p *peer) (*pnio.ConnectRequest, *rt.Provider, *ar) {
	t.Helper()
	p.noOutputs.Store(true)
	req := p.ioCAR()
	for i := range req.IOCRs {
		// Longer than any pause of the test: the AR ends when it says so.
		req.IOCRs[i].ReductionRatio, req.IOCRs[i].DataHoldFactor = 512, 0x1E00
	}
	if _, err := p.connect(req); err != nil {
		t.Fatal(err)
	}
	if err := p.prmEnd(req); err != nil {
		t.Fatal(err)
	}
	waitAR(t, d, req.AR.ARUUID, ARStateWaitData)
	prov, a := outputs(d, p, req.AR.ARUUID)
	return req, prov, a
}

// handled sends n output frames and waits until the device handled them:
// it counts a frame before it handles it, so one more is sent.
func handled(t *testing.T, prov *rt.Provider, a *ar, n int) {
	t.Helper()
	for range n + 1 {
		want := a.consumer.Stats().Received + 1
		prov.Tick(context.Background())
		eventually(t, failSafe, "the output frame", func() bool { return a.consumer.Stats().Received >= want })
	}
}

// setOutput puts data and IOPS of output 2/1 into the frames to come.
func setOutput(a *ar, prov *rt.Provider, data []byte, iops uint8) {
	prov.Update(func(c []byte) {
		for _, o := range a.outLayout.Objects {
			if o.Slot == 2 && o.Subslot == 1 {
				copy(c[o.Offset:o.Offset+o.Length], data)
				c[o.IOPSOffset()] = iops
			}
		}
	})
}

// TestOnOutput: OnOutput is called for an AR's first output frame, for
// another data, IOPS or DataStatus, and when the AR ended, each time with
// Output returning the new values; not for frames that repeat the last
// one, nor for IOCS alone.
func TestOnOutput(t *testing.T) {
	type seen struct {
		data []byte
		iops uint8
	}
	n := newNet(t)
	calls := make(chan seen, 16)
	var d *Device
	ready := make(chan struct{})
	d, _ = n.device(newRecHandler(), func(c *Config) {
		c.OnOutput = func() {
			<-ready
			b, iops, _ := d.Output(2, 1)
			calls <- seen{b, iops}
		}
	})
	close(ready)
	p := n.peer(d, "192.168.0.2", true)
	req, prov, a := outputAR(t, d, p)
	total := func() uint64 { s := d.Stats().OnOutput; return s.Delivered + s.Dropped }
	want := func(what string, data []byte, iops uint8) {
		t.Helper()
		select {
		case s := <-calls:
			if !bytes.Equal(s.data, data) || s.iops != iops {
				t.Fatalf("%s: Output % x %#x in OnOutput, want % x %#x", what, s.data, s.iops, data, iops)
			}
		case <-time.After(failSafe):
			t.Fatalf("%s: OnOutput not called", what)
		}
	}
	one, two := []byte{1, 2, 3, 4}, []byte{5, 6, 7, 8}

	setOutput(a, prov, one, pnio.IOxSGood)
	handled(t, prov, a, 1)
	want("first frame", one, pnio.IOxSGood)
	eventually(t, failSafe, "the first call to be counted", func() bool { return total() == 1 })

	handled(t, prov, a, 3)
	if got := total(); got != 1 {
		t.Fatalf("%d calls after frames with the same outputs, want 1", got)
	}

	setOutput(a, prov, two, pnio.IOxSGood)
	handled(t, prov, a, 1)
	want("other data", two, pnio.IOxSGood)
	setOutput(a, prov, two, pnio.IOxSBad)
	handled(t, prov, a, 1)
	want("other IOPS", two, pnio.IOxSBad)
	setOutput(a, prov, two, pnio.IOxSGood)
	handled(t, prov, a, 1)
	want("IOPS good again", two, pnio.IOxSGood)
	prov.SetDataStatus(rt.DefaultDataStatus &^ rt.ProviderRun)
	handled(t, prov, a, 1)
	want("STOP", two, pnio.IOxSBad)
	prov.SetDataStatus(rt.DefaultDataStatus)
	handled(t, prov, a, 1)
	want("RUN", two, pnio.IOxSGood)
	// A backup frame without DataValid changes the status, not the outputs.
	prov.SetDataStatus(rt.ProviderRun | rt.StationOK)
	handled(t, prov, a, 1)
	want("backup without data", two, pnio.IOxSGood)

	if err := p.release(req); err != nil {
		t.Fatal(err)
	}
	want("the AR's end", two, pnio.IOxSBad)
}

// TestOnOutputBlockedAcrossARs (C1, C5, C6, C11): while OnOutput blocks,
// ARs come and go, their outputs are stored and the blocked call stays
// the only one: the changes are merged into one call and counted. Close
// abandons it within its bound, nothing else is left, and no call is made
// afterwards.
func TestOnOutputBlockedAcrossARs(t *testing.T) {
	before := leakcheck.Snapshot()
	gate, in := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	isCallback := func(g leakcheck.Goroutine) bool { return strings.Contains(g.Stack, "device.appHoldOnOutput") }
	var calls atomic.Int32
	var d *Device
	t.Run("ARs", func(t *testing.T) {
		defer func() {
			if t.Failed() {
				release()
			}
		}()
		n := newNet(t)
		h := newRecHandler()
		d, _ = n.device(h, func(c *Config) {
			c.CloseTimeout = 50 * time.Millisecond
			c.OnOutput = func() {
				if calls.Add(1) == 1 {
					close(in)
				}
				appHoldOnOutput(gate)
			}
		})
		p := n.peer(d, "192.168.0.2", true)
		for i := range 4 {
			req, prov, a := outputAR(t, d, p)
			v := []byte{byte(i), 1, 2, 3}
			setOutput(a, prov, v, pnio.IOxSGood)
			handled(t, prov, a, 1)
			waitAR(t, d, req.AR.ARUUID, ARStateData)
			if b, iops, _ := d.Output(2, 1); !bytes.Equal(b, v) || iops != pnio.IOxSGood {
				t.Fatalf("AR %d: outputs % x %#x while OnOutput blocks", i, b, iops)
			}
			if i == 0 {
				select {
				case <-in:
				case <-time.After(failSafe):
					t.Fatal("OnOutput not called")
				}
			}
			if err := d.AbortAR(req.AR.ARUUID); err != nil {
				t.Fatal(err)
			}
			h.waitReason(t, req.AR.ARUUID, pnio.AbortUser)
		}
		if _, cbs := leakcheck.Abandoned(before, 0, isCallback); len(cbs) != 1 {
			t.Fatalf("%d goroutines in OnOutput", len(cbs))
		}
		if s := d.Stats().OnOutput; s.Dropped == 0 || s.Delivered != 0 || s.Abandoned != 0 {
			t.Fatalf("OnOutput %+v while it blocks", s)
		}
		start := time.Now()
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 50*time.Millisecond+2*time.Second {
			t.Fatalf("Close took %s", took)
		}
		if s := d.Stats().OnOutput; s.Abandoned != 1 {
			t.Fatalf("OnOutput after Close %+v, want the call abandoned", s)
		}
	})
	if leaked, cbs := leakcheck.Abandoned(before, leakcheck.Grace, isCallback); len(leaked) != 0 || len(cbs) != 1 {
		release()
		t.Fatalf("after Close: %d callbacks, leaked %s", len(cbs), leakcheck.Report(leaked))
	}
	release()
	if left := leakcheck.Wait(before, leakcheck.Grace); len(left) != 0 {
		t.Fatalf("after OnOutput returned: %s", leakcheck.Report(left))
	}
	if c := calls.Load(); c != 1 {
		t.Fatalf("%d calls, want none after Close", c)
	}
}

// TestCloseFromOnOutput (C2, C4): OnOutput may use the device and close
// it, which does not wait for the call it is made from.
func TestCloseFromOnOutput(t *testing.T) {
	const closeTimeout = 5 * time.Second
	n := newNet(t)
	var d *Device
	ready, returned := make(chan struct{}), make(chan time.Duration, 1)
	var once sync.Once
	d, _ = n.device(newRecHandler(), func(c *Config) {
		c.CloseTimeout = closeTimeout
		c.OnOutput = func() {
			once.Do(func() {
				<-ready
				_, _, _ = d.Output(2, 1)
				_ = d.SetInput(1, 1, make([]byte, 8), pnio.IOxSGood)
				_, _ = d.ARs(), d.Stats()
				start := time.Now()
				_ = d.Close()
				returned <- time.Since(start)
			})
		}
	})
	close(ready)
	_, prov, a := outputAR(t, d, n.peer(d, "192.168.0.2", true))
	prov.Tick(context.Background())
	select {
	case took := <-returned:
		if took >= closeTimeout/2 {
			t.Fatalf("Close from OnOutput took %s (CloseTimeout %s)", took, closeTimeout)
		}
	case <-time.After(2 * closeTimeout):
		t.Fatal("Close from OnOutput did not return")
	}
	_ = a
}

// TestOnOutputFailures (C8, C10): an OnOutput that panics or ends its
// goroutine is counted, and the next change is delivered.
func TestOnOutputFailures(t *testing.T) {
	for name, fail := range map[string]func(){"panic": func() { panic("callback") }, "goexit": runtime.Goexit} {
		t.Run(name, func(t *testing.T) {
			n := newNet(t)
			d, _ := n.device(newRecHandler(), func(c *Config) { c.OnOutput = fail })
			_, prov, a := outputAR(t, d, n.peer(d, "192.168.0.2", true))
			for i := range 3 {
				setOutput(a, prov, []byte{byte(i), 1, 1, 1}, pnio.IOxSGood)
				handled(t, prov, a, 1)
				eventually(t, failSafe, "the failed call", func() bool { return d.Stats().OnOutput.Failed == uint64(i)+1 })
			}
			if s := d.Stats().OnOutput; s.Delivered != 0 {
				t.Fatalf("OnOutput %+v", s)
			}
		})
	}
}
