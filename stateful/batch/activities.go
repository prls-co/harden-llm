package batch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/stateful"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
)

type TemporalStarter struct {
	Client    client.Client
	TaskQueue string
}

func (t TemporalStarter) Start(ctx context.Context, j JobRef) error {
	_, err := t.Client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                    j.WorkflowID,
		TaskQueue:             t.TaskQueue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}, BatchWorkflowName, WorkflowState{Job: j})
	var duplicate *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(err, &duplicate) {
		return nil
	}
	return err
}

type Activities struct {
	Store       Store
	Artifacts   Artifacts
	Execute     Executor
	Encode      Encoder
	Logger      *slog.Logger
	StopTimeout time.Duration // 0 defaults to MaximumGenerationBudget+15s; <0 disables graceful drain wait for crash tests
}

type ExecuteItemInput struct {
	Ref     Ref
	ClaimID string
}
type ExecuteItemResult struct {
	Outcome Outcome
	Settled bool
}
type ReconcileItemInput struct {
	Ref      Ref
	ClaimID  string
	Terminal *Outcome
}
type ReconcileItemResult struct {
	Outcome         Outcome
	NeverDispatched bool
}

var safeErrorCode = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (a *Activities) ListPending(ctx context.Context, j JobRef) ([]PendingItem, error) {
	return a.Store.ListPending(ctx, j)
}

func (a *Activities) ExpireJob(ctx context.Context, j JobRef) error {
	return a.Store.ExpireJob(ctx, j)
}

func safeHeartbeat(ctx context.Context, details any) {
	defer func() { _ = recover() }()
	activity.RecordHeartbeat(ctx, details)
}

