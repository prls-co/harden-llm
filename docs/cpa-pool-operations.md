# CPA shared pool operations

## 1. Scope and architecture

CPA admission is owned in-process by `stateful/admission.Gate` inside the single
`harden-llm-gateway` container ([ADR-HLLM-037](adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md)).
When `HARDEN_LLM_BATCH_ENABLED=true`, one `stateful.Service` (one
`providers.Router`, one outbound CPA HTTP connection pool, and one
`*admission.Gate`) gates both ordinary HTTP/SSE routes (`/v1/responses`,
`/v1/chat/completions`, `/api/v1/run`) and embedded Temporal `HLLMBatchJobV3`
activities on task queue `harden-llm-batch-v3`.

There is no separate `harden-llm-batch-worker` container, no `PoolWorkflow` /
`DispatcherWorkflow` / `AttemptWorkflow`, no `batch_attempts` or
`batch_request_waiters` SQL ledger tables, and no `worker`, `batch-upgrade`, or
`batch-policy` CLI subcommands.

## 2. Deployment and graceful drain

1. Configure `HARDEN_LLM_BATCH_*` exclusively in the approved environment files;
   keep `CPA_API_KEY` and `HARDEN_LLM_TOKEN` in protected host env files only.
2. Run `harden-llm-gateway schema` (automated via `scripts/production-config.mjs apply`)
   before starting `harden-llm-gateway serve`. Schema v2 (`hllm_batch_schema_version = 2`)
   keeps only `batch_jobs` and `batch_items` while preserving all reference tables
   (`credentials`, `profiles`, `hidden_presets`, `drafts`, `cache_entries`,
   `history`, and `request_tracking`).
3. Base `docker-compose.yml` sets `stop_grace_period: 195s` (`180s` explicit
   synchronous run budget + `15s` margin). `deploy/batch/compose.yml` raises
   `harden-llm-gateway` `stop_grace_period` to `330s` (`300s` uniform batch
   generation budget + `30s` drain margin).
4. On `SIGTERM`, `harden-llm-gateway` marks `/readyz` draining (`503`), invokes
   `gate.Drain()` to abort queued pre-dispatch callers with `0` upstream POSTs
   (batch items leave `dispatched_at = NULL` and resume cleanly after restart),
   and drains active HTTP streams and embedded Temporal activities (`WorkerStopTimeout: 315s`)
   concurrently inside the Compose grace window.

## 3. Monitoring, alerts, and incident response

Monitor the five direct OpenTelemetry gauges exported by `harden-llm-gateway`
and alert rules in `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`:

- `hllm_cpa_gate_active`: currently held CPA concurrency slots (`<= 128`).
- `hllm_cpa_gate_oldest_active_age_ms`: age of the oldest active lease. Alert
  `HardenLLMCPAGateSlotWedged` fires when `> 360000` ms for 1 minute (exceeding
  the 300 s max batch budget + 60 s margin). Even if one transport socket wedges,
  it occupies only 1 of 128 slots while the other 127 slots keep serving traffic.
- `hllm_cpa_gate_waiters`: callers queued waiting for admission. Alert
  `HardenLLMCPAGateWaitersStuck` fires when `waiters > 0` with `active == 0` and
  `cooling == 0` for 2 minutes.
- `hllm_cpa_gate_cooling`: `1` during global `Retry-After` / quota cooldown.
- `hllm_cpa_gate_paused`: `1` when terminal `401`/`403`/account/billing errors
  latched the in-memory pause (`HardenLLMCPAGateAccountPaused` fires after 1m).
  Verify and rotate `CPA_API_KEY` or resolve account billing, then restart
  `harden-llm-gateway`.

## 4. Error taxonomy and zero-replay safety

- **Pre-dispatch cancellation (`0` POSTs):** `/api/v1/run` emits `canceled`
  (`providerInvoked: false`); `/v1/*` returns HTTP `408 request_canceled`.
- **Pre-dispatch admission timeout (`0` POSTs):** `/api/v1/run` retains
  `RunError.Code = "deadline_exceeded"` and `stopReason = "deadline_exceeded"`
  with `providerInvoked: false`, `providerAttemptCount: 0`, and
  `attempts[0].code = "admission_timeout"`; `/v1/*` returns HTTP `504`
  `admission_timeout` without `x-should-retry: false`.
- **Post-dispatch uncertainty (`1` POST, never replayed):** Mid-stream EOF,
  network error, post-dispatch cancel/deadline, or SSE `response.failed`/`error`
  after any emitted event/output byte classifies as `unconfirmed` via
  `stateful.ClassifyDispatch`, suppresses retries/JSON repair/cache writes, and
  projects `execution_unconfirmed` with `x-should-retry: false`.
- **Crash recovery for `/v1/jobs`:** `ExecuteItem` (`MaximumAttempts: 1`,
  `HeartbeatTimeout: 30s`) runs `MarkDispatched` strictly after `gate.Acquire`.
  On crash or local DB-settle error, `HLLMBatchJobV3` runs idempotent
  `SettleItem`: `dispatched_at IS NULL` retries safely; `dispatched_at IS NOT NULL`
  with valid raw JSON at `item-%04d-%s.json` in Garage settles `succeeded`;
  missing Garage object settles `failed` (`execution_unconfirmed`) with `1` POST.

## 5. Policy updates and rollback

- To change `HARDEN_LLM_BATCH_*` policy settings (`CONCURRENCY`, `WINDOW_REQUESTS`,
  `RECOVERY_JITTER_MS`, etc.), update the protected environment file and apply
  `harden-llm-gateway` via `scripts/production-config.mjs`.
- To roll back, drain pending `HLLMBatchJobV3` workflows on `harden-llm-batch-v3`
  before reverting images or descriptors; reference storage tables remain
  untouched across schema v2 cutover.
