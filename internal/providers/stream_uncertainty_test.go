package providers

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-552

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
)

func TestStreamUncertaintyMidStreamReasoningErrorsAndEOF(t *testing.T) {
	t.Parallel()
	reasoningEvents := func(n int) string {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"step %d\"}\n\n", i)
		}
		return b.String()
	}

	cases := []struct {
		name            string
		status          int
		contentType     string
		body            string
		wantUnconfirmed bool
		wantRetryable   bool
	}{
		{
			name:            "12 reasoning events then response.failed 503",
			status:          http.StatusOK,
			contentType:     "text/event-stream",
			body:            reasoningEvents(12) + `data: {"type":"response.failed","error":{"message":"backend busy","status":503,"code":"server_error","type":"server_error"}}` + "\n\n",
			wantUnconfirmed: true,
			wantRetryable:   false,
		},
		{
			name:            "12 reasoning events then error 429",
			status:          http.StatusOK,
			contentType:     "text/event-stream",
			body:            reasoningEvents(12) + `data: {"type":"error","error":{"message":"rate limited","status":429,"code":"rate_limit_exceeded","type":"rate_limit_error"}}` + "\n\n",
			wantUnconfirmed: true,
			wantRetryable:   false,
		},
		{
			name:            "12 reasoning events then abrupt EOF",
			status:          http.StatusOK,
			contentType:     "text/event-stream",
			body:            reasoningEvents(12),
			wantUnconfirmed: true,
			wantRetryable:   false,
		},
		{
			name:            "zero-event pre-output HTTP 429 remains retryable",
			status:          http.StatusTooManyRequests,
			contentType:     "application/json",
			body:            `{"error":{"message":"rate limited","type":"rate_limit_error","code":"rate_limit_exceeded"}}`,
			wantUnconfirmed: false,
			wantRetryable:   true,
		},
		{
			name:            "zero-event pre-output HTTP 503 remains retryable",
			status:          http.StatusServiceUnavailable,
			contentType:     "application/json",
			body:            `{"error":{"message":"unavailable","type":"server_error","code":"server_error"}}`,
			wantUnconfirmed: false,
			wantRetryable:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == http.StatusTooManyRequests {
					w.Header().Set("Retry-After", "3")
				}
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			router, err := NewRouter(Config{EndpointPolicy: EndpointPolicy{
				PrivateAllowedHosts: []string{"127.0.0.1"},
				TLSConfig:           server.Client().Transport.(*http.Transport).TLSClientConfig,
			}})
			if err != nil {
				t.Fatal(err)
			}
			conn := runtime.Connection{ID: "cpa", Provider: "openai", APIInferenceType: "responses", BaseURL: server.URL}
			prepared, err := router.Prepare(context.Background(), conn, runtime.Credential{APIKey: "test-key"}, runtime.Call{
				ModelID:  "gpt-6-luna",
				Messages: []runtime.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
				CallType: runtime.CallTypeText,
			})
			if err != nil {
				t.Fatal(err)
			}
			res, err := router.Execute(context.Background(), prepared)
			if err == nil {
				t.Fatal("expected error")
			}
			var uncertain runtime.UnconfirmedError
			gotUnconfirmed := errors.As(err, &uncertain) && uncertain.InferenceUnconfirmed()
			if gotUnconfirmed != tc.wantUnconfirmed {
				t.Fatalf("unconfirmed=%t (want %t), err=%v, stream=%+v", gotUnconfirmed, tc.wantUnconfirmed, err, res.Stream)
			}
			cls := retry.Classify(err, retry.DefaultPolicy())
			if tc.wantUnconfirmed && res.Stream.EventCount == 0 {
				t.Fatalf("expected non-zero stream events for unconfirmed stream: %+v", res.Stream)
			}
			if !tc.wantUnconfirmed && cls.Retryable != tc.wantRetryable {
				t.Fatalf("retryable=%t, want %t (cls=%+v)", cls.Retryable, tc.wantRetryable, cls)
			}
		})
	}
}
