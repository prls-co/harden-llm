package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-540.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

type uncertainEffectError struct {
	error
	unconfirmed bool
}

func (e uncertainEffectError) Unwrap() error { return e.error }

func (e uncertainEffectError) InferenceUnconfirmed() bool { return e.unconfirmed }

func TestExecutionContextPreservesProviderUncertainty(t *testing.T) {
	t.Parallel()
	for _, contextErr := range []error{context.Canceled, context.DeadlineExceeded} {
		for _, failure := range []error{
			uncertainEffectError{errors.New("private transport failure"), true},
			uncertainEffectError{contextErr, true},
			&retry.ProviderError{Code: ErrCodeExecutionUnconfirmed, Category: retry.CategoryOther},
		} {
			combined := executionContextFailure(failure, contextErr)
			if !errors.Is(combined, contextErr) || !errors.Is(combined, failure) {
				t.Fatal("context replaced effect-owned uncertainty", combined)
			}
		}
		if executionContextFailure(errors.New("known failure"), contextErr) != contextErr {
			t.Fatal("logical deadline lost precedence for known failures")
		}
	}
}

// Drive the real core loops with their existing injected clock. Expiry occurs
// after confirmed effect entry, independent of compiler/host scheduling. The
// actual TLS interruption and local stop remain covered at T1.
func TestExecutionLoopsPreserveProviderUncertainty(t *testing.T) {
	t.Parallel()
	cause := errors.New("private transport failure")
	for _, stop := range []error{context.Canceled, context.DeadlineExceeded} {
		for _, tc := range []struct {
			name        string
			failure     error
			unconfirmed bool
		}{
			{"effect reports same local stop", uncertainEffectError{stop, true}, true},
			{"marker true", uncertainEffectError{cause, true}, true},
			{"marker false", uncertainEffectError{cause, false}, false},
			{"uncertain provider code", &retry.ProviderError{Err: cause, Category: retry.CategoryNetwork, Code: ErrCodeExecutionUnconfirmed}, true},
			{"known provider code", &retry.ProviderError{Err: cause, Category: retry.CategoryNetwork, Code: "ECONNRESET"}, false},
		} {
			for _, callType := range []string{CallTypeText, CallTypeStructured} {
				t.Run(tc.name+"/"+callType+"/"+stop.Error(), func(t *testing.T) {
					clock := newDeadlineClock(t)
					call, _ := typedCallFixture(callType, "")
					policy := retry.DefaultPolicy()
					observer := &attemptOutcomeObserver{}
					call.Observer = observer
					knownCost := accounting.ExactCost(0.02, "reported")
					executor := newScriptedExecutor(t, "v1", scriptedAttempt{
						result: ProviderResult{ProviderDispatched: true, Accounting: Ledger{
							Usage: Usage{InputTokens: -1, Status: accounting.UsagePartial}, Cost: knownCost,
						}},
						err: tc.failure,
					})
					executor.beforeExecute = func() {
						if stop == context.Canceled {
							clock.cancel()
						} else {
							clock.now = clock.deadline
						}
					}
					cache := &singleEntryCache{}
					config := retry.Config{Policy: policy, Now: clock.nowFn()}
					record, err := Execute(clock.ctx, executor, call, config, Invocation{
						Binding: ResolvedConnection{Connection: progressConnection("original"), Credential: progressCredential},
						Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "v1"},
						CallID:  "call", TraceID: "trace",
					})
					if !errors.Is(err, stop) || errors.Is(err, tc.failure) != tc.unconfirmed {
						t.Fatalf("stop=%v retained provider failure=%v error=%v", stop, errors.Is(err, tc.failure), err)
					}
					if errors.Is(tc.failure, stop) && err != tc.failure {
						t.Fatalf("the effect already carries the local stop: got %T, want original error", err)
					}
					if executor.executes != 1 || len(record.Attempts) != 1 || !record.Attempts[0].ProviderUsed || record.Output != nil || cache.writes != 0 {
						t.Fatalf("dispatches=%d attempts=%v output=%v writes=%d", executor.executes, record.Attempts, record.Output, cache.writes)
					}
					assertUncertainAttemptOutcome(t, record, observer, policy, stop, cause, knownCost)
				})
			}
		}
	}
}

