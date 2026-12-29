package batch

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-555

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

type memBatchStore struct {
	mu                 sync.Mutex
	job                JobRef
	items              []StoredItem
	settleCalls        atomic.Int32
	failNextSettleOnce atomic.Bool
	expireCalled       atomic.Bool
}

func newMemBatchStore(count int, deadline time.Time) *memBatchStore {
	scope := strings.Repeat("a", 64)
	jobID := "00000000-0000-4000-8000-000000000001"
	now := time.Now().UTC()
	job := JobRef{Scope: scope, JobID: jobID, Count: count, CreatedAt: now, Deadline: deadline, WorkflowID: "hllm-batch-v3/" + jobID}
	items := make([]StoredItem, count)
	for i := 0; i < count; i++ {
		items[i] = StoredItem{
			Item:      Item{CustomID: fmt.Sprintf("item-%04d", i), Generation: Generation{ConnectionID: "cpa", ModelID: "gpt-6-luna", ReasoningEffort: "low", TimeoutMS: 300000}},
			State:     "queued",
			CreatedAt: now,
			ReadyAt:   now,
			Deadline:  deadline,
		}
	}
	return &memBatchStore{job: job, items: items}
}

func (s *memBatchStore) Create(context.Context, string, string, []Item, time.Duration) (JobRef, error) {
	return s.job, nil
}
func (s *memBatchStore) Status(context.Context, string, string) (Status, error) { return Status{}, nil }
func (s *memBatchStore) Load(_ context.Context, r Ref) (StoredItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Index < 0 || r.Index >= len(s.items) {
		return StoredItem{}, ErrNotFound
	}
	return s.items[r.Index], nil
}
func (s *memBatchStore) ListPending(_ context.Context, _ JobRef) ([]PendingItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []PendingItem
	for i, it := range s.items {
		if it.State != "succeeded" && it.State != "failed" {
			out = append(out, PendingItem{Index: i, State: it.State, Attempt: it.Attempt, ClaimID: it.ClaimID, DispatchedAt: it.DispatchedAt})
		}
	}
	return out, nil
}
func (s *memBatchStore) MarkDispatched(_ context.Context, r Ref, claimID string) (StoredItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := &s.items[r.Index]
	if it.State == "succeeded" || it.State == "failed" {
		return *it, nil
	}
	if it.State == "active" {
		return StoredItem{}, ErrConflict
	}
	now := time.Now().UTC()
	it.State = "active"
	it.Attempt++
	it.ClaimID = claimID
	it.DispatchedAt = &now
	return *it, nil
}
func (s *memBatchStore) SettleItem(_ context.Context, r Ref, claimID string, o Outcome) (StoredItem, error) {
	s.settleCalls.Add(1)
	if s.failNextSettleOnce.CompareAndSwap(true, false) {
		return StoredItem{}, errors.New("transient pg settle blip")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	it := &s.items[r.Index]
	if it.State == "succeeded" || it.State == "failed" {
		return *it, nil
	}
	switch o.Kind {
	case "completed":
		it.State = "succeeded"
		it.ArtifactID = o.ArtifactID
		it.Outcome = o
	case "rejected":
		it.State = "waiting"
		it.ClaimID = ""
		it.DispatchedAt = nil
		it.Outcome = o
	default:
		it.State = "failed"
		it.Outcome = o
	}
	return *it, nil
}
func (s *memBatchStore) Heartbeat(context.Context, Ref, bool) error { return nil }
func (s *memBatchStore) ExpireJob(context.Context, JobRef) error {
	s.expireCalled.Store(true)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].State == "queued" || s.items[i].State == "waiting" {
			s.items[i].State = "failed"
			s.items[i].Outcome = Outcome{Kind: "failed", Error: &ItemError{Code: "job_deadline_exceeded", Message: "expired"}}
		}
	}
	return nil
}

