package controller

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/internal/hook"
)

// TestFirstOutputDelayHook: hook.ControllerFirstOutputDelay holds the
// output frames back until the delay after the ApplicationReady (the
// first-output interop campaign, docs/research/FIRST-OUTPUT-DELAY.md); the
// device's inputs flow meanwhile and the AR runs on once the outputs start.
func TestFirstOutputDelayHook(t *testing.T) {
	n := newNet(t)
	c, _ := n.controller()
	const delay = 400 * time.Millisecond
	hook.ControllerFirstOutputDelay(c, delay)
	n.device(devIP)
	cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel(), ReconnectMin: time.Hour, DataHoldFactor: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cd.Close() })
	waitState(t, cd, StateRunning, 10*time.Second)
	running := time.Now()
	if s := cd.Stats().Provider.Sent; s != 0 {
		t.Fatalf("%d output frames before the delay", s)
	}
	eventually(t, 5*time.Second, "an output frame after the delay", func() bool { return cd.Stats().Provider.Sent > 0 })
	if d := time.Since(running); d < delay-50*time.Millisecond {
		t.Fatalf("first output frame %v after Running, want about %v", d, delay)
	}
	eventually(t, 5*time.Second, "an input frame", func() bool { return cd.Stats().Consumer.Received > 0 })
	time.Sleep(200 * time.Millisecond)
	if st, err := cd.State(); st != StateRunning || err != nil || cd.Stats().Aborts != 0 {
		t.Fatalf("after the first output: %s %v aborts %d", st, err, cd.Stats().Aborts)
	}
}

// TestFirstOutputDelayHookOff: a delay of 0 (or less) turns the hold off;
// the outputs start with the AR.
func TestFirstOutputDelayHookOff(t *testing.T) {
	n := newNet(t)
	c, _ := n.controller()
	hook.ControllerFirstOutputDelay(c, time.Hour)
	hook.ControllerFirstOutputDelay(c, -time.Second)
	if c.firstOutputDelay.Load() != 0 {
		t.Fatalf("delay %d", c.firstOutputDelay.Load())
	}
	n.device(devIP)
	cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel(), ReconnectMin: time.Hour, DataHoldFactor: 100})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cd.Close() })
	waitState(t, cd, StateRunning, 10*time.Second)
	eventually(t, time.Second, "an output frame", func() bool { return cd.Stats().Provider.Sent > 0 })
}

// TestFirstOutputBeyondActivityTimeout: go-profinet's device bounds its
// wait for the first output frame (WaitData) by the CM activity timeout;
// outputs held back longer make it abort the AR with "CM initiator
// activity timeout" (ERR-RTA ErrorCode2 0x06), as p-net does
// (docs/research/FIRST-OUTPUT-DELAY.md).
func TestFirstOutputBeyondActivityTimeout(t *testing.T) {
	n := newNet(t)
	c, _ := n.controller()
	hook.ControllerFirstOutputDelay(c, time.Hour)
	n.device(devIP)
	cd, err := c.AddDevice(DeviceConfig{StationName: "dut", Model: testModel(), ReconnectMin: time.Hour, DataHoldFactor: 100, ActivityTimeout: 500 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cd.Close() })
	waitState(t, cd, StateRunning, 10*time.Second)
	start := time.Now()
	err = waitErr(t, cd)
	if d := time.Since(start); d < 400*time.Millisecond || !strings.Contains(fmt.Sprint(err), "CF 81 FD 06") {
		t.Fatalf("after %v: %v", d, err)
	}
	if s := cd.Stats().Provider.Sent; s != 0 {
		t.Fatalf("%d output frames", s)
	}
}
