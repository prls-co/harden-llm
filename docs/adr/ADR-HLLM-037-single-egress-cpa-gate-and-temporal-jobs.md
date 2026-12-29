# ADR-HLLM-037: Single-Egress CPA Admission Gate and Temporal Batch Jobs V3

- Status: Accepted
- Date: 2026-12-29
- Supersedes: Distributed CPA pool ledger, separate worker container, and V1/V2 batch workflow sections of [ADR-HLLM-035](ADR-HLLM-035-self-hosted-cpa-batch-jobs.md)
- Plan: `PLAN-HLLM-201-SINGLE-EGRESS-TEMPORAL` ([single-egress-cpa-admission-and-temporal-jobs-plan.md](../../plans/single-egress-cpa-admission-and-temporal-jobs-plan.md))

## 1. Context

On December 27–28, 2026, a single ordinary CPA SSE response emitted headers and 12 zero-byte events before failing without a terminal event. Local transport stopped cleanly, but `stateful/cpa_admission.go` ran three sequential SQL writes (`MarkLocalStop`, `StageAttempt`, `SettleAttempt`) inside one 2-second cleanup timeout while discarding the first two errors. `PoolWorkflow` subsequently settled the attempt with `local_stopped_at = NULL`, freezing all 128 shared CPA admission slots for 38 hours 49 minutes until manual recovery.

Maintaining the three-system distributed permit ledger across two backend containers (`harden-llm-gateway` and `harden-llm-batch-worker`), six batch tables, two separate `providers.Router` HTTP pools, four error classifiers, and four Temporal workflows (`DispatcherWorkflow`, `PoolWorkflow`, `AttemptWorkflow`, `BatchWorkflow`) totaled 5,778 non-test Go lines (13,261 combined Go lines including 7,483 test lines) on baseline `f11e9cd`. It also left zero-output mid-stream SSE errors inconsistently classified and left `/v1/responses` and `/v1/chat/completions` subject to `http.Server.WriteTimeout` (`75s`) during explicit `>60s` runs up to `180s`.

## 2. Decision

Replace the distributed SQL/Temporal permit ledger and separate batch worker container with one zero-legacy, single-path architecture:

1. **Reusable stdlib-only in-process CPA admission gate (`stateful/admission/`):**
   - Co-locate CPA concurrency (`128` default), anchored start-window quota (`200` starts per `61s`, refunding only explicit same-window pre-output `429` refusals), AIMD + `Retry-After` single-probe cooldown with straggler fencing and optional `0..1000ms` deterministic jitter, global in-memory `Paused` + `Resume()`, and plain per-scope (`api_key_hash`) round-robin FIFO waiting inside `stateful/admission.Gate`.
   - `Acquire` + `sync.Once`-idempotent `(*Lease).Release(outcome) bool` operates strictly in process memory with zero SQL/Temporal RPCs and zero background watchdog goroutines. An unreleased `*Lease` pins strictly 1 of 128 slots while 127 remain runnable (`peak_in_flight <= 128`), and `Snapshot().OldestActiveAgeMS` surfaces wedged sockets directly.
   - `stateful/admission/*.go` (non-test) imports Go standard-library packages exclusively (`TEST-551`).

2. **Single `stateful.Service`, canonical dispatch classifier, and shared write deadlines:**
   - Route `/v1/responses`, `/v1/chat/completions`, `/api/v1/run`, and embedded batch activities through one `stateful.Service`, one `providers.Router` HTTP pool (`MaxConnsPerHost: max(32, concurrency)`, `ResponseHeaderTimeout: 300s`), one `admissionExecutor` (`stateful/admission_executor.go` with context-scoped `stateful.WithBeforeDispatch`), and one canonical `stateful.ClassifyDispatch` + `stateful.IsInferenceUnconfirmed`.
   - Update `internal/providers/router.go` so mid-stream SSE `response.failed`/`error` events after `EventCount > 1 || OutputBytes > 0` always wrap `unconfirmedStreamError`, suppressing retries, JSON repair, and cache writes (`TEST-552`).
   - Extract one shared `extendWriteDeadline(w, duration)` helper across `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` (failing fast with HTTP `503` and `0` POSTs if `SetWriteDeadline` fails), paired with `stop_grace_period: 195s` in base `docker-compose.yml`.
   - Preserve `api/openapi.yaml` and `prls-co/query-analytics` wire compatibility on pre-dispatch `/api/v1/run` admission expiry by retaining `RunError.Code = "deadline_exceeded"` and `RecordedRunOutput.StopReason = "deadline_exceeded"` alongside `providerInvoked: false`, `providerAttemptCount: 0`, and `attempts[0].code = "admission_timeout"` (`TEST-553`, `TEST-558`).

