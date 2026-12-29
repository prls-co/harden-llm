package admission_test

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-550

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/stateful/admission"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

func scopeHex(ch byte) string { return strings.Repeat(string(ch), 64) }

func TestGateUnreleasedLeaseIsolatesOneOf128Slots(t *testing.T) {
	t.Parallel()
	for _, stopped := range []bool{true, false} {
		t.Run(fmt.Sprintf("stopped=%t", stopped), func(t *testing.T) {
			t.Parallel()
			clk := newFakeClock(time.Unix(1000, 0))
			p := admission.DefaultPolicy()
			p.Concurrency = 128
			p.WindowRequests = 0 // isolate concurrency accounting from 200/61s quota
			g, err := admission.NewGate(p, admission.Options{PoolID: "pool-a", Now: clk.Now})
			if err != nil {
				t.Fatal(err)
			}
			otherGate, err := admission.NewGate(p, admission.Options{PoolID: "pool-b", Now: clk.Now})
			if err != nil {
				t.Fatal(err)
			}

			first, err := g.Acquire(context.Background(), scopeHex('a'), nil)
			if err != nil {
				t.Fatal(err)
			}
			clk.Advance(time.Minute)
			if stopped {
				if !first.Release(admission.Outcome{Kind: admission.KindUnconfirmed}) {
					t.Fatal("first release should succeed once")
				}
				if first.Release(admission.Outcome{Kind: admission.KindUnconfirmed}) {
					t.Fatal("duplicate release must return false")
				}
			}

			available := 128
			if !stopped {
				available = 127
				snap := g.Snapshot()
				if snap.Active != 1 || snap.OldestActiveAgeMS != 60_000 {
					t.Fatalf("unexpected active snapshot before contention: %+v", snap)
				}
			}

			held := make([]*admission.Lease, 0, available)
			for i := 0; i < available; i++ {
				scope := scopeHex('b')
				if i%2 == 0 {
					scope = scopeHex('c')
				}
				lease, err := g.Acquire(context.Background(), scope, nil)
				if err != nil {
					t.Fatalf("grant %d/%d failed: %v", i+1, available, err)
				}
				held = append(held, lease)
			}

			if snap := g.Snapshot(); snap.Active != 128 {
				t.Fatalf("active=%d, want 128", snap.Active)
			}

			// 129th acquisition must block with pool_capacity while independent gate grants immediately.
			otherLease, err := otherGate.Acquire(context.Background(), scopeHex('d'), nil)
			if err != nil {
				t.Fatalf("independent gate blocked: %v", err)
			}
			otherLease.Release(admission.Outcome{Kind: admission.KindCompleted})

			waitCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			var seenReason string
			_, err = g.Acquire(waitCtx, scopeHex('e'), func(ws admission.WaitState) {
				seenReason = ws.Reason
			})
			if !errors.Is(err, admission.ErrAdmissionTimeout) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("129th caller err=%v, want ErrAdmissionTimeout", err)
			}
			if seenReason != admission.WaitReasonPoolCapacity {
				t.Fatalf("waiting reason=%q, want %q", seenReason, admission.WaitReasonPoolCapacity)
			}

			if !stopped {
				// Late stop frees strictly 1 slot and ignores duplicate releases.
				if !first.Release(admission.Outcome{Kind: admission.KindUnconfirmed}) {
					t.Fatal("late release of unreleased lease failed")
				}
				if first.Release(admission.Outcome{Kind: admission.KindUnconfirmed}) {
					t.Fatal("duplicate late release must return false")
				}
				if snap := g.Snapshot(); snap.Active != 127 {
					t.Fatalf("active after late release=%d, want 127", snap.Active)
				}
				extra, err := g.Acquire(context.Background(), scopeHex('f'), nil)
				if err != nil {
					t.Fatalf("slot 128 not grantable after late release: %v", err)
				}
				held = append(held, extra)
			}
			for _, l := range held {
				if !l.Release(admission.Outcome{Kind: admission.KindCompleted}) {
					t.Fatal("expected release to succeed once")
				}
			}
			var nilLease *admission.Lease
			if nilLease.Release(admission.Outcome{Kind: admission.KindCompleted}) || (&admission.Lease{}).Release(admission.Outcome{Kind: admission.KindCompleted}) {
				t.Fatal("nil or zero-value lease release must return false")
			}
			if snap := g.Snapshot(); snap.Active != 0 || snap.OldestActiveAgeMS != 0 {
				t.Fatalf("gate leaked active slots: %+v", snap)
			}
		})
	}
}

