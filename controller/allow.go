// SPDX-License-Identifier: MIT

package controller

import (
	"context"
	"fmt"
	"net"
	"slices"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/internal/guard"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
)

// Operation is a class of operation a controller or a [RecordClient]
// sends, as an [Allowlist] sees it.
type Operation uint8

// The operations an Allowlist restricts.
const (
	// OpConnect establishes an AR: the IOCAR of a device the controller
	// connects, a device access AR (OpenSupervisor), RecordClient.Connect.
	OpConnect Operation = iota + 1
	// OpRead reads a record within an AR.
	OpRead
	// OpReadImplicit reads a record without an AR (a Read with a nil AR
	// UUID; CheckTopology).
	OpReadImplicit
	// OpWrite writes a record; each item of a WriteMultiple is one OpWrite.
	OpWrite
	// OpPrmBegin is the Control PrmBegin of a re-parameterization.
	OpPrmBegin
	// OpPrmEnd is the Control PrmEnd that ends a parameterization, of the
	// AR or of a submodule handed over to it (PrmEnd plug).
	OpPrmEnd
	// OpOtherControl is a Control with any other block than PrmBegin,
	// PrmEnd, PrmEnd plug and Release (RecordClient.Control); the
	// controller sends none itself.
	OpOtherControl
	// OpDCPSet is a DCP Set: a name, an IP suite (DeviceConfig.AssignIP),
	// a DHCP option, Signal, ResetToFactory, sent through Controller.DCP.
	OpDCPSet
)

func (o Operation) String() string {
	switch o {
	case OpConnect:
		return "connect"
	case OpRead:
		return "read"
	case OpReadImplicit:
		return "read-implicit"
	case OpWrite:
		return "write"
	case OpPrmBegin:
		return "prm-begin"
	case OpPrmEnd:
		return "prm-end"
	case OpOtherControl:
		return "other-control"
	case OpDCPSet:
		return "dcp-set"
	default:
		return fmt.Sprintf("Operation(%d)", uint8(o))
	}
}

// record reports whether o addresses a record (and so has an index).
func (o Operation) record() bool { return o == OpRead || o == OpReadImplicit || o == OpWrite }

// IndexRange is the record indexes First to Last, both included.
type IndexRange struct {
	First, Last pnio.Index
}

// Allowlist restricts what a controller sends ([Config.Allowed]) or what
// a [RecordClient] sends ([RecordClientOptions.Allowed]): a local
// measure of the application, checked before anything is sent. A request
// outside it is refused with a *NotAllowedError
// (profinet.ErrNotAllowed), the device sees nothing, and the refusal is
// reported as a [Refusal].
//
// What it covers: every Connect, Read, ReadImplicit, Write, WriteMultiple
// and Control of a RecordClient, which is what the controller's devices,
// OpenSupervisor and CheckTopology send through; and, as Config.Allowed,
// every DCP Set of the controller's DCP requester (OpDCPSet, DCPBlocks).
// What it does not cover, and why:
//
//   - Release: it ends what a Connect granted; refusing it would only
//     keep the device's resources until its timeout.
//   - DCP Identify and Get: they read, and DCP answers whoever asks; the
//     controller needs Identify to find its devices.
//   - The acknowledgements of the device's alarms, the answer to its
//     ApplicationReady and the cyclic output frames: they belong to an
//     AR the Connect established.
//   - Calls made directly on the rpc.Client of Controller.RPC.
//
// The controller checks the startup of a device in AddDevice and a
// re-parameterization in Reparameterize before it sends anything: a
// device whose Connect, parameter writes, PrmEnd or IP assignment the
// allow-list refuses is not added (an error matching both
// profinet.ErrInvalidConfig and profinet.ErrNotAllowed, without a
// Refusal: it is a configuration, not a request), so its lifecycle never
// retries what it may not send.
//
// A nil *Allowlist (the default) restricts nothing. An Allowlist with no
// Operations allows nothing it covers.
type Allowlist struct {
	// Operations are the classes of operation allowed.
	Operations []Operation
	// ReadIndexes restricts OpRead and OpReadImplicit to these record
	// indexes; empty allows every index of an allowed read.
	ReadIndexes []IndexRange
	// WriteIndexes restricts OpWrite to these record indexes, for each
	// item of a WriteMultiple (the WriteMultiple's own index 0xE040 is
	// not checked); empty allows every index of an allowed write.
	WriteIndexes []IndexRange
	// DCPBlocks restricts OpDCPSet to these blocks (option and
	// suboption); empty allows every block of an allowed DCP Set. Only
	// Config.Allowed uses it; a RecordClient sends no DCP.
	DCPBlocks []dcp.BlockID
	// Refused receives a fact for each request the allow-list refused.
	// A request the application made (a RecordClient's, a Device's
	// ReadRecord, WriteRecord or Reparameterize) is reported on a
	// goroutine that the call waits for until Refused returns or the
	// call's context ends; then the call returns its refusal, and Refused
	// goes on on its own (it may call the Device again). A request of a
	// controller's own goroutines (the lifecycle of a device, its alarm
	// handling) is reported on the controller's observation goroutine, in
	// the order of the refusals, through the bounded queue it shares with
	// Config.Metrics: none of its goroutines waits for Refused, and a
	// refusal that does not fit is dropped and counted in
	// Controller.Callbacks. One that panics or ends its goroutine
	// (runtime.Goexit) is logged, and the refusal stands.
	Refused func(Refusal)
}

