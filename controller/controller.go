// SPDX-License-Identifier: MIT

// Package controller implements a PROFINET IO-Controller (conformance
// class A, RT_CLASS_1/2): it finds its devices by station name with DCP,
// optionally assigns their IP address, establishes an application
// relationship with each, parameterizes it, exchanges cyclic IO data,
// acknowledges alarms, reads and writes records and re-establishes the AR
// after a failure.
//
// Each device runs its own lifecycle on its own goroutine; a failure of one
// does not affect the others. Process data is exchanged through
// [Device.SetOutput] and [Device.Input].
package controller

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/alarm"
	"github.com/otfabric/go-profinet/dcp"
	"github.com/otfabric/go-profinet/internal/guard"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/l2"
	"github.com/otfabric/go-profinet/pnio"
	"github.com/otfabric/go-profinet/rpc"
	"github.com/otfabric/go-profinet/rt"
)

// ListenPacketFunc opens a UDP socket; net.ListenConfig.ListenPacket and
// netstack.Stack.ListenPacket have this signature.
type ListenPacketFunc func(ctx context.Context, network, address string) (net.PacketConn, error)

// Config configures a [Controller].
type Config struct {
	// Mux is the Layer 2 port; required.
	Mux *l2.Mux
	// ListenPacket opens the RPC sockets. nil uses the operating system's
	// UDP stack.
	ListenPacket ListenPacketFunc
	// RPCPort is the port of the controller's RPC server, which receives
	// the devices' ApplicationReady. Devices send it to 34964, the
	// default.
	RPCPort int
	// StationName is the controller's name in the AR (CMInitiatorStation
	// Name). Empty means "go-profinet-controller".
	StationName string
	// VendorID, DeviceID and Instance form the controller's object UUID.
	VendorID, DeviceID, Instance uint16
	// DCP configures the DCP requester.
	DCP dcp.ClientOptions
	// IgnoreHello stops the controller from using DCP Hello requests. By
	// default a Hello that names a configured device which is not
	// connected starts its connection at once, with the MAC and IP
	// address from the Hello and without an Identify.
	IgnoreHello bool
	// Logger receives diagnostics, on a goroutine of the component
	// through a bounded queue (profinet.Logger). nil logs nothing.
	Logger profinet.Logger
	// Metrics receives the state changes, connects, aborts, record
	// accesses, alarms and retries of every device, on the controller's
	// observation goroutine (see profinet.Metrics). nil collects nothing.
	// A request an allow-list refused is not a record access: it is
	// reported to Allowed.Refused only.
	Metrics profinet.Metrics
	// Allowed restricts what the controller sends: the Connect, record
	// reads and writes and Controls of its devices, CheckTopology and
	// OpenSupervisor, and, through OpDCPSet and DCPBlocks, the DCP Sets
	// of Controller.DCP (see [Allowlist]). nil restricts nothing. New
	// keeps a copy. Set it or DCP.Allowed, not both.
	Allowed *Allowlist
	// CloseTimeout bounds how long Device.Close and Close wait for
	// application code: the OnState and OnAlarm calls still queued for a
	// device and its OnInput call. Close then stops waiting for them: the call in progress is
	// abandoned, the rest dropped, both counted in Device.Stats, and the
	// device makes no further call to them. Device.Close and Close
	// return within CloseTimeout plus one second. Zero means 5 s.
	CloseTimeout time.Duration
}

// Controller is a PROFINET IO-Controller. It is safe for concurrent use.
type Controller struct {
	cfg Config
	// firstOutputDelay is hook.ControllerFirstOutputDelay's delay (a
	// time.Duration): 0, outputs start with the AR.
	firstOutputDelay atomic.Int64
	log              profinet.Logger
	// lane delivers the log entries to Config.Logger; nil without one.
	lane *logx.Lane
	met  profinet.Metrics
	// obs delivers Metrics on a goroutine of its own; nil without
	// Metrics.
	obs *guard.Queue[func()]
	// sec delivers Allowed.Refused on another goroutine, so that Metrics
	// neither fills nor holds it up; nil without Refused.
	sec    *guard.Queue[func()]
	allow  *allow
	object rpc.UUID
	// rpcPort is cfg.RPCPort, validated by New.
	rpcPort uint16

	mux    *l2.Mux
	dcp    *dcp.Client
	alarms *alarm.Manager
	disp   *rt.Dispatcher
	sched  *rt.Scheduler
	rpcSrv *rpc.Server
	rpcCli *rpc.Client

	mu      sync.Mutex
	devices map[string]*Device
	byAR    map[rpc.UUID]*Device
	nextIn  map[pnio.RTClass]uint16
	closed  bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// afterConnect, when a test set it before AddDevice, runs on a
	// device's lifecycle goroutine once a Connect response was accepted,
	// before the alarm endpoints and the cyclic machinery of the AR
	// start.
	afterConnect func()
}

