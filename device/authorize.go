// SPDX-License-Identifier: MIT

package device

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/internal/guard"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
	"github.com/otfabric/go-profinet/rt"
)

// Operation is a class of operation a controller or supervisor asks of the
// device, as [Config.Authorize] sees it.
type Operation uint8

// The operations the device asks Config.Authorize about.
const (
	// OpConnect establishes an application relationship (IOCAR or IOSAR).
	OpConnect Operation = iota + 1
	// OpRead reads a record: Read in an AR, or ReadImplicit.
	OpRead
	// OpWrite writes a record; each item of a WriteMultiple is one OpWrite.
	OpWrite
	// OpPrmBegin is the Control PrmBegin of an AR in Data.
	OpPrmBegin
	// OpPrmEnd is the Control PrmEnd that ends parameterization, of the AR
	// or of a submodule handed over to it (PrmEnd plug).
	OpPrmEnd
)

func (o Operation) String() string {
	switch o {
	case OpConnect:
		return "connect"
	case OpRead:
		return "read"
	case OpWrite:
		return "write"
	case OpPrmBegin:
		return "prm-begin"
	case OpPrmEnd:
		return "prm-end"
	default:
		return fmt.Sprintf("Operation(%d)", uint8(o))
	}
}

// Authorizer decides an operation before the device carries it out: nil
// allows it, any other error refuses it. See [Config.Authorize].
type Authorizer func(ctx context.Context, r Request) error

// Request describes an operation for an [Authorizer]. It is a description:
// changing it changes nothing the device executes.
//
// Identity: PROFINET without a security class authenticates nobody (the
// device implements none). Source is a network address as the IP stack
// reports it; every field of AR that names the controller (UUID,
// SessionKey, ControllerMAC, ControllerName) is claimed by the peer.
type Request struct {
	Op Operation
	// Source is the UDP address the RPC request came from: a network
	// address, not verified.
	Source net.Addr
	// AR is the application relationship of the request. For OpConnect it
	// is the one the Connect asks for: ID zero, State ARStateNone, the
	// rest as the controller claims it. For the others it is the AR as the
	// device holds it; the zero ARInfo for a ReadImplicit without a target
	// AR.
	AR ARInfo
	// Replaces is, for OpConnect, the AR this Connect would end and take
	// the place of (a rerun of the same AR UUID, or a new IOCAR from the
	// same controller), as the device holds it when it asks; nil
	// otherwise. Nothing of it has been touched yet.
	Replaces *ARInfo
	// Submodules are, for OpConnect, the submodules the Connect expects.
	Submodules []SubmoduleRef
	// Record is the record of OpRead and OpWrite (its AR field is the AR
	// above).
	Record RecordRequest
	// Implicit marks an OpRead that came as a ReadImplicit.
	Implicit bool
	// Data is a copy of the record data of an OpWrite.
	Data []byte
}

// SubmoduleRef is a submodule a Connect expects.
type SubmoduleRef struct {
	API                         uint32
	Slot, Subslot               uint16
	ModuleIdent, SubmoduleIdent uint32
}

// ErrLateDecision is the error of a decision that allowed after its
// context ended or after the AR it was asked for closed, or that had not
// returned when its context ended: the operation does not start. A
// decision that had not returned goes on running, counted in
// Stats().Callbacks as abandoned until it returns.
var ErrLateDecision = errors.New("device: decision returned after its deadline or the end of its AR")

// ErrDecisionFailed is wrapped by the refusal of a decision that panicked
// or ended its goroutine (runtime.Goexit).
var ErrDecisionFailed = errors.New("device: decision failed")

// EventKind is the kind of an [Event].
type EventKind uint8

// Event kinds.
const (
	// EventDecided: Config.Authorize decided an operation; Err is nil when
	// it allowed it. The stage is "decided": whether the operation then
	// took effect is another fact (Handler.StateChanged, the answer,
	// Metrics.OnRecord).
	EventDecided EventKind = iota + 1
	// EventConnectRefused: the device built an error answer to a Connect
	// (Status), for any reason: a malformed request, a limit such as
	// MaxARs, a decision, a state conflict. The stage is "answer built":
	// whether the controller received it is not known.
	EventConnectRefused
)

func (k EventKind) String() string {
	switch k {
	case EventDecided:
		return "decided"
	case EventConnectRefused:
		return "connect-refused"
	default:
		return fmt.Sprintf("EventKind(%d)", uint8(k))
	}
}

// Event is a security-relevant fact of the device, for [Config.Events].
type Event struct {
	Time time.Time
	Kind EventKind
	// Op is the operation (OpConnect for EventConnectRefused).
	Op Operation
	// Source is the network address of the request.
	Source net.Addr
	// ARUUID is the AR UUID the request names (claimed); ARID the
	// device's identifier of that AR (ARInfo.ID), zero for a Connect and
	// a ReadImplicit without an AR.
	ARUUID rpc.UUID
	ARID   uint64
	// API, Slot, Subslot and Index address the record of OpRead and
	// OpWrite.
	API           uint32
	Slot, Subslot uint16
	Index         pnio.Index
	// Status is the error status of a refusal: the answer the device
	// builds. Zero when the operation was allowed.
	Status pnio.Status
	// Err is the refusal; nil when allowed. Its text is local: it is not
	// sent to the peer.
	Err error
}