func assertUncertainAttemptOutcome(t *testing.T, record CallRecord, observer *attemptOutcomeObserver, policy retry.Policy, stop, cause error, knownCost Cost) {
	t.Helper()
	wantCategory := retry.Classify(stop, policy).Category
	if record.Attempts[0].Category != wantCategory || record.StopReason != stopReasonFor(stop) {
		t.Fatalf("attempt category=%q stop=%q, want %q/%q", record.Attempts[0].Category, record.StopReason, wantCategory, stopReasonFor(stop))
	}
	if record.Accounting.Provider.Cost != knownCost {
		t.Fatalf("provider cost=%+v, want %+v", record.Accounting.Provider.Cost, knownCost)
	}
	if observer.providers != 1 || observer.attempts != 1 || !errors.Is(observer.attempt, stop) {
		t.Fatalf("observer counts=%d/%d attempt=%v, want stop=%v", observer.providers, observer.attempts, observer.attempt, stop)
	}
	if observer.provider == nil || strings.Contains(observer.provider.Error(), cause.Error()) || errors.Is(observer.provider, cause) {
		t.Fatalf("provider span error was missing or unredacted: %v", observer.provider)
	}
}

// TEST-540 pins the publication boundary at the logical deadline.
func TestExecutionLoopsRejectLateSuccess(t *testing.T) {
	t.Parallel()
	for _, callType := range []string{CallTypeText, CallTypeStructured} {
		for _, stop := range []string{"before deadline", "at deadline", "canceled", "cache write deadline"} {
			t.Run(callType+"/"+stop, func(t *testing.T) {
				clock := newDeadlineClock(t)
				call, output := typedCallFixture(callType, "done")
				var wantErr error
				var category retry.Category
				wantStop := StopReasonSucceeded
				switch stop {
				case "at deadline":
					wantErr, category, wantStop = context.DeadlineExceeded, retry.CategoryTimeout, StopReasonDeadlineExceeded
				case "canceled":
					wantErr, category, wantStop = context.Canceled, retry.CategoryCanceled, StopReasonCanceled
				}
				observer := &attemptOutcomeObserver{}
				call.Observer = observer
				result := progressResult(output, StreamDiagnostics{}, 7)
				result.AssistantText = "done"
				if callType == CallTypeStructured {
					result.AssistantText = `{"ok":true}`
				}
				executor := newScriptedExecutor(t, "v1", scriptedAttempt{result: result})
				executor.beforeExecute = func() {
					switch stop {
					case "before deadline":
						clock.now = clock.deadline.Add(-time.Nanosecond)
					case "at deadline":
						clock.now = clock.deadline
					case "canceled":
						clock.cancel()
					}
				}
				cache := &singleEntryCache{}
				if stop == "cache write deadline" {
					cache.onWrite = func() error {
						clock.now = clock.deadline
						return context.DeadlineExceeded
					}
				}
				config := retry.Config{Policy: retry.DefaultPolicy(), Now: clock.nowFn()}
				record, err := Execute(clock.ctx, executor, call, config, Invocation{
					Binding: ResolvedConnection{Connection: progressConnection("original"), Credential: progressCredential},
					Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache, Version: "v1"},
					CallID:  "call", TraceID: "trace",
				})
				if !errors.Is(err, wantErr) || executor.executes != 1 || len(record.Attempts) != 1 {
					t.Fatalf("error=%v dispatches=%d attempts=%v", err, executor.executes, record.Attempts)
				}
				if wantErr == nil {
					category = retry.Classify(nil, config.Policy).Category
				}
				if record.Attempts[0].Category != category || record.StopReason != wantStop || record.Accounting.Provider.Usage.InputTokens != 7 {
					t.Fatalf("unexpected terminal facts: %#v", record)
				}
				if observer.providers != 1 || observer.provider != nil || observer.attempts != 1 || !errors.Is(observer.attempt, wantErr) {
					t.Fatalf("provider=%v attempt=%v", observer.provider, observer.attempt)
				}
				if wantErr == nil {
					if cache.writes != 1 || record.Output == nil || record.AssistantText != result.AssistantText {
						t.Fatalf("accepted output=%v text=%q writes=%d", record.Output, record.AssistantText, cache.writes)
					}
					if stop == "cache write deadline" && (record.Cache.Written || record.Cache.Status != CacheStatusWriteFailed) {
						t.Fatalf("write deadline changed result status: %#v", record.Cache)
					}
				} else if cache.writes != 0 || record.Output != nil || record.AssistantText != "" {
					t.Fatalf("late output=%v text=%q writes=%d", record.Output, record.AssistantText, cache.writes)
				}
			})
		}
	}
}

type attemptOutcomeObserver struct {
	NoopObserver
	provider, attempt   error
	providers, attempts int
	onProviderFinish    func()
}

func (o *attemptOutcomeObserver) StartProvider(ctx context.Context, _ ExecutionTarget, _ string) (context.Context, func(bool, error)) {
	return ctx, func(_ bool, err error) {
		o.providers++
		o.provider = err
		if o.onProviderFinish != nil {
			o.onProviderFinish()
		}
	}
}

func (o *attemptOutcomeObserver) StartAttempt(ctx context.Context, _ ExecutionTarget, _ string, _ int) (context.Context, func(error)) {
	return ctx, func(err error) { o.attempts++; o.attempt = err }
}
