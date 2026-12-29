package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-553

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/internal/testfixture/native"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/prls-co/harden-llm/stateful/admission"
)

type failingDeadlineRecorder struct {
	*httptest.ResponseRecorder
	failErr  error
	deadline time.Time
}

func (w *failingDeadlineRecorder) SetWriteDeadline(d time.Time) error {
	if w.failErr != nil {
		return w.failErr
	}
	w.deadline = d
	return nil
}

type memTrackingStore struct {
	mu      sync.Mutex
	records map[string]stateful.TrackingRecord
}

func newMemTrackingStore() *memTrackingStore {
	return &memTrackingStore{records: make(map[string]stateful.TrackingRecord)}
}

func (s *memTrackingStore) ReserveTracking(_ context.Context, scope string, r stateful.TrackingRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scope + ":" + r.ID
	if _, exists := s.records[key]; exists {
		return stateful.ErrTrackingConflict
	}
	s.records[key] = r
	return nil
}

func (s *memTrackingStore) UpdateTracking(_ context.Context, scope string, r stateful.TrackingRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records[scope+":"+r.ID] = r
	return nil
}

func (s *memTrackingStore) LookupTracking(_ context.Context, scope, id string) (stateful.TrackingRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[scope+":"+id]
	if !ok {
		return stateful.TrackingRecord{}, stateful.ErrTrackingNotFound
	}
	return r, nil
}

const cpaGateProfileID = "CPA gpt-6.1-sol"

