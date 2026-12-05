// SPDX-License-Identifier: MIT

package rt

import (
	"bytes"
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/internal/hook"
)

// gatedFill is a Fill that writes its pattern and, while hold is set,
// first waits for release.
type gatedFill struct {
	hold    atomic.Bool
	entered chan struct{}
	release chan struct{}
	pattern []byte
}

func newGatedFill(pattern string) *gatedFill {
	return &gatedFill{entered: make(chan struct{}, 64), release: make(chan struct{}), pattern: hx(pattern)}
}

func (g *gatedFill) fill(c []byte) {
	if g.hold.Load() {
		g.entered <- struct{}{}
		<-g.release
	}
	copy(c, g.pattern)
}

// cdata returns a copy of the first four octets of p's C_SDU.
func cdata(p *Provider) []byte {
	var b []byte
	p.Update(func(c []byte) { b = append(b, c[:4]...) })
	return b
}

// TestFillOverrunKeepsTheLastGood (C1, C5, C6): while Fill blocks, each
// Tick sends the C_SDU as it was, starts no other Fill and counts an
// overrun; the provider runs at most one Fill. Once it returns, what it
// wrote goes out with the next frame.
func TestFillOverrunKeepsTheLastGood(t *testing.T) {
	var c capture
	g := newGatedFill("01020304")
	p := NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: MinDataLength, Dst: macB, Src: macA, CounterStep: 1, Send: c.send, Fill: g.fill})
	t.Cleanup(p.Close)
	ctx := context.Background()
	p.Update(func(d []byte) { copy(d, hx("0a0b0c0d")) })
	tick(t, p, ctx)
	tick(t, p, ctx)
	if _, f := c.last(t); !bytes.Equal(f.Data[:4], hx("01020304")) {
		t.Fatalf("data %x", f.Data[:4])
	}
	g.pattern = hx("05060708")
	g.hold.Store(true)
	p.Tick(ctx)
	<-g.entered
	for range 10 {
		p.Tick(ctx)
	}
	waitUntil(t, "the frames sent", func() bool { s := p.Stats(); return s.Sent+s.SendOverrun == 13 })
	if s := p.Stats(); s.FillOverrun != 10 || s.Running != 1 || s.FillFailed != 0 {
		t.Fatalf("stats %+v", s)
	}
	if _, f := c.last(t); !bytes.Equal(f.Data[:4], hx("01020304")) {
		t.Fatalf("data %x while Fill blocks", f.Data[:4])
	}
	g.hold.Store(false)
	close(g.release)
	settle(t, p)
	tick(t, p, ctx)
	if _, f := c.last(t); !bytes.Equal(f.Data[:4], hx("05060708")) {
		t.Fatalf("data %x after Fill returned", f.Data[:4])
	}
}

// TestFillFailuresChangeNothing (C7, C10): a Fill that panics, ends its
// goroutine or returns after FillTimeout leaves the C_SDU as it was and
// is counted; the next Fill runs.
func TestFillFailuresChangeNothing(t *testing.T) {
	for _, how := range []string{"panic", "Goexit", "late"} {
		t.Run(how, func(t *testing.T) {
			var c capture
			var calls atomic.Int32
			g := newGatedFill("")
			timeout := time.Duration(0)
			if how == "late" {
				timeout = time.Millisecond
			}
			p := NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: MinDataLength, Dst: macB, Src: macA, CounterStep: 1, Send: c.send,
				FillTimeout: timeout,
				Fill: func(d []byte) {
					n := calls.Add(1)
					copy(d, hx("ffffffff"))
					if n > 1 {
						copy(d, hx("01020304"))
						return
					}
					switch how {
					case "panic":
						panic("fill")
					case "Goexit":
						runtime.Goexit()
					default:
						g.hold.Store(true)
						g.fill(d[:0])
					}
				}})
			t.Cleanup(p.Close)
			ctx := context.Background()
			p.Update(func(d []byte) { copy(d, hx("0a0b0c0d")) })
			p.Tick(ctx)
			if how == "late" {
				<-g.entered
				time.Sleep(2 * time.Millisecond) // past FillTimeout
				close(g.release)
			}
			settle(t, p)
			if s := p.Stats(); s.FillFailed != 1 || !bytes.Equal(cdata(p), hx("0a0b0c0d")) {
				t.Fatalf("stats %+v, C_SDU %x", s, cdata(p))
			}
			tick(t, p, ctx)
			tick(t, p, ctx)
			if _, f := c.last(t); !bytes.Equal(f.Data[:4], hx("01020304")) || p.Stats().FillFailed != 1 {
				t.Fatalf("data %x, stats %+v", f.Data[:4], p.Stats())
			}
		})
	}
}

