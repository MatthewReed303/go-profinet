// SPDX-License-Identifier: MIT

package rt

import (
	"context"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-profinet/ethernet"
	"github.com/otfabric/go-profinet/internal/hook"
	"github.com/otfabric/go-profinet/l2"
)

// ProviderConfig configures a [Provider].
type ProviderConfig struct {
	FrameID    uint16
	DataLength uint16
	// Dst is the consumer's MAC address, Src the provider's.
	Dst, Src ethernet.MAC
	// VLAN is the VLAN id of the 802.1Q tag (priority 6); 0 sends
	// priority-tagged frames.
	VLAN uint16
	// CounterStep is SendClockFactor × ReductionRatio: the cycle counter
	// advances by it with every frame.
	CounterStep uint16
	// Send transmits a frame, with the context Tick got; it must not
	// retain the buffer. It runs on a send goroutine of the provider, one
	// call at a time, which Tick never waits for: a frame Tick encodes
	// while the previous Send has not returned is not sent and is counted
	// (ProviderStats.SendOverrun). One that panics or ends its goroutine
	// (runtime.Goexit) is counted (SendFailed) and the next frame is
	// sent.
	Send func(ctx context.Context, frame []byte) error
	// Fill, when set, brings a copy of the C_SDU up to date; what it
	// leaves in the slice becomes the C_SDU (an Update made while it runs
	// is replaced) and goes out with the next Tick. It must not retain the
	// slice. It runs on a fill goroutine of the provider, one call at a
	// time, which Tick never waits for: each Tick starts a call when none
	// runs and otherwise counts an overrun (ProviderStats.FillOverrun),
	// and always sends the C_SDU as the last call that returned in time
	// left it. A call that panics, ends its goroutine (runtime.Goexit) or
	// returns more than FillTimeout after it started changes nothing and
	// is counted (FillFailed).
	Fill func(cSDU []byte)
	// FillTimeout bounds how long after its start a Fill's result is
	// taken; zero means DefaultFillTimeout.
	FillTimeout time.Duration
}

// DefaultFillTimeout is the FillTimeout of a ProviderConfig that sets none.
const DefaultFillTimeout = 100 * time.Millisecond

// ProviderStats are the counters of a [Provider].
type ProviderStats struct {
	// Sent counts the frames Send took without an error, SendErrors the
	// ones it returned an error for.
	Sent, SendErrors uint64
	// SendOverrun counts the frames not sent because the previous Send
	// had not returned; SendFailed the Send calls that panicked or ended
	// their goroutine.
	SendOverrun, SendFailed uint64
	// FillOverrun counts the Ticks at which the previous Fill had not
	// returned (the frame carried the C_SDU as it was); FillFailed the
	// Fill calls that panicked, ended their goroutine or returned after
	// FillTimeout, whose results were discarded.
	FillOverrun, FillFailed uint64
	// Running is the number of Fill and Send calls running now; after
	// Close they are abandoned and end on their own.
	Running int
}

// Provider sends the cyclic frames of one IOCR. The application updates
// the C_SDU with Update; the scheduler calls Tick once per cycle. Tick
// encodes into a preallocated buffer, does not allocate and never calls
// application code: Fill and Send run on goroutines of the provider,
// which Close ends.
type Provider struct {
	cfg ProviderConfig

	// tick serializes Tick; cur is its copy of the C_SDU and frame its
	// buffer (tick held). inline is set (hook.RTProviderInline) when Fill
	// and Send are the library's own, which Tick calls itself; started
	// once Tick started the fill and send goroutines.
	tick    sync.Mutex
	cur     []byte
	inline  bool
	started bool

	// The fill goroutine takes fillBuf when fillReq signals and clears
	// filling when the call ended; the send goroutine likewise takes
	// sendBuf and sendCtx (all guarded by wmu).
	wmu      sync.Mutex
	filling  bool
	fillBuf  []byte
	fillAt   time.Time
	sending  bool
	sendBuf  []byte
	sendCtx  context.Context
	fillReq  chan struct{}
	sendReq  chan struct{}
	done     chan struct{}
	closed   atomic.Bool
	stopOnce sync.Once

	mu      sync.Mutex
	data    []byte
	status  DataStatus
	counter uint16
	frame   []byte

	sent, errs                                       atomic.Uint64
	sendOverrun, sendFailed, fillOverrun, fillFailed atomic.Uint64
	// running counts the Fill and Send calls running.
	running atomic.Int32
}

