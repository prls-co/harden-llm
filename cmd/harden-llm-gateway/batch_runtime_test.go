package main

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-557

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/internal/gateway"
	"github.com/prls-co/harden-llm/internal/redaction"
	"github.com/prls-co/harden-llm/internal/testfixture/native"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/prls-co/harden-llm/stateful/admission"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"gopkg.in/yaml.v3"
)

func TestSingleServiceBatchAndGateTelemetry(t *testing.T) {
	t.Parallel()

	t.Run("retired CLI subcommands hit unknown command", func(t *testing.T) {
		for _, subcmd := range []string{"worker", "batch-upgrade", "batch-policy"} {
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), []string{subcmd}, &stdout, &stderr, func(string) string { return "" })
			if err == nil || !strings.Contains(err.Error(), "unknown command") {
				t.Fatalf("subcommand %q: err=%v, want unknown command", subcmd, err)
			}
		}
	})

	t.Run("single stateful service and env gate shared across HTTP and batch activities", func(t *testing.T) {
		batchSource, err := os.ReadFile("batch.go")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(batchSource), "stateful.NewClient(") || strings.Contains(string(batchSource), "providers.NewRouter(") {
			t.Fatal("batch.go must reuse the single stateful.Service rather than constructing a second client or router")
		}

		var dispatches atomic.Int32
		provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			dispatches.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			native.WriteResponse(w, r, body, `{"ok":true}`)
		}))
		defer provider.Close()

		policy := admission.DefaultPolicy()
		policy.Concurrency = 1
		policy.Burst = 1
		policy.WindowRequests = 0
		gate, err := admission.NewGate(policy, admission.Options{PoolID: "single-service-pool"})
		if err != nil {
			t.Fatal(err)
		}

		roots := x509.NewCertPool()
		roots.AddCert(provider.Certificate())
		var stdout, stderr bytes.Buffer
		tr, err := gateway.NewTelemetryRuntime(context.Background(), gateway.TelemetryRuntimeConfig{
			ServiceName: "harden-llm-gateway", Environment: "test", Release: "test",
			Stdout: &stdout, Stderr: &stderr,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tr.Shutdown(context.Background()) }()

		service, err := stateful.NewService(stateful.Config{
			Gate:         gate,
			GateEndpoint: provider.URL + "/v1",
			Client: stateful.ClientOptions{
				Connections: []hardenllm.Connection{{
					ID: "cpa", Provider: "cpa", Protocol: "responses",
					BaseURL: provider.URL + "/v1", APIKey: "synthetic-cpa-secret",
				}},
				DefaultConnection: "cpa",
				EndpointPolicy: hardenllm.EndpointPolicy{
					PrivateAllowedHosts: []string{"127.0.0.1"},
					TLSConfig:           &tls.Config{RootCAs: roots},
				},
				Logger: tr.Logger(),
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		acts := newBatchActivities(nil, nil, service, tr)
		sum := sha256.Sum256([]byte("synthetic-api-key"))
		scope := hex.EncodeToString(sum[:])

		// Hold the lone gate slot: both HTTP ClientForKey and batch Activities.Execute must block on the same gate.
		held, err := gate.Acquire(context.Background(), scope, nil)
		if err != nil {
			t.Fatal(err)
		}
		shortCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		req := hardenllm.Request{
			ModelID:        "gpt-6-luna",
			CallType:       hardenllm.CallTypeText,
			Messages:       []hardenllm.Message{{Role: "user", Content: json.RawMessage(`"hello"`)}},
			CacheMode:      hardenllm.CacheModeOff,
			RecoveryPolicy: hardenllm.RecoveryPolicy{MaxAttempts: 1, RetryOn: []hardenllm.RecoveryCategory{}},
		}
		if _, err := acts.Execute(shortCtx, scope, req); !stateful.IsAdmissionTimeout(err) {
			t.Fatalf("batch Execute did not share gate with service: err=%v", err)
		}
		if dispatches.Load() != 0 {
			t.Fatalf("blocked batch Execute dispatched %d times, want 0", dispatches.Load())
		}
		held.Release(admission.Outcome{Kind: admission.KindNeverDispatched})

		// Once released, both batch Execute and ordinary ClientForKey succeed over the same service/gate.
		if _, err := acts.Execute(context.Background(), scope, req); err != nil {
			t.Fatalf("batch Execute after release failed: %v", err)
		}
		httpClient, err := service.ClientForKey(scope)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := httpClient.Call(context.Background(), req); err != nil {
			t.Fatalf("HTTP ClientForKey after release failed: %v", err)
		}
		if dispatches.Load() != 2 {
			t.Fatalf("dispatches=%d, want 2", dispatches.Load())
		}
	})

	t.Run("five direct OTel CPA gate gauges report live gate state", func(t *testing.T) {
		now := time.Unix(1000, 0).UTC()
		clock := func() time.Time { return now }
		policy := admission.DefaultPolicy()
		policy.Concurrency = 1
		policy.Burst = 2
		policy.WindowRequests = 0
		gate, err := admission.NewGate(policy, admission.Options{PoolID: "otel-pool", Now: clock})
		if err != nil {
			t.Fatal(err)
		}
		reader := sdkmetric.NewManualReader()
		meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		defer func() { _ = meterProvider.Shutdown(context.Background()) }()
		telem, err := gateway.NewTelemetry(nil, meterProvider)
		if err != nil {
			t.Fatal(err)
		}
		if err := telem.RegisterCPAGate(func() gateway.CPAGateSnapshot {
			s := gate.Snapshot()
			return gateway.CPAGateSnapshot{
				Active: s.Active, OldestActiveAgeMS: s.OldestActiveAgeMS,
				Waiters: s.Waiters, Cooling: s.Cooling, Paused: s.Paused,
			}
		}); err != nil {
			t.Fatal(err)
		}

		collect := func() map[string]int64 {
			var rm metricdata.ResourceMetrics
			if err := reader.Collect(context.Background(), &rm); err != nil {
				t.Fatal(err)
			}
			got := map[string]int64{}
			for _, sm := range rm.ScopeMetrics {
				for _, m := range sm.Metrics {
					if g, ok := m.Data.(metricdata.Gauge[int64]); ok && len(g.DataPoints) > 0 {
						got[m.Name] = g.DataPoints[0].Value
					}
				}
			}
			return got
		}

		// Acquire 1 slot, advance clock 12.5s, park 1 waiter so active=1, oldest_active_age_ms=12500, waiters=1.
		lease, err := gate.Acquire(context.Background(), strings.Repeat("a", 64), nil)
		if err != nil {
			t.Fatal(err)
		}
		waitCtx, cancelWait := context.WithCancel(context.Background())
		waiting := make(chan struct{}, 1)
		waitDone := make(chan error, 1)
		go func() {
			_, e := gate.Acquire(waitCtx, strings.Repeat("b", 64), func(admission.WaitState) {
				select {
				case waiting <- struct{}{}:
				default:
				}
			})
			waitDone <- e
		}()
		<-waiting
		now = now.Add(12500 * time.Millisecond)

		m1 := collect()
		for name, want := range map[string]int64{
			"hllm_cpa_gate_active":               1,
			"hllm_cpa_gate_oldest_active_age_ms": 12500,
			"hllm_cpa_gate_waiters":              1,
			"hllm_cpa_gate_cooling":              0,
			"hllm_cpa_gate_paused":               0,
		} {
			if m1[name] != want {
				t.Errorf("gauge %s = %d, want %d (all=%v)", name, m1[name], want, m1)
			}
		}

		cancelWait()
		<-waitDone
		// Release with 429 throttle -> cooling=1, active=0; then release policy -> paused=1.
		lease.Release(admission.Outcome{Kind: admission.KindRejected, RetryAfter: 30 * time.Second, Dispatched: now})
		m2 := collect()
		if m2["hllm_cpa_gate_active"] != 0 || m2["hllm_cpa_gate_cooling"] != 1 || m2["hllm_cpa_gate_paused"] != 0 {
			t.Errorf("cooling snapshot = %v, want active=0 cooling=1 paused=0", m2)
		}

		now = now.Add(31 * time.Second)
		probeLease, err := gate.Acquire(context.Background(), strings.Repeat("a", 64), nil)
		if err != nil {
			t.Fatal(err)
		}
		probeLease.Release(admission.Outcome{Kind: admission.KindPolicy, Dispatched: now})
		m3 := collect()
		if m3["hllm_cpa_gate_paused"] != 1 {
			t.Errorf("paused snapshot = %v, want paused=1", m3)
		}
	})

	t.Run("Prometheus CPA gate alert rules parse and match required thresholds", func(t *testing.T) {
		root := filepath.Clean(filepath.Join("..", ".."))
		rulePath := filepath.Join(root, "deploy", "prometheus", "rules", "harden-llm-cpa-gate.yaml")
		raw, err := os.ReadFile(rulePath)
		if err != nil {
			t.Fatalf("read %s: %v", rulePath, err)
		}
		var doc struct {
			Groups []struct {
				Name  string `yaml:"name"`
				Rules []struct {
					Alert string `yaml:"alert"`
					Expr  string `yaml:"expr"`
					For   string `yaml:"for"`
				} `yaml:"rules"`
			} `yaml:"groups"`
		}
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", rulePath, err)
		}
		if len(doc.Groups) != 1 || len(doc.Groups[0].Rules) < 3 {
			t.Fatalf("unexpected alert groups: %+v", doc.Groups)
		}
		var sawWedged, sawStuckWaiters, sawPaused bool
		for _, r := range doc.Groups[0].Rules {
			if strings.Contains(r.Expr, "hllm_cpa_gate_oldest_active_age_ms") && strings.Contains(r.Expr, "360000") && r.For == "1m" {
				sawWedged = true
			}
			if strings.Contains(r.Expr, "hllm_cpa_gate_waiters") && strings.Contains(r.Expr, "hllm_cpa_gate_active") && strings.Contains(r.Expr, "hllm_cpa_gate_cooling") && r.For == "2m" {
				sawStuckWaiters = true
			}
			if strings.Contains(r.Expr, "hllm_cpa_gate_paused") && r.For == "1m" {
				sawPaused = true
			}
		}
		if !sawWedged || !sawStuckWaiters || !sawPaused {
			t.Fatalf("missing required CPA gate alert rules: wedged=%t stuck=%t paused=%t rules=%+v", sawWedged, sawStuckWaiters, sawPaused, doc.Groups[0].Rules)
		}

		promRaw, err := os.ReadFile(filepath.Join(root, "deploy", "prometheus", "prometheus.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(promRaw), "/etc/prometheus/rules/harden-llm-cpa-gate.yaml") {
			t.Fatal("deploy/prometheus/prometheus.yaml does not register harden-llm-cpa-gate.yaml")
		}
	})

	t.Run("redacted structured metadata logs omit secrets and prompt text", func(t *testing.T) {
		const (
			secretCPA    = "sk-cpa-super-secret-value-987654321"
			secretBearer = "hllm-bearer-secret-value-123456789"
			secretPrompt = "CONFIDENTIAL_USER_PROMPT_DO_NOT_LOG"
		)
		var stdout, stderr bytes.Buffer
		redactor := redaction.New(secretCPA, secretBearer, secretPrompt)
		tr, err := gateway.NewTelemetryRuntime(context.Background(), gateway.TelemetryRuntimeConfig{
			ServiceName: "harden-llm-gateway", Environment: "test", Release: "test",
			Stdout: &stdout, Stderr: &stderr, Redactor: redactor,
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tr.Shutdown(context.Background()) }()

		tr.Logger().WarnContext(context.Background(), "cpa metadata failure",
			"stage", "mark_dispatched",
			"duration_ms", 42,
			"error_class", "storage_unavailable",
			"pool_id", "shared-cpa",
			"job_id", "00000000-0000-4000-8000-000000000001",
			"item_index", 3,
			"authorization", "Bearer "+secretBearer,
			"prompt", secretPrompt,
			"error", errors.New("upstream failed with "+secretCPA+" for "+secretPrompt),
		)

		out := stdout.String()
		for _, forbidden := range []string{secretCPA, secretBearer, secretPrompt} {
			if strings.Contains(out, forbidden) {
				t.Fatalf("structured log leaked sensitive material %q in %s", forbidden, out)
			}
		}
		for _, required := range []string{`"stage":"mark_dispatched"`, `"duration_ms":42`, `"error_class":"storage_unavailable"`, `"pool_id":"shared-cpa"`} {
			if !strings.Contains(out, required) {
				t.Fatalf("structured log missing %s in %s", required, out)
			}
		}
		_ = io.Discard
	})
}