// TestSendOverrunAndFailures (C1, C10): while Send blocks, the frames
// Tick encodes are counted, not queued; a Send that panics or ends its
// goroutine is counted and the next frame is sent.
func TestSendOverrunAndFailures(t *testing.T) {
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	var calls atomic.Int32
	p := NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: MinDataLength, Dst: macB, Src: macA, CounterStep: 1,
		Send: func(context.Context, []byte) error {
			switch calls.Add(1) {
			case 1:
				entered <- struct{}{}
				<-gate
			case 2:
				panic("send")
			case 3:
				runtime.Goexit()
			}
			return nil
		}})
	t.Cleanup(p.Close)
	ctx := context.Background()
	p.Tick(ctx)
	<-entered
	for range 5 {
		p.Tick(ctx)
	}
	if s := p.Stats(); s.SendOverrun != 5 || s.Running != 1 {
		t.Fatalf("stats %+v", s)
	}
	close(gate)
	settle(t, p)
	tick(t, p, ctx) // panics
	tick(t, p, ctx) // ends its goroutine
	tick(t, p, ctx)
	if s := p.Stats(); s.Sent != 2 || s.SendFailed != 2 || s.SendOverrun != 5 {
		t.Fatalf("stats %+v", s)
	}
}

// TestProviderCloseAbandons (C4, C11): Close returns while Fill blocks,
// from Fill too; the Fill is counted as running until it returns, and
// its late result changes nothing; Tick does nothing after Close.
func TestProviderCloseAbandons(t *testing.T) {
	var c capture
	g := newGatedFill("01020304")
	var p *Provider
	closedFromFill := make(chan struct{})
	p = NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: MinDataLength, Dst: macB, Src: macA, CounterStep: 1, Send: c.send,
		Fill: func(d []byte) {
			p.Close()
			close(closedFromFill)
			g.fill(d)
		}})
	g.hold.Store(true)
	p.Update(func(d []byte) { copy(d, hx("0a0b0c0d")) })
	p.Tick(context.Background())
	<-closedFromFill
	<-g.entered
	p.Close()
	if s := p.Stats(); s.Running < 1 {
		t.Fatalf("stats %+v", s)
	}
	p.Tick(context.Background())
	close(g.release)
	waitUntil(t, "the Fill's return", func() bool { return p.Stats().Running == 0 })
	if !bytes.Equal(cdata(p), hx("0a0b0c0d")) {
		t.Fatalf("C_SDU %x after a Fill that returned after Close", cdata(p))
	}
	if s := p.Stats(); s.Sent > 1 {
		t.Fatalf("stats %+v after Close", s)
	}
}

// TestProviderReentrancy (C2, C3): Fill and Send may call the provider's
// methods.
func TestProviderReentrancy(t *testing.T) {
	var p *Provider
	p = NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: MinDataLength, Dst: macB, Src: macA, CounterStep: 1,
		Fill: func(d []byte) {
			p.Update(func(c []byte) { c[0] = 9 })
			p.SetDataStatus(p.DataStatus())
			_ = p.Stats()
			p.Tick(context.Background())
			d[1] = 1
		},
		Send: func(context.Context, []byte) error {
			_ = p.Stats()
			p.SetDestination(macB)
			return nil
		}})
	t.Cleanup(p.Close)
	for range 3 {
		tick(t, p, context.Background())
	}
	if s := p.Stats(); s.Sent == 0 || s.FillFailed != 0 || s.SendFailed != 0 {
		t.Fatalf("stats %+v", s)
	}
}

// TestProviderInline: Fill and Send of the library run on Tick, which
// sends what Fill wrote at once and starts no goroutine.
func TestProviderInline(t *testing.T) {
	var c capture
	var filled, sent atomic.Bool
	p := NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: MinDataLength, Dst: macB, Src: macA, CounterStep: 1,
		Send: func(ctx context.Context, b []byte) error { sent.Store(true); return c.send(ctx, b) },
		Fill: func(d []byte) { copy(d, hx("01020304")); filled.Store(true) }})
	hook.RTProviderInline(p)
	p.Tick(context.Background())
	// Fill and Send ran before Tick returned, and Tick started neither the
	// fill nor the send goroutine (started is set when it does).
	if !filled.Load() || !sent.Load() || p.started {
		t.Fatalf("Fill ran %v, Send ran %v before Tick returned; goroutines started %v", filled.Load(), sent.Load(), p.started)
	}
	if _, f := c.last(t); !bytes.Equal(f.Data[:4], hx("01020304")) {
		t.Fatalf("data %x", f.Data[:4])
	}
	if !bytes.Equal(cdata(p), hx("01020304")) || p.Stats().Sent != 1 {
		t.Fatalf("C_SDU %x, stats %+v", cdata(p), p.Stats())
	}
}
