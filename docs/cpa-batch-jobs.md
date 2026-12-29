# CPA batch jobs

Single-egress CPA admission and Temporal `HLLMBatchJobV3` ([ADR-HLLM-037](adr/ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md))
run inside the single `harden-llm-gateway` container, sharing one `stateful.Service`,
one `providers.Router` HTTP pool, one in-memory `stateful/admission.Gate`, and one
canonical dispatch classifier across `/v1/responses`, `/v1/chat/completions`,
`/api/v1/run`, and `/v1/jobs`.

## 1. Execution contract

Explicit batch submission (`POST /v1/jobs`) accepts up to 1,000 separate CPA
generations per job. Every item uses the deployment's CPA Responses connection,
`gpt-6-luna`, reasoning `low`, response-cache off, one generation per attempt,
and a uniform generation budget of `1..300000` ms (`300s` default and ceiling).
Function-call output is returned, not executed. Multi-step recovery and web
search are outside durable batch jobs.

The root Go core executes the request and validates structured output. The
stateful wrapper owns PostgreSQL manifests/items (`hllm_batch_schema_version = 2`:
`batch_jobs`, `batch_items`) and raw JSON Garage result objects
(`artifacts/<api_key_hash>/<jobID>/item-%04d-%s.json`). Self-hosted Temporal
executes one workflow per accepted job (`HLLMBatchJobV3`, workflow ID
`hllm-batch-v3/<jobID>`, default task queue `harden-llm-batch-v3`) with a
bounded `<= 128` active item sliding window, `ContinueAsNew` below 4,000 history
events, native `workflow.NewTimer` delays for `job.Deadline` and explicit
pre-output `429` `Retry-After` refusals (up to 16 attempts), a 1-activity happy
path settling directly inside `ExecuteItem`, and idempotent `SettleItem`
reconciliation on crash or DB-settle error.

No prompt, response output, or credential is placed in Temporal histories or
structured logs. `/v1/jobs` does not write reference history. The canonical
interface is `api/openapi.yaml`. Storage scope comes from the matched bearer
token, never the request body.

## 2. Self-hosted configuration

Use the existing Agent Platform Temporal service and isolated HLLM database/role.
Configure the existing PostgreSQL and Garage settings plus these non-secret
environment variables on `harden-llm-gateway`:

```dotenv
HARDEN_LLM_BATCH_ENABLED=true
HARDEN_LLM_TEMPORAL_ADDRESS=temporal:7233
HARDEN_LLM_TEMPORAL_NAMESPACE=harden-llm-dev
HARDEN_LLM_BATCH_TASK_QUEUE=harden-llm-batch-v3
HARDEN_LLM_BATCH_POOL_ID=shared-cpa-account
HARDEN_LLM_BATCH_UPSTREAM=cpa
HARDEN_LLM_BATCH_CONCURRENCY=128
HARDEN_LLM_BATCH_BURST=200
HARDEN_LLM_BATCH_START_RATE=100
HARDEN_LLM_BATCH_MAX_START_RATE=200
HARDEN_LLM_BATCH_RECOVERY_JITTER_MS=0
HARDEN_LLM_BATCH_REFILL_ESTIMATE_MS=61000
HARDEN_LLM_BATCH_WINDOW_REQUESTS=200
HARDEN_LLM_BATCH_WINDOW_MS=61000
HARDEN_LLM_BATCH_JOB_TIMEOUT_SECONDS=7200
```

`HARDEN_LLM_BATCH_UPSTREAM` selects an existing `provider: cpa`,
`protocol: responses` connection. The feature is disabled unless
`HARDEN_LLM_BATCH_ENABLED=true`. Policy comes solely from `HARDEN_LLM_BATCH_*`
environment variables (there is no runtime DB policy table or CLI override).

Run the single backend image with:

```sh
harden-llm-gateway schema
harden-llm-gateway serve
```

`schema` preserves all reference tables (`credentials`, `profiles`,
`hidden_presets`, `drafts`, `cache_entries`, `history`, `request_tracking`) and
cuts batch tables cleanly to `hllm_batch_schema_version = 2` (`batch_jobs` and
`batch_items`). `serve` exposes HTTP/SSE and starts the embedded Temporal batch
worker when `HARDEN_LLM_BATCH_ENABLED=true`. The legacy `worker`, `batch-upgrade`,
and `batch-policy` subcommands and the separate `harden-llm-batch-worker`
container are retired.