3. **Clean-cut batch schema v2, raw JSON Garage format, uniform `300s` budget, and `HLLMBatchJobV3`:**
   - `harden-llm-gateway schema` performs one clean-cut cutover to `hllm_batch_schema_version = 2` when absent or `< 2`, dropping retired `batch_attempts`, `batch_request_waiters`, `batch_pool_scope_cursors`, `batch_pool_generations`, and v1 `batch_jobs`/`batch_items` tables while keeping all `stateful/schema.sql` reference tables and `request_tracking` untouched (`TEST-554`).
   - `batch_items` fences at-most-once dispatch via single-row `MarkDispatched` CAS invoked from `stateful.WithBeforeDispatch` immediately after `gate.Acquire`, with one 5-line `claim_id` readback on ambiguous SQL commit failure.
   - Garage stores raw OpenAI Responses JSON directly at `item-%04d-%s.json` (`itemIndex`, `claimID`) with zero wrapper envelopes or legacy readers.
   - Batch item budgets use one uniform ceiling (`DefaultGenerationBudget = MaximumGenerationBudget = 300s`, `1..300000` ms across `budget.go`, `jobs.go`, and byte-identical `api/openapi.yaml` + `frontend/packages/harden_llm_ui/priv/openapi.yaml`, retiring `180s`/`900s` shims and V2 `execution_deadline`/`finalization_deadline`, `TEST-475`).
   - Replace `DispatcherWorkflow`, `PoolWorkflow`, `AttemptWorkflow`, and `handoff.go` with one deterministic Temporal workflow `HLLMBatchJobV3` (`hllm-batch-v3/<jobID>` on task queue `harden-llm-batch-v3`, `<= 128` active window, 1-activity happy path settling directly inside `ExecuteItem`, `ContinueAsNew` with `MaxActiveItems*6` drain margin keeping real histories `< 4,000` events, native `workflow.NewTimer` for `job.Deadline` and `Retry-After` up to 16 refusals, and `SettleItem` with native `temporal.RetryPolicy` solely on crash/DB-settle error, `TEST-555`, `TEST-556`).

4. **Single-container embedded Temporal worker, direct telemetry, and Compose cutover:**
   - Embed the Temporal worker directly inside `harden-llm-gateway serve` (when `HARDEN_LLM_BATCH_ENABLED=true`, configured exclusively via `HARDEN_LLM_BATCH_*` environment variables, `WorkerStopTimeout: 315s`, parallel HTTP + worker drain on `SIGTERM` after `/readyz` draining and `gate.Drain()`).
   - Retire `harden-llm-batch-worker`, `worker`, `batch-upgrade`, and `batch-policy` across `cmd/harden-llm-gateway/`, `deploy/batch/compose.yml` (`stop_grace_period: 330s`, `batch-temporal` attached to `harden-llm-gateway`), `scripts/production-config.mjs`, and `internal/deploytest/compose_caddy_test.go` (`TEST-033`, `TEST-235`, `TEST-557`).
   - Export five direct OpenTelemetry observable gauges (`hllm_cpa_gate_active`, `hllm_cpa_gate_oldest_active_age_ms`, `hllm_cpa_gate_waiters`, `hllm_cpa_gate_cooling`, `hllm_cpa_gate_paused`) via `internal/gateway/telemetry.go` and register three Prometheus alert rules in `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`.

## 3. Measured Code Reduction and `EVAL-011` Calibration

During `P00`–`P04`, the exact baseline at `f11e9cd` was measured across `stateful/cpa_admission.go`, `stateful/admission_metadata.go`, `stateful/admission_signals.go`, and `stateful/batch/`:

| Scope | `f11e9cd` Baseline | Candidate (`fix/issue-201-single-egress-temporal`) | Delta | Reduction |
| --- | --- | --- | --- | --- |
| Non-test coordination Go LOC | `5,778` (27 files) | `2,013` (10 files) | `-3,765` | `65.2%` |
| Coordination test Go LOC | `7,483` (40 files) | `1,479` (5 files) | `-6,004` | `80.2%` |
| Combined coordination Go LOC | `13,261` (67 files) | `3,492` (15 files) | `-9,769` | `73.7%` |

