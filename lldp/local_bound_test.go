// SPDX-License-Identifier: MIT

package lldp

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-profinet/vnet"
)

// TestLocalTimeoutAnnouncesTheLastGood (C1, C5, C7): a Local that does
// not return within LocalTimeout is counted and the agent announces what
// the call before returned; while it runs, Local is not called again;
// what it returns late is not announced.
func TestLocalTimeoutAnnouncesTheLastGood(t *testing.T) {
	n := vnet.New(1)
	defer func() { _ = n.Close() }()
	g := newGatedLocal()
	tx := newAgent(t, newNode(t, n, 1), AgentOptions{Interval: time.Hour, LocalTimeout: 10 * time.Millisecond, Local: g.local})
	t.Cleanup(func() { close(g.release) })
	rx := newAgent(t, newNode(t, n, 2), AgentOptions{Interval: -1})
	waitFor(t, "the first frame", func() bool { return tx.Sent() == 1 })
	g.armed.Store(true)
	ctx := context.Background()
	if err := tx.SendNow(ctx); err != nil {
		t.Fatal(err)
	}
	<-g.entered
	if err := tx.SendNow(ctx); err != nil {
		t.Fatal(err)
	}
	if c := tx.LocalCalls(); tx.LocalFailed() != 2 || c.Running != 1 || tx.Sent() != 3 || len(g.entered) != 0 {
		t.Fatalf("failed %d, calls %+v, sent %d", tx.LocalFailed(), c, tx.Sent())
	}
	waitFor(t, "the neighbor", func() bool { nb, ok := rx.Latest(); return ok && nb.Frame.ChassisString() == "tx" })
}

// TestLocalWithoutLastGood: before a Local call returned in time there is
// nothing to announce: SendNow fails and no frame is sent.
func TestLocalWithoutLastGood(t *testing.T) {
	n := vnet.New(1)
	defer func() { _ = n.Close() }()
	g := newGatedLocal()
	g.armed.Store(true)
	tx := newAgent(t, newNode(t, n, 1), AgentOptions{Interval: -1, LocalTimeout: 5 * time.Millisecond, Local: g.local})
	t.Cleanup(func() { close(g.release) })
	if err := tx.SendNow(context.Background()); err == nil || tx.Sent() != 0 || tx.LocalFailed() != 1 {
		t.Fatalf("SendNow: %v, sent %d, failed %d", err, tx.Sent(), tx.LocalFailed())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tx.SendNow(ctx); err == nil {
		t.Fatal("SendNow with a done context")
	}
}

// TestCloseAbandonsLocal (C4, C11): Close returns while Local blocks, and
// from Local; the call is counted as abandoned until it returns; SendNow
// after Close fails without calling Local.
func TestCloseAbandonsLocal(t *testing.T) {
	n := vnet.New(1)
	defer func() { _ = n.Close() }()
	g := newGatedLocal()
	tx := newAgent(t, newNode(t, n, 1), AgentOptions{Interval: time.Hour, Local: g.local})
	waitFor(t, "the first frame", func() bool { return tx.Sent() == 1 })
	g.armed.Store(true)
	done := make(chan error, 1)
	go func() { done <- tx.SendNow(context.Background()) }()
	<-g.entered
	tx.Close()
	if err := <-done; err != nil {
		t.Fatalf("SendNow: %v", err)
	}
	if c := tx.LocalCalls(); c.Running != 1 || c.Abandoned != 1 || c.AbandonedTotal != 1 {
		t.Fatalf("calls %+v", c)
	}
	if err := tx.SendNow(context.Background()); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("SendNow after Close: %v", err)
	}
	close(g.release)
	waitFor(t, "the Local call's return", func() bool { return tx.LocalCalls().Running == 0 })

	// Close from Local.
	agent := make(chan *Agent, 1)
	closed := make(chan struct{})
	agent <- newAgent(t, newNode(t, n, 3), AgentOptions{Interval: time.Hour, Local: func() LocalInfo {
		(<-agent).Close()
		close(closed)
		return LocalInfo{StationName: "c"}
	}})
	<-closed
}

// TestCloseDuringLocalStart: a SendNow that passed the closed check
// while Close stops the Local runner gets the closed error, does not call
// Local and leaves no call marked as running.
func TestCloseDuringLocalStart(t *testing.T) {
	n := vnet.New(1)
	defer func() { _ = n.Close() }()
	var calls atomic.Int32
	tx := newAgent(t, newNode(t, n, 1), AgentOptions{Interval: time.Hour, Local: func() LocalInfo {
		calls.Add(1)
		return LocalInfo{StationName: "a"}
	}})
	waitFor(t, "the first frame", func() bool { return tx.Sent() == 1 })
	// The runner stops between SendNow's closed check and its call.
	tx.lexec.Stop()
	for range 2 {
		if err := tx.SendNow(context.Background()); !errors.Is(err, net.ErrClosed) {
			t.Fatalf("SendNow: %v", err)
		}
	}
	if c := calls.Load(); c != 1 {
		t.Fatalf("%d Local calls, want 1", c)
	}
	if tx.Sent() != 1 || tx.LocalFailed() != 0 {
		t.Fatalf("sent %d, failed %d", tx.Sent(), tx.LocalFailed())
	}
}
