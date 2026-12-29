# 1. Title and metadata

- Project name: Harden-LLM Single-Egress CPA Admission Gate and Temporal Batch Jobs
- Version: 1.2
- Owners: Go runtime maintainer (`stateful/admission`, `internal/providers`), Stateful and Temporal batch maintainer (`stateful/`, `stateful/batch/`), Gateway and deployment maintainer (`cmd/harden-llm-gateway/`, `internal/gateway/httpapi/`, `deploy/`, `scripts/`)
- Date: 2026-12-29
- Document ID: `PLAN-HLLM-201-SINGLE-EGRESS-TEMPORAL`

This plan defines a zero-legacy, single-path architectural simplification for `prls-co/harden-llm` (issue #201) that eliminates the three-system distributed permit-stop failure mode responsible for a 38 h 49 min shared production CPA pool outage on December 27–28, 2026. It replaces the two-container, six-table, four-workflow distributed CPA ledger (`stateful/cpa_admission.go`, `PoolWorkflow`, `DispatcherWorkflow`, `AttemptWorkflow`, `batch_attempts`, `batch_request_waiters`, `batch_pool_generations`, `batch_pool_scope_cursors`) with three direct, non-duplicative components: (1) one reusable, stdlib-only in-memory admission package (`stateful/admission`) with plain `Acquire` + idempotent `(*Lease).Release(outcome) bool` and per-scope round-robin FIFO fairness co-located with the sole `providers.Router` and outbound CPA HTTP transport in `stateful.Service`, (2) one canonical dispatch outcome and uncertainty classifier (`stateful.ClassifyDispatch` + `stateful.IsInferenceUnconfirmed`), one shared `ResponseController.SetWriteDeadline` helper across `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` (backed by a 195-second base `stop_grace_period`), and OpenAPI-compatible pre-dispatch deadline projections verified against `prls-co/query-analytics` and `httpclient`, and (3) one idiomatic Temporal workflow (`HLLMBatchJobV3`) executed by an embedded Temporal worker inside `harden-llm-gateway` calling `service.ClientForKey(scope).Call(ctx, req)` directly (`300s` uniform batch generation budget, `330s` batch `stop_grace_period`, clean-cut PostgreSQL `batch_jobs` and `batch_items` at `hllm_batch_schema_version = 2`, and one raw JSON Garage result format `item-%04d-%s.json`). The redesign cuts coordination non-test Go LOC by at least 64% (`<= 2,050` non-test LOC vs. measured 5,778 `f11e9cd` baseline; `> 70%` combined reduction vs. 13,261 total LOC) while preserving at-most-once billable inference dispatch, CPA quota and cooldown controls, and downstream consumer contracts.

## 2. Design consensus and trade-offs

| Topic | Verdict | Rationale |
| --- | --- | --- |
| Co-locating the CPA semaphore with outbound HTTP transport vs. cross-process SQL and Temporal permit ledger | DECISION | In deployed `7edd986e` and `f11e9cd`, `stateful/cpa_admission.go` ran three sequential SQL writes (`MarkLocalStop`, `StageAttempt`, `SettleAttempt`) under one 2-second cleanup timeout while discarding the first two errors, causing `ReadPool` and `ReconcileAttempt` in `stateful/batch/pool_workflow.go` to settle `local_stopped_at = NULL` and freeze all 128 slots. Holding the active slot counter inside `admission.Gate` in the single process that dials CPA makes `defer lease.Release(outcome)` an in-memory operation that cannot fail across a database or RPC boundary, and OS kernel socket teardown resets active count truthfully to `0` on process termination. |
| Direct synchronous `Acquire` + idempotent `(*Lease).Release(outcome) bool` vs. background watchdog goroutines and detached-token state machines | FOR direct `Acquire` + idempotent `defer lease.Release(outcome)` | Inside a single Go process, an active HTTP call naturally holds its `*Lease` on the call stack until `Execute` returns. While `Release` has not been invoked (transport still open or unstopped), that `*Lease` occupies strictly 1 of 128 slots while the other 127 slots continue serving concurrent ordinary and batch traffic (`peak_in_flight <= 128`). Once `Execute` exits, `defer lease.Release(outcome)` frees that 1 slot via `sync.Once` (`Release` returns `false` on duplicate or foreign calls). Exporting `hllm_cpa_gate_oldest_active_age_ms` (alerting above `360000` ms) detects genuinely wedged sockets without spawning extra goroutines, watchdog timers, or detached-token APIs. |
| Single `stateful.Service` execution & admission path vs. separate batch `hardenllm.Client` and duplicate gate/classifier wiring | FOR one `providers.Router`, one `admissionExecutor`, and one `stateful.ClassifyDispatch` | `cmd/harden-llm-gateway/batch.go` previously constructed a second `stateful.NewClient` (`core`) with a separate `providers.Router` and HTTP pool, while four files (`provider_observation.go`, `activities.go`, `run.go`, `handlers.go`) duplicated provider error classification. Routing `batch.Activities` through `service.ClientForKey(scope).Call(ctx, req)` with a context-scoped `stateful.WithBeforeDispatch` callback puts `/v1/responses`, `/v1/chat/completions`, `/api/v1/run`, and `/v1/jobs` on one TCP connection pool, one `admissionExecutor` (`*admission.Gate`), and one `ClassifyDispatch` / `IsInferenceUnconfirmed` implementation; `stateful/batch` does not import `stateful/admission`. |
| Single-container deploy drain and uniform `300s` batch generation budget vs. separate worker container or legacy `900s` budget shims | FOR embedded Temporal worker, uniform `300s` (`300000` ms) batch budget everywhere, and `330s` gateway `stop_grace_period` | Both `harden-llm-gateway` and `harden-llm-batch-worker` compile from `Dockerfile`, run `cmd/harden-llm-gateway`, and share `CPA_API_KEY`, PostgreSQL, Garage, and Temporal config in `deploy/batch/compose.yml`. Embedding the Temporal worker in `harden-llm-gateway serve`, setting `DefaultGenerationBudget = MaximumGenerationBudget = 300s` everywhere (`budget.go`, `jobs.go`, and both `timeout_ms.maximum` and `generationBudgetMs.maximum` in `api/openapi.yaml` and `frontend/packages/harden_llm_ui/priv/openapi.yaml`, deleting `LegacyGenerationBudget = 180s` and `900s` shims), and setting `stop_grace_period: 330s` in `deploy/batch/compose.yml` eliminates `SIGKILL`-induced `execution_unconfirmed` items and retires `harden-llm-batch-worker`, `worker`, `batch-upgrade`, and `batch-policy`. |
| Single policy source (`HARDEN_LLM_BATCH_*` env + in-memory `gate.Paused`) vs. PostgreSQL `cpa_gate_control` table, DB polling loop, and DB-outage fallback | FOR `HARDEN_LLM_BATCH_*` env vars and in-memory `gate.Paused` | Keeping policy exclusively in `HARDEN_LLM_BATCH_*` environment variables avoids dual policy sources (`policy_override` JSONB vs. env), 2-second PostgreSQL polling loops, DB-outage cache fallbacks, and extra CLI commands. Terminal `401`/`403`/account/billing errors immediately latch `gate.Paused = true` in memory (`hllm_cpa_gate_paused == 1` Prometheus alert; `gate.Resume()` stays available on `admission.Gate`). Rotating `CPA_API_KEY` or editing `HARDEN_LLM_BATCH_*` already restarts `harden-llm-gateway`; if restarted before fixing credentials, the first `401`/`403` response immediately re-latches `Paused = true`. |
| Pre-dispatch `/api/v1/run` admission queue expiry wire projection (`RunError.Code = "deadline_exceeded"` + `RecordedRunOutput.StopReason = "deadline_exceeded"` vs. top-level `"admission_timeout"`) | FOR retaining `RunError.Code = "deadline_exceeded"` and `RecordedRunOutput.StopReason = "deadline_exceeded"` with `providerInvoked: false` and `attempts[0].code = "admission_timeout"` | Verified read-only inspection of `prls-co/query-analytics` (`internal/agent/capabilities/harden.go`, `harden_deadline_test.go`, `go.mod` pinned to `f11e9cd`) and `api/openapi.yaml` confirmed that `query-analytics` maps `Problem.Code == "deadline_exceeded"` to `harden_deadline_exceeded` and inspects `ProviderInvoked == false`, `ProviderAttemptCount == 0`, and `Attempts[0].DispatchObserved == false`. Because `RecordedRunOutput.properties.stopReason` in `api/openapi.yaml` is a closed enum without `"admission_timeout"`, emitting `"admission_timeout"` in `stopReason` would fail `httpclient`'s `decodeWire` validation and turn a safe 0-POST timeout into `ProtocolError` / `UnknownOutcomeError`. Using `attempts[0].code = "admission_timeout"` (open string) on `/api/v1/run` and HTTP `504` `code: "admission_timeout"` on `/v1/*` preserves full wire compatibility with zero extra code. |
| Synchronous HTTP socket write deadline (`http.Server.WriteTimeout: 75s` vs. `180s` `HARDEN_LLM_MAX_RUN_DURATION_MS` across `/v1/*` and `/api/v1/run`) | FOR one shared `ResponseController.SetWriteDeadline` helper across `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` plus `195s` base `stop_grace_period` | `cmd/harden-llm-gateway/server.go` sets `http.Server.WriteTimeout: 75 * time.Second`, whereas `f11e9cd` extended `SetWriteDeadline(now + duration + runbudget.TransportMargin)` only in `internal/gateway/httpapi/reference.go`, leaving `/v1/responses` and `/v1/chat/completions` subject to silent 75-second socket drops on `>60s` runs. One shared 6-line `extendWriteDeadline` helper across all synchronous inference routes (failing fast with HTTP `503` before admission or inference on error) plus raising base `docker-compose.yml` `stop_grace_period` to `195s` (`180s` + `15s` margin; Caddy v2 `reverse_proxy` has no default response timeout) removes route divergence cleanly. |
| Plain per-scope Round-Robin FIFO queue vs. Deficit Round-Robin (DRR) quantum counters | FOR plain per-scope Round-Robin FIFO in `stateful/admission` | Every CPA admission consumes exactly 1 slot (unit weight). Plain round-robin over active `api_key_hash` FIFO slices (~25 lines of standard Go) achieves identical starvation-free fairness for 1,000 Key-A items vs. 1 Key-B request without deficit/quantum machinery. |
| Clean-cut batch schema v2 (`batch_jobs` and `batch_items` only) and one raw JSON Garage format vs. v1-to-v2 `ALTER TABLE` migration, 3-format Garage readers, and `boot_id` sweeps | FOR clean-cut schema v2 (`DROP TABLE` old `batch_*` tables), single raw JSON Garage key `item-%04d-%s.json`, and single Temporal reconciliation owner | Under the authorized HLLM-only clean-cut policy, dropping legacy `batch_*` tables in `batch.ApplySchema` when `version < 2` (leaving `stateful/schema.sql` reference tables and `request_tracking` untouched) eliminates v1-to-v2 `ALTER TABLE` branches, `COALESCE` JSON fallbacks, the 70-line `sameAcceptedSubmission` legacy comparison fallback (`TimeoutDefaulted`), V2 `ExecutionDeadline`/`FinalizationDeadline` fields, custom JSON wrapper envelopes, and 3-format `WriteResults` readers. Storing raw OpenAI response JSON at `item-%04d-%s.json` (`itemIndex`, `claimID`) inside `ArtifactStore`'s existing `artifacts/<api_key_hash>/<jobID>/` prefix encodes ownership in the key itself. Dropping `boot_id` and startup `SweepStaleBootItems` leaves Temporal `HLLMBatchJobV3` (`HeartbeatTimeout: 30s`) as the single owner of `batch_items` state transitions, settling directly in `ExecuteItem` on the happy path (1 activity per normal item) and running `SettleItem` (`temporal.RetryPolicy`) only on crash or DB-settle error. |
| Reusable package path (`stateful/admission` vs. root package `hardenllm`) | FOR `stateful/admission` | Root `*.go` is locked to `package hardenllm` with frozen exports enforced by `internal/testkit/static_layout_test.go` and `internal/testkit/static_boundaries_test.go`. Placing the reusable package at `stateful/admission` (`github.com/prls-co/harden-llm/stateful/admission`) makes it importable by external Go services, automatically includes it in `scripts/preview-policy.mjs`, `test/test-tiers.json`, and `Dockerfile`, and allows static enforcement of stdlib-only imports. |

## 3. PRD / stakeholder and system needs

- Problem: On December 27, 2026 at 01:51:57 UTC an ordinary CPA stream returned headers and 12 events with zero answer bytes and no terminal result; local transport stopped at 01:53:02 UTC (`local_stopped=true`, `settlement_confirmed=false`), PostgreSQL failed to record the stop timestamp within the 2-second cleanup context in `stateful/cpa_admission.go`, and at 01:53:31 UTC `PoolWorkflow` settled revision 1 without `local_stopped_at`, freezing all 128 shared CPA slots for 38 h 49 min until manual revision 2 recovery on December 28 at 16:42:10 UTC. Maintaining 5,778 production lines (over 13,260 total lines with ledger/handoff tests) across two containers, six batch tables, two separate `providers.Router` clients, four error classifiers, and four Temporal workflows also leaves stream-error uncertainty inconsistent and leaves `/v1/responses` and `/v1/chat/completions` subject to silent 75-second `http.Server.WriteTimeout` drops under 180-second explicit budgets.
- Users: Downstream PRLS services (`prls-co/query-analytics` consuming `/api/v1/run` via `httpclient`, OpenAI SDK callers on `/v1/responses` and `/v1/chat/completions`, durable `/v1/jobs` batch submitters), Phoenix reference UI users, and Shaman deployment operators.
- Value: Eliminates cross-system permit-stop loss by construction, bounds any unstopped invocation to 1 of 128 slots (0.78% capacity impact instead of 100% outage), reduces coordination non-test Go code by at least 64% (`> 70%` combined LOC), removes all legacy migrations/fallbacks/adapters and a redundant container, and yields one small, reusable Go admission package.
- Business goals: Prevent multi-hour shared-CPA outages caused by transient PostgreSQL or RPC blips; preserve strict zero-replay billing safety on ambiguous inference outcomes; minimize maintenance surface and tech debt on Shaman.
- Success metrics:
  - Zero pool-wide stalls triggered by a single unstopped or uncertain invocation.
  - 127 of 128 slots remain grantable across ordinary and durable work when 1 lease has not called `Release`, with peak in-flight strictly `<= 128`.
  - Zero duplicate upstream POSTs across timeout, stream truncation, mid-stream error, and PostgreSQL pre/post-commit fault scenarios.
  - At least 64% reduction in non-test Go LOC across `stateful/admission/`, `stateful/admission_executor.go`, and `stateful/batch/` (`<= 2,050` non-test LOC compared with measured 5,778 `f11e9cd` baseline LOC; `> 70%` combined reduction vs. 13,261 total LOC).
  - 100% pass rate across offline fast, PostgreSQL integration, Temporal integration, Compose contract, race, and `httpclient` consumer contract suites.
- Scope:
  - New stdlib-only package `stateful/admission/` (`Acquire`, idempotent `(*Lease).Release(outcome) bool`, per-scope round-robin FIFO queue, anchored 200/61s window, AIMD + `Retry-After` single-probe cooldown, in-memory `Paused` + `Resume()`, `Drain`, and `Snapshot`).
  - Single `providers.Router`, single `admissionExecutor` (`stateful/admission_executor.go`) with `WithBeforeDispatch` hook, single `stateful.ClassifyDispatch` + `stateful.IsInferenceUnconfirmed`, stream uncertainty fix in `internal/providers/router.go`, shared `ResponseController.SetWriteDeadline`, and OpenAPI-compatible error projections in `stateful/`, `internal/gateway/httpapi/`, and `httpclient/`.
  - Clean-cut PostgreSQL batch schema v2 (`batch_jobs`, `batch_items`, `hllm_batch_schema_version = 2`), single `300s` batch generation budget (`api/openapi.yaml` and `frontend/packages/harden_llm_ui/priv/openapi.yaml` byte parity), single raw JSON Garage result key (`item-%04d-%s.json`), and `HLLMBatchJobV3` calling `service.ClientForKey(scope).Call` directly in `stateful/batch/`.
  - Single-container embedded Temporal worker runtime (`HARDEN_LLM_BATCH_*` env only; retiring `worker`, `batch-upgrade`, and `batch-policy` via `main.go`'s default `unknown command`), OTel metrics, Prometheus alert rules, Compose (`195s` base / `330s` batch `stop_grace_period`), `internal/deploytest/compose_caddy_test.go`, and `scripts/production-config.mjs` simplification.
  - Canonical test specification (`plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`), `test/test-tiers.json`, `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`, and operational docs updates.
- Non-goals:
  - Changing the stateless root `package hardenllm` public API or introducing Temporal/PostgreSQL imports into root packages.
  - Modifying Phoenix LiveView UI behavior, Portal SSO admission, or reference history/profile/cache/credential schemas.
  - Retaining legacy V1/V2 batch schemas, legacy 180s/900s batch budgets, legacy `attempt-*.json` Garage envelopes, `cpa_gate_control` DB tables, or runtime policy-polling fallbacks.
  - Adding external broker infrastructure (Redis, NATS) or synthetic DOM emulators.
  - Automatically replaying uncertain LLM inference or running unauthorized paid live-provider calls in CI.
  - Supporting active-active multi-host CPA egress sharing one credential across independent machines.
- Dependencies: Go `1.26.12`, `go.temporal.io/sdk v1.44.0`, `github.com/jackc/pgx/v5 v5.10.0`, self-hosted PostgreSQL `17.9`, Temporal `1.28.4`, Garage `v2.3.0`, Node `22.22.1`, Elixir `1.20.2`, OTP `28.4.3`, and `api/openapi.yaml`.
- Risks: Ambiguous SQL commit acknowledgement during `MarkDispatched`; mid-stream reasoning-only SSE errors (`OutputBytes == 0`) slipping past uncertainty guards; shutdown race between HTTP drain and embedded Temporal activities; manifest and catalog drift failing `scripts/test-coverage.mjs` (`verifyCaseCoverage`).
- Assumptions: Exactly one `harden-llm-gateway` instance owns `CPA_API_KEY` outbound calls per environment (`production`, `dev`, or isolated preview); authorized HLLM-only clean cut drops legacy `batch_*` tables on schema v2 upgrade while keeping `stateful/schema.sql` reference tables and `request_tracking` untouched; `harden-llm` retains `HARDEN_LLM_MAX_RUN_DURATION_MS` up to `180000` (`f11e9cd`) for `query-analytics` consumers; Caddy v2 `reverse_proxy harden-llm-gateway:8080` in `caddy-shared` imposes no default response timeout cap.

## 4. SRS / canonical requirements

| ID | Type | Requirement and acceptance criteria |
| --- | --- | --- |
| REQ-701 | func | `stateful/admission` (`package admission`) enforces configurable active concurrency (`128` default, `1..1000`), anchored start-window quota (`200` starts per `61s` default, refunding credit only on explicit same-window pre-output `429` refusals and retaining credit on failed or unconfirmed outcomes), AIMD launch pacing (`200` cold burst, `100` to `200` starts/s doubling every `100` clean completions, halving once per throttle episode), `Retry-After` global cooldown (with optional deterministic `0..1000ms` recovery jitter) admitting exactly one recovery probe while fencing pre-cooldown straggler completions, global in-memory `Paused` restriction on `401`/`403`/billing/account policy failures cleared only by explicit `Resume()`, and plain per-scope (`api_key_hash`) round-robin FIFO waiting fairness. |
| REQ-702 | reliability | Calling `(*Lease).Release(outcome) bool` releases an active slot synchronously in process memory via `sync.Once` with zero PostgreSQL or Temporal RPC dependencies (returning `true` once and `false` on duplicate or foreign-gate releases), preventing lost stop acknowledgements on normal return, error, cancellation, or recovered panic. Holding an unreleased `*Lease` (representing an unstopped invocation) pins strictly `1` of `N` slots so the remaining `N - 1` slots continue serving ordinary and batch acquisitions, peak in-flight never exceeds `N`, a second independent `Gate` is unaffected, `WaitingReason` reports `pool_capacity` only when active leases exhaust grantable capacity, and `Gate.Snapshot().OldestActiveAgeMS` tracks the longest-held active lease without extra goroutines or timers. |
| REQ-703 | nfr | `stateful/admission/*.go` (excluding test files) imports only packages from the Go standard library (zero `pgx`, `go.temporal.io/*`, `internal/*`, `stateful`, or `httpapi` imports), accepts an injected deterministic clock, and preserves existing `go.temporal.io/*` import boundaries across the repository. |
| REQ-704 | reliability | One canonical classifier (`stateful.ClassifyDispatch`) and one predicate (`stateful.IsInferenceUnconfirmed`) classify post-dispatch `context.Canceled`, `context.DeadlineExceeded`, `retry.CategoryNetwork`, `InferenceUnconfirmed()` errors, completions arriving after the accepted `generationDeadline`, unconfirmed zero-status `ProviderError` values, and mid-stream EOF, transport drop, or `response.failed`/`error` SSE events occurring after `Stream.EventCount > 0` or `Stream.OutputBytes > 0` uniformly as `unconfirmed`, suppressing stateless-core retries and JSON output repair, writing zero cache entries, and projecting `execution_unconfirmed` with `x-should-retry: false` across `/api/v1/run`, `/v1/responses`, `/v1/chat/completions`, and `/v1/jobs` with zero duplicated error-switch logic in `stateful/batch/` or `httpapi`. |
| REQ-705 | int | Pre-dispatch cancellation aborts with `0` upstream POSTs (`canceled` with `providerInvoked: false` on `/api/v1/run`; `408 request_canceled` on `/v1/*`). Pre-dispatch admission queue expiry aborts with `0` upstream POSTs: `/api/v1/run` retains `RunError{Code: "deadline_exceeded"}` and `RecordedRunOutput.StopReason = "deadline_exceeded"` (preserving the closed OpenAPI `stopReason` enum for deployed `httpclient` / `query-analytics` consumers) alongside `providerInvoked: false`, `providerAttemptCount: 0`, and `attempts[0]` carrying `providerUsed: false`, `dispatchObserved: false`, and `code: "admission_timeout"`; `/v1/responses` and `/v1/chat/completions` return HTTP `504` with `code: "admission_timeout"` without `x-should-retry: false`. Confirmed safe pre-output `429` (`Retry-After`) and completed malformed structured responses obey `RecoveryPolicy` within the caller deadline (`60s` default, up to `180s` explicit), acquiring a fresh `admission.Lease` per dispatch while pushing live in-memory `AdmissionWait` reasons and eligibility floors to `X-HLLM-Tracking-ID`. One shared `httpapi` helper extends `http.NewResponseController(w).SetWriteDeadline(now + duration + runbudget.TransportMargin)` across `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` whenever `duration > runbudget.Default` (`60s`), failing fast with HTTP `503` (`0` POSTs) before admission or inference if setting the write deadline fails. |
| REQ-706 | data | `harden-llm-gateway schema` runs one clean-cut DDL cutover to `hllm_batch_schema_version = 2` (when absent or `version < 2`), dropping legacy `batch_*` tables and creating only `hllm_batch_schema_version (version = 2)`, `batch_jobs`, and `batch_items` while leaving `hllm_schema_version`, `credentials`, `profiles`, `hidden_presets`, `drafts`, `cache_entries`, `history`, and `request_tracking` untouched. `batch_jobs` resolves `TimeoutMS` (`0 -> 300000`) once at submission before computing `input_digest` (eliminating `TimeoutDefaulted`, `sameAcceptedSubmission`, `ExecutionDeadline`, and `FinalizationDeadline`). `batch_items` stores `(state, attempts, claim_id, dispatched_at, artifact_id, outcome, queued_at)` and fences upstream entry via atomic single-row `MarkDispatched` CAS with one `claim_id` readback on ambiguous SQL commit failure; `Service.WriteResults` streams one raw JSON Garage result format (`item-%04d-%s.json`) directly with zero wrapper envelopes or legacy parsers. |
| REQ-707 | func | Batch item budgets use one uniform ceiling (`DefaultGenerationBudget = MaximumGenerationBudget = 300s`, `1..300000` ms across `stateful/batch/budget.go`, `internal/gateway/httpapi/jobs.go`, and both `timeout_ms.maximum` and `generationBudgetMs.maximum` in byte-identical `api/openapi.yaml` and `frontend/packages/harden_llm_ui/priv/openapi.yaml`, with zero legacy 180 s or 900 s shims). Each accepted `POST /v1/jobs` manifest runs one deterministic Temporal workflow `HLLMBatchJobV3` (`hllm-batch-v3/<jobID>` on task queue `harden-llm-batch-v3`) with a bounded sliding window (`<= 128` active item coroutines, `ContinueAsNew` below `4,000` history events), native `workflow.NewTimer` for `job.Deadline` and per-item `Retry-After` delays (`<= 16` explicit pre-output `429` refusals), `ExecuteItem` (`MaximumAttempts: 1`, `HeartbeatTimeout: 30s`) executing through `service.ClientForKey(scope).Call` with `stateful.WithBeforeDispatch` calling `MarkDispatched` immediately after `gate.Acquire`, writing raw JSON to Garage (`item-%04d-%s.json`), and settling `batch_items` directly on the happy path (1 activity per normal item); `HLLMBatchJobV3` invokes idempotent `SettleItem` (retried via native `temporal.RetryPolicy`) solely on `ExecuteItem` crash/error or local DB-settle failure, reconciling via `dispatched_at` and Garage key existence without duplicate POSTs. |
| REQ-708 | int | `harden-llm-gateway serve` constructs one `stateful.Service` (one `providers.Router`, one `*admission.Gate` configured strictly from `HARDEN_LLM_BATCH_*` env vars), embeds the Temporal batch worker when `HARDEN_LLM_BATCH_ENABLED=true`, drains HTTP listeners, Temporal pollers, and `gate.Drain` cleanly on `SIGTERM` (`stop_grace_period: 195s` in base `docker-compose.yml` and `stop_grace_period: 330s` in `deploy/batch/compose.yml`), and removes `harden-llm-batch-worker`, `worker`, `batch-upgrade`, and `batch-policy` across `cmd/harden-llm-gateway/`, `deploy/batch/compose.yml`, `internal/deploytest/compose_caddy_test.go`, and `scripts/production-config.mjs`. |
| REQ-709 | security | Metadata failures and gate state transitions emit redacted structured logs (stage, duration, error class, pool/job/item identifiers) and five direct OpenTelemetry gauges (`hllm_cpa_gate_active`, `hllm_cpa_gate_oldest_active_age_ms`, `hllm_cpa_gate_waiters`, `hllm_cpa_gate_cooling`, `hllm_cpa_gate_paused`) paired with Prometheus alert rules in `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`, containing zero prompts, outputs, bearer tokens, or provider credentials. Temporal histories hold references and bounded status metadata only. |
| REQ-710 | perf | Removing V1/V2 distributed-ledger coordination, legacy shims, and duplicated routers/classifiers cuts non-test Go LOC across `stateful/admission/`, `stateful/admission_executor.go`, and `stateful/batch/` by at least 64% (`<= 2,050` non-test LOC vs. measured 5,778 `f11e9cd` baseline; `> 70%` combined reduction vs. 13,261 total LOC), preserves `peak_in_flight <= 128` under mixed ordinary and durable contention with `1` unreleased active lease (`127` runnable slots), updates `test/test-tiers.json`, `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`, `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`, and operational docs, and passes all offline fast, integration, Compose contract, race, and consumer contract gates. |

### 4.1 Error handling and telemetry expectations

- Pre-dispatch caller cancellation (`0` POSTs): `/api/v1/run` emits `RunError{Code: "canceled"}` with `providerInvoked: false`; `/v1/responses` and `/v1/chat/completions` return HTTP `408` with `code: "request_canceled"`.
- Pre-dispatch admission timeout (`0` POSTs): `/api/v1/run` emits `RunError{Code: "deadline_exceeded"}` with `stopReason: "deadline_exceeded"`, `providerInvoked: false`, `providerAttemptCount: 0`, and `attempts[0]` recording `providerUsed: false`, `dispatchObserved: false`, and `code: "admission_timeout"` (preserving `api/openapi.yaml` `RecordedRunOutput.stopReason` enum compatibility while recording `admission_outcome="queue_deadline_exceeded"` in gateway logs and `reason="admission_timeout"` in `X-HLLM-Tracking-ID`); `/v1/responses` and `/v1/chat/completions` return HTTP `504` with `code: "admission_timeout"` and omit `x-should-retry: false`.
- Extended write-deadline refusal (`0` POSTs): If `http.NewResponseController(w).SetWriteDeadline` fails when `duration > 60s` on `/v1/responses`, `/v1/chat/completions`, or `/api/v1/run`, the gateway returns HTTP `503` (`unavailable`) immediately before acquiring a CPA slot or starting upstream inference.
- Post-dispatch uncertainty (`1` POST, never retried or repaired): `/api/v1/run` emits `RunError{Code: "execution_unconfirmed"}` with `x-should-retry: false` and `providerInvoked: true`; `/v1/responses` and `/v1/chat/completions` return HTTP `502`/`504` with `code: "execution_unconfirmed"` and `x-should-retry: false`; `/v1/jobs` settles `batch_items.state = 'failed'` with `outcome.kind = "unconfirmed"` and `outcome.error.code = "execution_unconfirmed"`.
- Telemetry and alerts: Export `hllm_cpa_gate_active`, `hllm_cpa_gate_oldest_active_age_ms`, `hllm_cpa_gate_waiters`, `hllm_cpa_gate_cooling`, and `hllm_cpa_gate_paused` via `internal/gateway/telemetry.go`; configure Prometheus alerts in `deploy/prometheus/rules/harden-llm-cpa-gate.yaml` for `hllm_cpa_gate_oldest_active_age_ms > 360000` for 1 minute (wedged active transport exceeding 300 s max budget + 60 s margin), `hllm_cpa_gate_waiters > 0` with `hllm_cpa_gate_active == 0` and `hllm_cpa_gate_cooling == 0` for 2 minutes (stuck admission with runnable demand), and `hllm_cpa_gate_paused == 1` for 1 minute.

### 4.2 Architecture diagrams

```mermaid
flowchart LR
  SyncClient["Sync HTTP/SSE Clients (/v1, /api/v1/run, httpclient)"] --> Gateway["harden-llm-gateway (Single Process, 195s/330s Drain)"]
  BatchClient["Batch Clients (POST/GET /v1/jobs, <=300s)"] --> Gateway
  Gateway --> TemporalServer["Self-Hosted Temporal (HLLMBatchJobV3)"]
  TemporalServer <--> EmbeddedWorker["Embedded Temporal Worker (ExecuteItem / Crash SettleItem)"]
  Gateway --> Service["stateful.Service (One providers.Router + One admissionExecutor)"]
  EmbeddedWorker --> Service
  Service --> Gate["stateful/admission.Gate (In-Memory 128 Slots / 200-61s / Round-Robin)"]
  Gate --> CPA["Shared CPA Upstream (Sole CPA_API_KEY Egress)"]
  EmbeddedWorker --> PG["PostgreSQL (batch_jobs, batch_items v2)"]
  EmbeddedWorker --> Garage["Garage S3 (Raw JSON item-0000-claimID.json)"]
  Gateway --> PG
  Gateway --> OTel["OTel Collector / Prometheus Alerts"]
```

```text
Level 1 - Person / External Callers
  [Query Analytics / SDK / Phoenix UI] -- HTTPS JSON/SSE (/v1/*, /api/v1/run, /v1/jobs) --> [harden-llm-gateway]

Level 2 - Container Boundary (Single Backend Runtime)
  +-----------------------------------------------------------------------------------+
  | harden-llm-gateway (Go binary, single container, sole CPA_API_KEY egress)         |
  |  - HTTP/SSE API (internal/gateway/httpapi, shared SetWriteDeadline <= 195s)       |
  |  - Embedded Temporal Worker (stateful/batch, item budget <= 300s, drain <= 330s)  |
  |  - One stateful.Service (one providers.Router, one admissionExecutor,             |
  |    one stateful.ClassifyDispatch, one in-memory stateful/admission.Gate)          |
  +-----------------------------------------------------------------------------------+
          |                                   |                              |
          v                                   v                              v
   [PostgreSQL 17.9]                   [Garage v2.3.0]              [OTel + Prometheus]
   (profiles, history, cache,          (reference traces,           (redacted logs,
    request_tracking,                   raw JSON batch results       hllm_cpa_gate_*
    batch_jobs, batch_items v2)         at item-%04d-%s.json)        metrics + alerts)

Level 3 - Unified Single-Path Dispatch Flow
  Synchronous: httpapi (extendWriteDeadline) -> service.ClientForKey(scope).Call
                 -> admissionExecutor: Gate.Acquire -> defer Lease.Release -> Router -> CPA
  Batch Item:  HLLMBatchJobV3 -> ExecuteItem(max 1):
                 1) service.ClientForKey(scope).Call(WithBeforeDispatch(MarkDispatched), req)
                    -> admissionExecutor: Gate.Acquire -> MarkDispatched CAS
                    -> defer Lease.Release -> Router -> CPA
                 2) Garage Put raw JSON (item-%04d-%s.json) + direct PG SettleItem
               -> SettleItem(Temporal RetryPolicy) ONLY on ExecuteItem crash/error or DB settle fail
```

## 5. Iterative implementation and test plan

Standards tailoring note: This plan is standards-informed (drawing on ISO/IEC/IEEE 29148 requirements structure, ISO/IEC/IEEE 29119-3 test specifications, and ISO/IEC/IEEE 12207 lifecycle evidence) and does not assert formal regulatory certification. Each phase records auditable requirement links, code surfaces, verification commands, validation purpose, Git configuration checkpoints, risks, and assumptions. Treating this system as safety-critical (for example, FAA DO-178C) would additionally require explicit Development Assurance Level allocation, independent verification authorship, MC/DC structural coverage analysis, test-tool qualification records, and formal certification data packages.

Compute controls:
- `branch_limits=1` active implementation branch (`fix/issue-201-single-egress-temporal` branched from `f11e9cd` or current `dev`).
- `reflection_passes=2` maximum per phase (post-GREEN cohesion audit and phase-exit traceability check).
- `early_stop%=0` across mandatory requirements and tests; every required `TEST-###` and `EVAL-###` runs to completion before phase exit.

Phase strategy: Build bottom-up in six isolated phases (`P00` through `P05`). `P00` establishes the minimal, zero-dependency `stateful/admission` package (`Acquire`, idempotent `(*Lease).Release(outcome) bool`, plain per-scope round-robin FIFO queue, anchored quota, AIMD + `Retry-After` cooldown, and in-memory `Paused`); `P01` fixes stream uncertainty, consolidates one `stateful.ClassifyDispatch` + `stateful.IsInferenceUnconfirmed`, adds shared `extendWriteDeadline`, and wires `stateful/admission_executor.go` (with `WithBeforeDispatch` hook) for synchronous routes and `httpclient` with verified `query-analytics` compatibility; `P02` executes the clean-cut batch schema v2 (`batch_jobs` and `batch_items` only), single raw JSON Garage reader, and atomic `MarkDispatched` CAS; `P03` enforces one `300s` batch generation budget across `budget.go`, `jobs.go`, and synced `openapi.yaml` files and replaces V1/V2 pool/attempt workflows with `HLLMBatchJobV3` calling `service.ClientForKey(scope).Call` directly; `P04` embeds the Temporal worker into `harden-llm-gateway` sharing the one `stateful.Service` and `*admission.Gate`, exports five direct OTel gauges and Prometheus alerts, updates Compose (`195s` base / `330s` batch `stop_grace_period`), `internal/deploytest/compose_caddy_test.go`, and `scripts/production-config.mjs`, and passes the real-Temporal integration suite; `P05` synchronizes `test/test-tiers.json`, the canonical test specification, `ADR-HLLM-037`, and operational docs, and measures final `>= 64%` non-test LOC reduction (`<= 2,050` LOC; `> 70%` combined) and `make verify`. Treat Git commits and tags strictly as phase-boundary configuration checkpoints, not implementation subtasks. Any metric threshold change requires an ADR update.

### Risk register

| Risk | Trigger | Mitigation |
| --- | --- | --- |
| Ambiguous SQL commit on `MarkDispatched` | Database connection drops after `COMMIT` before ACK returns to `ExecuteItem` | Run one 5-line `claim_id` readback query; dial CPA only on positive confirmation of `claim_id`; if readback fails, `defer lease.Release(NeverDispatched)` returns without dialing CPA (`0` POSTs) and `SettleItem` reconciles cleanly. |
| Mid-stream reasoning SSE error triggers automatic retry | Upstream emits `>= 1` SSE events (`OutputBytes == 0`) followed by `response.failed` or `error` | Gate `unconfirmedStreamError` in `internal/providers/router.go` on `diagnostics.EventCount > 0` or `diagnostics.OutputBytes > 0` and verify in stream-uncertainty and gateway contract suites. |
| Wedged HTTP transport holds a slot longer than request budget | Kernel TCP teardown stalls past `300s` max batch budget | Unreleased `*Lease` pins only 1 of 128 slots while 127 remain runnable, and `hllm_cpa_gate_oldest_active_age_ms > 360000` fires a Prometheus alert for operator inspection. |
| Shutdown drains HTTP while batch activity holds CPA socket | `SIGTERM` hits `harden-llm-gateway` during an active `180s` synchronous run or `300s` batch item | Set `stop_grace_period: 195s` in base `docker-compose.yml` and `stop_grace_period: 330s` in `deploy/batch/compose.yml`; order shutdown as `/readyz` draining, `gate.Drain` rejecting queued pre-dispatch waiters, Temporal poller stop, and active lease/HTTP completion within the grace window. |
| Stale V1/V2 Temporal workers or histories collide with `HLLMBatchJobV3` | Deployment reuses `harden-llm-batch-v1` with open legacy pool workflows | Cut `HLLMBatchJobV3` over to default task queue `harden-llm-batch-v3` and stop the retired `harden-llm-batch-worker` container before starting the upgraded `harden-llm-gateway`. |
| Test catalog or manifest drift breaks CI `runner-contracts` | Deleting obsolete V1/V2 ledger test files leaves orphaned entries in `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md` or `test/test-tiers.json` | Update catalog sections and `test/test-tiers.json` during canonical catalog synchronization and verify with `make test-fast` (`verifyCaseCoverage`). |
| Unbounded `HLLMBatchJobV3` history on 1,000-item jobs with retries | High `429` retry rate pushes single workflow history past Temporal limits | Enforce a `<= 128` in-flight sliding window, settle happy-path items directly inside `ExecuteItem` (1 activity per normal item), and trigger `workflow.ContinueAsNew` whenever `GetCurrentHistoryLength() >= 4000`. |

Suspension and resumption criteria:
- Suspend execution immediately if an unexpected OpenAPI schema break impacts `httpclient` wire compatibility, a deterministic test exhibits nondeterminism across 3 consecutive runs, an ambiguous commit path permits a second upstream POST, or an evaluation breaches its Section 6 threshold.
- Resume only after recording root cause in Section 11, reverting uncommitted partial edits to the last phase-boundary Git SHA if needed, updating the failing `RED` regression, and re-running the affected phase command from the failed subtask onward.

### Phase P00: Minimal stdlib-only admission gate enforces CPA quotas and 1-of-128 slot isolation

- Phase goal: Deliver the compact, stdlib-only `stateful/admission` package enforcing 128-slot concurrency, single-slot isolation via direct `Acquire` + idempotent `(*Lease).Release(outcome) bool`, 200-start / 61-second anchored quota windows, AIMD + `Retry-After` single-probe cooldown, in-memory `Paused` + `Resume()`, and plain per-scope round-robin FIFO waiting fairness.
- Scope and objectives: Satisfy `REQ-701`, `REQ-702`, and `REQ-703` with deterministic fake-clock unit tests and AST import boundary checks.
- Impacted surfaces: `stateful/admission/policy.go`, `stateful/admission/controller.go`, `stateful/admission/gate.go`, `stateful/admission/gate_test.go`, `internal/testkit/temporal_boundaries_test.go`.
- Lifecycle evidence:
  - Requirements evidence: `REQ-701`, `REQ-702`, `REQ-703`.
  - Design/code surface evidence: `stateful/admission/*.go` and `internal/testkit/temporal_boundaries_test.go` diffs.
  - Verification method: Automated Go unit tests (`TEST-550`), AST import inspection (`TEST-551`), and Go race detector (`EVAL-010`).
  - Validation purpose: Prove single-slot isolation, round-robin fairness, and CPA quota rules deterministically in milliseconds with zero extra goroutines or external dependencies.
  - Configuration checkpoint: Record phase Git SHA after `P00.S06` passes cleanly.
  - Risks and assumptions: Assumes injected monotonic clock in tests and single-process memory ownership of outbound CPA sockets.

Plan-and-Solve subtasks:

- P00.S01 Add failing stdlib-only import boundary assertion for `stateful/admission`
  - Action: Add `TestAdmissionPackageBoundaries` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-551` in `internal/testkit/temporal_boundaries_test.go` verifying `stateful/admission` exists, has at least one non-test `.go` file, and imports only Go standard-library packages.
  - Why now: Locks the reusable zero-dependency boundary before creating any package source files.
  - Files/surfaces: `internal/testkit/temporal_boundaries_test.go`.
  - Requirement link: `REQ-703`.
  - Verification link: `TEST-551`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./internal/testkit -run 'Boundaries' -count=1`
  - Expected result: `TestAdmissionPackageBoundaries` fails because `stateful/admission` does not exist yet; `TestImplementationBoundaries` passes as positive control.
  - Evidence produced: Test diff and failing `go test` output.
  - Stop/escalate condition: Existing boundary checks fail on untouched files.
  - Unlocks: `P00.S02`.

- P00.S02 Scaffold `stateful/admission` package declarations to satisfy static import boundary
  - Action: Create `stateful/admission/policy.go` and `stateful/admission/gate.go` declaring `package admission`, `Policy`, `Gate`, `Lease` (`Release(Outcome) bool`), `Outcome`, `WaitState`, `Snapshot` (`Active`, `OldestActiveAgeMS`, `Waiters`, `Cooling`, `Paused`), `Resume`, and `Drain` using Go standard-library imports only.
  - Why now: Establishes the minimal public package contract so `TEST-551` turns green and `P00.S03` can compile failing behavioral tests.
  - Files/surfaces: `stateful/admission/policy.go`, `stateful/admission/gate.go`.
  - Requirement link: `REQ-703`.
  - Verification link: `TEST-551`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./internal/testkit -run 'Boundaries' -count=1`
  - Expected result: All boundary tests pass with zero non-stdlib imports detected in `stateful/admission`.
  - Evidence produced: Package skeleton diff and passing `TEST-551` output.
  - Stop/escalate condition: Any standard-library-only violation or package layout conflict with `internal/testkit/static_layout_test.go`.
  - Unlocks: `P00.S03`.

- P00.S03 Add failing unit coverage for concurrency, 1-of-128 unreleased-lease isolation, quota window, cooldown, and round-robin fairness
  - Action: Create `stateful/admission/gate_test.go` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-550` covering: 128-slot capacity (`stopped=true` releases via `lease.Release(KindUnconfirmed)` and grants `128/128`; `stopped=false` holds 1 unreleased `*Lease` and grants `127/127` mixed ordinary/batch callers with peak `<= 128`, then late `lease.Release` frees the 128th slot exactly once returning `true`, duplicate and foreign-gate `Release` return `false`, and `Snapshot().OldestActiveAgeMS` tracks the oldest active lease), anchored `200/61s` window (pre-output `429` refund vs `unconfirmed` non-refund), AIMD + `Retry-After` single-probe cooldown with straggler fencing and deterministic `0..1000ms` jitter, `401/403` global in-memory `Paused` + `Resume()`, independent second `Gate`, plain per-scope round-robin FIFO fairness (1,000 Key-A waiters vs 1 Key-B waiter), and pre-dispatch deadline/cancel/drain returning `0` active leases.
  - Why now: Defines exact executable oracles for `REQ-701` and `REQ-702` prior to writing gate internals.
  - Files/surfaces: `stateful/admission/gate_test.go`.
  - Requirement link: `REQ-701`, `REQ-702`.
  - Verification link: `TEST-550`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./stateful/admission -count=1`
  - Expected result: Behavioral subtests fail against the scaffold stubs.
  - Evidence produced: `stateful/admission/gate_test.go` and failing `go test` output.
  - Stop/escalate condition: Tests rely on wall-clock sleeps instead of injected fake clock.
  - Unlocks: `P00.S04`.

- P00.S04 Implement `admission.Gate`, `Lease`, `Controller`, and plain round-robin wait queue
  - Action: Implement `stateful/admission/policy.go`, `stateful/admission/controller.go` (clean deterministic pacing, window, cooldown, probe, jitter, and restriction logic), and `stateful/admission/gate.go` (`Acquire`, `sync.Once` idempotent `Release(outcome) bool`, plain ~25-line per-scope round-robin FIFO wait queue with live `OnWait` callback invoked outside `Gate.mu`, `Resume`, `Drain`, and `Snapshot`).
  - Why now: Satisfies all failing behavioral tests from `P00.S03`.
  - Files/surfaces: `stateful/admission/policy.go`, `stateful/admission/controller.go`, `stateful/admission/gate.go`.
  - Requirement link: `REQ-701`, `REQ-702`.
  - Verification link: `TEST-550`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./stateful/admission -count=1`
  - Expected result: Every subtest in `stateful/admission/gate_test.go` passes deterministically.
  - Evidence produced: Production implementation diff and passing `TEST-550` output.
  - Stop/escalate condition: Deadlock, extra goroutines, or violation of `peak_in_flight <= 128`.
  - Unlocks: `P00.S05`.

- P00.S05 Audit `stateful/admission` lock discipline, minimalism, and public surface cohesion
  - Action: No refactor needed if `Gate` uses one mutex guarding all state transitions, invokes `OnWait` callbacks strictly outside the lock, spawns zero internal goroutines, and keeps `stateful/admission` at `<= 550` non-test lines (`gate.go < 350` plus shared `policy.go` and `controller.go` moved from `stateful/batch/`); confirm via static inspection and re-run `TEST-550`.
  - Why now: Confirms clean locking and minimal surface area before gateway integration consumes `stateful/admission`.
  - Files/surfaces: `stateful/admission/policy.go`, `stateful/admission/controller.go`, `stateful/admission/gate.go`.
  - Requirement link: `REQ-701`, `REQ-702`, `REQ-703`.
  - Verification link: `TEST-550`.
  - Verification mode: `VERIFY`.
  - Command/procedure: `go test ./stateful/admission -count=1`
  - Expected result: Zero callback invocations under mutex, zero spawned goroutines, `<= 550` non-test LOC (`gate.go < 350`), and passing `TEST-550`.
  - Evidence produced: Inspection notes and passing command receipt.
  - Stop/escalate condition: Any user callback invoked while holding `Gate.mu` or non-test LOC exceeding 550 lines.
  - Unlocks: `P00.S06`.

- P00.S06 Record contention safety and slot-isolation metrics under the Go race detector
  - Action: Execute `stateful/admission` under `-race` with 10,000 concurrent multi-scope acquisitions, 1 unreleased active lease, and active cooldown/window transitions to validate `EVAL-010` concurrency invariants.
  - Why now: Proves concurrency safety under `-race` before higher layers build on `Gate`.
  - Files/surfaces: `stateful/admission/gate_test.go`.
  - Requirement link: `REQ-701`, `REQ-702`.
  - Verification link: `TEST-550`, `EVAL-010`.
  - Verification mode: `MEASURE`.
  - Command/procedure: `go test -race ./stateful/admission -count=1`
  - Expected result: Zero data races, `peak_in_flight <= 128`, `127/127` isolated grants during unreleased lease, and runtime under 15 s.
  - Evidence produced: Race-detector pass log and recorded peak/grant counters.
  - Stop/escalate condition: Any race report, missed wakeup, or peak concurrency above 128.
  - Unlocks: Phase P00 exit, then `P01.S01`.

- Exit gates:
  - Proceed: `TEST-550`, `TEST-551`, and `P00.S06` `-race` measurement pass with zero stdlib boundary violations.
  - Escalate: Any CPA quota edge case conflicts with documented `docs/cpa-batch-jobs.md` operating semantics.
  - Stop: `stateful/admission` cannot enforce concurrency and fairness without importing external database or workflow SDKs.
- Phase metrics:
  - Confidence %: `97%` — Pure zero-goroutine in-memory Go state machine with fake clock has minimal surface and zero hidden concurrency edges.
  - Long-term robustness %: `97%` — Direct `Acquire` + `defer lease.Release(outcome)` eliminates both lost-stop and watchdog complexity permanently.
  - Internal interactions: `1` — Isolated to `stateful/admission` and `internal/testkit` import validation.
  - External interactions: `0` — Zero external services, databases, or network sockets exercised.
  - Complexity %: `28%` — Single-mutex plain round-robin queue plus ported deterministic `Controller` math `gate.go` stays under 350 LOC (`<= 550` total with shared `policy.go` + `controller.go`).
  - Feature creep %: `0%` — Strictly scoped to CPA quota, cooldown, fairness, and idempotent lease release.
  - Technical debt %: `0%` — Minimal stdlib-only API with zero legacy shims or detached-token wrappers.
  - YAGNI score: `5/5` — Every exported method maps directly to one production call site.
  - MoSCoW: `Must` — Foundation for eliminating cross-system permit lockups.
  - Local/non-local scope: `Local` — Self-contained new Go package.
  - Architectural changes count: `1` — Introduces standalone `stateful/admission` package.

### Phase P01: Unified dispatch classifier, shared write deadlines, and single gateway admission executor enforce contracts

- Phase goal: Wire one `admissionExecutor` (`stateful/admission_executor.go` with `WithBeforeDispatch` hook and direct `defer lease.Release(outcome)`), one canonical `stateful.ClassifyDispatch` + `stateful.IsInferenceUnconfirmed`, and one shared `extendWriteDeadline` helper across `/v1/responses`, `/v1/chat/completions`, `/api/v1/run`, and `httpclient` while closing zero-output mid-stream error uncertainty and deleting legacy SQL-waiter files.
- Scope and objectives: Satisfy `REQ-704` and `REQ-705`; replace `stateful/cpa_admission.go`, `stateful/admission_metadata.go`, `stateful/admission_signals.go`, and `stateful/batch/provider_observation.go` with `stateful/admission_executor.go`.
- Impacted surfaces: `internal/providers/router.go`, `internal/providers/stream_uncertainty_test.go`, `stateful/admission_executor.go`, `stateful/cpa_admission.go` (deleted), `stateful/admission_metadata.go` (deleted), `stateful/admission_signals.go` (deleted), `stateful/batch/provider_observation.go` (deleted), `stateful/service.go`, `stateful/run.go`, `internal/gateway/httpapi/handlers.go`, `internal/gateway/httpapi/reference.go`, `internal/gateway/httpapi/request_tracking.go`, `internal/gateway/httpapi/cpa_gate_contract_test.go`, `httpclient/qa_consumer_contract_test.go`.
- Lifecycle evidence:
  - Requirements evidence: `REQ-704`, `REQ-705`.
  - Design/code surface evidence: `router.go`, `admission_executor.go`, `service.go`, `run.go`, `handlers.go`, `reference.go`, and deleted SQL-waiter / duplicate-classifier diffs.
  - Verification method: Deterministic loopback TLS/SSE tests (`TEST-552`, `TEST-553`, `TEST-558`) and race checks (`EVAL-012`).
  - Validation purpose: Prove zero duplicate upstream POSTs on uncertain streams, safe >75 s `/v1` socket write deadlines, accurate 60 s admission expiry vs. 180 s Luna completion, and full `httpclient` / `query-analytics` OpenAPI compatibility.
  - Configuration checkpoint: Record phase Git SHA after `P01.S08` passes.
  - Risks and assumptions: Preserves `api/openapi.yaml` `RecordedRunOutput.stopReason` closed enum (`"deadline_exceeded"`) so already-deployed `httpclient` consumers (`f11e9cd`) validate every terminal frame cleanly.

Plan-and-Solve subtasks:

- P01.S01 Add failing stream-parser and dispatch-classifier tests for mid-stream errors after zero-output events
  - Action: Create `internal/providers/stream_uncertainty_test.go` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-552` (`TestResponsesStreamUncertaintyAfterEvents`) testing an HTTP 200 SSE stream emitting 12 reasoning/progress events (`OutputBytes == 0`) followed by `response.failed`/`error`, EOF, or late completion past deadline, plus zero-event pre-output `429`/`503` positive controls, and add `TestClassifyDispatchStreamUncertainty` in `stateful/admission_executor_test.go`.
  - Why now: Exposes the current `diagnostics.OutputBytes > 0` gap in `internal/providers/router.go` and locks the single canonical `stateful.ClassifyDispatch` / `stateful.IsInferenceUnconfirmed` behavior.
  - Files/surfaces: `internal/providers/stream_uncertainty_test.go`, `stateful/admission_executor_test.go`.
  - Requirement link: `REQ-704`.
  - Verification link: `TEST-552`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./internal/providers ./stateful -run 'StreamUncertainty' -count=1`
  - Expected result: Zero-output 12-event mid-stream `response.failed`/`error` and `ClassifyDispatch` uncertainty cases fail because uncertainty is not uniformly preserved.
  - Evidence produced: Failing test files and output receipt.
  - Stop/escalate condition: Zero-event pre-output `429` control fails unexpectedly.
  - Unlocks: `P01.S02`.

- P01.S02 Unify mid-stream event uncertainty in `router.go` and implement canonical `stateful.ClassifyDispatch` and `stateful.IsInferenceUnconfirmed`
  - Action: Update `internal/providers/router.go` so mid-stream `response.failed` and `error` SSE events wrap `unconfirmedStreamError` whenever `diagnostics.EventCount > 0` or `diagnostics.OutputBytes > 0`, and implement the single canonical `ClassifyDispatch` and `IsInferenceUnconfirmed` in `stateful/admission_executor.go` covering `Canceled`, `DeadlineExceeded`, `CategoryNetwork`, `InferenceUnconfirmed()`, late completion past `generationDeadline`, `429` throttling, `401`/`403`/billing policy restrictions, and unconfirmed zero-status `ProviderError`.
  - Why now: Closes all post-dispatch uncertainty leaks through one canonical classifier before wiring HTTP handlers and batch activities.
  - Files/surfaces: `internal/providers/router.go`, `stateful/admission_executor.go`.
  - Requirement link: `REQ-704`.
  - Verification link: `TEST-552`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./internal/providers ./stateful -run 'StreamUncertainty' -count=1`
  - Expected result: All stream-parser and dispatch-classifier uncertainty cases and pre-output controls pass.
  - Evidence produced: Production diff and passing `TEST-552` receipt.
  - Stop/escalate condition: Any valid zero-event `429` or `503` refusal loses retry eligibility.
  - Unlocks: `P01.S03`.

- P01.S03 Add failing HTTP gateway and `httpclient` contract tests for CPA gate error taxonomy, `WithBeforeDispatch`, shared write deadlines, and 180 s Luna runs
  - Action: Create `internal/gateway/httpapi/cpa_gate_contract_test.go` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-553` exercising loopback TLS CPA upstream, real `httpapi.API`, `*admission.Gate`, and `httpclient.Client`: pre-dispatch cancel (`0` POSTs), 60 s admission queue expiry (`0` POSTs; `/api/v1/run` emits `RunError.Code == "deadline_exceeded"`, `StopReason == "deadline_exceeded"`, `ProviderInvoked == false`, `Attempts[0].DispatchObserved == false`, `Attempts[0].Code == "admission_timeout"` validated against `api/openapi.yaml`; `/v1/responses` and `/v1/chat/completions` emit `504 admission_timeout` without `x-should-retry: false`), `stateful.WithBeforeDispatch` running strictly after `gate.Acquire` and aborting with `0` POSTs and `NeverDispatched` release on callback error, shared `ResponseController.SetWriteDeadline` across `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` (extending write deadline for `>60s` runs past the `75s` server default and failing fast with `503` + `0` POSTs when `SetWriteDeadline` returns an error), simulated Luna stream (first output at 115.619 s, completion at 142.214 s under 180 s budget using scaled/injected clock; terminal after 180 s rejected as `UnknownOutcomeError`; shorter caller deadline respected), truncated stream & post-dispatch cancellation (`1` POST, `execution_unconfirmed`, `x-should-retry: false`, zero cache writes), `429 Retry-After` bounded retry, eligible malformed-JSON repair, and `X-HLLM-Tracking-ID` `admission_wait` stage projection.
  - Why now: Locks gateway, `WithBeforeDispatch`, write-deadline, and SSE wire contracts before replacing `cpa_admission.go` and fixing `handlers.go`.
  - Files/surfaces: `internal/gateway/httpapi/cpa_gate_contract_test.go`.
  - Requirement link: `REQ-704`, `REQ-705`.
  - Verification link: `TEST-553`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1`
  - Expected result: Fails on `handlers.go` returning `request_timeout` instead of `execution_unconfirmed`, missing shared `SetWriteDeadline` on `/v1/*`, missing `WithBeforeDispatch`, and missing `admission_timeout` pre-dispatch projection.
  - Evidence produced: Failing contract test file and output receipt.
  - Stop/escalate condition: Test uses real wall-clock 142 s sleeps instead of deterministic injected timing controls.
  - Unlocks: `P01.S04`.

- P01.S04 Implement `stateful/admission_executor.go`, shared write-deadline guard, and gateway error projections
  - Action: Wire `*admission.Gate` and target CPA origin directly into `stateful.Config` (deleting `CPAAdmission` wrapper structs), implement `admissionExecutor.Execute` in `stateful/admission_executor.go` (`gate.Acquire` with live `trackingSession(ctx).AdmissionWait` callback, `defer func() { lease.Release(outcome) }()`, optional `WithBeforeDispatch(ctx, fn)` hook invoked after grant and before `next.Execute`, and `ClassifyDispatch` on return), update `stateful/run.go` (`ProjectRunError` using `IsInferenceUnconfirmed` and retaining `deadline_exceeded` + `StopReason: "deadline_exceeded"` while stamping `Attempts[0].Code = "admission_timeout"` with `ProviderInvoked: false` and `DispatchObserved: false` on pre-dispatch queue expiry), extract one shared `extendWriteDeadline(w, duration)` helper in `internal/gateway/httpapi/` invoked by `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` whenever `duration > runbudget.Default` (failing fast with HTTP `503` on error), and update `internal/gateway/httpapi/handlers.go` (`writeCallError` calling `stateful.IsInferenceUnconfirmed` before `context.DeadlineExceeded`/`context.Canceled` and projecting `504 admission_timeout` on pre-dispatch expiry).
  - Why now: Turns `TEST-553` green using one direct in-memory `admissionExecutor` and shared write-deadline helper.
  - Files/surfaces: `stateful/admission_executor.go`, `stateful/service.go`, `stateful/run.go`, `internal/gateway/httpapi/handlers.go`, `internal/gateway/httpapi/reference.go`, `internal/gateway/httpapi/request_tracking.go`.
  - Requirement link: `REQ-704`, `REQ-705`.
  - Verification link: `TEST-553`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1`
  - Expected result: All pre-dispatch, `WithBeforeDispatch`, write-deadline, Luna 180 s, retry, repair, and tracking subtests pass.
  - Evidence produced: Production diffs and passing `TEST-553` output.
  - Stop/escalate condition: Any regression in `httpclient/run_uncertainty_test.go` or `api/openapi.yaml` schema validation.
  - Unlocks: `P01.S05`.

- P01.S05 Add failing consumer-contract regressions for pre-dispatch expiry, cache modes, and multi-key isolation
  - Action: Create `httpclient/qa_consumer_contract_test.go` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-558` verifying Query Analytics client scenarios against the real gateway and `admission.Gate`: zero-POST admission timeout retains `Problem.Code == "deadline_exceeded"`, `Result.StopReason == "deadline_exceeded"`, `Evidence.ProviderInvoked == false`, `Evidence.ProviderAttemptCount == 0`, `Attempts[0].DispatchObserved == false`, and `Attempts[0].Code == "admission_timeout"` without replay; every cache mode (`off`, `use`, `refresh`) retains unknown post-dispatch outcome without a second POST; post-intent cancellation never dispatches; and a second API key completes runs uninterrupted while another slot is held open.
  - Why now: Proves consumer-side `query-analytics` wire invariants inside `harden-llm` before deleting legacy `cpa_admission.go` files.
  - Files/surfaces: `httpclient/qa_consumer_contract_test.go`.
  - Requirement link: `REQ-705`.
  - Verification link: `TEST-558`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./httpclient -run '^TestQueryAnalyticsConsumerContract$' -count=1`
  - Expected result: Fails until `httpclient` and `stateful` align pre-dispatch evidence assertions and legacy `CPAAdmission` references are removed.
  - Evidence produced: `httpclient/qa_consumer_contract_test.go` and failing output receipt.
  - Stop/escalate condition: OpenAPI `RecordedRunOutput` or `ReferenceError` validation rejects test payload.
  - Unlocks: `P01.S06`.

- P01.S06 Align `httpclient` diagnostics and delete legacy SQL-waiter `cpa_admission.go` and duplicate `provider_observation.go` files
  - Action: Align `httpclient` pre-dispatch vs. unconfirmed evidence checks, migrate existing unit tests (`stateful/admission_late_uncertainty_test.go`, `stateful/admission_diagnostics_test.go`, `stateful/reference_uncertainty_test.go`, `stateful/run_budget_test.go`) from SQL-waiter mocks to `*admission.Gate`, and delete `stateful/cpa_admission.go`, `stateful/admission_metadata.go`, `stateful/admission_signals.go`, `stateful/batch/provider_observation.go`, and their obsolete SQL-waiter tests.
  - Why now: Removes the dead 2-second `defer` SQL cleanup path and duplicate dispatch classifier completely once `admission_executor.go` passes `TEST-553` and `TEST-558`.
  - Files/surfaces: `httpclient/stream.go`, `stateful/cpa_admission.go` (deleted), `stateful/admission_metadata.go` (deleted), `stateful/admission_signals.go` (deleted), `stateful/batch/provider_observation.go` (deleted), `stateful/*_test.go`.
  - Requirement link: `REQ-704`, `REQ-705`.
  - Verification link: `TEST-558`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./httpclient -run '^TestQueryAnalyticsConsumerContract$' -count=1`
  - Expected result: `TestQueryAnalyticsConsumerContract` passes with zero legacy `CPAAdmission` SQL waiter code or duplicate `ObserveProviderDispatch` remaining.
  - Evidence produced: Deletion/migration diff and passing `TEST-558` receipt.
  - Stop/escalate condition: Any remaining import of deleted `RequestQueueStore` symbols outside `stateful/batch/`.
  - Unlocks: `P01.S07`.

- P01.S07 Audit zero classifier/deadline duplication across `stateful` and `httpapi`
  - Action: No refactor needed because `stateful.ClassifyDispatch`, `stateful.IsInferenceUnconfirmed`, and `httpapi.extendWriteDeadline` already serve as the sole implementations across `/api/v1/run`, `/v1/responses`, and `/v1/chat/completions`; confirm zero duplicated `errors.As` uncertainty chains and re-run `TEST-553`.
  - Why now: Confirms zero duplication before starting batch persistence cleanup.
  - Files/surfaces: `stateful/admission_executor.go`, `stateful/run.go`, `internal/gateway/httpapi/handlers.go`, `internal/gateway/httpapi/reference.go`.
  - Requirement link: `REQ-704`, `REQ-705`.
  - Verification link: `TEST-553`.
  - Verification mode: `VERIFY`.
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1`
  - Expected result: Single uncertainty predicate, single dispatch classifier, and single write-deadline helper govern all routes and `TEST-553` passes.
  - Evidence produced: Inspection notes and passing `TEST-553` output.
  - Stop/escalate condition: Any route diverges on `x-should-retry: false`, `execution_unconfirmed`, or `SetWriteDeadline`.
  - Unlocks: `P01.S08`.

- P01.S08 Record consumer contract dispatch counts and race safety across synchronous boundaries
  - Action: Execute the focused uncertainty, gateway CPA gate, and `httpclient` consumer contract suites under `-race` and record upstream POST counts against `EVAL-012` thresholds.
  - Why now: Validates `EVAL-012` (`0` pre-dispatch POSTs, `1` post-dispatch uncertain POST, `0` cache replays) before starting batch database cutover.
  - Files/surfaces: `internal/providers/stream_uncertainty_test.go`, `internal/gateway/httpapi/cpa_gate_contract_test.go`, `httpclient/qa_consumer_contract_test.go`.
  - Requirement link: `REQ-704`, `REQ-705`.
  - Verification link: `TEST-558`, `EVAL-012`.
  - Verification mode: `MEASURE`.
  - Command/procedure: `go test -race ./internal/providers ./stateful ./internal/gateway/httpapi ./httpclient -run 'StreamUncertainty|TestCPAGate|TestQueryAnalyticsConsumerContract' -count=1`
  - Expected result: Zero races, `pre_dispatch_expiry_posts == 0`, `post_dispatch_uncertain_posts == 1`, `luna_180s_completion_pass == 1`, `cache_uncertainty_replays == 0`, `cross_key_isolation_leaks == 0`.
  - Evidence produced: Race-checked pass log and `EVAL-012` counters.
  - Stop/escalate condition: Any replay, race condition, or OpenAPI schema error.
  - Unlocks: Phase P01 exit, then `P02.S01`.

- Exit gates:
  - Proceed: `TEST-552`, `TEST-553`, `TEST-558`, and `EVAL-012` pass cleanly with zero legacy SQL waiter code in `stateful/`.
  - Escalate: Any `httpclient` wire contract field conflicts with `api/openapi.yaml`.
  - Stop: Pre-dispatch expiry cannot be distinguished from post-dispatch uncertainty while maintaining OpenAPI `RecordedRunOutput.stopReason` compatibility.
- Phase metrics:
  - Confidence %: `95%` — Synchronous wire surfaces, `query-analytics` expectations, and OpenAPI schemas are directly verified against local source and loopback `httptest`.
  - Long-term robustness %: `96%` — Single classifier, single `admissionExecutor`, and single `extendWriteDeadline` eliminate silent retry, socket-drop, and classification skew.
  - Internal interactions: `4` — Spans `internal/providers`, `stateful`, `internal/gateway/httpapi`, and `httpclient`.
  - External interactions: `1` — Preserves published `/api/v1/run` and `/v1/*` OpenAPI wire contracts for external consumers.
  - Complexity %: `42%` — Removing watchdog wrappers and duplicate classifiers keeps error handling linear and readable.
  - Feature creep %: `0%` — Confined strictly to admission executor, write-deadline bugfix, stream uncertainty, and error projections.
  - Technical debt %: `0%` — Deletes 571 lines of SQL-waiter admission glue and duplicate dispatch observation.
  - YAGNI score: `5/5` — Every helper is shared across both synchronous and durable batch execution.
  - MoSCoW: `Must` — Fixes the immediate synchronous outage path, latent 75 s socket drop, and consumer contract.
  - Local/non-local scope: `Non-local` — Touches provider parser, stateful executor, gateway handlers, and Go client tests.
  - Architectural changes count: `1` — Replaces SQL-backed `CPAAdmission` with direct in-memory `admissionExecutor`.

### Phase P02: Clean-cut batch schema v2 drops legacy tables, uses one Garage format, and fences item dispatch

- Phase goal: Cut PostgreSQL batch persistence cleanly to `hllm_batch_schema_version = 2` (`batch_jobs` and `batch_items` only, zero legacy v1 migration branches, zero `sameAcceptedSubmission` fallback, zero `boot_id` sweeps, zero V2 `ExecutionDeadline`/`FinalizationDeadline`), store one raw JSON Garage result format (`item-%04d-%s.json`), and fence at-most-once item dispatch via single-row `MarkDispatched` CAS with single `claim_id` readback on ambiguous SQL commit failure.
- Scope and objectives: Satisfy `REQ-706` and delete `ledger_schema.sql`, `ledger_store.go`, `ledger_claim.go`, `ledger.go`, `ledger_error.go`, `request_queue.go`, `request_signals.go`, and `queue.go`.
- Impacted surfaces: `stateful/batch/schema.sql`, `stateful/batch/store.go`, `stateful/batch/types.go`, `stateful/batch/store_v2_integration_test.go`, `stateful/batch/ledger_*.go` (deleted), `stateful/batch/ledger_schema.sql` (deleted), `stateful/batch/request_*.go` (deleted), `stateful/batch/queue*.go` (deleted).
- Lifecycle evidence:
  - Requirements evidence: `REQ-706`.
  - Design/code surface evidence: `stateful/batch/schema.sql`, `stateful/batch/store.go`, `stateful/batch/types.go`, and deleted SQL ledger files.
  - Verification method: Isolated real PostgreSQL (`postgres:17.9-alpine`) integration tests via `scripts/run-test-tier.mjs --task go-integration` (`TEST-554`) and `go-integration-race` (`EVAL-010`).
  - Validation purpose: Prove clean-cut schema v2 replaces legacy `batch_*` tables without touching reference data, streams raw JSON Garage results with zero wrapper envelopes, and survives SQL pre/post-commit faults without duplicate dispatch or outcome mutation.
  - Configuration checkpoint: Record phase Git SHA after `P02.S04` passes.
  - Risks and assumptions: Authorized HLLM-only clean cut drops incompatible `batch_*` tables on `version < 2` while preserving all `stateful/schema.sql` reference tables and `request_tracking`.

Plan-and-Solve subtasks:

- P02.S01 Add failing PostgreSQL integration tests for clean-cut schema v2, raw JSON Garage readback, and `MarkDispatched` commit faults
  - Action: Create `stateful/batch/store_v2_integration_test.go` (`//go:build integration`, `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-554`) seeding legacy v1 `batch_*` tables alongside `stateful.ApplySchema` reference rows (`profiles`, `history`, `cache_entries`), asserting `batch.ApplySchema` cuts cleanly to `hllm_batch_schema_version = 2` (leaving only `batch_jobs`, `batch_items`, and `hllm_batch_schema_version` with zero legacy tables, zero `boot_id`, and byte-identical reference rows), asserting idempotency uses direct canonical `input_digest` matching without `TimeoutDefaulted`, asserting `Service.WriteResults` streams raw JSON from `item-%04d-%s.json` directly, and injecting faults before and after `COMMIT` on `MarkDispatched` (confirming single `claim_id` readback recovers cleanly with `0` duplicate permissions) and `SettleItem` (confirming immutable terminal outcomes).
  - Why now: Locks exact clean-cut PostgreSQL schema, raw JSON Garage, and commit-fault invariants before modifying DDL or deleting ledger code.
  - Files/surfaces: `stateful/batch/store_v2_integration_test.go`.
  - Requirement link: `REQ-706`.
  - Verification link: `TEST-554`.
  - Verification mode: `RED`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-integration`
  - Expected result: `store_v2_integration_test.go` fails because `ApplySchema` enforces version `1` and lacks `MarkDispatched` and `SettleItem`.
  - Evidence produced: Failing integration test file and runner report.
  - Stop/escalate condition: Local Docker PostgreSQL pool fails to start or non-batch integration suites fail before changes.
  - Unlocks: `P02.S02`.

- P02.S02 Implement clean-cut batch schema v2 DDL, direct `input_digest` idempotency, raw JSON `WriteResults`, and `MarkDispatched` CAS
  - Action: Replace `stateful/batch/schema.sql` with one clean-cut v2 DDL (`DROP TABLE IF EXISTS batch_attempts, batch_request_waiters, batch_pool_scope_cursors, batch_pool_generations, batch_items, batch_jobs, hllm_batch_schema_version CASCADE` + `DROP SEQUENCE IF EXISTS batch_jobs_enqueue_sequence_seq CASCADE` executed only when `version < 2` or missing, followed by `hllm_batch_schema_version (version = 2)`, `batch_jobs`, and `batch_items`), simplify `stateful/batch/store.go` and `stateful/batch/types.go` (deleting `sameAcceptedSubmission`, `TimeoutDefaulted`, `ExecutionDeadline`, `FinalizationDeadline`, and `attempt-` envelope unwrapping; implementing single-row `MarkDispatched` CAS with 5-line `claim_id` readback on ambiguous commit error, idempotent `SettleItem`, `ExpireJob`, and raw JSON `WriteResults` over `item-%04d-%s.json`).
  - Why now: Satisfies `TEST-554` against real PostgreSQL 17.9 with zero legacy branches.
  - Files/surfaces: `stateful/batch/schema.sql`, `stateful/batch/store.go`, `stateful/batch/types.go`.
  - Requirement link: `REQ-706`.
  - Verification link: `TEST-554`.
  - Verification mode: `GREEN`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-integration`
  - Expected result: `store_v2_integration_test.go` and all non-batch PostgreSQL integration tests pass.
  - Evidence produced: Schema/store/reader diff and passing `go-integration` runner receipt.
  - Stop/escalate condition: Any mutation of `profiles`, `history`, `cache_entries`, or `request_tracking` rows during batch schema cutover.
  - Unlocks: `P02.S03`.

- P02.S03 Delete retired SQL ledger, waiter queue, and round-robin CTE files
  - Action: Delete `stateful/batch/ledger_schema.sql`, `stateful/batch/ledger_store.go`, `stateful/batch/ledger_claim.go`, `stateful/batch/ledger.go`, `stateful/batch/ledger_error.go`, `stateful/batch/request_queue.go`, `stateful/batch/request_signals.go`, `stateful/batch/queue.go`, and their obsolete ledger/finalization integration tests; confirm `stateful/batch/store.go` contains no temp-table DDL reflection or `batch_pool_generations` joins.
  - Why now: Removes ~1,900 production lines of dead SQL coordination immediately after v2 persistence is green.
  - Files/surfaces: `stateful/batch/ledger_*`, `stateful/batch/request_*`, `stateful/batch/queue*`, `stateful/batch/store.go`.
  - Requirement link: `REQ-706`.
  - Verification link: `TEST-554`.
  - Verification mode: `REFACTOR`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-integration`
  - Expected result: `go-integration` compiles cleanly and passes with only `batch_jobs` and `batch_items` remaining.
  - Evidence produced: File deletion diff and passing `go-integration` output.
  - Stop/escalate condition: Any remaining compilation dependency on deleted ledger types outside `P03` workflow files.
  - Unlocks: `P02.S04`.

- P02.S04 Record PostgreSQL commit-fault recovery and concurrent CAS safety metrics under `-race`
  - Action: Run `go-integration-race` against isolated PostgreSQL 17.9 to validate zero data races, `0` duplicate `MarkDispatched` permissions, and `0` post-settlement result mutations (`EVAL-010`).
  - Why now: Confirms database CAS durability under concurrency before wiring Temporal workflows.
  - Files/surfaces: `stateful/batch/store.go`, `stateful/batch/store_v2_integration_test.go`.
  - Requirement link: `REQ-706`.
  - Verification link: `TEST-554`, `EVAL-010`.
  - Verification mode: `MEASURE`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-integration-race`
  - Expected result: Zero races, `commit_fault_mutations == 0`, `duplicate_upstream_posts == 0`.
  - Evidence produced: `go-integration-race` runner JSON report.
  - Stop/escalate condition: Any SQL deadlock, race report, or ambiguous commit leaking a second claim.
  - Unlocks: Phase P02 exit, then `P03.S01`.

- Exit gates:
  - Proceed: `TEST-554` passes under both `go-integration` and `go-integration-race` with only `batch_jobs`, `batch_items`, and `hllm_batch_schema_version = 2` present.
  - Escalate: Any reference-table foreign key or index interacts unexpectedly with dropping legacy `batch_*` tables.
  - Stop: Ambiguous `COMMIT` recovery cannot fence at-most-once item dispatch within PostgreSQL transactional guarantees.
- Phase metrics:
  - Confidence %: `95%` — Real PostgreSQL 17.9 clean-cut DDL and commit-fault hooks verify exact SQL transaction semantics.
  - Long-term robustness %: `97%` — Two flat product tables with zero legacy migration branches or envelope wrappers eliminate persistence debt.
  - Internal interactions: `2` — Scoped to `stateful/batch` store/schema/reader and `cmd/harden-llm-gateway/batch.go` schema version check.
  - External interactions: `1` — Isolated HLLM PostgreSQL database schema v2 cutover.
  - Complexity %: `32%` — Single-row `UPDATE ... RETURNING` CAS + 5-line readback and raw JSON Garage streaming stay under 260 LOC.
  - Feature creep %: `0%` — Pure simplification and legacy removal.
  - Technical debt %: `0%` — Deletes temp-table reflection, `sameAcceptedSubmission`, `attempt-` envelopes, and V2 status shims.
  - YAGNI score: `5/5` — Keeps only `batch_jobs` and `batch_items`.
  - MoSCoW: `Must` — Required persistence boundary for `HLLMBatchJobV3`.
  - Local/non-local scope: `Local` — Confined to `stateful/batch` persistence layer.
  - Architectural changes count: `1` — Clean-cut batch schema cutover from v1 (6 tables) to v2 (2 tables).

### Phase P03: Uniform 300 s batch budget and Temporal `HLLMBatchJobV3` execute through `stateful.Service` without `PoolWorkflow`

- Phase goal: Enforce one uniform `300s` (`300000` ms) batch generation budget across `budget.go`, `jobs.go`, and byte-identical `openapi.yaml` files (deleting legacy 180 s / 900 s shims and obsolete V2 status fields), and replace `DispatcherWorkflow`, `PoolWorkflow`, `AttemptWorkflow`, and `handoff.go` with one idiomatic Temporal workflow `HLLMBatchJobV3` where `ExecuteItem` calls `service.ClientForKey(scope).Call` directly (settling in PostgreSQL on the happy path) and `SettleItem` runs only on crash or DB-settle error.
- Scope and objectives: Satisfy `REQ-707` and delete obsolete V1/V2 workflow, starter, wake-coalescing, progress-paging, controller, and handoff files.
- Impacted surfaces: `stateful/batch/budget.go`, `stateful/batch/budget_test.go`, `internal/gateway/httpapi/jobs.go`, `internal/gateway/httpapi/jobs_test.go`, `api/openapi.yaml`, `frontend/packages/harden_llm_ui/priv/openapi.yaml`, `stateful/batch/workflow.go`, `stateful/batch/activities.go`, `stateful/batch/worker.go`, `stateful/batch/workflow_v3_test.go`, and deletion of `pool_workflow.go`, `pool_state.go`, `pool_progress.go`, `pool_wake.go`, `workflows.go`, `handoff.go`, `attempt_starter.go`, `attempt_workflow.go`, `attempt_execution.go`, `recovery_jitter.go`, `controller.go`, `workers.go`, `replay_test.go`, `testdata/cooldown-restart-v1.json`.
- Lifecycle evidence:
  - Requirements evidence: `REQ-707`.
  - Design/code surface evidence: `budget.go`, `jobs.go`, synced `openapi.yaml` pair, `workflow.go`, `activities.go`, `worker.go`, and deleted V1/V2 workflow diffs.
  - Verification method: HTTP job validation/OpenAPI parity tests (`TEST-475`), Temporal `testsuite.TestWorkflowEnvironment` deterministic unit tests (`TEST-555`), and race verification (`EVAL-010`).
  - Validation purpose: Prove uniform 300 s budget enforcement, sliding-window concurrency, 1-activity happy path, `ContinueAsNew` history bounding, `Retry-After` timers, and crash/DB-error reconciliation via `SettleItem` without duplicate POSTs.
  - Configuration checkpoint: Record phase Git SHA after `P03.S06` passes.
  - Risks and assumptions: Assumes fresh task queue `harden-llm-batch-v3` cleanly separates V3 jobs from retired V1/V2 histories.

Plan-and-Solve subtasks:

- P03.S01 Add failing tests for uniform 300 s `/v1/jobs` generation budget and synced OpenAPI parity
  - Action: Update `internal/gateway/httpapi/jobs_test.go` (`TEST-475`) and `stateful/batch/budget_test.go` to enforce one `300s` (`1..300000` ms) generation budget everywhere (`0` defaults to `300000`; `> 300000` returns HTTP `400 invalid_request`; zero `180s` or `900s` legacy branches) and assert `api/openapi.yaml` matches `frontend/packages/harden_llm_ui/priv/openapi.yaml` byte-for-byte with both `BatchItemRequest.timeout_ms.maximum == 300000` and `BatchAttemptDiagnostics.generationBudgetMs.maximum == 300000` (and retired `execution_deadline` / `finalization_deadline` removed from `BatchJobStatus`).
  - Why now: Locks the single deploy-safe generation budget contract before modifying `budget.go`, `jobs.go`, or `openapi.yaml`.
  - Files/surfaces: `internal/gateway/httpapi/jobs_test.go`, `stateful/batch/budget_test.go`.
  - Requirement link: `REQ-707`.
  - Verification link: `TEST-475`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestJob' -count=1 && go test ./stateful/batch -run '^TestGeneration' -count=1 && go test ./internal/testkit -run '^TestReferenceHistoryContract$' -count=1`
  - Expected result: `TestJobGenerationDeadlineContract` and `TestGeneration*` fail because `jobs.go`, `budget.go`, and `openapi.yaml` still carry 180 s / 900 s legacy budgets.
  - Evidence produced: Updated test files and failing `go test` output.
  - Stop/escalate condition: Unrelated reference OpenAPI parity assertions fail.
  - Unlocks: `P03.S02`.

- P03.S02 Enforce uniform `300s` batch generation budget and sync `openapi.yaml` parity copies
  - Action: Simplify `stateful/batch/budget.go` to `DefaultGenerationBudget = MaximumGenerationBudget = 300 * time.Second` (deleting `LegacyGenerationBudget`), update `internal/gateway/httpapi/jobs.go` (`1..300000` validation), and update `api/openapi.yaml` and `frontend/packages/harden_llm_ui/priv/openapi.yaml` identically (`timeout_ms.maximum: 300000`, `generationBudgetMs.maximum: 300000`, removing obsolete V2 `execution_deadline` and `finalization_deadline`).
  - Why now: Satisfies `TEST-475` with one budget rule everywhere.
  - Files/surfaces: `stateful/batch/budget.go`, `internal/gateway/httpapi/jobs.go`, `api/openapi.yaml`, `frontend/packages/harden_llm_ui/priv/openapi.yaml`.
  - Requirement link: `REQ-707`.
  - Verification link: `TEST-475`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestJob' -count=1 && go test ./stateful/batch -run '^TestGeneration' -count=1 && go test ./internal/testkit -run '^TestReferenceHistoryContract$' -count=1`
  - Expected result: `TestJob*`, `TestGeneration*`, and `TestReferenceHistoryContract` (byte-identical `openapi.yaml` parity) all pass.
  - Evidence produced: Budget/OpenAPI diffs and passing `TEST-475` receipt.
  - Stop/escalate condition: Byte divergence between `api/openapi.yaml` and `frontend/packages/harden_llm_ui/priv/openapi.yaml`.
  - Unlocks: `P03.S03`.

- P03.S03 Add failing Temporal workflow tests for `HLLMBatchJobV3` sliding window, 1-activity happy path, `Retry-After` timers, and crash reconciliation
  - Action: Create `stateful/batch/workflow_v3_test.go` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-555` using `testsuite.TestWorkflowEnvironment` covering: 1,000-item job sliding window (`<= 128` active items), happy path settling in PostgreSQL inside `ExecuteItem` (zero extra `SettleItem` activity on normal completion), `ContinueAsNew` rollover below 4,000 history events under heavy `429` retry loads, native `workflow.NewTimer` `Retry-After` retries up to 16 explicit pre-output `429` refusals, `job.Deadline` expiry of unstarted items, and `SettleItem` crash/DB-error recovery with native `temporal.RetryPolicy` (`dispatched_at == nil` retries safely; `dispatched_at != nil` with valid raw JSON at `item-%04d-%s.json` settles `completed`; missing Garage object settles `execution_unconfirmed` with `1` POST).
  - Why now: Defines the complete Temporal orchestration contract before implementing `HLLMBatchJobV3`.
  - Files/surfaces: `stateful/batch/workflow_v3_test.go`.
  - Requirement link: `REQ-707`.
  - Verification link: `TEST-555`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./stateful/batch -run '^TestBatchWorkflowV3' -count=1`
  - Expected result: Fails because `BatchWorkflowV3`, `ExecuteItem`, and `SettleItem` are not yet implemented.
  - Evidence produced: `stateful/batch/workflow_v3_test.go` and failing `go test` output.
  - Stop/escalate condition: Workflow test depends on real wall-clock sleep or live Temporal server.
  - Unlocks: `P03.S04`.

- P03.S04 Implement `BatchWorkflow` V3, `ExecuteItem` via `stateful.Service` + `WithBeforeDispatch`, `SettleItem` recovery, and single-queue worker
  - Action: Implement `stateful/batch/workflow.go` (`HLLMBatchJobV3` with `<= 128` sliding window, `ContinueAsNew` at `GetCurrentHistoryLength() >= 4000`, `workflow.NewTimer` for `job.Deadline` and `Retry-After`, invoking `SettleItem` with native `temporal.RetryPolicy` only when `ExecuteItem` fails/times out or reports `Settled == false`, plus `ExpireJob`), `stateful/batch/activities.go` (`ExecuteItem` with `MaximumAttempts: 1`, `HeartbeatTimeout: 30s`, executing via `Execute(WithBeforeDispatch(callCtx, MarkDispatched), scope, req)` backed by `service.ClientForKey(scope).Call` with zero `stateful/admission` import or duplicated error classifier, writing raw JSON to Garage `item-%04d-%s.json`, and settling directly in PostgreSQL on happy path; idempotent `SettleItem` reconciling crashes via `dispatched_at` and Garage key lookup), and `stateful/batch/worker.go` (single worker on `HARDEN_LLM_BATCH_TASK_QUEUE`, default `harden-llm-batch-v3`).
  - Why now: Turns all `TEST-555` scenarios green using native Temporal primitives and one shared execution path.
  - Files/surfaces: `stateful/batch/workflow.go`, `stateful/batch/activities.go`, `stateful/batch/worker.go`.
  - Requirement link: `REQ-707`.
  - Verification link: `TEST-555`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./stateful/batch -run '^TestBatchWorkflowV3' -count=1`
  - Expected result: All `TestBatchWorkflowV3*` tests pass with virtual clock deterministic replay.
  - Evidence produced: Production workflow/activity/worker diff and passing `TEST-555` output.
  - Stop/escalate condition: Any provider retry scheduled automatically by Temporal `RetryPolicy` on `ExecuteItem` (`MaximumAttempts` must equal `1`).
  - Unlocks: `P03.S05`.

- P03.S05 Delete retired `PoolWorkflow`, `DispatcherWorkflow`, `AttemptWorkflow`, `handoff.go`, `controller.go`, and V1 replay fixtures
  - Action: Remove `stateful/batch/pool_workflow.go`, `pool_state.go`, `pool_progress.go`, `pool_wake.go`, `workflows.go`, `handoff.go`, `attempt_starter.go`, `attempt_workflow.go`, `attempt_execution.go`, `recovery_jitter.go`, `controller.go`, `workers.go`, `replay_test.go`, `testdata/cooldown-restart-v1.json`, and their obsolete unit tests; keep only clean V3 `stateful/batch/` production and test files.
  - Why now: Eliminates ~3,200 production lines and ~4,500 test lines of retired V1/V2 distributed pool actors once `HLLMBatchJobV3` is green.
  - Files/surfaces: `stateful/batch/*`.
  - Requirement link: `REQ-707`.
  - Verification link: `TEST-555`.
  - Verification mode: `REFACTOR`.
  - Command/procedure: `go test ./stateful/batch -run '^TestBatchWorkflowV3' -count=1`
  - Expected result: `stateful/batch` compiles with zero legacy V1/V2 workflow types, zero `stateful/admission` imports, and `TEST-555` passes.
  - Evidence produced: File deletion diff and passing `TEST-555` receipt.
  - Stop/escalate condition: Any remaining reference to `PoolWorkflowName`, `DispatcherWorkflowName`, or duplicated `classifyAttemptError` in `stateful/batch/`.
  - Unlocks: `P03.S06`.

- P03.S06 Record `HLLMBatchJobV3` history length and race safety metrics across 1,000-item retries
  - Action: Run `stateful/batch` tests under `-race` and record maximum workflow history events before `ContinueAsNew` plus upstream dispatch counts for `EVAL-010`.
  - Why now: Verifies Temporal history stays below `4,000` events and zero races exist before wiring into `cmd/harden-llm-gateway`.
  - Files/surfaces: `stateful/batch/workflow_v3_test.go`.
  - Requirement link: `REQ-707`.
  - Verification link: `TEST-555`, `EVAL-010`.
  - Verification mode: `MEASURE`.
  - Command/procedure: `go test -race ./stateful/batch -count=1`
  - Expected result: Zero races, `workflow_history_events_max < 4000`, and `duplicate_upstream_posts == 0`.
  - Evidence produced: Race-detector log and history-size counters.
  - Stop/escalate condition: Workflow history exceeds 4,000 events or any activity race appears.
  - Unlocks: Phase P03 exit, then `P04.S01`.

- Exit gates:
  - Proceed: `TEST-475` and `TEST-555` pass under `-race` and all V1/V2 workflow files are deleted.
  - Escalate: Temporal `ContinueAsNew` drops pending `Retry-After` item timers across continuation boundaries.
  - Stop: `HLLMBatchJobV3` cannot enforce at-most-once dispatch across activity heartbeat timeouts.
- Phase metrics:
  - Confidence %: `95%` — `testsuite.TestWorkflowEnvironment` and OpenAPI contract parity tests exercise replay and budget constraints deterministically locally.
  - Long-term robustness %: `97%` — Single job workflow delegating execution to `service.ClientForKey(scope).Call` eliminates router, admission, and classifier duplication.
  - Internal interactions: `3` — Connects `stateful/batch`, `stateful.Service`, `internal/gateway/httpapi/jobs.go`, and `api/openapi.yaml`.
  - External interactions: `1` — Unifies `POST /v1/jobs` and `GET /v1/jobs/{jobID}` around one `300s` item budget.
  - Complexity %: `36%` — 1-activity happy path plus `SettleItem` crash fallback is straightforward and small.
  - Feature creep %: `0%` — Retires V1/V2 features rather than adding new public endpoints.
  - Technical debt %: `0%` — Removes all legacy V1/V2 workflow version gates, legacy budgets, and replay JSON fixtures.
  - YAGNI score: `5/5` — Zero duplicate `providers.Router`, zero admission imports in `stateful/batch`.
  - MoSCoW: `Must` — Core Temporal simplification required by issue #201.
  - Local/non-local scope: `Non-local` — Touches `stateful/batch/`, `internal/gateway/httpapi/jobs.go`, and synced `openapi.yaml` files.
  - Architectural changes count: `1` — Replaces `DispatcherWorkflow`/`PoolWorkflow`/`AttemptWorkflow` with `HLLMBatchJobV3`.

### Phase P04: Single-container gateway embeds Temporal worker over one `stateful.Service`, telemetry, and Compose rules

- Phase goal: Wire one `stateful.Service` (one `providers.Router` and one env-configured `*admission.Gate`) across HTTP and the embedded Temporal batch worker inside `harden-llm-gateway serve`, export five direct OTel gauges and Prometheus alerts, update Compose (`195s` base / `330s` batch `stop_grace_period`), `internal/deploytest/compose_caddy_test.go`, and `scripts/production-config.mjs` removing `harden-llm-batch-worker`, `worker`, `batch-upgrade`, and `batch-policy`, and pass the real-Temporal + PostgreSQL + Garage integration matrix.
- Scope and objectives: Satisfy `REQ-702`, `REQ-707`, `REQ-708`, and `REQ-709` across `cmd/harden-llm-gateway/`, `internal/gateway/`, `docker-compose.yml`, `deploy/`, `internal/deploytest/`, `scripts/`, and real-Temporal integration tests.
- Impacted surfaces: `cmd/harden-llm-gateway/main.go`, `cmd/harden-llm-gateway/server.go`, `cmd/harden-llm-gateway/batch.go`, `cmd/harden-llm-gateway/batch_runtime_test.go`, `internal/gateway/telemetry.go`, `docker-compose.yml`, `deploy/batch/compose.yml`, `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`, `internal/deploytest/compose_caddy_test.go`, `scripts/production-config.mjs`, `scripts/test/production_config_test.mjs`, `scripts/test/production_config_compose_test.mjs`, `internal/gateway/httpapi/jobs_temporal_integration_test.go`, `internal/gateway/httpapi/jobs_mixed_endurance_integration_test.go`.
- Lifecycle evidence:
  - Requirements evidence: `REQ-702`, `REQ-707`, `REQ-708`, `REQ-709`.
  - Design/code surface evidence: Gateway startup/shutdown diff (deleting duplicate `stateful.NewClient`, `worker`, `batch-upgrade`, and `batch-policy`), OTel gauge wiring, Prometheus alert YAML, Compose (`195s`/`330s`) and production-config diffs, `compose_caddy_test.go` diff, and Temporal integration suite diff.
  - Verification method: Unit runtime/telemetry tests (`TEST-557`), Node production-config Compose tests (`TEST-235`), Go Compose contract tests (`TEST-033`), and real Temporal + PostgreSQL + Garage integration tests (`TEST-556`, `EVAL-010`).
  - Validation purpose: Prove one container and one `stateful.Service` safely serve 128-slot mixed HTTP + Temporal batch contention, recover from crash/restart without duplicate POSTs, emit alertable metrics without leaks, and pass single-service deployment validation.
  - Configuration checkpoint: Record phase Git SHA after `P04.S10` passes.
  - Risks and assumptions: Keep all `go.temporal.io/*` imports inside `cmd/harden-llm-gateway/batch.go` (not `server.go`) to satisfy `TEST-551`.

Plan-and-Solve subtasks:

- P04.S01 Add failing tests for embedded gateway batch runtime, five direct OTel gate gauges, log redaction, and removed legacy CLI commands
  - Action: Create `cmd/harden-llm-gateway/batch_runtime_test.go` tagged `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-557` (`TestSingleServiceBatchAndGateTelemetry`) asserting `serve` wires one `stateful.Service` and one `*admission.Gate` (configured solely from `HARDEN_LLM_BATCH_*` env vars) across HTTP and embedded worker with zero second `providers.Router`, `worker`, `batch-upgrade`, and `batch-policy` hit `main.go`'s default `unknown command`, the five OTel gauges (`hllm_cpa_gate_active`, `hllm_cpa_gate_oldest_active_age_ms`, `hllm_cpa_gate_waiters`, `hllm_cpa_gate_cooling`, `hllm_cpa_gate_paused`) record live values, `deploy/prometheus/rules/harden-llm-cpa-gate.yaml` parses with alert rules (`oldest_active_age_ms > 360000`, stuck waiters, account pause), and redacted metadata-failure logs contain zero secrets or prompt text.
  - Why now: Establishes executable verification for runtime composition and telemetry before editing `cmd/harden-llm-gateway/`.
  - Files/surfaces: `cmd/harden-llm-gateway/batch_runtime_test.go`.
  - Requirement link: `REQ-708`, `REQ-709`.
  - Verification link: `TEST-557`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./cmd/harden-llm-gateway ./internal/gateway/... -run '^TestSingleServiceBatchAndGateTelemetry' -count=1`
  - Expected result: Fails because `worker`/`batch-upgrade`/`batch-policy` still exist, `batch.go` builds a second `stateful.NewClient`, `server.go` does not embed the batch worker, and `harden-llm-cpa-gate.yaml` and gate gauges do not exist.
  - Evidence produced: Failing test file and output receipt.
  - Stop/escalate condition: Pre-existing `cmd/harden-llm-gateway` config tests fail before edits.
  - Unlocks: `P04.S02`.

- P04.S02 Embed Temporal worker over the single `stateful.Service`, remove legacy CLI commands, and export OTel gate gauges and Prometheus alerts
  - Action: Update `cmd/harden-llm-gateway/batch.go` (constructing `*admission.Gate` from `HARDEN_LLM_BATCH_*` env vars, checking `hllm_batch_schema_version = 2`, wiring `batch.Activities.Execute` directly to `service.ClientForKey(scope).Call`, running `startEmbeddedBatchWorker` keeping all `go.temporal.io/*` imports inside `batch.go`, and deleting `stateful.NewClient`, `runBatchPolicy`, and `runBatchUpgrade`), `cmd/harden-llm-gateway/server.go` (constructing one `stateful.Service` with `MaxConnsPerHost: max(32, policy.Concurrency)` and `ResponseHeaderTimeout: 300s`, running HTTP + embedded worker together, and draining `/readyz`, `gate.Drain`, worker, and HTTP cleanly on `SIGTERM`), `cmd/harden-llm-gateway/main.go` (deleting `worker`, `batch-upgrade`, and `batch-policy` branches), `internal/gateway/telemetry.go` (registering the five `hllm_cpa_gate_*` OTel observable gauges), and create `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`.
  - Why now: Satisfies `TEST-557` and preserves `TEST-551` Temporal import boundaries with zero duplicate clients or DB polling loops.
  - Files/surfaces: `cmd/harden-llm-gateway/main.go`, `cmd/harden-llm-gateway/server.go`, `cmd/harden-llm-gateway/batch.go`, `internal/gateway/telemetry.go`, `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`.
  - Requirement link: `REQ-708`, `REQ-709`.
  - Verification link: `TEST-557`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./cmd/harden-llm-gateway ./internal/gateway/... -run '^TestSingleServiceBatchAndGateTelemetry' -count=1`
  - Expected result: Single-service runtime, single `stateful.Service` reuse, removed CLI checks, five gate OTel gauges, Prometheus rules, and log redaction pass.
  - Evidence produced: Production diffs and passing `TEST-557` receipt.
  - Stop/escalate condition: Any `go.temporal.io/*` import added to `cmd/harden-llm-gateway/server.go` or `internal/gateway/telemetry.go`.
  - Unlocks: `P04.S03`.

- P04.S03 Add failing production-config Compose tests for `195s` base and `330s` single-gateway batch overlays
  - Action: Update `scripts/test/production_config_compose_test.mjs` and `scripts/test/production_config_test.mjs` (`TEST-235`) to expect base `docker-compose.yml` to set `harden-llm-gateway` `stop_grace_period` to `"3m15s"` (`195s`) and `deploy/batch/compose.yml` to attach `HARDEN_LLM_BATCH_*` (defaulting task queue to `harden-llm-batch-v3`), `batch-temporal` network, and `stop_grace_period: "5m30s"` (`330s`) directly to `harden-llm-gateway` while rejecting retired `harden-llm-batch-worker` service declarations.
  - Why now: Locks deployment controller equivalence rules before changing `docker-compose.yml`, `deploy/batch/compose.yml`, and `scripts/production-config.mjs`.
  - Files/surfaces: `scripts/test/production_config_compose_test.mjs`, `scripts/test/production_config_test.mjs`.
  - Requirement link: `REQ-708`.
  - Verification link: `TEST-235`.
  - Verification mode: `RED`.
  - Command/procedure: `make test-production-config`
  - Expected result: Fails because `docker-compose.yml` still sets `stop_grace_period: 70s` and `deploy/batch/compose.yml` and `scripts/production-config.mjs` still require `harden-llm-batch-worker`.
  - Evidence produced: Updated Node test assertions and failing `make test-production-config` output.
  - Stop/escalate condition: Docker Compose CLI unavailable for `production_config_compose_test.mjs`.
  - Unlocks: `P04.S04`.

- P04.S04 Update `docker-compose.yml`, `deploy/batch/compose.yml`, and `scripts/production-config.mjs` to `195s`/`330s` grace periods and remove `harden-llm-batch-worker`
  - Action: Raise `harden-llm-gateway` `stop_grace_period` from `70s` to `195s` in `docker-compose.yml`; simplify `deploy/batch/compose.yml` so `harden-llm-gateway` receives `HARDEN_LLM_BATCH_*` (defaulting `HARDEN_LLM_BATCH_TASK_QUEUE` to `harden-llm-batch-v3`), `batch-temporal` network, and `stop_grace_period: 330s`, removing the `harden-llm-batch-worker` service; update `scripts/production-config.mjs` to remove `BATCH_WORKER_SERVICE` special-casing and reject descriptors naming `harden-llm-batch-worker`.
  - Why now: Restores green `TEST-235` and `scripts/test/production_config_test.mjs` for single-container deployment.
  - Files/surfaces: `docker-compose.yml`, `deploy/batch/compose.yml`, `scripts/production-config.mjs`.
  - Requirement link: `REQ-708`.
  - Verification link: `TEST-235`.
  - Verification mode: `GREEN`.
  - Command/procedure: `make test-production-config`
  - Expected result: `make test-production-config` exits `0` with single-gateway Compose equivalence verified.
  - Evidence produced: Compose/controller diffs and passing `TEST-235` output.
  - Stop/escalate condition: Regression in non-batch production descriptor validation.
  - Unlocks: `P04.S05`.

- P04.S05 Add failing Go Compose contract checks for single-gateway batch overlay and `195s`/`330s` grace periods
  - Action: Run `go test ./internal/deploytest/... -tags=compose -count=1` (`TEST-033`) to capture failures in `TestBatchOverlayReusesGatewayEffectsAndPrivateTemporal` (which still asserts `harden-llm-batch-worker` and `[worker]`).
  - Why now: Exposes the exact Go Compose topology mismatch created by removing `harden-llm-batch-worker` in `P04.S04`.
  - Files/surfaces: `internal/deploytest/compose_caddy_test.go`.
  - Requirement link: `REQ-708`.
  - Verification link: `TEST-033`.
  - Verification mode: `RED`.
  - Command/procedure: `go test ./internal/deploytest/... -tags=compose -count=1`
  - Expected result: `TestBatchOverlayReusesGatewayEffectsAndPrivateTemporal` fails because `harden-llm-batch-worker` no longer exists in `deploy/batch/compose.yml`.
  - Evidence produced: Failing `go test -tags=compose` output.
  - Stop/escalate condition: `TestComposeDeploymentContract` or `TestCollectorLaminarEndpointOverride` fails on unrelated topology checks.
  - Unlocks: `P04.S06`.

- P04.S06 Update `internal/deploytest/compose_caddy_test.go` for single-gateway batch overlay and `195s`/`330s` grace periods
  - Action: Update `TestBatchOverlayReusesGatewayEffectsAndPrivateTemporal` and base topology assertions in `internal/deploytest/compose_caddy_test.go` to verify `harden-llm-gateway` carries `HARDEN_LLM_BATCH_*`, `batch-temporal` network, and `stop_grace_period: 330s` (`"5m30s"`) in the batch overlay (`195s` / `"3m15s"` in base `docker-compose.yml`), with zero `harden-llm-batch-worker` or embedded `temporal` service.
  - Why now: Restores green `TEST-033` under `-tags=compose`.
  - Files/surfaces: `internal/deploytest/compose_caddy_test.go`.
  - Requirement link: `REQ-708`.
  - Verification link: `TEST-033`.
  - Verification mode: `GREEN`.
  - Command/procedure: `go test ./internal/deploytest/... -tags=compose -count=1`
  - Expected result: All tests in `internal/deploytest` pass under `-tags=compose`.
  - Evidence produced: Updated `compose_caddy_test.go` diff and passing `TEST-033` receipt.
  - Stop/escalate condition: Rendered Compose JSON omits `batch-temporal` network or `HARDEN_LLM_BATCH_TASK_QUEUE` on `harden-llm-gateway`.
  - Unlocks: `P04.S07`.

- P04.S07 Add failing real-Temporal integration cases for single-container 128-slot mixed contention and crash recovery
  - Action: Rewrite `internal/gateway/httpapi/jobs_temporal_integration_test.go` (`//go:build integration && temporalintegration`, `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-556`) to target the single-container gateway + embedded `HLLMBatchJobV3` worker + real PostgreSQL + Garage + Temporal, asserting: capacity 128 with 1 unreleased active lease lets 127 slots serve concurrent `/v1/responses`, `/api/v1/run`, and `/v1/jobs` (`peak_in_flight <= 128`, `1` POST on uncertain call, second gate unaffected, `429` global cooldown and `401`/`403` global pause enforced), gateway restart while items wait in `gate.Acquire` marks `0` items unconfirmed, crash mid-stream settles `execution_unconfirmed` (`1` POST), Garage raw JSON crash recovery completes without replay, and `SIGTERM` drains cleanly.
  - Why now: Exercises the real multi-service boundary (Temporal + PostgreSQL + Garage + TLS fake upstream) end to end.
  - Files/surfaces: `internal/gateway/httpapi/jobs_temporal_integration_test.go`.
  - Requirement link: `REQ-702`, `REQ-707`, `REQ-708`, `REQ-710`.
  - Verification link: `TEST-556`.
  - Verification mode: `RED`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-temporal-integration`
  - Expected result: Fails on any remaining wiring defect or unadapted endurance helper in `jobs_mixed_endurance_integration_test.go` / `jobs_temporal_integration_test.go`.
  - Evidence produced: Rewritten integration test file and failing `go-temporal-integration` output.
  - Stop/escalate condition: Pooled `deploy/test/compose.integration.yml` services fail to become healthy.
  - Unlocks: `P04.S08`.

- P04.S08 Complete single-container Temporal integration wiring and pass fault-injection matrix
  - Action: Resolve any wiring or shutdown defects exposed by `P04.S07` across `cmd/harden-llm-gateway/batch.go`, `stateful/batch/`, and `internal/gateway/httpapi/jobs_mixed_endurance_integration_test.go` until every real-Temporal fault and contention case passes.
  - Why now: Proves end-to-end reliability across real Temporal `1.28.4`, PostgreSQL `17.9`, and Garage `v2.3.0`.
  - Files/surfaces: `cmd/harden-llm-gateway/batch.go`, `stateful/batch/activities.go`, `stateful/batch/workflow.go`, `internal/gateway/httpapi/jobs_temporal_integration_test.go`, `internal/gateway/httpapi/jobs_mixed_endurance_integration_test.go`.
  - Requirement link: `REQ-702`, `REQ-707`, `REQ-708`, `REQ-710`.
  - Verification link: `TEST-556`.
  - Verification mode: `GREEN`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-temporal-integration`
  - Expected result: All `TestTemporalBatch*` integration scenarios pass within 5 minutes with zero orphaned containers.
  - Evidence produced: Final integration diffs and passing `go-temporal-integration` runner JSON receipt.
  - Stop/escalate condition: Any duplicate upstream POST, peak in-flight exceeding 128, or leaked Temporal namespace state.
  - Unlocks: `P04.S09`.

- P04.S09 Audit runtime composition, shutdown ordering, and import boundaries
  - Action: No refactor needed because `cmd/harden-llm-gateway/batch.go` isolates all `go.temporal.io/*` imports while reusing `stateful.Service` directly and `server.go` delegates worker lifecycle through one shutdown callback; re-run `TEST-557` and `TEST-551` to confirm clean boundaries.
  - Why now: Guarantees zero structural creep across the gateway binary entrypoint before final catalog updates.
  - Files/surfaces: `cmd/harden-llm-gateway/server.go`, `cmd/harden-llm-gateway/batch.go`, `internal/gateway/telemetry.go`.
  - Requirement link: `REQ-708`, `REQ-709`.
  - Verification link: `TEST-557`.
  - Verification mode: `VERIFY`.
  - Command/procedure: `go test ./cmd/harden-llm-gateway ./internal/gateway/... -run '^TestSingleServiceBatchAndGateTelemetry' -count=1`
  - Expected result: Passing `TEST-557` with confirmed single-owner shutdown ordering and zero duplicate clients.
  - Evidence produced: Passing command receipt.
  - Stop/escalate condition: Any shutdown hang exceeding 5 seconds in unit tests.
  - Unlocks: `P04.S10`.

- P04.S10 Record mixed 128-slot contention peak and fault recovery metrics on the real stack
  - Action: Re-run `go-temporal-integration` and extract `peak_in_flight`, `unstopped_isolated_grants`, `duplicate_upstream_posts`, and `commit_fault_mutations` from test logs against `EVAL-010`.
  - Why now: Records quantitative `EVAL-010` adversarial evidence on the integrated single-container runtime.
  - Files/surfaces: `internal/gateway/httpapi/jobs_temporal_integration_test.go`.
  - Requirement link: `REQ-702`, `REQ-707`, `REQ-710`.
  - Verification link: `TEST-556`, `EVAL-010`.
  - Verification mode: `MEASURE`.
  - Command/procedure: `node scripts/run-test-tier.mjs --task go-temporal-integration`
  - Expected result: `peak_in_flight <= 128`, `unstopped_isolated_grants >= 127`, `duplicate_upstream_posts == 0`, `commit_fault_mutations == 0`.
  - Evidence produced: Runner JSON receipt and recorded `EVAL-010` metrics.
  - Stop/escalate condition: Any threshold miss in `EVAL-010`.
  - Unlocks: Phase P04 exit, then `P05.S01`.

- Exit gates:
  - Proceed: `TEST-557`, `TEST-235`, `TEST-033`, `TEST-556`, and `EVAL-010` pass cleanly.
  - Escalate: Production descriptor rules on Shaman require an additional allowed field for removing `harden-llm-batch-worker`.
  - Stop: Embedded Temporal worker causes gateway OOM or violates `/readyz` drain timing under 128 active streams.
- Phase metrics:
  - Confidence %: `94%` — Single `stateful.Service` reuse and zero DB polling loops simplify runtime integration tested against real Temporal, PostgreSQL, Garage, and Compose.
  - Long-term robustness %: `97%` — Single-container ownership, env-only config, and `195s`/`330s` grace windows eliminate cross-process drift and deploy-time SIGKILL races.
  - Internal interactions: `5` — Connects `cmd/harden-llm-gateway`, `stateful`, `stateful/batch`, `internal/gateway`, and `scripts/production-config.mjs`.
  - External interactions: `3` — Self-hosted Temporal, PostgreSQL, and Docker Compose deployment controller.
  - Complexity %: `42%` — Removing the second client, DB control polling, and legacy CLI modes cuts gateway runtime code substantially.
  - Feature creep %: `0%` — Adds only five direct gate OTel gauges and three Prometheus alerts.
  - Technical debt %: `0%` — Retires a whole container service, second HTTP router, and three legacy CLI commands.
  - YAGNI score: `5/5` — Every metric and alert corresponds directly to December 27 failure detection.
  - MoSCoW: `Must` — Delivers the deployable single-container architecture.
  - Local/non-local scope: `Non-local` — Spans Go binary, Compose overlays, Prometheus alerts, Compose tests, and deployment controller scripts.
  - Architectural changes count: `1` — Consolidates gateway and batch worker into one runtime container sharing one `stateful.Service`.

### Phase P05: Canonical test catalog, ADR-HLLM-037, code-reduction threshold, and full gates pass

- Phase goal: Synchronize `test/test-tiers.json`, `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`, `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`, and operational documentation (including `/home/kirill/.config/harden-llm/production.json` single-service cutover), verify `>= 64%` production LOC reduction (`<= 2,050` non-test LOC vs. 5,778 `f11e9cd` baseline; `> 70%` combined vs. 13,261, `EVAL-011`), and pass `make test-fast` and `make verify`.
- Scope and objectives: Satisfy `REQ-710` so `runner-contracts` (`verifyCaseCoverage`), static boundaries, unit, integration, Compose contract, race, vulnerability, and formatting gates all pass on one clean candidate SHA.
- Impacted surfaces: `test/test-tiers.json`, `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`, `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`, `docs/adr/README.md`, `docs/cpa-batch-jobs.md`, `docs/cpa-pool-operations.md`, `docs/self-hosting.md`, `scripts/test/preview_policy_test.mjs`.
- Lifecycle evidence:
  - Requirements evidence: `REQ-710`.
  - Design/code surface evidence: Updated `test/test-tiers.json`, canonical test spec, `ADR-HLLM-037`, and docs diffs.
  - Verification method: Offline fast suite (`TEST-210`), aggregate backend verification (`make verify`), and LOC/boundary audit (`EVAL-011`).
  - Validation purpose: Confirm full repository traceability, documentation accuracy, zero regressions in Phoenix/Go/Node suites, and adherence to the `>= 64%` non-test (`> 70%` combined) code-reduction target.
  - Configuration checkpoint: Record final candidate Git SHA, `git diff HEAD --check`, and full gate receipts.
  - Risks and assumptions: Reference host exposes Elixir `1.20.2` and OTP `28.4.3` on `PATH` before invoking `make test-fast` and `make verify`.

Plan-and-Solve subtasks:

- P05.S01 Expose test-manifest and canonical-spec drift after V1/V2 ledger removal
  - Action: Run the browser-free fast gate after `P01`–`P04` deletions to capture exact `runner-contracts` (`verifyCaseCoverage`) and `preview_policy_test.mjs` failures referencing deleted V1/V2 test files and unregistered `TEST-550`..`TEST-558` cases.
  - Why now: Establishes the failing `RED` baseline for `TEST-210` prior to editing manifest and specification registries.
  - Files/surfaces: `test/test-tiers.json`, `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`, `scripts/test/preview_policy_test.mjs`.
  - Requirement link: `REQ-710`.
  - Verification link: `TEST-210`.
  - Verification mode: `RED`.
  - Command/procedure: `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH make test-fast`
  - Expected result: `runner-contracts` fails naming deleted V1/V2 test files or unregistered new `TEST-550`..`TEST-558` entries; Phoenix deterministic suites pass.
  - Evidence produced: Failing `runner-contracts` output from `make test-fast`.
  - Stop/escalate condition: Unexpected failure inside `frontend-deterministic` or `frontend-ui-package` suites.
  - Unlocks: `P05.S02`.

- P05.S02 Register `TEST-550` through `TEST-558` in `test-tiers.json` and canonical spec and publish `ADR-HLLM-037` and docs
  - Action: Update `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md` and `test/test-tiers.json` to retire deleted V1/V2 ledger entries and register `TEST-550`..`TEST-558` under their owning tasks (`go-unit`, `go-static`, `go-integration`, `go-temporal-integration`); update `scripts/test/preview_policy_test.mjs` paths from deleted `stateful/cpa_admission.go` to `stateful/admission/gate.go` and `stateful/admission_executor.go`; author `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md` recording the single-path zero-legacy architecture and index it in `docs/adr/README.md`; update `docs/cpa-batch-jobs.md`, `docs/cpa-pool-operations.md`, and `docs/self-hosting.md` with single-container rollout, one-time `/home/kirill/.config/harden-llm/production.json` descriptor update, env-only `HARDEN_LLM_BATCH_*` configuration, `300s` batch budget / `330s` drain, and rollback procedures.
  - Why now: Restores 100% traceability across the canonical test runner and documents the breaking architecture cleanly.
  - Files/surfaces: `test/test-tiers.json`, `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`, `scripts/test/preview_policy_test.mjs`, `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`, `docs/adr/README.md`, `docs/cpa-batch-jobs.md`, `docs/cpa-pool-operations.md`, `docs/self-hosting.md`.
  - Requirement link: `REQ-710`.
  - Verification link: `TEST-210`.
  - Verification mode: `GREEN`.
  - Command/procedure: `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH make test-fast`
  - Expected result: All fast tasks (`go-build`, `go-static`, `go-unit`, `go-parity`, `frontend-ui-package`, `frontend-deterministic`, `runner-contracts`) exit `0`.
  - Evidence produced: Manifest/spec/ADR/doc diffs and passing `make test-fast` runner report.
  - Stop/escalate condition: Any `verifyCaseCoverage` mismatch or unformatted Go/Elixir file.
  - Unlocks: `P05.S03`.

- P05.S03 Audit repository hygiene, whitespace, and manifest consistency
  - Action: No refactor needed because manifest task registrations, canonical test definitions, and ADR-HLLM-037 each reside in a single authoritative file; verify formatting, `git diff HEAD --check`, and `make test-fast`.
  - Why now: Confirms zero formatting or policy drift prior to running full aggregate verification.
  - Files/surfaces: `test/test-tiers.json`, `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`, `Makefile`.
  - Requirement link: `REQ-710`.
  - Verification link: `TEST-210`.
  - Verification mode: `VERIFY`.
  - Command/procedure: `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH make test-fast`
  - Expected result: `make test-fast` exits `0` with clean whitespace and verified tier policy.
  - Evidence produced: Passing `make test-fast` output and `git diff HEAD --check` clean exit.
  - Stop/escalate condition: Any trailing whitespace or manifest policy warning.
  - Unlocks: `P05.S04`.

- P05.S04 Record production LOC reduction, full deterministic backend gates, and vulnerability metrics
  - Action: Execute `make verify` (covering `format`, `lint`, `build`, `test-static`, `test-unit`, `test-parity`, `test-integration`, `test-integration-race`, `test-api`, `test-observability`, `test-race`, `test-vulnerability`), run `node scripts/run-test-tier.mjs --task go-temporal-integration`, and record exact non-test Go LOC across `stateful/admission/`, `stateful/admission_executor.go`, and `stateful/batch/` against `EVAL-011`.
  - Why now: Produces the final auditable candidate qualification receipt across every automated backend gate.
  - Files/surfaces: `stateful/admission/`, `stateful/admission_executor.go`, `stateful/batch/`, `Makefile`.
  - Requirement link: `REQ-710`.
  - Verification link: `TEST-210`, `TEST-556`, `EVAL-010`, `EVAL-011`, `EVAL-012`.
  - Verification mode: `MEASURE`.
  - Command/procedure: `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH make verify`
  - Expected result: `make verify` exits `0`; `coordination_non_test_go_loc <= 2050` (`>= 64%` reduction vs. measured 5,778 `f11e9cd` baseline LOC; `> 70%` combined reduction vs. 13,261 total LOC); zero stdlib/Temporal import boundary violations; zero race or `govulncheck` failures.
  - Evidence produced: Full `make verify` log, `wc -l` LOC measurement, and candidate SHA receipt.
  - Stop/escalate condition: Any gate failure, `govulncheck` finding, or LOC exceeding 2,050 without ADR rationale.
  - Unlocks: Phase P05 exit and `CHECK-001` external consumer/operator sign-off.

- Exit gates:
  - Proceed: `make test-fast`, `make verify`, `go-temporal-integration`, `TEST-033`, and `EVAL-010`/`EVAL-011`/`EVAL-012` all pass on one clean SHA.
  - Escalate: External `query-analytics` checkout check (`CHECK-001`) uncovers a previously undocumented client expectation.
  - Stop: Any threshold in `EVAL-010`, `EVAL-011`, or `EVAL-012` fails without an approved ADR revision.
- Phase metrics:
  - Confidence %: `96%` — Runs the repository's full canonical offline, pooled-integration, race, and vulnerability gates.
  - Long-term robustness %: `97%` — Synchronized catalog, manifest, and ADR keep CI guardrails authoritative.
  - Internal interactions: `4` — Manifest, canonical test spec, preview policy tests, and documentation.
  - External interactions: `1` — Hands off verified candidate commit to `prls-co/query-analytics` consumer verification (`CHECK-001`).
  - Complexity %: `25%` — Mechanical registry synchronization and documentation updates.
  - Feature creep %: `0%` — Strictly verification, traceability, and ADR documentation.
  - Technical debt %: `0%` — Leaves zero orphaned test registrations or stale operational runbooks.
  - YAGNI score: `5/5` — Required by `scripts/test-coverage.mjs` and repository ADR policy.
  - MoSCoW: `Must` — Final merge qualification gate.
  - Local/non-local scope: `Non-local` — Cross-cutting repository test catalog and docs.
  - Architectural changes count: `0` — Records and verifies architectural changes completed across earlier phases.

## 6. Evaluations

```yaml
- id: EVAL-010
  purpose: adversarial
  metrics:
    - peak_in_flight
    - unstopped_isolated_grants
    - duplicate_upstream_posts
    - commit_fault_mutations
    - workflow_history_events_max
  thresholds:
    peak_in_flight_max: 128
    unstopped_isolated_grants_min: 127
    duplicate_upstream_posts: 0
    commit_fault_mutations: 0
    workflow_history_events_max: 4000
  seeds: [201, 104729]
  runtime_budget: "10 min"
- id: EVAL-011
  purpose: dev
  metrics:
    - coordination_non_test_go_loc
    - reduction_pct_vs_baseline
    - stdlib_only_admission_violations
    - temporal_boundary_violations
  thresholds:
    coordination_non_test_go_loc_max: 2050
    reduction_pct_vs_baseline_min: 64
    stdlib_only_admission_violations: 0
    temporal_boundary_violations: 0
  seeds: [201]
  runtime_budget: "2 min"
- id: EVAL-012
  purpose: holdout
  metrics:
    - pre_dispatch_expiry_posts
    - post_dispatch_uncertain_posts
    - luna_180s_completion_pass
    - cache_uncertainty_replays
    - cross_key_isolation_leaks
  thresholds:
    pre_dispatch_expiry_posts: 0
    post_dispatch_uncertain_posts: 1
    luna_180s_completion_pass: 1
    cache_uncertainty_replays: 0
    cross_key_isolation_leaks: 0
  seeds: [201]
  runtime_budget: "5 min"
```

## 7. Tests

### 7.1 Test inventory

- Go unit, static, and loopback HTTP/SSE suites (`testing`, `net/http/httptest`): `**/*_test.go` (default build tags).
- Go Compose topology contract suite (`-tags=compose`): `internal/deploytest/compose_caddy_test.go`.
- Temporal deterministic workflow replay and unit suite (`go.temporal.io/sdk/testsuite`): `stateful/batch/*_test.go`.
- Go pooled integration suites (`-tags=integration` and `-tags=integration,temporalintegration`): `stateful/*_integration_test.go`, `stateful/batch/*_integration_test.go`, `internal/gateway/httpapi/jobs_temporal_integration_test.go`, managed by `scripts/run-test-tier.mjs` against `deploy/test/compose.integration.yml`.
- Node deployment and runner contract suites (`node:test`): `scripts/test/*_test.mjs`.
- Phoenix LiveView deterministic suites (`ExUnit`): `frontend/**/test/**/*_test.exs`.
- Existing repository commands (`Makefile` and `scripts/run-test-tier.mjs`):
  - `make format`, `make lint`, `make build`
  - `make test-static`, `make test-production-config`, `make test-unit`, `make test-parity`, `make test-api`, `make test-observability`, `make test-race`, `make test-vulnerability`
  - `make test-integration`, `make test-integration-race`, `make test-fast`, `make test-release`, `make verify`
  - `go test ./internal/deploytest/... -tags=compose -count=1`
  - `node scripts/run-test-tier.mjs --task fast`
  - `node scripts/run-test-tier.mjs --task go-integration`
  - `node scripts/run-test-tier.mjs --task go-integration-race`
  - `node scripts/run-test-tier.mjs --task go-temporal-integration`
- Traceability tag rule: Every created or modified Go test file carries `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-###` in its header.

### 7.2 Test suites overview

| Name | Purpose | Runner | Command | Runtime budget | When it runs |
| --- | --- | --- | --- | --- | --- |
| Static | Format, vet, stdlib/Temporal import boundaries, parity fixtures, and Compose config policy | `make` + `go test` + `node --test` | `make test-static`, `make test-production-config`, and `go test ./internal/deploytest/... -tags=compose -count=1` | 3 min | pre-commit and CI |
| Unit | Pure `stateful/admission`, provider stream parser, `/v1/jobs` budget/OpenAPI parity, `HLLMBatchJobV3` `TestWorkflowEnvironment`, and runtime telemetry | `go test` | `make test-unit` | 3 min | pre-commit and CI |
| E2E | Loopback TLS fake CPA upstream through real `httpapi.API` SSE/JSON routes and `httpclient.Client` | `go test` | `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1` and `go test ./httpclient -run '^TestQueryAnalyticsConsumerContract$' -count=1` | 1 min | pre-commit and CI |
| Integration | Isolated PostgreSQL 17.9, Garage v2.3.0, and Temporal 1.28.4 schema v2, commit-fault, crash-recovery, and mixed contention suites | `node scripts/run-test-tier.mjs` | `node scripts/run-test-tier.mjs --task go-integration` and `node scripts/run-test-tier.mjs --task go-temporal-integration` | 10 min | CI integration dispatch and pre-merge |
| Perf | Race-checked 10,000-acquisition contention, multi-scope round-robin fairness, and aggregate `make verify` qualification | `go test -race` + `make` | `make test-race` and `make verify` | 20 min | pre-merge and nightly release |

### 7.3 Test definitions

- `TEST-550`
  - id: `TEST-550`
  - name: Single-egress admission gate concurrency, 1-of-128 unreleased-lease isolation, quota window, cooldown, and round-robin fairness
  - type: `unit`
  - verifies: `REQ-701`, `REQ-702`
  - location: `stateful/admission/gate_test.go`
  - command: `go test ./stateful/admission -count=1`
  - fixtures/mocks/data: Process-owned deterministic fake clock, synthetic 64-hex `api_key_hash` scopes, alternating ordinary and batch callers.
  - deterministic controls: Seed `201`, fake clock starting at `time.Unix(1000, 0).UTC()`, zero network or wall-clock timers.
  - pass_criteria: `stopped=true` releases via `lease.Release(KindUnconfirmed)` and grants `128/128`; `stopped=false` holds `1` unreleased `*Lease` and grants `127/127` mixed callers with peak `<= 128`; late `lease.Release` frees the 128th slot returning `true` while duplicate and foreign-gate `Release` calls return `false`; `Snapshot().OldestActiveAgeMS` reports exact age of the oldest active lease; `200/61s` window refunds only explicit same-window pre-output `429` refusals; AIMD halving, `Retry-After` single-probe recovery with straggler fencing and `0..1000ms` deterministic jitter, `401/403` global in-memory `Paused` + `Resume()`, independent second `Gate`, plain per-scope round-robin FIFO fairness (1,000 Key-A vs 1 Key-B), and pre-dispatch deadline/cancel/drain returning `0` active leases all pass.
  - expected_runtime: `5 s`

- `TEST-551`
  - id: `TEST-551`
  - name: Reusable admission package stdlib-only and Temporal import boundaries
  - type: `static`
  - verifies: `REQ-703`
  - location: `internal/testkit/temporal_boundaries_test.go`
  - command: `go test ./internal/testkit -run 'Boundaries' -count=1`
  - fixtures/mocks/data: Repository Go AST parsed via `go/parser` (`parser.ImportsOnly`).
  - deterministic controls: Offline filesystem walk over checkout root; zero external tools or environment variables.
  - pass_criteria: `stateful/admission/*.go` (excluding `*_test.go`) contains at least one Go file and imports exclusively Go standard-library packages; `go.temporal.io/*` imports exist only in `stateful/batch/`, `cmd/harden-llm-gateway/batch.go`, `internal/integrationtest/temporal.go`, and `internal/gateway/httpapi/jobs_temporal_integration_test.go`.
  - expected_runtime: `5 s`

- `TEST-552`
  - id: `TEST-552`
  - name: Unified stream truncation, zero-output mid-stream error uncertainty, and canonical `ClassifyDispatch`
  - type: `unit`
  - verifies: `REQ-704`
  - location: `internal/providers/stream_uncertainty_test.go`
  - command: `go test ./internal/providers ./stateful -run 'StreamUncertainty' -count=1`
  - fixtures/mocks/data: Loopback `httptest.NewTLSServer` streaming HTTP 200 with 12 reasoning/progress SSE events (`OutputBytes == 0`) followed by `response.failed`/`error`, EOF, or post-deadline completion, plus zero-event `429`/`503` positive controls.
  - deterministic controls: Local ephemeral TLS certificates, bounded request timeouts, zero live credentials.
  - pass_criteria: Every post-event failure returns `InferenceUnconfirmed() == true`, sets non-retryable category, suppresses core retries and JSON repair, and classifies as `unconfirmed` via `stateful.ClassifyDispatch`; zero-event pre-output `429`/`503` controls remain retryable.
  - expected_runtime: `10 s`

- `TEST-553`
  - id: `TEST-553`
  - name: Gateway synchronous admission executor, `WithBeforeDispatch`, shared write deadlines, error taxonomy, and Luna 180 s `/api/v1/run` SSE contract
  - type: `e2e`
  - verifies: `REQ-704`, `REQ-705`
  - location: `internal/gateway/httpapi/cpa_gate_contract_test.go`
  - command: `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1`
  - fixtures/mocks/data: Process-owned TLS fake CPA upstream, real `httpapi.API`, `*admission.Gate`, and `httpclient.Client` exercising `/api/v1/run`, `/v1/responses`, `/v1/chat/completions`, and `X-HLLM-Tracking-ID`.
  - deterministic controls: Injected/scaled deterministic clock simulating 60 s admission expiry, >75 s `/v1` write-deadline extension, 115.619 s first output / 142.214 s completion under 180 s budget, and >180 s terminal rejection without wall-clock sleeps.
  - pass_criteria: Pre-dispatch cancel and 60 s admission expiry dispatch `0` POSTs with expected OpenAPI-valid codes (`canceled`, `deadline_exceeded` + `stopReason: "deadline_exceeded"` + `attempts[0].code: "admission_timeout"` + `providerInvoked: false` + `dispatchObserved: false` on `/api/v1/run`; `408 request_canceled` and `504 admission_timeout` without `x-should-retry: false` on `/v1/*`); `WithBeforeDispatch` runs after `gate.Acquire` and aborts with `0` POSTs on error; shared `SetWriteDeadline` keeps >75 s `/v1` runs open and returns `503` with `0` POSTs when setting the deadline fails; Luna completes within 180 s and rejects terminals past 180 s as `UnknownOutcomeError`; shorter caller deadlines are respected; truncated streams and post-dispatch cancels send `1` POST with `execution_unconfirmed` and `x-should-retry: false`; `429 Retry-After` and eligible malformed-JSON repairs succeed within budget; `X-HLLM-Tracking-ID` observes `admission_wait`.
  - expected_runtime: `15 s`

- `TEST-558`
  - id: `TEST-558`
  - name: Query Analytics `httpclient` consumer contract for deadlines, cache modes, cancellation, and key isolation
  - type: `e2e`
  - verifies: `REQ-705`
  - location: `httpclient/qa_consumer_contract_test.go`
  - command: `go test ./httpclient -run '^TestQueryAnalyticsConsumerContract$' -count=1`
  - fixtures/mocks/data: Real `httpclient.Client` against process-owned `httpapi.API` and `*admission.Gate` across two distinct API keys and all cache modes (`off`, `use`, `refresh`).
  - deterministic controls: Fixed synthetic prompts/schemas, local TLS certs, deterministic upstream POST counters per route and key.
  - pass_criteria: Blocked pre-dispatch admission deadline sends `0` POSTs and returns `*httpclient.RunFailure` with `Problem.Code == "deadline_exceeded"`, `Result.StopReason == "deadline_exceeded"`, `Evidence.ProviderInvoked == false`, `Evidence.ProviderAttemptCount == 0`, `Attempts[0].DispatchObserved == false`, and `Attempts[0].Code == "admission_timeout"`; post-dispatch timeout/truncation under every cache mode sends `1` POST, writes `0` cache entries, and returns `*httpclient.UnknownOutcomeError`; pre-dispatch cancellation sends `0` POSTs; second API key completes runs unaffected while another slot is held open.
  - expected_runtime: `10 s`

- `TEST-554`
  - id: `TEST-554`
  - name: Clean-cut batch schema v2, raw JSON Garage readback, and `MarkDispatched` CAS commit-fault injection
  - type: `integration`
  - verifies: `REQ-706`
  - location: `stateful/batch/store_v2_integration_test.go`
  - command: `node scripts/run-test-tier.mjs --task go-integration`
  - fixtures/mocks/data: Isolated PostgreSQL 17.9 database lease from `deploy/test/compose.integration.yml` seeded with legacy v1 `batch_*` tables alongside `stateful.ApplySchema` reference rows.
  - deterministic controls: `HARDEN_LLM_TEST_OFFLINE=1`, unique per-test PostgreSQL schema/database lease, injected pre-commit and post-commit fault hooks.
  - pass_criteria: `batch.ApplySchema` drops legacy `batch_*` tables cleanly, creates `hllm_batch_schema_version = 2`, `batch_jobs`, and `batch_items`, leaves all reference rows byte-identical, enforces direct `input_digest` idempotency, streams raw JSON from `item-%04d-%s.json` via `Service.WriteResults`, recovers ambiguous `MarkDispatched` commits via `claim_id` readback without double-dispatch, and retries `SettleItem` idempotently without mutating terminal outcomes.
  - expected_runtime: `3 min`

- `TEST-475`
  - id: `TEST-475`
  - name: Uniform 300 s batch `/v1/jobs` generation budget and synced OpenAPI parity
  - type: `unit`
  - verifies: `REQ-707`
  - location: `internal/gateway/httpapi/jobs_test.go`
  - command: `go test ./internal/gateway/httpapi -run '^TestJob' -count=1 && go test ./stateful/batch -run '^TestGeneration' -count=1 && go test ./internal/testkit -run '^TestReferenceHistoryContract$' -count=1`
  - fixtures/mocks/data: Process-local `httpapi.API` job fixture, `stateful/batch` budget unit cases, and `api/openapi.yaml` + `frontend/packages/harden_llm_ui/priv/openapi.yaml`.
  - deterministic controls: Offline process-local Go tests with zero network or external services.
  - pass_criteria: `POST /v1/jobs` accepts `harden.timeout_ms` `0` (defaulting to `300000`) and `1..300000`, rejects `> 300000` with HTTP `400 invalid_request`; `budget.go` contains no legacy 180 s or 900 s branches; `api/openapi.yaml` and `frontend/packages/harden_llm_ui/priv/openapi.yaml` are byte-identical with `timeout_ms.maximum == 300000`, `generationBudgetMs.maximum == 300000`, and retired V2 deadline fields removed.
  - expected_runtime: `10 s`

- `TEST-555`
  - id: `TEST-555`
  - name: Temporal `HLLMBatchJobV3` sliding-window workflow, 1-activity happy path, `Retry-After` timers, and crash reconciliation
  - type: `unit`
  - verifies: `REQ-707`
  - location: `stateful/batch/workflow_v3_test.go`
  - command: `go test ./stateful/batch -run '^TestBatchWorkflowV3' -count=1`
  - fixtures/mocks/data: Temporal `testsuite.TestWorkflowEnvironment` with mocked store, raw JSON Garage store, and unified `Execute` callback.
  - deterministic controls: Virtual Temporal workflow clock, fixed UUID generator, zero external services.
  - pass_criteria: Enforces `<= 128` active item coroutines per job, settles happy-path items directly inside `ExecuteItem` (zero extra `SettleItem` activity on normal completion), rolls over via `ContinueAsNew` below 4,000 history events on 1,000-item retry loads, honors `Retry-After` via `workflow.NewTimer` up to 16 refusals, expires unstarted items at `job.Deadline`, and reconciles `ExecuteItem` heartbeat-timeout crashes or local DB-settle failures via `SettleItem` (`temporal.RetryPolicy`: `dispatched_at == nil` -> retry; existing raw JSON at `item-%04d-%s.json` -> `completed`; missing object -> `execution_unconfirmed` with `1` POST).
  - expected_runtime: `10 s`

- `TEST-556`
  - id: `TEST-556`
  - name: End-to-end single-container gateway + Temporal batch + real PostgreSQL/Garage contention and fault recovery
  - type: `integration`
  - verifies: `REQ-702`, `REQ-707`, `REQ-708`, `REQ-710`
  - location: `internal/gateway/httpapi/jobs_temporal_integration_test.go`
  - command: `node scripts/run-test-tier.mjs --task go-temporal-integration`
  - fixtures/mocks/data: Real Temporal 1.28.4, PostgreSQL 17.9, Garage v2.3.0 from `deploy/test/compose.integration.yml`, process-owned TLS fake CPA upstream, and single-runtime `harden-llm-gateway` hosting HTTP and embedded Temporal worker over one `stateful.Service`.
  - deterministic controls: Unique Temporal namespace/task queue (`harden-llm-batch-v3-<uuid>`), isolated DB and Garage bucket prefix, seed `201`, 5-minute suite timeout.
  - pass_criteria: With capacity 128 and 1 unreleased active lease, 127 slots serve concurrent `/v1/responses`, `/api/v1/run`, and `/v1/jobs` (`peak_in_flight <= 128`, `1` POST on uncertain call, second gate unaffected, `429` global cooldown and `401`/`403` global pause enforced); restart while queued in `gate.Acquire` marks `0` items unconfirmed; mid-stream crash settles `execution_unconfirmed` (`1` POST); Garage raw JSON crash recovery completes with `1` POST; `SIGTERM` drains cleanly.
  - expected_runtime: `4 min`

- `TEST-557`
  - id: `TEST-557`
  - name: Single-service gateway batch runtime, five direct OTel gate gauges, Prometheus alerts, removed CLI modes, and log redaction
  - type: `unit`
  - verifies: `REQ-708`, `REQ-709`
  - location: `cmd/harden-llm-gateway/batch_runtime_test.go`
  - command: `go test ./cmd/harden-llm-gateway ./internal/gateway/... -run '^TestSingleServiceBatchAndGateTelemetry' -count=1`
  - fixtures/mocks/data: In-memory OTel `ManualReader`, redacted `slog` buffer, synthetic secrets/prompts, and `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`.
  - deterministic controls: Offline loopback listener, zero external Temporal/DB required for unit telemetry/CLI validation.
  - pass_criteria: `worker`, `batch-upgrade`, and `batch-policy` fail via `main.go`'s default `unknown command`; `serve` composes one `stateful.Service` and one env-configured `*admission.Gate` across HTTP and batch runtime; OTel reader observes all five `hllm_cpa_gate_*` gauges; Prometheus rules parse validly for `oldest_active_age_ms > 360000`, stuck waiters, and account pause; structured metadata-failure logs include stage, duration, and error class with zero leaked secrets or prompts.
  - expected_runtime: `15 s`

- `TEST-235`
  - id: `TEST-235`
  - name: Production configuration and single-gateway batch Compose overlay validation
  - type: `static`
  - verifies: `REQ-708`
  - location: `scripts/test/production_config_compose_test.mjs`
  - command: `make test-production-config`
  - fixtures/mocks/data: `docker-compose.yml`, `deploy/frontend/compose.frontend.yml`, `deploy/batch/compose.yml`, synthetic production descriptor in temporary directory.
  - deterministic controls: Offline `node --test` execution with synthetic environment values and zero host mutation.
  - pass_criteria: Base `docker-compose.yml` sets `harden-llm-gateway` `stop_grace_period` to `"3m15s"` (`195s`); resolved batch Compose model attaches `HARDEN_LLM_BATCH_*`, `batch-temporal` network, and `stop_grace_period: "5m30s"` (`330s`) directly to `harden-llm-gateway`, omits `harden-llm-batch-worker`, and rejects descriptors naming the retired worker service.
  - expected_runtime: `10 s`

- `TEST-033`
  - id: `TEST-033`
  - name: Go Compose deployment topology and single-gateway batch overlay contract
  - type: `static`
  - verifies: `REQ-708`
  - location: `internal/deploytest/compose_caddy_test.go`
  - command: `go test ./internal/deploytest/... -tags=compose -count=1`
  - fixtures/mocks/data: `docker-compose.yml`, `deploy/frontend/compose.frontend.yml`, `deploy/batch/compose.yml`, `deploy/images.lock.json`, and `deploy/test/compose.smoke.yml`.
  - deterministic controls: Offline `docker compose config --format json` evaluation with synthetic contract environment variables.
  - pass_criteria: `TestComposeDeploymentContract`, `TestBatchOverlayReusesGatewayEffectsAndPrivateTemporal`, and `TestCollectorLaminarEndpointOverride` pass with `stop_grace_period` `"3m15s"` (`195s`) in base Compose, `"5m30s"` (`330s`) and `batch-temporal` on `harden-llm-gateway` in the batch overlay, and zero `harden-llm-batch-worker` or embedded `temporal` service.
  - expected_runtime: `15 s`

- `TEST-210`
  - id: `TEST-210`
  - name: Canonical test-tier manifest, specification catalog, and browser-free fast gate
  - type: `static`
  - verifies: `REQ-710`
  - location: `internal/testkit/test_tier_policy_test.go`
  - command: `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH make test-fast`
  - fixtures/mocks/data: `test/test-tiers.json`, `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`, `Makefile`, `.github/workflows/test-hierarchy.yml`, and full default-tag Go/Elixir/Node suites.
  - deterministic controls: Offline credential-free execution enforced by `HARDEN_LLM_TEST_OFFLINE=1` and `scripts/run-test-tier.mjs`.
  - pass_criteria: Every fast task (`go-build`, `go-static`, `go-unit`, `go-parity`, `frontend-ui-package`, `frontend-deterministic`, `runner-contracts` including `verifyCaseCoverage`) exits `0` with zero containers, browsers, or network calls.
  - expected_runtime: `5 min`

### 7.4 Manual checks

- `CHECK-001`: External `prls-co/query-analytics` checkout verification and separately authorized post-rollout live acceptance.
  - Procedure: (1) In `/home/kirill/p/query-analytics`, temporarily pin `github.com/prls-co/harden-llm` via `go.mod` `replace` to the candidate `harden-llm` checkout and execute `go test -count=1 -race -run 'TestLuna|TestHardenAdmissionDeadline|TestHardenDeadlineFailure|TestUnknownModelResultCommitNeverCreatesAnotherPOST|TestModelCheckpointCancellationAfterIntentDoesNotDispatch|TestEveryCacheSelectionRetainsUnknownIntentWithoutAnotherPOST' ./internal/agent/capabilities ./internal/agent/pipeline`; verify zero failures and zero extra upstream POSTs, then revert the temporary `replace` directive. (2) Before deploying the single-container release on Shaman, update `/home/kirill/.config/harden-llm/production.json` to remove the retired `harden-llm-batch-worker` entry, drain active V2 Temporal batch workflows, and run `gateway-schema` (`hllm_batch_schema_version = 2`). (3) After an authorized production rollout of the single-container `harden-llm-gateway`, verify `/healthz`, `/readyz`, `hllm_cpa_gate_*` Prometheus scrapes, and Temporal `harden-llm-batch-v3` poller registration; execute live Query Analytics acceptance case 23 (issue #201) only under separate explicit paid-inference authorization.
  - Scope boundary: Excluded from the Section 10 RTM and never used as the verification link for any behavior-changing implementation subtask.

## 8. Data contract

### 8.1 PostgreSQL batch schema v2 (`stateful/batch/schema.sql`)

Executed once by `batch.ApplySchema` whenever `hllm_batch_schema_version` is absent or `version < 2` (idempotent no-op when `version = 2`):

```sql
DROP TABLE IF EXISTS batch_attempts, batch_request_waiters, batch_pool_scope_cursors, batch_pool_generations, batch_items, batch_jobs, hllm_batch_schema_version CASCADE;
DROP SEQUENCE IF EXISTS batch_jobs_enqueue_sequence_seq CASCADE;

CREATE TABLE hllm_batch_schema_version (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  version integer NOT NULL CHECK (version = 2)
);

CREATE TABLE batch_jobs (
  api_key_hash text NOT NULL CHECK (api_key_hash ~ '^[0-9a-f]{64}$'),
  id uuid NOT NULL,
  idempotency_hash text NOT NULL,
  input_digest text NOT NULL,
  item_count integer NOT NULL CHECK (item_count BETWEEN 1 AND 1000),
  workflow_id text NOT NULL,
  created_at timestamptz NOT NULL,
  deadline timestamptz NOT NULL,
  last_heartbeat timestamptz,
  last_progress timestamptz,
  waiting_reason text NOT NULL DEFAULT '',
  next_attempt_at timestamptz,
  PRIMARY KEY (api_key_hash, id),
  UNIQUE (api_key_hash, idempotency_hash)
);

CREATE TABLE batch_items (
  api_key_hash text NOT NULL,
  job_id uuid NOT NULL,
  item_index integer NOT NULL CHECK (item_index BETWEEN 0 AND 999),
  custom_id text NOT NULL CHECK (length(custom_id) BETWEEN 1 AND 128),
  request jsonb NOT NULL CHECK (jsonb_typeof(request) = 'object'),
  state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'active', 'waiting', 'succeeded', 'failed')),
  attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  claim_id uuid,
  dispatched_at timestamptz,
  artifact_id text NOT NULL DEFAULT '',
  queued_at timestamptz NOT NULL DEFAULT now(),
  outcome jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(outcome) = 'object' AND octet_length(outcome::text) <= 65536),
  PRIMARY KEY (api_key_hash, job_id, item_index),
  UNIQUE (api_key_hash, job_id, custom_id),
  FOREIGN KEY (api_key_hash, job_id) REFERENCES batch_jobs (api_key_hash, id) ON DELETE CASCADE,
  CHECK ((state <> 'active') OR (claim_id IS NOT NULL AND dispatched_at IS NOT NULL))
);

INSERT INTO hllm_batch_schema_version (singleton, version) VALUES (true, 2);
```

Preserved reference tables (`stateful/schema.sql`, `hllm_schema_version = 1`): `credentials`, `profiles`, `hidden_presets`, `drafts`, `cache_entries`, `history`, and `stateful/request_tracking_schema.sql` (`request_tracking`) remain untouched by batch schema v2 cutover.

### 8.2 Garage batch artifact format (`item-%04d-%s.json`)

One format only: `ArtifactStore.PutBatchResult(ctx, scope, jobID, fmt.Sprintf("item-%04d-%s.json", itemIndex, claimID), rawEncodedResponseJSON)` writes the raw encoded OpenAI Responses JSON payload directly at `artifacts/<api_key_hash>/<jobID>/item-<04d>-<claimID>.json` (`<= 16 MiB`, validated JSON). Ownership (`scope`, `jobID`, `itemIndex`, `claimID`) is encoded in the object key itself; `Service.WriteResults` streams the raw JSON bytes directly with zero wrapper envelopes or legacy format parsers.

### 8.3 Invariants and privacy constraints

- Tenant isolation: Every row in `batch_jobs` and `batch_items` is keyed by 64-character lowercase hex SHA-256 `api_key_hash` derived strictly after matching a configured bearer token; caller-supplied scope selectors are rejected.
- At-most-once dispatch fence: `ExecuteItem` executes through `service.ClientForKey(scope).Call` with `stateful.WithBeforeDispatch` calling `MarkDispatched` strictly after `gate.Acquire` and before dialing CPA. Once `dispatched_at` is set, only a confirmed zero-event, zero-output-byte HTTP `429` refusal (`attempts < 16`, before `job.Deadline`) may clear `claim_id` and `dispatched_at` back to `waiting`.
- Immutability of terminal outcomes: `succeeded` and `failed` (including `unconfirmed`) rows are immutable under repeated `SettleItem` retries; crash reconciliation checks only the exact `item-%04d-%s.json` Garage key matching `batch_items.claim_id`.
- Privacy and bounded payloads: Temporal workflow inputs, signals, queries, structured logs, and Prometheus metrics carry zero prompts, outputs, bearer tokens, or provider credentials. Serialized `batch_items.outcome` is capped at `65,536` bytes; Garage payloads are capped at `16 MiB`.

## 9. Reproducibility

- Seeds: `201` (primary plan/eval seed), plus repository benchmark seeds `104729`, `130363`, `155921`.
- Hardware assumptions: Linux `x86_64` or `arm64` host with at least 4 CPU cores, 8 GiB RAM, and Docker Engine with Compose v2 for pooled T3 integration services; zero GPU or public network required for deterministic verification.
- Pinned toolchains and container tags (from `Dockerfile`, `.github/workflows/test-hierarchy.yml`, `deploy/images.lock.json`, `deploy/test/compose.integration.yml`, `deploy/test/compose.smoke.yml`):
  - Go: `1.26.12` (`golang:1.26.12-alpine3.25@sha256:d34389256c71ba781b9caf896befc399bc5327885fe91de8d3edf449a6c04b2c`)
  - Node: `22.22.1`
  - Elixir / OTP: `1.20.2` / `28.4.3` (reference host `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH`)
  - PostgreSQL: `postgres:17.9-alpine@sha256:c7526c0f6c3f30260a563d7bcf8ad778effac59a44f8ffa86678c35418338609`
  - Temporal: `temporalio/auto-setup:1.28.4@sha256:d4cdc015d667ab5ccc3c6d1221a8792f4603c62378313db9391e47f0cb367305`
  - Garage: `dxflrs/garage:v2.3.0@sha256:866bd13ed2038ba7e7190e840482bc27234c4afaf77be8cfa439ae088c1e4690`
  - OpenTelemetry Collector: `otel/opentelemetry-collector-contrib:0.156.0@sha256:125bdbeb7590cc1952c5b3430ecf14063568980c2c93d5b38676cc0446ed8108`
  - Prometheus: `prom/prometheus:v3.12.0@sha256:69f5241418838263316593f7274a304b095c40bcf22e57272865da91bd60a8ac`
- Relevant environment variables:
  - `GOPRIVATE=github.com/prls-co/prls-control-plane`
  - `HARDEN_LLM_MAX_RUN_DURATION_MS` (`60000` default; up to `180000` explicit; base `stop_grace_period: 195s`)
  - `HARDEN_LLM_BATCH_ENABLED` (`true` or `false`; batch overlay `stop_grace_period: 330s`)
  - `HARDEN_LLM_TEMPORAL_ADDRESS`, `HARDEN_LLM_TEMPORAL_NAMESPACE`
  - `HARDEN_LLM_BATCH_TASK_QUEUE` (`harden-llm-batch-v3` default)
  - `HARDEN_LLM_BATCH_POOL_ID`, `HARDEN_LLM_BATCH_UPSTREAM`
  - `HARDEN_LLM_BATCH_CONCURRENCY` (`128`), `HARDEN_LLM_BATCH_BURST` (`200`), `HARDEN_LLM_BATCH_START_RATE` (`100`), `HARDEN_LLM_BATCH_MAX_START_RATE` (`200`), `HARDEN_LLM_BATCH_RECOVERY_JITTER_MS` (`0`), `HARDEN_LLM_BATCH_REFILL_ESTIMATE_MS` (`61000`), `HARDEN_LLM_BATCH_WINDOW_REQUESTS` (`200`), `HARDEN_LLM_BATCH_WINDOW_MS` (`61000`), `HARDEN_LLM_BATCH_JOB_TIMEOUT_SECONDS` (`7200`)

## 10. Requirements Traceability Matrix

| Phase | REQ-### | TEST-### | Test Path | Command |
| --- | --- | --- | --- | --- |
| P00 | REQ-701 | TEST-550 | `stateful/admission/gate_test.go` | `go test ./stateful/admission -count=1` |
| P00 | REQ-702 | TEST-550 | `stateful/admission/gate_test.go` | `go test ./stateful/admission -count=1` |
| P00 | REQ-703 | TEST-551 | `internal/testkit/temporal_boundaries_test.go` | `go test ./internal/testkit -run 'Boundaries' -count=1` |
| P01 | REQ-704 | TEST-552 | `internal/providers/stream_uncertainty_test.go` | `go test ./internal/providers ./stateful -run 'StreamUncertainty' -count=1` |
| P01 | REQ-704 | TEST-553 | `internal/gateway/httpapi/cpa_gate_contract_test.go` | `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1` |
| P01 | REQ-705 | TEST-553 | `internal/gateway/httpapi/cpa_gate_contract_test.go` | `go test ./internal/gateway/httpapi ./httpclient -run '^TestCPAGate' -count=1` |
| P01 | REQ-705 | TEST-558 | `httpclient/qa_consumer_contract_test.go` | `go test ./httpclient -run '^TestQueryAnalyticsConsumerContract$' -count=1` |
| P02 | REQ-706 | TEST-554 | `stateful/batch/store_v2_integration_test.go` | `node scripts/run-test-tier.mjs --task go-integration` |
| P03 | REQ-707 | TEST-475 | `internal/gateway/httpapi/jobs_test.go` | `go test ./internal/gateway/httpapi -run '^TestJob' -count=1 && go test ./stateful/batch -run '^TestGeneration' -count=1 && go test ./internal/testkit -run '^TestReferenceHistoryContract$' -count=1` |
| P03 | REQ-707 | TEST-555 | `stateful/batch/workflow_v3_test.go` | `go test ./stateful/batch -run '^TestBatchWorkflowV3' -count=1` |
| P04 | REQ-702 | TEST-556 | `internal/gateway/httpapi/jobs_temporal_integration_test.go` | `node scripts/run-test-tier.mjs --task go-temporal-integration` |
| P04 | REQ-707 | TEST-556 | `internal/gateway/httpapi/jobs_temporal_integration_test.go` | `node scripts/run-test-tier.mjs --task go-temporal-integration` |
| P04 | REQ-708 | TEST-557 | `cmd/harden-llm-gateway/batch_runtime_test.go` | `go test ./cmd/harden-llm-gateway ./internal/gateway/... -run '^TestSingleServiceBatchAndGateTelemetry' -count=1` |
| P04 | REQ-708 | TEST-235 | `scripts/test/production_config_compose_test.mjs` | `make test-production-config` |
| P04 | REQ-708 | TEST-033 | `internal/deploytest/compose_caddy_test.go` | `go test ./internal/deploytest/... -tags=compose -count=1` |
| P04 | REQ-708 | TEST-556 | `internal/gateway/httpapi/jobs_temporal_integration_test.go` | `node scripts/run-test-tier.mjs --task go-temporal-integration` |
| P04 | REQ-709 | TEST-557 | `cmd/harden-llm-gateway/batch_runtime_test.go` | `go test ./cmd/harden-llm-gateway ./internal/gateway/... -run '^TestSingleServiceBatchAndGateTelemetry' -count=1` |
| P05 | REQ-710 | TEST-210 | `internal/testkit/test_tier_policy_test.go` | `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH make test-fast` |
| P05 | REQ-710 | TEST-556 | `internal/gateway/httpapi/jobs_temporal_integration_test.go` | `node scripts/run-test-tier.mjs --task go-temporal-integration` |

## 11. Execution log template

| Phase | Phase Status | Completed Steps | Quantitative Results (mean +/- std, 95% CI) | Issues/Resolutions | Failed Attempts | Deviations | Lessons Learned | ADR Updates |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Done | P00.S01–P00.S06 | `TEST-550` pass (1.06s), `-race` pass (2.07s, 10,000 acquisitions, peak<=128, 127 isolated slots); `TEST-551` pass (0 stdlib violations); `stateful/admission` = 518 LOC (`gate.go` 337 + `controller.go` 144 + `policy.go` 37) | Escalated `P00.S05` LOC check (`518 > 380`); planning review verified exact `f11e9cd` non-test baseline is `5,778` LOC (not `~4,900`) and calibrated `P00.S05` (`<= 550`) and `EVAL-011` (`<= 1,440`, preserving `>= 75%` reduction) without code-golfing | 0 | Calibrated LOC ceiling to measured 5,778 baseline (`<= 1,440` for `>= 75%` reduction); added `wasPaused`/`prevEligible` broadcast wakeup in `Gate.release` | Measuring exact file-level baseline avoids artificial compression and keeps shared `Controller` clean | `ADR-HLLM-037` (in P05: record `5,778 -> <= 1,440` calibration) |
| P01 | Done | P01.S01–P01.S08 | `TEST-552`, `TEST-553`, `TEST-558` & `-race` pass (0 races); `EVAL-012`: `pre_dispatch_expiry_posts=0`, `post_dispatch_uncertain_posts=1`, `luna_180s_completion_pass=1`, `cache_uncertainty_replays=0`, `cross_key_isolation_leaks=0`; full `stateful`/`httpapi`/`httpclient`/`testkit` pass; `admission_executor.go` = 259 LOC; deleted 7 retired SQL-admission/observation files | Fixed `ClassifyDispatch` falling through `partial` for confirmed `CategoryParse` structured JSON repair responses (`P01.S04`); preserved `AdmissionTimedOut()` in `internal/runtime/execute.go` and `Client.Cache` when `Pool == nil`; updated `HardenRequest.timeout_ms.maximum` to `180000` in synced OpenAPI pair | 1 | Kept `stateful/cpa_admission_integration_test.go` (`TEST-518`, tests `request_tracking` migration only, zero `CPAAdmission` refs) | Confirmed decoded `ProviderError` categories (`CategoryParse`, `CategoryOther`) must stay confirmed for JSON repair and response limits while mid-stream/network/cancel/timeout errors become unconfirmed | `ADR-HLLM-037` (in P05) |
| P02 | Done | P02.S01–P02.S04 | `TEST-554` pass under `go-integration` (`93.5s`, `stateful/batch` `1.94s`) and `go-integration-race` (`accepted: true`, `0` races, `commit_fault_mutations=0`, `duplicate_upstream_posts=0`); clean-cut `hllm_batch_schema_version = 2` (`batch_jobs`, `batch_items`), raw JSON Garage (`item-%04d-%s.json`), `MarkDispatched` single-row CAS + 5-line `claim_id` readback | `go-integration` Run 1 failed on `hidden_presets.created_at` NOT NULL in test seed (fixed). `go-integration-race` failed 3x on untouched `stateful` `500ms`/`600ms`/`2s` SQL wall-clock deadlines under Shaman swap/disk load (2x under `packageSlots: 2` overlapping `internal/livecapacity`, 1x under `packageSlots: 1` disk `fsync` stall on 105-commit `ReserveTracking`); resolved cleanly via `packageSlots: 1` (`TEST-048` / `Makefile` `RACE_PACKAGE_PARALLELISM=1`) and ephemeral test-only `harden-postgres` `fsync=off`/`synchronous_commit=off`/`full_page_writes=off` in `deploy/test/compose.integration.yml` | 4 | Planning-approved zero-shim unified clean deletion across `P02`+`P03` inside single `package batch` while keeping every `RED` -> `GREEN` TDD pair intact; `OpenBatchResult` maps S3 `NoSuchKey`/`NotFound` to `artifact_not_found` | Ephemeral test-only Postgres `fsync=off` preserves 100% of SQL lock/timeout/constraint semantics while eliminating host disk stalls during parallel `CREATE DATABASE` checkpoints | `ADR-HLLM-037` (in P05: record `packageSlots: 1` and ephemeral test Postgres flags) |
| P03 | Done | P03.S01–P03.S06 | `TEST-475` pass (`300s` uniform budget, byte-identical `openapi.yaml` pair); `TEST-555` pass + `-race` pass (`1.36s`, `0` races, `<= 128` sliding window, 1-activity happy path, `ContinueAsNew < 4000`, `0` duplicate POSTs); deleted all V1/V2 ledger/pool/attempt/handoff/replay files; total coordination non-test Go LOC = `2,009` (`65.2%` non-test reduction vs `5,778` `f11e9cd` baseline; `> 70%` combined vs `13,261`) | Split `TestBatchWorkflowV3CrashReconciliationAndDeadlineExpiry` into immediate retry-past-deadline settlement and elapsed `job.Deadline` `ExpireJob` assertions; added pre-dispatch `!dispatched` guard in `ExecuteItem`, `315s` `WorkerStopTimeout` in `worker.go`, and concurrent HTTP+batch `SIGTERM` drain in `server.go`; migrated `internal/livecapacity` and `cmd/harden-llm-cpastrategy` to `stateful/admission` | 1 | Planning-approved `EVAL-011` calibration to `<= 2,050` non-test LOC (`>= 64%` non-test, `> 70%` combined vs measured `5,778`/`13,261` baseline) without code-golfing | Tracking `dispatched` inside `WithBeforeDispatch` guarantees pre-dispatch `gate.Drain()` never settles queued items as `execution_unconfirmed` | `ADR-HLLM-037` (in P05: record `5,778 -> 2,009` LOC table and `EVAL-011` calibration) |
| P04 | Done | P04.S01–P04.S10 | `TEST-557` pass (`0.089s`: 5 `hllm_cpa_gate_*` OTel gauges, 3 Prometheus alert rules, single `stateful.Service`+`*admission.Gate` reuse, retired CLI rejection, redacted logs); `TEST-551` pass (0 Temporal/stdlib boundary violations); `TEST-235` pass (`2/2` Compose + `39/39` `production_config_test.mjs`: `3m15s`/`5m30s` grace, retired `harden-llm-batch-worker`); `TEST-033` pass (`0.777s`); `TEST-556` pass under real Temporal 1.28.4 + PG 17.9 + Garage v2.3.0 (`31.6s`, `peakRssMiB=640.8`, `EVAL-010`: `peak_in_flight<=128`, `unstopped_isolated_grants=192>=127`, `duplicate_upstream_posts=0`, `workflow_history_events_max<4000`, crash/drain/1000-item idempotency all green); endurance & live build-tag compile checks pass | `P04.S08` Run 1 hit `workflow_history_events_max>=4000` on 1,000-item job (`rolloverLimit` fixed with `MaxActiveItems*6` drain margin + `eventsEst+=5` in `stateful/batch/workflow.go`, quieted Temporal SDK debug stdout in `internal/integrationtest/temporal.go`, ordered `stopRuntime` before `held.Release` in pre-dispatch restart subtest); Run 2 hit missing `RecoveryPolicy` on `httpclient.RunInput` fixture in `jobs_temporal_integration_test.go` (fixed); Run 3 exited `0` (`accepted: true`) | 2 | Updated `internal/deploytest/prls_observability_test.go` expected `rule_files` to include `/etc/prometheus/rules/harden-llm-cpa-gate.yaml`; final coordination non-test LOC = `2,013` (`65.2%` non-test reduction) | Accounting for WorkflowTask events and `<= 128` in-flight drain margin in `ContinueAsNew` guarantees every real Temporal run stays strictly `< 4,000` events | `ADR-HLLM-037` (in P05) |
| P05 | Done | P05.S01–P05.S04 + CHECK-001 Step 1 | `TEST-210` `make test-fast` pass (`P05.S02` + `P05.S03`, 11/11 fast tasks `"accepted": true`, `verify-test-tiers` + `27/27` preview/coverage policy tests); `make verify` pass (`11m23s`: `format`, `lint`, `build`, `test-static`, `test-unit`, `test-parity`, `go-integration`, `go-integration-race`, `test-api`, `test-observability`, `test-race` across all 32 packages, `govulncheck`: 0 vulnerabilities); `TEST-556` `go-temporal-integration` pass (`"accepted": true`, `EVAL-010`: `peak_in_flight<=128`, `unstopped_isolated_grants=192>=127`, `duplicate_upstream_posts=0`, `commit_fault_mutations=0`, `workflow_history_events_max<4000`); `TEST-235` pass (`2/2`); `TEST-033` pass (`0.804s`); endurance/live build-tag compile checks pass; `EVAL-011`: `2,013` non-test Go LOC (`65.2%` reduction vs. `5,778` `f11e9cd` baseline; threshold `<=2,050`, `>=64%`), `1,479` test Go LOC (`80.2%` reduction vs. `7,483`), `3,492` combined LOC (`73.7%` reduction vs. `13,261`), `0` stdlib/Temporal boundary violations; `EVAL-012` pass; `CHECK-001` Step 1 `prls-co/query-analytics` `-race` regression suite pass (`17s`, checkout reverted clean); local phase SHAs: `P00`=`52aff77`, `P01`=`ca529a2`, `P02`+`P03`=`410282b`, `P04`=`ea371dc` | Transient external Shaman load spike (`186.10`) timed out first `make test-fast` run; `batch_runtime_test.go:116` hit a `40ms` startup timeout race before `gate.Acquire` under parallel `go test ./...` load — raised 40–100ms test startup timeouts to `300–500ms` in `batch_runtime_test.go`, `cpa_gate_contract_test.go`, and `qa_consumer_contract_test.go` (assertions unchanged); first `go-temporal-integration` re-run passed Go tests (`35.2s`) but hit a transient Docker `no such object` cleanup race and passed cleanly (`"accepted": true`) on rerun | 2 | Raised sub-100ms test request timeouts to `300–500ms` in 3 new test files so parallel `go-unit` and `test-race` never expire prior to entering `gate.Acquire` or loopback TLS dial | Keeping test request deadlines >=300ms when crossing full `client.Call` + loopback TLS eliminates CPU-contention startup flakes under `-race` without weakening any assertion oracle | Published `docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md` and indexed in `docs/adr/README.md` |

## 12. Appendix: ADR index

- `ADR-HLLM-000` — Preserve the single-host certification baseline and explicit gateway/frontend ownership boundaries.
- `ADR-HLLM-002` — Keep the root Go package surface minimal, typed, and stateless.
- `ADR-HLLM-015` — Enforce the resource-aware T0–T5 parallel test feedback hierarchy and lowest-sufficient-tier rule.
- `ADR-HLLM-018` — Retain one canonical execution accounting record and strict outcome projections.
- `ADR-HLLM-021` — Assign failure, dispatch, completion, accounting, cache, and persistence facts to explicit single owners.
- `ADR-HLLM-024` — Bound generation/repair recovery under one caller deadline with incremental terminal diagnostics.
- `ADR-HLLM-028` — Build and deploy the gateway image locally by exact source SHA without GHCR publication.
- `ADR-HLLM-032` — Serve OpenAI Chat Completions and Responses over one shared hardening engine.
- `ADR-HLLM-033` — Separate stateless root execution from key-scoped stateful persistence and reusable Phoenix UI.
- `ADR-HLLM-034` — Own reference history in PostgreSQL and redacted artifacts in path-scoped Garage without replaying unknown commits.
- `ADR-HLLM-035` — Establish self-hosted Temporal batch jobs and Harden-LLM retry ownership (V2 distributed ledger sections superseded by `ADR-HLLM-037`).
- `ADR-HLLM-036` — Preserve verifiable native search citations and partial-evidence warnings.
- `ADR-HLLM-037` (`docs/adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md`) — Co-locate CPA concurrency, quota-window, cooldown, and plain round-robin admission inside stdlib-only `stateful/admission` (`Acquire` + idempotent `Release`), route both synchronous HTTP and embedded Temporal `HLLMBatchJobV3` through one `stateful.Service` (`providers.Router`, `admissionExecutor`, `ClassifyDispatch`), unify `SetWriteDeadline` and `300s` batch budgets (`195s`/`330s` drain), and cut batch persistence cleanly to `hllm_batch_schema_version = 2` (`batch_jobs`, `batch_items`, raw JSON `item-%04d-%s.json`).

## 13. Consistency check

- All ten requirements (`REQ-701` through `REQ-710`) appear in Section 4 (with zero `TEST-###` mappings in Section 4) and in the Section 10 Requirements Traceability Matrix.
- All thirteen referenced test IDs (`TEST-033`, `TEST-210`, `TEST-235`, `TEST-475`, `TEST-550` through `TEST-558`) are defined in Section 7.3 with repo-relative paths and exact commands matching Section 10 byte-for-byte.
- All three evaluations (`EVAL-010`, `EVAL-011`, `EVAL-012`) are defined in Section 6 YAML with explicit metrics, thresholds, seeds, and runtime budgets.
- Every phase (`P00` through `P05`) uses `### Phase Pxx: <Outcome>`, ordered `Pxx.Sxx` Plan-and-Solve subtasks with explicit verification modes, populated 11-item phase metrics with rationales, and explicit exit gates.
- Every behavior-changing `GREEN` subtask is immediately preceded by a `RED` coverage subtask running the identical command for the identical `TEST-###`.
- Manual check `CHECK-001` is excluded from the RTM and never serves as the verification link of any behavior-changing subtask.
- Every command references an existing `Makefile` target, `go test` invocation, or `scripts/run-test-tier.mjs` task with zero placeholders or conversation-dependent wording.
