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
	StartCall(ctx context.Context, obs CallObservation) (context.Context, func(summary CallSummary, err error))
	StartRuntime(ctx context.Context, obs CallObservation) (context.Context, func(err error))
	StartProvider(ctx context.Context, target ExecutionTarget, callType string) (context.Context, func(dispatched bool, err error))
	StartAttempt(ctx context.Context, target ExecutionTarget, callType string, attempt int) (context.Context, func(err error))
	StartRetry(ctx context.Context, target ExecutionTarget, callType string, classification retry.Classification, delay time.Duration) (context.Context, func(err error))
	StartValidation(ctx context.Context, connection Connection, repair bool) (context.Context, func(err error))
	StartCache(ctx context.Context, operation string) (context.Context, func(outcome string, err error))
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
	status := StopReasonSucceeded
	if err != nil {
		status = "failed"
	}
	return CallSummary{
		CallID: record.CallID, TraceID: record.TraceID, SelectedTarget: record.SelectedTarget,
		GenerationTarget: record.GenerationTarget, Status: status, Duration: max(completed.Sub(started), 0),
		WaitDuration: record.Diagnostics.TotalActualWait, AttemptCount: len(record.Attempts),
		Cache: record.Cache, Accounting: record.Accounting,
	}
}

type attemptObservation struct {
	attemptContext context.Context
	finishAttempt  func(error)
	finishProvider func(bool, error)
}

func startRuntime(ctx context.Context, observer Observer, target ExecutionTarget, callType string) (context.Context, func(error)) {
	if observer == nil {
		return ctx, func(error) {}
	}
	runtimeCtx, finish := observer.StartRuntime(ctx, CallObservation{
		ConnectionID: target.ConnectionID, Provider: target.Provider, ModelID: target.ModelID, CallType: callType,
	})
	return runtimeCtx, func(err error) { finish(ObserverError(err)) }
}

func startAttemptObservation(ctx context.Context, observer Observer, target ExecutionTarget, callType string, number int) (context.Context, attemptObservation) {
	if observer == nil {
		return ctx, attemptObservation{
			attemptContext: ctx,
			finishAttempt:  func(error) {},
			finishProvider: func(bool, error) {},
		}
	}
	attemptCtx, finishAttempt := observer.StartAttempt(ctx, target, callType, number)
	providerCtx, finishProvider := observer.StartProvider(attemptCtx, target, callType)
	return providerCtx, attemptObservation{
		attemptContext: attemptCtx,
		finishAttempt:  func(err error) { finishAttempt(ObserverError(err)) },
		finishProvider: func(dispatched bool, err error) { finishProvider(dispatched, ObserverError(err)) },
	}
}

func startValidation(ctx context.Context, observer Observer, connection Connection, repair bool) func(error) {
	if observer == nil {
		return func(error) {}
	}
	_, finish := observer.StartValidation(ctx, connection, repair)
	return func(err error) { finish(ObserverError(err)) }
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
