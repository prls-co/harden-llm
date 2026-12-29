package admission

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

const (
	KindCompleted        = "completed"
	KindRejected         = "rejected"
	KindTerminalThrottle = "terminal_throttle"
	KindFailed           = "failed"
	KindUnconfirmed      = "unconfirmed"
	KindPolicy           = "policy"
	KindNeverDispatched  = "never_dispatched"

	WaitReasonPoolCapacity      = "pool_capacity"
	WaitReasonAdmissionWindow   = "admission_window"
	WaitReasonProviderThrottled = "provider_throttled"
	WaitReasonAccountRestricted = "account_restricted"
	WaitReasonDispatchPending   = "dispatch_pending"
)

var (
	ErrDraining               = errors.New("admission: gate is draining")
	ErrAdmissionTimeout error = admissionTimeoutError{}
)

type admissionTimeoutError struct{}

func (admissionTimeoutError) Error() string           { return "admission: queue deadline exceeded" }
func (admissionTimeoutError) Unwrap() error           { return context.DeadlineExceeded }
func (admissionTimeoutError) AdmissionTimedOut() bool { return true }

type Outcome struct {
	Kind       string
	RetryAfter time.Duration
	Dispatched time.Time
}
type WaitState struct {
	Reason        string
	NextAttemptAt *time.Time
}
type Snapshot struct {
	Active, Waiters   int
	OldestActiveAgeMS int64
	Cooling, Paused   bool
}
type Options struct {
	PoolID string
	Now    func() time.Time
}

// Gate coordinates in-process CPA admission across ordinary and batch callers.
type Gate struct {
	mu          sync.Mutex
	ctrl        Controller
	poolID      string
	now         func() time.Time
	customClock bool
	episode     uint64
	draining    bool
	active      map[*Lease]struct{}
	order       []string
	queues      map[string][]*waiter
	waiters     int
	changed     chan struct{}
}

// Lease represents one occupied concurrency slot owned by one invocation.
type Lease struct {
	gate       *Gate
	acquiredAt time.Time
	probe      bool
	once       sync.Once
}

type waiter struct {
	scope  string
	done   chan struct{}
	closed bool
	lease  *Lease
	err    error
}

func NewGate(policy Policy, opts ...Options) (*Gate, error) {
	if err := policy.Validate(); err != nil {
		return nil, err
	}
	nowFn, custom, poolID := time.Now, false, ""
	if len(opts) > 0 {
		poolID = opts[0].PoolID
		if opts[0].Now != nil {
			nowFn, custom = opts[0].Now, true
		}
	}
	return &Gate{
		ctrl: NewController(policy), poolID: poolID, now: nowFn, customClock: custom,
		active: make(map[*Lease]struct{}), queues: make(map[string][]*waiter), changed: make(chan struct{}),
	}, nil
}

func (g *Gate) Acquire(ctx context.Context, scope string, onWait func(WaitState)) (*Lease, error) {
	if err := ctx.Err(); err != nil {
		return nil, wrapAcquireErr(err)
	}
	g.mu.Lock()
	if g.draining {
		g.mu.Unlock()
		return nil, ErrDraining
	}
	now := g.now()
	g.dispatchLocked(now)
	if g.waiters == 0 && g.ctrl.CanStart(now, len(g.active)) {
		l := g.issueLeaseLocked(now)
		g.mu.Unlock()
		return l, nil
	}
	w := &waiter{scope: scope, done: make(chan struct{})}
	if len(g.queues[scope]) == 0 {
		g.order = append(g.order, scope)
	}
	g.queues[scope] = append(g.queues[scope], w)
	g.waiters++
	var prev WaitState
	for first := true; ; first = false {
		ws, ch := g.waitStateLocked(now), g.changed
		g.mu.Unlock()
		if onWait != nil && (first || !sameWaitState(prev, ws)) {
			onWait(ws)
		}
		prev = ws
		var timer *time.Timer
		var tick <-chan time.Time
		if ws.NextAttemptAt != nil {
			d := max(time.Millisecond, ws.NextAttemptAt.Sub(g.now()))
			if g.customClock && d > 5*time.Millisecond {
				d = 5 * time.Millisecond
			}
			timer = time.NewTimer(d)
			tick = timer.C
		}
		select {
		case <-w.done:
			if timer != nil {
				timer.Stop()
			}
			return w.lease, w.err
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			g.mu.Lock()
			granted := w.lease
			if !w.closed {
				g.removeLocked(w)
			}
			g.mu.Unlock()
			if granted != nil {
				granted.Release(Outcome{Kind: KindNeverDispatched})
			}
			return nil, wrapAcquireErr(ctx.Err())
		case <-tick:
		case <-ch:
		}
		if timer != nil {
			timer.Stop()
		}
		g.mu.Lock()
		now = g.now()
		g.dispatchLocked(now)
		if w.closed {
			g.mu.Unlock()
			return w.lease, w.err
		}
	}
}

func (g *Gate) Resume() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.ctrl.Paused {
		return
	}
	g.ctrl.Paused = false
	g.dispatchLocked(g.now())
	if g.waiters > 0 {
		g.broadcastLocked()
	}
}

func (g *Gate) Drain() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.draining = true
	for _, scope := range g.order {
		for _, w := range g.queues[scope] {
			w.err, w.closed = ErrDraining, true
			close(w.done)
		}
		delete(g.queues, scope)
	}
	g.order, g.waiters = nil, 0
	g.broadcastLocked()
}

