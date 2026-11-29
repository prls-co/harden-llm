package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/prls-co/harden-llm/internal/retry"
)

// Observer receives bounded execution facts only. Validation, waiting and
// provider work remain owned by the runtime.
type Observer interface {
	StartCall(context.Context, CallObservation) (context.Context, func(CallSummary, error))
	StartRuntime(context.Context, CallObservation) (context.Context, func(error))
	StartProvider(context.Context, ExecutionTarget, string) (context.Context, func(bool, error))
	StartAttempt(context.Context, ExecutionTarget, string, int) (context.Context, func(error))
	StartRetry(context.Context, ExecutionTarget, string, retry.Classification, time.Duration) (context.Context, func(error))
	StartValidation(context.Context, Connection, bool) (context.Context, func(error))
	StartCache(context.Context, string) (context.Context, func(string, error))
}

// NoopObserver can be embedded by observers that only handle selected effects.
type NoopObserver struct{}

func (NoopObserver) StartCall(ctx context.Context, _ CallObservation) (context.Context, func(CallSummary, error)) {
	return ctx, func(CallSummary, error) {}
}

func (NoopObserver) StartRuntime(ctx context.Context, _ CallObservation) (context.Context, func(error)) {
	return ctx, func(error) {}
}

func (NoopObserver) StartProvider(ctx context.Context, _ ExecutionTarget, _ string) (context.Context, func(bool, error)) {
	return ctx, func(bool, error) {}
}

func (NoopObserver) StartAttempt(ctx context.Context, _ ExecutionTarget, _ string, _ int) (context.Context, func(error)) {
	return ctx, func(error) {}
}

func (NoopObserver) StartRetry(ctx context.Context, _ ExecutionTarget, _ string, _ retry.Classification, _ time.Duration) (context.Context, func(error)) {
	return ctx, func(error) {}
}

func (NoopObserver) StartValidation(ctx context.Context, _ Connection, _ bool) (context.Context, func(error)) {
	return ctx, func(error) {}
}

func (NoopObserver) StartCache(ctx context.Context, _ string) (context.Context, func(string, error)) {
	return ctx, func(string, error) {}
}

// ObserverError projects the outcome without retaining the original error.
func ObserverError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, ErrCacheIntegrity):
		return ErrCacheIntegrity
	default:
		category := boundedCategory(retry.Classify(err, retry.Policy{}).Category)
		return &retry.ProviderError{Category: category}
	}
}

func boundedCategory(category retry.Category) retry.Category {
	switch category {
	case retry.CategoryNetwork, retry.CategoryRateLimit, retry.CategoryServer, retry.CategoryEmpty,
		retry.CategoryProvider, retry.CategoryParse, retry.CategoryRefusal, retry.CategoryTimeout, retry.CategoryCanceled:
		return category
	default:
		return retry.CategoryOther
	}
}

// CallSummary excludes payloads, prepared operations and credentials.
type CallSummary struct {
	CallID           string
	TraceID          string
	SelectedTarget   ExecutionTarget
	GenerationTarget ExecutionTarget
	Status           string
	Duration         time.Duration
	WaitDuration     time.Duration
	AttemptCount     int
	Cache            CacheFacts
	Accounting       Accounting
}

// Summarize projects one terminal record into payload-free observer facts.
func Summarize(record CallRecord, started, completed time.Time, err error) CallSummary {
	status := "succeeded"
	if err != nil {
		status = "failed"
	}
	return CallSummary{CallID: record.CallID, TraceID: record.TraceID, SelectedTarget: record.SelectedTarget, GenerationTarget: record.GenerationTarget, Status: status, Duration: max(completed.Sub(started), 0), WaitDuration: record.Diagnostics.TotalActualWait, AttemptCount: len(record.Attempts), Cache: record.Cache, Accounting: record.Accounting}
}

func startRuntime(ctx context.Context, observer Observer, target ExecutionTarget, callType string) (context.Context, func(error)) {
	if observer == nil {
		return ctx, func(error) {}
	}
	return observer.StartRuntime(ctx, CallObservation{
		ConnectionID: target.ConnectionID, Provider: target.Provider, ModelID: target.ModelID, CallType: callType,
	})
}

func startCache(ctx context.Context, observer Observer, action string) (context.Context, func(string, error)) {
	if observer == nil {
		return ctx, func(string, error) {}
	}
	cacheContext, finish := observer.StartCache(ctx, action)
	return cacheContext, func(outcome string, err error) { finish(outcome, ObserverError(err)) }
}

func waitForRetry(ctx context.Context, observer Observer, target ExecutionTarget, callType string, classification retry.Classification, delay time.Duration, wait func(context.Context, time.Duration) error) (err error) {
	if observer != nil {
		var finish func(error)
		ctx, finish = observer.StartRetry(ctx, target, callType, retry.Classification{
			Category: boundedCategory(classification.Category), Retryable: classification.Retryable,
			Status: classification.Status, RetryAfter: classification.RetryAfter,
		}, delay)
		defer func() { finish(ObserverError(err)) }()
	}
	return wait(ctx, delay)
}

type CallObservation struct {
	ConnectionID string
	Provider     string
	ModelID      string
	CallType     string
}
