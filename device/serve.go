// SPDX-License-Identifier: MIT

package device

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/internal/guard"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
)

// rpcOrder is the data representation of the calls the device makes; it
// must match the drep the RPC client sends (little endian).
var rpcOrder rpc.ByteOrder = binary.LittleEndian

// serveRPC dispatches a call of the PNIO device interface.
func (d *Device) serveRPC(ctx context.Context, req *rpc.Request) ([]byte, error) {
	if !pnio.IsObjectUUID(req.Header.Object) && !req.Header.Object.IsNil() {
		return nil, &rpc.Fault{Reject: true, Status: rpc.StatusUnknownIf}
	}
	o := req.Order()
	if d.cfg.Authorize != nil {
		ctx = context.WithValue(ctx, sourceKey{}, req.Addr)
	}
	argsMax, blocks, err := pnio.DecodeNDRRequest(req.Body, o)
	op := pnio.OpNum(req.Header.OpNum)
	if err != nil {
		return d.statusResponse(o, op, err, argsMax), nil
	}
	if d.appCode && runsApplication(op) {
		r := d.budget.Reserve(sourcePrefix(req.Addr))
		if r == nil {
			d.busy.Add(1)
			return pnio.AppendNDRResponse(nil, o, busyStatus(op), argsMax, nil), nil
		}
		defer r.Release()
		ctx = guard.WithReservation(ctx, r)
	}
	switch op {
	case pnio.OpConnect:
		creq, err := pnio.DecodeConnectRequest(blocks)
		if err != nil {
			d.connectRefused(req.Addr, rpc.UUID{}, err)
			return d.statusResponse(o, op, err, argsMax), nil
		}
		start := time.Now()
		resp, err := d.connect(ctx, req.Addr, &creq)
		d.met.OnConnect(creq.AR.StationName, time.Since(start), err)
		if err != nil {
			logx.Log(ctx, d.log, logx.Warn, "device: connect rejected", "source", req.Addr, "error", err)
			d.connectRefused(req.Addr, creq.AR.ARUUID, err)
			return d.statusResponse(o, op, err, argsMax), nil
		}
		return pnio.AppendNDRResponse(nil, o, pnio.Status{}, argsMax, resp.Append(nil)), nil
	case pnio.OpRelease, pnio.OpControl:
		out, err := d.control(ctx, req.Addr, op, blocks)
		if err != nil {
			return d.statusResponse(o, op, err, argsMax), nil
		}
		return pnio.AppendNDRResponse(nil, o, pnio.Status{}, argsMax, out), nil
	case pnio.OpRead, pnio.OpReadImplicit:
		out, st := d.read(ctx, op == pnio.OpReadImplicit, blocks)
		return pnio.AppendNDRResponse(nil, o, st, argsMax, out), nil
	case pnio.OpWrite:
		out, st := d.write(ctx, blocks)
		return pnio.AppendNDRResponse(nil, o, st, argsMax, out), nil
	default:
		return nil, &rpc.Fault{Reject: true, Status: rpc.StatusOpRangeError}
	}
}

// runsApplication reports whether a call of op may run application code
// on its RPC worker (Config.Authorize, the Handler's record and state
// methods, Config.Events, Config.Store): a Connect, Control, Read or
// Write. A Release runs none: its abort runs on the AR's teardown
// goroutine.
func runsApplication(op pnio.OpNum) bool {
	switch op {
	case pnio.OpConnect, pnio.OpControl, pnio.OpRead, pnio.OpReadImplicit, pnio.OpWrite:
		return true
	default:
		return false
	}
}

// sourcePrefix is the source an RPC request's reservation counts against:
// its IPv4 address, or the /64 of its IPv6 address. An address the device
// cannot read counts against the zero prefix, shared by all such.
func sourcePrefix(a net.Addr) netip.Prefix {
	var ip netip.Addr
	switch a := a.(type) {
	case *net.UDPAddr:
		ip, _ = netip.AddrFromSlice(a.IP)
	default:
		if ap, err := netip.ParseAddrPort(a.String()); err == nil {
			ip = ap.Addr()
		}
	}
	ip = ip.Unmap()
	switch {
	case ip.Is4():
		return netip.PrefixFrom(ip, 32)
	case ip.Is6():
		p, _ := ip.Prefix(64)
		return p
	default:
		return netip.Prefix{}
	}
}

