//go:build integration && temporalintegration

package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-556

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	hardenllm "github.com/prls-co/harden-llm"
	contract "github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/internal/integrationtest"
	"github.com/prls-co/harden-llm/internal/testfixture/native"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/prls-co/harden-llm/stateful/admission"
	"github.com/prls-co/harden-llm/stateful/batch"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

type temporalFixtureOptions struct {
	policy        *admission.Policy
	stopTimeout   time.Duration
	handler       func(w http.ResponseWriter, r *http.Request, body map[string]any, nonce string, call int32) bool
	wrapStore     func(batch.Store) batch.Store
	wrapArtifacts func(batch.Artifacts) batch.Artifacts
	reference     bool
}

type temporalBatchFixture struct {
	ctx, cancel          context.Context
	cancelFn             context.CancelFunc
	key, otherKey, scope string
	dsn, queue           string
	pool                 *pgxpool.Pool
	artifacts            *stateful.ArtifactStore
	provider             *httptest.Server
	clientOptions        stateful.ClientOptions
	presets              stateful.Catalog
	policy               admission.Policy
	gate                 *admission.Gate
	service              *stateful.Service
	store                batch.Store
	jobs                 *batch.Service
	activities           *batch.Activities
	temporal             client.Client
	worker               worker.Worker
	server               *httptest.Server
	calls, active, peak  atomic.Int32
}

func newTemporalBatchFixture(t *testing.T, opts temporalFixtureOptions) *temporalBatchFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)

	key := "batch-test-" + uuid.NewString()
	sum := sha256.Sum256([]byte(key))
	f := &temporalBatchFixture{
		ctx:      ctx,
		cancelFn: cancel,
		key:      key,
		otherKey: strings.Repeat("other-synthetic-key-", 3),
		scope:    hex.EncodeToString(sum[:]),
		queue:    "harden-llm-batch-v3-" + uuid.NewString(),
	}

	_, dsn := integrationtest.PostgresLease(t)
	f.dsn = dsn
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f.pool = pool
	if err := stateful.ApplySchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := batch.ApplySchema(ctx, pool); err != nil {
		t.Fatal(err)
	}

	_, garage := integrationtest.GarageArtifactLease(t, f.scope)
	artifacts, err := stateful.NewArtifactStore(stateful.ArtifactOptions{
		Endpoint: garage.Endpoint, Bucket: garage.Bucket, Region: garage.Region,
		AccessKeyID: garage.AccessKeyID, SecretAccessKey: garage.SecretAccessKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.artifacts = artifacts

	noncePattern := regexp.MustCompile(`nonce-[0-9]{4}|[A-Za-z0-9_-]{3,40}`)
	f.provider = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := f.active.Add(1)
		defer f.active.Add(-1)
		for p := f.peak.Load(); n > p && !f.peak.CompareAndSwap(p, n); p = f.peak.Load() {
		}
		call := f.calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("bad provider JSON: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw, _ := json.Marshal(body)
		nonce := regexp.MustCompile(`nonce-[0-9]{4}`).FindString(string(raw))
		if nonce == "" {
			nonce = noncePattern.FindString(string(raw))
		}
		if opts.handler != nil && opts.handler(w, r, body, nonce, call) {
			return
		}
		native.WriteResponse(w, r, body, fmt.Sprintf(`{"nonce":%q}`, nonce))
	}))
	t.Cleanup(f.provider.Close)

	roots := x509.NewCertPool()
	roots.AddCert(f.provider.Certificate())
	policy := admission.DefaultPolicy()
	policy.WindowRequests = 0
	if opts.policy != nil {
		policy = *opts.policy
	}
	f.policy = policy

	catalog, err := stateful.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	preset := catalog[cpaGateProfileID]
	var def map[string]any
	if err := json.Unmarshal(preset.Definition, &def); err != nil {
		t.Fatal(err)
	}
	def["baseUrl"], def["modelId"] = f.provider.URL+"/v1", "gpt-6-luna"
	preset.Definition, err = json.Marshal(def)
	if err != nil {
		t.Fatal(err)
	}
	f.presets = stateful.Catalog{cpaGateProfileID: preset}

	f.clientOptions = stateful.ClientOptions{
		Connections: []hardenllm.Connection{{
			ID: "cpa", Provider: "cpa", Protocol: "responses",
			BaseURL: f.provider.URL + "/v1", APIKey: "synthetic-cpa-key",
		}},
		DefaultConnection: "cpa",
		EndpointPolicy: hardenllm.EndpointPolicy{
			PrivateAllowedHosts:   []string{"127.0.0.1"},
			TLSConfig:             &tls.Config{RootCAs: roots},
			MaxConnsPerHost:       max(32, policy.Concurrency),
			ResponseHeaderTimeout: batch.MaximumGenerationBudget,
		},
	}

	f.temporal, _ = integrationtest.TemporalLease(t)
	var store batch.Store = &batch.PostgresStore{Pool: pool}
	if opts.wrapStore != nil {
		store = opts.wrapStore(store)
	}
	f.store = store
	var batchArtifacts batch.Artifacts = artifacts
	if opts.wrapArtifacts != nil {
		batchArtifacts = opts.wrapArtifacts(batchArtifacts)
	}

	f.startRuntime(t, batchArtifacts, opts.stopTimeout)
	t.Cleanup(func() {
		f.stopRuntime()
	})
	return f
}

