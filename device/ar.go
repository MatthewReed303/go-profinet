// SPDX-License-Identifier: MIT

package device

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/alarm"
	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/internal/hook"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/model"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
	"github.com/otfabric/go-profinet/rt"
)

// ar is one application relationship. Fields set at Connect are immutable
// once the Connect has built the AR (building); state, lastActivity and
// the alarm bookkeeping are guarded by mu.
type ar struct {
	d *Device

	uuid       rpc.UUID
	typ        pnio.ARType
	sessionKey uint16
	ctrlMAC    ethernet.MAC
	ctrlAddr   net.Addr
	ctrlObject rpc.UUID
	ctrlName   string
	ctrlPort   int
	cmiTimeout time.Duration
	// rejectDCPSet is RejectDCPsetRequests of the Connect's ARProperties:
	// while the AR exists the device refuses DCP Set requests.
	rejectDCPSet bool
	// rpcAct is the AR's own activity for its calls to the controller
	// (ApplicationReady): ARs do not share activities.
	rpcAct *rpc.Activity

	expected []pnio.ExpectedSubmoduleBlockReq
	// match are the submodules whose expected and real ident match;
	// which of them the AR owns is in Device.owner.
	match map[key]bool
	// seq orders the IOCARs by their Connect: ownership released by one
	// goes to the earliest other AR that expects the submodule.
	seq uint64

	inLayout, outLayout rt.Layout
	provider            *rt.Provider
	consumer            *rt.Consumer
	provTask, wdTask    *rt.Task
	cycle               time.Duration
	outTiming           outTiming
	// outSeen is set by the first output frame, outStatus the DataStatus
	// of the newest (OnOutput). Only storeOutputs uses them, which the
	// consumer calls one frame at a time.
	outSeen   bool
	outStatus rt.DataStatus

	alarmHigh, alarmLow *alarm.Endpoint
	alarmRef            uint16
	maxAlarmData        uint16
	alarmAckTimeout     time.Duration

	mu    sync.Mutex
	state ARState
	// building is set while the AR's Connect creates its alarm endpoints
	// and cyclic machinery. An abort that arrives meanwhile is kept in
	// early; the Connect carries it out when the AR is built and fails.
	building bool
	early    *abortRequest
	// events are the transitions not yet reported to the handler;
	// notifying is set while a goroutine reports them (see transition).
	events       []stateEvent
	notifying    bool
	lastActivity time.Time
	reason       pnio.AbortReason
	// peerAborted is set when the controller ended the AR with an ERR
	// PDU; the device answers it with its own (see abort).
	peerAborted bool
	// peerStatus is the status of the controller's ERR PDU.
	peerStatus pnio.Status
	// alarmSeq is the next AlarmSpecifier sequence number of each
	// priority (index 1 high): every alarm protocol machine counts its
	// own, as p-net and a CPU 1515-2 PN do in the recorded traffic
	// (testdata/captures, pnio-rs alarm frames).
	alarmSeq [2]uint16
	ackWait  map[ackKey]chan pnio.AlarmAck
	// alarmSem holds one alarm of each priority (index 1 high) from its
	// sequence number to its AlarmAck: the next waits, as p-net's alarm
	// machine only sends from its idle state (ALPMI W_ALARM) and queues
	// the others per priority (src/common/pf_alarm.c, rtlabs-com/p-net
	// v2.0.0).
	alarmSem [2]chan struct{}
	iocs     map[key]uint8 // the controller's consumer status of our inputs
	// cmiTimer is the CM activity timer: it runs from the Connect until
	// the AR reaches Data or ends (nil from then on). A Read, Write or
	// Control request on the AR stops it, and its response restarts it
	// with the full timeout once no other request holds it (cmiHeld).
	cmiTimer *time.Timer
	cmiHeld  int
	// outReady is set by the first output frame whose DataStatus is valid
	// or backup: the AR may go from WaitData to Data.
	outReady atomic.Bool
	// plugs are the submodules handed over to the AR whose Released
	// alarm still has to go out; plugBusy is set while plugs are worked
	// off (owner.go), and prmEndPlug carries the alarm sequence numbers
	// of the controller's PrmEnd (plug) meanwhile.
	plugs      []key
	plugBusy   bool
	prmEndPlug chan uint16
	// heir is the AR of the same controller that replaces this one; it
	// takes over its submodules (guarded by the device's imgMu).
	heir *ar
	// sr is set for an IOCARSR (system redundancy, sr.go).
	sr *srFields

	// The end of the AR (abort.go). aborting is set, under mu, when an
	// abort is admitted: from then on the AR refuses every record,
	// alarm, cyclic use and transition but the one to Closed, and the
	// abort's teardown is the only one. ended mirrors it for the cyclic
	// goroutines, which read it without the lock. ctx is cancelled at
	// the admission: what runs for the AR (PrmEnd, an AlarmAck the
	// alarm goroutine waits for) is no longer waited for. done is closed
	// when the teardown has released what the AR holds, finished when it
	// has also reported the end.
	aborting bool
	notify   bool
	ended    atomic.Bool
	ctx      context.Context
	stopCtx  context.CancelFunc
	done     chan struct{}
	finished chan struct{}
}

// outTiming is the timing of the output IOCR from the Connect.
type outTiming struct {
	SendClockFactor, ReductionRatio, WatchdogFactor, DataHoldFactor uint16
}

// abortRequest is an abort kept for the Connect that builds the AR.
type abortRequest struct {
	reason pnio.AbortReason
	notify bool
}

func (a *ar) info() ARInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.infoLocked()
}