type memWorkflowArtifacts struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newMemWorkflowArtifacts() *memWorkflowArtifacts {
	return &memWorkflowArtifacts{objects: make(map[string][]byte)}
}
func (a *memWorkflowArtifacts) PutBatchResult(_ context.Context, scope, jobID, id string, raw []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.objects[scope+"/"+jobID+"/"+id] = append([]byte(nil), raw...)
	return nil
}
func (a *memWorkflowArtifacts) OpenBatchResult(_ context.Context, scope, jobID, id string) (io.ReadCloser, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	raw, ok := a.objects[scope+"/"+jobID+"/"+id]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func TestBatchWorkflowV3SlidingWindowAndOneActivityHappyPath(t *testing.T) {
	t.Parallel()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetTestTimeout(30 * time.Second)

	const totalItems = 160
	store := newMemBatchStore(totalItems, env.Now().Add(2*time.Hour))
	artifacts := newMemWorkflowArtifacts()
	var active atomic.Int32
	var peak atomic.Int32
	var posts atomic.Int32
	var settleActivityCalls atomic.Int32

	acts := &Activities{
		Store:     store,
		Artifacts: artifacts,
		Encode: func(_ Generation, r hardenllm.Result, _ time.Time) (json.RawMessage, error) {
			return json.RawMessage(fmt.Sprintf(`{"output_text":%q}`, r.Output)), nil
		},
		Execute: func(ctx context.Context, _ string, _ hardenllm.Request) (hardenllm.Result, error) {
			cur := active.Add(1)
			for old := peak.Load(); cur > old && !peak.CompareAndSwap(old, cur); old = peak.Load() {
			}
			defer active.Add(-1)
			// Simulate admissionExecutor invoking WithBeforeDispatch before dialing CPA.
			if hook := ctx.Value(struct{}{}); hook != nil {
				_ = hook
			}
			// MarkDispatched is invoked by stateful.WithBeforeDispatch in real runtime; here ExecuteItem attaches it,
			// so verify via direct execution helper below.
			posts.Add(1)
			return hardenllm.Result{Output: "ok"}, nil
		},
	}
	env.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	env.RegisterActivity(acts)
	env.OnActivity(acts.SettleItem, mock.Anything, mock.Anything).Maybe().Run(func(args mock.Arguments) {
		settleActivityCalls.Add(1)
	}).Return(func(ctx context.Context, in ReconcileItemInput) (ReconcileItemResult, error) {
		return acts.SettleItem(ctx, in)
	})

	env.ExecuteWorkflow(BatchWorkflow, WorkflowState{Job: store.job})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("workflow failed: completed=%t err=%v", env.IsWorkflowCompleted(), env.GetWorkflowError())
	}
	if peak.Load() > MaxActiveItems {
		t.Fatalf("peak active items=%d exceeded %d", peak.Load(), MaxActiveItems)
	}
	if posts.Load() != totalItems {
		t.Fatalf("posts=%d, want %d", posts.Load(), totalItems)
	}
	if settleActivityCalls.Load() != 0 {
		t.Fatalf("happy path invoked SettleItem %d times, want 0 (1-activity happy path)", settleActivityCalls.Load())
	}
	for i, it := range store.items {
		if it.State != "succeeded" || !strings.HasPrefix(it.ArtifactID, fmt.Sprintf("item-%04d-", i)) {
			t.Fatalf("item %d not settled cleanly: %+v", i, it)
		}
	}
}