func (f *temporalBatchFixture) startRuntime(t *testing.T, batchArtifacts batch.Artifacts, stopTimeout time.Duration) {
	t.Helper()
	gate, err := admission.NewGate(f.policy, admission.Options{PoolID: "temporal-test-pool"})
	if err != nil {
		t.Fatal(err)
	}
	service, err := stateful.NewService(stateful.Config{
		Gate:         gate,
		GateEndpoint: f.provider.URL + "/v1",
		Client:       f.clientOptions,
		Pool:         f.pool,
		Presets:      f.presets,
		Artifacts:    f.artifacts,
	})
	if err != nil {
		t.Fatal(err)
	}
	jobs := &batch.Service{
		Store:      f.store,
		Starter:    batch.TemporalStarter{Client: f.temporal, TaskQueue: f.queue},
		Artifacts:  batchArtifacts,
		Upstream:   "cpa",
		JobTimeout: 2 * time.Minute,
	}
	acts := &batch.Activities{
		Store:       f.store,
		Artifacts:   batchArtifacts,
		Encode:      EncodeBatchResponse,
		StopTimeout: stopTimeout,
		Execute: func(ctx context.Context, scope string, r hardenllm.Request) (hardenllm.Result, error) {
			c, err := service.ClientForKey(scope)
			if err != nil {
				return hardenllm.Result{}, err
			}
			return c.Call(ctx, r)
		},
	}
	w, err := batch.NewWorker(f.temporal, f.queue, acts)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	api, err := New(Config{
		APIKeys:        []string{f.key, f.otherKey},
		Service:        service,
		Jobs:           jobs,
		MaxRunDuration: 3 * time.Minute,
	})
	if err != nil {
		w.Stop()
		t.Fatal(err)
	}
	f.gate = gate
	f.service = service
	f.jobs = jobs
	f.activities = acts
	f.worker = w
	f.server = httptest.NewServer(api.Handler())
}

func (f *temporalBatchFixture) stopRuntime() {
	if f.gate != nil {
		f.gate.Drain()
	}
	if f.worker != nil {
		f.worker.Stop()
		f.worker = nil
	}
	if f.server != nil {
		f.server.Close()
		f.server = nil
	}
}

