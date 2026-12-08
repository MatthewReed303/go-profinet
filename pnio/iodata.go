// SPDX-License-Identifier: MIT

package pnio

import (
	"fmt"

	"github.com/otfabric/go-profinet"
)

// SubstitutionMode is the SubstitutionMode of a SubstituteValue block: what
// a device outputs instead of the controller's data while substitute values
// are active. Wireshark's PNIO dissector (pn_io_substitutionmode) and TI's
// PROFINET device API (PN_API_IOD_SUBST_*) name the same three values;
// 0x0003 to 0xFFFF are reserved.
type SubstitutionMode uint16

// Substitution modes.
const (
	SubstituteZero        SubstitutionMode = 0 // the substitute value is zero
	SubstituteLastValue   SubstitutionMode = 1 // the last output received
	SubstituteReplacement SubstitutionMode = 2 // a replacement value
)

// String names the mode.
func (m SubstitutionMode) String() string {
	switch m {
	case SubstituteZero:
		return "zero"
	case SubstituteLastValue:
		return "last value"
	case SubstituteReplacement:
		return "replacement value"
	default:
		return fmt.Sprintf("SubstitutionMode(%#04x)", uint16(m))
	}
}

// SubstituteValue is the SubstituteValue block (BlockSubstituteValue,
// 0x0014) of a RecordOutputDataObjectElement: SubstitutionMode, then the
// substitute data item as IOCS, data and IOPS, with the lengths of the
// enclosing element. The layout is p-net's pf_put_substitute_data; Wireshark's
// dissect_SubstituteValue_block reads SubstitutionMode and one IOCS and shows
// the rest as substitute data.
type SubstituteValue struct {
	Mode SubstitutionMode
	IOCS []byte
	Data []byte
	IOPS []byte
}

// RecordOutputData is the RecordOutputDataObjectElement block
// (BlockRecordOutputData, 0x0016), the record of index IndexRecordOutputData
// (0x8029): a submodule's output data as the device holds it. Its layout,
// block version 1.0 with SubstituteActiveFlag (Unsigned16), LengthIOCS and
// LengthIOPS (Unsigned8 each), LengthData (Unsigned16), the data item as
// IOCS, data and IOPS, then a SubstituteValue block, is the one Wireshark's
// dissect_RecordOutputDataObjectElement_block reads and p-net's
// pf_put_output_data writes.
//
// SubstituteActive is SubstituteActiveFlag: 0 in normal operation, 1 while
// substitute values are active, as TI's PROFINET device API defines it
// (PN_API_IOD_SUBST_NORMAL "IOXS are GOOD", PN_API_IOD_SUBST_ACTIVE "IOXS are
// not GOOD"). Substitute is nil when the block has none.
type RecordOutputData struct {
	SubstituteActive uint16
	IOCS             []byte
	Data             []byte
	IOPS             []byte
	Substitute       *SubstituteValue
}

// Append appends the RecordOutputDataObjectElement block. A Substitute's
// IOCS, data and IOPS must have the lengths of the element's own, which
// the block states once; other lengths, or more than 255 octets of IOCS or
// IOPS, panic with profinet.ErrInvalidConfig, as the other encoders of
// this package do for lengths their fields cannot express.
func (r *RecordOutputData) Append(b []byte) []byte {
	b, s := beginBlock(b, BlockRecordOutputData, 1, 0)
	b = appendU16(b, r.SubstituteActive)
	b = append(b, len8("LengthIOCS", len(r.IOCS)), len8("LengthIOPS", len(r.IOPS)))
	b = appendLen16(b, "LengthData", len(r.Data))
	b = append(b, r.IOCS...)
	b = append(b, r.Data...)
	b = append(b, r.IOPS...)
	if v := r.Substitute; v != nil {
		if len(v.IOCS) != len(r.IOCS) || len(v.Data) != len(r.Data) || len(v.IOPS) != len(r.IOPS) {
			panic(fmt.Errorf("pnio: %w: SubstituteValue of %d/%d/%d octets (IOCS/data/IOPS) in a RecordOutputDataObjectElement of %d/%d/%d", profinet.ErrInvalidConfig, len(v.IOCS), len(v.Data), len(v.IOPS), len(r.IOCS), len(r.Data), len(r.IOPS)))
		}
		var t int
		b, t = beginBlock(b, BlockSubstituteValue, 1, 0)
		b = appendU16(b, uint16(v.Mode))
		b = append(b, v.IOCS...)
		b = append(b, v.Data...)
		b = append(b, v.IOPS...)
		b = endBlock(b, t)
	}
	return endBlock(b, s)
}

// DecodeRecordOutputData decodes a RecordOutputDataObjectElement block of
// version 1.0. Its SubstituteValue block, when present, must be of version
// 1.0 and carry a data item of the element's lengths.
func DecodeRecordOutputData(blk RawBlock) (RecordOutputData, error) {
	var d RecordOutputData
	if blk.Header.Type != BlockRecordOutputData {
		return d, fmt.Errorf("pnio: %w: %s instead of RecordOutputDataObjectElement", profinet.ErrMalformed, blk.Header.Type)
	}
	if blk.Header.VersionHigh != 1 || blk.Header.VersionLow != 0 {
		return d, fmt.Errorf("pnio: %w: RecordOutputDataObjectElement version %d.%d", profinet.ErrUnsupported, blk.Header.VersionHigh, blk.Header.VersionLow)
	}
	r := newReader(blk.Body, "RecordOutputDataObjectElement")
	d.SubstituteActive = r.u16()
	lc, lp := int(r.u8()), int(r.u8())
	ld := int(r.u16())
	d.IOCS = r.copyBytes(lc)
	d.Data = r.copyBytes(ld)
	d.IOPS = r.copyBytes(lp)
	if r.err != nil || r.remaining() == 0 {
		return d, r.end()
	}
	sub, rest, err := ReadBlock(r.rest())
	if err != nil {
		return d, err
	}
	if len(rest) != 0 {
		return d, fmt.Errorf("pnio: %w: %d octets after the SubstituteValue block", profinet.ErrMalformed, len(rest))
	}
	if sub.Header.Type != BlockSubstituteValue {
		return d, fmt.Errorf("pnio: %w: %s instead of SubstituteValue", profinet.ErrMalformed, sub.Header.Type)
	}
	if sub.Header.VersionHigh != 1 || sub.Header.VersionLow != 0 {
		return d, fmt.Errorf("pnio: %w: SubstituteValue version %d.%d", profinet.ErrUnsupported, sub.Header.VersionHigh, sub.Header.VersionLow)
	}
	s := newReader(sub.Body, "SubstituteValue")
	v := &SubstituteValue{Mode: SubstitutionMode(s.u16())}
	v.IOCS = s.copyBytes(lc)
	v.Data = s.copyBytes(ld)
	v.IOPS = s.copyBytes(lp)
	if err := s.end(); err != nil {
		return d, err
	}
	d.Substitute = v
	return d, nil
}
