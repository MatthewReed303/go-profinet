// SPDX-License-Identifier: MIT

// Package device implements a PROFINET IO-Device (conformance class A,
// RT_CLASS_1/2): the DCP responder, the RPC server for Connect, Read,
// Write, Control and Release, application relationships with their
// explicit state machine, cyclic input production and output consumption,
// alarms, diagnosis and identification and maintenance records.
//
// The application describes the device with a [model.Device], provides
// input data with [Device.SetInput], reads output data with
// [Device.Output] and answers its own records through a [Handler]. Process
// data and protocol processing are kept apart: the device copies data
// into and out of the cyclic frames on its own goroutines.
package device

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/alarm"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/internal/guard"
	"github.com/otfabric/go-profinet/internal/hook"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/l2"
	"github.com/otfabric/go-profinet/l2/bridge"
	"github.com/otfabric/go-profinet/lldp"
	"github.com/otfabric/go-profinet/model"
	"github.com/otfabric/go-profinet/mrp"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
	"github.com/otfabric/go-profinet/rt"
	"github.com/otfabric/go-profinet/snmp"
	"github.com/otfabric/go-profinet/store"
)

// ListenPacketFunc opens a UDP socket; net.ListenConfig.ListenPacket and
// netstack.Stack.ListenPacket have this signature.
type ListenPacketFunc func(ctx context.Context, network, address string) (net.PacketConn, error)

// IMData are the writable I&M records of the device (I&M1 to I&M4).
type IMData struct {
	IM1 pnio.IM1
	IM2 pnio.IM2
	IM3 pnio.IM3
	IM4 pnio.IM4
}