// busyStatus is the answer to a call refused because every reservation
// for application code is taken: PNIORW "resource busy" for a Read or
// Write, CMRPC "out of memory" (the resources other than ARs) for a
// Connect or Control.
func busyStatus(op pnio.OpNum) pnio.Status {
	switch op {
	case pnio.OpRead, pnio.OpReadImplicit:
		return pnio.RWStatus(false, pnio.RWResourceBusy, 0)
	case pnio.OpWrite:
		return pnio.RWStatus(true, pnio.RWResourceBusy, 0)
	default:
		return pnio.ServiceStatus(serviceCode(op), pnio.Code1CMRPC, pnio.CMRPCOutOfMemory)
	}
}

// sourceKey and implicitKey carry the source address of an RPC request
// and the ReadImplicit mark to Config.Authorize.
type (
	sourceKey   struct{}
	implicitKey struct{}
)

func sourceOf(ctx context.Context) net.Addr {
	a, _ := ctx.Value(sourceKey{}).(net.Addr)
	return a
}

// statusResponse returns the NDR response of a failed call.
func (d *Device) statusResponse(o rpc.ByteOrder, op pnio.OpNum, err error, argsMax uint32) []byte {
	return pnio.AppendNDRResponse(nil, o, serviceStatus(op, err), argsMax, nil)
}