// Stats are the counters of a device ([Device.Stats]): what it received
// that it did not use, and what it refused. They are aggregate: none
// identifies one operation.
type Stats struct {
	// DCP are the counters of the DCP responder: malformed and ignored
	// frames, refused and rate-limited requests.
	DCP dcp.ResponderStats
	// RPC are the counters of the RPC server: malformed and rejected
	// requests, retransmissions, calls refused while busy.
	RPC rpc.ServerStats
	// UnknownFrames counts cyclic frames with a FrameID no AR consumes.
	UnknownFrames uint64
	// ARs are the counters of the open IOCARs.
	ARs []ARStats
	// Callbacks counts the application callbacks the device runs, and
	// those it stopped waiting for (abandoned): when the AR they ran for
	// was aborted or when the device closed.
	Callbacks profinet.CallbackStats
	// OnOutput counts the calls of Config.OnOutput: Dropped are the ones
	// merged into a call that had not started yet, which saw their values, or not made because of Close.
	OnOutput profinet.ObservationStats
	// Busy counts the RPC requests refused at once because every
	// reservation for application code was taken. When the application
	// configured a Handler, Authorize or Store, at most 6
	// of the RPC server's 8 workers serve a Connect, Control, Read or
	// Write at a time, one source (an IPv4 address or an IPv6 /64) one of
	// them, and a reservation is held until the request's callbacks
	// return, abandoned ones included; a Release is always served.
	Busy uint64
	// Store counts the saves of Config.Store.
	Store StoreStats
}

// ARStats are the cyclic counters of one IOCAR.
type ARStats struct {
	ID   uint64
	UUID rpc.UUID
	// Consumer counts the output frames of the controller: received,
	// stale (cycle counter not advanced), malformed, from another source
	// MAC address, and watchdog expiries.
	Consumer rt.ConsumerStats
	// Provider counts the input frames the device sent.
	Provider rt.ProviderStats
}

// Stats returns the device's counters.
func (d *Device) Stats() Stats {
	s := Stats{Callbacks: d.exec.Stats(), Busy: d.busy.Load()}
	s.Callbacks.Observations = d.obs.Stats()
	s.Callbacks.SecurityEvents = d.sec.Stats()
	s.OnOutput = d.outs.Stats()
	d.storeMu.Lock()
	s.Store = d.storeStats
	s.Store.Uncertain = d.storeFenced
	d.storeMu.Unlock()
	s.Callbacks.Log = logx.StatsOf(d.lane)
	d.mu.Lock()
	r := d.dcpR
	ars := make([]*ar, 0, len(d.ars))
	for _, a := range d.ars {
		ars = append(ars, a)
	}
	d.mu.Unlock()
	if r != nil {
		s.DCP = r.Stats()
	}
	if d.rpcSrv != nil {
		s.RPC = d.rpcSrv.Stats()
	}
	if d.disp != nil {
		s.UnknownFrames = d.disp.Unknown()
	}
	for _, a := range ars {
		if a.consumer == nil {
			continue
		}
		s.ARs = append(s.ARs, ARStats{ID: a.seq, UUID: a.uuid, Consumer: a.consumer.Stats(), Provider: a.provider.Stats()})
	}
	return s
}

// AbortAR requests the abort of an application relationship: the device
// tells its controller with an ERR PDU (reason pnio.AbortUser) and
// releases what the AR holds. It returns once the abort is admitted, not
// when it is complete: from then on the AR refuses every record, alarm,
// transition and cyclic use, and its Config.Authorize grant has ended.
// The release follows on a goroutine of the device, one per AR however
// many aborts are requested, and Handler.StateChanged reports Closed
// after it; AbortARDone reports when it is complete. An AR whose abort
// was admitted is still found until it is released (ARs lists it): a
// further AbortAR joins that abort and returns nil. It returns an error
// matching profinet.ErrNotFound when the device has no such AR, also once
// the AR is released. It may be called from every Handler method,
// Config.Authorize and Config.Events.
func (d *Device) AbortAR(uuid rpc.UUID) error {
	_, err := d.AbortARDone(uuid)
	return err
}

// AbortARDone is AbortAR that also returns a channel closed when the AR's
// resources are released (its FrameID, alarm endpoints, submodules and
// entry in ARs): the abort is complete. A new AR with the same ARUUID
// does not wait for it and is not affected by it. The release waits for
// no application code, so the channel may be waited for from any
// goroutine, the device's callbacks included; wait with a deadline of
// your own.
func (d *Device) AbortARDone(uuid rpc.UUID) (<-chan struct{}, error) {
	d.mu.Lock()
	a := d.ars[uuid]
	d.mu.Unlock()
	if a == nil {
		return nil, fmt.Errorf("device: AR %s: %w", uuid, profinet.ErrNotFound)
	}
	return d.requestAbort(a, pnio.AbortUser, true), nil
}

