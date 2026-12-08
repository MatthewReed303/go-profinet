// SPDX-License-Identifier: MIT

package device

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/model"
	"github.com/otfabric/go-profinet/pnio"
)

func (d *Device) im0() pnio.IM0 {
	id := d.model.Identity
	sup := pnio.IMSupportIM1 | pnio.IMSupportIM2 | pnio.IMSupportIM3 | pnio.IMSupportIM4
	return pnio.IM0{
		VendorID:         id.VendorID,
		OrderID:          id.OrderID,
		SerialNumber:     id.SerialNumber,
		HardwareRevision: id.HardwareRevision,
		SoftwareRevision: id.SoftwareRevision,
		VersionMajor:     1,
		VersionMinor:     1,
		Supported:        sup,
	}
}

func isDAP(slot, subslot uint16) bool { return slot == 0 && subslot == model.SubslotDAP }

// readRecord serves one record. a is nil for an implicit read without a
// target AR.
func (d *Device) readRecord(ctx context.Context, a *ar, q pnio.ReadReq) ([]byte, error) {
	start := time.Now()
	b, err := d.readRecordData(ctx, a, q)
	d.met.OnRecord(a.controllerName(), "read", uint16(q.Index), time.Since(start), err)
	return b, err
}

func (d *Device) readRecordData(ctx context.Context, a *ar, q pnio.ReadReq) ([]byte, error) {
	// Indices below 0xC000 address one subslot, which must exist in the
	// API of the header; the others an API the device has.
	if q.Index < 0xC000 {
		sm, ok := d.model.Submodule(q.Slot, q.Subslot)
		if !ok {
			return nil, rwErr(pnio.RWInvalidSlot)
		}
		if sm.API != q.API {
			return nil, rwErr(pnio.RWInvalidArea)
		}
	} else if !d.hasAPI(q.API) {
		return nil, rwErr(pnio.RWInvalidArea)
	}
	// Every record the device would read from here on, its own included,
	// is decided first.
	if d.cfg.Authorize != nil {
		r := Request{Op: OpRead, Source: sourceOf(ctx), Implicit: ctx.Value(implicitKey{}) != nil,
			Record: RecordRequest{API: q.API, Slot: q.Slot, Subslot: q.Subslot, Index: q.Index, Length: q.Length}}
		if a != nil {
			r.AR = a.info()
			r.Record.AR = r.AR
		}
		if err := d.authorize(ctx, a, r); err != nil {
			err = recordRefusal(err)
			d.decided(r, a, asStatus(err, false), err)
			return nil, err
		}
		d.decided(r, a, pnio.Status{}, nil)
	}
	if b, ok, err := d.readPDev(q); ok {
		return b, err
	}
	if b, ok, err := d.readMRP(q); ok {
		return b, err
	}
	if b, ok, err := d.readSNMPRecord(q); ok {
		return b, err
	}
	switch q.Index {
	case pnio.IndexIM0, pnio.IndexIM1, pnio.IndexIM2, pnio.IndexIM3, pnio.IndexIM4:
		if !isDAP(q.Slot, q.Subslot) {
			return nil, errInvalidIndex
		}
		d.mu.Lock()
		im := d.im
		d.mu.Unlock()
		switch q.Index {
		case pnio.IndexIM0:
			m := d.im0()
			return m.Append(nil), nil
		case pnio.IndexIM1:
			return im.IM1.Append(nil), nil
		case pnio.IndexIM2:
			return im.IM2.Append(nil), nil
		case pnio.IndexIM3:
			return im.IM3.Append(nil), nil
		default:
			return im.IM4.Append(nil), nil
		}
	case pnio.IndexCMTrigger:
		// The read itself is the activity: its request held the CM
		// activity timer and its response restarts it (serve.go).
		return nil, nil
	case pnio.IndexIM0Filter:
		return d.im0Filter(), nil
	case pnio.IndexRealIdentAPI, pnio.IndexRealIdentAR, pnio.IndexRealIdentSlot, pnio.IndexRealIdentSubslot:
		return d.realIdent(q), nil
	case pnio.IndexAPIData:
		// The APIs of the device, API 0 among them, inside an AR or not
		// (as p-net answers it).
		return (&pnio.APIData{APIs: d.apis}).Append(nil), nil
	case pnio.IndexExpectedIdentAR, pnio.IndexExpectedIdentSlot, pnio.IndexExpectedIdentSubslot:
		if a == nil {
			return nil, rwErr(pnio.RWStateConflict)
		}
		return expectedIdent(a, q), nil
	case pnio.IndexModuleDiffAR:
		if a == nil {
			return nil, rwErr(pnio.RWStateConflict)
		}
		var locked map[key]bool
		if a.typ != pnio.ARTypeIOSAR {
			locked = d.lockedFor(a)
		}
		diff, _ := d.moduleDiff(a.expected, locked)
		if diff == nil {
			diff = &pnio.ModuleDiffBlock{}
		}
		return diff.Append(nil), nil
	case pnio.IndexDiagChannelSubslot, pnio.IndexDiagAllSubslot, pnio.IndexDiagDMQSSubslot,
		pnio.IndexDiagChannelSlot, pnio.IndexDiagAllSlot, pnio.IndexDiagDMQSSlot,
		pnio.IndexDiagChannelAR, pnio.IndexDiagAllAR, pnio.IndexDiagDMQSAR,
		pnio.IndexDiagChannelAPI, pnio.IndexDiagAllAPI, pnio.IndexDiagDMQSAPI, pnio.IndexDiagDMQSDevice:
		return d.diagnosis(q), nil
	case pnio.IndexRecordInputData:
		return d.recordInput(a, q)
	case pnio.IndexRecordOutputData:
		return d.recordOutput(q)
	case pnio.IndexPDPortDataReal:
		for _, p := range d.portData() {
			if p.Slot == q.Slot && p.Subslot == q.Subslot {
				return p.Append(nil), nil
			}
		}
		return nil, errInvalidIndex
	case pnio.IndexLogBook:
		// LogBookData with the local time and no entries; BlockLength 12:
		// the version, the 8-octet time and the entry count. A clock
		// before 1970 reads as 0.
		b := []byte{0x00, 0x19, 0, 12, 1, 0}
		b = binary.BigEndian.AppendUint64(b, uint64(max(time.Now().Unix(), 0)))
		b = binary.BigEndian.AppendUint16(b, 0)
		return b, nil
	default:
	}
	if q.Index.IsSubmoduleRecordIndex() {
		d.mu.Lock()
		v, ok := d.records[recKey{q.Slot, q.Subslot, q.Index}]
		v = append([]byte(nil), v...)
		d.mu.Unlock()
		if ok {
			return v, nil
		}
	}
	info := ARInfo{}
	if a != nil {
		info = a.info()
	}
	return d.handler.ReadRecord(ctx, RecordRequest{AR: info, API: q.API, Slot: q.Slot, Subslot: q.Subslot, Index: q.Index, Length: q.Length})
}