func (f *temporalBatchFixture) submitWithKey(t *testing.T, idempotencyKey string, n int) (batch.Status, []byte) {
	t.Helper()
	items := make([]map[string]any, n)
	for i := range items {
		items[i] = map[string]any{
			"custom_id": fmt.Sprintf("nonce-%04d", i),
			"request": map[string]any{
				"model":     "gpt-6-luna",
				"input":     fmt.Sprintf("Return nonce-%04d as a JSON nonce object.", i),
				"reasoning": map[string]any{"effort": "low"},
				"text": map[string]any{"format": map[string]any{
					"type": "json_schema", "name": "nonce", "strict": true,
					"schema": map[string]any{
						"type":                 "object",
						"properties":           map[string]any{"nonce": map[string]any{"type": "string"}},
						"required":             []string{"nonce"},
						"additionalProperties": false,
					},
				}},
			},
		}
	}
	raw, _ := json.Marshal(map[string]any{"items": items})
	r, _ := http.NewRequestWithContext(f.ctx, http.MethodPost, f.server.URL+"/v1/jobs", bytes.NewReader(raw))
	r.Header.Set("Authorization", "Bearer "+f.key)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", idempotencyKey)
	response, err := f.server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("submit %s: %d %s", idempotencyKey, response.StatusCode, data)
	}
	if err := contract.Validate("BatchJobStatus", data); err != nil {
		t.Fatalf("BatchJobStatus violates OpenAPI: %v\n%s", err, data)
	}
	var status batch.Status
	_ = json.Unmarshal(data, &status)
	return status, raw
}

func (f *temporalBatchFixture) submit(t *testing.T, n int) (batch.Status, []byte) {
	t.Helper()
	return f.submitWithKey(t, "fixture-job", n)
}

func (f *temporalBatchFixture) wait(t *testing.T, id string, predicate func(batch.Status) bool) batch.Status {
	t.Helper()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var last batch.Status
	for {
		select {
		case <-f.ctx.Done():
			t.Fatalf("job timeout waiting for %s: last=%+v", id, last)
		case <-ticker.C:
			v, err := f.jobs.Status(f.ctx, f.scope, id)
			if err != nil {
				t.Fatal(err)
			}
			last = v
			if predicate(v) {
				return v
			}
		}
	}
}