func init() {
	hook.RTProviderInline = func(provider any) {
		p := provider.(*Provider)
		p.tick.Lock()
		p.inline = true
		p.tick.Unlock()
	}
}

// NewProvider returns a provider with an all-zero C_SDU and
// DefaultDataStatus.
func NewProvider(cfg ProviderConfig) *Provider {
	if cfg.FillTimeout <= 0 {
		cfg.FillTimeout = DefaultFillTimeout
	}
	n := ethernet.HeaderLen + ethernet.VLANTagLen + 2 + int(cfg.DataLength) + TrailerLen + ethernet.MinFrameLen
	return &Provider{
		cfg:     cfg,
		data:    make([]byte, cfg.DataLength),
		cur:     make([]byte, cfg.DataLength),
		status:  DefaultDataStatus,
		frame:   make([]byte, 0, n),
		fillBuf: make([]byte, cfg.DataLength),
		sendBuf: make([]byte, 0, n),
		fillReq: make(chan struct{}, 1),
		sendReq: make(chan struct{}, 1),
		done:    make(chan struct{}),
	}
}

// FrameID returns the FrameID the provider sends.
func (p *Provider) FrameID() uint16 { return p.cfg.FrameID }

// Update calls fn with the C_SDU under the provider's lock; fn may change
// it in place and must not retain it.
func (p *Provider) Update(fn func(cSDU []byte)) {
	p.mu.Lock()
	fn(p.data)
	p.mu.Unlock()
}

// SetDataStatus sets the DataStatus of the frames to come.
func (p *Provider) SetDataStatus(s DataStatus) {
	p.mu.Lock()
	p.status = s
	p.mu.Unlock()
}

// DataStatus returns the DataStatus the provider sends.
func (p *Provider) DataStatus() DataStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

// SetDestination changes the destination MAC address.
func (p *Provider) SetDestination(dst ethernet.MAC) {
	p.mu.Lock()
	p.cfg.Dst = dst
	p.mu.Unlock()
}

// Tick sends one frame: it starts a Fill for the next one and hands this
// one to Send, without waiting for either. After Close it does nothing.
func (p *Provider) Tick(ctx context.Context) {
	p.tick.Lock()
	defer p.tick.Unlock()
	if p.closed.Load() {
		return
	}
	p.mu.Lock()
	p.counter += p.cfg.CounterStep
	copy(p.cur, p.data)
	f := Frame{FrameID: p.cfg.FrameID, Data: p.cur, CycleCounter: p.counter, DataStatus: p.status}
	dst := p.cfg.Dst
	p.mu.Unlock()
	if p.inline {
		// The library's own Fill and Send do not block.
		if p.cfg.Fill != nil {
			p.cfg.Fill(p.cur)
			p.mu.Lock()
			copy(p.data, p.cur)
			p.mu.Unlock()
		}
		p.frame = AppendEthernet(p.frame[:0], dst, p.cfg.Src, p.cfg.VLAN, &f)
		p.count(p.cfg.Send(ctx, p.frame))
		return
	}
	if !p.started {
		p.started = true
		if p.cfg.Fill != nil {
			go p.fillLoop()
		}
		go p.sendLoop()
	}
	p.frame = AppendEthernet(p.frame[:0], dst, p.cfg.Src, p.cfg.VLAN, &f)
	p.wmu.Lock()
	if p.cfg.Fill != nil {
		if p.filling {
			p.fillOverrun.Add(1)
		} else {
			p.filling, p.fillAt = true, time.Now()
			copy(p.fillBuf, p.cur)
			p.fillReq <- struct{}{}
		}
	}
	if p.sending {
		p.sendOverrun.Add(1)
	} else {
		p.sending, p.sendCtx = true, ctx
		p.sendBuf = append(p.sendBuf[:0], p.frame...)
		p.sendReq <- struct{}{}
	}
	p.wmu.Unlock()
}