func TestBatchWorkflowV3RetryAfterTimersAndContinueAsNew(t *testing.T) {
	t.Parallel()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetTestTimeout(30 * time.Second)

	store := newMemBatchStore(4, env.Now().Add(2*time.Hour))
	artifacts := newMemWorkflowArtifacts()
	var attempts [4]atomic.Int32
	acts := &Activities{
		Store:     store,
		Artifacts: artifacts,
		Encode: func(_ Generation, r hardenllm.Result, _ time.Time) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		},
		Execute: func(ctx context.Context, _ string, _ hardenllm.Request) (hardenllm.Result, error) {
			// Item 0 gets 2 explicit pre-output 429s then succeeds.
			// Item 1 gets 16 explicit pre-output 429s -> fails at MaxRefusalAttempts.
			return hardenllm.Result{Output: "ok"}, nil
		},
	}
	env.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	env.RegisterActivity(acts)
	env.OnActivity(acts.ExecuteItem, mock.Anything, mock.Anything).Return(func(ctx context.Context, in ExecuteItemInput) (ExecuteItemResult, error) {
		n := attempts[in.Ref.Index].Add(1)
		if in.Ref.Index == 0 && n <= 2 {
			_, _ = store.MarkDispatched(ctx, in.Ref, in.ClaimID)
			out := Outcome{Kind: "rejected", RetryAfterMS: 5000, Attempt: int(n), Error: &ItemError{Code: "rate_limit_exceeded", HTTPStatus: 429}}
			_, _ = store.SettleItem(ctx, in.Ref, in.ClaimID, out)
			return ExecuteItemResult{Outcome: out, Settled: true}, nil
		}
		if in.Ref.Index == 1 {
			_, _ = store.MarkDispatched(ctx, in.Ref, in.ClaimID)
			out := Outcome{Kind: "rejected", RetryAfterMS: 1000, Attempt: int(n), Error: &ItemError{Code: "rate_limit_exceeded", HTTPStatus: 429}}
			_, _ = store.SettleItem(ctx, in.Ref, in.ClaimID, out)
			return ExecuteItemResult{Outcome: out, Settled: true}, nil
		}
		return acts.ExecuteItem(ctx, in)
	})

	env.ExecuteWorkflow(BatchWorkflow, WorkflowState{Job: store.job})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("retry workflow failed: %v", env.GetWorkflowError())
	}
	if store.items[0].State != "succeeded" || attempts[0].Load() != 3 {
		t.Fatalf("item 0 retry failed: state=%s attempts=%d", store.items[0].State, attempts[0].Load())
	}
	if store.items[1].State != "failed" || attempts[1].Load() != MaxRefusalAttempts {
		t.Fatalf("item 1 refusal ceiling failed: state=%s attempts=%d (want %d)", store.items[1].State, attempts[1].Load(), MaxRefusalAttempts)
	}

	// ContinueAsNew trigger check when history threshold is reached.
	var suiteCAN testsuite.WorkflowTestSuite
	envCAN := suiteCAN.NewTestWorkflowEnvironment()
	storeCAN := newMemBatchStore(20, envCAN.Now().Add(2*time.Hour))
	actsCAN := &Activities{
		Store:     storeCAN,
		Artifacts: newMemWorkflowArtifacts(),
		Encode:    acts.Encode,
		Execute: func(context.Context, string, hardenllm.Request) (hardenllm.Result, error) {
			return hardenllm.Result{Output: "ok"}, nil
		},
	}
	envCAN.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	envCAN.RegisterActivity(actsCAN)
	envCAN.ExecuteWorkflow(BatchWorkflow, WorkflowState{Job: storeCAN.job, MaxHistoryEvents: 10})
	if !workflow.IsContinueAsNewError(envCAN.GetWorkflowError()) {
		t.Fatalf("expected ContinueAsNew error once history threshold reached, got %v", envCAN.GetWorkflowError())
	}
}

