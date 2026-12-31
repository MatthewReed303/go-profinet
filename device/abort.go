// SPDX-License-Identifier: MIT

package device

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/otfabric/go-profinet"
	"github.com/otfabric/go-profinet/pnio"
)

// The end of an AR. Every abort (AbortAR, a release, the data hold
// watchdog, the CM activity timer, the controller's ERR PDU, a rerun, a
// DCP Set, a reset, Close) is a request to the AR. The first one is
// admitted: under the AR's lock it marks the AR aborting, which refuses
// every further record, alarm, transition and cyclic use, and it starts
// the AR's one teardown on a goroutine of its own. Later requests only
// find it admitted. The teardown releases what this AR holds, and
// nothing another AR (a new one with the same ARUUID included) holds
// now: its FrameID, its scheduler tasks and consumer, its alarm
// endpoints, its submodules and its entry in d.ars. It then closes the
// AR's done channel, and only then reports: the metrics, the transition
// to Closed and the log. Application code the AR's own goroutines wait
// for (AlarmAck, PrmEnd) is abandoned at the admission, so the teardown
// waits for library work only.

// initEndLocked creates the AR's end signals when the AR was built
// without them (tests build bare ARs); a.mu held.
func (a *ar) initEndLocked() {
	if a.done == nil {
		a.done = make(chan struct{})
		a.finished = make(chan struct{})
	}
	if a.ctx == nil {
		a.ctx, a.stopCtx = context.WithCancel(context.Background())
	}
}

// context returns the AR's context, which an admitted abort cancels.
func (a *ar) context() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initEndLocked()
	return a.ctx
}

// requestAbort asks for the end of the AR a: the controller is told with
// an ERR PDU when notify is true (a release passes reason 0 and notify
// false). It returns the AR's done channel, closed when the teardown has
// released what the AR holds, or nil when the AR is still being built:
// its Connect then carries the abort out when it is done. It never
// waits, so any goroutine may call it, those the teardown waits for
// included.
func (d *Device) requestAbort(a *ar, reason pnio.AbortReason, notify bool) <-chan struct{} {
	a.mu.Lock()
	a.initEndLocked()
	if a.aborting {
		// One teardown per AR: this request joins the admitted one.
		a.mu.Unlock()
		return a.done
	}
	if a.building {
		// The Connect still creates what an abort releases: it carries
		// out the first abort it was left when it is done.
		if a.early == nil {
			a.early = &abortRequest{reason: reason, notify: notify}
		}
		a.mu.Unlock()
		return nil
	}
	a.aborting = true
	a.ended.Store(true)
	a.stopCtx()
	a.reason = reason
	a.notify = notify
	if a.cmiTimer != nil {
		a.cmiTimer.Stop()
		a.cmiTimer = nil
	}
	for _, ch := range a.ackWait {
		close(ch)
	}
	a.ackWait = map[ackKey]chan pnio.AlarmAck{}
	done := a.done
	a.mu.Unlock()
	d.mu.Lock()
	if d.joined {
		// Close has waited for the device's goroutines already. Nothing
		// can admit an abort then (Close admitted every AR's, and a
		// Connect refuses after Close); should one get here, the teardown
		// runs on the caller's goroutine rather than as a goroutine
		// nobody waits for.
		d.mu.Unlock()
		d.teardown(a)
		return done
	}
	d.wg.Add(1)
	d.tearing[a] = struct{}{}
	d.mu.Unlock()
	go func() {
		defer d.wg.Done()
		d.teardown(a)
		d.mu.Lock()
		delete(d.tearing, a)
		d.mu.Unlock()
	}()
	return done
}

// goTracked runs f on a goroutine of the device's (d.wg), which Close
// joins. Once Close has joined them it runs f on the caller's goroutine
// instead, as requestAbort does a teardown: by then every AR's abort was
// admitted, d.ctx is cancelled and no callback starts, so f does not
// wait. f is library work: what it waits for ends with its AR or with
// the device.
func (d *Device) goTracked(f func()) {
	d.mu.Lock()
	if d.joined {
		d.mu.Unlock()
		f()
		return
	}
	d.wg.Add(1)
	d.mu.Unlock()
	go func() {
		defer d.wg.Done()
		f()
	}()
}