// count counts the result of a Send.
func (p *Provider) count(err error) {
	if err != nil {
		p.errs.Add(1)
		return
	}
	p.sent.Add(1)
}

// fillLoop runs the Fill calls Tick starts until Close. A call that ends
// the goroutine is counted, and a new goroutine goes on.
func (p *Provider) fillLoop() {
	clean := false
	defer func() {
		if !clean {
			p.fillFailed.Add(1)
			p.wmu.Lock()
			p.filling = false
			p.wmu.Unlock()
			go p.fillLoop()
		}
	}()
	for {
		select {
		case <-p.fillReq:
		case <-p.done:
			clean = true
			return
		}
		ok := p.callFill()
		p.wmu.Lock()
		late := time.Since(p.fillAt) > p.cfg.FillTimeout
		p.wmu.Unlock()
		switch {
		case !ok || late:
			p.fillFailed.Add(1)
		case !p.closed.Load():
			// fillBuf is this goroutine's until filling is cleared: Tick
			// writes it only when no call runs.
			p.mu.Lock()
			copy(p.data, p.fillBuf)
			p.mu.Unlock()
		}
		p.wmu.Lock()
		p.filling = false
		p.wmu.Unlock()
	}
}

// callFill calls Fill; it reports false when Fill panicked.
func (p *Provider) callFill() (ok bool) {
	p.running.Add(1)
	defer func() {
		p.running.Add(-1)
		if recover() != nil {
			ok = false
		}
	}()
	p.cfg.Fill(p.fillBuf)
	return true
}

// sendLoop runs the Send calls Tick starts until Close; a call that ends
// the goroutine is counted, and a new goroutine goes on.
func (p *Provider) sendLoop() {
	clean := false
	defer func() {
		if !clean {
			p.sendFailed.Add(1)
			p.wmu.Lock()
			p.sending, p.sendCtx = false, nil
			p.wmu.Unlock()
			go p.sendLoop()
		}
	}()
	for {
		select {
		case <-p.sendReq:
		case <-p.done:
			clean = true
			return
		}
		p.wmu.Lock()
		ctx := p.sendCtx
		p.wmu.Unlock()
		err, ok := p.callSend(ctx)
		p.wmu.Lock()
		p.sending, p.sendCtx = false, nil
		p.wmu.Unlock()
		if !ok {
			p.sendFailed.Add(1)
			continue
		}
		p.count(err)
	}
}

// callSend calls Send; ok is false when Send panicked.
func (p *Provider) callSend(ctx context.Context) (err error, ok bool) {
	p.running.Add(1)
	defer func() {
		p.running.Add(-1)
		if recover() != nil {
			err, ok = nil, false
		}
	}()
	return p.cfg.Send(ctx, p.sendBuf), true
}

// Close stops the provider: Tick does nothing afterwards, and the fill
// and send goroutines end. It does not wait for a Fill or Send still
// running (Stats().Running): its goroutine ends when it returns, and what
// it returns is discarded. It is safe to call more than once and from
// multiple goroutines, Fill and Send included.
func (p *Provider) Close() {
	p.stopOnce.Do(func() {
		p.closed.Store(true)
		close(p.done)
	})
}

// Stats returns a snapshot of the counters.
func (p *Provider) Stats() ProviderStats {
	return ProviderStats{Sent: p.sent.Load(), SendErrors: p.errs.Load(),
		SendOverrun: p.sendOverrun.Load(), SendFailed: p.sendFailed.Load(),
		FillOverrun: p.fillOverrun.Load(), FillFailed: p.fillFailed.Load(), Running: int(p.running.Load())}
}

// ConsumerConfig configures a [Consumer].
type ConsumerConfig struct {
	FrameID    uint16
	DataLength uint16
	// Src is the provider's MAC address; frames from other addresses are
	// counted and dropped. Zero accepts any source.
	Src ethernet.MAC
	// Watchdog is the data hold time: once the first qualifying frame
	// arrived, the consumer expires when no qualifying frame arrives for
	// this long. A frame qualifies when its DataStatus is valid or backup;
	// a primary frame without DataValid does not ([ConsumerStats.Invalid]).
	Watchdog time.Duration
	// StartupGrace bounds the wait for the first qualifying frame:
	// providers start at different points of the AR establishment (p-net,
	// for one, only after ApplicationReady). Zero waits without bound; the AR's own
	// timeouts then apply.
	StartupGrace time.Duration
}