// maxNameLen is the longest NameOfStation (and MRP domain name): 240
// octets, as dcp.ValidateStationName enforces for station names.
const maxNameLen = 240

// New starts a controller.
func New(cfg Config) (*Controller, error) {
	if cfg.Mux == nil {
		return nil, fmt.Errorf("controller: %w: Mux is required", profinet.ErrInvalidConfig)
	}
	if cfg.RPCPort == 0 {
		cfg.RPCPort = rpc.Port
	}
	if cfg.RPCPort < 0 || cfg.RPCPort > math.MaxUint16 {
		return nil, fmt.Errorf("controller: %w: RPCPort %d out of range", profinet.ErrInvalidConfig, cfg.RPCPort)
	}
	rpcPort := uint16(cfg.RPCPort)
	if cfg.StationName == "" {
		cfg.StationName = "go-profinet-controller"
	}
	if len(cfg.StationName) > maxNameLen {
		return nil, fmt.Errorf("controller: %w: StationName of %d octets (at most %d)", profinet.ErrInvalidConfig, len(cfg.StationName), maxNameLen)
	}
	if cfg.ListenPacket == nil {
		lc := &net.ListenConfig{}
		cfg.ListenPacket = lc.ListenPacket
	}
	if cfg.Instance == 0 {
		cfg.Instance = 1
	}
	if cfg.CloseTimeout <= 0 {
		cfg.CloseTimeout = 5 * time.Second
	}
	if cfg.VendorID == 0 && cfg.DeviceID == 0 {
		// The vendor ID range PI reserves for testing and development.
		cfg.VendorID, cfg.DeviceID = 0xF000, 0x0001
	}
	// The controller's goroutines never wait for a Logger: the entries
	// reach Logger and DCP.Logger through a lane, on a goroutine of its
	// own.
	var lane *logx.Lane
	laned := func(l profinet.Logger) profinet.Logger {
		if l == nil || l == profinet.NopLogger() {
			return profinet.NopLogger()
		}
		if lane == nil {
			lane = logx.NewLane()
		}
		return lane.Logger(l)
	}
	log := laned(cfg.Logger)
	if cfg.DCP.Logger == nil {
		cfg.DCP.Logger = log
	} else {
		cfg.DCP.Logger = laned(cfg.DCP.Logger)
	}
	allowed, err := newAllow(cfg.Allowed, log)
	if err != nil {
		closeLane(lane)
		return nil, err
	}
	if cfg.Allowed != nil {
		if cfg.DCP.Allowed != nil {
			closeLane(lane)
			return nil, fmt.Errorf("controller: %w: both Allowed and DCP.Allowed are set", profinet.ErrInvalidConfig)
		}
		cfg.DCP.Allowed = cfg.Allowed.dcpAllowlist()
	}
	// Metrics and the allow-list's refusals reach the application on
	// goroutines of their own, through bounded queues: no goroutine of
	// the controller waits for them. The refusals, security events, have
	// their own queue, which Metrics cannot fill or block (OBS-R03).
	var obs, sec *guard.Queue[func()]
	if cfg.Metrics != nil {
		obs = guard.NewFuncQueue(0, func(err error) { log.Warnf("controller: observation: %v", err) })
	}
	if allowed != nil && allowed.refused != nil {
		sec = guard.NewFuncQueue(0, func(err error) { log.Warnf("controller: Allowlist.Refused: %v", err) })
	}
	allowed.observe(sec)
	var met profinet.Metrics = profinet.NopMetrics{}
	if cfg.Metrics != nil {
		met = guard.ObserveMetrics(cfg.Metrics, obs)
	}
	ctx, cancel := context.WithCancel(ownContext(context.Background()))
	c := &Controller{
		cfg:     cfg,
		rpcPort: rpcPort,
		log:     log,
		lane:    lane,
		met:     met,
		obs:     obs,
		sec:     sec,
		allow:   allowed,
		object:  pnio.ObjectUUID(cfg.Instance, cfg.DeviceID, cfg.VendorID),
		mux:     cfg.Mux,
		devices: map[string]*Device{},
		byAR:    map[rpc.UUID]*Device{},
		nextIn:  map[pnio.RTClass]uint16{},
		ctx:     ctx,
		cancel:  cancel,
	}
	if err := c.start(); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func (c *Controller) start() error {
	var err error
	c.sched = rt.NewScheduler()
	if c.dcp, err = dcp.NewClient(c.mux, c.cfg.DCP); err != nil {
		return err
	}
	if c.alarms, err = alarm.NewManager(c.mux); err != nil {
		return err
	}
	if c.disp, err = rt.NewDispatcher(c.mux); err != nil {
		return err
	}
	srv, err := c.cfg.ListenPacket(c.ctx, "udp4", ":"+strconv.Itoa(c.cfg.RPCPort))
	if err != nil {
		return fmt.Errorf("controller: RPC server socket: %w", err)
	}
	c.rpcSrv = rpc.NewServer(srv, true, rpc.ServerOptions{Logger: c.log})
	c.rpcSrv.Register(pnio.ControllerInterface, pnio.InterfaceVersion, rpc.HandlerFunc(c.serveRPC))
	cli, err := c.cfg.ListenPacket(c.ctx, "udp4", ":0")
	if err != nil {
		return fmt.Errorf("controller: RPC client socket: %w", err)
	}
	c.rpcCli = rpc.NewClient(cli, true, rpc.ClientOptions{Logger: c.log, Activities: 16, Retransmit: 500 * time.Millisecond})
	if !c.cfg.IgnoreHello {
		hellos := c.dcp.Hellos(c.ctx, 64)
		c.wg.Go(func() {
			for id := range hellos {
				c.hello(id)
			}
		})
	}
	return nil
}

// hello passes a DCP Hello to the device it names.
func (c *Controller) hello(id dcp.Identity) {
	c.mu.Lock()
	var d *Device
	for _, x := range c.devices {
		if x.cfg.StationName == id.NameOfStation {
			d = x
			break
		}
	}
	c.mu.Unlock()
	if d == nil {
		c.log.Debugf("controller: Hello from %s (%q): not configured", id.MAC, id.NameOfStation)
		return
	}
	d.offerHello(id)
}

// DCP returns the controller's DCP requester, for discovery and explicit
// configuration of devices.
func (c *Controller) DCP() *dcp.Client { return c.dcp }

// RPC returns the controller's RPC client.
func (c *Controller) RPC() *rpc.Client { return c.rpcCli }

// ObjectUUID returns the controller's PNIO object UUID.
func (c *Controller) ObjectUUID() rpc.UUID { return c.object }

// Devices returns the devices added to the controller.
func (c *Controller) Devices() []*Device {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Device, 0, len(c.devices))
	for _, d := range c.devices {
		out = append(out, d)
	}
	return out
}

