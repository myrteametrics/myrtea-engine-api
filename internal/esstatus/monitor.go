// Package esstatus keeps track of the availability of the default Elasticsearch cluster.
//
// The engine must keep running while Elasticsearch is unreachable: only the features which need it are disabled
// until it comes back. This package holds the single availability state used to take that decision. The state is
// updated by a periodic lightweight check (see Monitor.Start) and by explicit checks (see Monitor.Check), and it is
// safe for concurrent use.
package esstatus

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
)

// ErrUnavailable is returned (or wrapped) when an operation cannot be done because Elasticsearch is unavailable.
var ErrUnavailable = errors.New("elasticsearch is unavailable")

// Status is a snapshot of the availability of Elasticsearch.
type Status struct {
	// Available is true when the last checks succeeded.
	Available bool `json:"available"`
	// Since is the time of the last change of Available (or of the first check).
	Since time.Time `json:"since"`
	// LastCheck is the time of the last check (zero if no check was done yet).
	LastCheck time.Time `json:"lastCheck"`
	// LastError is the error of the last failed check while unavailable.
	LastError string `json:"lastError,omitempty"`
}

// CheckFunc checks that Elasticsearch is reachable. It must honour the context deadline.
type CheckFunc func(ctx context.Context) error

// Monitor holds the availability state of Elasticsearch.
//
// The first recorded result sets the state directly. After that, a single failure does not make Elasticsearch
// unavailable: failureThreshold consecutive failures are needed, so that a slow answer does not disable the
// features (and cancel the running requests) while the cluster is actually up. A single success makes it available.
type Monitor struct {
	check            CheckFunc
	timeout          time.Duration
	failureThreshold int

	mu        sync.RWMutex
	status    Status
	checked   bool
	failures  int
	epoch     context.Context // cancelled with ErrUnavailable when Elasticsearch becomes unavailable
	cancel    context.CancelCauseFunc
	available chan struct{} // closed while Elasticsearch is available

	checkMu  sync.Mutex // serialises the checks
	stopOnce sync.Once
	stop     chan struct{}
	trigger  chan struct{}
}

// NewMonitor returns a monitor which is optimistically available until a first result is recorded.
// check may be nil (Check then only reports the current state).
func NewMonitor(check CheckFunc, timeout time.Duration, failureThreshold int) *Monitor {
	if failureThreshold < 1 {
		failureThreshold = 1
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	epoch, cancel := context.WithCancelCause(context.Background())
	available := make(chan struct{})
	close(available)
	return &Monitor{
		check:            check,
		timeout:          timeout,
		failureThreshold: failureThreshold,
		status:           Status{Available: true, Since: time.Now()},
		epoch:            epoch,
		cancel:           cancel,
		available:        available,
		stop:             make(chan struct{}),
		trigger:          make(chan struct{}, 1),
	}
}

// Available reports whether Elasticsearch is currently considered reachable.
func (m *Monitor) Available() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status.Available
}

// Status returns a snapshot of the state.
func (m *Monitor) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

// AvailableChan returns a channel which is closed while Elasticsearch is available. When it is unavailable, the
// returned channel is closed as soon as it becomes available again.
func (m *Monitor) AvailableChan() <-chan struct{} {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.available
}

// Context returns a context derived from parent which is cancelled, with ErrUnavailable as its cause, as soon as
// Elasticsearch becomes unavailable (it is already cancelled if Elasticsearch is unavailable now). Requests sent to
// Elasticsearch with it fail quickly instead of hanging when the cluster drops, and are never interrupted while the
// cluster stays available. The returned cancel function must be called to release the resources.
func (m *Monitor) Context(parent context.Context) (context.Context, context.CancelFunc) {
	m.mu.RLock()
	epoch := m.epoch
	m.mu.RUnlock()

	ctx, cancel := context.WithCancelCause(parent)
	if epoch.Err() != nil {
		cancel(ErrUnavailable)
		return ctx, func() { cancel(context.Canceled) }
	}
	stop := context.AfterFunc(epoch, func() { cancel(ErrUnavailable) })
	return ctx, func() {
		stop()
		cancel(context.Canceled)
	}
}