// ExecuteItem runs at-most-once inference through stateful.Service with
// WithBeforeDispatch fencing MarkDispatched after gate.Acquire, writes raw JSON
// to Garage (item-%04d-%s.json), and settles directly on the happy path.
func (a *Activities) ExecuteItem(ctx context.Context, in ExecuteItemInput) (ExecuteItemResult, error) {
	started := time.Now()
	item, err := a.Store.Load(ctx, in.Ref)
	if err != nil {
		return ExecuteItemResult{}, err
	}
	if item.State == "succeeded" || item.State == "failed" {
		return ExecuteItemResult{Outcome: item.Outcome, Settled: true}, nil
	}
	out := Outcome{Kind: "failed", Attempt: item.Attempt + 1, QueueMS: max(0, started.Sub(item.ReadyAt).Milliseconds())}
	if !started.Before(item.Deadline) {
		out.Error = &ItemError{Code: "job_deadline_exceeded", Message: "The job deadline expired."}
		_, settleErr := a.Store.SettleItem(ctx, in.Ref, in.ClaimID, out)
		return ExecuteItemResult{Outcome: out, Settled: settleErr == nil}, nil
	}
	providerTimeout := generationBudget(item.Item.Generation)
	if providerTimeout <= 0 {
		out.Error = &ItemError{Code: "invalid_generation_budget", Message: "The stored generation budget is invalid."}
		_, settleErr := a.Store.SettleItem(ctx, in.Ref, in.ClaimID, out)
		return ExecuteItemResult{Outcome: out, Settled: settleErr == nil}, nil
	}
	callCtx, cancel := generationContext(ctx, item.Item.Generation, item.Deadline)
	defer cancel()
	out.GenerationBudgetMS = providerTimeout.Milliseconds()
	deadline, _ := callCtx.Deadline()
	out.GenerationDeadline = &deadline

	var markErr error
	dispatched := false
	callCtx = stateful.WithBeforeDispatch(callCtx, func(hookCtx context.Context) error {
		updated, e := a.Store.MarkDispatched(hookCtx, in.Ref, in.ClaimID)
		if e != nil {
			markErr = e
			return e
		}
		if updated.State == "succeeded" || updated.State == "failed" {
			item = updated
			markErr = ErrConflict
			return ErrConflict
		}
		item = updated
		out.Attempt = updated.Attempt
		dispatched = true
		return nil
	})

	progress := make(chan hardenllm.ProgressEvent, 8)
	req := item.Item.Generation.Request()
	req.Origin = hardenllm.Origin{Client: "harden-llm-batch", JobID: in.Ref.JobID}
	req.Progress = progress
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		var bytes int64
		changed := false
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case p := <-progress:
				if p.ReceivedBytes > bytes {
					bytes, changed = p.ReceivedBytes, true
				}
			case <-ticker.C:
				safeHeartbeat(ctx, map[string]any{"jobId": in.Ref.JobID, "item": in.Ref.Index, "receivedBytes": bytes})
				_ = a.Store.Heartbeat(ctx, in.Ref, changed)
				changed = false
			}
		}
	}()

	providerStarted := time.Now()
	at := providerStarted.UTC()
	out.StartedAt = &at
	result, callErr := a.Execute(callCtx, in.Ref.Scope, req)
	finished := time.Now().UTC()
	out.FinishedAt, out.DurationMS = &finished, time.Since(providerStarted).Milliseconds()

	if markErr != nil {
		if item.State == "succeeded" || item.State == "failed" {
			return ExecuteItemResult{Outcome: item.Outcome, Settled: true}, nil
		}
		return ExecuteItemResult{}, markErr
	}
	if !dispatched && callErr != nil {
		return ExecuteItemResult{}, callErr
	}
	for _, attempt := range result.Attempts {
		if attempt.Stream != nil {
			out.FirstOutputMS, out.HeadersMS, out.ProviderRequestID = attempt.Stream.FirstOutputMs, attempt.Stream.HeadersMs, attempt.Stream.CorrelationID
		}
	}
	if u := result.Accounting.Provider.Usage; u.Status == "complete" {
		out.InputTokens, out.OutputTokens, out.ReasoningTokens, out.CachedInputTokens = &u.PromptTokens, &u.CompletionTokens, &u.ReasoningTokens, &u.CacheReadTokens
	}

	settleCtx, stopSettle := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stopSettle()
	if callErr != nil {
		out = applyDispatchError(out, result, callErr)
		_, settleErr := a.Store.SettleItem(settleCtx, in.Ref, in.ClaimID, out)
		return ExecuteItemResult{Outcome: out, Settled: settleErr == nil}, nil
	}
	raw, err := a.Encode(item.Item.Generation, result, finished)
	if err != nil || !json.Valid(raw) {
		out.Error = &ItemError{Code: "result_encoding_failed", Message: "The result could not be encoded."}
		_, settleErr := a.Store.SettleItem(settleCtx, in.Ref, in.ClaimID, out)
		return ExecuteItemResult{Outcome: out, Settled: settleErr == nil}, nil
	}
	artID := fmt.Sprintf("item-%04d-%s.json", in.Ref.Index, in.ClaimID)
	if err = a.Artifacts.PutBatchResult(settleCtx, in.Ref.Scope, in.Ref.JobID, artID, raw); err != nil {
		out.Error = &ItemError{Code: "result_storage_failed", Message: "The generated result could not be stored."}
		_, settleErr := a.Store.SettleItem(settleCtx, in.Ref, in.ClaimID, out)
		return ExecuteItemResult{Outcome: out, Settled: settleErr == nil}, nil
	}
	out.Kind, out.ArtifactID = "completed", artID
	_, settleErr := a.Store.SettleItem(settleCtx, in.Ref, in.ClaimID, out)
	return ExecuteItemResult{Outcome: out, Settled: settleErr == nil}, nil
}