// abort requests the end of the AR a and waits until its teardown is
// over: its resources released and its end reported, so that the
// transition to Closed is reported before any of an AR that replaces it.
// Only a goroutine the teardown does not wait for may call it: not an
// alarm endpoint's, the alarm manager's or the scheduler's.
func (d *Device) abort(a *ar, reason pnio.AbortReason, notify bool) {
	if d.requestAbort(a, reason, notify) != nil {
		<-a.finished
	}
}

// teardown releases what the AR a holds, once, after its abort was
// admitted; then it reports the end.
func (d *Device) teardown(a *ar) {
	defer close(a.finished)
	if h := d.teardownHook; h != nil {
		h(a)
	}
	a.mu.Lock()
	reason, notify, peer, peerStatus := a.reason, a.notify, a.peerAborted, a.peerStatus
	a.mu.Unlock()
	if peer {
		d.log.Infof("device: AR %s aborted by the controller: %s", a.uuid, peerStatus)
	}
	// The device tells the controller of its own abort; an abort by the
	// controller's ERR PDU it answers with "AR alarm.ind(err)", as a
	// CPU 1515-2 PN answers a device's ERR PDU in the recorded traffic
	// (testdata/captures, pnio-rs s7-1500_p-net_alarm-err-rta-cpu-reply.hex).
	status := pnio.AbortStatus(reason)
	if peer {
		notify, status = true, pnio.AbortStatus(pnio.AbortAlarmInd)
	}
	if notify && a.alarmLow != nil && (reason != 0 || peer) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		if err := a.alarmLow.SendErr(ctx, status); err != nil && !errors.Is(err, profinet.ErrClosed) {
			d.log.Debugf("device: AR %s: send abort: %v", a.uuid, err)
		}
		cancel()
	}
	if a.provTask != nil {
		d.sched.Remove(a.provTask)
	}
	if a.wdTask != nil {
		d.sched.Remove(a.wdTask)
	}
	if a.consumer != nil {
		d.disp.Remove(a.consumer)
		d.releaseFrameID(a, a.consumer.FrameID())
	}
	if a.alarmHigh != nil {
		a.alarmHigh.Close()
	}
	if a.alarmLow != nil {
		a.alarmLow.Close()
	}
	_ = a.commit(ARStateClosed)
	// The outputs of a closed IOCAR are no longer valid; its submodules
	// go to the AR replacing it or the next AR that expects them. Before
	// the AR leaves d.ars: a Connect that no longer finds it there finds
	// its submodules free.
	if a.typ != pnio.ARTypeIOSAR {
		d.releaseOwnership(a)
		if a.consumer != nil {
			// Its outputs' IOPS are bad from here on.
			d.outs.Post(d.cfg.OnOutput)
		}
	}
	// The AR leaves d.ars and its AR set together: an AR gone from ARs is
	// gone from SystemRedundancy. A new AR with the same ARUUID keeps its
	// entry.
	srAfter := func() {}
	d.mu.Lock()
	if d.ars[a.uuid] == a {
		delete(d.ars, a.uuid)
	}
	if a.typ != pnio.ARTypeIOSAR {
		srAfter = d.srLeaveLocked(a)
	}
	d.mu.Unlock()
	srAfter()
	close(a.done)
	if reason != 0 {
		d.met.OnAbort(a.ctrlName, fmt.Errorf("device: AR %s: %w: %s", a.uuid, profinet.ErrAborted, reason))
	}
	a.report()
	if reason == 0 {
		d.log.Infof("device: AR %s released", a.uuid)
	} else {
		d.log.Infof("device: AR %s aborted: %s", a.uuid, reason)
	}
}
