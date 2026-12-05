// SPDX-License-Identifier: MIT

package lldp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/internal/guard"
	"github.com/otfabric/go-profinet/internal/logx"
	"github.com/otfabric/go-profinet/l2"
)

// LocalInfo is what an agent announces about its port.
type LocalInfo struct {
	// StationName is the NameOfStation; empty sends the MAC address as
	// the chassis ID.
	StationName string
	// PortName is the port's name, "port-001" for the first port.
	PortName string
	// Description is sent as the system description.
	Description string
	// IP is sent as the management address when valid.
	IP netip.Addr
	// Legacy sends the port ID without the station name (the LLDP mode
	// of GSDML versions before 2.3).
	Legacy bool
	// MRP, when set, is sent as the MRP port status TLV (an MRP ring
	// port).
	MRP *MRPPortStatus
}

// Build returns the LLDPDU an agent with this information sends from mac,
// in the "standard" mode of IEC 61158-6-10: chassis ID the station name,
// port ID "<port>.<station>".
func (l LocalInfo) Build(mac ethernet.MAC, ttl uint16) Frame {
	port := l.PortName
	if port == "" {
		port = "port-001"
	}
	f := Frame{
		TTL:               ttl,
		SystemDescription: l.Description,
		PortStatus:        &PortStatus{},
		ChassisMAC:        &mac,
		MACPHY:            &MACPHY{Autoneg: 0x03, PMDCapability: 0x6C00, MAUType: 16},
		ManagementAddr:    l.IP,
		ManagementIfIndex: 1,
	}
	if l.MRP != nil {
		m := *l.MRP
		f.MRPPortStatus = &m
	}
	if l.StationName == "" {
		f.ChassisSubtype, f.ChassisID = ChassisSubtypeMAC, append([]byte(nil), mac[:]...)
		f.PortSubtype, f.PortID = PortSubtypeLocal, []byte(port)
	} else {
		f.ChassisSubtype, f.ChassisID = ChassisSubtypeLocal, []byte(l.StationName)
		f.PortSubtype = PortSubtypeLocal
		if l.Legacy {
			f.PortID = []byte(port)
		} else {
			f.PortID = []byte(port + "." + l.StationName)
		}
		f.SystemName = l.StationName
	}
	return f
}

// Neighbor is an entry of the neighbor table.
type Neighbor struct {
	// MAC is the source address of the neighbor's frames.
	MAC     ethernet.MAC `json:"mac"`
	Frame   Frame        `json:"frame"`
	Updated time.Time    `json:"updated"`
	Expires time.Time    `json:"expires"`
	// Index numbers the neighbor for as long as the agent knows it: the
	// agent gives each new neighbor the next number from 1 to 2^31-1 (an
	// LLDP-MIB lldpRemIndex) and, when it wraps, skips the numbers of the
	// current neighbors. A neighbor that expires or leaves and comes back
	// gets a new number.
	Index uint32 `json:"index"`
	// Changed is when the neighbor first appeared or its identity last
	// changed: its address, chassis and port IDs, port description,
	// system name or description (the LLDP-MIB's lldpRemTable columns).
	// Frames that only refresh it, or change other TLVs (a measured
	// delay), leave it.
	Changed time.Time `json:"changed"`
}

// Alias returns the PROFINET AliasName of the device connected to this
// neighbor: the neighbor's port ID, followed by "." and its chassis ID
// unless the port ID already carries the station name.
func (n *Neighbor) Alias() string {
	p := n.Frame.PortString()
	if strings.Contains(p, ".") {
		return p
	}
	return p + "." + n.Frame.ChassisString()
}

