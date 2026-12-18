package batch

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-474, TEST-496, TEST-499

import (
	"context"
	"errors"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/retry"
)

func TestObserveProviderDispatchPolicyStopsOrdinaryRetry(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		err            *hardenllm.ProviderError
		wantKind       string
		wantAdmission  string
		wantRetryable  bool
		wantRetryAfter int64
	}{
		{
			name:           "503 auth_unavailable without Retry-After restricts and stops retry",
			err:            &hardenllm.ProviderError{Status: 503, Code: "auth_unavailable"},
			wantKind:       "policy",
			wantAdmission:  "restricted",
			wantRetryable:  false,
			wantRetryAfter: 0,
		},
		{
			name:           "503 auth_unavailable with Retry-After throttles and remains retryable",
			err:            &hardenllm.ProviderError{Status: 503, Code: "auth_unavailable", RetryAfter: 3 * time.Second},
			wantKind:       "rejected",
			wantAdmission:  "throttled",
			wantRetryable:  true,
			wantRetryAfter: 3000,
		},
		{
			name:           "429 insufficient_quota restricts and stops retry",
			err:            &hardenllm.ProviderError{Status: 429, Code: "insufficient_quota"},
			wantKind:       "policy",
			wantAdmission:  "restricted",
			wantRetryable:  false,
			wantRetryAfter: 0,
		},
		{
			name:           "429 rate_limit_exceeded with Retry-After throttles and remains retryable",
			err:            &hardenllm.ProviderError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: 4 * time.Second},
			wantKind:       "rejected",
			wantAdmission:  "throttled",
			wantRetryable:  true,
			wantRetryAfter: 4000,
		},
	}

	policy := retry.DefaultPolicy()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, observedErr := ObserveProviderDispatch(hardenllm.ProviderResult{ProviderDispatched: true}, tc.err)
			if out.Kind != tc.wantKind || out.Admission != tc.wantAdmission || out.RetryAfterMS != tc.wantRetryAfter {
				t.Fatalf("outcome = %#v, want kind=%q admission=%q retryAfterMS=%d", out, tc.wantKind, tc.wantAdmission, tc.wantRetryAfter)
			}
			cls := retry.Classify(observedErr, policy)
			if cls.Retryable != tc.wantRetryable {
				t.Fatalf("Classify(%v).Retryable = %v, want %v", observedErr, cls.Retryable, tc.wantRetryable)
			}
		})
	}
}

func TestInvocationCPAResilienceIncompleteAndCancellation(t *testing.T) {
	t.Parallel()
	t.Run("response.incomplete is confirmed failed with reported usage and no replay", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			code     string
			category retry.Category
			usage    hardenllm.Usage
			wantTok  bool
		}{
			{"max_output_tokens with usage", "COMPLETION_INCOMPLETE", retry.CategoryOther, hardenllm.Usage{Status: "complete", InputTokens: 10, OutputTokens: 15, PromptTokens: 10, CompletionTokens: 15, TotalTokens: 25}, true},
			{"content_filter without usage", "PROVIDER_REFUSAL", retry.CategoryRefusal, hardenllm.Usage{Status: "unavailable"}, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a, s, _ := invocationFixture()
				calls := 0
				a.Execute = func(context.Context, string, hardenllm.Request) (hardenllm.Result, error) {
					calls++
					return hardenllm.Result{Accounting: hardenllm.Accounting{Provider: hardenllm.AccountingLedger{Usage: tc.usage}}},
						&hardenllm.ProviderError{Err: errors.New("incomplete"), Code: tc.code, Category: tc.category}
				}
				out, err := a.InvokeAttempt(context.Background(), s.attempt.PermitID)
				if err != nil || calls != 1 || out.Observation == nil {
					t.Fatalf("unexpected invoke result: out=%#v err=%v calls=%d", out, err, calls)
				}
				if out.Observation.Outcome.Kind != "failed" || !out.Observation.LocalStopped || s.attempt.StoppedAt == nil {
					t.Fatalf("incomplete should settle as confirmed failed with permit released: %#v stopped=%v", out.Observation, s.attempt.StoppedAt)
				}
				if (out.Observation.Outcome.InputTokens != nil) != tc.wantTok {
					t.Fatalf("token presence = %v, want %v (%#v)", out.Observation.Outcome.InputTokens != nil, tc.wantTok, out.Observation.Outcome)
				}
			})
		}
	})

	t.Run("cancellation before and after first output settles unconfirmed with unknown usage and permit release", func(t *testing.T) {
		for _, afterOutput := range []bool{false, true} {
			name := "before_first_output"
			if afterOutput {
				name = "after_first_output"
			}
			t.Run(name, func(t *testing.T) {
				a, s, _ := invocationFixture()
				ctx, cancel := context.WithCancel(context.Background())
				calls := 0
				a.Execute = func(execCtx context.Context, _ string, _ hardenllm.Request) (hardenllm.Result, error) {
					calls++
					cancel()
					var diag hardenllm.Diagnostics
					if afterOutput {
						diag.OutputBytes = 12
						diag.OutputCodePoints = 12
					}
					return hardenllm.Result{
						Diagnostics: diag,
						Accounting:  hardenllm.Accounting{Provider: hardenllm.AccountingLedger{Usage: hardenllm.Usage{Status: "unavailable"}}},
					}, execCtx.Err()
				}
				out, err := a.InvokeAttempt(ctx, s.attempt.PermitID)
				if err != nil || calls != 1 || out.Observation == nil {
					t.Fatalf("unexpected invoke result: out=%#v err=%v calls=%d", out, err, calls)
				}
				if out.Observation.Outcome.Kind != "unconfirmed" || !out.Observation.LocalStopped || s.attempt.StoppedAt == nil {
					t.Fatalf("canceled invocation did not settle unconfirmed with permit released: %#v stopped=%v", out.Observation, s.attempt.StoppedAt)
				}
				if out.Observation.Outcome.InputTokens != nil || out.Observation.Outcome.OutputTokens != nil {
					t.Fatalf("canceled stream invented usage: %#v", out.Observation.Outcome)
				}
			})
		}
	})

	t.Run("503 auth_unavailable with and without Retry-After", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			retryAfter    time.Duration
			wantKind      string
			wantAdmission string
			wantDelay     int64
		}{
			{"with cooldown hint", 3 * time.Second, "rejected", "throttled", 3000},
			{"without hint pauses pool", 0, "policy", "restricted", 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a, s, _ := invocationFixture()
				a.Execute = func(context.Context, string, hardenllm.Request) (hardenllm.Result, error) {
					return hardenllm.Result{}, &hardenllm.ProviderError{Status: 503, Code: "auth_unavailable", RetryAfter: tc.retryAfter}
				}
				out, err := a.InvokeAttempt(context.Background(), s.attempt.PermitID)
				if err != nil || out.Observation == nil {
					t.Fatalf("InvokeAttempt failed: %v %#v", err, out)
				}
				got := out.Observation.Outcome
				if got.Kind != tc.wantKind || got.Admission != tc.wantAdmission || got.RetryAfterMS != tc.wantDelay || s.attempt.StoppedAt == nil {
					t.Fatalf("got=%#v stopped=%v, want kind=%q admission=%q delay=%d", got, s.attempt.StoppedAt, tc.wantKind, tc.wantAdmission, tc.wantDelay)
				}
			})
		}
	})
}