// Config configures a [Device].
type Config struct {
	// Model describes the device; required.
	Model *model.Device
	// Mux is the Layer 2 port; required. With a Bridge it is the mux of
	// the bridge's CPU port (the device's interface).
	Mux *l2.Mux
	// Bridge makes the device a multiport device: each bridge port is a
	// device port (port submodules 0x8001, 0x8002, ... of the model's
	// DAP, which must declare them), with its own MAC address, LLDP agent
	// and link state. nil: the device has one port, Mux's. The caller
	// owns the bridge and closes it after the device.
	Bridge *bridge.Bridge
	// MRP runs media redundancy on two ports of a multiport device (a
	// Bridge is required); nil: none, and the MRP records are refused.
	MRP *MRPConfig
	// SystemRedundancy accepts the IOCARSRs of S2 AR sets: EXPERIMENTAL,
	// not interoperable (sr.go). nil refuses IOCARSR, as before.
	SystemRedundancy *SRConfig
	// StationName and IP are the initial station name and IP suite.
	StationName string
	IP          dcp.IPSuite
	// ListenPacket opens the RPC sockets. nil uses the operating system's
	// UDP stack.
	ListenPacket ListenPacketFunc
	// ApplyIP applies a DCP Set of the IP suite to the IP stack the RPC
	// sockets use. nil only records the new suite (and reports it in
	// DCP); an application on a real interface configures the operating
	// system itself (Handler.IPChanged is called either way).
	// It runs for the DCP responder as the Handler's DCP methods do: one
	// call at a time, on a goroutine of its own, waited for within the
	// Set's deadline (DCPPolicy.SetTimeout). A call that does not return
	// in time is abandoned (Stats().Callbacks) and the Set answered "SET
	// not possible"; Sets that arrive while it still runs are answered
	// "resource error". It may call the Device's methods, Close included,
	// which does not wait for it; Close abandons it at its bound. One that
	// panics or ends its goroutine refuses the Set.
	ApplyIP func(s dcp.IPSuite, permanent bool) error
	// RPCPort is the port of the RPC server. Zero means 34964.
	RPCPort int
	// ControllerRPCPort is the controller's port that ApplicationReady is
	// sent to when the Connect request has no ARRPCBlockReq. Zero means
	// 34964.
	ControllerRPCPort int
	// Handler receives the events and records the device does not handle
	// itself. nil uses NopHandler.
	Handler Handler
	// Authorize decides, before the device carries it out, every Connect,
	// record Read and Write (I&M, PDev, MRP and the device's own records
	// included) and Control PrmBegin and PrmEnd that passed the device's
	// own checks: nil allows, any other error refuses. It is supplemental:
	// it can only refuse what the device would do. A *pnio.StatusError
	// selects the status of the answer; any other error answers a Read or
	// Write with "access denied" and a Connect or Control with CMRPC
	// "state conflict". A decision that panics, ends its goroutine
	// (runtime.Goexit), or allows after its context ended or its AR closed
	// refuses. It runs on the RPC worker of the request, several at a
	// time, and holds that worker while it runs (SECURITY.md lists what
	// else it holds and what ends a grant). nil allows everything, as
	// before. DCP Set has its own decision point, DCPPolicy.Authorize.
	Authorize Authorizer
	// Events receives the security-relevant facts of the device as typed
	// events: each decision of Authorize, and each Connect it refused. It
	// is called on a goroutine of its own, one event at a time and in
	// their order, through a queue of 256 events that only Events uses
	// and that no protocol goroutine waits for. Metrics and
	// Handler.StateChanged go through another queue on another goroutine,
	// so they cannot take its places, and one that blocks does not delay
	// Events; events are therefore not ordered with them (join them by
	// ARID). An event that does not fit, because Events blocks or the
	// events come faster than it returns, is dropped and counted in
	// Stats().Callbacks.SecurityEvents.Dropped, as one whose call panics
	// or ends its goroutine is counted in SecurityEvents.Failed; the
	// operation it reports is not delayed. Close delivers the events
	// queued within its bound; past it, a blocked Events call is
	// abandoned and the events still queued are dropped, both counted in
	// SecurityEvents. nil reports none.
	Events func(Event)
	// OnOutput is called when what Output returns may have changed: when a
	// cyclic frame of a controller brought other output data or another
	// IOPS than the submodule had, or another DataStatus than the AR's
	// frame before it; for the first frame of each AR; and when an AR
	// ended, which makes the IOPS of its outputs bad. Output returns the
	// new values by then. It tells that something changed, not what.
	//
	// It runs on a goroutine of the device that delivers nothing else, one
	// call at a time over all ARs, and no protocol goroutine waits for it:
	// changes that arrive while a call runs are taken together in one more
	// call, for the newest values, and the calls merged that way are
	// counted (Stats().OnOutput.Dropped). It has no deadline. While it
	// blocks no further call is made, however many ARs come and go; cyclic
	// data, Output and the ARs go on. One that panics or ends its goroutine
	// (runtime.Goexit) is counted (Failed) and logged. It may call any
	// method of the Device, Close included, which then does not wait for
	// it; otherwise Close waits for it at most CloseTimeout and a second,
	// abandons a call still running (Abandoned) and makes none afterwards.
	// nil: none; the outputs are read with Output.
	OnOutput func()
	// IM holds the initial I&M1 to I&M4 records.
	IM IMData
	// RejectSupervisorAR refuses IOSAR (device access) connections.
	RejectSupervisorAR bool
	// DisableLLDP stops the device from sending LLDP.
	DisableLLDP bool
	// LLDPInterval is the LLDP transmit interval. Zero means 5 s.
	LLDPInterval time.Duration
	// NoResponseDelay answers DCP Identify at once (for tests).
	NoResponseDelay bool
	// Hello makes the device announce itself with DCP Hello requests, so
	// that its IO controller can connect without an Identify: a sequence
	// at start and, with a port that reports its link state
	// (l2.LinkStater), whenever the link comes up, while no IO controller
	// is connected. A DCP Set and a Connect end the sequence. The device's
	// DeviceInitiative then reports Hello. Zero (dcp.HelloOff) sends none.
	Hello dcp.HelloMode
	// HelloOptions configure each sequence: the number of Hellos and
	// their interval, and the delay after the link came up in mode
	// dcp.HelloOnLinkUpDelayed. Zero values are the defaults of
	// dcp.HelloOptions.
	HelloOptions dcp.HelloOptions
	// DHCP are the DHCP options (DCP option 3) the device reports in
	// Identify and Get responses, for example dcp.DHCPClientIDFromMAC()
	// and dcp.DHCPControlParameter(dcp.DHCPControlOn). The library has no
	// DHCP client: addressing stays with the operating system, and the
	// device only reports what the application configures.
	DHCP []dcp.DHCPParameter
	// IPFromDHCP reports the initial IP suite as set by DHCP (IP
	// BlockInfo 0x0002) until a DCP Set changes it.
	IPFromDHCP bool
	// SetDHCP receives a DCP Set of a DHCP option; when it returns
	// dcp.BlockErrorNone the device reports the new value. nil refuses
	// every such Set with "option not supported".
	// It runs for the DCP responder as the Handler's DCP methods do: one
	// call at a time, on a goroutine of its own, waited for within the
	// Set's deadline (DCPPolicy.SetTimeout). A call that does not return
	// in time is abandoned (Stats().Callbacks) and the Set answered "SET
	// not possible"; Sets that arrive while it still runs are answered
	// "resource error". It may call the Device's methods, Close included,
	// which does not wait for it; Close abandons it at its bound. One that
	// panics or ends its goroutine refuses the Set.
	SetDHCP func(p dcp.DHCPParameter, permanent bool) dcp.BlockError
	// DCPPolicy restricts the DCP responder: a read-only mode (Set
	// refused, Identify and Get answered), rate limits per source for
	// Identify responses and Set requests, and audit events for every Set,
	// ResetToFactory and refused request. The zero value restricts nothing.
	DCPPolicy dcp.Policy
	// ApplicationReadyTimeout bounds the ApplicationReady call. Zero
	// means 6 s (p-net's 3 tries of 2 s).
	ApplicationReadyTimeout time.Duration
	// Store keeps what the device must remember across a restart: the
	// station name and IP suite of a permanent DCP Set, DHCP options and
	// the I&M records (persist.go says what and when). At start its values
	// replace StationName, IP, DHCP and IM. nil keeps everything in
	// memory, as before. The device saves one change at a time, outside
	// its locks: a change that comes while another is being saved is
	// refused at once ("resource error" for a DCP Set, "resource busy"
	// for a record write), and a failed save makes the device read the
	// store back before the next change (Stats().Store).
	Store store.Store
	// StoreTimeout bounds each call of Store; the device stops waiting
	// for one that takes longer (it is abandoned, and the save counts as
	// failed). The calls a record write makes (I&M, CIMSNMPAdjust) also
	// end with the write's request: its deadline or the controller's
	// cancel; the request's place among the RPC workers that run
	// application code stays taken until the call returns. Zero means
	// 5 s.
	StoreTimeout time.Duration
	// StoreKey is the device's key in Store; empty means
	// DefaultStoreKey. Devices that share a Store need their own keys.
	StoreKey string
	// SNMP starts a read-only SNMPv1/v2c agent on UDP port 161 (opened
	// with ListenPacket) with MIB-II and the LLDP-MIB. nil, the
	// default, runs none.
	SNMP *SNMPConfig
	// Logger receives diagnostics, on a goroutine of the component
	// through a bounded queue (profinet.Logger). nil logs nothing.
	Logger profinet.Logger
	// Metrics receives the AR state changes, connects, aborts, record
	// requests and alarms of the device, on the device's observation
	// goroutine, through a bounded queue (256) it shares with
	// Handler.StateChanged and not with Events: losses are counted in
	// Stats().Callbacks.Observations. nil collects nothing.
	Metrics profinet.Metrics
	// CloseTimeout bounds how long Close waits for application code: for
	// the Handler methods, decisions and Store calls still running when
	// Close is called and for the observations and security events
	// queued (the StateChanged reports of the ARs it ends included). Close then stops waiting for
	// them: they are abandoned, counted in Stats().Callbacks until they
	// return, and what they return is discarded. Close returns within
	// CloseTimeout plus one second (see Close). Zero means 5 s.
	CloseTimeout time.Duration

	// rpcTimeout, when a test set it, replaces the RPC server's
	// HandlerTimeout.
	rpcTimeout time.Duration
}

