package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-039

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type budgetRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *budgetRecorder) SetWriteDeadline(d time.Time) error { w.deadline = d; return nil }

// A deliberately missing profile stops execution after the gateway has
// validated the budget, without needing a provider or a database.
func TestReferenceWriteDeadline(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewTLSServer(http.NotFoundHandler())
	defer upstream.Close()
	gateway := newContractAPI(t, upstream)
	for _, tc := range []struct {
		ceiling, requested int
		reject, extend     bool
	}{
		{60, 180000, true, false}, {180, 0, false, false}, {180, 60000, false, false}, {180, 180000, false, true}, {180, 180001, true, false},
	} {
		gateway.maxRunDuration = time.Duration(tc.ceiling) * time.Second
		if gateway.executionTimeout(0) != 60*time.Second {
			t.Fatal("ordinary deadline changed")
		}
		r := httptest.NewRequest(http.MethodPost, "/api/v1/run", strings.NewReader(fmt.Sprintf(`{"profileId":"missing","timeoutMs":%d}`, tc.requested)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := &budgetRecorder{ResponseRecorder: httptest.NewRecorder()}
		start := time.Now()
		gateway.Handler().ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), "exceeds the deployment maximum") != tc.reject || w.deadline.IsZero() == tc.extend {
			t.Fatalf("ceiling=%d requested=%d deadline=%v body=%s", tc.ceiling, tc.requested, w.deadline, w.Body.String())
		}
		if tc.extend && (w.deadline.Sub(start) < 195*time.Second || time.Until(w.deadline) > 195*time.Second) {
			t.Fatal("wrong response deadline", w.deadline)
		}
	}
}