// Refusal is the fact of a request an [Allowlist] refused. The stage is
// "refused before sending": nothing reached the device.
type Refusal struct {
	Time time.Time
	Op   Operation
	// Station is the station name of the controller's device the request
	// was for; empty for a RecordClient of the application's and for a
	// DCP Set.
	Station string
	// Addr is the device's RPC address; nil for OpDCPSet.
	Addr net.Addr
	// MAC is the device's MAC address of OpDCPSet.
	MAC ethernet.MAC
	// AR is the AR UUID the request names (for a Connect, the one it
	// asks for); nil for a ReadImplicit and a DCP Set.
	AR rpc.UUID
	// Record is the record of OpRead, OpReadImplicit and OpWrite (the
	// first item refused of a WriteMultiple); Block the block of
	// OpDCPSet.
	Record Record
	Block  dcp.BlockID
	// Err is the error the call returns: a *NotAllowedError, or a
	// *dcp.NotAllowedError for OpDCPSet.
	Err error
}

// NotAllowedError is the error of a request an [Allowlist] refused. It
// matches profinet.ErrNotAllowed.
type NotAllowedError struct {
	Op Operation
	// Record is the record of OpRead, OpReadImplicit and OpWrite.
	Record Record
}

func (e *NotAllowedError) Error() string {
	if e.Op.record() {
		return fmt.Sprintf("controller: %s %s: %v", e.Op, e.Record, profinet.ErrNotAllowed)
	}
	return fmt.Sprintf("controller: %s: %v", e.Op, profinet.ErrNotAllowed)
}

// Unwrap returns profinet.ErrNotAllowed.
func (e *NotAllowedError) Unwrap() error { return profinet.ErrNotAllowed }

// validate checks a: known operations and ordered index ranges.
func (a *Allowlist) validate() error {
	for _, o := range a.Operations {
		if o < OpConnect || o > OpDCPSet {
			return fmt.Errorf("controller: %w: allow-list: unknown %s", profinet.ErrInvalidConfig, o)
		}
	}
	for _, r := range slices.Concat(a.ReadIndexes, a.WriteIndexes) {
		if r.First > r.Last {
			return fmt.Errorf("controller: %w: allow-list: index range 0x%04X..0x%04X", profinet.ErrInvalidConfig, uint16(r.First), uint16(r.Last))
		}
	}
	return nil
}