// ConsumerStats are the counters of a [Consumer].
type ConsumerStats struct {
	// Received counts the qualifying frames taken.
	Received uint64
	// Stale counts frames whose cycle counter did not advance (duplicates
	// and reordered frames).
	Stale uint64
	// Malformed counts frames too short for the C_SDU.
	Malformed uint64
	// WrongSource counts frames from another MAC address.
	WrongSource uint64
	// Invalid counts primary frames without DataValid: they do not
	// count as received and do not reload the data hold time.
	Invalid uint64
	// Expired counts watchdog expiries.
	Expired uint64
	// LastCounter is the cycle counter of the last accepted frame.
	LastCounter uint16
	// Overrun counts the C_SDUs OnUpdate did not get because a newer one
	// arrived before it took them; Failed the OnUpdate calls that
	// panicked or ended their goroutine.
	Overrun, Failed uint64
}

// Consumer receives the cyclic frames of one IOCR, keeps the newest C_SDU
// and watches the data hold time.
type Consumer struct {
	cfg ConsumerConfig

	// hmu serializes Handle: its scratch copy of the C_SDU is handed to
	// onUpdate outside mu.
	hmu     sync.Mutex
	scratch []byte

	mu      sync.Mutex
	data    []byte
	status  DataStatus
	counter uint16
	have    bool
	armed   bool
	lastRx  time.Time
	expired bool
	// inline is the library's own update function (hook.RTInline), run
	// on the receiving goroutine.
	inline func(cSDU []byte, s DataStatus)
	// onUpdate is the application's, run on the consumer's delivery
	// goroutine: box holds the newest C_SDU not yet delivered (boxFull)
	// and its status, delivering is set while a delivery goroutine runs
	// (all guarded by bmu).
	onUpdate   func(cSDU []byte, s DataStatus)
	bmu        sync.Mutex
	box        []byte
	boxStatus  DataStatus
	boxFull    bool
	delivering bool
	// out is the delivery goroutine's copy for onUpdate.
	out []byte

	received, stale, malformed, wrongSrc, expiries atomic.Uint64
	invalid, overrun, failed                       atomic.Uint64
}

func init() {
	hook.RTInline = func(consumer, fn any) {
		c := consumer.(*Consumer)
		f := fn.(func([]byte, DataStatus))
		c.mu.Lock()
		c.inline = f
		c.mu.Unlock()
	}
}

// NewConsumer returns a consumer. Its startup grace starts now; the data
// hold watchdog with the first qualifying frame.
func NewConsumer(cfg ConsumerConfig) *Consumer {
	return &Consumer{cfg: cfg, data: make([]byte, cfg.DataLength), scratch: make([]byte, cfg.DataLength), lastRx: time.Now(),
		box: make([]byte, cfg.DataLength), out: make([]byte, cfg.DataLength)}
}

// FrameID returns the FrameID the consumer receives.
func (c *Consumer) FrameID() uint16 { return c.cfg.FrameID }

// OnUpdate registers a function called with the accepted C_SDUs and their
// DataStatus, one call at a time and in the order of the frames, on a
// delivery goroutine of the consumer that the receiving goroutine (which
// serves every consumer of a Dispatcher) never waits for. When frames
// arrive faster than fn returns, it gets the newest C_SDU and the ones it
// missed are counted (ConsumerStats.Overrun). It is called without the
// consumer's lock, with a copy that is valid until it returns: it may
// call the consumer's other methods, and it must not retain the slice.
// One that panics or ends its goroutine (runtime.Goexit) is counted
// (ConsumerStats.Failed) and the next C_SDU is delivered.
func (c *Consumer) OnUpdate(fn func(cSDU []byte, s DataStatus)) {
	c.mu.Lock()
	c.onUpdate = fn
	c.mu.Unlock()
}

// SetSource changes the expected provider MAC address.
func (c *Consumer) SetSource(src ethernet.MAC) {
	c.mu.Lock()
	c.cfg.Src = src
	c.mu.Unlock()
}

