//go:build integration

package batch

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-554

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prls-co/harden-llm/internal/integrationtest"
	"github.com/prls-co/harden-llm/stateful"
)

type memBatchArtifacts struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newMemBatchArtifacts() *memBatchArtifacts {
	return &memBatchArtifacts{objects: make(map[string][]byte)}
}

func (a *memBatchArtifacts) PutBatchResult(_ context.Context, scope, jobID, id string, raw []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.objects[scope+"/"+jobID+"/"+id] = append([]byte(nil), raw...)
	return nil
}

func (a *memBatchArtifacts) OpenBatchResult(_ context.Context, scope, jobID, id string) (io.ReadCloser, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	data, ok := a.objects[scope+"/"+jobID+"/"+id]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

type noopStarter struct{}

func (noopStarter) Start(context.Context, JobRef) error { return nil }

func TestBatchStoreV2CleanCutAndCommitFaults(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, dsn := integrationtest.PostgresLease(t)
	p, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()

	// 1) Seed stateful reference tables + synthetic reference rows AND legacy v1 batch_* tables.
	if err := stateful.ApplySchema(ctx, p); err != nil {
		t.Fatal(err)
	}
	scope := strings.Repeat("a", 64)
	otherScope := strings.Repeat("b", 64)
	if _, err := p.Exec(ctx, `INSERT INTO hidden_presets(api_key_hash, preset_id, created_at) VALUES($1, 'sentinel-preset', now())`, scope); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(ctx, `
		CREATE TABLE hllm_batch_schema_version(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton), version integer NOT NULL);
		INSERT INTO hllm_batch_schema_version VALUES(true, 1);
		CREATE TABLE batch_jobs(api_key_hash text, id uuid);
		CREATE TABLE batch_items(api_key_hash text, job_id uuid);
		CREATE TABLE batch_attempts(permit_id uuid);
		CREATE TABLE batch_request_waiters(request_id uuid);
		CREATE TABLE batch_pool_generations(pool_id text);
		CREATE TABLE batch_pool_scope_cursors(pool_id text);
		CREATE SEQUENCE batch_jobs_enqueue_sequence_seq;
	`); err != nil {
		t.Fatal(err)
	}

	// 2) ApplySchema cuts cleanly to version = 2, drops legacy batch_* tables, and is idempotent.
	if err := ApplySchema(ctx, p); err != nil {
		t.Fatalf("ApplySchema cutover failed: %v", err)
	}
	if err := ApplySchema(ctx, p); err != nil {
		t.Fatalf("ApplySchema second idempotent pass failed: %v", err)
	}
	var version int
	if err := p.QueryRow(ctx, `SELECT version FROM hllm_batch_schema_version WHERE singleton`).Scan(&version); err != nil || version != 2 {
		t.Fatalf("batch schema version=%d err=%v, want 2", version, err)
	}
	for _, retired := range []string{"batch_attempts", "batch_request_waiters", "batch_pool_generations", "batch_pool_scope_cursors"} {
		var reg *string
		if err := p.QueryRow(ctx, `SELECT to_regclass($1)::text`, retired).Scan(&reg); err != nil || reg != nil {
			t.Fatalf("retired table %s still exists: reg=%v err=%v", retired, reg, err)
		}
	}
	var seqReg *string
	if err := p.QueryRow(ctx, `SELECT to_regclass('batch_jobs_enqueue_sequence_seq')::text`).Scan(&seqReg); err != nil || seqReg != nil {
		t.Fatalf("retired sequence still exists: %v %v", seqReg, err)
	}
	var sentinel string
	if err := p.QueryRow(ctx, `SELECT preset_id FROM hidden_presets WHERE api_key_hash=$1`, scope).Scan(&sentinel); err != nil || sentinel != "sentinel-preset" {
		t.Fatalf("reference table row mutated during batch schema cutover: %q err=%v", sentinel, err)
	}

	// 3) Direct canonical input_digest idempotency + key-scope isolation.
	store := &PostgresStore{Pool: p}
	items := []Item{
		{CustomID: "one", Generation: Generation{ConnectionID: "cpa", ModelID: "gpt-6-luna", ReasoningEffort: "low", TimeoutMS: 300000}},
		{CustomID: "two", Generation: Generation{ConnectionID: "cpa", ModelID: "gpt-6-luna", ReasoningEffort: "low", TimeoutMS: 300000}},
	}
	job, err := store.Create(ctx, scope, "idem-v2", items, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(job.WorkflowID, "hllm-batch-v3/") {
		t.Fatalf("workflow_id=%q, want hllm-batch-v3/ prefix", job.WorkflowID)
	}
	job2, err := store.Create(ctx, scope, "idem-v2", items, time.Hour)
	if err != nil || job2.JobID != job.JobID {
		t.Fatalf("idempotent replay failed: job2=%+v err=%v", job2, err)
	}
	mutated := append([]Item(nil), items...)
	mutated[0].Generation.TimeoutMS = 120000
	if _, err := store.Create(ctx, scope, "idem-v2", mutated, time.Hour); !errors.Is(err, ErrConflict) {
		t.Fatalf("mutated timeout must conflict directly via input_digest, got %v", err)
	}
	if _, err := store.Status(ctx, otherScope, job.JobID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-scope status leak: %v", err)
	}

	// 4) MarkDispatched single-row CAS: pre-commit fault leaves item queued (0 claims); post-commit ambiguous ACK recovers via claim_id readback with 0 duplicate claims.
	ref0 := Ref{Scope: scope, JobID: job.JobID, Index: 0}
	claimPre := uuid.NewString()
	store.beforeCommit = func(op string) error {
		if op == "mark_dispatched" {
			return errors.New("injected pre-commit failure")
		}
		return nil
	}
	if _, err := store.MarkDispatched(ctx, ref0, claimPre); err == nil {
		t.Fatal("expected pre-commit fault error")
	}
	store.beforeCommit = nil
	loaded, err := store.Load(ctx, ref0)
	if err != nil || loaded.State != "queued" || loaded.Attempt != 0 || loaded.DispatchedAt != nil {
		t.Fatalf("pre-commit fault mutated row: %+v err=%v", loaded, err)
	}

	// Post-commit ambiguous ACK fault -> recovered positively via claim_id readback!
	claim1 := uuid.NewString()
	store.afterCommit = func(op string) error {
		if op == "mark_dispatched" {
			return errors.New("injected ambiguous commit ack drop")
		}
		return nil
	}
	dispatched, err := store.MarkDispatched(ctx, ref0, claim1)
	store.afterCommit = nil
	if err != nil || dispatched.State != "active" || dispatched.Attempt != 1 || dispatched.ClaimID != claim1 || dispatched.DispatchedAt == nil {
		t.Fatalf("ambiguous commit ack should recover via claim_id readback: item=%+v err=%v", dispatched, err)
	}

	// Competing second claim on active row is fenced with ErrConflict (0 duplicate permissions).
	if _, err := store.MarkDispatched(ctx, ref0, uuid.NewString()); !errors.Is(err, ErrConflict) {
		t.Fatalf("active item allowed second claim: %v", err)
	}

	// Failed readback after ambiguous commit refuses dispatch cleanly.
	ref1 := Ref{Scope: scope, JobID: job.JobID, Index: 1}
	claim1FailReadback := uuid.NewString()
	store.afterCommit = func(op string) error {
		if op == "mark_dispatched" {
			return errors.New("ack lost")
		}
		return nil
	}
	store.readbackFault = errors.New("readback connection dead")
	if _, err := store.MarkDispatched(ctx, ref1, claim1FailReadback); err == nil {
		t.Fatal("failed readback must refuse dispatch")
	}
	store.afterCommit = nil
	store.readbackFault = nil
	// Verify DB actually recorded claim1FailReadback so a competing claim cannot double-dispatch.
	if _, err := store.MarkDispatched(ctx, ref1, uuid.NewString()); !errors.Is(err, ErrConflict) {
		t.Fatalf("item with committed claim must remain fenced after failed readback: %v", err)
	}

	// 5) Raw JSON Garage format item-%04d-%s.json + idempotent SettleItem preserving terminal outcomes.
	artifacts := newMemBatchArtifacts()
	artID0 := fmt.Sprintf("item-%04d-%s.json", 0, claim1)
	rawJSON := []byte(`{"id":"resp_1","status":"completed","output_text":"hello v2"}`)
	if err := artifacts.PutBatchResult(ctx, scope, job.JobID, artID0, rawJSON); err != nil {
		t.Fatal(err)
	}
	settled0, err := store.SettleItem(ctx, ref0, claim1, Outcome{Kind: "completed", ArtifactID: artID0, Attempt: 1})
	if err != nil || settled0.State != "succeeded" || settled0.ArtifactID != artID0 {
		t.Fatalf("SettleItem completed failed: %+v err=%v", settled0, err)
	}
	// Late duplicate/conflicting SettleItem must NEVER mutate terminal succeeded outcome (commit_fault_mutations == 0).
	again0, err := store.SettleItem(ctx, ref0, uuid.NewString(), Outcome{Kind: "failed", Error: &ItemError{Code: "late_overwrite"}})
	if err != nil || again0.State != "succeeded" || again0.ArtifactID != artID0 || again0.Outcome.Kind != "completed" {
		t.Fatalf("terminal outcome mutated: %+v err=%v", again0, err)
	}

	// Settle ref1 as unconfirmed failure.
	if _, err := store.SettleItem(ctx, ref1, claim1FailReadback, Outcome{Kind: "unconfirmed", Error: &ItemError{Code: "execution_unconfirmed", Message: "unknown"}}); err != nil {
		t.Fatal(err)
	}

	// Service.WriteResults streams raw JSON directly from item-%04d-%s.json with zero wrapper envelopes.
	svc := &Service{Store: store, Starter: noopStarter{}, Artifacts: artifacts, Upstream: "cpa"}
	var ndjson bytes.Buffer
	if err := svc.WriteResults(ctx, scope, job.JobID, &ndjson); err != nil {
		t.Fatalf("WriteResults failed: %v", err)
	}
	lines := bytes.Split(bytes.TrimSpace(ndjson.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON lines, got %d: %s", len(lines), ndjson.String())
	}
	var rec0, rec1 Result
	if err := json.Unmarshal(lines[0], &rec0); err != nil || rec0.CustomID != "one" || !bytes.Equal(rec0.Response, rawJSON) {
		t.Fatalf("line 0 raw JSON mismatch: err=%v rec=%+v raw=%s", err, rec0, string(rec0.Response))
	}
	if err := json.Unmarshal(lines[1], &rec1); err != nil || rec1.CustomID != "two" || rec1.Error == nil || rec1.Error.Code != "execution_unconfirmed" {
		t.Fatalf("line 1 unconfirmed mismatch: err=%v rec=%+v", err, rec1)
	}
}