// needsBudget reports whether the application configured code that an RPC
// request can run on its worker.
func (d *Device) needsBudget() bool {
	c := &d.cfg
	return c.Handler != nil || c.Authorize != nil || c.Store != nil
}

// rpcWorkers is the number of the RPC server's workers, and appWorkers the
// number of them that may serve a request that runs application code: a
// Connect, a Read or Write, a PrmBegin or PrmEnd. The other two stay for
// the requests that run none (a Release), so a controller can end its AR
// while application code holds the others. PROFINET RPC authenticates
// nobody, so one source (an IPv4 address or an IPv6 /64) holds at most
// perSource of them: max(1, appWorkers/8). A request that finds no
// reservation for application code is refused at once (serve.go).
const (
	rpcWorkers = 8
	appWorkers = rpcWorkers - 2
	perSource  = max(1, appWorkers/8)
)

type key struct {
	slot, subslot uint16
}

type ioData struct {
	data []byte
	iops uint8
}

// Device is a PROFINET IO-Device. Its methods are safe for concurrent use.
type Device struct {
	cfg Config
	log profinet.Logger
	// lane delivers the log entries to Config.Logger; nil without one.
	lane *logx.Lane
	// obs delivers the ordinary observations (Metrics, StateChanged) on
	// a goroutine of its own; nil when the application configured none.
	obs *guard.Queue[func()]
	// outs delivers Config.OnOutput: its one place holds the call that is
	// due, which sees the newest outputs; nil without OnOutput.
	outs *guard.Queue[func()]
	// sec delivers Config.Events on another goroutine, so that the
	// ordinary observations neither fill nor hold it up; nil without
	// Events.
	sec     *guard.Queue[func()]
	met     profinet.Metrics
	model   *model.Device
	apis    []uint32 // of the plugged submodules (model.APIs)
	handler Handler
	// dcpFx counts the application callbacks of DCP Sets still running
	// (guarded.go); the responder's station refuses Sets while one does.
	dcpFx  *dcpEffects
	object rpc.UUID

	mux    *l2.Mux
	dcpR   *dcp.Responder
	alarms *alarm.Manager
	disp   *rt.Dispatcher
	sched  *rt.Scheduler
	ports  []*port
	mrpSt  *mrpState
	// mrpMu serializes MRP entity replacement and its stop.
	mrpMu  sync.Mutex
	rpcSrv *rpc.Server
	rpcCli *rpc.Client
	snmpA  *snmp.Agent
	// snmpAdj is the SNMP access a controller set with CIMSNMPAdjust
	// (snmpadjust.go); nil is the configuration's. Guarded by mu.
	snmpAdj *storedSNMP
	// snmpStart is when the SNMP agent started (sysUpTime 0).
	snmpStart time.Time
	// The persistent state (persist.go): storeMu guards it (held only
	// briefly, never across a call of the store), stored is what the
	// store holds (savedRaw its encoding, when this device saved or
	// loaded it), storeErr why it was not used. storeSaving is the
	// reservation of the change being saved, storeFenced is set while a
	// failed save left the store uncertain, storeRunning counts the calls
	// of the store still running (abandoned ones included).
	storeKey     string
	storeMu      sync.Mutex
	stored       persisted
	savedRaw     []byte
	storeErr     error
	storeSaving  bool
	storeFenced  bool
	storeRunning int
	storeStats   StoreStats

	// mu guards the station state and the ARs.
	mu   sync.Mutex
	name string
	ip   dcp.IPSuite
	ars  map[rpc.UUID]*ar
	// reserved counts the Connects in progress, reservedIO those of
	// IOCARs; arSeq numbers the Connects.
	reserved   int
	reservedIO int
	// replacing are the ARs Connects in progress replace (reruns).
	replacing map[*ar]bool
	// connecting are the ARUUIDs of the Connects in progress: a second
	// Connect for one of them is refused until the first ends.
	connecting map[rpc.UUID]bool
	// resetting is set while a DCP ResetToFactory runs: Connects are
	// refused.
	resetting bool
	arSeq     uint64
	// frameIDs are the FrameIDs of the output CRs and the AR holding each.
	frameIDs map[uint16]*ar
	records  map[recKey][]byte
	im       IMData
	diags    map[key][]pnio.DiagnosisItem
	// diagOwed are the diagnosis alarms of a submodule that were not
	// delivered (alarms.go, owedDiag).
	diagOwed map[key]owedDiag
	closed   bool
	pd       pdevState

	// pdPoke wakes the PDev check evaluator.
	pdPoke chan struct{}

	// diagSem orders the diagnosis operations (AddDiagnosis,
	// RemoveDiagnosis): each holds it from its change of the diagnoses to
	// its last alarm, so a controller receives the reports in the order of
	// the changes. It is not d.mu: the alarms wait for the network.
	diagSem chan struct{}
	// afterDiagChange, when set (tests), runs after a diagnosis operation
	// changed the state and before it reports it.
	afterDiagChange func()
	// diagFailed, when set (tests), runs when a diagnosis alarm was not
	// delivered, before the rest is owed.
	diagFailed func()
	// evalPaused, when set (tests), is called by the port evaluation
	// after it read the port's state and before it records its result.
	evalPaused func(subslot uint16)
	// mrpRetry, when set (tests), is the first delay of an MRP recovery
	// in place of mrpRetryMin.
	mrpRetry time.Duration
	// mrpWG counts the MRP recoveries; d.ctx ends them.
	mrpWG sync.WaitGroup
	// mrpNew, when set (tests), starts the MRP entity in place of mrp.New.
	mrpNew func(mrp.Config) (*mrp.Entity, error)
	// allocAlarmRef, when a test set it (under mu), gives the AR's alarm
	// reference in place of the alarm manager's AllocRef:
	// 0 stands for every reference in use without opening 65534
	// endpoints (a goroutine each).
	allocAlarmRef func() uint16

	// dhcp are the DHCP options DCP reports; ipDHCP marks ip as set by
	// DHCP. Both under mu.
	dhcp   []dcp.DHCPParameter
	ipDHCP bool

	// imgMu guards the process data images; it is never held while
	// another lock is taken.
	imgMu   sync.RWMutex
	inputs  map[key]*ioData
	outputs map[key]*ioData
	// owner is the IOCAR that owns each submodule and claimers the IOCARs
	// that may (shared device, owner.go).
	owner    map[key]*ar
	claimers map[*ar]bool
	// srSets are the AR sets of system redundancy, guarded by mu.
	srSets map[[14]byte]*srSet

	// rpcPort is cfg.RPCPort, validated by New.
	rpcPort uint16

	ctx    context.Context
	cancel context.CancelFunc
	// wg tracks the device's goroutines; Close waits for them. A
	// goroutine started after Close began (d.closed) would race with
	// Wait, so the goroutines started by others than the device's own
	// check closed or, for an AR's teardown, joined, under mu.
	wg     sync.WaitGroup
	joined bool
	// tearing are the ARs whose teardown runs (abort.go); Close waits for
	// them within its bound.
	tearing map[*ar]struct{}
	// exec runs the application's callbacks and accounts for them
	// (guarded.go): Close stops waiting for them at its bound.
	exec *guard.Exec
	// budget bounds the RPC requests that may run application code at
	// once (appWorkers); busy counts those refused because it was full.
	// appCode is set when the application configured code a request can
	// run; without it no request takes a reservation.
	budget  *guard.Budget[netip.Prefix]
	busy    atomic.Uint64
	appCode bool

	// connectHook, when a test set it before the first Connect, runs on
	// the goroutine of a Connect at the stages below.
	connectHook func(a *ar, stage connectStage)
	// teardownHook, when a test set it before the first abort, runs at the
	// start of each AR's teardown, on its goroutine.
	teardownHook func(a *ar)
	// frameIDHook, when a test set it before the first Connect, runs
	// when the FrameID id of the AR a is given back.
	frameIDHook func(a *ar, id uint16)
	// storeRecordHook, when a test set it, runs in storeRecord between
	// the check of the submodule's owner and the store, with d.mu and
	// imgMu (read) held.
	storeRecordHook func()
}