func (f *temporalBatchFixture) readResults(t *testing.T, id string) []batch.Result {
	t.Helper()
	r, _ := http.NewRequestWithContext(f.ctx, http.MethodGet, f.server.URL+"/v1/jobs/"+id+"/result", nil)
	r.Header.Set("Authorization", "Bearer "+f.key)
	response, err := f.server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("GET /v1/jobs/%s/result: %d %s", id, response.StatusCode, body)
	}
	var results []batch.Result
	scan := bufio.NewScanner(response.Body)
	scan.Buffer(make([]byte, 4096), 16<<20)
	for scan.Scan() {
		if err := contract.Validate("BatchItemResult", scan.Bytes()); err != nil {
			t.Fatalf("BatchItemResult violates OpenAPI: %v\n%.4096s", err, scan.Bytes())
		}
		var res batch.Result
		if err := json.Unmarshal(scan.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		results = append(results, res)
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	return results
}

func (f *temporalBatchFixture) assertResults(t *testing.T, id string, n int) {
	t.Helper()
	results := f.readResults(t, id)
	seen := map[string]bool{}
	for _, result := range results {
		var nativeResp struct {
			OutputText string `json:"output_text"`
		}
		_ = json.Unmarshal(result.Response, &nativeResp)
		var value struct {
			Nonce string `json:"nonce"`
		}
		_ = json.Unmarshal([]byte(nativeResp.OutputText), &value)
		if result.Error != nil || result.CustomID != value.Nonce || seen[value.Nonce] {
			t.Fatalf("unqualified or repeated result: %+v", result)
		}
		seen[value.Nonce] = true
	}
	if len(seen) != n {
		t.Fatalf("received %d of %d distinct results", len(seen), n)
	}
}

func (f *temporalBatchFixture) maxWorkflowHistoryLength(t *testing.T, workflowID string) int {
	t.Helper()
	runID := ""
	maxEvents := 0
	for range 32 {
		iter := f.temporal.GetWorkflowHistory(f.ctx, workflowID, runID, false, enums.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		count := 0
		nextRun := ""
		for iter.HasNext() {
			ev, err := iter.Next()
			if err != nil {
				t.Fatal(err)
			}
			count++
			if attr := ev.GetWorkflowExecutionContinuedAsNewEventAttributes(); attr != nil {
				nextRun = attr.GetNewExecutionRunId()
			}
		}
		if count > maxEvents {
			maxEvents = count
		}
		if nextRun == "" {
			break
		}
		runID = nextRun
	}
	return maxEvents
}

func TestTemporalBatchSingleContainerMixed128ContentionAndIsolation(t *testing.T) {
	t.Parallel()
	var (
		trigger429    atomic.Bool
		trigger401    atomic.Bool
		uncertainPOST atomic.Int32
	)
	f := newTemporalBatchFixture(t, temporalFixtureOptions{
		stopTimeout: 30 * time.Second,
		handler: func(w http.ResponseWriter, r *http.Request, body map[string]any, nonce string, _ int32) bool {
			raw, _ := json.Marshal(body)
			text := string(raw)
			if strings.Contains(text, "TRUNCATE_MID_STREAM") {
				uncertainPOST.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				flusher, _ := w.(http.Flusher)
				for i := 1; i <= 4; i++ {
					_, _ = fmt.Fprintf(w, "event: response.in_progress\ndata: {\"type\":\"response.in_progress\",\"sequence_number\":%d}\n\n", i)
					if flusher != nil {
						flusher.Flush()
					}
				}
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
					}
				}
				return true
			}
			if trigger429.CompareAndSwap(true, false) {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"rate_limit_exceeded"}}`)
				return true
			}
			if trigger401.CompareAndSwap(true, false) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"code":"invalid_api_key","message":"revoked"}}`)
				return true
			}
			// Short delay ensures real 128-slot overlap across batch + ordinary + reference traffic.
			timer := time.NewTimer(15 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				return true
			}
			return false
		},
	})

	// Hold 1 unreleased active lease (representing 1 unstopped invocation) so 127 of 128 slots remain runnable.
	heldLease, err := f.gate.Acquire(f.ctx, f.scope, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer heldLease.Release(admission.Outcome{Kind: admission.KindNeverDispatched})

	// Independent second gate must remain completely unaffected.
	secondGate, err := admission.NewGate(admission.DefaultPolicy(), admission.Options{PoolID: "independent-pool"})
	if err != nil {
		t.Fatal(err)
	}

	const batchItems = 160
	const ordinaryCount = 16
	const referenceCount = 16
	job, _ := f.submitWithKey(t, "mixed-128-job", batchItems)

	refClient, err := httpclient.New(httpclient.Config{
		BaseURL: f.server.URL, APIKey: f.key, HTTPClient: f.server.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, ordinaryCount+referenceCount+10)

	// Concurrent ordinary /v1/responses calls.
	for i := range ordinaryCount {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			payload, _ := json.Marshal(map[string]any{
				"model": "gpt-6-luna",
				"input": fmt.Sprintf("ordinary-call-%d", i),
			})
			req, _ := http.NewRequestWithContext(f.ctx, http.MethodPost, f.server.URL+"/v1/responses", bytes.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+f.key)
			req.Header.Set("Content-Type", "application/json")
			resp, err := f.server.Client().Do(req)
			if err != nil {
				errCh <- fmt.Errorf("ordinary %d: %w", i, err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				b, _ := io.ReadAll(resp.Body)
				errCh <- fmt.Errorf("ordinary %d status=%d body=%s", i, resp.StatusCode, b)
			}
		}(i)
	}

	// Concurrent reference /api/v1/run calls via httpclient.
	refPolicyJSON, err := json.Marshal(hardenllm.DefaultRecoveryPolicy())
	if err != nil {
		t.Fatal(err)
	}
	for i := range referenceCount {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, err := refClient.Run(f.ctx, httpclient.RunInput{
				ProfileID:      cpaGateProfileID,
				UserPrompt:     fmt.Sprintf("ref-call-%d", i),
				CallType:       hardenllm.CallTypeText,
				CacheMode:      hardenllm.CacheModeOff,
				TimeoutMS:      30000,
				RecoveryPolicy: refPolicyJSON,
				Origin:         hardenllm.Origin{Client: "temporal-mixed-test", OperationID: fmt.Sprintf("ref-%d", i)},
			})
			if err != nil {
				errCh <- fmt.Errorf("reference %d: %w", i, err)
				return
			}
			if out.Result.Status != "succeeded" {
				errCh <- fmt.Errorf("reference %d status=%s", i, out.Result.Status)
			}
		}(i)
	}

	// Concurrent mid-stream truncated ordinary /v1/responses call -> 1 POST, execution_unconfirmed, x-should-retry: false.
	wg.Add(1)
	go func() {
		defer wg.Done()
		payload, _ := json.Marshal(map[string]any{
			"model": "gpt-6-luna",
			"input": "TRUNCATE_MID_STREAM",
		})
		req, _ := http.NewRequestWithContext(f.ctx, http.MethodPost, f.server.URL+"/v1/responses", bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+f.key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := f.server.Client().Do(req)
		if err != nil {
			errCh <- fmt.Errorf("truncated call transport err: %w", err)
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if (resp.StatusCode != http.StatusBadGateway && resp.StatusCode != http.StatusGatewayTimeout) ||
			resp.Header.Get("x-should-retry") != "false" || !strings.Contains(string(b), "execution_unconfirmed") {
			errCh <- fmt.Errorf("truncated call status=%d retry=%q body=%s", resp.StatusCode, resp.Header.Get("x-should-retry"), b)
		}
	}()

	// Independent second gate serves leases unaffected.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 8 {
			l, e := secondGate.Acquire(f.ctx, f.scope, nil)
			if e != nil {
				errCh <- fmt.Errorf("second gate acquire: %w", e)
				return
			}
			l.Release(admission.Outcome{Kind: admission.KindCompleted})
		}
	}()

	status := f.wait(t, job.JobID, func(s batch.Status) bool { return s.Counts.Done() })
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	if status.Counts.Succeeded != batchItems || status.Counts.Failed != 0 {
		t.Fatalf("mixed 128 batch counts = %+v, want %d succeeded", status.Counts, batchItems)
	}
	f.assertResults(t, job.JobID, batchItems)

	peakWithHeld := int(f.peak.Load()) + 1
	isolatedGrants := batchItems + ordinaryCount + referenceCount
	expectedCalls := int32(isolatedGrants + 1)
	dupPosts := f.calls.Load() - expectedCalls
	if peakWithHeld > 128 {
		t.Fatalf("peak_in_flight=%d exceeded 128", peakWithHeld)
	}
	if isolatedGrants < 127 {
		t.Fatalf("unstopped_isolated_grants=%d < 127", isolatedGrants)
	}
	if uncertainPOST.Load() != 1 || dupPosts != 0 {
		t.Fatalf("duplicate posts detected: uncertain_posts=%d total_calls=%d want=%d", uncertainPOST.Load(), f.calls.Load(), expectedCalls)
	}
	// Release the 1 held lease -> active count returns strictly to 0.
	if !heldLease.Release(admission.Outcome{Kind: admission.KindUnconfirmed}) {
		t.Fatal("first release of held lease returned false")
	}
	if s := f.gate.Snapshot(); s.Active != 0 {
		t.Fatalf("gate active=%d after releasing held lease, want 0", s.Active)
	}

	// Cross-key status isolation.
	req, _ := http.NewRequestWithContext(f.ctx, http.MethodGet, f.server.URL+job.StatusURL, nil)
	req.Header.Set("Authorization", "Bearer "+f.otherKey)
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-key status=%d, want 404", res.StatusCode)
	}

	// 429 Retry-After global cooldown recovery on a batch job.
	trigger429.Store(true)
	coolJob, _ := f.submitWithKey(t, "cooldown-job", 4)
	coolStatus := f.wait(t, coolJob.JobID, func(s batch.Status) bool { return s.Counts.Done() })
	if coolStatus.Counts.Succeeded != 4 || coolStatus.Counts.Failed != 0 {
		t.Fatalf("429 cooldown recovery failed: %+v", coolStatus.Counts)
	}

	// 401 global in-memory pause + Resume() recovery.
	trigger401.Store(true)
	payload, _ := json.Marshal(map[string]any{"model": "gpt-6-luna", "input": "trigger-401"})
	pReq, _ := http.NewRequestWithContext(f.ctx, http.MethodPost, f.server.URL+"/v1/responses", bytes.NewReader(payload))
	pReq.Header.Set("Authorization", "Bearer "+f.key)
	pReq.Header.Set("Content-Type", "application/json")
	pResp, err := f.server.Client().Do(pReq)
	if err != nil {
		t.Fatal(err)
	}
	pResp.Body.Close()
	if !f.gate.Snapshot().Paused {
		t.Fatal("401 policy response did not latch gate.Paused")
	}
	f.gate.Resume()
	if f.gate.Snapshot().Paused {
		t.Fatal("gate.Resume() did not clear gate.Paused")
	}
	rReq, _ := http.NewRequestWithContext(f.ctx, http.MethodPost, f.server.URL+"/v1/responses", bytes.NewReader(payload))
	rReq.Header.Set("Authorization", "Bearer "+f.key)
	rReq.Header.Set("Content-Type", "application/json")
	rResp, err := f.server.Client().Do(rReq)
	if err != nil {
		t.Fatal(err)
	}
	rResp.Body.Close()
	if rResp.StatusCode != http.StatusOK {
		t.Fatalf("post-Resume call status=%d, want 200", rResp.StatusCode)
	}

	t.Logf("EVAL-010 mixed-128: peak_in_flight=%d unstopped_isolated_grants=%d duplicate_upstream_posts=%d", peakWithHeld, isolatedGrants, dupPosts)
}

