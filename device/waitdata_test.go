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
	t.Parallel()
	_, _, h, req, _ := waitDataAR(t, 10) // 1 s
	h.waitReason(t, req.AR.ARUUID, pnio.AbortCMITimeout)
}

// TestWaitDataInvalidFirstFrame: primary frames without DataValid fail
// the frame guard. Followed by silence they neither move the AR to Data
// nor start the data hold time, which would end the AR long before its CM
// activity timeout.
func TestWaitDataInvalidFirstFrame(t *testing.T) {
	d, p, _, req, _ := waitDataAR(t, 50) // 5 s
	prov, a := outputs(d, p, req.AR.ARUUID)
	prov.SetDataStatus(prov.DataStatus() &^ rt.DataValid) // still primary
	ctx := context.Background()
	for range 3 {
		prov.Tick(ctx)
	}
	eventually(t, 5*time.Second, "the invalid frames", func() bool { return a.consumer.Stats().Invalid == 3 })
	time.Sleep(600 * time.Millisecond) // the data hold time is 128 ms
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("after invalid frames and silence the AR is %v %v", st, ok)
	}
	if s := a.consumer.Stats(); s.Received != 0 || s.Expired != 0 {
		t.Fatalf("consumer %+v", s)
	}
	prov.SetDataStatus(prov.DataStatus() | rt.DataValid)
	prov.Tick(ctx)
	waitAR(t, d, req.AR.ARUUID, ARStateData)
}

// TestInvalidFramesAfterData: in Data, a stream of primary frames without
// DataValid does not reload the data hold time: it ends the AR as silence
// would.
func TestInvalidFramesAfterData(t *testing.T) {
	d, p, h, req, _ := waitDataAR(t, 100) // 10 s
	prov, a := outputs(d, p, req.AR.ARUUID)
	ctx := context.Background()
	prov.Tick(ctx)
	waitAR(t, d, req.AR.ARUUID, ARStateData)
	prov.SetDataStatus(prov.DataStatus() &^ rt.DataValid)
	stop := make(chan struct{})
	ticked := make(chan struct{})
	go func() {
		defer close(ticked)
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				prov.Tick(ctx)
			}
		}
	}()
	start := time.Now()
	h.waitReason(t, req.AR.ARUUID, pnio.AbortConsumerDHT)
	close(stop)
	<-ticked
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("the AR ended %v after its frames became invalid", d)
	}
	if a.consumer.Stats().Invalid == 0 {
		t.Fatal("no invalid frame arrived")
	}
}