// Handle processes one received frame.
func (c *Consumer) Handle(f *ethernet.Frame, now time.Time) {
	c.hmu.Lock()
	defer c.hmu.Unlock()
	inline, app, st, ok := c.accept(f, now)
	if !ok {
		return
	}
	if inline != nil {
		// Without the lock: the watchdog's Check, which the scheduler
		// calls, never waits for it.
		inline(c.scratch, st)
	}
	if app != nil {
		c.post(app, st)
	}
}

// post hands the scratch C_SDU to the delivery goroutine, starting one
// when none runs; c.hmu held. It never waits for onUpdate.
func (c *Consumer) post(fn func([]byte, DataStatus), st DataStatus) {
	c.bmu.Lock()
	if c.boxFull {
		c.overrun.Add(1)
	}
	copy(c.box, c.scratch)
	c.boxStatus, c.boxFull = st, true
	start := !c.delivering
	c.delivering = true
	c.bmu.Unlock()
	if start {
		go c.deliver(fn)
	}
}

// deliver calls fn with the C_SDUs posted until none is left. A call that
// ends the goroutine (runtime.Goexit) is counted, and a new goroutine
// goes on.
func (c *Consumer) deliver(fn func([]byte, DataStatus)) {
	clean := false
	defer func() {
		if !clean {
			c.failed.Add(1)
			go c.deliver(fn)
		}
	}()
	for {
		c.bmu.Lock()
		if !c.boxFull {
			c.delivering = false
			c.bmu.Unlock()
			clean = true
			return
		}
		copy(c.out, c.box)
		st := c.boxStatus
		c.boxFull = false
		c.bmu.Unlock()
		c.call(fn, st)
	}
}

// call runs fn with the delivery copy; one that panics is counted.
func (c *Consumer) call(fn func([]byte, DataStatus), st DataStatus) {
	defer func() {
		if r := recover(); r != nil {
			c.failed.Add(1)
		}
	}()
	fn(c.out, st)
}

// accept takes the frame under the consumer's lock and, when it is
// accepted, copies the C_SDU into the scratch buffer for the update
// functions; c.hmu held.
func (c *Consumer) accept(f *ethernet.Frame, now time.Time) (inline, app func([]byte, DataStatus), st DataStatus, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.cfg.Src.IsZero() && f.Src != c.cfg.Src {
		c.wrongSrc.Add(1)
		return nil, nil, 0, false
	}
	fr, err := Decode(f.Payload, int(c.cfg.DataLength))
	if err != nil || fr.FrameID != c.cfg.FrameID {
		c.malformed.Add(1)
		return nil, nil, 0, false
	}
	if c.have && !CounterNewer(fr.CycleCounter, c.counter) {
		c.stale.Add(1)
		return nil, nil, 0, false
	}
	// A primary frame without DataValid fails the frame guard: it
	// neither starts nor reloads the data hold time, and its C_SDU,
	// status and cycle counter are not taken. A backup frame qualifies
	// with or without DataValid (PN-AL-Protocol V2.4MU5 draft, Table
	// 247). p-net computes the same reload condition but drops every
	// frame without DataValid first, backup frames included
	// (src/common/pf_cpm_driver_sw.c, ea5e554 and public 67301c5).
	if !fr.DataStatus.Valid() && fr.DataStatus.Primary() {
		c.invalid.Add(1)
		return nil, nil, 0, false
	}
	if fr.DataStatus&IgnoreDataStatus == 0 {
		copy(c.data, fr.Data)
		c.status = fr.DataStatus
	}
	c.counter = fr.CycleCounter
	c.have = true
	c.lastRx = now
	c.expired = false
	c.received.Add(1)
	if c.onUpdate != nil || c.inline != nil {
		copy(c.scratch, c.data)
	}
	return c.inline, c.onUpdate, c.status, true
}

// Check reports whether the watchdog expired at now. It returns true once
// per expiry; a frame that arrives afterwards re-arms it.
func (c *Consumer) Check(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := c.cfg.Watchdog
	if !c.have && !c.armed {
		limit = c.cfg.StartupGrace
	}
	if c.expired || limit <= 0 || now.Sub(c.lastRx) <= limit {
		return false
	}
	c.expired = true
	c.expiries.Add(1)
	return true
}

