// SPDX-License-Identifier: MIT

package lldp

import (
	"context"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/vnet"
)

// gatedLocal is a Local that, once armed, blocks until release is closed
// or fails as fail says.
type gatedLocal struct {
	armed   atomic.Bool
	entered chan struct{}
	release chan struct{}
	fail    func()
}

func newGatedLocal() *gatedLocal {
	return &gatedLocal{entered: make(chan struct{}, 64), release: make(chan struct{})}
}

func (g *gatedLocal) local() LocalInfo {
	if g.armed.Load() {
		select {
		case g.entered <- struct{}{}:
		default:
		}
		if g.fail != nil {
			g.fail()
		}
		<-g.release
		return LocalInfo{StationName: "late", PortName: "port-001"}
	}
	return LocalInfo{StationName: "tx", PortName: "port-001"}
}

// TestBlockedLocalDoesNotStopTheAgent: while Local does not return, the
// agent goes on announcing what Local returned before, and Close returns.
func TestBlockedLocalDoesNotStopTheAgent(t *testing.T) {
	n := vnet.New(1)
	defer func() { _ = n.Close() }()
	g := newGatedLocal()
	tx, err := NewAgent(newNode(t, n, 1).mux, AgentOptions{Interval: 20 * time.Millisecond, Local: g.local})
	if err != nil {
		t.Fatal(err)
	}
	// Local is released before the cleanup's Close (cleanups run last
	// first); the test's own Close runs while it blocks.
	t.Cleanup(tx.Close)
	t.Cleanup(func() { close(g.release) })
	rx := newAgent(t, newNode(t, n, 2), AgentOptions{Interval: -1})
	waitFor(t, "a frame", func() bool { return tx.Sent() > 0 })
	g.armed.Store(true)
	<-g.entered
	from := tx.Sent()
	deadline := time.Now().Add(5 * time.Second)
	for tx.Sent() < from+3 {
		if time.Now().After(deadline) {
			t.Fatalf("the agent sent %d frames while Local blocked", tx.Sent()-from)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if nb, ok := rx.Latest(); !ok || nb.Frame.ChassisString() != "tx" {
		t.Fatalf("neighbor %+v %v", nb, ok)
	}
	closed := make(chan struct{})
	go func() { tx.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return while Local blocked")
	}
}

// TestLocalFailureDoesNotReachSendNow: a Local that panics or ends its
// goroutine (runtime.Goexit) does not reach SendNow's caller, which
// announces what Local returned before.
func TestLocalFailureDoesNotReachSendNow(t *testing.T) {
	for how, f := range map[string]func(){"panic": func() { panic("application") }, "Goexit": runtime.Goexit} {
		t.Run(how, func(t *testing.T) {
			n := vnet.New(1)
			defer func() { _ = n.Close() }()
			g := newGatedLocal()
			g.fail = f
			close(g.release)
			tx := newAgent(t, newNode(t, n, 1), AgentOptions{Interval: time.Hour, Local: g.local})
			waitFor(t, "the first frame", func() bool { return tx.Sent() == 1 })
			g.armed.Store(true)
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
				err := tx.SendNow(context.Background())
				returned = true
				res <- fmt.Sprint("returned ", err)
			}()
			select {
			case r := <-res:
				if r != "returned <nil>" {
					t.Fatalf("SendNow %s when Local calls %s", r, how)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("SendNow did not return when Local calls %s", how)
			}
			if tx.Sent() != 2 {
				t.Fatalf("%d frames sent", tx.Sent())
			}
		})
	}
}