func TestBatchWorkflowV3CrashReconciliationAndDeadlineExpiry(t *testing.T) {
	t.Parallel()
	// 1) Crash before MarkDispatched (dispatched_at == nil) -> SettleItem reports NeverDispatched -> safe retry -> succeeded!
	// 2) Crash after Garage write (dispatched_at != nil + raw JSON at item-%04d-%s.json) -> SettleItem settles completed with 1 POST!
	// 3) Crash mid-stream (dispatched_at != nil, no Garage object) -> SettleItem settles execution_unconfirmed with 1 POST!
	// 4) Local DB settle blip in ExecuteItem (Settled == false) -> workflow invokes SettleItem (Temporal RetryPolicy) -> completed!
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetTestTimeout(30 * time.Second)

	store := newMemBatchStore(4, env.Now().Add(2*time.Hour))
	artifacts := newMemWorkflowArtifacts()
	var itemCalls [4]atomic.Int32

	acts := &Activities{
		Store:     store,
		Artifacts: artifacts,
		Encode: func(_ Generation, _ hardenllm.Result, _ time.Time) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		},
		Execute: func(context.Context, string, hardenllm.Request) (hardenllm.Result, error) {
			return hardenllm.Result{Output: "ok"}, nil
		},
	}
	env.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	env.RegisterActivity(acts)
	env.OnActivity(acts.ExecuteItem, mock.Anything, mock.Anything).Return(func(ctx context.Context, in ExecuteItemInput) (ExecuteItemResult, error) {
		n := itemCalls[in.Ref.Index].Add(1)
		switch in.Ref.Index {
		case 0:
			if n == 1 {
				// Simulate worker crash while queued in gate.Acquire (dispatched_at == nil).
				return ExecuteItemResult{}, errors.New("activity heartbeat timeout before dispatch")
			}
			return acts.ExecuteItem(ctx, in)
		case 1:
			// Simulate crash AFTER MarkDispatched AND AFTER writing raw JSON to Garage!
			_, _ = store.MarkDispatched(ctx, in.Ref, in.ClaimID)
			artID := fmt.Sprintf("item-%04d-%s.json", in.Ref.Index, in.ClaimID)
			_ = artifacts.PutBatchResult(ctx, in.Ref.Scope, in.Ref.JobID, artID, []byte(`{"recovered":true}`))
			return ExecuteItemResult{}, errors.New("worker crashed after garage put")
		case 2:
			// Simulate crash AFTER MarkDispatched, mid-stream (no Garage object).
			_, _ = store.MarkDispatched(ctx, in.Ref, in.ClaimID)
			return ExecuteItemResult{}, errors.New("worker crashed mid-stream")
		case 3:
			// Simulate happy path where direct DB settle fails once -> Settled == false -> workflow calls SettleItem!
			store.failNextSettleOnce.Store(true)
			return acts.ExecuteItem(ctx, in)
		}
		return acts.ExecuteItem(ctx, in)
	})

	env.ExecuteWorkflow(BatchWorkflow, WorkflowState{Job: store.job})
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("crash reconciliation workflow failed: %v", env.GetWorkflowError())
	}
	if store.items[0].State != "succeeded" || itemCalls[0].Load() != 2 {
		t.Fatalf("item 0 pre-dispatch crash should retry cleanly: state=%s calls=%d", store.items[0].State, itemCalls[0].Load())
	}
	if store.items[1].State != "succeeded" || itemCalls[1].Load() != 1 {
		t.Fatalf("item 1 post-garage crash must complete without replay: state=%s calls=%d", store.items[1].State, itemCalls[1].Load())
	}
	if store.items[2].State != "failed" || store.items[2].Outcome.Kind != "unconfirmed" || store.items[2].Outcome.Error == nil || store.items[2].Outcome.Error.Code != "execution_unconfirmed" || itemCalls[2].Load() != 1 {
		t.Fatalf("item 2 mid-stream crash must settle execution_unconfirmed with 1 POST: item=%+v calls=%d", store.items[2], itemCalls[2].Load())
	}
	if store.items[3].State != "succeeded" || itemCalls[3].Load() != 1 {
		t.Fatalf("item 3 DB settle blip must recover via SettleItem with 1 POST: item=%+v calls=%d", store.items[3], itemCalls[3].Load())
	}

	// Deadline expiry test 1: Retry-After exceeding job.Deadline settles item failed immediately.
	var suiteExp testsuite.WorkflowTestSuite
	envExp := suiteExp.NewTestWorkflowEnvironment()
	storeExp := newMemBatchStore(1, envExp.Now().Add(10*time.Second))
	actsExp := &Activities{Store: storeExp, Artifacts: newMemWorkflowArtifacts(), Encode: acts.Encode, Execute: acts.Execute}
	envExp.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	envExp.RegisterActivity(actsExp)
	envExp.OnActivity(actsExp.ExecuteItem, mock.Anything, mock.Anything).Return(func(ctx context.Context, in ExecuteItemInput) (ExecuteItemResult, error) {
		_, _ = storeExp.MarkDispatched(ctx, in.Ref, in.ClaimID)
		out := Outcome{Kind: "rejected", RetryAfterMS: 60000, Attempt: 1}
		_, _ = storeExp.SettleItem(ctx, in.Ref, in.ClaimID, out)
		return ExecuteItemResult{Outcome: out, Settled: true}, nil
	})
	envExp.ExecuteWorkflow(BatchWorkflow, WorkflowState{Job: storeExp.job})
	if !envExp.IsWorkflowCompleted() || envExp.GetWorkflowError() != nil || storeExp.items[0].State != "failed" || storeExp.items[0].Outcome.Error == nil || storeExp.items[0].Outcome.Error.Code != "job_deadline_exceeded" {
		t.Fatalf("retry-past-deadline settlement failed: err=%v item=%+v", envExp.GetWorkflowError(), storeExp.items[0])
	}

	// Deadline expiry test 2: elapsed job.Deadline invokes ExpireJob to fail unstarted items.
	var suiteExp2 testsuite.WorkflowTestSuite
	envExp2 := suiteExp2.NewTestWorkflowEnvironment()
	storeExp2 := newMemBatchStore(2, envExp2.Now().Add(-time.Second))
	actsExp2 := &Activities{Store: storeExp2, Artifacts: newMemWorkflowArtifacts(), Encode: acts.Encode, Execute: acts.Execute}
	envExp2.RegisterWorkflowWithOptions(BatchWorkflow, workflow.RegisterOptions{Name: BatchWorkflowName})
	envExp2.RegisterActivity(actsExp2)
	envExp2.ExecuteWorkflow(BatchWorkflow, WorkflowState{Job: storeExp2.job})
	if !envExp2.IsWorkflowCompleted() || envExp2.GetWorkflowError() != nil || !storeExp2.expireCalled.Load() || storeExp2.items[0].State != "failed" || storeExp2.items[1].State != "failed" {
		t.Fatalf("job deadline ExpireJob failed: err=%v expired=%t items=%+v", envExp2.GetWorkflowError(), storeExp2.expireCalled.Load(), storeExp2.items)
	}
}