// allow is an Allowlist as a RecordClient or controller keeps it: a copy,
// which later changes to the application's value do not reach. A nil
// *allow allows everything.
type allow struct {
	ops         [OpDCPSet + 1]bool
	read, write []IndexRange
	refused     func(Refusal)
	log         profinet.Logger
	// obs, when set, delivers to refused the refusals of the
	// controller's own goroutines (ownContext), on its goroutine; the
	// others reach refused on the caller's goroutine, the application's.
	obs *guard.Queue[func()]
}

// ownKey marks the context of the controller's own goroutines.
type ownKey struct{}

// ownContext returns ctx marked as the context of the controller's own
// goroutines (a device's lifecycle, its alarm handling): a refusal made
// on them reaches Refused on the observation goroutine.
func ownContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownKey{}, true)
}

// owned reports whether ctx is one of the controller's own goroutines.
func owned(ctx context.Context) bool {
	own, _ := ctx.Value(ownKey{}).(bool)
	return own
}

// observe makes l deliver its refusals through q.
func (l *allow) observe(q *guard.Queue[func()]) {
	if l != nil {
		l.obs = q
	}
}

// newAllow validates and copies a; log receives the refusals.
func newAllow(a *Allowlist, log profinet.Logger) (*allow, error) {
	if a == nil {
		return nil, nil
	}
	if err := a.validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = profinet.NopLogger()
	}
	l := &allow{read: slices.Clone(a.ReadIndexes), write: slices.Clone(a.WriteIndexes), refused: a.Refused, log: log}
	for _, o := range a.Operations {
		l.ops[o] = true
	}
	return l, nil
}

func inRanges(rs []IndexRange, i pnio.Index) bool {
	if len(rs) == 0 {
		return true
	}
	for _, r := range rs {
		if i >= r.First && i <= r.Last {
			return true
		}
	}
	return false
}

// allows reports whether op (on record index idx) may be sent.
func (l *allow) allows(op Operation, idx pnio.Index) bool {
	if l == nil {
		return true
	}
	if !l.ops[op] {
		return false
	}
	switch op {
	case OpRead, OpReadImplicit:
		return inRanges(l.read, idx)
	case OpWrite:
		return inRanges(l.write, idx)
	default:
		return true
	}
}

// check returns nil when op may be sent; otherwise it reports r (Op,
// Record and the address fields set by the caller) and returns its
// *NotAllowedError.
func (l *allow) check(ctx context.Context, r Refusal) error {
	if l.allows(r.Op, r.Record.Index) {
		return nil
	}
	err := &NotAllowedError{Op: r.Op}
	if r.Op.record() {
		err.Record = r.Record
	} else {
		r.Record = Record{}
	}
	r.Err = err
	l.report(ctx, r)
	return err
}

// report logs a refusal and hands it to Refused. A DCP Set's refusal is
// logged and reported by the DCP requester (dcpAllowlist).
func (l *allow) report(ctx context.Context, r Refusal) {
	kv := []any{"op", r.Op}
	if r.Station != "" {
		kv = append(kv, "station", r.Station)
	}
	if r.Addr != nil {
		kv = append(kv, "addr", r.Addr)
	}
	if r.Op.record() {
		kv = append(kv, "record", r.Record)
	}
	logx.Log(ctx, l.log, logx.Warn, "controller: not allowed", kv...)
	f := l.refused
	if f == nil {
		return
	}
	r.Time = time.Now()
	if l.obs != nil && owned(ctx) {
		l.obs.Post(func() { f(r) })
		return
	}
	// On the caller's goroutine, for as long as the caller's context
	// lets it wait.
	if gerr := guard.CallUntil(ctx.Done(), func() { f(r) }); gerr != nil {
		logx.Log(ctx, l.log, logx.Warn, "controller: Allowlist.Refused failed", "error", gerr)
	}
}

