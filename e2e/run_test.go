// SPDX-License-Identifier: MIT

package e2e

import (
	"bytes"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/controller"
	"github.com/otfabric/go-profinet/pnio"
)

// TestApplicationStop: Device.SetRun(false) puts the controller's output
// frames in STOP (ProviderState) with every output's IOPS bad, as an
// application stop does, also for an AR made while it holds; SetRun(true)
// sends the outputs as they were last set, before or during STOP.
func TestApplicationStop(t *testing.T) {
	e := newEnv(t, 1)
	dev, _ := e.device("dut", "192.168.0.10", testModel(), nil)
	ctrl, _ := e.controller("192.168.0.1")
	cd, err := ctrl.AddDevice(controller.DeviceConfig{StationName: "dut", Model: testModel(), ReconnectMin: 10 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, cd, controller.StateRunning, 10*time.Second)
	if err := cd.SetOutput(2, 1, []byte{1, 2, 3, 4}, pnio.IOxSGood); err != nil {
		t.Fatal(err)
	}
	seen := func(what string, ok func(run bool, data []byte, iops uint8) bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			ars := dev.ARs()
			data, iops, _ := dev.Output(2, 1)
			if len(ars) == 1 && ok(ars[0].OutputStatus.Running(), data, iops) {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s: ARs %+v, output %x iops %#x", what, ars, data, iops)
			}
		}
	}
	seen("RUN", func(run bool, data []byte, iops uint8) bool {
		return run && iops == pnio.IOxSGood && bytes.Equal(data, []byte{1, 2, 3, 4})
	})
	cd.SetRun(false)
	seen("STOP", func(run bool, _ []byte, iops uint8) bool { return !run && iops == pnio.IOxSBad })
	// Set during STOP: kept for RUN, not sent as good.
	if err := cd.SetOutput(2, 1, []byte{5, 6, 7, 8}, pnio.IOxSGood); err != nil {
		t.Fatal(err)
	}
	seen("SetOutput in STOP", func(run bool, data []byte, iops uint8) bool {
		return !run && iops == pnio.IOxSBad && bytes.Equal(data, []byte{5, 6, 7, 8})
	})

	// The AR that follows while STOP holds is in STOP from its first frame.
	old := dev.ARs()[0].UUID
	if err := dev.AbortAR(old); err != nil {
		t.Fatal(err)
	}
	ran := false
	seen("STOP on the next AR", func(run bool, _ []byte, iops uint8) bool {
		ars := dev.ARs()
		if len(ars) != 1 || ars[0].UUID == old || ars[0].OutputStatus == 0 {
			return false
		}
		ran = ran || run
		return !run && iops == pnio.IOxSBad
	})
	if ran {
		t.Fatal("the next AR started in RUN")
	}
	waitState(t, cd, controller.StateRunning, 10*time.Second)

	cd.SetRun(true)
	seen("RUN again", func(run bool, data []byte, iops uint8) bool {
		return run && iops == pnio.IOxSGood && bytes.Equal(data, []byte{5, 6, 7, 8})
	})
	if err := cd.Close(); err != nil {
		t.Fatal(err)
	}
}
