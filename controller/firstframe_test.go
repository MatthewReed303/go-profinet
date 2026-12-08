package controller

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/internal/hook"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rt"
)

// firstFrameRun connects the fake device with an input data hold time of
// 4 cycles of 32 ms and the given ActivityTimeout, sends its
// ApplicationReady and returns once the AR runs, with a provider for the
// device's input frames and the time the AR started running.
func firstFrameRun(t *testing.T, activity time.Duration) (*Device, *rt.Provider, time.Time) {
	t.Helper()
	n := newNet(t)
	c, cn := n.controller()
	f := n.fake("fake")
	cd, err := c.AddDevice(DeviceConfig{StationName: "fake", Model: testModel(), ReconnectMin: time.Hour, ReductionRatio: 32, DataHoldFactor: 4,
		ActivityTimeout: activity})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cd.Close() })
	waitState(t, cd, StateWaitAppReady, 5*time.Second)
	req := <-f.requests
	var in pnio.IOCRBlockReq
	for _, cr := range req.IOCRs {
		if cr.Type == pnio.IOCRInput {
			in = cr
		}
	}
	prov := rt.NewProvider(rt.ProviderConfig{
		FrameID: in.FrameID, DataLength: in.DataLength, CounterStep: 1,
		Dst: cn.mux.HardwareAddr(), Src: f.mux.HardwareAddr(), Send: f.mux.Send,
	})
	hook.RTProviderInline(prov)
	cb := pnio.ControlBlock{Type: pnio.BlockAppReadyReq, ARUUID: req.AR.ARUUID, SessionKey: req.AR.SessionKey, Command: pnio.CmdApplicationReady}
	if st, _, err := f.appReady(c, 34964, cb); err != nil || !st.OK() {
		t.Fatalf("appready %v %v", st, err)
	}
	waitState(t, cd, StateRunning, 5*time.Second)
	return cd, prov, time.Now()
}

func running(cd *Device) bool {
	st, err := cd.State()
	return st == StateRunning && err == nil
}

// TestInputHoldFromFirstFrame (issue #148): the input data hold time
// starts with the device's first input frame, not at the
// ApplicationReady; once the frames came and stop, it ends the AR.
func TestInputHoldFromFirstFrame(t *testing.T) {
	cd, prov, start := firstFrameRun(t, 5*time.Second)
	time.Sleep(600 * time.Millisecond) // the data hold time is 128 ms
	if !running(cd) {
		st, err := cd.State()
		t.Fatalf("without an input frame the AR ended after %v: %s %v", time.Since(start), st, err)
	}
	ctx := context.Background()
	for range 20 {
		prov.Tick(ctx)
		time.Sleep(10 * time.Millisecond)
	}
	if !running(cd) {
		t.Fatal("the AR ended while its inputs flowed")
	}
	// The inputs stop: the data hold time ends the AR well before the
	// activity timeout (about 4 s from here) would.
	stop := time.Now()
	err := waitErr(t, cd)
	if !errors.Is(err, profinet.ErrTimeout) || !strings.Contains(err.Error(), "data hold time") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(stop); d > 2*time.Second {
		t.Fatalf("the AR ended %v after its inputs stopped", d)
	}
}

// TestNoInputFrame: without any input frame the activity timeout, counted
// from the ApplicationReady, ends the AR.
func TestNoInputFrame(t *testing.T) {
	cd, _, start := firstFrameRun(t, time.Second)
	err := waitErr(t, cd)
	if !errors.Is(err, profinet.ErrTimeout) || !strings.Contains(err.Error(), "no valid input frame") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d < 900*time.Millisecond {
		t.Fatalf("the AR ended %v after the ApplicationReady, within its activity timeout", d)
	}
}

// TestInvalidInputFrames: primary input frames without DataValid fail the
// frame guard. Before the first valid frame they leave the activity
// timeout in place of the data hold time; after it they do not reload the
// data hold time.
func TestInvalidInputFrames(t *testing.T) {
	cd, prov, start := firstFrameRun(t, time.Second)
	prov.SetDataStatus(rt.DefaultDataStatus &^ rt.DataValid)
	ctx := context.Background()
	prov.Tick(ctx)
	time.Sleep(600 * time.Millisecond) // the data hold time is 128 ms
	if !running(cd) {
		st, err := cd.State()
		t.Fatalf("after an invalid input frame the AR ended after %v: %s %v", time.Since(start), st, err)
	}
	err := waitErr(t, cd)
	if !errors.Is(err, profinet.ErrTimeout) || !strings.Contains(err.Error(), "no valid input frame") {
		t.Fatalf("err %v", err)
	}

	cd, prov, _ = firstFrameRun(t, 5*time.Second)
	prov.Tick(ctx)
	time.Sleep(50 * time.Millisecond)
	prov.SetDataStatus(rt.DefaultDataStatus &^ rt.DataValid)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
				prov.Tick(ctx)
			}
		}
	}()
	invalid := time.Now()
	err = waitErr(t, cd)
	if !errors.Is(err, profinet.ErrTimeout) || !strings.Contains(err.Error(), "data hold time") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(invalid); d > 2*time.Second {
		t.Fatalf("the AR ended %v after its inputs became invalid", d)
	}
}