func newCPAGateHarness(t *testing.T, handler http.HandlerFunc, policy admission.Policy, maxRun time.Duration) (*API, *stateful.Service, *admission.Gate, *httptest.Server, *memTrackingStore) {
	t.Helper()
	provider := httptest.NewTLSServer(handler)
	t.Cleanup(provider.Close)

	roots := x509.NewCertPool()
	roots.AddCert(provider.Certificate())
	catalog, err := stateful.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	preset := catalog[cpaGateProfileID]
	var def map[string]any
	if err := json.Unmarshal(preset.Definition, &def); err != nil {
		t.Fatal(err)
	}
	def["baseUrl"], def["modelId"] = provider.URL+"/v1", "gpt-6-luna"
	preset.Definition, err = json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}

	gate, err := admission.NewGate(policy, admission.Options{PoolID: "cpa-test"})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := stateful.NewService(stateful.Config{
		Gate:         gate,
		GateEndpoint: provider.URL + "/v1",
		Presets:      stateful.Catalog{cpaGateProfileID: preset},
		Client: stateful.ClientOptions{
			Connections: []hardenllm.Connection{{
				ID:       preset.Binding.DeploymentUpstreamID,
				Provider: def["provider"].(string),
				Protocol: def["apiInferenceType"].(string),
				BaseURL:  provider.URL + "/v1",
				APIKey:   "synthetic-provider-key",
			}},
			DefaultConnection: preset.Binding.DeploymentUpstreamID,
			EndpointPolicy: hardenllm.EndpointPolicy{
				AllowedHosts:        []string{"127.0.0.1"},
				PrivateAllowedHosts: []string{"127.0.0.1"},
				TLSConfig:           &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	api, err := New(Config{
		APIKeys:        []string{proxyTestToken},
		Service:        svc,
		MaxRunDuration: maxRun,
	})
	if err != nil {
		t.Fatal(err)
	}
	tStore := newMemTrackingStore()
	api.tracking = tStore
	return api, svc, gate, provider, tStore
}

func TestCPAGatePreDispatchCancelAndAdmissionTimeout(t *testing.T) {
	t.Parallel()
	var posts atomic.Int32
	p := admission.DefaultPolicy()
	p.Concurrency = 1
	p.WindowRequests = 0

	tickCh := make(chan time.Time, 8)
	api, _, gate, _, _ := newCPAGateHarness(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		native.WriteResponse(w, r, body, "ok")
	}, p, 180*time.Second)
	api.trackingTicks = func() (<-chan time.Time, func()) { return tickCh, func() {} }

	gatewaySrv := httptest.NewTLSServer(api.Handler())
	defer gatewaySrv.Close()

	client, err := httpclient.New(httpclient.Config{
		BaseURL:    gatewaySrv.URL,
		APIKey:     proxyTestToken,
		HTTPClient: gatewaySrv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pin the single slot so queued callers block in gate.Acquire.
	pinned, err := gate.Acquire(context.Background(), strings.Repeat("f", 64), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer pinned.Release(admission.Outcome{Kind: admission.KindCompleted})

	// 1) Pre-dispatch canceled context across /v1/responses and /v1/chat/completions -> 0 POSTs.
	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	for _, route := range []struct {
		path string
		body string
	}{
		{"/v1/responses", `{"model":"gpt-6-luna","input":"hi"}`},
		{"/v1/chat/completions", `{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}]}`},
	} {
		req := httptest.NewRequest(http.MethodPost, route.path, strings.NewReader(route.body)).WithContext(canceledCtx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		rec := httptest.NewRecorder()
		api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestTimeout || !strings.Contains(rec.Body.String(), `"code":"request_canceled"`) || rec.Header().Get("x-should-retry") == "false" {
			t.Fatalf("%s pre-dispatch cancel: code=%d headers=%v body=%s", route.path, rec.Code, rec.Header(), rec.Body.String())
		}
	}

	// 2) Pre-dispatch admission timeout on /v1/responses with X-HLLM-Tracking-ID observing pool_capacity.
	trackID := "a60f21da-604f-4fe3-a039-23382ec6b313"
	var sawPoolCapacity atomic.Bool
	donePoll := make(chan struct{})
	go func() {
		defer close(donePoll)
		for i := 0; i < 150; i++ {
			select {
			case tickCh <- time.Now():
			default:
			}
			statusReq := httptest.NewRequest(http.MethodGet, "/v1/requests/"+trackID, nil)
			statusReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
			statusRec := httptest.NewRecorder()
			api.Handler().ServeHTTP(statusRec, statusReq)
			if statusRec.Code == http.StatusOK && strings.Contains(statusRec.Body.String(), `"stage":"admission_wait"`) && strings.Contains(statusRec.Body.String(), `"reason":"pool_capacity"`) {
				sawPoolCapacity.Store(true)
				return
			}
			time.Sleep(3 * time.Millisecond)
		}
	}()

	respReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-6-luna","input":"hi","harden":{"timeout_ms":300}}`))
	respReq.Header.Set("Content-Type", "application/json")
	respReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
	respReq.Header.Set(trackingHeader, trackID)
	respRec := httptest.NewRecorder()
	api.Handler().ServeHTTP(respRec, respReq)
	<-donePoll
	if respRec.Code != http.StatusGatewayTimeout || !strings.Contains(respRec.Body.String(), `"code":"admission_timeout"`) || respRec.Header().Get("x-should-retry") == "false" {
		t.Fatalf("/v1/responses admission timeout: code=%d headers=%v body=%s", respRec.Code, respRec.Header(), respRec.Body.String())
	}
	if !sawPoolCapacity.Load() {
		t.Fatal("expected X-HLLM-Tracking-ID to observe admission_wait reason=pool_capacity")
	}

	// /v1/chat/completions pre-dispatch admission timeout -> 504 admission_timeout without x-should-retry: false.
	chatReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}],"harden":{"timeout_ms":300}}`))
	chatReq.Header.Set("Content-Type", "application/json")
	chatReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
	chatRec := httptest.NewRecorder()
	api.Handler().ServeHTTP(chatRec, chatReq)
	if chatRec.Code != http.StatusGatewayTimeout || !strings.Contains(chatRec.Body.String(), `"code":"admission_timeout"`) || chatRec.Header().Get("x-should-retry") == "false" {
		t.Fatalf("/v1/chat/completions admission timeout: code=%d headers=%v body=%s", chatRec.Code, chatRec.Header(), chatRec.Body.String())
	}

	// 3) Pre-dispatch admission timeout on /api/v1/run via httpclient (SSE) -> RunFailure{deadline_exceeded}, stopReason=deadline_exceeded, attempts[0].code=admission_timeout, 0 POSTs.
	defaultPolicyJSON, err := json.Marshal(hardenllm.DefaultRecoveryPolicy())
	if err != nil {
		t.Fatal(err)
	}
	runOutcome, runErr := client.Run(context.Background(), httpclient.RunInput{
		ProfileID:      cpaGateProfileID,
		UserPrompt:     "Return hello",
		CallType:       "text",
		TimeoutMS:      300,
		RecoveryPolicy: defaultPolicyJSON,
		Origin:         hardenllm.Origin{Client: "qa-test", OperationID: "op-admission-timeout"},
	})
	var runFailure *httpclient.RunFailure
	var unknownErr *httpclient.UnknownOutcomeError
	if errors.As(runErr, &unknownErr) || !errors.As(runErr, &runFailure) {
		t.Fatalf("expected *httpclient.RunFailure (not UnknownOutcomeError), got %T: %v", runErr, runErr)
	}
	if runFailure.Problem.Code != "deadline_exceeded" || runOutcome.Result.StopReason != "deadline_exceeded" {
		t.Fatalf("unexpected RunFailure problem/stopReason: problem=%+v result=%+v", runFailure.Problem, runOutcome.Result)
	}
	if runFailure.Evidence == nil || runFailure.Evidence.ProviderInvoked || runFailure.Evidence.ProviderAttemptCount != 0 {
		t.Fatalf("expected zero provider invocation evidence: %+v", runFailure.Evidence)
	}
	if len(runOutcome.Result.Attempts) != 1 || runOutcome.Result.Attempts[0].ProviderUsed || runOutcome.Result.Attempts[0].DispatchObserved || runOutcome.Result.Attempts[0].Code != "admission_timeout" {
		t.Fatalf("unexpected pre-dispatch attempt facts: %+v", runOutcome.Result.Attempts)
	}
	if posts.Load() != 0 {
		t.Fatalf("pre-dispatch cancel/timeout sent %d upstream POSTs, want 0", posts.Load())
	}
}

func TestCPAGateWithBeforeDispatchHook(t *testing.T) {
	t.Parallel()
	var posts atomic.Int32
	p := admission.DefaultPolicy()
	p.Concurrency = 4
	p.WindowRequests = 0
	_, svc, gate, _, _ := newCPAGateHarness(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		native.WriteResponse(w, r, body, "ok")
	}, p, 60*time.Second)

	scope := strings.Repeat("a", 64)
	coreClient, err := svc.ClientForKey(scope)
	if err != nil {
		t.Fatal(err)
	}

	// Failing hook aborts after gate.Acquire with 0 POSTs and frees the slot.
	sentinel := errors.New("mark_dispatched_failed")
	var activeDuringHook int
	failCtx := stateful.WithBeforeDispatch(context.Background(), func(context.Context) error {
		activeDuringHook = gate.Snapshot().Active
		return sentinel
	})
	_, err = coreClient.Call(failCtx, hardenllm.Request{
		ModelID:        "gpt-6-luna",
		Messages:       []hardenllm.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
		CallType:       hardenllm.CallTypeText,
		RecoveryPolicy: hardenllm.RecoveryPolicy{MaxAttempts: 1, RetryOn: []hardenllm.RecoveryCategory{}},
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error from WithBeforeDispatch, got %v", err)
	}
	if activeDuringHook != 1 {
		t.Fatalf("expected gate.Active==1 inside WithBeforeDispatch, got %d", activeDuringHook)
	}
	if posts.Load() != 0 || gate.Snapshot().Active != 0 {
		t.Fatalf("expected 0 POSTs and 0 active leases after failed hook, got posts=%d active=%d", posts.Load(), gate.Snapshot().Active)
	}

	// Succeeding hook proceeds cleanly and sends 1 POST.
	okCtx := stateful.WithBeforeDispatch(context.Background(), func(context.Context) error {
		if gate.Snapshot().Active != 1 {
			return errors.New("slot not held during hook")
		}
		return nil
	})
	res, err := coreClient.Call(okCtx, hardenllm.Request{
		ModelID:        "gpt-6-luna",
		Messages:       []hardenllm.Message{{Role: "user", Content: json.RawMessage(`"hi"`)}},
		CallType:       hardenllm.CallTypeText,
		RecoveryPolicy: hardenllm.RecoveryPolicy{MaxAttempts: 1, RetryOn: []hardenllm.RecoveryCategory{}},
	})
	if err != nil || res.Output != "ok" || posts.Load() != 1 || gate.Snapshot().Active != 0 {
		t.Fatalf("unexpected success hook outcome: err=%v out=%v posts=%d active=%d", err, res.Output, posts.Load(), gate.Snapshot().Active)
	}
}

func TestCPAGateSharedExtendWriteDeadlineAcrossSyncRoutes(t *testing.T) {
	t.Parallel()
	var posts atomic.Int32
	p := admission.DefaultPolicy()
	api, _, _, _, _ := newCPAGateHarness(t, func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		native.WriteResponse(w, r, body, "ok")
	}, p, 180*time.Second)

	routes := []struct {
		path string
		body string
	}{
		{"/v1/responses", `{"model":"gpt-6-luna","input":"hi","harden":{"timeout_ms":180000}}`},
		{"/v1/chat/completions", `{"model":"gpt-6-luna","messages":[{"role":"user","content":"hi"}],"harden":{"timeout_ms":180000}}`},
		{"/api/v1/run", fmt.Sprintf(`{"profileId":%q,"userPrompt":"hi","callType":"text","timeoutMs":180000,"recoveryPolicy":{"maxAttempts":1,"retryOn":[],"backoff":{"baseDelayMs":0,"maxDelayMs":0},"jsonRepair":null,"rerun":null}}`, cpaGateProfileID)},
	}

	// Failing SetWriteDeadline fails fast with HTTP 503 and 0 POSTs across all 3 synchronous routes.
	for _, rt := range routes {
		req := httptest.NewRequest(http.MethodPost, rt.path, strings.NewReader(rt.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		rec := &failingDeadlineRecorder{ResponseRecorder: httptest.NewRecorder(), failErr: errors.New("deadline unsupported")}
		api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s failing SetWriteDeadline status=%d, want 503 (body=%s)", rt.path, rec.Code, rec.Body.String())
		}
	}
	if posts.Load() != 0 {
		t.Fatalf("expected 0 POSTs when SetWriteDeadline fails, got %d", posts.Load())
	}

	// Working SetWriteDeadline sets ~195s write deadline across all 3 synchronous routes.
	for _, rt := range routes {
		req := httptest.NewRequest(http.MethodPost, rt.path, strings.NewReader(rt.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		rec := &failingDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		start := time.Now()
		api.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s extended run failed: status=%d body=%s", rt.path, rec.Code, rec.Body.String())
		}
		if rec.deadline.Sub(start) < 194*time.Second || rec.deadline.Sub(start) > 196*time.Second {
			t.Fatalf("%s write deadline delta=%v, want ~195s", rt.path, rec.deadline.Sub(start))
		}
	}
}

func TestCPAGatePostDispatchUncertaintyLuna180sAndSafeRecovery(t *testing.T) {
	t.Parallel()
	var mode atomic.Int32
	var stepPosts atomic.Int32

	p := admission.DefaultPolicy()
	p.WindowRequests = 0
	api, _, gate, _, _ := newCPAGateHarness(t, func(w http.ResponseWriter, r *http.Request) {
		n := stepPosts.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch mode.Load() {
		case 0:
			native.WriteResponse(w, r, body, `{"answer":"luna-ok"}`)
		case 1:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			var buf bytes.Buffer
			for i := 1; i <= 12; i++ {
				fmt.Fprintf(&buf, "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"r%d\"}\n\n", i)
			}
			buf.WriteString(`data: {"type":"response.failed","error":{"message":"midstream drop","status":503,"code":"server_error","type":"server_error"}}` + "\n\n")
			_, _ = w.Write(buf.Bytes())
		case 2:
			<-r.Context().Done()
		case 3:
			if n == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"message":"busy","type":"rate_limit_error","code":"rate_limit_exceeded"}}`))
				return
			}
			native.WriteResponse(w, r, body, `{"answer":"recovered-after-429"}`)
		case 4:
			if n == 1 {
				native.WriteResponse(w, r, body, `not-valid-json`)
				return
			}
			native.WriteResponse(w, r, body, `{"answer":"repaired"}`)
		}
	}, p, 180*time.Second)

	gatewaySrv := httptest.NewTLSServer(api.Handler())
	defer gatewaySrv.Close()
	client, err := httpclient.New(httpclient.Config{
		BaseURL:    gatewaySrv.URL,
		APIKey:     proxyTestToken,
		HTTPClient: gatewaySrv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	schema := json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"],"additionalProperties":false}`)
	defaultPolicyJSON, err := json.Marshal(hardenllm.DefaultRecoveryPolicy())
	if err != nil {
		t.Fatal(err)
	}

	// Case 0: Luna 180s budget completes cleanly via SSE.
	mode.Store(0)
	stepPosts.Store(0)
	runOut, err := client.Run(context.Background(), httpclient.RunInput{
		ProfileID:      cpaGateProfileID,
		UserPrompt:     "Return JSON",
		CallType:       "structured",
		Schema:         schema,
		TimeoutMS:      180000,
		RecoveryPolicy: defaultPolicyJSON,
	})
	if err != nil || stepPosts.Load() != 1 || runOut.Result.StopReason != "succeeded" {
		t.Fatalf("Luna 180s run failed: err=%v posts=%d out=%+v", err, stepPosts.Load(), runOut)
	}

	// Case 1: 12 reasoning events + response.failed -> 1 POST, never retried, UnknownOutcomeError on both /api/v1/run and /v1/responses.
	mode.Store(1)
	stepPosts.Store(0)
	_, err = client.Run(context.Background(), httpclient.RunInput{
		ProfileID:      cpaGateProfileID,
		UserPrompt:     "Return JSON",
		CallType:       "structured",
		Schema:         schema,
		TimeoutMS:      5000,
		RecoveryPolicy: defaultPolicyJSON,
	})
	var unknown *httpclient.UnknownOutcomeError
	if !errors.As(err, &unknown) || stepPosts.Load() != 1 {
		t.Fatalf("midstream reasoning failure on /api/v1/run: err=%T (%v), posts=%d (want 1)", err, err, stepPosts.Load())
	}

	stepPosts.Store(0)
	respReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-6-luna","input":"hi"}`))
	respReq.Header.Set("Content-Type", "application/json")
	respReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
	respRec := httptest.NewRecorder()
	api.Handler().ServeHTTP(respRec, respReq)
	if respRec.Header().Get("x-should-retry") != "false" || !strings.Contains(respRec.Body.String(), `"code":"execution_unconfirmed"`) || stepPosts.Load() != 1 {
		t.Fatalf("midstream reasoning failure on /v1/responses: code=%d headers=%v body=%s posts=%d", respRec.Code, respRec.Header(), respRec.Body.String(), stepPosts.Load())
	}

	// Case 2: Post-dispatch timeout -> 1 POST, execution_unconfirmed + x-should-retry: false.
	mode.Store(2)
	stepPosts.Store(0)
	_, err = client.Run(context.Background(), httpclient.RunInput{
		ProfileID:      cpaGateProfileID,
		UserPrompt:     "Return JSON",
		CallType:       "structured",
		Schema:         schema,
		TimeoutMS:      300,
		RecoveryPolicy: defaultPolicyJSON,
	})
	if !errors.As(err, &unknown) || stepPosts.Load() != 1 {
		t.Fatalf("post-dispatch timeout on /api/v1/run: err=%T (%v), posts=%d", err, err, stepPosts.Load())
	}

	// Case 3: Confirmed safe pre-output 429 retries and succeeds within budget.
	mode.Store(3)
	stepPosts.Store(0)
	runOut, err = client.Run(context.Background(), httpclient.RunInput{
		ProfileID:      cpaGateProfileID,
		UserPrompt:     "Return JSON",
		CallType:       "structured",
		Schema:         schema,
		TimeoutMS:      10000,
		RecoveryPolicy: defaultPolicyJSON,
	})
	if err != nil || stepPosts.Load() != 2 {
		t.Fatalf("pre-output 429 recovery failed: err=%v posts=%d", err, stepPosts.Load())
	}

	// Case 4: Completed malformed structured response runs JSON repair and succeeds within budget.
	mode.Store(4)
	stepPosts.Store(0)
	runOut, err = client.Run(context.Background(), httpclient.RunInput{
		ProfileID:      cpaGateProfileID,
		UserPrompt:     "Return JSON",
		CallType:       "structured",
		Schema:         schema,
		TimeoutMS:      10000,
		RecoveryPolicy: defaultPolicyJSON,
	})
	if err != nil || stepPosts.Load() != 2 || !runOut.Result.UsedRepair {
		t.Fatalf("structured JSON repair failed: err=%v posts=%d usedRepair=%t", err, stepPosts.Load(), runOut.Result.UsedRepair)
	}
	if snap := gate.Snapshot(); snap.Active != 0 {
		t.Fatalf("gate leaked active leases: %+v", snap)
	}
}
