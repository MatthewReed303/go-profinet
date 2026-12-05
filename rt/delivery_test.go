// SPDX-License-Identifier: MIT

package rt

import (
	"bytes"
	"testing"
	"time"
)

// TestOnUpdateFailedCounted: OnUpdate calls that panic or end their
// goroutine are counted.
func TestOnUpdateFailedCounted(t *testing.T) {
	ep, c1, _ := dispatchEnv(t)
	c1.OnUpdate(func([]byte, DataStatus) { panic("application") })
	sendCyclic(t, ep, 0xC001, 1)
	waitUntil(t, "the failure counted", func() bool { return c1.Stats().Failed == 1 })
}

// TestOnUpdateOverrun: frames that arrive while OnUpdate blocks do not
// queue up: it then gets the newest C_SDU, and the ones it missed are
// counted.
func TestOnUpdateOverrun(t *testing.T) {
	c := NewConsumer(ConsumerConfig{FrameID: 0xC001, DataLength: 4, Src: macA})
	gate := make(chan struct{})
	got := make(chan []byte, 4)
	first := true
	c.OnUpdate(func(d []byte, _ DataStatus) {
		got <- append([]byte(nil), d...)
		if first {
			first = false
			<-gate
		}
	})
	now := time.Now()
	c.Handle(rxFrame(t, macA, 0xC001, hx("01010101"), 1, DefaultDataStatus), now)
	if d := <-got; !bytes.Equal(d, hx("01010101")) {
		t.Fatalf("first %x", d)
	}
	c.Handle(rxFrame(t, macA, 0xC001, hx("02020202"), 2, DefaultDataStatus), now)
	c.Handle(rxFrame(t, macA, 0xC001, hx("03030303"), 3, DefaultDataStatus), now)
	close(gate)
	if d := <-got; !bytes.Equal(d, hx("03030303")) {
		t.Fatalf("after the block %x", d)
	}
	if s := c.Stats(); s.Overrun != 1 || s.Received != 3 {
		t.Fatalf("stats %+v", s)
	}
}
