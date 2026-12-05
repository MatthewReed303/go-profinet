// SPDX-License-Identifier: MIT

// Package guard runs application callbacks so that one that panics or
// calls runtime.Goexit does not end the library goroutine that called it.
//
// recover sees a panic but not runtime.Goexit, which runs the deferred
// calls of its goroutine and ends it. A callback that the library calls on
// its own goroutine (the RPC worker, the DCP responder, the reporter of an
// AR's transitions) would take that goroutine with it. Call runs the
// callback on a goroutine of its own and waits for it, so the caller
// learns how it ended and goes on.
package guard

import (
	"errors"
	"fmt"
)

// ErrGoexit reports a callback that ended its goroutine (runtime.Goexit,
// which t.FailNow and log.Fatal-like helpers in tests call too).
var ErrGoexit = errors.New("callback ended its goroutine")

// ErrPanic is wrapped by the error of a callback that panicked.
var ErrPanic = errors.New("callback panicked")

// Call runs f on a goroutine of its own and waits for it to end. It returns
// nil when f returned, an error wrapping ErrPanic with the value when f
// panicked, and ErrGoexit when f called runtime.Goexit. It never returns
// before f has: a callback that blocks blocks the caller.
func Call(f func()) error { return CallUntil(nil, f) }

// CallUntil is Call that stops waiting when cancel closes (nil: never):
// it then returns ErrAbandoned, and f goes on on its own goroutine; what
// it returns is discarded.
func CallUntil(cancel <-chan struct{}, f func()) error {
	done := make(chan error, 1)
	go func() {
		returned := false
		defer func() {
			if returned {
				done <- nil
				return
			}
			if r := recover(); r != nil {
				done <- fmt.Errorf("%w: %v", ErrPanic, r)
				return
			}
			done <- ErrGoexit
		}()
		f()
		returned = true
	}()
	select {
	case err := <-done:
		return err
	case <-cancel:
		return ErrAbandoned
	}
}
