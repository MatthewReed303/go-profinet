// SPDX-License-Identifier: MIT

package pnio

import (
	"bytes"
	"errors"
	"reflect"
	"testing"

	"github.com/otfabric/go-profinet"
)

// goldenRecordOutputData is a RecordOutputDataObjectElement laid out as
// p-net's pf_put_output_data writes it and Wireshark's
// dissect_RecordOutputDataObjectElement_block reads it: BlockHeader (type
// 0x0016, length 28, version 1.0), SubstituteActiveFlag 0, LengthIOCS 1,
// LengthIOPS 1, LengthData 4, IOCS GOOD, data a5 00 00 00, IOPS GOOD, then a
// SubstituteValue block (type 0x0014, length 10, version 1.0) with
// SubstitutionMode 0 (zero), IOCS GOOD, data 00 00 00 00 and IOPS GOOD.
const goldenRecordOutputData = `0016 001c 0100 0000 01 01 0004 80 a5000000 80 0014 000a 0100 0000 80 00000000 80`

// goldenRecordOutputDataPnet is p-net's answer to a read of 0x8029 of an
// 8-octet output submodule in Data (interop TestPnetController): substitute
// values reported inactive, and a SubstituteValue block of mode 0 that
// repeats the data item.
const goldenRecordOutputDataPnet = `0016 0024 0100 0000 01 01 0008 80 1122334455667788 80 0014 000e 0100 0000 80 1122334455667788 80`

// goldenRecordOutputDataNoSubstitute has no SubstituteValue block: the
// element alone, substitute values active, IOPS and IOCS BAD, 2 octets.
const goldenRecordOutputDataNoSubstitute = `0016 000c 0100 0001 01 01 0002 00 1234 00`

func TestRecordOutputDataGolden(t *testing.T) {
	for _, c := range []struct {
		golden string
		v      RecordOutputData
	}{
		{goldenRecordOutputData, RecordOutputData{
			IOCS: []byte{0x80}, Data: []byte{0xa5, 0, 0, 0}, IOPS: []byte{0x80},
			Substitute: &SubstituteValue{Mode: SubstituteZero, IOCS: []byte{0x80}, Data: []byte{0, 0, 0, 0}, IOPS: []byte{0x80}},
		}},
		{goldenRecordOutputDataPnet, RecordOutputData{
			IOCS: []byte{0x80}, Data: hx(`1122334455667788`), IOPS: []byte{0x80},
			Substitute: &SubstituteValue{Mode: SubstituteZero, IOCS: []byte{0x80}, Data: hx(`1122334455667788`), IOPS: []byte{0x80}},
		}},
		{goldenRecordOutputDataNoSubstitute, RecordOutputData{
			SubstituteActive: 1, IOCS: []byte{0}, Data: []byte{0x12, 0x34}, IOPS: []byte{0},
		}},
	} {
		if got := c.v.Append(nil); !bytes.Equal(got, hx(c.golden)) {
			t.Errorf("encode %+v\n got %x\nwant %x", c.v, got, hx(c.golden))
		}
		blk, rest, err := ReadBlock(hx(c.golden))
		if err != nil || len(rest) != 0 {
			t.Fatalf("%s: %v, %d trailing", c.golden, err, len(rest))
		}
		got, err := DecodeRecordOutputData(blk)
		if err != nil || !reflect.DeepEqual(got, c.v) {
			t.Errorf("decode %s:\n got %+v %v\nwant %+v", c.golden, got, err, c.v)
		}
	}
	// No data at all (a submodule without output data): lengths of 0.
	empty := RecordOutputData{Substitute: &SubstituteValue{Mode: SubstituteLastValue}}
	b := empty.Append(nil)
	if !bytes.Equal(b, hx(`0016 0010 0100 0000 00 00 0000 0014 0004 0100 0001`)) {
		t.Errorf("empty: %x", b)
	}
	blk, _, _ := ReadBlock(b)
	if got, err := DecodeRecordOutputData(blk); err != nil || !reflect.DeepEqual(got, empty) {
		t.Errorf("empty decoded: %+v %v", got, err)
	}
}

