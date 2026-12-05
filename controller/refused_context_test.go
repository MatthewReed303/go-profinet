// SPDX-License-Identifier: MIT

package controller

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-profinet"
)

// TestRefusedBoundedByTheCallersContext: the application's own call waits
// for its Refused only as long as its context lets it, and then returns
// the refusal.
func TestRefusedBoundedByTheCallersContext(t *testing.T) {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	cd := runningAllowed(t, &Allowlist{
		Operations: []Operation{OpConnect, OpRead, OpWrite, OpPrmEnd},
		Refused:    func(Refusal) { <-gate },
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- cd.Reparameterize(ctx, nil) }()
	select {
	case err := <-done:
		if !errors.Is(err, profinet.ErrNotAllowed) {
			t.Fatalf("Reparameterize: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reparameterize waited for a blocked Refused past its context")
	}
}

// TestRefusedReentrantThroughTheApplicationsLock: a Refused that calls
// Reparameterize under a lock of the application which the nested
// refusal's Refused also takes (here a sync.Once) completes once the
// nested call's context ends.
func TestRefusedReentrantThroughTheApplicationsLock(t *testing.T) {
	var cd *Device
	ready := make(chan struct{})
	inner := make(chan error, 1)
	var once sync.Once
	cd = runningAllowed(t, &Allowlist{
		Operations: []Operation{OpConnect, OpRead, OpWrite, OpPrmEnd},
		Refused: func(Refusal) {
			<-ready
			once.Do(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
				defer cancel()
				inner <- cd.Reparameterize(ctx, nil)
			})
		},
	})
	close(ready)
	outer := make(chan error, 1)
	go func() {
		outer <- cd.Reparameterize(context.Background(), []Parameter{{Slot: 2, Subslot: 1, Index: 0x10, Data: []byte{0, 5}}})
	}()
	select {
	case err := <-outer:
		if !errors.Is(err, profinet.ErrNotAllowed) {
			t.Fatalf("outer Reparameterize: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reparameterize whose Refused calls Reparameterize did not return")
	}
	if err := <-inner; !errors.Is(err, profinet.ErrNotAllowed) {
		t.Fatalf("inner Reparameterize: %v", err)
	}
}