// writeRecord serves one write.
func (d *Device) writeRecord(ctx context.Context, a *ar, q pnio.WriteReq, data []byte) error {
	start := time.Now()
	err := d.writeRecordData(ctx, a, q, data)
	d.met.OnRecord(a.controllerName(), "write", uint16(q.Index), time.Since(start), err)
	return err
}

func (d *Device) writeRecordData(ctx context.Context, a *ar, q pnio.WriteReq, data []byte) error {
	sm, ok := d.model.Submodule(q.Slot, q.Subslot)
	if !ok {
		return rwErr(pnio.RWInvalidSlot)
	}
	if sm.API != q.API {
		return rwErr(pnio.RWInvalidArea)
	}
	// A submodule another IO controller owns is not this one's to write
	// (a device access AR may write anything).
	if a.typ != pnio.ARTypeIOSAR {
		if o := d.ownerOf(q.Slot, q.Subslot); o != nil && !owns(o, a) {
			return rwErr(pnio.RWAccessDenied)
		}
		if !srPrimary(a) {
			return errNotPrimary
		}
	}
	req := RecordRequest{AR: a.info(), API: q.API, Slot: q.Slot, Subslot: q.Subslot, Index: q.Index, Length: q.Length}
	// Every record the device would write from here on, its own included,
	// is decided first.
	if d.cfg.Authorize != nil {
		r := Request{Op: OpWrite, Source: sourceOf(ctx), AR: req.AR, Record: req, Data: append([]byte(nil), data...)}
		if err := d.authorize(ctx, a, r); err != nil {
			err = recordRefusal(err)
			d.decided(r, a, asStatus(err, true), err)
			return err
		}
		d.decided(r, a, pnio.Status{}, nil)
	}
	switch q.Index {
	case pnio.IndexIM1, pnio.IndexIM2, pnio.IndexIM3, pnio.IndexIM4:
		if !isDAP(q.Slot, q.Subslot) {
			return errInvalidIndex
		}
		blk, rest, err := pnio.ReadBlock(data)
		if err != nil || len(rest) != 0 {
			return rwErr(pnio.RWWriteLength)
		}
		var set func(m *IMData)
		switch q.Index {
		case pnio.IndexIM1:
			m, err := pnio.DecodeIM1(blk)
			if err != nil {
				return rwErr(pnio.RWInvalidParameter)
			}
			set = func(im *IMData) { im.IM1 = m }
		case pnio.IndexIM2:
			m, err := pnio.DecodeIM2(blk)
			if err != nil || !pnio.ValidIMDate(m.Date) {
				return rwErr(pnio.RWInvalidParameter)
			}
			set = func(im *IMData) { im.IM2 = m }
		case pnio.IndexIM3:
			m, err := pnio.DecodeIM3(blk)
			if err != nil {
				return rwErr(pnio.RWInvalidParameter)
			}
			set = func(im *IMData) { im.IM3 = m }
		default:
			m, err := pnio.DecodeIM4(blk)
			if err != nil {
				return rwErr(pnio.RWInvalidParameter)
			}
			set = func(im *IMData) { im.IM4 = m }
		}
		// The I&M records are saved before they change; concurrent writes
		// are serialized by the save.
		return d.writeIM(set)
	case pnio.IndexIM0:
		return rwErr(pnio.RWAccessDenied)
	default:
	}
	if handled, err := d.writePDev(q, data); handled {
		return err
	}
	if handled, err := d.writeMRP(q, data); handled {
		return err
	}
	if handled, err := d.writeSNMPRecord(q, data); handled {
		return err
	}
	if !q.Index.IsSubmoduleRecordIndex() {
		return errInvalidIndex
	}
	if r, ok := sm.Record(q.Index); ok {
		if r.ReadOnly {
			return rwErr(pnio.RWAccessDenied)
		}
		if len(data) != int(r.Length) {
			return rwErr(pnio.RWWriteLength)
		}
		req.Modeled = true
		if err := d.handler.WriteRecord(ctx, req, data); err != nil {
			return err
		}
		return d.storeRecord(ctx, a, q, data)
	}
	return d.handler.WriteRecord(ctx, req, data)
}

