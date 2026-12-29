package batch

import (
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type WorkflowState struct {
	Job              JobRef
	RetryReadyAt     map[int]time.Time
	MaxHistoryEvents int
}

func claimIDForAttempt(jobID string, itemIndex, attempt int) string {
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte(fmt.Sprintf("%s:%d:%d", jobID, itemIndex, attempt))).String()
}

// BatchWorkflow orchestrates HLLMBatchJobV3 with a <=128 sliding window,
// 1-activity happy path, native Retry-After/deadline timers, ContinueAsNew
// below 4,000 history events, and crash reconciliation via SettleItem.
func BatchWorkflow(ctx workflow.Context, input WorkflowState) error {
	job := input.Job
	maxEvents := input.MaxHistoryEvents
	if maxEvents <= 0 {
		maxEvents = MaxHistoryEvents
	}
	metaCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: time.Second, BackoffCoefficient: 2, MaximumInterval: 30 * time.Second, MaximumAttempts: 10},
	})
	execCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 360 * time.Second,
		HeartbeatTimeout:    30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 1},
	})

	var pending []PendingItem
	var a *Activities
	if err := workflow.ExecuteActivity(metaCtx, a.ListPending, job).Get(ctx, &pending); err != nil {
		return err
	}
	if len(pending) == 0 {
		return nil
	}

	eventsEst := 3
	now := workflow.Now(ctx)
	attempts := make(map[int]int, len(pending))
	activeClaims := make(map[int]string, len(pending))
	retryAt := make(map[int]time.Time)
	var readyQueue, reconcileQueue []int

	for _, p := range pending {
		attempts[p.Index] = p.Attempt
		if p.State == "active" {
			activeClaims[p.Index] = p.ClaimID
			reconcileQueue = append(reconcileQueue, p.Index)
			continue
		}
		if t, ok := input.RetryReadyAt[p.Index]; ok && t.After(now) {
			retryAt[p.Index] = t
		} else {
			readyQueue = append(readyQueue, p.Index)
		}
	}

	timerCtx, cancelTimers := workflow.WithCancel(ctx)
	defer cancelTimers()
	selector := workflow.NewSelector(ctx)
	expired := !now.Before(job.Deadline)
	if !expired {
		eventsEst += 2
		selector.AddFuture(workflow.NewTimer(timerCtx, job.Deadline.Sub(now)), func(f workflow.Future) {
			if f.Get(ctx, nil) == nil {
				expired = true
			}
		})
	}

	activeCount := 0
	pendingTimers := 0
	rollingOver := false
	var fatalErr error

	scheduleRetryTimer := func(idx int, at time.Time) {
		retryAt[idx] = at
		delay := max(time.Millisecond, at.Sub(workflow.Now(ctx)))
		pendingTimers++
		eventsEst += 2
		selector.AddFuture(workflow.NewTimer(timerCtx, delay), func(f workflow.Future) {
			pendingTimers--
			if f.Get(ctx, nil) == nil {
				delete(retryAt, idx)
				if !expired {
					readyQueue = append(readyQueue, idx)
				}
			}
		})
	}

	// Arm carried retry timers in deterministic item-index order.
	delayedIndices := make([]int, 0, len(retryAt))
	for idx := range retryAt {
		delayedIndices = append(delayedIndices, idx)
	}
	sort.Ints(delayedIndices)
	for _, idx := range delayedIndices {
		if !expired && retryAt[idx].Before(job.Deadline) {
			scheduleRetryTimer(idx, retryAt[idx])
		} else {
			delete(retryAt, idx)
		}
	}

	var launchReconcile func(idx int, claimID string, terminal *Outcome)
	handleRejected := func(idx int, out Outcome) {
		attempts[idx] = max(attempts[idx], out.Attempt)
		if expired {
			return
		}
		if attempts[idx] >= MaxRefusalAttempts {
			term := Outcome{
				Kind: "failed", Attempt: attempts[idx],
				Error: &ItemError{Code: "rate_limit_exceeded", HTTPStatus: 429, Message: "Maximum quota refusal attempts reached."},
			}
			launchReconcile(idx, activeClaims[idx], &term)
			return
		}
		delay := max(time.Second, time.Duration(out.RetryAfterMS)*time.Millisecond)
		nextAt := workflow.Now(ctx).Add(delay)
		if !nextAt.Before(job.Deadline) {
			term := Outcome{
				Kind: "failed", Attempt: attempts[idx],
				Error: &ItemError{Code: "job_deadline_exceeded", Message: "Retry delay exceeded the job deadline."},
			}
			launchReconcile(idx, activeClaims[idx], &term)
			return
		}
		scheduleRetryTimer(idx, nextAt)
	}

	launchReconcile = func(idx int, claimID string, terminal *Outcome) {
		activeCount++
		eventsEst += 5
		ref := Ref{Scope: job.Scope, JobID: job.JobID, Index: idx}
		fut := workflow.ExecuteActivity(metaCtx, a.SettleItem, ReconcileItemInput{Ref: ref, ClaimID: claimID, Terminal: terminal})
		selector.AddFuture(fut, func(f workflow.Future) {
			activeCount--
			var rec ReconcileItemResult
			if err := f.Get(ctx, &rec); err != nil {
				fatalErr = err
				return
			}
			if rec.NeverDispatched && !expired {
				readyQueue = append(readyQueue, idx)
				return
			}
			if rec.Outcome.Kind == "rejected" {
				handleRejected(idx, rec.Outcome)
			}
		})
	}

	launchExecute := func(idx int) {
		nextAttempt := attempts[idx] + 1
		attempts[idx] = nextAttempt
		claimID := claimIDForAttempt(job.JobID, idx, nextAttempt)
		activeClaims[idx] = claimID
		activeCount++
		eventsEst += 5
		ref := Ref{Scope: job.Scope, JobID: job.JobID, Index: idx}
		fut := workflow.ExecuteActivity(execCtx, a.ExecuteItem, ExecuteItemInput{Ref: ref, ClaimID: claimID})
		selector.AddFuture(fut, func(f workflow.Future) {
			activeCount--
			var res ExecuteItemResult
			err := f.Get(ctx, &res)
			if err != nil {
				launchReconcile(idx, claimID, nil)
				return
			}
			if !res.Settled {
				out := res.Outcome
				launchReconcile(idx, claimID, &out)
				return
			}
			if res.Outcome.Kind == "rejected" {
				handleRejected(idx, res.Outcome)
			}
		})
	}

	rolloverLimit := maxEvents
	if rolloverLimit > MaxActiveItems*6 {
		rolloverLimit -= MaxActiveItems * 6
	}
	shouldContinueAsNew := func() bool {
		info := workflow.GetInfo(ctx)
		return info.GetCurrentHistoryLength() >= rolloverLimit || info.GetContinueAsNewSuggested() || eventsEst >= rolloverLimit
	}

	for {
		if fatalErr != nil {
			return fatalErr
		}
		if !expired && !rollingOver {
			for len(reconcileQueue) > 0 && activeCount < MaxActiveItems {
				idx := reconcileQueue[0]
				reconcileQueue = reconcileQueue[1:]
				launchReconcile(idx, activeClaims[idx], nil)
			}
			for len(readyQueue) > 0 && activeCount < MaxActiveItems {
				if shouldContinueAsNew() {
					rollingOver = true
					break
				}
				idx := readyQueue[0]
				readyQueue = readyQueue[1:]
				launchExecute(idx)
			}
		}
		if expired {
			if activeCount == 0 {
				cancelTimers()
				return workflow.ExecuteActivity(metaCtx, a.ExpireJob, job).Get(ctx, nil)
			}
		} else if rollingOver {
			if activeCount == 0 {
				cancelTimers()
				return workflow.NewContinueAsNewError(ctx, BatchWorkflow, WorkflowState{
					Job: job, RetryReadyAt: retryAt, MaxHistoryEvents: input.MaxHistoryEvents,
				})
			}
		} else if activeCount == 0 && len(readyQueue) == 0 && len(reconcileQueue) == 0 && pendingTimers == 0 {
			cancelTimers()
			return nil
		}
		selector.Select(ctx)
	}
}
