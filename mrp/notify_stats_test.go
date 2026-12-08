// SPDX-License-Identifier: MIT

package mrp

import (
	"sync"
	"testing"
	"time"
)

// TestNotificationsCoalesceAndAbandon: the changes made while OnChange
// blocks are coalesced (counted as dropped), none is delivered meanwhile,
// and an OnChange that Close stops waiting for is counted as abandoned.
func TestNotificationsCoalesceAndAbandon(t *testing.T) {
	p := quiet
	p.TestInterval = 10 * time.Millisecond
	gate, entered := make(chan struct{}), make(chan struct{})
	defer close(gate)
	var once sync.Once
	block := func() { once.Do(func() { close(entered) }); <-gate }
	r := newRig(t, RoleManager, p, [2]bool{true, true})
	r.onChange.Store(&block)
	// The ring closes: OnChange blocks, on that change or on one of the
	// entity's start that was still queued.
	test := r.nextTest(0)
	r.put(1, MACTest, Frame{Test: test.Test})
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("OnChange not called")
	}
	r.wait("the ring to close", func(s Status) bool { return !s.RingOpen })
	r.wait("the ring to open", func(s Status) bool { return s.RingOpen && s.Transitions == 1 })
	// Two changes made while OnChange blocks: the ring closes and opens
	// again. One call can wait; at least one of them is coalesced.
	before := r.ent.Notifications()
	// The entity ignores a test it sent before the ring opened: only one
	// sent after that closes the ring.
	for test = r.nextTest(0); test.Test.Transition != 1; test = r.nextTest(0) {
	}
	r.put(1, MACTest, Frame{Test: test.Test})
	r.wait("the ring to close again", func(s Status) bool { return !s.RingOpen })
	r.wait("the ring to open again", func(s Status) bool { return s.RingOpen && s.Transitions == 2 })
	deadline := time.Now().Add(10 * time.Second)
	for r.ent.Notifications().Dropped == before.Dropped {
		if time.Now().After(deadline) {
			t.Fatalf("notifications %+v, before the changes %+v: the changes made while OnChange blocked were not coalesced", r.ent.Notifications(), before)
		}
		time.Sleep(time.Millisecond)
	}
	if n := r.ent.Notifications(); n.Delivered != before.Delivered {
		t.Fatalf("notifications %+v, before the changes %+v: delivered while OnChange blocked", n, before)
	}
	done := make(chan struct{})
	go func() { _ = r.ent.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Close waits for OnChange")
	}
	if n := r.ent.Notifications(); n.Abandoned != 1 {
		t.Fatalf("notifications %+v", n)
	}
}

// TestNotificationFailuresCounted: an OnChange that panics is counted.
func TestNotificationFailuresCounted(t *testing.T) {
	r := newRig(t, RoleClient, quiet, [2]bool{true, false})
	fail := func() { panic("application") }
	r.onChange.Store(&fail)
	r.wait("the first port", func(s Status) bool { return s.State == StateDEIdle })
	// The change to DE_IDLE may have been reported before fail was set
	// (newRig starts the entity): the second port's link-up is a change
	// that is reported after it.
	r.ports[1].SetLinkUp(true)
	r.wait("the second port", func(s Status) bool { return s.State == StatePT })
	eventually(t, 10*time.Second, "the failure counted", func() bool { return r.ent.Notifications().Failed >= 1 })
}