func (d *Device) im0Filter() []byte {
	// I&M0FilterDataSubmodule: the DAP identity submodule carries I&M0;
	// I&M0FilterDataDevice: it represents the device. BlockLength 24:
	// the version and the 22 octets appended below.
	sub := []byte{0x00, 0x30, 0, 24, 1, 0}
	dev := []byte{0x00, 0x32, 0, 24, 1, 0}
	dap := d.model.DAP
	sm, _ := dap.Submodule(model.SubslotDAP)
	for _, p := range []*[]byte{&sub, &dev} {
		b := *p
		b = binary.BigEndian.AppendUint16(b, 1) // APIs
		b = binary.BigEndian.AppendUint32(b, model.API)
		b = binary.BigEndian.AppendUint16(b, 1) // modules
		b = binary.BigEndian.AppendUint16(b, 0)
		b = binary.BigEndian.AppendUint32(b, dap.IdentNumber)
		b = binary.BigEndian.AppendUint16(b, 1) // submodules
		b = binary.BigEndian.AppendUint16(b, model.SubslotDAP)
		b = binary.BigEndian.AppendUint32(b, sm.IdentNumber)
		*p = b
	}
	return append(sub, dev...)
}

// filterIdent keeps the part of the identification a read addresses:
// everything at the AR level, the header's API at the API level, its API
// and slot at the slot level, and its API, slot and subslot at the
// subslot level.
func filterIdent(id pnio.IdentificationData, q pnio.ReadReq, level identLevel) pnio.IdentificationData {
	if level == levelAR {
		return id
	}
	out := pnio.IdentificationData{Expected: id.Expected}
	for _, a := range id.APIs {
		if a.API != q.API {
			continue
		}
		na := pnio.IdentAPI{API: a.API}
		for _, s := range a.Slots {
			if level != levelAPI && s.Slot != q.Slot {
				continue
			}
			ns := pnio.IdentSlot{Slot: s.Slot, IdentNumber: s.IdentNumber}
			for _, sm := range s.Submodules {
				if level != levelSubslot || sm.Subslot == q.Subslot {
					ns.Submodules = append(ns.Submodules, sm)
				}
			}
			na.Slots = append(na.Slots, ns)
		}
		out.APIs = append(out.APIs, na)
	}
	return out
}