// SettleItem reconciles crashed ExecuteItem activities or failed DB settles
// idempotently without ever replaying an already-dispatched upstream call.
func (a *Activities) SettleItem(ctx context.Context, in ReconcileItemInput) (ReconcileItemResult, error) {
	item, err := a.Store.Load(ctx, in.Ref)
	if err != nil {
		return ReconcileItemResult{}, err
	}
	if item.State == "succeeded" || item.State == "failed" {
		return ReconcileItemResult{Outcome: item.Outcome}, nil
	}
	if in.Terminal != nil {
		settled, err := a.Store.SettleItem(ctx, in.Ref, in.ClaimID, *in.Terminal)
		return ReconcileItemResult{Outcome: settled.Outcome}, err
	}
	if item.DispatchedAt == nil {
		return ReconcileItemResult{NeverDispatched: true}, nil
	}
	claim := item.ClaimID
	if claim == "" {
		claim = in.ClaimID
	}
	artID := fmt.Sprintf("item-%04d-%s.json", in.Ref.Index, claim)
	reader, openErr := a.Artifacts.OpenBatchResult(ctx, in.Ref.Scope, in.Ref.JobID, artID)
	if openErr == nil {
		raw, readErr := io.ReadAll(io.LimitReader(reader, (16<<20)+1))
		_ = reader.Close()
		if readErr != nil {
			return ReconcileItemResult{}, readErr
		}
		if len(raw) > 0 && len(raw) <= 16<<20 && json.Valid(raw) {
			settled, err := a.Store.SettleItem(ctx, in.Ref, claim, Outcome{Kind: "completed", ArtifactID: artID, Attempt: item.Attempt})
			return ReconcileItemResult{Outcome: settled.Outcome}, err
		}
	} else if !isArtifactNotFound(openErr) {
		return ReconcileItemResult{}, openErr
	}
	settled, err := a.Store.SettleItem(ctx, in.Ref, claim, Outcome{
		Kind: "unconfirmed", Attempt: item.Attempt,
		Error: &ItemError{Code: "execution_unconfirmed", Message: "The worker stopped after dispatch without a confirmed result."},
	})
	return ReconcileItemResult{Outcome: settled.Outcome}, err
}

func isArtifactNotFound(err error) bool {
	if errors.Is(err, ErrNotFound) {
		return true
	}
	var op *stateful.OperationError
	return errors.As(err, &op) && op.Code == "artifact_not_found"
}

func applyDispatchError(out Outcome, result hardenllm.Result, err error) Outcome {
	pr := hardenllm.ProviderResult{ProviderDispatched: true, AssistantText: result.AssistantText}
	pr.Stream.OutputBytes, pr.Stream.OutputCodePoints = result.Diagnostics.OutputBytes, result.Diagnostics.OutputCodePoints
	for _, att := range result.Attempts {
		if att.Stream != nil {
			pr.Stream.EventCount += att.Stream.EventCount
			pr.Stream.OutputBytes = max(pr.Stream.OutputBytes, att.Stream.OutputBytes)
			pr.Stream.OutputCodePoints = max(pr.Stream.OutputCodePoints, att.Stream.OutputCodePoints)
		}
	}
	adm, classified := stateful.ClassifyDispatch(pr, err)
	out.Kind = adm.Kind
	if adm.RetryAfter > 0 {
		out.RetryAfterMS = adm.RetryAfter.Milliseconds()
		if adm.RetryAfter%time.Millisecond != 0 {
			out.RetryAfterMS++
		}
	}
	code, status := "upstream_error", 0
	var p *hardenllm.ProviderError
	if errors.As(classified, &p) {
		status = p.Status
		if safeErrorCode.MatchString(p.Code) {
			code = p.Code
		}
	}
	if stateful.IsInferenceUnconfirmed(classified) {
		code = "execution_unconfirmed"
	} else if errors.Is(classified, context.DeadlineExceeded) {
		code = "provider_timeout"
	}
	if out.Kind == "rejected" {
		out.Admission = "throttled"
	} else if out.Kind == "policy" {
		out.Admission = "restricted"
	}
	out.Error = &ItemError{Code: code, HTTPStatus: status, Message: "The provider request did not produce a validated result."}
	return out
}