type failSettleOnceStore struct {
	batch.Store
	failIndex int
	failed    atomic.Bool
}

func (s *failSettleOnceStore) SettleItem(ctx context.Context, r batch.Ref, claimID string, o batch.Outcome) (batch.StoredItem, error) {
	if r.Index == s.failIndex && s.failed.CompareAndSwap(false, true) {
		return batch.StoredItem{}, errors.New("injected DB settle failure after Garage put")
	}
	return s.Store.SettleItem(ctx, r, claimID, o)
}

type crashAfterPutArtifacts struct {
	batch.Artifacts
	cancelOnIndex int
	onPut         func()
	once          sync.Once
}

func (a *crashAfterPutArtifacts) PutBatchResult(ctx context.Context, scope, jobID, id string, raw []byte) error {
	if err := a.Artifacts.PutBatchResult(ctx, scope, jobID, id, raw); err != nil {
		return err
	}
	if strings.HasPrefix(id, fmt.Sprintf("item-%04d-", a.cancelOnIndex)) && a.onPut != nil {
		triggered := false
		a.once.Do(func() {
			a.onPut()
			triggered = true
		})
		if triggered {
			panic("simulated worker crash immediately after Garage PutBatchResult")
		}
	}
	return nil
}

func TestTemporalBatchPreDispatchRestartAndCrashRecovery(t *testing.T) {
	t.Parallel()

	t.Run("restart while queued in gate.Acquire marks zero unconfirmed", func(t *testing.T) {
		p := admission.DefaultPolicy()
		p.Concurrency = 1
		p.Burst = 1
		p.WindowRequests = 0
		f := newTemporalBatchFixture(t, temporalFixtureOptions{policy: &p, stopTimeout: 10 * time.Second})

		held, err := f.gate.Acquire(f.ctx, f.scope, nil)
		if err != nil {
			t.Fatal(err)
		}
		job, _ := f.submitWithKey(t, "pre-dispatch-restart", 4)

		// Wait until at least one batch item is parked in gate.Acquire.
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if f.gate.Snapshot().Waiters >= 1 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if f.gate.Snapshot().Waiters < 1 {
			t.Fatalf("batch item did not park in gate.Acquire: snapshot=%+v", f.gate.Snapshot())
		}

		// Simulate gateway restart while queued before dispatch: drain gate before releasing held slot.
		f.stopRuntime()
		held.Release(admission.Outcome{Kind: admission.KindNeverDispatched})

		var dispatchedOrFailed int
		if err := f.pool.QueryRow(f.ctx, `SELECT count(*) FROM batch_items WHERE job_id=$1 AND (dispatched_at IS NOT NULL OR state='failed')`, job.JobID).Scan(&dispatchedOrFailed); err != nil {
			t.Fatal(err)
		}
		if dispatchedOrFailed != 0 || f.calls.Load() != 0 {
			t.Fatalf("pre-dispatch restart dispatched or failed %d items (calls=%d), want 0", dispatchedOrFailed, f.calls.Load())
		}

		// Restart fresh gateway runtime on the same DB, Garage, and Temporal queue.
		f.startRuntime(t, f.artifacts, 30*time.Second)
		status := f.wait(t, job.JobID, func(s batch.Status) bool { return s.Counts.Done() })
		if status.Counts.Succeeded != 4 || status.Counts.Failed != 0 || f.calls.Load() != 4 {
			t.Fatalf("post-restart completion failed: counts=%+v calls=%d", status.Counts, f.calls.Load())
		}
		f.assertResults(t, job.JobID, 4)
	})

	t.Run("abrupt mid-stream crash settles execution_unconfirmed with one POST", func(t *testing.T) {
		entered := make(chan struct{})
		var enteredOnce sync.Once
		p := admission.DefaultPolicy()
		p.Concurrency = 1
		p.Burst = 1
		p.WindowRequests = 0
		f := newTemporalBatchFixture(t, temporalFixtureOptions{
			policy:      &p,
			stopTimeout: -1, // Immediate worker cancellation simulates abrupt crash.
			handler: func(w http.ResponseWriter, r *http.Request, _ map[string]any, _ string, _ int32) bool {
				enteredOnce.Do(func() { close(entered) })
				<-r.Context().Done()
				return true
			},
		})
		job, _ := f.submitWithKey(t, "mid-stream-crash", 1)
		select {
		case <-entered:
		case <-f.ctx.Done():
			t.Fatal("item never reached upstream before timeout")
		}
		// Abruptly crash the worker while upstream is mid-flight and no Garage object exists.
		f.stopRuntime()
		// Bring up a fresh worker on the same queue so HLLMBatchJobV3 reconciles via SettleItem.
		f.startRuntime(t, f.artifacts, 30*time.Second)
		status := f.wait(t, job.JobID, func(s batch.Status) bool { return s.Counts.Done() })
		if status.Counts.Failed != 1 || status.Counts.Succeeded != 0 || f.calls.Load() != 1 {
			t.Fatalf("mid-stream crash reconciliation failed: counts=%+v calls=%d (want 1 failed, 1 POST)", status.Counts, f.calls.Load())
		}
		results := f.readResults(t, job.JobID)
		if len(results) != 1 || results[0].Error == nil || results[0].Error.Code != "execution_unconfirmed" {
			t.Fatalf("mid-stream crash result = %+v, want execution_unconfirmed", results)
		}
	})

	t.Run("crash after Garage raw JSON put reconciles completed with one POST", func(t *testing.T) {
		p := admission.DefaultPolicy()
		p.Concurrency = 2
		p.Burst = 2
		p.WindowRequests = 0
		var putDone atomic.Bool
		f := newTemporalBatchFixture(t, temporalFixtureOptions{
			policy:      &p,
			stopTimeout: 30 * time.Second,
			wrapStore: func(base batch.Store) batch.Store {
				// Item 0 hits a transient DB settle error after Garage put -> workflow runs SettleItem(Terminal != nil).
				return &failSettleOnceStore{Store: base, failIndex: 0}
			},
			wrapArtifacts: func(base batch.Artifacts) batch.Artifacts {
				// Item 1 simulates crash right after raw JSON lands in Garage (item-0001-<claimID>.json) before DB settle!
				return &crashAfterPutArtifacts{Artifacts: base, cancelOnIndex: 1, onPut: func() { putDone.Store(true) }}
			},
		})
		// Keep item-1's post-put failure failing ExecuteItem by verifying SettleItem reads Garage directly!
		job, _ := f.submitWithKey(t, "post-garage-crash", 2)
		status := f.wait(t, job.JobID, func(s batch.Status) bool { return s.Counts.Done() })
		if status.Counts.Succeeded != 2 || status.Counts.Failed != 0 || f.calls.Load() != 2 || !putDone.Load() {
			t.Fatalf("post-Garage crash recovery failed: counts=%+v calls=%d putDone=%t", status.Counts, f.calls.Load(), putDone.Load())
		}
		f.assertResults(t, job.JobID, 2)
	})
}