// identLevel is the part of the device a record index addresses.
type identLevel int

const (
	levelSubslot identLevel = iota
	levelSlot
	levelAR
	levelAPI
)

// levelOf returns the level of a record index by its range: 0x8000 a
// subslot, 0xC000 a slot, 0xE000 the AR, 0xF000 an API (0xF800 and up,
// the device, is not an identification level).
func levelOf(i pnio.Index) identLevel {
	switch {
	case i < 0xC000:
		return levelSubslot
	case i < 0xE000:
		return levelSlot
	case i < 0xF000:
		return levelAR
	default:
		return levelAPI
	}
}

// portData returns the PDPortDataReal of the DAP's ports. Each of the
// device's ports reports its link state (up when the port does not report
// it) and the neighbors its LLDP agent knows as its peers; port
// submodules the device has no port for are down.
func (d *Device) portData() []pnio.PDPortDataReal {
	var out []pnio.PDPortDataReal
	for _, sm := range d.model.DAP.Submodules {
		if sm.Subslot < model.SubslotPort1 || sm.Subslot >= model.SubslotPort1+0xFF {
			continue
		}
		n := sm.Subslot - model.SubslotPort1 + 1
		p := pnio.PDPortDataReal{Slot: 0, Subslot: sm.Subslot, OwnPortID: fmt.Sprintf("port-%03d", n),
			LinkState: pnio.LinkStateDown, MediaType: 1}
		if dp := d.portBySubslot(sm.Subslot); dp != nil && dp.linkUp() {
			p.LinkState = pnio.LinkStateUp
			p.MAUType = 0x0010 // 100BASE-TX full duplex
			if dp.lldpA != nil {
				for _, nb := range dp.lldpA.Neighbors() {
					peer := pnio.PDPortPeer{PortID: nb.Frame.PortString(), ChassisID: nb.Frame.ChassisString(), MAC: nb.MAC}
					if nb.Frame.Delay != nil {
						peer.LineDelay = nb.Frame.Delay.Cable
					}
					p.Peers = append(p.Peers, peer)
				}
			}
		}
		out = append(out, p)
	}
	return out
}

func (d *Device) realIdent(q pnio.ReadReq) []byte {
	id := d.model.RealIdentification()
	id = filterIdent(id, q, levelOf(q.Index))
	return id.Append(nil)
}

func expectedIdent(a *ar, q pnio.ReadReq) []byte {
	id := pnio.IdentificationData{Expected: true}
	apis := map[uint32]int{}
	for _, b := range a.expected {
		for _, m := range b.Modules {
			i, ok := apis[m.API]
			if !ok {
				i = len(id.APIs)
				apis[m.API] = i
				id.APIs = append(id.APIs, pnio.IdentAPI{API: m.API})
			}
			s := pnio.IdentSlot{Slot: m.Slot, IdentNumber: m.IdentNumber}
			for _, sm := range m.Submodules {
				s.Submodules = append(s.Submodules, pnio.IdentSubmodule{Subslot: sm.Subslot, IdentNumber: sm.IdentNumber})
			}
			id.APIs[i].Slots = append(id.APIs[i].Slots, s)
		}
	}
	id = filterIdent(id, q, levelOf(q.Index))
	return id.Append(nil)
}