func TestGateAnchoredWindowQuotaAndRefunds(t *testing.T) {
	t.Parallel()
	clk := newFakeClock(time.Unix(2000, 0))
	p := admission.DefaultPolicy()
	p.Concurrency = 10
	p.Burst = 10
	p.WindowRequests = 3
	p.WindowDuration = 61 * time.Second
	g, err := admission.NewGate(p, admission.Options{PoolID: "window-pool", Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}

	// Start 3 calls in the window: 1 completed, 1 unconfirmed (no refund), 1 rejected 429 (refunds credit).
	l1, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	l1.Release(admission.Outcome{Kind: admission.KindCompleted})

	l2, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	l2.Release(admission.Outcome{Kind: admission.KindUnconfirmed})

	l3, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Explicit pre-output 429 refusal without RetryAfter refunds the window start and cools briefly.
	l3.Release(admission.Outcome{Kind: admission.KindRejected, RetryAfter: 1 * time.Second})

	clk.Advance(2 * time.Second)
	// Probe uses the refunded 3rd slot in the same window and succeeds.
	probe, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatalf("refunded window probe failed: %v", err)
	}
	probe.Release(admission.Outcome{Kind: admission.KindCompleted})

	// Now 3 non-refunded starts occurred in this window; 4th must wait for admission_window.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	var ws admission.WaitState
	_, err = g.Acquire(ctx, scopeHex('a'), func(state admission.WaitState) { ws = state })
	if !errors.Is(err, admission.ErrAdmissionTimeout) {
		t.Fatalf("4th start err=%v, want ErrAdmissionTimeout", err)
	}
	if ws.Reason != admission.WaitReasonAdmissionWindow || ws.NextAttemptAt == nil || !ws.NextAttemptAt.Equal(time.Unix(2000, 0).UTC().Add(61*time.Second)) {
		t.Fatalf("unexpected window wait state: %+v", ws)
	}

	// Advancing past 61s opens a fresh window.
	clk.Advance(60 * time.Second)
	l4, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatalf("acquire after window reset failed: %v", err)
	}
	l4.Release(admission.Outcome{Kind: admission.KindCompleted})
}

