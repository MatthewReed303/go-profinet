// SPDX-License-Identifier: MIT

package device

import (
	"context"
	"net"
	"slices"

	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
	"github.com/otfabric/go-profinet/rt"
)

// RecordRequest identifies the record of a Read or Write.
type RecordRequest struct {
	// AR is the application relationship of the request; it is the zero
	// ARInfo for an implicit read (ReadImplicit).
	AR      ARInfo
	API     uint32
	Slot    uint16
	Subslot uint16
	Index   pnio.Index
	// Length is the RecordDataLength of a read: the most the reader
	// accepts.
	Length uint32
	// Modeled reports a record of the model, which the device has
	// already validated when WriteRecord is called; it stores the data
	// when WriteRecord returns nil.
	Modeled bool
}

// Handler receives what the device leaves to the application. Every method
// is called on a device goroutine and should return promptly. Embed
// [NopHandler] to implement only some of them.
//
// The goroutines: ReadRecord and WriteRecord run on the workers of the
// RPC server, several at a time for different controllers (at most 6 of
// its 8 workers serve requests that run application code, one of them
// per source address; further ones are refused at once with "resource
// busy" or CMRPC "out of memory", see Stats.Busy); PrmEnd on a
// goroutine of its own; StateChanged on the device's observation
// goroutine, which no device goroutine waits for; AlarmAck on the alarm
// goroutine of the AR;
// Signal, ResetToFactory, NameChanged and IPChanged on the goroutine of
// the DCP responder. A method may call the methods of the Device that
// read or set its data (SetInput, Output, ARs, ...), AbortAR, which only
// requests the abort, and Close, which does not wait for the method it
// is called from (see Device.Close).
//
// The device goroutine waits for a method until it returns, with three
// exceptions: when the AR's abort is admitted, the alarm goroutine stops
// waiting for AlarmAck and the PrmEnd goroutine for PrmEnd (as it does
// when PrmEnd's context ends); the RPC worker stops waiting for
// ReadRecord and WriteRecord when their context ends (the request's
// deadline, 30 s, or the controller's cancel) and answers "read error"
// or "write error"; and Close stops waiting for every method at its
// bound. Such a method is abandoned: it goes on running, counted in
// Stats().Callbacks until it returns, and what it returns is discarded
// (a WriteRecord abandoned that way may still store the data). No
// further call of the AR (or, after Close, of the device) starts. An
// abandoned ReadRecord or WriteRecord keeps its request's place among the
// 6 until it returns, and so does the Store.Save of an I&M write, which
// the request's context bounds as well. An abandoned PrmEnd keeps one of
// MaxARs places, an abandoned AlarmAck one of 2 × MaxARs (the
// capabilities of the model), until it returns, however many ARs come
// and go meanwhile: an AR that finds no PrmEnd place is aborted as if
// PrmEnd had failed, and an acknowledgement that finds no AlarmAck place
// is logged instead of reported. The DCP methods run one at a time: a
// Set that arrives while an abandoned one still runs is answered
// "resource error".
//
// Each method of a configured Handler runs on a goroutine of its own while
// the device goroutine waits for it, so that a method that panics or ends
// its goroutine (runtime.Goexit) does not take the device goroutine with
// it. Such a method is logged and counts as a refusal where the method
// decides: ReadRecord and WriteRecord answer "read error" or "write
// error", PrmEnd aborts the AR as an error does, ResetToFactory answers
// BlockErrorSetNotPossible. Where it reports, the device goes on as if it
// had returned.
type Handler interface {
	// ReadRecord reads a record the device does not serve itself: user
	// indices (0..0x7FFF) and profile indices (0xB000..0xBFFF) without a
	// model.Record, and indices the device does not know. Return a *pnio.StatusError (see RecordError) to
	// answer with a PNIO status.
	ReadRecord(ctx context.Context, r RecordRequest) ([]byte, error)

	// WriteRecord writes a user or profile record (indices 0..0x7FFF and
	// 0xB000..0xBFFF); the device answers writes of other indices it does
	// not know with "invalid index". Writes of model.Records are validated
	// (ReadOnly, Length) by the device and reported here with Modeled set;
	// nil stores them, an error rejects the write and stores nothing.
	WriteRecord(ctx context.Context, r RecordRequest, data []byte) error

	// PrmEnd reports the end of parameterization of an AR. When it
	// returns nil the device sends ApplicationReady; an error aborts the
	// AR. It may block until the application is ready (within the CM
	// activity timeout of the AR).
	PrmEnd(ctx context.Context, ar ARInfo) error

	// StateChanged reports the state transitions of the ARs, one at a time
	// and in the order the ARs went through them, on the device's
	// observation goroutine after the goroutine that caused the transition
	// went on. It shares a bounded queue (256) with Metrics, not with
	// Config.Events, which has its own (Callbacks.SecurityEvents): a
	// transition that does not fit is dropped and counted in
	// Stats().Callbacks.Observations, so a gap is visible there; one that
	// panics or ends its goroutine is counted as failed.
	StateChanged(ar ARInfo, from, to ARState)

	// AlarmAck reports the acknowledgement of an alarm by the controller.
	AlarmAck(ar ARInfo, ack pnio.AlarmAck)

	// Signal is a DCP request to flash the signal LED.
	Signal()

	// ResetToFactory is a DCP request to reset; mode is one of the
	// dcp.Reset* values. The device then aborts its ARs and resets what
	// the mode covers. Return an error code to refuse.
	ResetToFactory(mode uint16) dcp.BlockError

	// NameChanged and IPChanged report a DCP Set.
	NameChanged(name string, permanent bool)
	IPChanged(s dcp.IPSuite, permanent bool)
}