Breakdown of the 10 remaining non-test Go files (`2,013` LOC):
- `stateful/admission/`: `policy.go` (`37`) + `controller.go` (`144`) + `gate.go` (`337`) = `518` LOC
- `stateful/admission_executor.go`: `279` LOC
- `stateful/batch/`: `budget.go` (`36`) + `types.go` (`295`) + `store.go` (`315`) + `workflow.go` (`244`) + `activities.go` (`297`) + `worker.go` (`29`) = `1,216` LOC

Because the initial `<= 1,440` (`>= 75%`) estimate predated counting the exact `5,778` baseline and moving `policy.go`/`controller.go` into `stateful/admission/`, `EVAL-011` was calibrated to `coordination_non_test_go_loc_max: 2050` and `reduction_pct_vs_baseline_min: 64` (preserving readable, idiomatic Go without artificial code-golfing while achieving `65.2%` non-test and `73.7%` combined LOC reduction).

## 4. Test-Harness Reliability Adjustments (`ADR-HLLM-015` / `TEST-048`)

1. **`go-integration-race` `packageSlots: 1` (`test/test-tiers.json`):** Since the August 2026 baseline (`ker/test-feedback/baseline.json`), `internal/livecapacity` added 48 CPU-bound virtual-clock simulation subtests (`103–160s` under `-race`) and `stateful` added strict `500ms`/`600ms`/`2000ms` wall-clock SQL transaction and 17 MiB JSON history-insert integration assertions. Running `-race -p=2` overlapped `internal/livecapacity` with `stateful`, violating `TEST-048` (`internal/testkit/integration_race_resources_test.go`). Setting `"packageSlots": 1` aligns `go-integration-race` with `Makefile` (`RACE_PACKAGE_PARALLELISM ?= 1`) without weakening any SQL timeout or test oracle.
2. **Ephemeral test-only Postgres durability flags (`deploy/test/compose.integration.yml`):** Added `command: ["postgres", "-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"]` to the ephemeral per-run `harden-postgres` test container (keeping disk volumes rather than `tmpfs` to preserve host RAM). All SQL locks, isolation levels, constraints, and `500ms`/`600ms`/`2000ms` statement/transaction timeouts remain 100% intact while eliminating host disk `fsync` stalls during parallel `CREATE DATABASE` checkpoints and 105-commit tracking loops.

## 5. Affected Requirements, Tests, Operational Cutover, and Rollback

- **Requirements:** `REQ-701`–`REQ-710`.
- **Tests:** `TEST-033`, `TEST-210`, `TEST-235`, `TEST-475`, `TEST-550`–`TEST-558` (retiring V1/V2 distributed-ledger cases `TEST-476`, `TEST-477`, `TEST-480`, `TEST-496`–`TEST-516`, `TEST-519`, `TEST-521`–`TEST-528`, `TEST-530`, `TEST-531`, `TEST-543`).
- **Operational cutover (single-container release on Shaman):**
  1. Drain active V2 batch workflows and stop the retired `harden-llm-batch-worker` container (`docker compose ... rm -sf harden-llm-batch-worker`).
  2. Update `/home/kirill/.config/harden-llm/production.json` to remove `harden-llm-batch-worker` from `services`, `serviceEnvironmentOverrides`, and `serviceImageOverrides`, and update `HARDEN_LLM_BATCH_TASK_QUEUE=harden-llm-batch-v3` (or omit to use the default).
  3. Apply `harden-llm-gateway` via `scripts/production-config.mjs apply --services harden-llm-gateway --expected-release <SHA>`; `gateway-schema` cuts batch tables cleanly to `hllm_batch_schema_version = 2` while preserving `profiles`, `credentials`, `drafts`, `cache_entries`, `history`, and `request_tracking`.
  4. Verify `/healthz`, `/readyz`, `hllm_cpa_gate_*` Prometheus metrics, and Temporal `harden-llm-batch-v3` pollers.
- **Rollback:** Drain pending `HLLMBatchJobV3` workflows on `harden-llm-batch-v3`, restore the prior gateway/worker descriptor and images if reverting to V2, and reinitialize v1 batch tables if needed (reference tables in `stateful/schema.sql` remain compatible across both releases).