// Record records the result of a check (nil for a success) and returns the new state.
// Transitions are logged once.
func (m *Monitor) Record(err error) Status {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	m.status.LastCheck = now
	first := !m.checked
	m.checked = true

	if err == nil {
		m.failures = 0
		if !m.status.Available || first {
			if !m.status.Available {
				zap.L().Info("Elasticsearch is available again, the features depending on it are enabled",
					zap.Duration("unavailableFor", now.Sub(m.status.Since)))
			} else {
				zap.L().Info("Elasticsearch is available")
			}
			m.setAvailable(now)
		}
		return m.status
	}

	m.failures++
	if !m.status.Available {
		m.status.LastError = err.Error()
		return m.status
	}
	if !first && m.failures < m.failureThreshold {
		zap.L().Debug("Elasticsearch check failed", zap.Int("consecutiveFailures", m.failures),
			zap.Int("threshold", m.failureThreshold), zap.Error(err))
		return m.status
	}

	zap.L().Error("Elasticsearch is unavailable, the features depending on it are disabled until it is back",
		zap.Error(err))
	m.setUnavailable(now, err)
	return m.status
}

// setAvailable must be called with m.mu locked.
func (m *Monitor) setAvailable(now time.Time) {
	wasAvailable := m.status.Available
	m.status.Available = true
	m.status.Since = now
	m.status.LastError = ""
	if !wasAvailable {
		m.epoch, m.cancel = context.WithCancelCause(context.Background())
		close(m.available)
	}
}

// setUnavailable must be called with m.mu locked.
func (m *Monitor) setUnavailable(now time.Time, err error) {
	m.status.Available = false
	m.status.Since = now
	m.status.LastError = err.Error()
	m.cancel(ErrUnavailable)
	m.available = make(chan struct{})
}

// Check runs the check function now (with the monitor timeout), records its result and returns the new state.
func (m *Monitor) Check() Status {
	if m.check == nil {
		return m.Status()
	}
	m.checkMu.Lock()
	defer m.checkMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	return m.Record(m.check(ctx))
}

// ConfirmFailure handles the error of a request which could not reach Elasticsearch: it runs the check function now
// and records a success if the check succeeds, or both the request error and the check error if it fails too.
// A request error alone is never counted towards the failure threshold, so that concurrent request errors (a
// timeout, a closed connection) do not make a cluster which still answers the checks unavailable, while a cluster
// which has just dropped is detected at once. Without check function, only the current state is returned.
func (m *Monitor) ConfirmFailure(err error) Status {
	if m.check == nil {
		return m.Status()
	}
	m.checkMu.Lock()
	defer m.checkMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	checkErr := m.check(ctx)
	if checkErr == nil {
		return m.Record(nil)
	}
	m.Record(err)
	return m.Record(checkErr)
}

// TriggerCheck asks the periodic routine (see Start) to run a check as soon as possible, without waiting.
func (m *Monitor) TriggerCheck() {
	select {
	case m.trigger <- struct{}{}:
	default:
	}
}

// Start runs Check every interval (and on TriggerCheck) in a background routine, until Stop is called.
func (m *Monitor) Start(interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-m.stop:
				return
			case <-ticker.C:
			case <-m.trigger:
			}
			m.Check()
		}
	}()
}

// Stop stops the periodic routine started by Start.
func (m *Monitor) Stop() {
	m.stopOnce.Do(func() { close(m.stop) })
}

// Unavailable wraps err with ErrUnavailable when the context used for the request was cancelled because
// Elasticsearch became unavailable (see Monitor.Context). Otherwise err is returned unchanged.
func Unavailable(ctx context.Context, err error) error {
	if err == nil || errors.Is(err, ErrUnavailable) {
		return err
	}
	if errors.Is(context.Cause(ctx), ErrUnavailable) {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return err
}

var (
	_globalMu sync.RWMutex
	_global   = NewMonitor(nil, 0, 1)
)

// M returns the global monitor. Until ReplaceGlobals is called, it is a monitor which is always available, so that
// the code (and the tests) not initialising the monitor behave as if Elasticsearch was reachable.
func M() *Monitor {
	_globalMu.RLock()
	defer _globalMu.RUnlock()
	return _global
}

// ReplaceGlobals replaces the global monitor and returns a function restoring the previous one.
func ReplaceGlobals(monitor *Monitor) func() {
	_globalMu.Lock()
	defer _globalMu.Unlock()
	prev := _global
	_global = monitor
	return func() { ReplaceGlobals(prev) }
}