// connectStage names a point of a Connect for Device.connectHook.
type connectStage int

const (
	// connectBuilt: the alarm endpoints and the cyclic machinery of the
	// AR exist; an abort is still kept for the Connect.
	connectBuilt connectStage = iota
	// connectAbortable: an abort acts on the AR itself; the AR is not in
	// the device's table yet.
	connectAbortable
)

type recKey struct {
	slot, subslot uint16
	index         pnio.Index
}

// New starts an IO-Device: the DCP responder, LLDP, the alarm and cyclic
// machinery and the RPC server.
func New(cfg Config) (*Device, error) {
	if cfg.Model == nil || cfg.Mux == nil {
		return nil, fmt.Errorf("device: %w: Model and Mux are required", profinet.ErrInvalidConfig)
	}
	if err := cfg.Model.Validate(); err != nil {
		return nil, err
	}
	if cfg.StationName != "" {
		if err := dcp.ValidateStationName(cfg.StationName); err != nil {
			return nil, err
		}
	}
	if err := validateDHCP(cfg.DHCP); err != nil {
		return nil, err
	}
	if cfg.Hello > dcp.HelloOnLinkUpDelayed {
		return nil, fmt.Errorf("device: %w: Hello mode %s", profinet.ErrInvalidConfig, cfg.Hello)
	}
	if cfg.Hello != dcp.HelloOff {
		opts, err := cfg.HelloOptions.Normalize()
		if err != nil {
			return nil, err
		}
		if cfg.Hello == dcp.HelloOnLinkUp {
			opts.Delay = 0
		}
		cfg.HelloOptions = opts
	}
	if cfg.RPCPort == 0 {
		cfg.RPCPort = rpc.Port
	}
	if cfg.ControllerRPCPort == 0 {
		cfg.ControllerRPCPort = rpc.Port
	}
	if cfg.RPCPort < 0 || cfg.RPCPort > math.MaxUint16 {
		return nil, fmt.Errorf("device: %w: RPCPort %d out of range", profinet.ErrInvalidConfig, cfg.RPCPort)
	}
	if cfg.ControllerRPCPort < 0 || cfg.ControllerRPCPort > math.MaxUint16 {
		return nil, fmt.Errorf("device: %w: ControllerRPCPort %d out of range", profinet.ErrInvalidConfig, cfg.ControllerRPCPort)
	}
	rpcPort := uint16(cfg.RPCPort)
	if cfg.ApplicationReadyTimeout <= 0 {
		cfg.ApplicationReadyTimeout = 6 * time.Second
	}
	if cfg.ListenPacket == nil {
		lc := &net.ListenConfig{}
		cfg.ListenPacket = lc.ListenPacket
	}
	if cfg.Model.Capabilities.MaxARs == 0 {
		cfg.Model.Capabilities.MaxARs = 2
	}
	if cfg.CloseTimeout <= 0 {
		cfg.CloseTimeout = 5 * time.Second
	}
	if cfg.StoreTimeout <= 0 {
		cfg.StoreTimeout = defaultStoreTimeout
	}
	log := cfg.Logger
	var lane *logx.Lane
	if log == nil || log == profinet.NopLogger() {
		log = profinet.NopLogger()
	} else {
		// The device's goroutines never wait for the Logger: its entries
		// reach it through a lane, on a goroutine of their own.
		lane = logx.NewLane()
		log = lane.Logger(log)
	}
	// The application's callbacks run guarded: one that panics or ends its
	// goroutine does not end the device's goroutine that called it, and
	// the device stops waiting for one at Close's bound (guarded.go). The
	// defaults are the library's and run as they are.
	x := guard.NewExec()
	fx := &dcpEffects{x: x, bound: dcpBound(cfg.DCPPolicy)}
	var h Handler = NopHandler{}
	if cfg.Handler != nil {
		h = guardedHandler{cfg.Handler, log, x, fx, newARCallbacks(cfg.Model.Capabilities.MaxARs)}
	}
	// The observations reach the application on a goroutine of their own,
	// through a bounded queue: no device goroutine waits for them. The
	// security events have a queue and a goroutine of their own, which
	// the ordinary observations cannot fill or block (OBS-R03).
	var obs, sec, outs *guard.Queue[func()]
	if cfg.Handler != nil || cfg.Metrics != nil {
		obs = guard.NewFuncQueue(0, func(err error) { log.Warnf("device: observation: %v", err) })
	}
	if cfg.Events != nil {
		sec = guard.NewFuncQueue(0, func(err error) { log.Warnf("device: Events: %v", err) })
	}
	if cfg.OnOutput != nil {
		outs = guard.NewFuncQueue(1, func(err error) { log.Warnf("device: OnOutput: %v", err) })
	}
	var met profinet.Metrics = profinet.NopMetrics{}
	if cfg.Metrics != nil {
		met = guard.ObserveMetrics(cfg.Metrics, obs)
	}
	cfg.ApplyIP = guardApplyIP(fx, cfg.ApplyIP)
	cfg.SetDHCP = guardSetDHCP(fx, cfg.SetDHCP)
	ctx, cancel := context.WithCancel(context.Background())
	d := &Device{
		cfg:        cfg,
		rpcPort:    rpcPort,
		log:        log,
		dcpFx:      fx,
		lane:       lane,
		obs:        obs,
		sec:        sec,
		outs:       outs,
		met:        met,
		model:      cfg.Model,
		apis:       cfg.Model.APIs(),
		handler:    h,
		object:     pnio.ObjectUUID(max(cfg.Model.Identity.Instance, 1), cfg.Model.Identity.DeviceID, cfg.Model.Identity.VendorID),
		mux:        cfg.Mux,
		name:       cfg.StationName,
		ip:         cfg.IP,
		dhcp:       cloneDHCP(cfg.DHCP),
		ipDHCP:     cfg.IPFromDHCP,
		ars:        map[rpc.UUID]*ar{},
		frameIDs:   map[uint16]*ar{},
		records:    map[recKey][]byte{},
		im:         cfg.IM,
		storeKey:   cfg.StoreKey,
		diags:      map[key][]pnio.DiagnosisItem{},
		diagOwed:   map[key]owedDiag{},
		diagSem:    make(chan struct{}, 1),
		pd:         pdevState{checks: map[uint16]*pnio.PDPortDataCheck{}, adjusts: map[uint16]*pnio.PDPortDataAdjust{}, active: map[uint16][]uint16{}},
		pdPoke:     make(chan struct{}, 1),
		inputs:     map[key]*ioData{},
		owner:      map[key]*ar{},
		claimers:   map[*ar]bool{},
		srSets:     map[[14]byte]*srSet{},
		replacing:  map[*ar]bool{},
		connecting: map[rpc.UUID]bool{},
		tearing:    map[*ar]struct{}{},
		outputs:    map[key]*ioData{},
		ctx:        ctx,
		cancel:     cancel,
		exec:       x,
		budget:     guard.NewBudget[netip.Prefix](appWorkers, perSource),
	}
	d.appCode = d.needsBudget()
	d.model.Each(func(p model.PluggedSubmodule) {
		k := key{p.Slot, p.Submodule.Subslot}
		t := p.Submodule.Type()
		if t == pnio.SubmoduleNoIO || t.HasInput() {
			d.inputs[k] = &ioData{data: make([]byte, p.Submodule.InputLen), iops: pnio.IOxSGood}
		}
		if t.HasOutput() {
			d.outputs[k] = &ioData{data: make([]byte, p.Submodule.OutputLen), iops: pnio.IOxSBad}
		}
		for _, r := range p.Submodule.Records {
			v := r.Default
			if v == nil {
				v = make([]byte, r.Length)
			}
			d.records[recKey{p.Slot, p.Submodule.Subslot, r.Index}] = append([]byte(nil), v...)
		}
	})
	if d.storeKey == "" {
		d.storeKey = DefaultStoreKey
	}
	if cfg.Store != nil {
		if err := checkStoreKey(d.storeKey); err != nil {
			cancel()
			d.closeLane(time.Now().Add(closeLibraryTimeout))
			return nil, err
		}
		d.loadState()
	}
	if err := d.start(); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func (d *Device) start() error {
	var err error
	d.sched = rt.NewScheduler()
	if d.alarms, err = alarm.NewManager(d.mux); err != nil {
		return err
	}
	if d.disp, err = rt.NewDispatcher(d.mux); err != nil {
		return err
	}
	if err := d.openPorts(); err != nil {
		return err
	}
	// LLDP before DCP: the DCP responder reads its alias.
	if !d.cfg.DisableLLDP {
		if err := d.startLLDP(); err != nil {
			return err
		}
	}
	if d.cfg.MRP != nil {
		if err := d.startMRP(); err != nil {
			return err
		}
	}
	cconn, err := d.cfg.ListenPacket(d.ctx, "udp4", ":0")
	if err != nil {
		return fmt.Errorf("device: RPC client socket: %w", err)
	}
	d.rpcCli = rpc.NewClient(cconn, true, rpc.ClientOptions{Logger: d.log, Retransmit: 2 * time.Second, Activities: 2})
	conn, err := d.cfg.ListenPacket(d.ctx, "udp4", ":"+strconv.Itoa(d.cfg.RPCPort))
	if err != nil {
		return fmt.Errorf("device: RPC socket: %w", err)
	}
	d.rpcSrv = rpc.NewServer(conn, true, rpc.ServerOptions{Workers: rpcWorkers, HandlerTimeout: d.cfg.rpcTimeout, Logger: d.log})
	d.rpcSrv.Register(pnio.DeviceInterface, pnio.InterfaceVersion, rpc.HandlerFunc(d.serveRPC))
	if d.cfg.SNMP != nil {
		if err := d.startSNMP(); err != nil {
			return err
		}
	}
	// DCP last: once the device can be found, everything a controller
	// talks to is in place.
	r, err := dcp.NewResponder(d.mux, guardedStation{station: station{d}, fx: d.dcpFx}, dcp.ResponderOptions{Logger: d.log, NoResponseDelay: d.cfg.NoResponseDelay, Policy: d.cfg.DCPPolicy})
	if err != nil {
		return err
	}
	// The device's identity changes with its name, its address, its DHCP
	// options and its neighbors: the responder asks the device's own
	// function, which does not block, rather than a snapshot.
	hook.DCPLiveIdentity(r, station{d}.Identity)
	// Under mu: the RPC server already runs, and a Connect reads it.
	d.mu.Lock()
	d.dcpR = r
	d.mu.Unlock()
	d.wg.Add(1)
	go d.evalPDev()
	if d.hasLinkState() {
		d.wg.Add(1)
		go d.watchLinks()
	}
	if d.cfg.Hello != dcp.HelloOff {
		d.startHello()
	}
	return nil
}

// helloLinkPoll is how often the device polls the link state of its port
// (Hello on link up, port data, port checks).
const helloLinkPoll = 50 * time.Millisecond

// startHello starts a Hello sequence unless an IO controller is
// connected or the link is down.
func (d *Device) startHello() {
	if !d.anyLinkUp() {
		return
	}
	d.mu.Lock()
	busy := d.hasIOAR() || d.reservedIO > 0 || d.closed || d.pd.helloBlocked(d.portSubslots())
	d.mu.Unlock()
	if busy {
		return
	}
	if err := d.dcpR.StartHello(d.cfg.HelloOptions); err != nil {
		d.log.Debugf("device: Hello: %v", err)
	}
}

// Close aborts every AR and stops the device. It is safe to call more
// than once and from multiple goroutines; a call made while another is in
// progress returns at once, before that one has finished.
//
// Close returns within Config.CloseTimeout plus one second,
// every wait derived from that one end time:
//
//   - For at most CloseTimeout it waits for the ARs to be released and
//     their ends reported, and for the application code still running:
//     the Handler methods, decisions and Store calls, and the
//     observations queued (the StateChanged reports of the ARs it ends
//     included). Then it stops waiting: the callbacks still running are
//     abandoned (Stats().Callbacks counts them until they return), and
//     no callback starts any more.
//   - In the second after, it stops the device's own components and
//     goroutines, whose work is the library's and bounded by its own
//     timeouts (an AR's teardown, an RPC worker that returns once the
//     callback it ran is abandoned, a timer), and the observations,
//     security events and log entries still queued reach the
//     application and the Logger. The ordinary observations and the
//     security events (Config.Events) are closed together, so that a
//     blocked Metrics or StateChanged does not take the time of Events,
//     nor the reverse.
//
// A callback it abandoned, and an observation or Logger call still in
// progress (counted as abandoned), are the only code of the device that
// may still run when it returns, and what a callback returns changes
// nothing. Should library work overrun the end time, Close returns
// nonetheless and that work ends on its own goroutine.
//
// Close may be called from a Handler method or another callback, and
// from a goroutine one started. It does not wait for the callback it is
// called from: called from a Handler method, a decision or a Store call
// it does not wait for that call to return, and called from an
// observation (StateChanged, Events, Metrics, OnOutput) it does not wait for the
// observations queued behind it on that callback's queue, which are
// dropped and counted. A
// callback that waits for a goroutine of its own that calls Close holds
// it until the bound.
func (d *Device) Close() error {
	start := time.Now()
	appEnd := start.Add(d.cfg.CloseTimeout)
	end := appEnd.Add(closeLibraryTimeout)
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	ars := make([]*ar, 0, len(d.ars))
	for _, a := range d.ars {
		ars = append(ars, a)
	}
	d.mu.Unlock()
	// Called from a callback, Close does not wait for it.
	d.exec.Excuse()
	dones := make([]<-chan struct{}, 0, len(ars))
	for _, a := range ars {
		if done := d.requestAbort(a, pnio.AbortDeactivated, true); done != nil {
			dones = append(dones, done)
		}
	}
	// Within the bound, the ARs are released and their ends reported
	// (those aborted before Close as well), and the callbacks end by
	// themselves; past it, the device no longer waits for any.
	d.mu.Lock()
	for a := range d.tearing {
		ars = append(ars, a)
	}
	d.mu.Unlock()
	inTime := true
	for _, a := range ars {
		if inTime = guard.Until(a.finished, appEnd); !inTime {
			break
		}
	}
	if inTime {
		inTime = guard.Until(d.exec.Quiet(), appEnd)
	}
	if inTime {
		// The queues deliver meanwhile, each on its own goroutine. From
		// an observation nothing more is delivered on its queue before
		// it returns.
		for _, q := range []*guard.Queue[func()]{d.sec, d.obs, d.outs} {
			if !q.Delivering() {
				guard.Until(q.Drained(), appEnd)
			}
		}
	}
	d.exec.Stop()
	// From here the device waits for its own work only, until end. The
	// teardowns release what the ARs hold.
	for _, done := range dones {
		if !guard.Until(done, end) {
			break
		}
	}
	d.cancel()
	if d.rpcSrv != nil {
		// Its workers return once the callbacks they ran are abandoned.
		guard.Until(guard.Ran(func() { _ = d.rpcSrv.Close() }), end)
	}
	if d.rpcCli != nil {
		_ = d.rpcCli.Close()
	}
	d.stopMRP()
	if d.snmpA != nil {
		_ = d.snmpA.Close()
	}
	d.closePorts()
	if d.dcpR != nil {
		// Its goroutine returns once the callback it ran is abandoned.
		guard.Until(guard.Ran(func() { _ = d.dcpR.Close() }), end)
	}
	if d.disp != nil {
		d.disp.Close()
	}
	if d.alarms != nil {
		d.alarms.Close()
	}
	d.mu.Lock()
	d.joined = true
	d.mu.Unlock()
	// The device's goroutines: the teardowns, the alarms whose AlarmAck
	// is outstanding, the PrmEnd and plug sequences, the port watchers.
	guard.Until(guard.Waited(&d.wg), end)
	if d.sched != nil {
		d.sched.Close()
	}
	d.closeLane(end)
	return nil
}

// closeLibraryTimeout is how long Close waits, after CloseTimeout, for
// the device's own components and goroutines to stop and for the Logger
// and the observations to take the entries still queued.
const closeLibraryTimeout = time.Second

// closeLane delivers the observations and log entries queued, waiting
// for them at most closeLibraryTimeout and not past end.
func (d *Device) closeLane(end time.Time) {
	if e := time.Now().Add(closeLibraryTimeout); e.Before(end) {
		end = e
	}
	// Together: a blocked Metrics does not take the time of Events.
	guard.CloseAll(time.Until(end), d.sec, d.obs, d.outs)
	if d.lane != nil {
		d.lane.Close(time.Until(end))
	}
}

// ObjectUUID returns the device's PNIO object UUID.
func (d *Device) ObjectUUID() rpc.UUID { return d.object }

// RPCAddr returns the address of the RPC server's socket.
func (d *Device) RPCAddr() net.Addr { return d.rpcSrv.LocalAddr() }

// StationName returns the current station name.
func (d *Device) StationName() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.name
}

