package device

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/alarm"
	"github.com/otfabric/go-profinet/controller"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rt"
)

// waitDataAR connects an IOCAR whose output data hold time is 4 cycles of
// 32 ms and whose CM activity timeout is activity × 100 ms, from a peer
// that sends no output frame by itself, and ends its parameterization; it
// returns once the AR waits in WaitData.
func waitDataAR(t *testing.T, activity uint16) (*Device, *peer, *recHandler, *pnio.ConnectRequest, *pnio.ConnectResponse) {
	t.Helper()
	n := newNet(t)
	h := newRecHandler()
	d, _ := n.device(h)
	p := n.peer(d, "192.168.0.2", true)
	p.noOutputs.Store(true)
	req := p.ioCAR()
	req.AR.ActivityTimeoutFactor = activity
	for i := range req.IOCRs {
		req.IOCRs[i].ReductionRatio, req.IOCRs[i].DataHoldFactor = 32, 4
	}
	resp, err := p.connect(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.prmEnd(req); err != nil {
		t.Fatal(err)
	}
	waitAR(t, d, req.AR.ARUUID, ARStateWaitData)
	return d, p, h, req, resp
}

// TestWaitData (issue #148): after the ApplicationReady the AR waits in
// WaitData for the controller's first output frame, beyond its data hold
// time; the frame moves it to Data and starts the data hold time, which
// ends the AR once the frames stop.
func TestWaitData(t *testing.T) {
	d, p, h, req, _ := waitDataAR(t, 50) // 5 s
	time.Sleep(600 * time.Millisecond)   // the data hold time is 128 ms
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("without an output frame the AR is %v %v", st, ok)
	}
	ctx := context.Background()
	prov, a := outputs(d, p, req.AR.ARUUID)
	prov.Tick(ctx)
	waitAR(t, d, req.AR.ARUUID, ARStateData)
	for range 20 {
		prov.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	if a.consumer.Stats().Received < 10 {
		t.Fatalf("%d output frames arrived", a.consumer.Stats().Received)
	}
	// The outputs stop: the data hold time ends the AR well before the
	// CM activity timeout (about 4 s from here) would.
	stop := time.Now()
	h.waitReason(t, req.AR.ARUUID, pnio.AbortConsumerDHT)
	if d := time.Since(stop); d > 2*time.Second {
		t.Fatalf("the AR ended %v after its outputs stopped", d)
	}
}

// TestWaitDataCMITimeout: an AR that gets no output frame at all is ended
// by its CM activity timeout, which runs on through WaitData.
func TestWaitDataCMITimeout(t *testing.T) {
	_, _, h, req, _ := waitDataAR(t, 10) // 1 s
	h.waitReason(t, req.AR.ARUUID, pnio.AbortCMITimeout)
}

// TestWaitDataInvalidFrame: a frame whose DataStatus is neither valid nor
// backup does not make the AR ready for Data.
func TestWaitDataInvalidFrame(t *testing.T) {
	d, p, _, req, _ := waitDataAR(t, 50)
	prov, a := outputs(d, p, req.AR.ARUUID)
	prov.SetDataStatus(prov.DataStatus() &^ 0x04) // DataValid off, still primary
	ctx := context.Background()
	// They flow (and hold the data hold time off) without moving the AR.
	for range 15 {
		prov.Tick(ctx)
		time.Sleep(20 * time.Millisecond)
	}
	if a.consumer.Stats().Received == 0 {
		t.Fatal("no frame arrived")
	}
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("after an invalid frame the AR is %v %v", st, ok)
	}
	prov.SetDataStatus(prov.DataStatus() | 0x04)
	prov.Tick(ctx)
	waitAR(t, d, req.AR.ARUUID, ARStateData)
}

// TestCMIRestartedByRecords: a record read or write restarts the CM
// activity timer; without them it expires.
func TestCMIRestartedByRecords(t *testing.T) {
	d, p, h, req, _ := waitDataAR(t, 10) // 1 s
	ctx := context.Background()
	start := time.Now()
	for i := 0; time.Since(start) < 2500*time.Millisecond; i++ {
		var err error
		if i%2 == 0 {
			_, err = p.rc.Read(ctx, req.AR.ARUUID, controller.Record{Slot: 2, Subslot: 1, Index: 0x10}, 0)
		} else {
			err = p.rc.Write(ctx, req.AR.ARUUID, controller.Record{Slot: 2, Subslot: 1, Index: 0x10}, []byte{0, 1})
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("with records every 250 ms the AR is %v %v after 2.5 s", st, ok)
	}
	h.waitReason(t, req.AR.ARUUID, pnio.AbortCMITimeout)
}

// TestWaitDataAlarm: alarms go out in WaitData, as from the controller's
// ApplicationReady confirmation on.
func TestWaitDataAlarm(t *testing.T) {
	d, p, _, req, resp := waitDataAR(t, 50)
	got := make(chan struct{}, 4)
	p.openAlarms(req, resp, func(bool, pnio.AlarmNotification, *alarm.Endpoint) { got <- struct{}{} })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- d.SendAlarm(ctx, Alarm{Type: pnio.AlarmProcess, Slot: 1, Subslot: 1}) }()
	select {
	case <-got:
	case err := <-errc:
		if errors.Is(err, profinet.ErrInvalidState) {
			t.Fatalf("SendAlarm in WaitData: %v", err)
		}
		t.Fatalf("SendAlarm returned %v before the alarm arrived", err)
	case <-time.After(5 * time.Second):
		t.Fatal("no alarm")
	}
}

// TestAbortedDuringApplicationReady: an AR aborted while its
// ApplicationReady is answered does not go on to WaitData.
func TestAbortedDuringApplicationReady(t *testing.T) {
	n := newNet(t)
	h := newRecHandler()
	d, _ := n.device(h)
	p := n.peer(d, "192.168.0.2", true)
	p.noOutputs.Store(true)
	req := p.ioCAR()
	p.setOnReady(func(cb pnio.ControlBlock) []byte {
		_ = d.AbortAR(cb.ARUUID)
		return nil
	})
	if _, err := p.connect(req); err != nil {
		t.Fatal(err)
	}
	if err := p.prmEnd(req); err != nil {
		t.Fatal(err)
	}
	waitAR(t, d, req.AR.ARUUID, ARStateClosed)
	for _, s := range h.states(req.AR.ARUUID) {
		if s == ARStateWaitData || s == ARStateData {
			t.Fatalf("states %v", h.states(req.AR.ARUUID))
		}
	}
}

// TestOutputsAfterEnd: an output frame handled after the AR's end neither
// makes it ready for Data nor reaches the output image.
func TestOutputsAfterEnd(t *testing.T) {
	d, _, _, req, _ := waitDataAR(t, 50)
	d.mu.Lock()
	a := d.ars[req.AR.ARUUID]
	d.mu.Unlock()
	a.ended.Store(true)
	c := make([]byte, a.outLayout.DataLength)
	for i := range c {
		c[i] = 0x5A
	}
	d.storeOutputs(a, c, rt.DefaultDataStatus)
	if a.outReady.Load() {
		t.Fatal("an ended AR made ready for Data")
	}
	if out, _, _ := d.Output(2, 1); len(out) > 0 && out[0] == 0x5A {
		t.Fatalf("output image % x", out)
	}
	a.ended.Store(false) // the teardown at the test's end
}