// NopHandler is a Handler that accepts everything and serves no records of
// its own.
type NopHandler struct{}

// ReadRecord answers "invalid index".
func (NopHandler) ReadRecord(context.Context, RecordRequest) ([]byte, error) {
	return nil, RecordError(pnio.RWInvalidIndex, 0)
}

// WriteRecord accepts writes of model records and rejects others with
// "invalid index".
func (NopHandler) WriteRecord(_ context.Context, r RecordRequest, _ []byte) error {
	if r.Modeled {
		return nil
	}
	return RecordError(pnio.RWInvalidIndex, 0)
}

// PrmEnd returns nil: the application is ready at once.
func (NopHandler) PrmEnd(context.Context, ARInfo) error { return nil }

// StateChanged does nothing.
func (NopHandler) StateChanged(ARInfo, ARState, ARState) {}

// AlarmAck does nothing.
func (NopHandler) AlarmAck(ARInfo, pnio.AlarmAck) {}

// Signal does nothing.
func (NopHandler) Signal() {}

// ResetToFactory accepts.
func (NopHandler) ResetToFactory(uint16) dcp.BlockError { return dcp.BlockErrorNone }

// NameChanged does nothing.
func (NopHandler) NameChanged(string, bool) {}

// IPChanged does nothing.
func (NopHandler) IPChanged(dcp.IPSuite, bool) {}

// RecordError returns the error a Handler returns to answer a Read or
// Write with an ErrorDecode PNIORW status: code1 is one of the pnio.RW*
// values, code2 is application specific. The device fills in the
// ErrorCode of the service.
func RecordError(code1, code2 uint8) error {
	return &pnio.StatusError{Op: "record", Status: pnio.Status{Decode: pnio.DecodePNIORW, Code1: code1, Code2: code2}}
}

// ARState is the state of an application relationship on the device.
type ARState uint8