func (a *ar) infoLocked() ARInfo {
	i := ARInfo{
		ID: a.seq, UUID: a.uuid, Type: a.typ, SessionKey: a.sessionKey, State: a.state,
		ControllerMAC: a.ctrlMAC, ControllerAddr: a.ctrlAddr, ControllerName: a.ctrlName,
		CycleNanos: int64(a.cycle), CloseReason: a.reason, RejectDCPSet: a.rejectDCPSet,
		SendClockFactor: a.outTiming.SendClockFactor, ReductionRatio: a.outTiming.ReductionRatio,
		WatchdogFactor: a.outTiming.WatchdogFactor, DataHoldFactor: a.outTiming.DataHoldFactor,
	}
	if a.provider != nil {
		i.InputFrameID = a.provider.FrameID()
	}
	if a.consumer != nil {
		i.OutputFrameID = a.consumer.FrameID()
		// The status alone, under the consumer's own lock, which it never
		// holds while it takes a.mu. Zero before the first frame.
		_, i.OutputStatus, _ = a.consumer.CopyData(nil)
	}
	return i
}

// transition moves the AR to state to, if the state machine allows it,
// and reports it.
func (a *ar) transition(to ARState) error {
	if err := a.commit(to); err != nil {
		return err
	}
	a.report()
	return nil
}

// commit moves the AR to state to, if the state machine allows it, and
// queues the transition for report. An AR whose abort was admitted moves
// to Closed only.
func (a *ar) commit(to ARState) error {
	a.mu.Lock()
	from := a.state
	if !CanTransition(from, to) || a.aborting && to != ARStateClosed {
		a.mu.Unlock()
		return fmt.Errorf("device: AR %s: %w: %s → %s", a.uuid, profinet.ErrInvalidState, from, to)
	}
	a.moveLocked(from, to)
	return nil
}

// transitionFrom moves the AR from state from to state to and reports it,
// in one step with the check of from: it reports false, changing nothing,
// when the AR is in another state or its abort was admitted. The
// ApplicationReady and the first output frame both move an AR to Data
// this way, and only one of them does.
func (a *ar) transitionFrom(from, to ARState) bool {
	a.mu.Lock()
	if a.state != from || a.aborting || !CanTransition(from, to) {
		a.mu.Unlock()
		return false
	}
	a.moveLocked(from, to)
	a.report()
	return true
}

// moveLocked sets the state and queues the transition for report; a.mu
// held, and released on return.
func (a *ar) moveLocked(from, to ARState) {
	a.state = to
	a.events = append(a.events, stateEvent{info: a.infoLocked(), from: from, to: to})
	a.mu.Unlock()
	a.d.log.Debugf("device: AR %s: %s → %s", a.uuid, from, to)
}

// report queues the transitions for the handler, unless another
// goroutine does: it then queues them after those before them. The
// handler learns of them on the observation goroutine.
func (a *ar) report() {
	a.mu.Lock()
	if a.notifying {
		a.mu.Unlock()
		return
	}
	// Report the transitions one at a time and in their order, without
	// holding the lock: a handler may call into the device, even cause
	// the next transition, which is then queued and reported after this.
	a.notifying = true
	for len(a.events) > 0 {
		ev := a.events[0]
		a.events = a.events[1:]
		a.mu.Unlock()
		a.d.met.OnStateChange(ev.info.ControllerName, ev.from.String(), ev.to.String(), nil)
		a.d.stateChanged(ev)
		a.mu.Lock()
	}
	a.notifying = false
	a.mu.Unlock()
}

// stateEvent is a transition to report to the handler.
type stateEvent struct {
	info     ARInfo
	from, to ARState
}

// currentState is the state the device acts on: Closed once an abort is
// admitted, while the AR's info still reports the state it is in until
// the teardown has released it.
func (a *ar) currentState() ARState {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.aborting {
		return ARStateClosed
	}
	return a.state
}

func (a *ar) touch() {
	a.mu.Lock()
	a.lastActivity = time.Now()
	a.mu.Unlock()
}

// validateIOCR checks an IOCR request; the returned status names the
// faulty field the way p-net and the standard number them.
func (d *Device) validateIOCR(c *pnio.IOCRBlockReq) *pnio.Status {
	bad := func(field uint8) *pnio.Status {
		s := pnio.ServiceStatus(pnio.CodeConnect, pnio.Code1IOCRBlock, field)
		return &s
	}
	if c.Type != pnio.IOCRInput && c.Type != pnio.IOCROutput {
		return bad(4)
	}
	// The RT class goes before LT: an RT_CLASS_UDP IOCR carries LT 0x0800
	// consistently, and what the device refuses is its RTClass. ErrorCode2
	// 7 is "Error in Parameter IOCRProperties" (Wireshark's checking rules
	// for IOCRBlockReq, pn_io_error_code2_pnio_2 in packet-pn.c), so a
	// Connect for RT_CLASS_UDP, RT_CLASS_3 or RT_CLASS_STREAM is answered
	// DB 81 02 07: this device has a data path for RT_CLASS_1/2 only.
	cls := c.RTClass()
	if cls != pnio.RTClass1 && cls != pnio.RTClass2 {
		return bad(7)
	}
	if c.LT != pnio.LT {
		return bad(6)
	}
	if c.DataLength < rt.MinDataLength || c.DataLength > rt.MaxDataLength {
		return bad(8)
	}
	lo, hi, _ := pnio.FrameIDRange(cls)
	if c.Type == pnio.IOCRInput && (c.FrameID < lo || c.FrameID > hi) {
		return bad(9)
	}
	if c.Type == pnio.IOCROutput && c.FrameID != pnio.FrameIDAssign && (c.FrameID < lo || c.FrameID > hi) {
		return bad(9)
	}
	scf := c.SendClockFactor
	if scf == 0 || scf > 128 || scf&(scf-1) != 0 {
		return bad(10)
	}
	rr := c.ReductionRatio
	if rr == 0 || rr > 512 || rr&(rr-1) != 0 || rr >= 256 && scf > 64 || rr == 512 && scf > 32 {
		return bad(11)
	}
	// MinDeviceInterval bounds the cycle, not the send clock; p-net, too,
	// refuses a shorter cycle for its ReductionRatio.
	if int(scf)*int(rr) < int(d.model.Capabilities.MinDeviceInterval) {
		return bad(11)
	}
	if c.Phase == 0 || c.Phase > rr {
		return bad(12)
	}
	if c.WatchdogFactor == 0 || c.WatchdogFactor > 0x1E00 {
		return bad(15)
	}
	if c.DataHoldFactor == 0 || c.DataHoldFactor > 0x1E00 {
		return bad(16)
	}
	if !c.MulticastMAC.IsZero() {
		return bad(18)
	}
	return nil
}