// AgentOptions configure an [Agent].
type AgentOptions struct {
	// Interval is the transmit interval; zero means 5 s. A negative value
	// makes the agent receive only.
	Interval time.Duration
	// TTLFactor × Interval is the TTL announced; zero means 4.
	TTLFactor int
	// TTL, when positive, is the TTL announced instead of TTLFactor ×
	// Interval, in whole seconds (at least 1, at most 65535). A PROFINET
	// IO device announces 21 s with the 5 s interval (package device).
	TTL time.Duration
	// Local returns the information to announce; nil makes the agent
	// receive only. It is called for every frame on a goroutine of its
	// own, and the agent waits for it at most LocalTimeout. A call that
	// does not return within it, panics or ends its goroutine
	// (runtime.Goexit) is counted (LocalFailed), and the agent announces
	// what the last call that returned in time gave (nothing before the
	// first). While a call the agent stopped waiting for still runs,
	// Local is not called again: the agent announces that information
	// and counts it the same way. Close does not wait for it.
	Local func() LocalInfo
	// LocalTimeout bounds the wait for Local; zero means
	// DefaultLocalTimeout.
	LocalTimeout time.Duration
	// MaxNeighbors bounds the table; zero means 16.
	MaxNeighbors int
	// OnChange is called after the neighbor table changed: a frame
	// arrived (new or refreshed information), a neighbor expired or left
	// (TTL 0), or Clear was called. It runs on a notification goroutine
	// of the agent, one call at a time, which none of the agent's other
	// goroutines waits for: changes made while it runs lead to one more
	// call once it returns (they are coalesced). It is never called with
	// the agent's lock held and may call the agent's methods, Close
	// included. One that panics or ends its goroutine (runtime.Goexit)
	// is counted (Notifications) and the next change is reported.
	OnChange func()
	// Logger receives diagnostics, on a goroutine of the agent through a
	// bounded queue (profinet.Logger). nil logs nothing.
	Logger profinet.Logger
}

// DefaultLocalTimeout is the LocalTimeout of AgentOptions that set none.
const DefaultLocalTimeout = time.Second

// errLocalRunning reports a Local call the agent stopped waiting for that
// still runs.
var errLocalRunning = errors.New("a previous call still runs")

// errAgentClosed is what SendNow returns after Close.
var errAgentClosed = fmt.Errorf("lldp: agent closed: %w", net.ErrClosed)

// Agent sends LLDP frames periodically and keeps the neighbor table.
type Agent struct {
	mux  *l2.Mux
	sub  *l2.Subscription
	opts AgentOptions

	mu        sync.Mutex
	neighbors map[string]*Neighbor
	// lastIndex is the Index of the newest neighbor.
	lastIndex uint32

	malformed atomic.Uint64
	sent      atomic.Uint64
	// silent stops the transmission (SetTransmit).
	silent atomic.Bool

	// lexec runs Local. lmu guards calling (a call runs, waited for or
	// not) and last, what the last call that returned in time gave
	// (have: one did).
	lexec       *guard.Exec
	lmu         sync.Mutex
	calling     bool
	last        LocalInfo
	have        bool
	localFailed atomic.Uint64
	closed      atomic.Bool

	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once
	// notes delivers OnChange (nil without one); lane the log entries
	// when the agent owns it.
	notes *guard.Queue[func()]
	lane  *logx.Lane
}

