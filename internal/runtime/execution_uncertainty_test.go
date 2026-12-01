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
		for _, failure := range []error{uncertainEffectError{errors.New("private transport failure"), true}, uncertainEffectError{contextErr, true}, &retry.ProviderError{Code: "execution_unconfirmed", Category: retry.CategoryOther}} {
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
			{"uncertain provider code", &retry.ProviderError{Err: cause, Category: retry.CategoryNetwork, Code: "execution_unconfirmed"}, true},
			{"known provider code", &retry.ProviderError{Err: cause, Category: retry.CategoryNetwork, Code: "ECONNRESET"}, false},
		} {
			for _, callType := range []string{"text", "structured"} {
				t.Run(tc.name+"/"+callType+"/"+stop.Error(), func(t *testing.T) {
					now := time.Now()
					deadline := now.Add(time.Hour)
					ctx, cancel := context.WithDeadline(t.Context(), deadline)
					defer cancel()
					call := Call{CallType: callType, ModelID: "original-model"}
					policy := retry.DefaultPolicy()
					if callType == "structured" {
						call = decisionCall()
					}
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
							cancel()
						} else {
							now = deadline
						}
					}
					cache := &singleEntryCache{}
					config := retry.Config{Policy: policy, Now: func() time.Time { return now }}
					record, err := Execute(ctx, executor, call, config, Invocation{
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
					if record.Attempts[0].Category != retry.Classify(stop, policy).Category || record.StopReason != stopReasonFor(stop) ||
						record.Accounting.Provider.Cost != knownCost || !errors.Is(observer.attempt, stop) ||
						observer.providers != 1 || observer.attempts != 1 || observer.provider == nil ||
						strings.Contains(observer.provider.Error(), cause.Error()) || errors.Is(observer.provider, cause) {
						t.Fatalf("provider=%v attempt=%v record=%+v", observer.provider, observer.attempt, record)
					}
				})
			}
		}
	}
}

// TEST-540 pins the publication boundary at the logical deadline.
func TestExecutionLoopsRejectLateSuccess(t *testing.T) {
	t.Parallel()
	for _, callType := range []string{"text", "structured"} {
		for _, stop := range []string{"before deadline", "at deadline", "canceled", "cache write deadline"} {
			t.Run(callType+"/"+stop, func(t *testing.T) {
				now := time.Now()
				deadline := now.Add(time.Hour)
				ctx, cancel := context.WithDeadline(t.Context(), deadline)
				defer cancel()
				call := Call{CallType: callType, ModelID: "original-model"}
				var output any = "done"
				if callType == "structured" {
					call = decisionCall()
					output = map[string]any{"ok": true}
				}
				var wantErr error
				var category retry.Category
				wantStop := "succeeded"
				switch stop {
				case "at deadline":
					wantErr, category, wantStop = context.DeadlineExceeded, retry.CategoryTimeout, "deadline_exceeded"
				case "canceled":
					wantErr, category, wantStop = context.Canceled, retry.CategoryCanceled, "canceled"
				}
				observer := &attemptOutcomeObserver{}
				call.Observer = observer
				result := progressResult(output, StreamDiagnostics{}, 7)
				result.AssistantText = "done"
				if callType == "structured" {
					result.AssistantText = `{"ok":true}`
				}
				executor := newScriptedExecutor(t, "v1", scriptedAttempt{result: result})
				executor.beforeExecute = func() {
					switch stop {
					case "before deadline":
						now = deadline.Add(-time.Nanosecond)
					case "at deadline":
						now = deadline
					case "canceled":
						cancel()
					}
				}
				cache := &singleEntryCache{}
				if stop == "cache write deadline" {
					cache.onWrite = func() error {
						now = deadline
						return context.DeadlineExceeded
					}
				}
				config := retry.Config{Policy: retry.DefaultPolicy(), Now: func() time.Time { return now }}
				record, err := Execute(ctx, executor, call, config, Invocation{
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
					if stop == "cache write deadline" && (record.Cache.Written || record.Cache.Status != "write_failed") {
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
}

func (o *attemptOutcomeObserver) StartProvider(ctx context.Context, _ ExecutionTarget, _ string) (context.Context, func(bool, error)) {
	return ctx, func(_ bool, err error) { o.providers++; o.provider = err }
}

func (o *attemptOutcomeObserver) StartAttempt(ctx context.Context, _ ExecutionTarget, _ string, _ int) (context.Context, func(error)) {
	return ctx, func(err error) { o.attempts++; o.attempt = err }
}