// apiOf returns the API of the plugged submodule in a slot and subslot,
// API 0 when there is none.
func (d *Device) apiOf(slot, subslot uint16) uint32 {
	if sm, ok := d.model.Submodule(slot, subslot); ok {
		return sm.API
	}
	return model.API
}

// hasAPI reports whether a plugged submodule belongs to an API (API 0
// always: the DAP's submodules belong to it).
func (d *Device) hasAPI(api uint32) bool {
	return slices.Contains(d.apis, api)
}

// diagnosis returns the DiagnosisData blocks in the scope of the index:
// the header's API, slot and subslot at the subslot level, its API and
// slot at the slot level, all of the AR, the header's API at the API
// level (0xF000), everything at the device level (0xF800).
func (d *Device) diagnosis(q pnio.ReadReq) []byte {
	d.mu.Lock()
	keys := make([]key, 0, len(d.diags))
	for k, v := range d.diags {
		if len(v) == 0 {
			continue
		}
		api := d.apiOf(k.slot, k.subslot)
		switch {
		case q.Index >= 0xF800: // the device
		case q.Index >= 0xF000:
			if api != q.API {
				continue
			}
		case q.Index >= 0xE000: // the AR
		case q.Index >= 0xC000:
			if api != q.API || k.slot != q.Slot {
				continue
			}
		default:
			if api != q.API || k.slot != q.Slot || k.subslot != q.Subslot {
				continue
			}
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].slot != keys[j].slot {
			return keys[i].slot < keys[j].slot
		}
		return keys[i].subslot < keys[j].subslot
	})
	dds := make([]pnio.DiagnosisData, 0, len(keys))
	for _, k := range keys {
		items := append([]pnio.DiagnosisItem(nil), d.diags[k]...)
		usi := diagUSI(items...)
		dds = append(dds, pnio.DiagnosisData{API: d.apiOf(k.slot, k.subslot), Slot: k.slot, Subslot: k.subslot, ChannelNumber: pnio.ChannelNumberSubmodule, ChannelProperties: pnio.ChanSpecAppears, USI: usi, Items: items})
	}
	d.mu.Unlock()
	// Encoded without mu: an encoder panic (too many diagnoses for a
	// block) is recovered by the caller and must not leave mu locked.
	var out []byte
	for i := range dds {
		out = dds[i].Append(out)
	}
	return out
}

// recordInput answers RecordInputDataObjectElement (0x8028): the input
// data of a submodule with its provider status and the controller's
// consumer status.
func (d *Device) recordInput(a *ar, q pnio.ReadReq) ([]byte, error) {
	d.imgMu.RLock()
	in, ok := d.inputs[key{q.Slot, q.Subslot}]
	var data []byte
	var iops uint8
	if ok {
		data = append([]byte(nil), in.data...)
		iops = in.iops
	}
	d.imgMu.RUnlock()
	if !ok {
		return nil, rwErr(pnio.RWInvalidSlot)
	}
	// The controller's consumer status of these inputs, from the AR's
	// output frames; bad without an AR or before the first frame.
	iocs := pnio.IOxSBad
	if a != nil {
		a.mu.Lock()
		if v, ok := a.iocs[key{q.Slot, q.Subslot}]; ok {
			iocs = v
		}
		a.mu.Unlock()
	}
	// BlockLength: the version, the four status octets, the data length
	// and the data. The model bounds a submodule's data to 1439 octets.
	n := len(data)
	if n > math.MaxUint16-8 {
		return nil, fmt.Errorf("device: input %d/%d: %w: %d octets exceed a block", q.Slot, q.Subslot, profinet.ErrInvalidConfig, n)
	}
	dl := uint16(n)
	b := binary.BigEndian.AppendUint16([]byte{0x00, 0x15}, dl+8)
	b = append(b, 1, 0, 1, iocs, 1, iops)
	b = binary.BigEndian.AppendUint16(b, dl)
	b = append(b, data...)
	return b, nil
}