// Device returns the device with a station name.
func (c *Controller) Device(name string) (*Device, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.devices[name]
	return d, ok
}

// Callbacks counts the application callbacks the controller runs, and
// those it stopped waiting for. Observations counts the Metrics calls,
// SecurityEvents the Allowed.Refused calls made on the controller's own
// goroutines, each through a queue of its own; the OnState and OnAlarm
// calls of each device are counted in its Stats.
func (c *Controller) Callbacks() profinet.CallbackStats {
	return profinet.CallbackStats{Observations: c.obs.Stats(), SecurityEvents: c.sec.Stats(), Log: logx.StatsOf(c.lane)}
}

// Close releases every AR and stops the controller. It is safe to call
// more than once and from multiple goroutines; a call made while another
// is in progress returns at once, before that one has finished.
//
// Close returns within Config.CloseTimeout plus one second,
// every wait derived from that one end time. It
// closes the devices at once, each as Device.Close does, within the same
// end time: it waits for application code at most CloseTimeout. Then it
// stops the controller's own components, whose work is the library's and
// bounded by its own timeouts, and Metrics, Allowed.Refused and the
// Logger take the observations, refusals and log entries still queued
// until the end time; the Metrics and the refusals are closed together,
// so that one blocked does not take the other's time. It may
// be called from OnState, OnAlarm or OnInput.
func (c *Controller) Close() error {
	start := time.Now()
	appEnd := start.Add(c.cfg.CloseTimeout)
	end := appEnd.Add(closeLibraryTimeout)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	devs := make([]*Device, 0, len(c.devices))
	for _, d := range c.devices {
		devs = append(devs, d)
	}
	c.mu.Unlock()
	var wg sync.WaitGroup
	var self *Device
	for _, d := range devs {
		if d.notes.Delivering() || d.ins.Delivering() {
			// Called from its OnState, OnAlarm or OnInput: closed on this
			// goroutine, so that it does not wait for itself.
			self = d
			continue
		}
		wg.Go(func() { d.closeBy(appEnd, end) })
	}
	if self != nil {
		self.closeBy(appEnd, end)
	}
	wg.Wait() // each within end
	c.cancel()
	// The device lifecycles (stopped above) and the Hello reader, which
	// ends with c.ctx.
	guard.Until(guard.Waited(&c.wg), end)
	if c.rpcSrv != nil {
		// Its handler answers ApplicationReady and calls no application
		// code.
		guard.Until(guard.Ran(func() { _ = c.rpcSrv.Close() }), end)
	}
	if c.rpcCli != nil {
		_ = c.rpcCli.Close()
	}
	if c.disp != nil {
		c.disp.Close()
	}
	if c.alarms != nil {
		c.alarms.Close()
	}
	if c.dcp != nil {
		_ = c.dcp.Close()
	}
	if c.sched != nil {
		c.sched.Close()
	}
	// The observations and log entries still queued: at most the
	// library's second, and not past end.
	if e := time.Now().Add(closeLibraryTimeout); e.Before(end) {
		end = e
	}
	// Together: a blocked Metrics does not take the time of Refused.
	guard.CloseAll(time.Until(end), c.sec, c.obs)
	if c.lane != nil {
		c.lane.Close(time.Until(end))
	}
	return nil
}

