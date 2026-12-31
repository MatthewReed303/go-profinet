// SPDX-License-Identifier: MIT

package controller

import (
	"bytes"
	"testing"

	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rt"
)

// TestSetRun: SetRun and SetPrimary set the DataStatus of the output
// frames together, in either order: STOP clears ProviderState and nothing
// else, for a single AR and for an IOCARSR's primary and backup request.
// Without an AR both are kept for the next one.
func TestSetRun(t *testing.T) {
	const stop = rt.ProviderRun
	d := &Device{}
	d.SetRun(false) // no AR yet
	prov := rt.NewProvider(rt.ProviderConfig{DataLength: 40})
	d.ar = &arState{provider: prov}
	if got := d.outputStatusLocked(); got != rt.DefaultDataStatus&^stop {
		t.Fatalf("status for the next AR %v", got)
	}
	d.SetRun(false)
	if got := prov.DataStatus(); got != rt.DefaultDataStatus&^stop || !got.Valid() {
		t.Fatalf("STOP: %v", got)
	}
	d.SetRun(true)
	if got := prov.DataStatus(); got != rt.DefaultDataStatus {
		t.Fatalf("RUN: %v", got)
	}

	d.cfg.SystemRedundancy = &SRSetting{ARNumber: 1}
	for _, step := range []struct {
		what         string
		run, primary bool
		want         rt.DataStatus
	}{
		{"backup in RUN", true, false, srDataStatus(false)},
		{"backup in STOP", false, false, srDataStatus(false) &^ stop},
		{"primary in STOP", false, true, srDataStatus(true) &^ stop},
		{"primary in RUN", true, true, srDataStatus(true)},
	} {
		if err := d.SetPrimary(step.primary); err != nil {
			t.Fatal(err)
		}
		d.SetRun(step.run)
		if got := prov.DataStatus(); got != step.want {
			t.Fatalf("%s: %v, want %v", step.what, got, step.want)
		}
		if err := d.SetPrimary(step.primary); err != nil {
			t.Fatal(err)
		}
		if got := prov.DataStatus(); got != step.want {
			t.Fatalf("%s after SetPrimary: %v, want %v", step.what, got, step.want)
		}
	}
}

// TestFillOutputsStop: in STOP every output's IOPS is bad, whatever was
// set, with its data as set; the IOCS of the inputs is unchanged.
func TestFillOutputsStop(t *testing.T) {
	a, b, in := subKey{2, 1}, subKey{3, 1}, subKey{1, 1}
	d := &Device{outputs: map[subKey]*ioData{a: {data: []byte{1, 2}, iops: pnio.IOxSGood}, b: {data: []byte{3}, iops: pnio.IOxSBad}}}
	ar := &arState{proper: map[subKey]bool{a: true, b: true, in: true}, outLayout: rt.Layout{
		Objects: []rt.Object{{Slot: 2, Subslot: 1, Offset: 0, Length: 2}, {Slot: 3, Subslot: 1, Offset: 3, Length: 1}},
		IOCS:    []rt.Status{{Slot: 1, Subslot: 1, Offset: 5}},
	}}
	run := []byte{1, 2, pnio.IOxSGood, 3, pnio.IOxSBad, pnio.IOxSGood}
	stop := []byte{1, 2, pnio.IOxSBad, 3, pnio.IOxSBad, pnio.IOxSGood}
	for i, want := range [][]byte{run, stop, run} {
		d.SetRun(i != 1)
		c := make([]byte, 6)
		d.fillOutputs(ar, c)
		if !bytes.Equal(c, want) {
			t.Fatalf("step %d: C_SDU % x, want % x", i, c, want)
		}
	}
}