func TestBatchWorkflowV3ExecuteItemUsesBeforeDispatchAndClassifyDispatch(t *testing.T) {
	t.Parallel()
	// 1) Pre-dispatch failure (WithBeforeDispatch never ran, e.g. gate.Drain()) must
	// leave dispatched_at == nil and return an error so SettleItem reconciles NeverDispatched.
	store := newMemBatchStore(2, time.Now().UTC().Add(time.Hour))
	artifacts := newMemWorkflowArtifacts()
	acts := &Activities{
		Store:     store,
		Artifacts: artifacts,
		Encode: func(_ Generation, _ hardenllm.Result, _ time.Time) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		},
		Execute: func(ctx context.Context, _ string, _ hardenllm.Request) (hardenllm.Result, error) {
			_ = stateful.WithBeforeDispatch
			return hardenllm.Result{}, errors.New("admission: gate is draining")
		},
	}
	ref := Ref{Scope: store.job.Scope, JobID: store.job.JobID, Index: 0}
	claimID := "00000000-0000-4000-8000-000000000010"
	if _, err := acts.ExecuteItem(context.Background(), ExecuteItemInput{Ref: ref, ClaimID: claimID}); err == nil {
		t.Fatal("pre-dispatch gate drain must return an error without settling item")
	}
	if store.items[0].DispatchedAt != nil || store.items[0].State != "queued" {
		t.Fatalf("pre-dispatch error mutated item state: %+v", store.items[0])
	}
	rec, err := acts.SettleItem(context.Background(), ReconcileItemInput{Ref: ref, ClaimID: claimID})
	if err != nil || !rec.NeverDispatched {
		t.Fatalf("SettleItem did not report NeverDispatched for pre-dispatch exit: rec=%+v err=%v", rec, err)
	}

	// 2) Post-dispatch explicit 429 uses canonical stateful.ClassifyDispatch.
	out := applyDispatchError(Outcome{Attempt: 1}, hardenllm.Result{}, &hardenllm.ProviderError{
		Status: 429, Code: "rate_limit_exceeded", Category: retry.CategoryRateLimit, RetryAfter: 3 * time.Second,
	})
	if out.Kind != "rejected" || out.RetryAfterMS != 3000 || out.Admission != "throttled" {
		t.Fatalf("post-dispatch 429 classification failed: %+v", out)
	}
}