// closeLibraryTimeout is how long Close waits, after CloseTimeout, for
// the controller's own components and goroutines to stop and for
// Metrics, Allowed.Refused and the Logger to take the entries still
// queued.
const closeLibraryTimeout = time.Second

// allocInputFrameID returns a FrameID for the input CR of a new AR.
func (c *Controller) allocInputFrameID(cls pnio.RTClass) uint16 {
	lo, hi, _ := pnio.FrameIDRange(cls)
	c.mu.Lock()
	defer c.mu.Unlock()
	used := map[uint16]bool{}
	for _, d := range c.devices {
		if id := d.inputFrameID(); id != 0 {
			used[id] = true
		}
	}
	next := c.nextIn[cls]
	if next < lo || next > hi {
		next = lo
	}
	id := next
	for range int(hi-lo) + 1 {
		if !used[id] {
			c.nextIn[cls] = id + 1
			return id
		}
		if id == hi {
			id = lo
		} else {
			id++
		}
	}
	return lo
}

func (c *Controller) registerAR(u rpc.UUID, d *Device) {
	c.mu.Lock()
	c.byAR[u] = d
	c.mu.Unlock()
}

func (c *Controller) unregisterAR(u rpc.UUID) {
	c.mu.Lock()
	delete(c.byAR, u)
	c.mu.Unlock()
}

// serveRPC serves the controller interface: the devices' ApplicationReady.
func (c *Controller) serveRPC(_ context.Context, req *rpc.Request) ([]byte, error) {
	o := req.Order()
	argsMax, blocks, err := pnio.DecodeNDRRequest(req.Body, o)
	fail := func(st pnio.Status) ([]byte, error) {
		return pnio.AppendNDRResponse(nil, o, st, argsMax, nil), nil
	}
	if err != nil {
		return fail(pnio.ServiceStatus(pnio.CodeControl, pnio.Code1CMRPC, pnio.CMRPCArgsLength))
	}
	if pnio.OpNum(req.Header.OpNum) != pnio.OpControl {
		return nil, &rpc.Fault{Reject: true, Status: rpc.StatusOpRangeError}
	}
	blk, _, err := pnio.ReadBlock(blocks)
	if err != nil {
		return fail(pnio.ServiceStatus(pnio.CodeControl, pnio.Code1CMRPC, pnio.CMRPCArgsLength))
	}
	cb, err := pnio.DecodeControlBlock(blk)
	if err != nil {
		if se, ok := errors.AsType[*pnio.StatusError](err); ok {
			return fail(se.Status)
		}
		return fail(pnio.ServiceStatus(pnio.CodeControl, pnio.Code1AppReady, 1))
	}
	if cb.Type != pnio.BlockAppReadyReq && cb.Type != pnio.BlockAppReadyPlugReq || cb.Command&pnio.CmdApplicationReady == 0 {
		return fail(pnio.ServiceStatus(pnio.CodeControl, pnio.Code1AppReady, 8))
	}
	c.mu.Lock()
	d := c.byAR[cb.ARUUID]
	c.mu.Unlock()
	if d == nil || !d.applicationReady(cb) {
		return fail(pnio.ServiceStatus(pnio.CodeControl, pnio.Code1CMRPC, pnio.CMRPCARUUIDUnknown))
	}
	resp := cb.Response()
	return pnio.AppendNDRResponse(nil, o, pnio.Status{}, argsMax, resp.Append(nil)), nil
}

// laneCloseTimeout is how long Close waits for the Logger to take the
// entries still queued.
const laneCloseTimeout = time.Second

// closeLane delivers the log entries queued, waiting for the Logger at
// most laneCloseTimeout.
func closeLane(l *logx.Lane) {
	if l != nil {
		l.Close(laneCloseTimeout)
	}
}