// dcpAllowlist returns the SetAllowlist of the controller's DCP requester
// for a: nil (every block) when OpDCPSet is allowed without DCPBlocks.
// Its refusals are reported as Refusals of OpDCPSet.
func (a *Allowlist) dcpAllowlist() *dcp.SetAllowlist {
	allowed := slices.Contains(a.Operations, OpDCPSet)
	if allowed && len(a.DCPBlocks) == 0 {
		return nil
	}
	s := &dcp.SetAllowlist{}
	if allowed {
		s.Blocks = slices.Clone(a.DCPBlocks)
	}
	if f := a.Refused; f != nil {
		s.Refused = func(r dcp.SetRefusal) {
			f(Refusal{Time: r.Time, Op: OpDCPSet, MAC: r.Dst, Block: r.Block, Err: r.Err})
		}
	}
	return s
}

// controlOp returns the class of a Control block, and false for a
// Release, which no allow-list restricts.
func controlOp(t pnio.BlockType) (Operation, bool) {
	switch t {
	case pnio.BlockReleaseReq:
		return 0, false
	case pnio.BlockPrmBeginReq:
		return OpPrmBegin, true
	case pnio.BlockPrmEndReq, pnio.BlockPrmEndPlugReq:
		return OpPrmEnd, true
	default:
		return OpOtherControl, true
	}
}

// RecordClientOptions configure a [RecordClient] ([NewRecordClientWith]).
type RecordClientOptions struct {
	// Allowed restricts what the client sends (see [Allowlist]); nil
	// restricts nothing. The client keeps a copy.
	Allowed *Allowlist
	// Logger receives the client's diagnostics: its refusals. nil logs
	// nothing.
	Logger profinet.Logger
}

// NewRecordClientWith is [NewRecordClient] with options. It returns an
// error matching profinet.ErrInvalidConfig for an allow-list with an
// unknown operation or an index range whose First is after its Last.
func NewRecordClientWith(c *rpc.Client, addr net.Addr, object rpc.UUID, opts RecordClientOptions) (*RecordClient, error) {
	l, err := newAllow(opts.Allowed, opts.Logger)
	if err != nil {
		return nil, err
	}
	r := NewRecordClient(c, addr, object)
	r.allow = l
	return r, nil
}

// recordClient returns a RecordClient of the controller for the device at
// addr, with the controller's allow-list; station names the device in a
// Refusal.
func (c *Controller) recordClient(addr net.Addr, object rpc.UUID, station string) *RecordClient {
	r := NewRecordClient(c.rpcCli, addr, object)
	r.allow, r.station = c.allow, station
	return r
}

// startupAllowed checks, for AddDevice, that the allow-lists let the
// controller send what the lifecycle of a device sends: its Connect, the
// writes of its parameters, its PrmEnd and, with AssignIP, a DCP Set of
// the IP suite. It reports no Refusal: nothing was asked to be sent yet.
func (c *Controller) startupAllowed(cfg *DeviceConfig) error {
	refuse := func(err error) error {
		return fmt.Errorf("controller: %w: device %q: %w", profinet.ErrInvalidConfig, cfg.StationName, err)
	}
	for _, op := range []Operation{OpConnect, OpPrmEnd} {
		if !c.allow.allows(op, 0) {
			return refuse(&NotAllowedError{Op: op})
		}
	}
	for _, p := range cfg.Parameters {
		rec := parameterRecord(cfg.Model, p)
		if !c.allow.allows(OpWrite, rec.Index) {
			return refuse(&NotAllowedError{Op: OpWrite, Record: rec})
		}
	}
	if cfg.AssignIP && !cfg.IP.IsZero() && !c.dcp.Allows(dcp.IPParameter) {
		return refuse(&dcp.NotAllowedError{Block: dcp.IPParameter})
	}
	return nil
}

// permitted checks one request of r against its allow-list.
func (r *RecordClient) permitted(ctx context.Context, op Operation, ar rpc.UUID, rec Record) error {
	if r.allow == nil {
		return nil
	}
	return r.allow.check(ctx, Refusal{Op: op, Station: r.station, Addr: r.addr, AR: ar, Record: rec})
}