// serviceStatus is the status of a failed call: that of a
// *pnio.StatusError, or CMRPC "state conflict". It is zero for no error.
func serviceStatus(op pnio.OpNum, err error) pnio.Status {
	if err == nil {
		return pnio.Status{}
	}
	st := pnio.ServiceStatus(serviceCode(op), pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	if se, ok := errors.AsType[*pnio.StatusError](err); ok {
		st = se.Status
		if st.Code == 0 || st.Code == pnio.CodePNIO {
			st.Code = serviceCode(op)
		}
	}
	return st
}

// connectRefused reports a Connect answered with an error status.
func (d *Device) connectRefused(from net.Addr, uuid rpc.UUID, err error) {
	if d.cfg.Events != nil {
		d.emit(Event{Kind: EventConnectRefused, Op: OpConnect, Source: from, ARUUID: uuid, Status: serviceStatus(pnio.OpConnect, err), Err: err})
	}
}

func serviceCode(op pnio.OpNum) uint8 {
	switch op {
	case pnio.OpConnect:
		return pnio.CodeConnect
	case pnio.OpRelease:
		return pnio.CodeRelease
	case pnio.OpControl:
		return pnio.CodeControl
	case pnio.OpRead, pnio.OpReadImplicit:
		return pnio.CodeRead
	case pnio.OpWrite:
		return pnio.CodeWrite
	default:
		return pnio.CodePNIO
	}
}

// findAR returns the AR of a request, checking its session key.
func (d *Device) findAR(uuid rpc.UUID, sessionKey uint16, checkKey bool) (*ar, error) {
	d.mu.Lock()
	a := d.ars[uuid]
	d.mu.Unlock()
	// An AR whose abort was admitted is gone for the controller.
	if a == nil || checkKey && a.sessionKey != sessionKey || a.currentState() == ARStateClosed {
		return nil, &pnio.StatusError{Op: "find AR", Status: pnio.ServiceStatus(pnio.CodePNIO, pnio.Code1CMRPC, pnio.CMRPCARUUIDUnknown)}
	}
	a.touch()
	return a, nil
}

// control handles Release and Control calls.
func (d *Device) control(ctx context.Context, from net.Addr, op pnio.OpNum, blocks []byte) ([]byte, error) {
	blk, _, err := pnio.ReadBlock(blocks)
	if err != nil {
		return nil, &pnio.StatusError{Op: "control", Status: pnio.ServiceStatus(serviceCode(op), pnio.Code1CMRPC, pnio.CMRPCArgsLength)}
	}
	c, err := pnio.DecodeControlBlock(blk)
	if err != nil {
		return nil, err
	}
	a, err := d.findAR(c.ARUUID, c.SessionKey, true)
	if err != nil {
		return nil, err
	}
	// A Control (DControl: PrmEnd above all) holds the CM activity timer
	// until its response, like a Read or Write.
	defer a.holdCMI()()
	stateErr := func() error {
		return &pnio.StatusError{Op: "control", Status: pnio.ServiceStatus(serviceCode(op), pnio.Code1CMDEV, 0)}
	}
	resp := c.Response()
	// PrmBegin and PrmEnd are decided before they change the AR; a Release
	// ends what the Connect granted and is not asked (SECURITY.md).
	if dop := controlOp(op, c); dop != 0 {
		r := Request{Op: dop, Source: from, AR: a.info()}
		err := d.authorize(ctx, a, r)
		if err != nil {
			err = serviceRefusal("control", err)
		}
		d.decided(r, a, serviceStatus(op, err), err)
		if err != nil {
			return nil, err
		}
	}
	switch {
	case op == pnio.OpRelease && c.Type == pnio.BlockReleaseReq && c.Command&pnio.CmdRelease != 0:
		out := resp.Append(nil)
		// The response goes out before the AR is torn down.
		d.requestAbort(a, 0, false)
		return out, nil
	case op == pnio.OpControl && c.Type == pnio.BlockPrmEndReq && c.Command&pnio.CmdPrmEnd != 0:
		if err := a.transition(ARStateAppReadyPending); err != nil {
			return nil, stateErr()
		}
		d.prmEnd(a)
		return resp.Append(nil), nil
	case op == pnio.OpControl && c.Type == pnio.BlockPrmEndPlugReq && c.Command&pnio.CmdPrmEnd != 0:
		// The controller parameterized a submodule handed over to it
		// (owner.go); it is answered with ApplicationReady (plug).
		a.mu.Lock()
		busy := a.plugBusy
		a.mu.Unlock()
		if !busy || a.currentState() != ARStateData {
			return nil, stateErr()
		}
		select {
		case a.prmEndPlug <- c.AlarmSequence:
		default:
		}
		return resp.Append(nil), nil
	case op == pnio.OpControl && c.Type == pnio.BlockPrmBeginReq && c.Command&pnio.CmdPrmBegin != 0:
		if a.currentState() != ARStateData || a.typ == pnio.ARTypeIOSAR {
			return nil, stateErr()
		}
		if err := a.transition(ARStateParameterizing); err != nil {
			return nil, stateErr()
		}
		a.provider.SetDataStatus(a.provider.DataStatus() &^ 0x10)
		return resp.Append(nil), nil
	default:
		return nil, &pnio.StatusError{Op: "control", Status: pnio.ServiceStatus(serviceCode(op), pnio.Code1PrmEnd, 8)}
	}
}

// controlOp is the Operation Config.Authorize decides for a Control call;
// zero for a Release and for calls the device refuses itself.
func controlOp(op pnio.OpNum, c pnio.ControlBlock) Operation {
	if op != pnio.OpControl {
		return 0
	}
	switch {
	case (c.Type == pnio.BlockPrmEndReq || c.Type == pnio.BlockPrmEndPlugReq) && c.Command&pnio.CmdPrmEnd != 0:
		return OpPrmEnd
	case c.Type == pnio.BlockPrmBeginReq && c.Command&pnio.CmdPrmBegin != 0:
		return OpPrmBegin
	default:
		return 0
	}
}

// read handles Read and ReadImplicit.
func (d *Device) read(ctx context.Context, implicit bool, blocks []byte) ([]byte, pnio.Status) {
	blk, _, err := pnio.ReadBlock(blocks)
	if err != nil {
		return nil, pnio.ServiceStatus(pnio.CodeRead, pnio.Code1CMRPC, pnio.CMRPCArgsLength)
	}
	q, err := pnio.DecodeReadReq(blk)
	if err != nil {
		return nil, asStatus(err, false)
	}
	var a *ar
	if !implicit {
		if a, err = d.findAR(q.ARUUID, 0, false); err != nil {
			return nil, asStatus(err, false)
		}
	} else if !q.TargetARUUID.IsNil() {
		d.mu.Lock()
		a = d.ars[q.TargetARUUID]
		d.mu.Unlock()
	}
	if implicit && d.cfg.Authorize != nil {
		ctx = context.WithValue(ctx, implicitKey{}, true)
	}
	defer a.holdCMI()()
	// A record a peer can make too large for its block (diagnoses the
	// application kept adding, say) is answered with an error status.
	data, err := encodeSafely(func() ([]byte, error) { return d.readRecord(ctx, a, q) })
	if err != nil {
		return nil, asStatus(err, false)
	}
	n, ok := len32(len(data))
	if !ok || n > q.Length {
		n = q.Length
		data = data[:n]
	}
	h := pnio.ReadRes{Seq: q.Seq, ARUUID: q.ARUUID, API: q.API, Slot: q.Slot, Subslot: q.Subslot, Index: q.Index, Length: n}
	return append(h.Append(nil), data...), pnio.Status{}
}

// write handles Write, including WriteMultiple.
func (d *Device) write(ctx context.Context, blocks []byte) ([]byte, pnio.Status) {
	blk, rest, err := pnio.ReadBlock(blocks)
	if err != nil {
		return nil, pnio.ServiceStatus(pnio.CodeWrite, pnio.Code1CMRPC, pnio.CMRPCArgsLength)
	}
	q, err := pnio.DecodeWriteReq(blk)
	if err != nil {
		return nil, asStatus(err, true)
	}
	if uint64(q.Length) > uint64(len(rest)) {
		st := pnio.RWStatus(true, pnio.RWWriteLength, 0)
		return d.writeRes(q, st), st
	}
	a, err := d.findAR(q.ARUUID, 0, false)
	if err != nil {
		st := asStatus(err, true)
		return d.writeRes(q, st), st
	}
	defer a.holdCMI()()
	data := rest[:q.Length]
	if q.Index != pnio.IndexWriteMultiple {
		st := asStatus(d.writeRecord(ctx, a, q, data), true)
		return d.writeRes(q, st), st
	}
	items, err := pnio.SplitWriteMultiple(data)
	if err != nil {
		st := pnio.RWStatus(true, pnio.RWWriteLength, 0)
		return d.writeRes(q, st), st
	}
	// The response starts with the IODWriteResHeader of the WriteMultiple
	// itself (RecordDataLength 0), then one per item, as p-net answers and
	// Wireshark decodes it.
	outer := q
	outer.Length = 0
	out := d.writeRes(outer, pnio.Status{})
	var first pnio.Status
	for _, it := range items {
		h := it.Header
		h.ARUUID = q.ARUUID
		st := asStatus(d.writeRecord(ctx, a, h, it.Data), true)
		if first.OK() && !st.OK() {
			first = st
		}
		out = append(out, d.writeRes(h, st)...)
	}
	return out, first
}

func (d *Device) writeRes(q pnio.WriteReq, st pnio.Status) []byte {
	r := pnio.WriteRes{Seq: q.Seq, ARUUID: q.ARUUID, API: q.API, Slot: q.Slot, Subslot: q.Subslot, Index: q.Index, Length: q.Length, Status: st}
	return r.Append(nil)
}

// asStatus turns an error into the PNIO status of a read or write.
func asStatus(err error, write bool) pnio.Status {
	if err == nil {
		return pnio.Status{}
	}
	if se, ok := errors.AsType[*pnio.StatusError](err); ok {
		st := se.Status
		if st.Code == 0 || st.Code == pnio.CodePNIO {
			st.Code = pnio.CodeRead
			if write {
				st.Code = pnio.CodeWrite
			}
		}
		return st
	}
	code := pnio.RWReadError
	if write {
		code = pnio.RWWriteError
	}
	switch {
	case errors.Is(err, profinet.ErrNotFound):
		code = pnio.RWInvalidIndex
	case errors.Is(err, profinet.ErrUnsupported):
		code = pnio.RWFeatureNotSupport
	case errors.Is(err, profinet.ErrInvalidState):
		code = pnio.RWStateConflict
	}
	return pnio.RWStatus(write, code, 0)
}

var errInvalidIndex = RecordError(pnio.RWInvalidIndex, 0)

func rwErr(code1 uint8) error { return RecordError(code1, 0) }

var _ = fmt.Sprint

// len32 returns a length as uint32; ok is false when it does not fit.
func len32(n int) (uint32, bool) {
	if n < 0 || uint64(n) > math.MaxUint32 {
		return 0, false
	}
	return uint32(n), true
}

// encodeSafely runs f, which encodes with the pnio and alarm encoders.
// Those panic with an error matching profinet.ErrInvalidConfig when a
// length or count does not fit its field; encodeSafely returns that panic
// as the error. Any other panic is a bug elsewhere and propagates.
func encodeSafely(f func() ([]byte, error)) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok || !errors.Is(e, profinet.ErrInvalidConfig) {
				panic(r)
			}
			b, err = nil, e
		}
	}()
	return f()
}