// authorize asks Config.Authorize, if set, about r. It returns nil when
// the operation may start. a is the AR the operation belongs to, nil for a
// Connect or a ReadImplicit without an AR: an allow after it closed, or
// after ctx ended, refuses. A decision that panics or ends its goroutine
// refuses.
func (d *Device) authorize(ctx context.Context, a *ar, r Request) error {
	f := d.cfg.Authorize
	if f == nil {
		return nil
	}
	// The worker stops waiting when the context ends; the decision keeps
	// the request's reservation (serve.go) until it returns.
	err, gerr := guard.DoFor(ctx, d.exec, ctx.Done(), func() error { return f(ctx, r) })
	switch {
	case gerr != nil && abandoned(gerr) && ctx.Err() != nil:
		err = fmt.Errorf("%w: %w", ErrLateDecision, gerr)
	case gerr != nil:
		logx.Log(ctx, d.log, logx.Warn, "device: decision failed", "op", r.Op, "source", r.Source, "error", gerr)
		err = fmt.Errorf("%w: %w", ErrDecisionFailed, gerr)
	case err == nil && (ctx.Err() != nil || a != nil && a.currentState() == ARStateClosed):
		err = ErrLateDecision
	}
	return err
}

// decided reports a decision as an Event; st is the answer to a refusal.
func (d *Device) decided(r Request, a *ar, st pnio.Status, err error) {
	if d.cfg.Events == nil {
		return
	}
	e := Event{Kind: EventDecided, Op: r.Op, Source: r.Source, ARUUID: r.AR.UUID, Err: err,
		API: r.Record.API, Slot: r.Record.Slot, Subslot: r.Record.Subslot, Index: r.Record.Index}
	if a != nil {
		e.ARID = a.seq
	}
	if err != nil {
		e.Status = st
	}
	d.emit(e)
}

// emit queues an event for Config.Events on the security-event
// goroutine, apart from the ordinary observations; one that does not fit
// is dropped and counted in Callbacks.SecurityEvents.
// Callers check that Config.Events is set.
func (d *Device) emit(e Event) {
	f := d.cfg.Events
	e.Time = time.Now()
	d.sec.Post(func() { f(e) })
}

// recordRefusal returns the error the device answers a refused record operation
// with: the decision's *pnio.StatusError, or "access denied".
func recordRefusal(err error) error {
	if _, ok := errors.AsType[*pnio.StatusError](err); ok {
		return err
	}
	return fmt.Errorf("%w (%w)", RecordError(pnio.RWAccessDenied, 0), err)
}

// serviceRefusal returns the error of a refused Connect or Control: the
// decision's *pnio.StatusError, or CMRPC "state conflict", the status the
// device answers a Connect it cannot take now (closed, resetting).
func serviceRefusal(op string, err error) error {
	if _, ok := errors.AsType[*pnio.StatusError](err); ok {
		return err
	}
	return fmt.Errorf("%w (%w)", &pnio.StatusError{Op: op, Status: pnio.Status{Decode: pnio.DecodePNIO, Code1: pnio.Code1CMRPC, Code2: pnio.CMRPCStateConflict}}, err)
}

// connectRequest describes a Connect for Config.Authorize.
func connectRequest(from net.Addr, req *pnio.ConnectRequest, replaces *ar) Request {
	arb := &req.AR
	r := Request{Op: OpConnect, Source: from, AR: ARInfo{
		UUID: arb.ARUUID, Type: arb.Type, SessionKey: arb.SessionKey,
		ControllerMAC: arb.InitiatorMAC, ControllerAddr: from, ControllerName: arb.StationName,
	}}
	if replaces != nil {
		i := replaces.info()
		r.Replaces = &i
	}
	for _, m := range req.Expected {
		for _, mod := range m.Modules {
			for _, s := range mod.Submodules {
				r.Submodules = append(r.Submodules, SubmoduleRef{API: mod.API, Slot: mod.Slot, Subslot: s.Subslot, ModuleIdent: mod.IdentNumber, SubmoduleIdent: s.IdentNumber})
			}
		}
	}
	return r
}

// rerunOfLocked returns the AR a Connect would replace; d.mu is held.
func (d *Device) rerunOfLocked(arb *pnio.ARBlockReq) *ar {
	if old := d.ars[arb.ARUUID]; old != nil {
		return old
	}
	// An IO controller holds one IOCAR to a device: a new one from the same
	// controller (initiator MAC and object) replaces the old one, which the
	// device has not yet seen end (the controller lost it first). Without
	// this the new AR would find its submodules locked by the old one
	// until the old one timed out (shared device).
	if arb.Type != pnio.ARTypeIOSAR {
		for _, a := range d.ars {
			if a.typ != pnio.ARTypeIOSAR && a.ctrlMAC == arb.InitiatorMAC && a.ctrlObject == arb.InitiatorObject {
				return a
			}
		}
	}
	return nil
}