func TestGateAIMDCooldownSingleProbeAndJitter(t *testing.T) {
	t.Parallel()
	clk := newFakeClock(time.Unix(3000, 0))
	p := admission.DefaultPolicy()
	p.Concurrency = 10
	p.Burst = 5
	p.StartRate = 100
	p.MaximumRate = 200
	p.WindowRequests = 0
	p.RecoveryJitterMS = 500
	g, err := admission.NewGate(p, admission.Options{PoolID: "jitter-pool", Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}

	// Two concurrent dispatches before throttle: one straggler, one triggers 429 Retry-After=10s.
	straggler, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	throttled, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.Advance(100 * time.Millisecond)
	throttled.Release(admission.Outcome{Kind: admission.KindRejected, RetryAfter: 10 * time.Second})

	if snap := g.Snapshot(); !snap.Cooling {
		t.Fatalf("expected Cooling=true after 429: %+v", snap)
	}

	// Straggler completing during cooldown cannot reopen the gate.
	straggler.Release(admission.Outcome{Kind: admission.KindCompleted})
	if snap := g.Snapshot(); !snap.Cooling {
		t.Fatal("straggler completion must not reopen cooldown")
	}

	// Caller before RetryAfter+jitter sees provider_throttled with NextAttemptAt >= base+10s.
	floor := clk.Now().Add(10 * time.Second)
	waitCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	var ws admission.WaitState
	_, err = g.Acquire(waitCtx, scopeHex('b'), func(state admission.WaitState) { ws = state })
	cancel()
	if !errors.Is(err, admission.ErrAdmissionTimeout) || ws.Reason != admission.WaitReasonProviderThrottled || ws.NextAttemptAt == nil {
		t.Fatalf("unexpected cooldown wait state: err=%v state=%+v", err, ws)
	}
	if ws.NextAttemptAt.Before(floor) || ws.NextAttemptAt.After(floor.Add(500*time.Millisecond)) {
		t.Fatalf("jittered NextAttemptAt=%v outside [%v, %v]", ws.NextAttemptAt, floor, floor.Add(500*time.Millisecond))
	}

	// Advance past jittered eligibility: exactly one probe is admitted while second waits.
	clk.Advance(11 * time.Second)
	probe, err := g.Acquire(context.Background(), scopeHex('b'), nil)
	if err != nil {
		t.Fatalf("probe acquire failed: %v", err)
	}
	waitCtx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	_, err = g.Acquire(waitCtx2, scopeHex('c'), nil)
	cancel2()
	if !errors.Is(err, admission.ErrAdmissionTimeout) {
		t.Fatalf("second caller must wait while single probe is in flight: %v", err)
	}

	// Probe completion reopens the gate.
	probe.Release(admission.Outcome{Kind: admission.KindCompleted})
	if snap := g.Snapshot(); snap.Cooling {
		t.Fatal("gate stayed cooling after probe succeeded")
	}
	next, err := g.Acquire(context.Background(), scopeHex('c'), nil)
	if err != nil {
		t.Fatalf("acquire after probe recovery failed: %v", err)
	}
	next.Release(admission.Outcome{Kind: admission.KindCompleted})
}

func TestGateAccountPauseResumeAndDrain(t *testing.T) {
	t.Parallel()
	clk := newFakeClock(time.Unix(4000, 0))
	p := admission.DefaultPolicy()
	p.Concurrency = 4
	p.WindowRequests = 0
	g, err := admission.NewGate(p, admission.Options{PoolID: "pause-pool", Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}

	l, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	l.Release(admission.Outcome{Kind: admission.KindPolicy})
	if snap := g.Snapshot(); !snap.Paused {
		t.Fatal("expected Paused=true after policy failure")
	}

	resumedCh := make(chan *admission.Lease, 1)
	waitSeen := make(chan string, 1)
	go func() {
		lease, err := g.Acquire(context.Background(), scopeHex('b'), func(ws admission.WaitState) {
			select {
			case waitSeen <- ws.Reason:
			default:
			}
		})
		if err == nil {
			resumedCh <- lease
		}
	}()

	select {
	case reason := <-waitSeen:
		if reason != admission.WaitReasonAccountRestricted {
			t.Fatalf("wait reason=%q, want %q", reason, admission.WaitReasonAccountRestricted)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter did not report account_restricted")
	}

	g.Resume()
	select {
	case lease := <-resumedCh:
		lease.Release(admission.Outcome{Kind: admission.KindCompleted})
	case <-time.After(time.Second):
		t.Fatal("waiter did not wake after Resume")
	}

	// Drain rejects queued and subsequent acquisitions cleanly.
	blocker, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Fill remaining slots.
	var blockers []*admission.Lease
	blockers = append(blockers, blocker)
	for i := 0; i < 3; i++ {
		bl, err := g.Acquire(context.Background(), scopeHex('a'), nil)
		if err != nil {
			t.Fatal(err)
		}
		blockers = append(blockers, bl)
	}
	drainErrCh := make(chan error, 1)
	queued := make(chan struct{}, 1)
	go func() {
		_, err := g.Acquire(context.Background(), scopeHex('c'), func(admission.WaitState) {
			select {
			case queued <- struct{}{}:
			default:
			}
		})
		drainErrCh <- err
	}()
	<-queued
	g.Drain()
	if err := <-drainErrCh; !errors.Is(err, admission.ErrDraining) {
		t.Fatalf("queued waiter err=%v, want ErrDraining", err)
	}
	if _, err := g.Acquire(context.Background(), scopeHex('d'), nil); !errors.Is(err, admission.ErrDraining) {
		t.Fatalf("post-drain acquire err=%v, want ErrDraining", err)
	}
	for _, bl := range blockers {
		bl.Release(admission.Outcome{Kind: admission.KindCompleted})
	}
	if snap := g.Snapshot(); snap.Active != 0 || snap.Waiters != 0 {
		t.Fatalf("gate not clean after drain: %+v", snap)
	}
}

func TestGatePerScopeRoundRobinFairnessAndOnWaitOutsideLock(t *testing.T) {
	t.Parallel()
	clk := newFakeClock(time.Unix(5000, 0))
	p := admission.DefaultPolicy()
	p.Concurrency = 1
	p.Burst = 200
	p.WindowRequests = 0
	g, err := admission.NewGate(p, admission.Options{PoolID: "rr-pool", Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}

	// Scope A holds the sole slot.
	holder, err := g.Acquire(context.Background(), scopeHex('a'), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Queue 20 Scope A waiters (verifying OnWait can call g.Snapshot without deadlocking).
	const scopeAWaiters = 20
	var readyA sync.WaitGroup
	readyA.Add(scopeAWaiters)
	granted := make(chan string, scopeAWaiters+1)
	for i := 0; i < scopeAWaiters; i++ {
		go func() {
			var once sync.Once
			lease, err := g.Acquire(context.Background(), scopeHex('a'), func(admission.WaitState) {
				_ = g.Snapshot() // Must not deadlock (proves OnWait runs outside Gate.mu).
				once.Do(readyA.Done)
			})
			if err != nil {
				return
			}
			granted <- "A"
			lease.Release(admission.Outcome{Kind: admission.KindCompleted})
		}()
	}
	readyA.Wait()

	// Now queue 1 Scope B waiter behind all Scope A waiters.
	readyB := make(chan struct{})
	go func() {
		var once sync.Once
		lease, err := g.Acquire(context.Background(), scopeHex('b'), func(admission.WaitState) {
			_ = g.Snapshot()
			once.Do(func() { close(readyB) })
		})
		if err != nil {
			return
		}
		granted <- "B"
		lease.Release(admission.Outcome{Kind: admission.KindCompleted})
	}()
	<-readyB

	// Release holder: Scope B must be granted first or second (round-robin), never starved until #21.
	holder.Release(admission.Outcome{Kind: admission.KindCompleted})
	seenBAt := -1
	for i := 1; i <= scopeAWaiters+1; i++ {
		select {
		case who := <-granted:
			if who == "B" {
				seenBAt = i
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for grant %d", i)
		}
	}
	if seenBAt < 1 || seenBAt > 2 {
		t.Fatalf("Scope B granted at position %d, want 1 or 2 under round-robin", seenBAt)
	}
}

func TestGateTenThousandAcquisitionsContention(t *testing.T) {
	t.Parallel()
	clk := newFakeClock(time.Unix(6000, 0))
	p := admission.DefaultPolicy()
	p.Concurrency = 128
	p.Burst = 1000
	p.StartRate = 1000
	p.MaximumRate = 1000
	p.WindowRequests = 0
	g, err := admission.NewGate(p, admission.Options{PoolID: "race-pool", Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}

	// Pin 1 unreleased lease throughout the entire 10,000-acquisition burst.
	pinned, err := g.Acquire(context.Background(), scopeHex('0'), nil)
	if err != nil {
		t.Fatal(err)
	}

	const total = 10_000
	const workers = 160
	var active atomic.Int64
	active.Store(1) // pinned lease
	var peak atomic.Int64
	peak.Store(1)
	var completed atomic.Int64

	work := make(chan int, total)
	for i := 0; i < total; i++ {
		work <- i
	}
	close(work)

	var wg sync.WaitGroup
	scopes := []string{scopeHex('1'), scopeHex('2'), scopeHex('3'), scopeHex('4')}
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for item := range work {
				lease, err := g.Acquire(context.Background(), scopes[item%len(scopes)], nil)
				if err != nil {
					t.Errorf("worker %d acquire failed: %v", id, err)
					return
				}
				cur := active.Add(1)
				for old := peak.Load(); cur > old && !peak.CompareAndSwap(old, cur); old = peak.Load() {
				}
				if cur > 128 {
					t.Errorf("peak active exceeded 128: %d", cur)
				}
				active.Add(-1)
				if !lease.Release(admission.Outcome{Kind: admission.KindCompleted}) {
					t.Errorf("lease release returned false")
				}
				completed.Add(1)
			}
		}(w)
	}
	// Advance fake clock periodically in case pacing interval triggers.
	stopClock := make(chan struct{})
	go func() {
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopClock:
				return
			case <-ticker.C:
				clk.Advance(10 * time.Millisecond)
			}
		}
	}()
	wg.Wait()
	close(stopClock)

	if completed.Load() != total {
		t.Fatalf("completed=%d, want %d", completed.Load(), total)
	}
	if peak.Load() > 128 {
		t.Fatalf("peak_in_flight=%d > 128", peak.Load())
	}
	if snap := g.Snapshot(); snap.Active != 1 {
		t.Fatalf("active=%d, want 1 (pinned lease)", snap.Active)
	}
	if !pinned.Release(admission.Outcome{Kind: admission.KindUnconfirmed}) {
		t.Fatal("failed to release pinned lease")
	}
	if snap := g.Snapshot(); snap.Active != 0 {
		t.Fatalf("active=%d after releasing pinned lease, want 0", snap.Active)
	}
	t.Logf("EVAL-010 unit contention: completed=%d peak_in_flight=%d isolated_capacity=127", completed.Load(), peak.Load())
}