func (d *Device) validateAlarmCR(a *pnio.AlarmCRBlockReq) *pnio.Status {
	bad := func(field uint8) *pnio.Status {
		s := pnio.ServiceStatus(pnio.CodeConnect, pnio.Code1AlarmCR, field)
		return &s
	}
	switch {
	case a.Type != 1:
		return bad(4)
	case a.TransportUDP():
		// Alarms over UDP (RTA_CLASS_UDP), before LT, which is then 0x0800:
		// ErrorCode2 6 is "Error in Parameter AlarmCRProperties" (Wireshark,
		// pn_io_error_code2_pnio_4).
		return bad(6)
	case a.LT != pnio.LT:
		return bad(5)
	case a.RTATimeoutFactor == 0 || a.RTATimeoutFactor > 100:
		return bad(7)
	case a.RTARetries < 3 || a.RTARetries > 15:
		return bad(8)
	case a.MaxAlarmDataLength < 200 || a.MaxAlarmDataLength > 1432:
		return bad(10)
	}
	return nil
}

// shapes returns the IO shapes of the expected submodules.
func shapes(exp []pnio.ExpectedSubmoduleBlockReq) []rt.SubmoduleIO {
	var out []rt.SubmoduleIO
	for _, b := range exp {
		for _, m := range b.Modules {
			for _, s := range m.Submodules {
				out = append(out, rt.SubmoduleIO{API: m.API, Slot: m.Slot, Subslot: s.Subslot, Type: s.Type(), InputLen: s.InputLength(), OutputLen: s.OutputLength()})
			}
		}
	}
	return out
}

// moduleDiff compares the expected configuration with the real one. It
// returns the ModuleDiffBlock (nil when everything matches) and the
// submodules that match. The submodules in locked match but are owned by
// another IO controller's AR: they are reported as locked.
//
// A matching submodule the AR owns is Own (ARInfo 0) and is left out of the
// block unless it has a diagnosis, which sets Fault, MaintenanceRequired or
// MaintenanceDemanded in its SubmoduleState. This is p-net's
// pf_cmdev_generate_module_diff (pf_cmdev.c, rtlabs-com/p-net 1c3b0b4),
// which never reports ApplicationReadyPending. Reporting every submodule
// ApplicationReadyPending ("owned, but parameter checking is pending",
// p-net pf_types.h) made a soft-PLC IO controller skip all parameter
// writes between Connect and PrmEnd (go-profinet issue #72).
func (d *Device) moduleDiff(exp []pnio.ExpectedSubmoduleBlockReq, locked map[key]bool) (*pnio.ModuleDiffBlock, map[key]bool) {
	d.mu.Lock()
	diag := make(map[key]uint16, len(d.diags))
	for k, items := range d.diags {
		if st := diagState(items); st != 0 {
			diag[k] = st
		}
	}
	d.mu.Unlock()
	proper := map[key]bool{}
	var apis []pnio.DiffAPI
	addModule := func(api uint32, m pnio.DiffModule) {
		for i := range apis {
			if apis[i].API == api {
				apis[i].Modules = append(apis[i].Modules, m)
				return
			}
		}
		apis = append(apis, pnio.DiffAPI{API: api, Modules: []pnio.DiffModule{m}})
	}
	for _, b := range exp {
		for _, em := range b.Modules {
			// A module is plugged in an API when one of its submodules
			// belongs to it; a module without submodules is in API 0.
			rm, ok := d.model.Module(em.Slot)
			if ok && len(rm.Submodules) > 0 {
				ok = slices.ContainsFunc(rm.Submodules, func(s model.Submodule) bool { return s.API == em.API })
			} else if ok {
				ok = em.API == model.API
			}
			if !ok {
				dm := pnio.DiffModule{Slot: em.Slot, IdentNumber: em.IdentNumber, State: pnio.ModuleStateNoModule}
				addModule(em.API, dm)
				continue
			}
			dm := pnio.DiffModule{Slot: em.Slot, IdentNumber: rm.IdentNumber, State: pnio.ModuleStateProper}
			if rm.IdentNumber != em.IdentNumber {
				dm.State = pnio.ModuleStateWrong
			}
			for _, es := range em.Submodules {
				rs, ok := rm.Submodule(es.Subslot)
				if ok && rs.API != em.API {
					// The subslot's submodule belongs to another API.
					ok = false
				}
				st := pnio.SubmStateFormat
				switch {
				case !ok:
					st |= pnio.SubmStateIdentNoSubmodule
					dm.Submodules = append(dm.Submodules, pnio.DiffSubmodule{Subslot: es.Subslot, IdentNumber: es.IdentNumber, State: st})
					continue
				case rs.IdentNumber != es.IdentNumber || rs.InputLen != es.InputLength() || rs.OutputLen != es.OutputLength():
					st |= pnio.SubmStateIdentWrong
					dm.Submodules = append(dm.Submodules, pnio.DiffSubmodule{Subslot: es.Subslot, IdentNumber: rs.IdentNumber, State: st})
					continue
				}
				if dm.State == pnio.ModuleStateProper {
					proper[key{em.Slot, es.Subslot}] = true
				}
				if locked[key{em.Slot, es.Subslot}] {
					// Another IO controller's AR owns it (shared device).
					st |= pnio.SubmStateARInfoCtrlLock
					dm.Submodules = append(dm.Submodules, pnio.DiffSubmodule{Subslot: es.Subslot, IdentNumber: rs.IdentNumber, State: st})
					continue
				}
				if ds := diag[key{em.Slot, es.Subslot}]; ds != 0 {
					// Own and OK, listed for its diagnosis (as p-net).
					dm.Submodules = append(dm.Submodules, pnio.DiffSubmodule{Subslot: es.Subslot, IdentNumber: rs.IdentNumber, State: st | ds})
				}
			}
			if dm.State != pnio.ModuleStateProper || len(dm.Submodules) > 0 {
				addModule(em.API, dm)
			}
		}
	}
	if len(apis) == 0 {
		return nil, proper
	}
	sort.Slice(apis, func(i, j int) bool { return apis[i].API < apis[j].API })
	return &pnio.ModuleDiffBlock{APIs: apis}, proper
}