// IP returns the current IP suite.
func (d *Device) IP() dcp.IPSuite {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ip
}

// SetInput sets the input data and provider status of a submodule; the
// next cyclic frame of every AR carries it. data must have the
// submodule's input length.
func (d *Device) SetInput(slot, subslot uint16, data []byte, iops uint8) error {
	d.imgMu.Lock()
	defer d.imgMu.Unlock()
	in, ok := d.inputs[key{slot, subslot}]
	if !ok {
		return fmt.Errorf("device: input %d/%d: %w", slot, subslot, profinet.ErrNotFound)
	}
	if len(data) != len(in.data) {
		return fmt.Errorf("device: input %d/%d: %w: %d octets instead of %d", slot, subslot, profinet.ErrInvalidConfig, len(data), len(in.data))
	}
	copy(in.data, data)
	in.iops = iops
	return nil
}

// Output returns a copy of the output data of a submodule and its provider
// status as the controller last sent them. ok is false for a submodule
// without outputs. Until the first frame the data is zero and the status
// bad.
func (d *Device) Output(slot, subslot uint16) (data []byte, iops uint8, ok bool) {
	d.imgMu.RLock()
	defer d.imgMu.RUnlock()
	out, found := d.outputs[key{slot, subslot}]
	if !found {
		return nil, 0, false
	}
	return append([]byte(nil), out.data...), out.iops, true
}

