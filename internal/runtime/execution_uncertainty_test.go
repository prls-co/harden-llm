package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-540.

import (
	"context"
	"errors"
	"testing"
	"time"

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

type contextUncertaintyExecutor struct {
	progressContractExecutor
	before func()
}

func (e *contextUncertaintyExecutor) Execute(ctx context.Context, operation PreparedOperation) (ProviderResult, error) {
	e.before()
	return e.progressContractExecutor.Execute(ctx, operation)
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
					entered := 0
					executor := &contextUncertaintyExecutor{
						progressContractExecutor: progressContractExecutor{outcomes: []progressContractOutcome{{
							result: ProviderResult{ProviderDispatched: true}, err: tc.failure,
						}}},
						before: func() {
							entered++
							if stop == context.Canceled {
								cancel()
							} else {
								now = deadline
							}
						},
					}
					cache := &progressContractCache{}
					config := retry.Config{Policy: policy, Now: func() time.Time { return now }}
					record, err := Execute(ctx, executor, progressConnection("original"), progressCredential, call, config, cache, cachekey.ModeCache, "v1", "call", "trace")
					if !errors.Is(err, stop) || errors.Is(err, tc.failure) != tc.unconfirmed {
						t.Fatalf("stop=%v retained provider failure=%v error=%v", stop, errors.Is(err, tc.failure), err)
					}
					if errors.Is(tc.failure, stop) && err != tc.failure {
						t.Fatalf("the effect already carries the local stop: got %T, want original error", err)
					}
					if entered != 1 || len(record.Attempts) != 1 || !record.Attempts[0].ProviderUsed || record.Output != nil || cache.writes != 0 {
						t.Fatalf("dispatches=%d attempts=%v output=%v writes=%d", entered, record.Attempts, record.Output, cache.writes)
					}
				})
			}
		}
	}
}
