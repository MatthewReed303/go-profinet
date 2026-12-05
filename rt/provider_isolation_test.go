// SPDX-License-Identifier: MIT

package rt

import (
	"bytes"
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"
)

// closeProvider ends the goroutines of p, where it has any.
func closeProvider(p any) {
	if c, ok := p.(interface{ Close() }); ok {
		c.Close()
	}
}

// tickOutcome runs one Tick on a goroutine of its own and reports how it
// ended: "returned", "panicked: …", "ended its goroutine" or, after
// bound, "did not return".
func tickOutcome(p *Provider, bound time.Duration) string {
	res := make(chan string, 1)
	go func() {
		returned := false
		defer func() {
			if r := recover(); r != nil {
				res <- fmt.Sprint("panicked: ", r)
			} else if !returned {
				res <- "ended its goroutine"
			}
		}()
		p.Tick(context.Background())
		returned = true
		res <- "returned"
	}()
	select {
	case r := <-res:
		return r
	case <-time.After(bound):
		return "did not return"
	}
}

// TestTickDoesNotWaitForTheApplication: a Fill or a Send that does not
// return holds no Tick; while Fill blocks, the frames carry the C_SDU as
// the application last set it.
func TestTickDoesNotWaitForTheApplication(t *testing.T) {
	for _, which := range []string{"Fill", "Send"} {
		t.Run(which, func(t *testing.T) {
			gate := make(chan struct{})
			frames := make(chan []byte, 64)
			p := NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: 4, Dst: macB, Src: macA, CounterStep: 1,
				Fill: func([]byte) {
					if which == "Fill" {
						<-gate
					}
				},
				Send: func(_ context.Context, f []byte) error {
					if which == "Send" {
						<-gate
					}
					select {
					case frames <- append([]byte(nil), f...):
					default:
					}
					return nil
				}})
			// Released before the provider closes (cleanups run last first).
			t.Cleanup(func() { closeProvider(p) })
			t.Cleanup(func() { close(gate) })
			p.Update(func(c []byte) { copy(c, hx("0a0b0c0d")) })
			for i := range 5 {
				if r := tickOutcome(p, 2*time.Second); r != "returned" {
					t.Fatalf("Tick %d %s while %s blocks", i+1, r, which)
				}
			}
			if which == "Send" {
				return
			}
			select {
			case f := <-frames:
				if !bytes.Contains(f, hx("0a0b0c0d")) {
					t.Fatalf("frame % x without the C_SDU", f)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("no frame sent while Fill blocks")
			}
		})
	}
}

// TestApplicationFailureDoesNotReachTick: a Fill or a Send that panics
// or ends its goroutine (runtime.Goexit) does not reach Tick's caller,
// and the frames go on.
func TestApplicationFailureDoesNotReachTick(t *testing.T) {
	fail := map[string]func(){
		"panic":  func() { panic("application") },
		"Goexit": runtime.Goexit,
	}
	for _, which := range []string{"Fill", "Send"} {
		for how, f := range fail {
			t.Run(which+" "+how, func(t *testing.T) {
				frames := make(chan []byte, 64)
				p := NewProvider(ProviderConfig{FrameID: 0xC001, DataLength: 4, Dst: macB, Src: macA, CounterStep: 1,
					Fill: func([]byte) {
						if which == "Fill" {
							f()
						}
					},
					Send: func(_ context.Context, b []byte) error {
						if which == "Send" {
							f()
						}
						select {
						case frames <- append([]byte(nil), b...):
						default:
						}
						return nil
					}})
				t.Cleanup(func() { closeProvider(p) })
				p.Update(func(c []byte) { copy(c, hx("0a0b0c0d")) })
				for i := range 3 {
					if r := tickOutcome(p, 2*time.Second); r != "returned" {
						t.Fatalf("Tick %d %s when %s calls %s", i+1, r, which, how)
					}
				}
				if which == "Send" {
					return
				}
				select {
				case b := <-frames:
					if !bytes.Contains(b, hx("0a0b0c0d")) {
						t.Fatalf("frame % x without the C_SDU", b)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("no frame sent when Fill calls %s", how)
				}
			})
		}
	}
}