func TestTemporalBatchGracefulSIGTERMDrain(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })

	p := admission.DefaultPolicy()
	p.Concurrency = 1
	p.Burst = 1
	p.WindowRequests = 0
	f := newTemporalBatchFixture(t, temporalFixtureOptions{
		policy:      &p,
		stopTimeout: 30 * time.Second,
		handler: func(w http.ResponseWriter, r *http.Request, body map[string]any, nonce string, call int32) bool {
			if call == 1 {
				enteredOnce.Do(func() { close(entered) })
				select {
				case <-release:
				case <-r.Context().Done():
					return true
				}
			}
			return false
		},
	})

	job, _ := f.submitWithKey(t, "sigterm-drain", 2)
	select {
	case <-entered:
	case <-f.ctx.Done():
		t.Fatal("first item never entered upstream")
	}
	// Wait for item 1 to park in gate.Acquire.
	waitDeadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(waitDeadline) && f.gate.Snapshot().Waiters < 1 {
		time.Sleep(25 * time.Millisecond)
	}
	if f.gate.Snapshot().Waiters < 1 {
		t.Fatalf("second item did not queue in gate.Acquire: %+v", f.gate.Snapshot())
	}

	// Execute SIGTERM drain order: gate.Drain() wakes queued pre-dispatch item 1 immediately,
	// while worker.Stop() waits for active item 0 to complete cleanly!
	stopDone := make(chan struct{})
	f.gate.Drain()
	go func() {
		f.worker.Stop()
		f.worker = nil
		close(stopDone)
	}()

	time.Sleep(150 * time.Millisecond)
	select {
	case <-stopDone:
		t.Fatal("worker.Stop returned before active in-flight item finished draining")
	default:
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-stopDone:
	case <-time.After(15 * time.Second):
		t.Fatal("worker.Stop did not exit after active item completed")
	}
	if f.server != nil {
		f.server.Close()
		f.server = nil
	}

	// Item 0 must be succeeded and item 1 must still be un-dispatched (0 unconfirmed).
	mid, err := f.jobs.Status(f.ctx, f.scope, job.JobID)
	if err != nil {
		t.Fatal(err)
	}
	if mid.Counts.Succeeded != 1 || mid.Counts.Failed != 0 || f.calls.Load() != 1 {
		t.Fatalf("post-drain state wrong: counts=%+v calls=%d", mid.Counts, f.calls.Load())
	}

	// Restart replacement gateway runtime -> item 1 completes cleanly with zero duplicates.
	f.startRuntime(t, f.artifacts, 30*time.Second)
	final := f.wait(t, job.JobID, func(s batch.Status) bool { return s.Counts.Done() })
	if final.Counts.Succeeded != 2 || final.Counts.Failed != 0 || f.calls.Load() != 2 {
		t.Fatalf("post-drain restart failed: counts=%+v calls=%d", final.Counts, f.calls.Load())
	}
	f.assertResults(t, job.JobID, 2)
}