// ARs returns the application relationships.
func (d *Device) ARs() []ARInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]ARInfo, 0, len(d.ars))
	for _, a := range d.ars {
		out = append(out, a.info())
	}
	return out
}

// station adapts the device to dcp.Station.
type station struct{ d *Device }

func (s station) Identity() dcp.Identity {
	d := s.d
	d.mu.Lock()
	defer d.mu.Unlock()
	id := dcp.Identity{
		NameOfStation: d.name,
		TypeOfStation: d.model.Identity.TypeOfStation,
		VendorID:      d.model.Identity.VendorID,
		DeviceID:      d.model.Identity.DeviceID,
		Role:          dcp.RoleIODevice,
		HasInstance:   true,
		Instance:      max(d.model.Identity.Instance, 1),
		IP:            d.ip,
	}
	if d.cfg.Hello != dcp.HelloOff {
		id.Initiative, id.HasInitiative = dcp.InitiativeHello, true
	}
	if !d.ip.IsZero() {
		id.IPInfo = dcp.IPInfoSet
		if d.ipDHCP {
			id.IPInfo = dcp.IPInfoDHCP
		}
	}
	id.DHCP = cloneDHCP(d.dhcp)
	id.Alias = d.alias()
	return id
}

// RejectSets implements dcp.SetGuard: the device refuses DCP Set
// requests while an AR whose controller set RejectDCPsetRequests exists.
func (s station) RejectSets() bool {
	d := s.d
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, a := range d.ars {
		if a.rejectDCPSet && a.currentState() != ARStateClosed {
			return true
		}
	}
	return false
}

