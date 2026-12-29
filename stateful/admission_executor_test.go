package stateful

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-552

import (
	"context"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
	"github.com/prls-co/harden-llm/stateful/admission"
)

type fakeUnconfirmedErr struct{ err error }

func (e fakeUnconfirmedErr) Error() string              { return e.err.Error() }
func (e fakeUnconfirmedErr) Unwrap() error              { return e.err }
func (e fakeUnconfirmedErr) InferenceUnconfirmed() bool { return true }

func TestStreamUncertaintyClassifyDispatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name            string
		res             hardenllm.ProviderResult
		err             error
		wantKind        string
		wantUnconfirmed bool
		wantRetryAfter  time.Duration
	}{
		{
			name:            "clean completion",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             nil,
			wantKind:        admission.KindCompleted,
			wantUnconfirmed: false,
		},
		{
			name:            "post-dispatch cancel",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             context.Canceled,
			wantKind:        admission.KindUnconfirmed,
			wantUnconfirmed: true,
		},
		{
			name:            "post-dispatch deadline",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             context.DeadlineExceeded,
			wantKind:        admission.KindUnconfirmed,
			wantUnconfirmed: true,
		},
		{
			name:            "network category",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             &hardenllm.ProviderError{Category: retry.CategoryNetwork, Code: "NETWORK_ERROR"},
			wantKind:        admission.KindUnconfirmed,
			wantUnconfirmed: true,
		},
		{
			name:            "zero-status provider error",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             &hardenllm.ProviderError{Code: "TRANSPORT_DROP", Status: 0},
			wantKind:        admission.KindUnconfirmed,
			wantUnconfirmed: true,
		},
		{
			name:            "completed malformed JSON stays confirmed for repair",
			res:             hardenllm.ProviderResult{ProviderDispatched: true, Stream: runtime.StreamDiagnostics{OutputBytes: 14}},
			err:             &hardenllm.ProviderError{Code: "STRUCTURED_JSON", Category: retry.CategoryParse},
			wantKind:        admission.KindCompleted,
			wantUnconfirmed: false,
		},
		{
			name:            "oversized response stays confirmed failed",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             &hardenllm.ProviderError{Code: "RESPONSE_TOO_LARGE", Category: retry.CategoryOther},
			wantKind:        admission.KindFailed,
			wantUnconfirmed: false,
		},
		{
			name:            "stream unconfirmed marker with zero output bytes",
			res:             hardenllm.ProviderResult{ProviderDispatched: true, Stream: runtime.StreamDiagnostics{EventCount: 13}},
			err:             fakeUnconfirmedErr{err: &hardenllm.ProviderError{Status: 503, Code: "server_error", Category: retry.CategoryServer}},
			wantKind:        admission.KindUnconfirmed,
			wantUnconfirmed: true,
		},
		{
			name:            "post-output 429 is unconfirmed but preserves retry-after",
			res:             hardenllm.ProviderResult{ProviderDispatched: true, Stream: runtime.StreamDiagnostics{OutputBytes: 4}},
			err:             &hardenllm.ProviderError{Status: 429, Code: "rate_limit_exceeded", Category: retry.CategoryRateLimit, RetryAfter: 5 * time.Second},
			wantKind:        admission.KindUnconfirmed,
			wantUnconfirmed: true,
			wantRetryAfter:  5 * time.Second,
		},
		{
			name:            "pre-output 429 is safe rejected",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             &hardenllm.ProviderError{Status: 429, Code: "rate_limit_exceeded", Category: retry.CategoryRateLimit, RetryAfter: 7 * time.Second},
			wantKind:        admission.KindRejected,
			wantUnconfirmed: false,
			wantRetryAfter:  7 * time.Second,
		},
		{
			name:            "401 auth failure is policy",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             &hardenllm.ProviderError{Status: 401, Code: "invalid_api_key", Category: retry.CategoryOther},
			wantKind:        admission.KindPolicy,
			wantUnconfirmed: false,
		},
		{
			name:            "pre-output 503 is failed",
			res:             hardenllm.ProviderResult{ProviderDispatched: true},
			err:             &hardenllm.ProviderError{Status: 503, Code: "server_error", Category: retry.CategoryServer},
			wantKind:        admission.KindFailed,
			wantUnconfirmed: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, outErr := ClassifyDispatch(tc.res, tc.err)
			if out.Kind != tc.wantKind {
				t.Fatalf("kind=%q, want %q", out.Kind, tc.wantKind)
			}
			if out.RetryAfter != tc.wantRetryAfter {
				t.Fatalf("retryAfter=%v, want %v", out.RetryAfter, tc.wantRetryAfter)
			}
			if got := IsInferenceUnconfirmed(outErr); got != tc.wantUnconfirmed {
				t.Fatalf("IsInferenceUnconfirmed=%t, want %t (err=%v)", got, tc.wantUnconfirmed, outErr)
			}
		})
	}
	if !IsAdmissionTimeout(admission.ErrAdmissionTimeout) || IsInferenceUnconfirmed(admission.ErrAdmissionTimeout) {
		t.Fatal("ErrAdmissionTimeout must match IsAdmissionTimeout and not IsInferenceUnconfirmed")
	}
}

func TestClassifyDispatchPolicyStopsOrdinaryRetry(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		err            *hardenllm.ProviderError
		wantKind       string
		wantRetryable  bool
		wantRetryAfter time.Duration
	}{
		{
			name:          "503 auth_unavailable without Retry-After restricts and stops retry",
			err:           &hardenllm.ProviderError{Status: 503, Code: "auth_unavailable"},
			wantKind:      admission.KindPolicy,
			wantRetryable: false,
		},
		{
			name:           "503 auth_unavailable with Retry-After throttles and remains retryable",
			err:            &hardenllm.ProviderError{Status: 503, Code: "auth_unavailable", RetryAfter: 3 * time.Second},
			wantKind:       admission.KindRejected,
			wantRetryable:  true,
			wantRetryAfter: 3 * time.Second,
		},
		{
			name:          "429 insufficient_quota restricts and stops retry",
			err:           &hardenllm.ProviderError{Status: 429, Code: "insufficient_quota"},
			wantKind:      admission.KindPolicy,
			wantRetryable: false,
		},
		{
			name:           "429 rate_limit_exceeded with Retry-After throttles and remains retryable",
			err:            &hardenllm.ProviderError{Status: 429, Code: "rate_limit_exceeded", RetryAfter: 4 * time.Second},
			wantKind:       admission.KindRejected,
			wantRetryable:  true,
			wantRetryAfter: 4 * time.Second,
		},
	}
	policy := retry.DefaultPolicy()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, observedErr := ClassifyDispatch(hardenllm.ProviderResult{ProviderDispatched: true}, tc.err)
			if out.Kind != tc.wantKind || out.RetryAfter != tc.wantRetryAfter {
				t.Fatalf("outcome=%+v, want kind=%q retryAfter=%v", out, tc.wantKind, tc.wantRetryAfter)
			}
			if cls := retry.Classify(observedErr, policy); cls.Retryable != tc.wantRetryable {
				t.Fatalf("Classify(%v).Retryable=%v, want %v", observedErr, cls.Retryable, tc.wantRetryable)
			}
		})
	}
}