// AR states. An IOCAR goes Parameterizing → AppReadyPending → WaitData →
// Data: it waits in WaitData, after the controller confirmed the
// ApplicationReady, until every output IOCR has received its first qualifying
// frame (DataStatus valid or backup), and goes straight to Data when they have. A PrmBegin returns it
// from Data to Parameterizing; an IOSAR (device access) is in Data from its
// Connect. Every state can go to Closed.
const (
	ARStateNone ARState = iota
	ARStateParameterizing
	ARStateAppReadyPending
	ARStateData
	ARStateClosed
	// ARStateWaitData follows Closed to keep the values of the states
	// before it (since v0.32.0).
	ARStateWaitData
)

func (s ARState) String() string {
	switch s {
	case ARStateNone:
		return "None"
	case ARStateParameterizing:
		return "Parameterizing"
	case ARStateAppReadyPending:
		return "ApplicationReadyPending"
	case ARStateWaitData:
		return "WaitData"
	case ARStateData:
		return "Data"
	case ARStateClosed:
		return "Closed"
	default:
		return "ARState(?)"
	}
}

// transitions is the table of allowed AR state transitions.
var transitions = map[ARState][]ARState{
	ARStateNone:            {ARStateParameterizing, ARStateData, ARStateClosed},
	ARStateParameterizing:  {ARStateAppReadyPending, ARStateClosed},
	ARStateAppReadyPending: {ARStateWaitData, ARStateData, ARStateClosed},
	ARStateWaitData:        {ARStateData, ARStateClosed},
	ARStateData:            {ARStateParameterizing, ARStateClosed},
	ARStateClosed:          {},
}

// CanTransition reports whether the state machine allows from → to.
func CanTransition(from, to ARState) bool {
	return slices.Contains(transitions[from], to)
}

// ARInfo describes an application relationship.
type ARInfo struct {
	// ID numbers the ARs of the device: it is never reused while the
	// device runs (an AR UUID is, by a rerun). It is the key of the AR in
	// Event and Stats; zero for an AR that does not exist yet.
	ID             uint64
	UUID           rpc.UUID
	Type           pnio.ARType
	SessionKey     uint16
	State          ARState
	ControllerMAC  ethernet.MAC
	ControllerAddr net.Addr
	ControllerName string
	// InputFrameID and OutputFrameID are the FrameIDs of the cyclic
	// frames (zero for an IOSAR).
	InputFrameID, OutputFrameID uint16
	// CycleNanos is the cycle time of the input IOCR (zero for an IOSAR).
	CycleNanos int64
	// SendClockFactor, ReductionRatio, WatchdogFactor and DataHoldFactor
	// are those of the output IOCR the controller requested in the
	// Connect (zero for an IOSAR). Its cycle is SendClockFactor ×
	// ReductionRatio × 31.25 µs. From the first qualifying output frame
	// on (DataStatus valid or backup), the AR is aborted with
	// pnio.AbortConsumerDHT once no qualifying output frame has arrived
	// for DataHoldFactor cycles; before it, the CM activity
	// timeout bounds the wait (pnio.AbortCMITimeout).
	SendClockFactor, ReductionRatio, WatchdogFactor, DataHoldFactor uint16
	// CloseReason is set once the AR is closed: the abort reason, or 0
	// after a release.
	CloseReason pnio.AbortReason
	// OutputStatus is the DataStatus of the newest qualifying output frame
	// of the controller: its ProviderState (Running) is the controller's
	// RUN or STOP, its StationProblemIndicator (StationProblem) a problem
	// the controller reports. It is zero before the first frame and for an
	// IOSAR, which is no STOP: check Valid (or that it is not zero) before
	// Running. In the ARInfo of an AR that ended it is the last one.
	OutputStatus rt.DataStatus
	// RejectDCPSet is RejectDCPsetRequests of the Connect's ARProperties
	// (pnio.ARPropRejectDCPSet, a PROFINET Security Class 1 capability): from
	// the Connect until the AR ends, the device refuses every DCP Set
	// block but Signal (dcp.SetGuard). Like every field the controller
	// sends, it is a claim: DCP authenticates nobody, and anyone who can
	// connect can set it.
	RejectDCPSet bool
}