func (d *Device) hasIOAR() bool {
	for _, a := range d.ars {
		if a.typ != pnio.ARTypeIOSAR && a.currentState() != ARStateClosed {
			return true
		}
	}
	return false
}

func (s station) SetName(name string, permanent bool) dcp.BlockError {
	d := s.d
	// A temporary name clears the stored one: the device restarts
	// without a name.
	stored := name
	if !permanent {
		stored = ""
	}
	if err := d.persist(func(p *persisted) { p.Name = &stored }); err != nil {
		return dcp.BlockErrorResource
	}
	d.mu.Lock()
	changed := d.name != name
	d.name = name
	var abort []*ar
	if changed {
		for _, a := range d.ars {
			abort = append(abort, a)
		}
	}
	d.mu.Unlock()
	// A new name invalidates the ARs established under the old one.
	for _, a := range abort {
		d.abort(a, pnio.AbortDCPNameChanged, true)
	}
	d.handler.NameChanged(name, permanent)
	return dcp.BlockErrorNone
}

func (s station) SetIP(ip dcp.IPSuite, permanent bool) dcp.BlockError {
	d := s.d
	d.mu.Lock()
	if d.ip.Addr != ip.Addr && d.hasIOAR() {
		d.mu.Unlock()
		return dcp.BlockErrorSetNotPossible
	}
	d.mu.Unlock()
	stored := ip
	if !permanent {
		stored = dcp.IPSuite{}
	}
	var prev *storedIP
	if err := d.persist(func(p *persisted) { prev = p.IP; p.IP = toStoredIP(stored) }); err != nil {
		return dcp.BlockErrorResource
	}
	if d.cfg.ApplyIP != nil {
		if err := d.cfg.ApplyIP(ip, permanent); err != nil {
			d.log.Warnf("device: apply IP %s: %v", ip, err)
			// A refused Set leaves the stored IP suite as it was.
			if err := d.persist(func(p *persisted) { p.IP = prev }); err != nil {
				d.log.Warnf("device: restore stored IP suite: %v", err)
			}
			return dcp.BlockErrorSetNotPossible
		}
	}
	d.mu.Lock()
	d.ip = ip
	d.ipDHCP = false
	d.mu.Unlock()
	d.handler.IPChanged(ip, permanent)
	return dcp.BlockErrorNone
}