// TestWaitDataBackup: a backup frame qualifies without DataValid: it moves
// the AR to Data and reloads the data hold time, but its C_SDU does not
// reach the output image.
func TestWaitDataBackup(t *testing.T) {
	d, p, h, req, _ := waitDataAR(t, 100) // 10 s
	prov, a := outputs(d, p, req.AR.ARUUID)
	prov.SetDataStatus(rt.ProviderRun | rt.StationOK) // backup, no DataValid
	ctx := context.Background()
	prov.Tick(ctx)
	waitAR(t, d, req.AR.ARUUID, ARStateData)
	// Four times the data hold time of backup frames keep it in Data.
	for range 50 {
		prov.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateData {
		t.Fatalf("with backup frames the AR is %v %v", st, ok)
	}
	if s := a.consumer.Stats(); s.Invalid != 0 || s.Received < 40 {
		t.Fatalf("consumer %+v", s)
	}
	if _, iops, _ := d.Output(2, 1); iops == pnio.IOxSGood {
		t.Fatal("an invalid backup frame reached the output image")
	}
	h.waitReason(t, req.AR.ARUUID, pnio.AbortConsumerDHT)
}

// TestCMIRestartedByRecords: a record read or write restarts the CM
// activity timer; without them it expires.
func TestCMIRestartedByRecords(t *testing.T) {
	t.Parallel()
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

// TestCMISlowRecord: a record request holds the CM activity timer while
// the device works on it; its response restarts the timer with the full
// timeout.
func TestCMISlowRecord(t *testing.T) {
	t.Parallel()
	d, p, h, req, _ := waitDataAR(t, 10) // 1 s
	h.read = func(r RecordRequest) ([]byte, error) {
		if r.Index == 0x7000 {
			time.Sleep(1500 * time.Millisecond)
		}
		return []byte{1}, nil
	}
	h.write = func(r RecordRequest, _ []byte) error {
		time.Sleep(1500 * time.Millisecond)
		return nil
	}
	ctx := context.Background()
	rec := controller.Record{Slot: 3, Subslot: 1, Index: 0x7000}
	sent := time.Now()
	if _, err := p.rc.Read(ctx, req.AR.ARUUID, rec, 0); err != nil {
		t.Fatal(err)
	}
	if err := p.rc.Write(ctx, req.AR.ARUUID, rec, []byte{1}); err != nil {
		t.Fatal(err)
	}
	answered := time.Now()
	if d := time.Since(sent); d < 2900*time.Millisecond {
		t.Fatalf("the read and the write took %v", d)
	}
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("after a read and a write of 1.5 s each the AR is %v %v", st, ok)
	}
	h.waitReason(t, req.AR.ARUUID, pnio.AbortCMITimeout)
	if d := time.Since(answered); d < 800*time.Millisecond {
		t.Fatalf("the CM activity timer expired %v after the response", d)
	}
}

// TestCMITriggerRead: the trigger read, in the AR or implicit with the AR
// as its target, restarts the CM activity timer and returns no data.
func TestCMITriggerRead(t *testing.T) {
	t.Parallel()
	d, p, h, req, _ := waitDataAR(t, 10) // 1 s
	ctx := context.Background()
	start := time.Now()
	for i := 0; time.Since(start) < 2500*time.Millisecond; i++ {
		if i%2 == 0 {
			b, err := p.rc.Read(ctx, req.AR.ARUUID, controller.Record{Index: pnio.IndexCMTrigger}, 0)
			if err != nil || len(b) != 0 {
				t.Fatalf("trigger read: % x %v", b, err)
			}
		} else {
			q := pnio.ReadReq{Seq: 1, Index: pnio.IndexCMTrigger, Length: 16, TargetARUUID: req.AR.ARUUID}
			if out, st := d.read(ctx, true, q.Append(nil)); !st.OK() || len(out) == 0 {
				t.Fatalf("implicit trigger read: %s", st)
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("with trigger reads every 250 ms the AR is %v %v after 2.5 s", st, ok)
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

// TestCMIExpiredHeldOrGone: an expiry that races with a request holding
// the CM activity timer, or with Data or the AR's end taking the timer
// away, does not end the AR.
func TestCMIExpiredHeldOrGone(t *testing.T) {
	d, _, h, req, _ := waitDataAR(t, 100) // 10 s
	d.mu.Lock()
	a := d.ars[req.AR.ARUUID]
	d.mu.Unlock()
	release := a.holdCMI()
	d.cmiExpired(a) // held by a request
	a.mu.Lock()
	timer := a.cmiTimer
	timer.Stop()
	a.cmiTimer = nil
	a.mu.Unlock()
	d.cmiExpired(a) // gone
	if st, ok := arState(d, req.AR.ARUUID); !ok || st != ARStateWaitData {
		t.Fatalf("after expiries held or gone the AR is %v %v", st, ok)
	}
	a.mu.Lock()
	a.cmiTimer = timer
	a.mu.Unlock()
	release() // the response: the timer runs again
	a.mu.Lock()
	held := a.cmiHeld
	a.mu.Unlock()
	if held != 0 {
		t.Fatalf("cmiHeld %d after the response", held)
	}
	d.cmiExpired(a) // neither: it ends the AR
	h.waitReason(t, req.AR.ARUUID, pnio.AbortCMITimeout)
}

// outputAR establishes an AR whose controller sends no output frame by
// itself and returns the provider of its output frames. Its data hold time
// is longer than any pause of a test on a slow machine.
func outputAR(t *testing.T, d *Device, p *peer) (*pnio.ConnectRequest, *rt.Provider, *ar) {
	t.Helper()
	p.noOutputs.Store(true)
	req := p.ioCAR()
	for i := range req.IOCRs {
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

// TestOutputStatus: ARInfo.OutputStatus is the DataStatus of the
// controller's newest output frame: zero before the first, then RUN or
// STOP as the controller's ProviderState says, and the
// StationProblemIndicator; in STOP the outputs' IOPS read bad, also when
// the frame says good.
func TestOutputStatus(t *testing.T) {
	n := newNet(t)
	d, _ := n.device(newRecHandler())
	req, prov, a := outputAR(t, d, n.peer(d, "192.168.0.2", true))
	info := func() ARInfo {
		t.Helper()
		for _, a := range d.ARs() {
			if a.UUID == req.AR.ARUUID {
				return a
			}
		}
		t.Fatal("no AR")
		return ARInfo{}
	}
	if s := info().OutputStatus; s != 0 {
		t.Fatalf("before the first frame: %v", s)
	}
	prov.Update(func(c []byte) {
		for _, o := range a.outLayout.Objects {
			c[o.IOPSOffset()] = pnio.IOxSGood
		}
	})
	for _, tc := range []struct {
		what string
		s    rt.DataStatus
		iops uint8
	}{
		{"RUN", rt.DefaultDataStatus, pnio.IOxSGood},
		{"STOP", rt.DefaultDataStatus &^ rt.ProviderRun, pnio.IOxSBad},
		{"RUN again", rt.DefaultDataStatus, pnio.IOxSGood},
		{"station problem", rt.DefaultDataStatus &^ rt.StationOK, pnio.IOxSGood},
	} {
		prov.SetDataStatus(tc.s)
		eventually(t, failSafe, tc.what, func() bool {
			prov.Tick(context.Background())
			_, iops, _ := d.Output(2, 1)
			return info().OutputStatus == tc.s && iops == tc.iops
		})
	}
}
