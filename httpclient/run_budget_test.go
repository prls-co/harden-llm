package httpclient

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-039 / TEST-482

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// App #141 measured the first text at 115.619 s and terminal at 142.214 s.
// A lost terminal can cost money. Exercise the real transport deadline and
// response decoder with a virtual clock and count every inference POST.
func TestRunStreamDeadline(t *testing.T) {
	stream := eventBytes(t, fixtureEvents(t))
	for _, tc := range []struct {
		name                  string
		budget                int
		parent, client, limit time.Duration
		success               bool
	}{
		{"legacy", 60000, 0, 0, 75 * time.Second, false},
		{"omitted", 0, 0, 0, 75 * time.Second, false},
		{"explicit", 180000, 0, 0, 195 * time.Second, true},
		{"parent", 180000, 40 * time.Second, 0, 40 * time.Second, false},
		{"transport", 180000, 0, 90 * time.Second, 90 * time.Second, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				input := fixtureRequest(t)
				input.TimeoutMS = tc.budget
				calls := 0
				transport := &http.Client{Timeout: tc.client, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					deadline, ok := r.Context().Deadline()
					if !ok || time.Until(deadline) != tc.limit {
						t.Errorf("wire deadline %v want %v", time.Until(deadline), tc.limit)
					}
					for _, delay := range []time.Duration{115619 * time.Millisecond, 26595 * time.Millisecond} {
						select {
						case <-r.Context().Done():
							return nil, r.Context().Err()
						case <-time.After(delay):
						}
					}
					return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(bytes.NewReader(stream))}, nil
				})}
				client, err := New(Config{BaseURL: "https://fixture.example", APIKey: testAPIKey, HTTPClient: transport})
				if err != nil {
					t.Fatal(err)
				}
				ctx := t.Context()
				if tc.parent > 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.parent)
					defer cancel()
				}
				out, err := client.Run(ctx, input)
				var unknown *UnknownOutcomeError
				if calls != 1 || transport.Timeout != tc.client || (tc.success && (err != nil || out.Result.Status != "succeeded")) || (!tc.success && !errors.As(err, &unknown)) {
					t.Fatalf("POSTs=%d status=%s err=%v", calls, out.Result.Status, err)
				}
			})
		})
	}
}
