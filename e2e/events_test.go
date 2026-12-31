// SPDX-License-Identifier: MIT

package e2e

import (
	"bytes"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/controller"
	"github.com/otfabric/go-profinet/device"
	"github.com/otfabric/go-profinet/pnio"
)

// TestInputOutputEvents: OnInput and OnOutput are called when a cyclic
// frame brings data that changed, with the new data already readable
// (Input, Output), and not for the frames that bring the same data again.
func TestInputOutputEvents(t *testing.T) {
	e := newEnv(t, 1)
	outs := make(chan []byte, 64)
	var outCalls atomic.Int64
	// ready orders the assignments of dev and cd before their use in the
	// callbacks.
	ready := make(chan struct{})
	var dev *device.Device
	dev, _ = e.device("dut", "192.168.0.10", testModel(), nil, func(c *device.Config) {
		c.OnOutput = func() {
			<-ready
			outCalls.Add(1)
			out, _, _ := dev.Output(2, 1)
			select {
			case outs <- out:
			default:
			}
		}
	})
	ins := make(chan []byte, 64)
	var inCalls atomic.Int64
	ctrl, _ := e.controller("192.168.0.1")
	var cd *controller.Device
	cd, err := ctrl.AddDevice(controller.DeviceConfig{StationName: "dut", Model: testModel(), DataHoldFactor: 1000, WatchdogFactor: 1000, OnInput: func() {
		<-ready
		inCalls.Add(1)
		in, _, _ := cd.Input(1, 1)
		select {
		case ins <- in:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	close(ready)
	waitState(t, cd, controller.StateRunning, 10*time.Second)

	want := func(ch chan []byte, v []byte, what string) {
		t.Helper()
		end := time.After(2 * time.Second)
		for {
			select {
			case got := <-ch:
				if bytes.Equal(got, v) {
					return
				}
			case <-end:
				t.Fatalf("%s: no call with %x", what, v)
			}
		}
	}
	for i := byte(1); i <= 3; i++ {
		if err := dev.SetInput(1, 1, []byte{i, 2, 3, 4, 5, 6, 7, 8}, pnio.IOxSGood); err != nil {
			t.Fatal(err)
		}
		want(ins, []byte{i, 2, 3, 4, 5, 6, 7, 8}, "OnInput")
		if err := cd.SetOutput(2, 1, []byte{9, 8, 7, i}, pnio.IOxSGood); err != nil {
			t.Fatal(err)
		}
		want(outs, []byte{9, 8, 7, i}, "OnOutput")
	}
	// The same data again, cycle after cycle: no more calls.
	time.Sleep(100 * time.Millisecond)
	in0, out0 := inCalls.Load(), outCalls.Load()
	time.Sleep(300 * time.Millisecond)
	if in1, out1 := inCalls.Load(), outCalls.Load(); in1 != in0 || out1 != out0 {
		t.Fatalf("calls while nothing changed: OnInput %d -> %d, OnOutput %d -> %d", in0, in1, out0, out1)
	}
	if err := cd.Close(); err != nil {
		t.Fatal(err)
	}
}