// recordOutput answers RecordOutputDataObjectElement (0x8029): the output
// data of a submodule as the device holds it, with the controller's
// provider status and the device's consumer status, and a SubstituteValue
// block (the layout of p-net's pf_put_output_data, pnio.RecordOutputData).
//
// The data and IOPS are the last ones received from the AR that owns the
// submodule (storeOutputs; zero and BAD before the first frame, BAD once
// the AR is gone). The IOCS is GOOD while an AR owns the submodule, as the
// device sends it in that AR's input frames (fillInputs), BAD otherwise.
// SubstituteActiveFlag is 1 unless both are GOOD, as TI's PROFINET device
// API defines it ("substitute value active, IOXS are not GOOD"); p-net
// always reports 0.
//
// go-profinet applies no substitute value itself: what the outputs do while
// the IOPS is BAD is the application's (Device.Output reports the IOPS).
// The SubstituteValue block therefore states SubstitutionMode zero with
// zero data, the mode that claims no value of the application's. p-net
// sends mode zero too, with the last data as the substitute data, and marks
// substitution as not supported; the standard's text was not read.
func (d *Device) recordOutput(q pnio.ReadReq) ([]byte, error) {
	k := key{q.Slot, q.Subslot}
	d.imgMu.RLock()
	out, ok := d.outputs[k]
	var data []byte
	var iops, iocs uint8
	if ok {
		data = append([]byte(nil), out.data...)
		iops = out.iops
		iocs = pnio.IOxSBad
		if d.owner[k] != nil {
			iocs = pnio.IOxSGood
		}
	}
	d.imgMu.RUnlock()
	if !ok {
		return nil, rwErr(pnio.RWInvalidSlot)
	}
	// The block holds the data twice, in the element and in the
	// SubstituteValue; the model bounds a submodule's data to 1439 octets.
	if len(data) > (math.MaxUint16-32)/2 {
		return nil, fmt.Errorf("device: output %d/%d: %w: %d octets exceed a block", q.Slot, q.Subslot, profinet.ErrInvalidConfig, len(data))
	}
	r := pnio.RecordOutputData{
		IOCS: []byte{iocs},
		Data: data,
		IOPS: []byte{iops},
		Substitute: &pnio.SubstituteValue{
			Mode: pnio.SubstituteZero,
			IOCS: []byte{iocs},
			Data: make([]byte, len(data)),
			IOPS: []byte{iops},
		},
	}
	if iocs != pnio.IOxSGood || iops != pnio.IOxSGood {
		r.SubstituteActive = 1
	}
	return r.Append(nil), nil
}

// storeRecord keeps the value of a modeled record once the Handler
// accepted it, unless the write no longer counts: its request ended, its
// AR's abort was admitted or the AR left the device, the AR lost the
// submodule to another, or the device closed while the Handler ran. The
// write is then answered with "state conflict" and changes nothing that
// any AR reads. The check and the store are one step under d.mu, so a
// write either takes effect before the AR's end or not at all.
func (d *Device) storeRecord(ctx context.Context, a *ar, q pnio.WriteReq, data []byte) error {
	owned := a.typ == pnio.ARTypeIOSAR
	if !owned {
		o := d.ownerOf(q.Slot, q.Subslot)
		owned = o == nil || owns(o, a)
	}
	d.mu.Lock()
	live := owned && ctx.Err() == nil && !a.ended.Load() && !d.closed && d.ars[a.uuid] == a
	if live {
		d.records[recKey{q.Slot, q.Subslot, q.Index}] = append([]byte(nil), data...)
	}
	d.mu.Unlock()
	if !live {
		d.log.Infof("device: AR %s: write of record %d/%d %s ended before the Handler returned; not stored", a.uuid, q.Slot, q.Subslot, q.Index)
		return rwErr(pnio.RWStateConflict)
	}
	return nil
}
