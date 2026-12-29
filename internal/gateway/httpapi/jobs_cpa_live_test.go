//go:build integration && temporalintegration && live

package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-481
// Explicit opt-in only. Ordinary verification cannot compile this entrypoint.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/internal/livecapacity"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/prls-co/harden-llm/stateful/admission"
	"github.com/prls-co/harden-llm/stateful/batch"
)

func TestCPATemporalThousandBenchmark(t *testing.T) {
	if os.Getenv("HARDEN_LLM_RUN_CPA_BATCH_LIVE") != "1" || os.Getenv("CPA_API_KEY") == "" {
		t.Fatal("explicit live CPA opt-in and protected key are required")
	}
	policy := admission.DefaultPolicy()
	dir := os.Getenv("HARDEN_LLM_CPA_BATCH_BENCH_OUTPUT")
	if dir == "" || !filepath.IsAbs(dir) {
		t.Fatal("fresh absolute private output directory required")
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	logFile, err := os.OpenFile(filepath.Join(dir, "attempts.ndjson"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()

	f := newTemporalBatchFixture(t, temporalFixtureOptions{policy: &policy, stopTimeout: 30 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	f.ctx = ctx
	f.stopRuntime()

	f.clientOptions = stateful.ClientOptions{
		Connections: []hardenllm.Connection{{
			ID: "cpa", Provider: "cpa", Protocol: "responses",
			BaseURL: "https://cpa.prls.co/v1", APIKey: os.Getenv("CPA_API_KEY"),
		}},
		DefaultConnection: "cpa",
		EndpointPolicy: hardenllm.EndpointPolicy{
			AllowedHosts:          []string{"cpa.prls.co"},
			MaxConnsPerHost:       policy.Concurrency,
			ResponseHeaderTimeout: batch.MaximumGenerationBudget,
		},
		Logger: slog.New(slog.NewJSONHandler(logFile, nil)),
	}
	f.startRuntime(t, f.artifacts, 30*time.Second)

	c, err := httpclient.New(httpclient.Config{BaseURL: f.server.URL, APIKey: f.key, HTTPClient: f.server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	prefix := "bench-" + uuid.NewString()
	items := make([]httpclient.JobItem, 1000)
	for i := range items {
		nonce := fmt.Sprintf("%s-%04d", prefix, i)
		items[i] = httpclient.JobItem{CustomID: nonce, Request: livecapacity.BatchRequestBody(nonce, false)}
	}
	job, err := c.SubmitJob(ctx, prefix, items)
	if err != nil {
		t.Fatal("batch submission failed", err)
	}
	final, err := c.WaitJob(ctx, job.JobID, func(v httpclient.JobStatus) {
		raw, _ := json.Marshal(v)
		t.Logf("benchmark alive: %s", raw)
		if v.WaitingReason == "account_restricted" {
			cancel()
		}
	})
	if err != nil || final.Counts.Succeeded != 1000 || final.Counts.Failed != 0 {
		t.Fatalf("live benchmark failed: counts=%+v err=%v", final.Counts, err)
	}
	resultPath := filepath.Join(dir, "results.ndjson")
	file, err := os.OpenFile(resultPath, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := c.DownloadJobResult(ctx, job.JobID, file); err != nil {
		t.Fatal(err)
	}
	_, _ = file.Seek(0, 0)
	scan := bufio.NewScanner(file)
	scan.Buffer(make([]byte, 4096), 16<<20)
	seen := map[string]bool{}
	for scan.Scan() {
		var record batch.Result
		if err := json.Unmarshal(scan.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.Error != nil || seen[record.CustomID] || !strings.HasPrefix(record.CustomID, prefix) {
			t.Fatalf("invalid live result: %+v", record)
		}
		seen[record.CustomID] = true
	}
	if err := scan.Err(); err != nil || len(seen) != 1000 {
		t.Fatalf("downloaded %d of 1000 live results: err=%v", len(seen), err)
	}
}