// Arm ends the startup grace: from now, the data hold time applies even
// when no frame has arrived yet. The device and the controller no longer
// call it (v0.32.0): the data hold time starts with the first frame
// ([Consumer.WaitFirstFrame]).
func (c *Consumer) Arm(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.have && !c.armed {
		c.armed = true
		c.lastRx = now
	}
}

// WaitFirstFrame restarts the startup grace at now, in place of [Consumer.Arm]:
// the data hold time starts with the first frame, and the consumer expires
// if none arrives within StartupGrace of now. The controller calls it at
// the ApplicationReady: a consumer does not check the data hold time
// before its first frame (p-net's CPM, state FRUN). It changes nothing once
// a frame has arrived, the consumer is armed or it expired.
func (c *Consumer) WaitFirstFrame(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.have && !c.armed && !c.expired {
		c.lastRx = now
	}
}

// Read calls fn with the newest C_SDU and DataStatus under the consumer's
// lock. ok is false until the first qualifying frame arrived.
func (c *Consumer) Read(fn func(cSDU []byte, s DataStatus)) (ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn(c.data, c.status)
	return c.have
}

// Stats returns a snapshot of the counters.
func (c *Consumer) Stats() ConsumerStats {
	c.mu.Lock()
	last := c.counter
	c.mu.Unlock()
	return ConsumerStats{
		Received:    c.received.Load(),
		Stale:       c.stale.Load(),
		Malformed:   c.malformed.Load(),
		WrongSource: c.wrongSrc.Load(),
		Invalid:     c.invalid.Load(),
		Expired:     c.expiries.Load(),
		LastCounter: last,
		Overrun:     c.overrun.Load(),
		Failed:      c.failed.Load(),
	}
}

// Dispatcher routes received cyclic frames to consumers by FrameID. It
// owns one subscription of an l2.Mux covering the RT_CLASS_1 and
// RT_CLASS_2 FrameID ranges.
type Dispatcher struct {
	sub *l2.Subscription

	mu        sync.RWMutex
	consumers map[uint16]*Consumer

	unknown atomic.Uint64
	cancel  context.CancelFunc
	done    chan struct{}
	once    sync.Once
}

// NewDispatcher starts dispatching cyclic frames received on mux.
func NewDispatcher(mux *l2.Mux) (*Dispatcher, error) {
	sub, err := mux.SubscribeSelector(l2.Selector{FrameIDs: []l2.FrameIDRange{{First: 0x0100, Last: 0xFBFF}}}, 1024)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &Dispatcher{sub: sub, consumers: map[uint16]*Consumer{}, cancel: cancel, done: make(chan struct{})}
	go d.run(ctx)
	return d, nil
}

// Add routes frames with the consumer's FrameID to it. A consumer already
// registered for the FrameID is replaced.
func (d *Dispatcher) Add(c *Consumer) {
	d.mu.Lock()
	d.consumers[c.cfg.FrameID] = c
	d.mu.Unlock()
}

// Remove stops routing to c.
func (d *Dispatcher) Remove(c *Consumer) {
	d.mu.Lock()
	if d.consumers[c.cfg.FrameID] == c {
		delete(d.consumers, c.cfg.FrameID)
	}
	d.mu.Unlock()
}

// Unknown returns the number of frames with a FrameID no consumer takes.
func (d *Dispatcher) Unknown() uint64 { return d.unknown.Load() }

// Close stops the dispatcher. It is safe to call more than once and from
// multiple goroutines.
func (d *Dispatcher) Close() {
	d.once.Do(func() {
		d.cancel()
		d.sub.Close()
		<-d.done
	})
}

func (d *Dispatcher) run(ctx context.Context) {
	defer close(d.done)
	for {
		f, err := d.sub.Recv(ctx)
		if err != nil {
			return
		}
		if len(f.Payload) < 2 {
			continue
		}
		id := binary.BigEndian.Uint16(f.Payload)
		d.mu.RLock()
		c := d.consumers[id]
		d.mu.RUnlock()
		if c == nil {
			d.unknown.Add(1)
			continue
		}
		c.Handle(&f, time.Now())
	}
}