func TestRecordOutputDataMalformed(t *testing.T) {
	for _, c := range []struct {
		name string
		blk  string
		want error
	}{
		{"another block type", `0015 000c 0100 0001 01 01 0002 00 1234 00`, profinet.ErrMalformed},
		{"version 1.1", `0016 000c 0101 0001 01 01 0002 00 1234 00`, profinet.ErrUnsupported},
		{"data beyond the body", `0016 000c 0100 0001 01 01 0003 00 1234 00`, profinet.ErrMalformed},
		{"no lengths", `0016 0004 0100 0001`, profinet.ErrMalformed},
		{"trailing octets, not a block", `0016 000e 0100 0001 01 01 0002 00 1234 00 ffff`, profinet.ErrMalformed},
		{"a block that is not SubstituteValue", `0016 0018 0100 0000 01 01 0002 80 1234 80 0015 0008 0100 0000 80 0000 80`, profinet.ErrMalformed},
		{"SubstituteValue version 2.0", `0016 0018 0100 0000 01 01 0002 80 1234 80 0014 0008 0200 0000 80 0000 80`, profinet.ErrUnsupported},
		{"SubstituteValue shorter than the element", `0016 0017 0100 0000 01 01 0002 80 1234 80 0014 0007 0100 0000 80 00 80`, profinet.ErrMalformed},
		{"SubstituteValue longer than the element", `0016 0019 0100 0000 01 01 0002 80 1234 80 0014 0009 0100 0000 80 0000 80 ff`, profinet.ErrMalformed},
		{"octets after the SubstituteValue", `0016 0019 0100 0000 01 01 0002 80 1234 80 0014 0008 0100 0000 80 0000 80 ff`, profinet.ErrMalformed},
		{"SubstituteValue header cut short", `0016 000e 0100 0000 01 01 0002 80 1234 80 0014`, profinet.ErrMalformed},
	} {
		blk, _, err := ReadBlock(hx(c.blk))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if _, err := DecodeRecordOutputData(blk); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

func TestRecordOutputDataEncodeLimits(t *testing.T) {
	for name, v := range map[string]RecordOutputData{
		"substitute data of another length": {IOCS: []byte{0x80}, Data: []byte{1, 2}, IOPS: []byte{0x80}, Substitute: &SubstituteValue{IOCS: []byte{0x80}, Data: []byte{1}, IOPS: []byte{0x80}}},
		"substitute IOCS of another length": {IOCS: []byte{0x80}, IOPS: []byte{0x80}, Substitute: &SubstituteValue{IOPS: []byte{0x80}}},
		"substitute IOPS of another length": {IOCS: []byte{0x80}, IOPS: []byte{0x80}, Substitute: &SubstituteValue{IOCS: []byte{0x80}}},
		"IOCS beyond 255 octets":            {IOCS: make([]byte, 256)},
	} {
		func() {
			defer func() {
				err, _ := recover().(error)
				if !errors.Is(err, profinet.ErrInvalidConfig) {
					t.Errorf("%s: panic %v, want ErrInvalidConfig", name, err)
				}
			}()
			v.Append(nil)
		}()
	}
}

func TestSubstitutionModeString(t *testing.T) {
	for m, want := range map[SubstitutionMode]string{SubstituteZero: "zero", SubstituteLastValue: "last value", SubstituteReplacement: "replacement value", 3: "SubstitutionMode(0x0003)"} {
		if got := m.String(); got != want {
			t.Errorf("%d: %q", uint16(m), got)
		}
	}
}

func FuzzRecordOutputData(f *testing.F) {
	f.Add(hx(goldenRecordOutputData))
	f.Add(hx(goldenRecordOutputDataPnet))
	f.Add(hx(goldenRecordOutputDataNoSubstitute))
	f.Fuzz(func(t *testing.T, b []byte) {
		blk, _, err := ReadBlock(b)
		if err != nil {
			return
		}
		blk.Header.Type = BlockRecordOutputData
		if v, err := DecodeRecordOutputData(blk); err == nil {
			stable(t, "RecordOutputData", v, func(v RecordOutputData) []byte { return v.Append(nil) }, DecodeRecordOutputData)
		}
	})
}