// NewAgent starts an agent on mux.
func NewAgent(mux *l2.Mux, opts AgentOptions) (*Agent, error) {
	if opts.Interval == 0 {
		opts.Interval = 5 * time.Second
	}
	if opts.TTLFactor <= 0 {
		opts.TTLFactor = 4
	}
	if opts.MaxNeighbors <= 0 {
		opts.MaxNeighbors = 16
	}
	if opts.LocalTimeout <= 0 {
		opts.LocalTimeout = DefaultLocalTimeout
	}
	if err := l2.JoinMulticast(mux.Port(), ethernet.LLDPMulticast); err != nil {
		return nil, err
	}
	sub, err := mux.SubscribeSelector(l2.Selector{EtherTypes: []ethernet.EtherType{ethernet.EtherTypeLLDP}}, 32)
	if err != nil {
		return nil, err
	}
	var lane *logx.Lane
	lane, opts.Logger = logx.Owned(opts.Logger)
	ctx, cancel := context.WithCancel(context.Background())
	a := &Agent{mux: mux, sub: sub, opts: opts, neighbors: map[string]*Neighbor{}, cancel: cancel, lane: lane, lexec: guard.NewExec()}
	if opts.OnChange != nil {
		// One pending call at most: the changes made while OnChange runs
		// are reported by one more call.
		log := opts.Logger
		a.notes = guard.NewFuncQueue(1, func(err error) { log.Warnf("lldp: OnChange: %v", err) })
	}
	a.wg.Add(1)
	go a.recv(ctx)
	if opts.Interval > 0 && opts.Local != nil {
		a.wg.Add(1)
		go a.send(ctx)
	}
	if opts.OnChange != nil {
		a.wg.Add(1)
		go a.expiry(ctx)
	}
	return a, nil
}

// expiryPoll is how often an agent with OnChange looks for expired
// neighbors.
const expiryPoll = 200 * time.Millisecond

// expiry reports neighbors whose information expired without a frame.
func (a *Agent) expiry(ctx context.Context) {
	defer a.wg.Done()
	t := time.NewTicker(expiryPoll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		a.mu.Lock()
		n := a.expireLocked(time.Now())
		a.mu.Unlock()
		if n > 0 {
			a.changed()
		}
	}
}

// changed queues a call of OnChange, unless one is pending already.
func (a *Agent) changed() {
	if f := a.opts.OnChange; f != nil {
		a.notes.Post(f)
	}
}

// Notifications counts the OnChange calls: delivered, coalesced into a
// pending one (Dropped), failed, and abandoned by Close.
func (a *Agent) Notifications() profinet.ObservationStats { return a.notes.Stats() }

// Clear forgets every neighbor, for example when the link went down.
func (a *Agent) Clear() {
	a.mu.Lock()
	clear(a.neighbors)
	a.mu.Unlock()
	a.changed()
}

// SetTransmit starts or stops sending LLDP frames (a port's
// PeerToPeerBoundary); reception goes on. Starting sends a frame at once.
func (a *Agent) SetTransmit(on bool) {
	if a.silent.Swap(!on) && on {
		if err := a.SendNow(context.Background()); err != nil {
			a.opts.Logger.Debugf("lldp: send: %v", err)
		}
	}
}

// Transmitting reports whether the agent sends LLDP frames.
func (a *Agent) Transmitting() bool { return !a.silent.Load() }

// Latest returns the neighbor heard from most recently, and false when
// there is none: on a point-to-point link, the port's peer.
func (a *Agent) Latest() (Neighbor, bool) {
	a.mu.Lock()
	expired := a.expireLocked(time.Now())
	var best Neighbor
	found := false
	for _, n := range a.neighbors {
		if !found || n.Updated.After(best.Updated) {
			best, found = *n, true
		}
	}
	a.mu.Unlock()
	if expired > 0 {
		a.changed()
	}
	return best, found
}

// Close stops the agent's periodic transmission and its reception. It is
// safe to call more than once and from multiple goroutines. It does not
// wait for a Local call still running (counted in LocalCalls until it
// returns). It waits at most one second for an OnChange call in progress
// or pending; past it, the call is abandoned (counted in Notifications),
// so Close may be called from OnChange and from Local.
func (a *Agent) Close() {
	a.once.Do(func() {
		a.closed.Store(true)
		a.lexec.Stop()
		a.cancel()
		a.sub.Close()
		a.wg.Wait()
		end := time.Now().Add(time.Second)
		a.notes.Close(time.Until(end))
		logx.CloseOwned(a.lane, time.Until(end))
	})
}

// Sent returns the number of frames sent.
func (a *Agent) Sent() uint64 { return a.sent.Load() }