func (s station) Signal() dcp.BlockError {
	s.d.handler.Signal()
	return dcp.BlockErrorNone
}

func (s station) ResetToFactory(mode uint16) dcp.BlockError {
	d := s.d
	code := d.handler.ResetToFactory(mode)
	if code != dcp.BlockErrorNone {
		return code
	}
	// Connects are refused until the reset is done; one still running
	// fails before it adds its AR, so no AR outlives the reset.
	d.mu.Lock()
	d.resetting = true
	var abort []*ar
	for _, a := range d.ars {
		abort = append(abort, a)
	}
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.resetting = false
		d.mu.Unlock()
	}()
	for _, a := range abort {
		d.abort(a, pnio.AbortDCPReset, true)
	}
	m := mode >> 1
	resetApp, resetComm := m == 1 || m >= 3, m >= 2
	if err := d.persist(func(p *persisted) {
		if resetApp {
			p.IM = toStoredIM(IMData{})
		}
		if resetComm {
			empty := ""
			p.Name, p.IP, p.DHCP = &empty, toStoredIP(dcp.IPSuite{}), nil
		}
	}); err != nil {
		return dcp.BlockErrorResource
	}
	if resetComm && d.snmpAdjustable() {
		// The SNMP access a controller set is a communication parameter
		// (p-net resets it with them).
		if err := d.resetSNMP(); err != nil {
			return dcp.BlockErrorResource
		}
	}
	d.mu.Lock()
	if resetApp {
		d.im = IMData{}
		d.model.Each(func(p model.PluggedSubmodule) {
			for _, r := range p.Submodule.Records {
				v := r.Default
				if v == nil {
					v = make([]byte, r.Length)
				}
				d.records[recKey{p.Slot, p.Submodule.Subslot, r.Index}] = append([]byte(nil), v...)
			}
		})
	}
	if resetComm {
		d.name = ""
		d.dhcp = cloneDHCP(d.cfg.DHCP)
	}
	d.mu.Unlock()
	if resetComm {
		if code := s.SetIP(dcp.IPSuite{}, true); code != dcp.BlockErrorNone {
			return code
		}
		d.handler.NameChanged("", true)
	}
	return dcp.BlockErrorNone
}

func (d *Device) lldpInfo(p *port) lldp.LocalInfo {
	d.mu.Lock()
	defer d.mu.Unlock()
	return lldp.LocalInfo{
		StationName: d.name,
		PortName:    p.name(),
		Description: d.model.Identity.TypeOfStation,
		IP:          d.ip.Addr,
		// PDInterfaceAdjust: without NameOfDevice the port ID is the
		// port's name alone.
		Legacy: d.pd.interfaceMode()&pnio.InterfaceModeNameOfDevice == 0,
		MRP:    d.mrpLLDP(p),
	}
}
