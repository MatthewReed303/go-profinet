// SPDX-License-Identifier: MIT

package guard

import (
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-profinet"
)

func TestCall(t *testing.T) {
	ran := false
	if err := Call(func() { ran = true }); err != nil || !ran {
		t.Fatalf("Call = %v, ran %v", err, ran)
	}
	if err := Call(func() { panic("boom") }); !errors.Is(err, ErrPanic) {
		t.Fatalf("panic: %v", err)
	}
	if err := Call(func() { panic(nil) }); !errors.Is(err, ErrPanic) {
		// Since Go 1.21 panic(nil) is a *runtime.PanicNilError.
		t.Fatalf("panic(nil): %v", err)
	}
	if err := Call(runtime.Goexit); !errors.Is(err, ErrGoexit) {
		t.Fatalf("Goexit: %v", err)
	}
}

// TestCallUntil: the wait ends when cancel closes, the callback goes on.
func TestCallUntil(t *testing.T) {
	gate, cancel, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	close(cancel)
	if err := CallUntil(cancel, func() { <-gate; close(ended) }); !errors.Is(err, ErrAbandoned) {
		t.Fatalf("CallUntil = %v", err)
	}
	close(gate)
	<-ended
	if err := CallUntil(make(chan struct{}), func() {}); err != nil {
		t.Fatalf("CallUntil = %v", err)
	}
}

// failingMetrics fails in every method.
type failingMetrics struct{ fail func() }

func (m failingMetrics) OnStateChange(string, string, string, error)           { m.fail() }
func (m failingMetrics) OnConnect(string, time.Duration, error)                { m.fail() }
func (m failingMetrics) OnAbort(string, error)                                 { m.fail() }
func (m failingMetrics) OnRecord(string, string, uint16, time.Duration, error) { m.fail() }
func (m failingMetrics) OnAlarm(string, string, bool)                          { m.fail() }
func (m failingMetrics) OnRetry(string, int, time.Duration, error)             { m.fail() }

// TestObserveMetricsFailures: every method of an observed Metrics that
// panics or ends its goroutine returns to its caller at once and is
// counted as failed.
func TestObserveMetricsFailures(t *testing.T) {
	for _, fail := range []func(){func() { panic("metrics") }, runtime.Goexit} {
		log := &countLogger{}
		q := NewFuncQueue(0, func(error) { log.Warnf("") })
		m := ObserveMetrics(failingMetrics{fail}, q)
		m.OnStateChange("s", "a", "b", nil)
		m.OnConnect("s", 0, nil)
		m.OnAbort("s", nil)
		m.OnRecord("s", "read", 1, 0, nil)
		m.OnAlarm("s", "Process", false)
		m.OnRetry("s", 1, 0, nil)
		q.Close(time.Minute)
		if log.warns.Load() != 6 || q.Stats().Failed != 6 {
			t.Fatalf("%d warnings, %+v", log.warns.Load(), q.Stats())
		}
	}
}

type countLogger struct {
	profinet.Logger
	warns atomic.Int32
}

func (l *countLogger) Warnf(string, ...any) { l.warns.Add(1) }