For the root Compose deployment, explicitly add `deploy/batch/compose.yml`.
This overlay attaches `HARDEN_LLM_BATCH_*`, the external `batch-temporal`
network, and `stop_grace_period: 330s` (`300s` max batch budget + `30s`
drain/cleanup margin) directly to `harden-llm-gateway`. Base `docker-compose.yml`
sets `stop_grace_period: 195s` (`180s` max explicit synchronous run budget + `15s`
margin).

### 2.1. Production controller rollout and single-service cutover

Use `scripts/production-config.mjs` and the protected production descriptor
(`/home/kirill/.config/harden-llm/production.json`). The controller accepts
either the base two-file graph (`docker-compose.yml`,
`deploy/frontend/compose.frontend.yml`) or that graph followed by
`deploy/batch/compose.yml` with `harden-llm-gateway` only; descriptors naming
the retired `harden-llm-batch-worker` service are rejected.

One-time cutover from V2 to V3 on Shaman:

1. Drain active V2 batch workflows and stop/remove the retired
   `harden-llm-batch-worker` container before deploying the single-container
   release.
2. Update `/home/kirill/.config/harden-llm/production.json` to remove
   `harden-llm-batch-worker` from `services`, `serviceEnvironmentOverrides`, and
   `serviceImageOverrides`. Set `HARDEN_LLM_BATCH_TASK_QUEUE=harden-llm-batch-v3`
   in the protected production environment (or remove the override to accept the
   `harden-llm-batch-v3` default).
3. Run controller `check --services harden-llm-gateway --expected-release FULL_SOURCE_SHA`,
   review differences (expected: `environment`, `image`, `identity`,
   `stop-grace-period`, `networks`), and run
   `apply --services harden-llm-gateway --expected-release FULL_SOURCE_SHA`.
   The controller executes `gateway-schema` once before restarting
   `harden-llm-gateway` with native HTTP `--wait`.
4. Verify `/healthz`, `/readyz`, Prometheus scrapes of `hllm_cpa_gate_*`, and
   Temporal poller registration on `harden-llm-batch-v3` without running paid
   inference as an automatic smoke probe.

### 2.2. Admission controls and telemetry

`stateful/admission.Gate` enforces:

- **Concurrency (`128` default):** Active slots live in process memory alongside
  the sole outbound CPA HTTP transport. `defer lease.Release(outcome)` frees a
  slot via `sync.Once` with zero DB/RPC failure modes; an unreleased lease pins
  strictly 1 of 128 slots while 127 remain runnable.
- **Anchored window (`200` starts / `61s`):** Refunds credit only on confirmed
  same-window pre-output `429` refusals; failed or unconfirmed calls retain their
  credit.
- **AIMD & `Retry-After` single-probe cooldown:** Halves launch pace once per
  throttle episode, admits one probe after `Retry-After` (optionally padded by
  `HARDEN_LLM_BATCH_RECOVERY_JITTER_MS` `0..1000` ms), and fences pre-cooldown
  stragglers.
- **Account restriction pause:** Terminal `401`/`403`/billing/account responses
  latch in-memory `Paused = true` (`hllm_cpa_gate_paused == 1`). Fixing
  credentials and restarting `harden-llm-gateway` clears the pause; if restarted
  with invalid credentials, the next `401`/`403` immediately re-latches `Paused`.
- **Fairness:** Plain per-scope (`api_key_hash`) round-robin FIFO waiting across
  ordinary and batch callers.
- **Metrics & Alerts:** Exports `hllm_cpa_gate_active`,
  `hllm_cpa_gate_oldest_active_age_ms`, `hllm_cpa_gate_waiters`,
  `hllm_cpa_gate_cooling`, and `hllm_cpa_gate_paused`, paired with
  `deploy/prometheus/rules/harden-llm-cpa-gate.yaml`.

## 3. Submission, waiting, and results

Submit `POST /v1/jobs` with `Authorization: Bearer $HARDEN_LLM_TOKEN` and a
stable `Idempotency-Key` header:

```json
{
  "items": [
    {
      "custom_id": "task-0001",
      "request": {
        "model": "gpt-6-luna",
        "input": "Return the requested result.",
        "reasoning": {"effort": "low"}
      }
    }
  ]
}
```

`POST /v1/jobs` resolves `harden.timeout_ms` (`0 -> 300000`, valid `1..300000`)
before computing `input_digest` and returns `202` after Temporal accepts the
`HLLMBatchJobV3` workflow. Poll `status_url` (`GET /v1/jobs/{jobID}`) and stream
terminal NDJSON results from `result_url` (`GET /v1/jobs/{jobID}/result`) or via
`harden-llm-gateway wait-job` / `httpclient.Client`.