// diagState returns the SubmoduleState bits of a submodule's diagnoses:
// Fault for a diagnosis, MaintenanceRequired or MaintenanceDemanded by the
// Maintenance field of the ChannelProperties (IEC 61158-6-10 coding as
// Wireshark's packet-dcerpc-pn-io.c dissects it). A qualified diagnosis
// sets none of them.
func diagState(items []pnio.DiagnosisItem) uint16 {
	var st uint16
	for _, it := range items {
		switch it.ChannelProperties & pnio.ChanMaintQualified {
		case 0:
			st |= pnio.SubmStateDiagInfo
		case pnio.ChanMaintRequired:
			st |= pnio.SubmStateMaintRequired
		case pnio.ChanMaintDemanded:
			st |= pnio.SubmStateMaintDemanded
		default:
		}
	}
	return st
}

// connect handles a Connect request.
func (d *Device) connect(ctx context.Context, from net.Addr, req *pnio.ConnectRequest) (*pnio.ConnectResponse, error) {
	arb := &req.AR
	fail := func(code1, code2 uint8) (*pnio.ConnectResponse, error) {
		return nil, &pnio.StatusError{Op: "connect", Status: pnio.ServiceStatus(pnio.CodeConnect, code1, code2)}
	}
	switch arb.Type {
	case pnio.ARTypeIOCARSingle:
	case pnio.ARTypeIOCARSR:
		if d.cfg.SystemRedundancy == nil {
			return fail(pnio.Code1ARBlock, 4)
		}
	case pnio.ARTypeIOSAR:
		if d.cfg.RejectSupervisorAR {
			return fail(pnio.Code1ARBlock, 4)
		}
	default:
		return fail(pnio.Code1ARBlock, 4)
	}
	if !pnio.IsObjectUUID(arb.InitiatorObject) {
		return fail(pnio.Code1ARBlock, 8)
	}
	if arb.ActivityTimeoutFactor == 0 || arb.ActivityTimeoutFactor > 1000 {
		return fail(pnio.Code1ARBlock, 10)
	}
	if arb.ARUUID.IsNil() {
		return fail(pnio.Code1ARBlock, 5)
	}
	iosar := arb.Type == pnio.ARTypeIOSAR
	var in, out *pnio.IOCRBlockReq
	for i := range req.IOCRs {
		c := &req.IOCRs[i]
		if st := d.validateIOCR(c); st != nil {
			return nil, &pnio.StatusError{Op: "connect", Status: *st}
		}
		switch {
		case c.Type == pnio.IOCRInput && in == nil:
			in = c
		case c.Type == pnio.IOCROutput && out == nil:
			out = c
		default:
			return fail(pnio.Code1IOCRBlock, 4)
		}
	}
	if !iosar && (in == nil || out == nil) {
		return fail(pnio.Code1CMRPC, pnio.CMRPCIOCRMissing)
	}
	if !iosar && req.AlarmCR == nil {
		return fail(pnio.Code1CMRPC, pnio.CMRPCAlarmCRCount)
	}
	if req.AlarmCR != nil {
		if st := d.validateAlarmCR(req.AlarmCR); st != nil {
			return nil, &pnio.StatusError{Op: "connect", Status: *st}
		}
	}
	if !iosar && len(req.Expected) == 0 {
		return fail(pnio.Code1ExpSubm, 1)
	}
	if !iosar && (in.SendClockFactor != out.SendClockFactor || in.RTClass() != out.RTClass()) {
		return fail(pnio.Code1IOCRBlock, 10)
	}

	// Layouts follow the expected configuration, which is what the
	// controller computed its offsets from.
	var inL, outL rt.Layout
	if !iosar {
		sh := shapes(req.Expected)
		var err error
		if inL, err = rt.LayoutFromIOCR(in, sh); err != nil {
			logx.Log(ctx, d.log, logx.Warn, "device: connect: input IOCR does not fit", "source", from, "error", err)
			return fail(pnio.Code1IOCRBlock, 19)
		}
		if outL, err = rt.LayoutFromIOCR(out, sh); err != nil {
			logx.Log(ctx, d.log, logx.Warn, "device: connect: output IOCR does not fit", "source", from, "error", err)
			return fail(pnio.Code1IOCRBlock, 19)
		}
	}

	// The application decides before anything of an AR this Connect
	// replaces is touched and before the Connect holds a reservation.
	asked, decided := (*ar)(nil), d.cfg.Authorize != nil
	if decided {
		d.mu.Lock()
		asked = d.rerunOfLocked(arb)
		d.mu.Unlock()
		r := connectRequest(from, req, asked)
		dctx, cancel := context.WithTimeout(ctx, time.Duration(arb.ActivityTimeoutFactor)*100*time.Millisecond)
		err := d.authorize(dctx, nil, r)
		cancel()
		if err != nil {
			err = serviceRefusal("connect", err)
		}
		d.decided(r, nil, serviceStatus(pnio.OpConnect, err), err)
		if err != nil {
			return nil, err
		}
	}

	d.mu.Lock()
	if d.closed || d.resetting {
		d.mu.Unlock()
		return fail(pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	}
	if d.connecting[arb.ARUUID] {
		d.mu.Unlock()
		return fail(pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	}
	rerun := d.rerunOfLocked(arb)
	if decided && rerun != asked {
		// The decision was asked about another AR to replace.
		d.mu.Unlock()
		return fail(pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	}
	// Connects in progress hold a reservation, so that concurrent ones
	// cannot exceed MaxARs between this check and the insertion. Several
	// IO controllers may connect (shared device): each submodule belongs
	// to one of them (claimOwnership).
	// An AR that a Connect in progress replaces counts once: its
	// replacement holds a reservation already.
	count := d.reserved
	for _, a := range d.ars {
		if a != rerun && !d.replacing[a] {
			count++
		}
	}
	if count >= d.model.Capabilities.MaxARs {
		d.mu.Unlock()
		return fail(pnio.Code1CMRPC, pnio.CMRPCOutOfARs)
	}
	d.reserved++
	if !iosar {
		d.reservedIO++
	}
	d.connecting[arb.ARUUID] = true
	if rerun != nil {
		d.replacing[rerun] = true
	}
	d.arSeq++
	seq := d.arSeq
	d.mu.Unlock()
	// The reservation ends when the AR enters d.ars (it then counts
	// itself), or when the Connect fails.
	reservedHeld := true
	unreserve := func() {
		if reservedHeld {
			reservedHeld = false
			d.reserved--
			if !iosar {
				d.reservedIO--
			}
		}
	}
	defer func() {
		d.mu.Lock()
		unreserve()
		delete(d.connecting, arb.ARUUID)
		if rerun != nil {
			delete(d.replacing, rerun)
		}
		d.mu.Unlock()
	}()
	a := &ar{
		d:            d,
		uuid:         arb.ARUUID,
		typ:          arb.Type,
		sessionKey:   arb.SessionKey,
		ctrlMAC:      arb.InitiatorMAC,
		ctrlAddr:     from,
		ctrlObject:   arb.InitiatorObject,
		ctrlName:     arb.StationName,
		ctrlPort:     d.cfg.ControllerRPCPort,
		rejectDCPSet: arb.Properties&pnio.ARPropRejectDCPSet != 0,
		cmiTimeout:   time.Duration(arb.ActivityTimeoutFactor) * 100 * time.Millisecond,
		expected:     req.Expected,
		inLayout:     inL,
		outLayout:    outL,
		ackWait:      map[ackKey]chan pnio.AlarmAck{},
		iocs:         map[key]uint8{},
		lastActivity: time.Now(),
		seq:          seq,
		prmEndPlug:   make(chan uint16, 16),
		building:     true,
		done:         make(chan struct{}),
		finished:     make(chan struct{}),
	}
	a.ctx, a.stopCtx = context.WithCancel(context.Background())
	if req.ARRPC != nil && req.ARRPC.InitiatorRPCServerPort != 0 {
		a.ctrlPort = int(req.ARRPC.InitiatorRPCServerPort)
	}
	_, a.match = d.moduleDiff(req.Expected, nil)
	if rerun != nil {
		// The submodules of the replaced AR go to the new one, not to
		// another controller's.
		d.setHeir(rerun, a)
		d.abort(rerun, pnio.AbortRerun, true)
	}
	if arb.Type == pnio.ARTypeIOCARSR {
		if err := d.srJoin(a, req); err != nil {
			return nil, err
		}
	}
	var locked map[key]bool
	if !iosar {
		locked = d.claimOwnership(a)
	}
	var undoPDev func() // set for an IOCAR, which resets its ports
	if arb.Type == pnio.ARTypeIOCARSingle {
		undoPDev = d.resetPDev(a, locked)
	}
	diff, _ := d.moduleDiff(req.Expected, locked)
	// A Connect that fails from here on gives its submodules back, and the
	// port state it reset.
	established := false
	defer func() {
		if !established && !iosar {
			d.releaseOwnership(a)
			d.srLeave(a)
			if undoPDev != nil {
				undoPDev()
			}
		}
	}()

	resp := &pnio.ConnectResponse{
		AR: pnio.ARBlockRes{Type: arb.Type, ARUUID: arb.ARUUID, SessionKey: arb.SessionKey, ResponderMAC: d.mux.HardwareAddr(), UDPRTPort: pnio.LT},
	}
	if req.ARRPC != nil {
		resp.ARRPC = &pnio.ARRPCBlockReq{InitiatorRPCServerPort: d.rpcPort}
	}
	resp.ModuleDiff = diff
	resp.ARServer = &pnio.ARServerBlock{StationName: d.StationName()}

	if !iosar {
		outID, err := d.allocFrameID(a, out)
		if err != nil {
			return fail(pnio.Code1CMRPC, pnio.CMRPCOutOfMemory)
		}
		a.cycle = time.Duration(rt.CycleNanos(in.SendClockFactor, in.ReductionRatio))
		a.outTiming = outTiming{out.SendClockFactor, out.ReductionRatio, out.WatchdogFactor, out.DataHoldFactor}
		resp.IOCRs = []pnio.IOCRBlockRes{
			{Type: in.Type, Reference: in.Reference, FrameID: in.FrameID},
			{Type: out.Type, Reference: out.Reference, FrameID: outID},
		}
		if err := d.openAlarms(a, req.AlarmCR); err != nil {
			d.releaseFrameID(a, outID)
			return fail(pnio.Code1CMRPC, pnio.CMRPCOutOfMemory)
		}
		resp.AlarmCR = &pnio.AlarmCRBlockRes{Type: 1, LocalAlarmReference: a.alarmRef, MaxAlarmDataLength: a.maxAlarmData}
		d.startCyclic(a, in, out, outID)
	} else if req.AlarmCR != nil {
		if err := d.openAlarms(a, req.AlarmCR); err != nil {
			return fail(pnio.Code1CMRPC, pnio.CMRPCOutOfMemory)
		}
		resp.AlarmCR = &pnio.AlarmCRBlockRes{Type: 1, LocalAlarmReference: a.alarmRef, MaxAlarmDataLength: a.maxAlarmData}
	}

	if h := d.connectHook; h != nil {
		h(a, connectBuilt)
	}
	// The AR is built: from here an abort acts on it at once. One that
	// arrived while it was built ends it now, with everything it started.
	a.mu.Lock()
	a.building = false
	early := a.early
	a.early = nil
	a.mu.Unlock()
	if early != nil {
		d.abort(a, early.reason, early.notify)
		return fail(pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	}
	if h := d.connectHook; h != nil {
		h(a, connectAbortable)
	}
	d.mu.Lock()
	if d.closed || d.resetting {
		// Close or a reset ran meanwhile and aborted the ARs it found:
		// this one ends here, with what it started.
		d.mu.Unlock()
		d.abort(a, pnio.AbortDeactivated, false)
		return fail(pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	}
	d.ars[a.uuid] = a
	unreserve()
	d.mu.Unlock()
	established = true
	// ended is the answer for an AR that an abort closed before its first
	// transition: the abort released what the AR held; the entry, which
	// the abort may not have found yet, goes as well.
	ended := func() (*pnio.ConnectResponse, error) {
		d.mu.Lock()
		if d.ars[a.uuid] == a {
			delete(d.ars, a.uuid)
		}
		d.mu.Unlock()
		return fail(pnio.Code1CMRPC, pnio.CMRPCStateConflict)
	}
	if iosar {
		if err := a.transition(ARStateData); err != nil {
			return ended()
		}
		d.watchIdle(a)
	} else {
		// The controller found the device: it stops announcing itself. The
		// responder starts after the RPC server, so it may not exist yet.
		d.mu.Lock()
		r := d.dcpR
		d.mu.Unlock()
		if r != nil {
			r.StopHello()
		}
		if err := a.transition(ARStateParameterizing); err != nil {
			return ended()
		}
		a.mu.Lock()
		if !a.aborting {
			a.cmiTimer = time.AfterFunc(a.cmiTimeout, func() { d.cmiExpired(a) })
		}
		a.mu.Unlock()
	}
	logx.Log(ctx, d.log, logx.Info, "device: AR established", "ar", a.uuid, "type", a.typ, "controller", a.ctrlName, "source", from)
	return resp, nil
}

// allocFrameID gives the AR a the FrameID of its output CR.
func (d *Device) allocFrameID(a *ar, out *pnio.IOCRBlockReq) (uint16, error) {
	lo, hi, _ := pnio.FrameIDRange(out.RTClass())
	d.mu.Lock()
	defer d.mu.Unlock()
	if out.FrameID != pnio.FrameIDAssign && d.frameIDs[out.FrameID] == nil {
		d.frameIDs[out.FrameID] = a
		return out.FrameID, nil
	}
	for id := lo; lo <= hi; id++ {
		if d.frameIDs[id] == nil {
			d.frameIDs[id] = a
			return id, nil
		}
		if id == hi {
			break
		}
	}
	return 0, fmt.Errorf("device: %w: no free FrameID", profinet.ErrResourceExhausted)
}

// releaseFrameID gives back the FrameID id of the AR a; one that another
// AR holds now stays with it.
func (d *Device) releaseFrameID(a *ar, id uint16) {
	d.mu.Lock()
	released := d.frameIDs[id] == a
	if released {
		delete(d.frameIDs, id)
	}
	d.mu.Unlock()
	if h := d.frameIDHook; released && h != nil {
		h(a, id)
	}
}

func (d *Device) openAlarms(a *ar, req *pnio.AlarmCRBlockReq) error {
	d.mu.Lock()
	alloc := d.allocAlarmRef
	d.mu.Unlock()
	if alloc == nil {
		alloc = d.alarms.AllocRef
	}
	a.alarmRef = alloc()
	a.maxAlarmData = min(req.MaxAlarmDataLength, 1432)
	a.alarmAckTimeout = time.Duration(req.RTATimeoutFactor) * 100 * time.Millisecond * time.Duration(req.RTARetries+1)
	base := alarm.EndpointConfig{
		LocalRef:  a.alarmRef,
		RemoteRef: req.LocalAlarmReference,
		RemoteMAC: a.ctrlMAC,
		Timeout:   time.Duration(req.RTATimeoutFactor) * 100 * time.Millisecond,
		Retries:   int(req.RTARetries),
		OnData:    func(b []byte) { d.alarmData(a, b) },
		OnErr: func(st pnio.Status) {
			// On the alarm manager's goroutine: the abort logs the status.
			a.mu.Lock()
			a.peerAborted = true
			a.peerStatus = st
			a.mu.Unlock()
			d.requestAbort(a, pnio.AbortReason(st.Code2), false)
		},
	}
	var err error
	hi := base
	hi.High = true
	if a.alarmHigh, err = d.alarms.Open(hi); err != nil {
		return err
	}
	if a.alarmLow, err = d.alarms.Open(base); err != nil {
		a.alarmHigh.Close()
		return err
	}
	return nil
}

// startCyclic creates the provider of the input CR and the consumer of
// the output CR and schedules them.
func (d *Device) startCyclic(a *ar, in, out *pnio.IOCRBlockReq, outID uint16) {
	step := in.SendClockFactor * in.ReductionRatio
	a.provider = rt.NewProvider(rt.ProviderConfig{
		FrameID:     in.FrameID,
		DataLength:  in.DataLength,
		Dst:         a.ctrlMAC,
		Src:         d.mux.HardwareAddr(),
		VLAN:        in.TagHeader & 0x0FFF,
		CounterStep: step,
		Send:        d.mux.Send,
		Fill:        func(c []byte) { d.fillInputs(a, c) },
	})
	// Fill and Send are the library's own: Tick calls them itself.
	hook.RTProviderInline(a.provider)
	// Until the application is ready the provider reports STOP.
	a.provider.SetDataStatus(rt.StatePrimary | rt.DataValid | rt.StationOK)
	outCycle := time.Duration(rt.CycleNanos(out.SendClockFactor, out.ReductionRatio))
	a.consumer = rt.NewConsumer(rt.ConsumerConfig{
		FrameID:    outID,
		DataLength: out.DataLength,
		Src:        a.ctrlMAC,
		Watchdog:   time.Duration(out.DataHoldFactor) * outCycle,
		// The data hold time starts with the first frame; until then the
		// CM activity timer bounds the wait (WaitData). p-net's consumer
		// does not check it before its first frame either
		// (src/common/pf_cpm_driver_sw.c, state FRUN).
	})
	hook.RTInline(a.consumer, func(c []byte, s rt.DataStatus) {
		if d.storeOutputs(a, c, s) {
			d.outs.Post(d.cfg.OnOutput)
		}
	})
	d.disp.Add(a.consumer)
	ctx := d.ctx
	// Once an abort is admitted the AR's tasks do nothing until its
	// teardown removes them.
	a.provTask = d.sched.Add(a.cycle, func(time.Time) {
		if !a.ended.Load() {
			a.provider.Tick(ctx)
		}
	})
	a.wdTask = d.sched.Add(outCycle, func(now time.Time) {
		// On the scheduler: the teardown logs the reason.
		if !a.ended.Load() && a.consumer.Check(now) {
			d.requestAbort(a, pnio.AbortConsumerDHT, true)
		}
	})
}

// fillInputs builds the input C_SDU, on the scheduler goroutine.
func (d *Device) fillInputs(a *ar, c []byte) {
	d.imgMu.RLock()
	defer d.imgMu.RUnlock()
	for _, o := range a.inLayout.Objects {
		k := key{o.Slot, o.Subslot}
		in := d.inputs[k]
		dst := c[o.Offset : o.Offset+o.Length]
		if in == nil || !owns(d.owner[k], a) || len(in.data) != int(o.Length) {
			clear(dst)
			c[o.IOPSOffset()] = pnio.IOxSBad
			continue
		}
		copy(dst, in.data)
		c[o.IOPSOffset()] = in.iops
	}
	for _, s := range a.inLayout.IOCS {
		if owns(d.owner[key{s.Slot, s.Subslot}], a) {
			c[s.Offset] = pnio.IOxSGood
		} else {
			c[s.Offset] = pnio.IOxSBad
		}
	}
}

// storeOutputs copies the output C_SDU into the output images, on the
// dispatcher goroutine. It reports whether OnOutput is due: the frame is
// the AR's first, its DataStatus is another than the last frame's, or it
// changed the data or the IOPS of a submodule.
func (d *Device) storeOutputs(a *ar, c []byte, s rt.DataStatus) (changed bool) {
	if a.ended.Load() {
		return false
	}
	changed = !a.outSeen || s != a.outStatus
	a.outSeen, a.outStatus = true, s
	// The consumer delivers qualifying frames only (valid or backup); the
	// first makes the AR ready for Data, as the CPM leaves FRUN on it.
	if a.outReady.CompareAndSwap(false, true) {
		d.wg.Go(func() { d.toData(a, ARStateWaitData) })
	}
	if !s.Valid() {
		return changed
	}
	// Of an AR set, the primary's outputs alone are applied.
	if a.sr != nil && !d.srOutput(a, s) {
		return changed
	}
	d.imgMu.Lock()
	for _, o := range a.outLayout.Objects {
		k := key{o.Slot, o.Subslot}
		out := d.outputs[k]
		if out == nil || !owns(d.owner[k], a) || len(out.data) != int(o.Length) {
			continue
		}
		data, iops := c[o.Offset:o.Offset+o.Length], c[o.IOPSOffset()]
		if !s.Running() {
			iops = pnio.IOxSBad
		}
		changed = changed || iops != out.iops || !bytes.Equal(data, out.data)
		copy(out.data, data)
		out.iops = iops
	}
	d.imgMu.Unlock()
	a.mu.Lock()
	for _, st := range a.outLayout.IOCS {
		a.iocs[key{st.Slot, st.Subslot}] = c[st.Offset]
	}
	a.mu.Unlock()
	return changed
}

// watchIdle releases an IOSAR without traffic for its activity timeout.
func (d *Device) watchIdle(a *ar) {
	d.goTracked(func() {
		t := time.NewTicker(max(a.cmiTimeout/4, 50*time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-t.C:
				a.mu.Lock()
				idle := time.Since(a.lastActivity)
				closed := a.aborting || a.state == ARStateClosed
				a.mu.Unlock()
				if closed {
					return
				}
				if idle > a.cmiTimeout {
					d.log.Infof("device: IOSAR %s idle for %s, released", a.uuid, idle.Round(time.Millisecond))
					d.requestAbort(a, pnio.AbortCMITimeout, false)
					return
				}
			case <-d.ctx.Done():
				return
			}
		}
	})
}

// controllerName is the station name of the AR's controller; empty for
// no AR (an implicit read).
func (a *ar) controllerName() string {
	if a == nil {
		return ""
	}
	return a.ctrlName
}

// prmEnd handles the end of parameterization: the response is sent by the
// caller; the application is asked and ApplicationReady is sent here.
func (d *Device) prmEnd(a *ar) {
	d.goTracked(func() {
		// The AR's abort cancels the wait for the application.
		ctx, cancel := context.WithTimeout(a.context(), a.cmiTimeout)
		defer cancel()
		if err := d.prmEndCall(ctx, a); err != nil {
			if !a.ended.Load() {
				d.log.Warnf("device: AR %s: application not ready: %v", a.uuid, err)
			}
			d.requestAbort(a, pnio.AbortUser, true)
			return
		}
		if a.currentState() != ARStateAppReadyPending {
			return
		}
		// Submodules that match are now owned; the provider runs.
		a.provider.SetDataStatus(rt.DefaultDataStatus)
		if err := d.applicationReady(ctx, a); err != nil {
			if a.currentState() == ARStateClosed {
				return
			}
			d.log.Warnf("device: AR %s: ApplicationReady: %v", a.uuid, err)
			d.requestAbort(a, pnio.AbortRPCClientCall, true)
			return
		}
		// Data once the controller's outputs flow (a re-parameterized AR's
		// already do); until then WaitData, with the CM activity timer
		// still running. p-net's CMDEV does the same with Ready4DATA
		// (src/device/pf_cmdev.c, W_ARDYCNF → WDATA → DATA).
		if a.outReady.Load() {
			d.toData(a, ARStateAppReadyPending)
			return
		}
		if !a.transitionFrom(ARStateAppReadyPending, ARStateWaitData) {
			return // aborted meanwhile
		}
		// A first frame that came meanwhile found the AR before WaitData.
		if a.outReady.Load() {
			d.toData(a, ARStateWaitData)
		}
	})
}

// toData moves an AR in state from (AppReadyPending once the
// ApplicationReady is confirmed, or WaitData) to Data and stops its CM
// activity timer. It does nothing in another state, so the ApplicationReady
// and the first output frame may both call it.
func (d *Device) toData(a *ar, from ARState) {
	if !a.transitionFrom(from, ARStateData) {
		return
	}
	// In Data the CM activity timer's expiry does nothing; it stops here.
	a.mu.Lock()
	if a.cmiTimer != nil {
		a.cmiTimer.Stop()
		a.cmiTimer = nil
	}
	a.mu.Unlock()
	if a.sr != nil {
		// Primary or backup acknowledge, once in Data.
		d.srStatus(a.sr.set)
	}
}

// cmiExpired runs when the AR's CM activity timer expires: in a state
// before Data it ends the AR with pnio.AbortCMITimeout. A request that
// came as the timer fired holds it, and its response restarts it; a timer
// that Data or the AR's end stopped meanwhile is gone. Neither ends the AR.
func (d *Device) cmiExpired(a *ar) {
	a.mu.Lock()
	held := a.cmiHeld > 0 || a.cmiTimer == nil
	a.mu.Unlock()
	if held {
		return
	}
	if s := a.currentState(); s == ARStateParameterizing || s == ARStateAppReadyPending || s == ARStateWaitData {
		d.log.Warnf("device: AR %s: CM activity timeout in %s", a.uuid, s)
		d.requestAbort(a, pnio.AbortCMITimeout, true)
	}
}

// holdCMI stops the AR's CM activity timer for a request on the AR and
// returns the function its response calls: once no request holds the
// timer, that restarts it with the full timeout. The timer so bounds the
// controller's silence, not the device's own processing (PN-AL-Protocol
// V2.4MU5 draft, CMSM, Table 1188: requests stop it, responses start it;
// p-net instead restarts it when a request arrives, src/device/pf_cmsm.c).
// Nothing happens for no AR or once the timer is gone (Data, the AR's end).
func (a *ar) holdCMI() (release func()) {
	if a == nil {
		return func() {}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cmiTimer == nil {
		return func() {}
	}
	a.cmiTimer.Stop()
	a.cmiHeld++
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.cmiHeld--
		if a.cmiHeld == 0 && a.cmiTimer != nil {
			a.cmiTimer.Reset(a.cmiTimeout)
		}
	}
}

// applicationReady calls the controller's Control operation with the
// IOXBlockReq ApplicationReady.
func (d *Device) applicationReady(ctx context.Context, a *ar) error {
	return d.callApplicationReady(ctx, a, pnio.ControlBlock{Type: pnio.BlockAppReadyReq, ARUUID: a.uuid, SessionKey: a.sessionKey, Command: pnio.CmdApplicationReady})
}

// callApplicationReady sends an ApplicationReady (or its plug variant) to
// the controller and checks its answer.
func (d *Device) callApplicationReady(ctx context.Context, a *ar, blk pnio.ControlBlock) error {
	ua, ok := a.ctrlAddr.(*net.UDPAddr)
	if !ok {
		return fmt.Errorf("device: %w: controller address %v", profinet.ErrInvalidState, a.ctrlAddr)
	}
	dst := &net.UDPAddr{IP: ua.IP, Port: a.ctrlPort}
	body := pnio.AppendNDRRequest(nil, rpcOrder, pnio.DefaultArgsMaximum, blk.Append(nil))
	cctx, cancel := context.WithTimeout(ctx, d.cfg.ApplicationReadyTimeout)
	defer cancel()
	a.mu.Lock()
	if a.rpcAct == nil {
		a.rpcAct = d.rpcCli.NewActivity()
	}
	act := a.rpcAct
	a.mu.Unlock()
	resp, err := d.rpcCli.DoActivity(cctx, act, dst, rpc.Call{Object: a.ctrlObject, Iface: pnio.ControllerInterface, IfaceVersion: pnio.InterfaceVersion, OpNum: uint16(pnio.OpControl), Idempotent: true, Body: body})
	if err != nil {
		return err
	}
	st, blocks, err := pnio.DecodeNDRResponse(resp.Body, resp.Header.Order())
	if err != nil {
		return err
	}
	if !st.OK() {
		return &pnio.StatusError{Op: "ApplicationReady", Status: st}
	}
	blk2, _, err := pnio.ReadBlock(blocks)
	if err != nil {
		return err
	}
	c, err := pnio.DecodeControlBlock(blk2)
	if err != nil {
		return err
	}
	if c.Type != blk.Type|0x8000 || c.Command&pnio.CmdDone == 0 || c.ARUUID != a.uuid {
		return fmt.Errorf("device: %w: ApplicationReady answered with %s command 0x%04X", profinet.ErrMalformed, c.Type, c.Command)
	}
	return nil
}