func (g *Gate) Snapshot() Snapshot {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	var oldestMS int64
	for l := range g.active {
		oldestMS = max(oldestMS, now.Sub(l.acquiredAt).Milliseconds())
	}
	return Snapshot{Active: len(g.active), OldestActiveAgeMS: oldestMS, Waiters: g.waiters, Cooling: g.ctrl.Cooling, Paused: g.ctrl.Paused}
}

func (l *Lease) Release(outcome Outcome) bool {
	if l == nil || l.gate == nil {
		return false
	}
	released := false
	l.once.Do(func() { released = l.gate.release(l, outcome) })
	return released
}

func (g *Gate) release(l *Lease, outcome Outcome) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.active[l]; !ok {
		return false
	}
	delete(g.active, l)
	now, dispatched := g.now(), outcome.Dispatched
	if dispatched.IsZero() {
		dispatched = l.acquiredAt
	}
	wasFull, wasProbing, wasCooling, wasPaused, prevEligible := len(g.active)+1 >= g.ctrl.Policy.Concurrency, g.ctrl.Probing, g.ctrl.Cooling, g.ctrl.Paused, g.ctrl.NextEligible
	g.ctrl.Complete(now, dispatched, l.acquiredAt, l.probe, outcome.Kind, outcome.RetryAfter)
	if g.ctrl.Cooling && g.ctrl.NextEligible.After(prevEligible) {
		if !wasCooling {
			g.episode++
		}
		if ms := g.ctrl.Policy.RecoveryJitterMS; ms > 0 {
			floor := g.ctrl.NextEligible
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%s", g.poolID, g.episode, floor.UTC().Format(time.RFC3339Nano))))
			g.ctrl.NextEligible = floor.Add(time.Duration(binary.BigEndian.Uint64(sum[:8])%uint64(ms+1)) * time.Millisecond)
		}
	}
	g.dispatchLocked(now)
	if g.waiters > 0 && (wasProbing || g.ctrl.Paused != wasPaused || !g.ctrl.NextEligible.Equal(prevEligible) || (wasFull && len(g.active) < g.ctrl.Policy.Concurrency && !g.ctrl.CanStart(now, len(g.active)))) {
		g.broadcastLocked()
	}
	return true
}

func (g *Gate) issueLeaseLocked(now time.Time) *Lease {
	l := &Lease{gate: g, acquiredAt: now, probe: g.ctrl.Cooling}
	g.ctrl.Start(now)
	g.active[l] = struct{}{}
	return l
}

func (g *Gate) removeLocked(w *waiter) {
	q := g.queues[w.scope]
	if i := slices.Index(q, w); i >= 0 {
		q = slices.Delete(q, i, i+1)
		g.waiters--
		if len(q) == 0 {
			delete(g.queues, w.scope)
			if j := slices.Index(g.order, w.scope); j >= 0 {
				g.order = slices.Delete(g.order, j, j+1)
			}
		} else {
			g.queues[w.scope] = q
		}
	}
}

func (g *Gate) dispatchLocked(now time.Time) {
	for !g.draining && len(g.order) > 0 && g.ctrl.CanStart(now, len(g.active)) {
		scope := g.order[0]
		q := g.queues[scope]
		w := q[0]
		g.waiters--
		if len(q) == 1 {
			delete(g.queues, scope)
			g.order = g.order[1:]
		} else {
			g.queues[scope] = q[1:]
			copy(g.order, g.order[1:])
			g.order[len(g.order)-1] = scope
		}
		w.lease, w.closed = g.issueLeaseLocked(now), true
		close(w.done)
	}
}

func (g *Gate) waitStateLocked(now time.Time) WaitState {
	switch {
	case g.ctrl.Paused:
		return WaitState{Reason: WaitReasonAccountRestricted}
	case g.ctrl.Probing:
		return WaitState{Reason: WaitReasonProviderThrottled}
	case g.ctrl.Cooling && now.Before(g.ctrl.NextEligible):
		at := g.ctrl.NextEligible
		return WaitState{Reason: WaitReasonProviderThrottled, NextAttemptAt: &at}
	case len(g.active) >= g.ctrl.Policy.Concurrency:
		return WaitState{Reason: WaitReasonPoolCapacity}
	case !g.ctrl.WindowWait(now).IsZero():
		at := g.ctrl.WindowWait(now)
		return WaitState{Reason: WaitReasonAdmissionWindow, NextAttemptAt: &at}
	case g.ctrl.BurstLeft <= 0 && now.Before(g.ctrl.NextStart):
		at := g.ctrl.NextStart
		return WaitState{Reason: WaitReasonDispatchPending, NextAttemptAt: &at}
	default:
		return WaitState{Reason: WaitReasonDispatchPending}
	}
}

func (g *Gate) broadcastLocked() { close(g.changed); g.changed = make(chan struct{}) }
func wrapAcquireErr(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrAdmissionTimeout
	}
	return err
}
func sameWaitState(a, b WaitState) bool {
	return a.Reason == b.Reason && (a.NextAttemptAt == nil) == (b.NextAttemptAt == nil) &&
		(a.NextAttemptAt == nil || a.NextAttemptAt.Equal(*b.NextAttemptAt))
}
