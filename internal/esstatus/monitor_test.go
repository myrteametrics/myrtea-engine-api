package esstatus

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

var errDown = errors.New("connection refused")

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestNewMonitorIsAvailable(t *testing.T) {
	m := NewMonitor(nil, 0, 2)
	if !m.Available() {
		t.Fatal("a new monitor must be available")
	}
	if !isClosed(m.AvailableChan()) {
		t.Error("the available channel of an available monitor must be closed")
	}
	if s := m.Check(); !s.Available {
		t.Error("Check without check function must keep the state")
	}
}

func TestFirstFailureMakesUnavailable(t *testing.T) {
	m := NewMonitor(nil, 0, 3)
	s := m.Record(errDown)
	if s.Available || m.Available() {
		t.Fatal("the first recorded failure must make the monitor unavailable, whatever the threshold")
	}
	if s.LastError != errDown.Error() {
		t.Errorf("unexpected last error %q", s.LastError)
	}
	if isClosed(m.AvailableChan()) {
		t.Error("the available channel must be open while unavailable")
	}
}

func TestThresholdBeforeUnavailable(t *testing.T) {
	m := NewMonitor(nil, 0, 2)
	m.Record(nil)
	since := m.Status().Since

	if s := m.Record(errDown); !s.Available {
		t.Fatal("one failure below the threshold must not make the monitor unavailable")
	}
	if s := m.Record(nil); !s.Available || s.Since != since {
		t.Fatal("a success must reset the failure counter without changing the state")
	}
	m.Record(errDown)
	if s := m.Record(errDown); s.Available {
		t.Fatal("two consecutive failures must make the monitor unavailable")
	}
	if s := m.Record(errors.New("other")); s.LastError != "other" {
		t.Errorf("the last error must be updated while unavailable, got %q", s.LastError)
	}
}

func TestRecoveryClosesAvailableChan(t *testing.T) {
	m := NewMonitor(nil, 0, 1)
	m.Record(nil)
	m.Record(errDown)
	waiting := m.AvailableChan()
	if isClosed(waiting) {
		t.Fatal("the channel must be open while unavailable")
	}
	s := m.Record(nil)
	if !s.Available || s.LastError != "" {
		t.Fatalf("unexpected state after recovery: %+v", s)
	}
	if !isClosed(waiting) {
		t.Error("the channel obtained while unavailable must be closed on recovery")
	}
}

func TestContextCancelledWhenUnavailable(t *testing.T) {
	m := NewMonitor(nil, 0, 1)
	m.Record(nil)

	ctx, cancel := m.Context(context.Background())
	defer cancel()
	if ctx.Err() != nil {
		t.Fatal("the context must not be cancelled while available")
	}

	m.Record(errDown)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("the context must be cancelled when Elasticsearch becomes unavailable")
	}
	if !errors.Is(context.Cause(ctx), ErrUnavailable) {
		t.Errorf("unexpected cause %v", context.Cause(ctx))
	}
	wrapped := Unavailable(ctx, context.Canceled)
	if !errors.Is(wrapped, ErrUnavailable) || !errors.Is(wrapped, context.Canceled) {
		t.Errorf("Unavailable must wrap both errors, got %v", wrapped)
	}

	// while unavailable, a new context is cancelled right away
	ctx2, cancel2 := m.Context(context.Background())
	defer cancel2()
	if !errors.Is(context.Cause(ctx2), ErrUnavailable) {
		t.Error("a context taken while unavailable must be cancelled immediately")
	}

	// after recovery, new contexts are usable again
	m.Record(nil)
	ctx3, cancel3 := m.Context(context.Background())
	defer cancel3()
	if ctx3.Err() != nil {
		t.Error("a context taken after recovery must not be cancelled")
	}
}

func TestUnavailableKeepsOtherErrors(t *testing.T) {
	m := NewMonitor(nil, 0, 1)
	ctx, cancel := m.Context(context.Background())
	defer cancel()
	if err := Unavailable(ctx, errDown); err != errDown {
		t.Errorf("an error not caused by the unavailability must be unchanged, got %v", err)
	}
	if Unavailable(ctx, nil) != nil {
		t.Error("nil must stay nil")
	}
}

func TestCheckUsesTimeoutAndStart(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	fail := true
	m := NewMonitor(func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the check must have a deadline")
		}
		if fail {
			return errDown
		}
		return nil
	}, 50*time.Millisecond, 1)

	if m.Check().Available {
		t.Fatal("a failed check must make the monitor unavailable")
	}

	mu.Lock()
	fail = false
	mu.Unlock()

	m.Start(time.Hour)
	defer m.Stop()
	m.TriggerCheck()
	select {
	case <-m.AvailableChan():
	case <-time.After(2 * time.Second):
		t.Fatal("a triggered check must run and make the monitor available")
	}
	m.Stop() // idempotent
}

func TestConfirmFailure(t *testing.T) {
	requestErr := errors.New("read: connection reset by peer")

	// without check function, the state is kept
	m := NewMonitor(nil, 0, 1)
	if s := m.ConfirmFailure(requestErr); !s.Available {
		t.Fatal("without check function, a request error must not change the state")
	}

	// the check succeeds: the request error is not counted
	var mu sync.Mutex
	checkErr := error(nil)
	m = NewMonitor(func(context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		return checkErr
	}, 0, 2)
	m.Record(nil)
	for range 3 {
		if s := m.ConfirmFailure(requestErr); !s.Available {
			t.Fatal("request errors must not make the monitor unavailable while the check succeeds")
		}
	}

	// the check fails too: the request error and the check error both count and reach the threshold at once
	mu.Lock()
	checkErr = errDown
	mu.Unlock()
	if s := m.ConfirmFailure(requestErr); s.Available || s.LastError != errDown.Error() {
		t.Fatalf("a request error confirmed by a failed check must make the monitor unavailable at once: %+v", s)
	}
}

func TestReplaceGlobals(t *testing.T) {
	m := NewMonitor(nil, 0, 1)
	restore := ReplaceGlobals(m)
	if M() != m {
		t.Error("M must return the replaced monitor")
	}
	restore()
	if M() == m {
		t.Error("restore must put back the previous monitor")
	}
	if !M().Available() {
		t.Error("the default monitor must be available")
	}
}
