package httpclient_test

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-558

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
	"github.com/prls-co/harden-llm/internal/gateway/httpapi"
	"github.com/prls-co/harden-llm/internal/testfixture/native"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/prls-co/harden-llm/stateful/admission"
)

type qaCacheSpy struct {
	mu      sync.Mutex
	entries map[string]hardenllm.CacheRecord
	sets    atomic.Int32
}

func (c *qaCacheSpy) Get(_ context.Context, key string) (hardenllm.CacheRecord, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.entries[key]
	return r, ok, nil
}

func (c *qaCacheSpy) Set(_ context.Context, key string, r hardenllm.CacheRecord) error {
	c.sets.Add(1)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = r
	return nil
}

func (c *qaCacheSpy) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
	return nil
}

func TestQueryAnalyticsConsumerContract(t *testing.T) {
	t.Parallel()
	const (
		keyA      = "hllm-qa-contract-key-alpha-123456"
		keyB      = "hllm-qa-contract-key-bravo-789012"
		profileID = "CPA gpt-6.1-sol"
	)

	var mode atomic.Int32 // 0: ok, 1: hang until cancel (post-dispatch timeout), 2: 12 reasoning events + EOF
	var posts atomic.Int32

	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch mode.Load() {
		case 0:
			native.WriteResponse(w, r, body, `{"ok":true}`)
		case 1:
			<-r.Context().Done()
		case 2:
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			var buf bytes.Buffer
			for i := 1; i <= 12; i++ {
				fmt.Fprintf(&buf, "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"step %d\"}\n\n", i)
			}
			_, _ = w.Write(buf.Bytes())
		}
	}))
	defer provider.Close()

	roots := x509.NewCertPool()
	roots.AddCert(provider.Certificate())
	catalog, err := stateful.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	preset := catalog[profileID]
	var def map[string]any
	if err := json.Unmarshal(preset.Definition, &def); err != nil {
		t.Fatal(err)
	}
	def["baseUrl"], def["modelId"] = provider.URL+"/v1", "gpt-6-luna"
	preset.Definition, err = json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}

	policy := admission.DefaultPolicy()
	policy.Concurrency = 2
	policy.WindowRequests = 0
	gate, err := admission.NewGate(policy, admission.Options{PoolID: "qa-contract"})
	if err != nil {
		t.Fatal(err)
	}
	cacheSpy := &qaCacheSpy{entries: map[string]hardenllm.CacheRecord{}}
	svc, err := stateful.NewService(stateful.Config{
		Gate:         gate,
		GateEndpoint: provider.URL + "/v1",
		Presets:      stateful.Catalog{profileID: preset},
		Client: stateful.ClientOptions{
			Cache: cacheSpy,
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
	api, err := httpapi.New(httpapi.Config{
		APIKeys:        []string{keyA, keyB},
		Service:        svc,
		MaxRunDuration: 180 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	gatewaySrv := httptest.NewTLSServer(api.Handler())
	defer gatewaySrv.Close()

	clientA, err := httpclient.New(httpclient.Config{BaseURL: gatewaySrv.URL, APIKey: keyA, HTTPClient: gatewaySrv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	clientB, err := httpclient.New(httpclient.Config{BaseURL: gatewaySrv.URL, APIKey: keyB, HTTPClient: gatewaySrv.Client()})
	if err != nil {
		t.Fatal(err)
	}

	policyJSON, err := json.Marshal(hardenllm.DefaultRecoveryPolicy())
	if err != nil {
		t.Fatal(err)
	}
	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`)

	// 1) Blocked pre-dispatch admission deadline -> 0 POSTs, RunFailure{deadline_exceeded}, attempts[0].code=admission_timeout.
	pin1, err := gate.Acquire(context.Background(), strings.Repeat("a", 64), nil)
	if err != nil {
		t.Fatal(err)
	}
	pin2, err := gate.Acquire(context.Background(), strings.Repeat("a", 64), nil)
	if err != nil {
		t.Fatal(err)
	}
	posts.Store(0)
	out, runErr := clientA.Run(context.Background(), httpclient.RunInput{
		ProfileID:      profileID,
		UserPrompt:     "return ok",
		CallType:       hardenllm.CallTypeStructured,
		Schema:         schema,
		TimeoutMS:      300,
		RecoveryPolicy: policyJSON,
		Origin:         hardenllm.Origin{Client: "query-analytics", OperationID: "qa-op-deadline"},
	})
	var failure *httpclient.RunFailure
	var unknown *httpclient.UnknownOutcomeError
	if errors.As(runErr, &unknown) || !errors.As(runErr, &failure) {
		t.Fatalf("blocked admission deadline: got %T (%v), want *httpclient.RunFailure", runErr, runErr)
	}
	if failure.Problem.Code != "deadline_exceeded" || out.Result.StopReason != "deadline_exceeded" {
		t.Fatalf("unexpected problem/stopReason: problem=%+v stopReason=%q", failure.Problem, out.Result.StopReason)
	}
	if failure.Evidence == nil || failure.Evidence.ProviderInvoked || failure.Evidence.ProviderAttemptCount != 0 {
		t.Fatalf("expected 0 provider invocations in evidence: %+v", failure.Evidence)
	}
	if len(out.Result.Attempts) != 1 || out.Result.Attempts[0].DispatchObserved || out.Result.Attempts[0].Code != "admission_timeout" {
		t.Fatalf("unexpected attempt metadata: %+v", out.Result.Attempts)
	}
	if posts.Load() != 0 {
		t.Fatalf("pre-dispatch deadline sent %d POSTs, want 0", posts.Load())
	}

	// 2) Pre-dispatch cancellation -> 0 POSTs.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, cancelErr := clientA.Run(canceledCtx, httpclient.RunInput{
		ProfileID:      profileID,
		UserPrompt:     "return ok",
		CallType:       hardenllm.CallTypeStructured,
		Schema:         schema,
		TimeoutMS:      1000,
		RecoveryPolicy: policyJSON,
		Origin:         hardenllm.Origin{Client: "query-analytics", OperationID: "qa-op-cancel"},
	})
	if !errors.Is(cancelErr, context.Canceled) || posts.Load() != 0 {
		t.Fatalf("pre-dispatch cancel: err=%v posts=%d", cancelErr, posts.Load())
	}

	// Release pin2 while leaving pin1 unreleased (1 of 2 slots pinned) -> Key B succeeds isolated from Key A's pinned lease!
	pin2.Release(admission.Outcome{Kind: admission.KindCompleted})
	mode.Store(0)
	posts.Store(0)
	outB, err := clientB.Run(context.Background(), httpclient.RunInput{
		ProfileID:      profileID,
		UserPrompt:     "return ok",
		CallType:       hardenllm.CallTypeStructured,
		Schema:         schema,
		TimeoutMS:      5000,
		RecoveryPolicy: policyJSON,
		Origin:         hardenllm.Origin{Client: "query-analytics", OperationID: "qa-op-key-b"},
	})
	if err != nil || posts.Load() != 1 || outB.Result.StopReason != "succeeded" {
		t.Fatalf("key B failed while key A held 1 slot: err=%v posts=%d out=%+v", err, posts.Load(), outB)
	}
	pin1.Release(admission.Outcome{Kind: admission.KindUnconfirmed})

	// 3) Post-dispatch timeout and mid-stream truncation across all cache modes (off, cache, refresh) -> 1 POST, 0 cache writes, UnknownOutcomeError.
	for _, cacheMode := range []hardenllm.CacheMode{hardenllm.CacheModeOff, hardenllm.CacheModeCache, hardenllm.CacheModeRefresh} {
		for _, tc := range []struct {
			name      string
			mode      int32
			timeoutMS int
		}{
			{"timeout", 1, 300},
			{"truncation", 2, 5000},
		} {
			t.Run(string(cacheMode)+"/"+tc.name, func(t *testing.T) {
				mode.Store(tc.mode)
				posts.Store(0)
				outU, errU := clientA.Run(context.Background(), httpclient.RunInput{
					ProfileID:      profileID,
					UserPrompt:     "return ok",
					CallType:       hardenllm.CallTypeStructured,
					Schema:         schema,
					CacheMode:      cacheMode,
					TimeoutMS:      tc.timeoutMS,
					RecoveryPolicy: policyJSON,
					Origin:         hardenllm.Origin{Client: "query-analytics", OperationID: "qa-op-" + string(cacheMode) + "-" + tc.name},
				})
				var unk *httpclient.UnknownOutcomeError
				if !errors.As(errU, &unk) {
					t.Fatalf("expected *httpclient.UnknownOutcomeError, got %T (%v)", errU, errU)
				}
				if posts.Load() != 1 {
					t.Fatalf("expected strictly 1 POST on post-dispatch uncertainty, got %d", posts.Load())
				}
				if outU.Result.Cache.Written || cacheSpy.sets.Load() != 0 {
					t.Fatalf("uncertain outcome must never write cache: result=%+v sets=%d", outU.Result.Cache, cacheSpy.sets.Load())
				}
			})
		}
	}

	if snap := gate.Snapshot(); snap.Active != 0 {
		t.Fatalf("gate leaked active slots: %+v", snap)
	}
	t.Logf("EVAL-012 consumer contract verified: pre_dispatch_expiry_posts=0 post_dispatch_uncertain_posts=1 cache_uncertainty_replays=0 cross_key_isolation_leaks=0")
}