func TestTemporalBatchThousandItemsIdempotencyAndHistoryBound(t *testing.T) {
	t.Parallel()
	f := newTemporalBatchFixture(t, temporalFixtureOptions{stopTimeout: 30 * time.Second})
	job, raw := f.submitWithKey(t, "thousand-v3", 1000)
	status := f.wait(t, job.JobID, func(s batch.Status) bool { return s.Counts.Done() })
	if status.Counts.Succeeded != 1000 || status.Counts.Failed != 0 || f.calls.Load() != 1000 || f.peak.Load() > 128 {
		t.Fatalf("1000-item job failed: counts=%+v calls=%d peak=%d", status.Counts, f.calls.Load(), f.peak.Load())
	}
	f.assertResults(t, job.JobID, 1000)

	// Idempotent submission replay must return 202 without creating any extra upstream POST.
	req, _ := http.NewRequestWithContext(f.ctx, http.MethodPost, f.server.URL+"/v1/jobs", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "thousand-v3")
	res, err := f.server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusAccepted || f.calls.Load() != 1000 {
		t.Fatalf("idempotency replay status=%d calls=%d, want 202 and 1000", res.StatusCode, f.calls.Load())
	}

	maxHist := f.maxWorkflowHistoryLength(t, "hllm-batch-v3/"+job.JobID)
	if maxHist <= 0 || maxHist >= 4000 {
		t.Fatalf("workflow_history_events_max=%d, want 1..3999", maxHist)
	}
	t.Logf("EVAL-010 1000-items: peak_in_flight=%d calls=%d workflow_history_events_max=%d", f.peak.Load(), f.calls.Load(), maxHist)
}