// LocalFailed returns the number of frames for which Local gave no
// information: it did not return within LocalTimeout, panicked, ended its
// goroutine or still ran from an earlier frame.
func (a *Agent) LocalFailed() uint64 { return a.localFailed.Load() }

// LocalCalls returns the counts of the Local calls running now, and of
// those the agent stopped waiting for.
func (a *Agent) LocalCalls() profinet.CallbackStats { return a.lexec.Stats() }

// local returns the information to announce: what Local returns within
// LocalTimeout, or else what the last call that did returned.
func (a *Agent) local(ctx context.Context) (LocalInfo, error) {
	if a.closed.Load() {
		return LocalInfo{}, errAgentClosed
	}
	a.lmu.Lock()
	busy := a.calling
	a.calling = true
	a.lmu.Unlock()
	err := errLocalRunning
	if !busy {
		lctx, cancel := context.WithTimeout(ctx, a.opts.LocalTimeout)
		var info LocalInfo
		info, err = guard.Do(a.lexec, lctx.Done(), func() LocalInfo {
			defer func() {
				a.lmu.Lock()
				a.calling = false
				a.lmu.Unlock()
			}()
			return a.opts.Local()
		})
		cancel()
		if err == nil {
			a.lmu.Lock()
			a.last, a.have = info, true
			a.lmu.Unlock()
			return info, nil
		}
		if errors.Is(err, guard.ErrStopped) {
			a.lmu.Lock()
			a.calling = false
			a.lmu.Unlock()
			if ctx.Err() != nil {
				return LocalInfo{}, ctx.Err()
			}
			return LocalInfo{}, errAgentClosed
		}
	}
	a.localFailed.Add(1)
	a.lmu.Lock()
	info, ok := a.last, a.have
	a.lmu.Unlock()
	if !ok {
		return LocalInfo{}, fmt.Errorf("lldp: no local information: %w", err)
	}
	a.opts.Logger.Debugf("lldp: local information: %v; announcing the previous", err)
	return info, nil
}

// Malformed returns the number of frames that could not be decoded.
func (a *Agent) Malformed() uint64 { return a.malformed.Load() }

// SendNow sends one frame at once, for example after the station name
// changed.
func (a *Agent) SendNow(ctx context.Context) error {
	if a.opts.Local == nil || a.silent.Load() {
		return nil
	}
	info, err := a.local(ctx)
	if err != nil {
		return err
	}
	f := info.Build(a.mux.HardwareAddr(), a.ttl())
	h := ethernet.Frame{Dst: ethernet.LLDPMulticast, Src: a.mux.HardwareAddr(), EtherType: ethernet.EtherTypeLLDP}
	b := h.AppendHeader(make([]byte, 0, 256))
	b, err = f.AppendTo(b)
	if err != nil {
		return err
	}
	if err := a.mux.Send(ctx, ethernet.Pad(b, 0)); err != nil {
		return err
	}
	a.sent.Add(1)
	return nil
}

func (a *Agent) send(ctx context.Context) {
	defer a.wg.Done()
	t := time.NewTicker(a.opts.Interval)
	defer t.Stop()
	for {
		if err := a.SendNow(ctx); err != nil && ctx.Err() == nil {
			a.opts.Logger.Debugf("lldp: send: %v", err)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

func (a *Agent) recv(ctx context.Context) {
	defer a.wg.Done()
	for {
		ef, err := a.sub.Recv(ctx)
		if err != nil {
			return
		}
		// A frame of our own address is our own LLDP coming back (a bridge
		// that reflects it, a capture of outgoing frames): it is not a
		// neighbor.
		if ef.Src == a.mux.HardwareAddr() {
			continue
		}
		f, err := Decode(ef.Payload)
		if err != nil {
			a.malformed.Add(1)
			continue
		}
		a.update(ef.Src, f, time.Now())
		a.changed()
	}
}

func (a *Agent) update(src ethernet.MAC, f Frame, now time.Time) {
	k := string(f.ChassisID) + "\x00" + string(f.PortID)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.expireLocked(now)
	if f.TTL == 0 {
		delete(a.neighbors, k)
		return
	}
	n, ok := a.neighbors[k]
	if !ok {
		if len(a.neighbors) >= a.opts.MaxNeighbors {
			return
		}
		n = &Neighbor{Index: a.nextIndexLocked(), Changed: now}
		a.neighbors[k] = n
	} else if !sameInfo(&n.Frame, &f) || n.MAC != src {
		n.Changed = now
	}
	n.MAC, n.Frame, n.Updated = src, f, now
	n.Expires = now.Add(time.Duration(f.TTL) * time.Second)
}

// nextIndexLocked returns the next neighbor index: from 1 to 2^31-1,
// then from 1 again, skipping the indexes of the current neighbors.
func (a *Agent) nextIndexLocked() uint32 {
	for {
		a.lastIndex++
		if a.lastIndex > math.MaxInt32 {
			a.lastIndex = 0
			continue
		}
		used := false
		for _, n := range a.neighbors {
			if n.Index == a.lastIndex {
				used = true
				break
			}
		}
		if !used {
			return a.lastIndex
		}
	}
}

// sameInfo reports whether two frames of a neighbor carry the same
// identity (see Neighbor.Changed).
func sameInfo(a, b *Frame) bool {
	return a.ChassisSubtype == b.ChassisSubtype && bytes.Equal(a.ChassisID, b.ChassisID) &&
		a.PortSubtype == b.PortSubtype && bytes.Equal(a.PortID, b.PortID) &&
		a.PortDescription == b.PortDescription && a.SystemName == b.SystemName && a.SystemDescription == b.SystemDescription
}

// expireLocked removes the expired neighbors and returns their number.
func (a *Agent) expireLocked(now time.Time) int {
	removed := 0
	for k, n := range a.neighbors {
		if now.After(n.Expires) {
			delete(a.neighbors, k)
			removed++
		}
	}
	return removed
}

// Neighbors returns the neighbors whose information has not expired,
// ordered by chassis and port ID.
func (a *Agent) Neighbors() []Neighbor {
	a.mu.Lock()
	expired := a.expireLocked(time.Now())
	out := make([]Neighbor, 0, len(a.neighbors))
	for _, n := range a.neighbors {
		out = append(out, *n)
	}
	a.mu.Unlock()
	if expired > 0 {
		a.changed()
	}
	sort.Slice(out, func(i, j int) bool {
		if c := strings.Compare(string(out[i].Frame.ChassisID), string(out[j].Frame.ChassisID)); c != 0 {
			return c < 0
		}
		return string(out[i].Frame.PortID) < string(out[j].Frame.PortID)
	})
	return out
}

// Alias returns the AliasName derived from the first neighbor, or "" when
// there is none.
func (a *Agent) Alias() string {
	ns := a.Neighbors()
	if len(ns) == 0 {
		return ""
	}
	return ns[0].Alias()
}

// ttl is the TTL of the frames the agent sends.
func (a *Agent) ttl() uint16 {
	if a.opts.TTL > 0 {
		return announcedTTL(a.opts.TTL, 1)
	}
	return announcedTTL(a.opts.Interval, a.opts.TTLFactor)
}

// announcedTTL is the TTL of the frames sent: factor × interval in whole
// seconds, at least 1 and at most 65535. A receive-only agent (negative
// interval) that is asked to SendNow announces 1 s, and a product beyond
// 16 bits saturates instead of wrapping.
func announcedTTL(interval time.Duration, factor int) uint16 {
	secs := int64(interval / time.Second)
	f := int64(factor)
	if secs < 1 || f < 1 {
		return 1
	}
	if f <= math.MaxUint16/secs {
		if ttl := secs * f; ttl >= 1 && ttl <= math.MaxUint16 {
			return uint16(ttl)
		}
	}
	return math.MaxUint16
}
