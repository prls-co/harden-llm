# Issue #201 architectural decisions for single-egress CPA admission and Temporal batch jobs

**Finalized in plan v1.2 at `f11e9cd` (zero-legacy, direct-approach consolidation): `1B` (single 300 s batch budget everywhere, no legacy 900 s shim), `2B` (env-only `HARDEN_LLM_BATCH_*` policy + in-memory `Paused`, no `cpa_gate_control` DB table/polling), `3B` (`deadline_exceeded` + `attempts[0].code = "admission_timeout"` verified against `query-analytics` and `api/openapi.yaml`), `4A` (shared `SetWriteDeadline` + `195s`/`330s` drain), `5B` (direct `Acquire` + idempotent `defer lease.Release`, no watchdog goroutine), and `6B` (clean-cut schema v2 + single raw JSON Garage artifact format `item-%04d-%s.json`).** Incorporated into [single-egress-cpa-admission-and-temporal-jobs-plan.md](../plans/single-egress-cpa-admission-and-temporal-jobs-plan.md) v1.2 (which also unifies `stateful.Service` / `providers.Router` and `stateful.ClassifyDispatch` across HTTP and batch). The options below record the initial trade-offs evaluated at `f11e9cd`.

This decision record captures six low-confidence or contract-affecting choices uncovered while drafting [single-egress-cpa-admission-and-temporal-jobs-plan.md](../plans/single-egress-cpa-admission-and-temporal-jobs-plan.md) (`PLAN-HLLM-201-SINGLE-EGRESS-TEMPORAL`) for [Issue #201](https://github.com/prls-co/harden-llm/issues/201) at commit `f11e9cd`.

**Rubric & terminology legend:** *SSoT* means single source of truth—the component that owns a rule or piece of state. `Conf` is absolute evidence confidence rounded to the nearest 10%. Every other rubric (`Invest`, `Blast`, `Reversal`, `Fit`, `Reuse`, `Obs`, `Surface`, `Perf`) is a relative rank within the current question using lowercase roman numerals starting at `i` (highest on that axis: most investment, widest blast radius, hardest reversal, strongest architecture fit, highest reuse, clearest observability, smallest new surface, or strongest performance posture). `Blast:i` and `Reversal:i` indicate wider impact and harder rollback, not preference. `Perf:na` means performance does not meaningfully distinguish the options in local context.

### 1.1 Question

How should we reconcile the current 5–15 minute batch item generation budget (`300s` default, `900s` maximum) with merging `harden-llm-batch-worker` into a single `harden-llm-gateway` container for in-process CPA admission?

### 1.2 Context & clarification

- **Why this matters:** In the Dec 27–28 outage, `CPAAdmission.Execute` ([stateful/cpa_admission.go](../stateful/cpa_admission.go#L286-L295)) ran three sequential SQL writes (`MarkLocalStop`, `StageAttempt`, `SettleAttempt`) inside one 2-second cleanup timeout while discarding the first two errors. When `local_stopped_at` remained `NULL`, `PoolState.CanGrant` ([stateful/batch/pool_state.go](../stateful/batch/pool_state.go#L84-L99)) blocked all 128 CPA slots via `s.unresolved()` for 38 hours 49 minutes. Merging all CPA egress into one `harden-llm-gateway` process eliminates the multi-process PostgreSQL ledger and `PoolWorkflow` (`HLLMCPAPoolV2`) entirely by replacing them with an in-memory `admission.Gate`. However, merging the worker into the HTTP gateway creates a deploy-time drain conflict with long-running batch items.
- **Project impact:** Today `deploy/batch/compose.yml` runs a separate `harden-llm-batch-worker` container (`command: [worker]`, `stop_grace_period: 120s`, `runGatewayRuntime(..., workerOnly=true)` in [cmd/harden-llm-gateway/server.go](../cmd/harden-llm-gateway/server.go#L34-L132)). Retiring that container also affects `/home/kirill/.config/harden-llm/production.json`, `BATCH_WORKER_SERVICE` in [scripts/production-config.mjs](../scripts/production-config.mjs#L36), and `TestBatchOverlayReusesGatewayEffectsAndPrivateTemporal` in [internal/deploytest/compose_caddy_test.go](../internal/deploytest/compose_caddy_test.go#L59-L90).
- **Terminology:**
  - *Single-egress architecture*: One OS process (`harden-llm-gateway`) owns all outbound CPA HTTP traffic—both ordinary synchronous requests (`/v1/*`, `/api/v1/run`) and embedded Temporal batch activities—gated by one in-memory `admission.Gate`.
  - *Generation budget*: Per-item upstream execution timeout validated in `createJob` ([internal/gateway/httpapi/jobs.go](../internal/gateway/httpapi/jobs.go#L97-L105)) using constants from [stateful/batch/budget.go](../stateful/batch/budget.go#L9-L10).
  - *`stop_grace_period`*: Docker Compose's SIGTERM-to-SIGKILL grace window before killing in-flight work on container replacement ([docker-compose.yml](../docker-compose.yml#L73), [deploy/batch/compose.yml](../deploy/batch/compose.yml#L42)). If SIGKILL interrupts an in-flight CPA request, the attempt becomes `execution_unconfirmed` and cannot be safely replayed.
  - *1-of-128 blast-radius isolation*: An unconfirmed or stalled request pins only its own 1 CPA slot rather than stalling all 128 pool slots (unlike `PoolState.unresolved()` today).

```go
// stateful/batch/budget.go:8-10
const LegacyGenerationBudget = 180 * time.Second
const DefaultGenerationBudget = 300 * time.Second
const MaximumGenerationBudget = 900 * time.Second
```

### 1.3 Options

- `Option A`: Keep separate `harden-llm-batch-worker` and `harden-llm-gateway` containers with sharded per-permit Temporal workflows for 1-of-128 isolation
  - **Rubrics**: `Conf:80% | Invest:i | Blast:iii | Reversal:iii | Fit:i | Reuse:iii | Obs:i | Surface:iii | Perf:ii`
  - **Approach**: Retain the two-container Compose topology and existing `900s` batch generation budget. Replace the global `PoolState.unresolved()` gate with per-permit/sharded admission coordination so an unstopped attempt holds only 1 of 128 slots and gateway deploys never disturb long-running batch worker containers.
  - **Example**: Deploying a frontend or HTTP-only change restarts `harden-llm-gateway` (`stop_grace_period: 195s`) while `harden-llm-batch-worker` keeps running 12-minute `gpt-6-luna` items uninterrupted.
  - **Architecture**: Preserves [deploy/batch/compose.yml](../deploy/batch/compose.yml), `BATCH_WORKER_SERVICE` in [scripts/production-config.mjs](../scripts/production-config.mjs#L36), and [internal/deploytest/compose_caddy_test.go](../internal/deploytest/compose_caddy_test.go#L59-L90). Keeps cross-process coordination in Temporal + PostgreSQL.
  - **SSoT**: PostgreSQL `batch_attempts` + Temporal workflow state remain the cross-process SSoT for CPA slot ownership across the two containers.
  - **System limits**: 128 concurrent CPA slots, 200-request/61s sliding window (`batch.DefaultPolicy()`), 900s max batch item budget. Actual production p95/p99 `gpt-6-luna` batch item duration and gateway deploy frequency during active batch jobs: Unknown - not available in local context.
  - **Trade-offs**: Zero deploy-time interruption of 15-minute batch items and no breaking change to `/v1/jobs` budgets or production descriptors, at the cost of keeping the multi-process distributed admission state machine, PostgreSQL coordination ledger, and two-container deploy surface that Issue #201 aims to simplify.

- `Option B`: Merge `harden-llm-batch-worker` into `harden-llm-gateway`, lower `MaximumGenerationBudget` to `300s`, and set `stop_grace_period: 330s`
  - **Rubrics**: `Conf:70% | Invest:ii | Blast:i | Reversal:i | Fit:ii | Reuse:i | Obs:ii | Surface:i | Perf:i`
  - **Approach**: Embed the Temporal batch worker inside `harden-llm-gateway` so one in-memory `admission.Gate` governs all CPA traffic. Reduce `MaximumGenerationBudget` from `900s` to `300s` (matching `DefaultGenerationBudget`), raise gateway `stop_grace_period` to `330s` (`300s` budget + `30s` shutdown/heartbeat margin), and retire `harden-llm-batch-worker`.
  - **Example**: On `SIGTERM`, `harden-llm-gateway` flips `/readyz` false, stops polling new Temporal activity tasks, drains in-flight synchronous (`<=180s`) and batch (`<=300s`) CPA calls to completion within `330s`, and exits cleanly with zero `SIGKILL`-induced `execution_unconfirmed` items.
  - **Architecture**: Removes the `worker` subcommand runtime split, retires `harden-llm-batch-worker` from [deploy/batch/compose.yml](../deploy/batch/compose.yml), updates [scripts/production-config.mjs](../scripts/production-config.mjs#L36) and `/home/kirill/.config/harden-llm/production.json`, and updates `createJob` ([internal/gateway/httpapi/jobs.go](../internal/gateway/httpapi/jobs.go#L97-L105)) to cap `harden.timeout_ms` at `300000`.
  - **SSoT**: One in-process `admission.Gate` is the single SSoT for active CPA slots, sliding-window starts, and adaptive cooldown across both synchronous HTTP and Temporal batch items.
  - **System limits**: 128 concurrent CPA slots, 200-request/61s window, `300s` max batch item budget, `330s` worst-case graceful deploy drain (`O(1)` memory per slot). Whether any real `gpt-6-luna` batch caller relies on `timeout_ms` between `300001` and `900000`: Unknown - not available in local context.
  - **Trade-offs**: Achieves the simplest single-egress architecture with deterministic SIGKILL-free graceful deploys, at the cost of a breaking reduction of `/v1/jobs` max `harden.timeout_ms` from `900s` to `300s`, a worst-case `5.5`-minute deploy wait when batch items are active, and a one-time production descriptor update.

- `Option C`: Merge `harden-llm-batch-worker` into `harden-llm-gateway`, keep `MaximumGenerationBudget` at `900s`, and use `stop_grace_period: 210s` with manual pre-deploy drain
  - **Rubrics**: `Conf:60% | Invest:iii | Blast:ii | Reversal:ii | Fit:iii | Reuse:ii | Obs:iii | Surface:ii | Perf:iii`
  - **Approach**: Embed the worker in `harden-llm-gateway` using the same in-memory `admission.Gate`, keep `MaximumGenerationBudget = 900s`, set `stop_grace_period: 210s` (covering synchronous `180s` runs plus margin), and rely on operators checking that no long-running batch job is active before deploying.
  - **Example**: Routine deploys complete within `210s`, but deploying while a 10-minute batch item is mid-stream causes Docker to `SIGKILL` the container at `210s`, leaving that item `execution_unconfirmed` (non-replayable).
  - **Architecture**: Same single-container runtime and production descriptor changes as Option B, without modifying `stateful/batch/budget.go` or `jobs.go` validation.
  - **SSoT**: One in-process `admission.Gate` owns slot state; deploy safety is split between Compose's `210s` grace timer and operator discipline.
  - **System limits**: 128 concurrent CPA slots, `900s` max batch item budget, `210s` hard container kill ceiling (`690s` uncovered window). Actual frequency of deploys overlapping active batch jobs: Unknown - not available in local context.
  - **Trade-offs**: Preserves the `900s` API limit without making every deploy potentially wait `930s`, but violates fail-fast/data-integrity guarantees because an accidental deploy during an active batch reliably produces unconfirmed paid inference.

### 1.4 Recommendation

**Recommend `1B`.** Under the decision precedence (Correctness & Data Integrity > Simplicity/YAGNI > Observability/Fail-Fast), `1B` eliminates the entire multi-process coordination class of outages while guaranteeing that `SIGTERM` drains every in-flight batch item without `SIGKILL`-induced `execution_unconfirmed` loss. If you have active batch workloads that genuinely require `300s–900s` per item and cannot tolerate a `330s` deploy drain, choose **`1A`** instead of `1C`.

### 2.1 Question

Once `PoolWorkflow` is removed, should account-level pauses (triggered by CPA `401`/`403`/billing/policy errors) and runtime policy overrides (`batch-policy` / `batch-resume`) persist in PostgreSQL across container restarts, or become ephemeral in-memory state configured solely via environment variables?

### 2.2 Context & clarification

- **Why this matters:** Today, `PoolWorkflow` stores `Controller.Paused` ([stateful/batch/controller.go](../stateful/batch/controller.go#L44)) durably in Temporal event history. Whenever `classifyAttemptError` ([stateful/batch/activities.go](../stateful/batch/activities.go#L216-L247)) sees a terminal account/auth/billing error, `Controller.Complete` sets `Paused = true`, blocking all further dispatches until an operator explicitly resolves the account issue and resumes the pool. Separately, `runBatchPolicy` ([cmd/harden-llm-gateway/batch.go](../cmd/harden-llm-gateway/batch.go#L150-L169)) is a one-shot CLI subcommand that currently signals `hllm-cpa-pool-v1/<poolID>` in Temporal. If `admission.Gate` lives strictly in gateway RAM with no durable control backing, a container restart clears `Paused` (immediately resuming traffic against a deactivated/billing-locked CPA account) and a separate one-shot CLI process has no way to signal the live gateway.
- **Project impact:** Determines whether `gateway-schema` adds a single-row control table, whether `harden-llm-gateway batch-policy` (and a new `batch-resume` subcommand) remain operational, and how operators stop/resume CPA egress during billing or credential incidents.
- **Terminology:**
  - *Account-level pause*: `Controller.Paused = true` triggered when `classifyAttemptError` returns `kind = "policy"` for HTTP `401`, `403`, `account_deactivated`, `policy_violation`, `insufficient_quota`, `billing_hard_limit_reached`, `billing_not_active`, or `auth_unavailable` without `Retry-After`.
  - *Cooldown*: Temporary rate-limit backoff (`Controller.Cooling`, `Controller.NextEligible`) triggered by `429` / `rate_limit_exceeded` / `model_cooldown`; unlike `Paused`, transient cooldown auto-recovers via single-request probes and is safe to keep in memory.
  - *`cpa_gate_control`*: Proposed 1-row-per-`pool_id` PostgreSQL table holding `paused`, `pause_reason`, `paused_at`, `policy_json`, and `updated_at`.

```go
// stateful/batch/activities.go:234-240
switch {
case status == 401 || status == 403 || code == "account_deactivated" || code == "policy_violation" || code == "insufficient_quota" || code == "billing_hard_limit_reached" || code == "billing_not_active":
    kind = "policy"
case code == "auth_unavailable" && p.RetryAfter <= 0:
    kind = "policy"
case status == 429 || code == "rate_limit_exceeded" || code == "model_cooldown" || code == "auth_unavailable":
    kind = "rejected"
}
```

### 2.3 Options

- `Option A`: Persist `Paused` and runtime policy overrides in a 1-row PostgreSQL `cpa_gate_control` table
  - **Rubrics**: `Conf:80% | Invest:i | Blast:i | Reversal:i | Fit:i | Reuse:ii | Obs:i | Surface:ii | Perf:ii`
  - **Approach**: Store per-pool durable control state (`paused`, `pause_reason`, `paused_at`, optional `policy` override) in a single PostgreSQL row loaded at gateway startup, written immediately when `admission.Gate` observes a `policy` error, and polled on a lightweight interval (e.g., 2s) or `LISTEN/NOTIFY`. Keep `harden-llm-gateway batch-policy` and add `harden-llm-gateway batch-resume` writing directly to this row. Keep active slots, window counts, and transient `429` cooldown purely in memory.
  - **Example**: CPA returns `403 insufficient_quota` -> `admission.Gate` sets `paused = true` in RAM and updates `cpa_gate_control`. Even if `harden-llm-gateway` restarts or redeploys, it boots paused until the operator fixes billing and runs `harden-llm-gateway batch-resume`.
  - **Architecture**: Reuses the gateway's existing PostgreSQL pool (`openReferencePool` in [cmd/harden-llm-gateway/server.go](../cmd/harden-llm-gateway/server.go#L67)) and preserves the existing `batch-policy` operator entrypoint ([cmd/harden-llm-gateway/batch.go](../cmd/harden-llm-gateway/batch.go#L150-L169)) without needing Temporal workflows or an internal HTTP admin port.
  - **SSoT**: `cpa_gate_control` is the SSoT for durable pause status and operator policy overrides; in-memory `admission.Gate` is the SSoT for live slot leases, sliding-window pacing, and transient cooldown.
  - **System limits**: 1 row per `pool_id` (`O(1)` storage); 1 primary-key lookup every 2s plus 1 write on rare pause/policy transitions. If PostgreSQL is briefly unreachable during a poll, the gateway retains its last known in-memory pause/policy state and logs a structured warning. Upstream CPA penalty behavior for hammering a `401`/`403` account across restarts: Unknown - not available in local context.
  - **Trade-offs**: Prevents restart storms against broken/suspended CPA credentials and keeps live operator pause/resume/tuning without container restarts, at the cost of one tiny control table and a 2-second poll goroutine (~100 lines of Go).

- `Option B`: Keep `Paused` purely in memory and configure policy strictly via `HARDEN_LLM_BATCH_*` environment variables (retire `batch-policy` CLI)
  - **Rubrics**: `Conf:70% | Invest:ii | Blast:ii | Reversal:ii | Fit:ii | Reuse:i | Obs:ii | Surface:i | Perf:i`
  - **Approach**: Hold `Paused` only in RAM inside `admission.Gate`, retire `harden-llm-gateway batch-policy` completely, and require a container restart (with updated env vars in the host `.env` / Compose config) to either adjust admission limits or clear a `Paused` state.
  - **Example**: CPA returns `403` -> `admission.Gate` pauses in memory and logs an error; to resume after fixing billing, the operator restarts `harden-llm-gateway`. Conversely, an unrelated OOM restart or deploy automatically clears `Paused` and sends traffic again before the operator fixes the account.
  - **Architecture**: Zero new PostgreSQL tables and zero CLI control code; `loadBatchSettings` ([cmd/harden-llm-gateway/batch.go](../cmd/harden-llm-gateway/batch.go#L33-L108)) remains the sole configuration loader.
  - **SSoT**: Container environment (`HARDEN_LLM_BATCH_*`) is the SSoT for policy; in-memory `admission.Gate` holds ephemeral runtime pause state.
  - **System limits**: Zero database I/O (`O(1)` memory). Upstream CPA account lockout or penalty rules on repeated `401`/`403` retries after restart: Unknown - not available in local context.
  - **Trade-offs**: Smallest code and database surface, but loses restart safety on billing/auth lockouts and forces a full gateway restart (disrupting active SSE/batch traffic) to change a concurrency/rate knob or clear a pause.

### 2.4 Recommendation

**Recommend `2A`.** Under Security & Data Integrity and Observability/Fail-Fast, a 1-row `cpa_gate_control` table preserves restart-durable fail-stop protection against `401`/`403`/billing incidents and retains non-disruptive `batch-policy` / `batch-resume` CLI operations without reintroducing any distributed slot-lease state.

### 3.1 Question

When an ordinary `/api/v1/run` request expires while waiting in the in-memory `admission.Gate` queue (before any upstream CPA call begins), should `/api/v1/run` return a new top-level `RunError.Code = "admission_timeout"` or keep `RunError.Code = "deadline_exceeded"` with `StopReason = "admission_timeout"` and `ProviderInvoked = false`? Also, may I inspect `/home/kirill/p/query-analytics` read-only before finalizing P02?

### 3.2 Context & clarification

- **Why this matters:** Today, `CPAAdmission.begin` ([stateful/cpa_admission.go](../stateful/cpa_admission.go#L194-L241)) returns `ctx.Err()` (`context.DeadlineExceeded`) when a request's deadline expires while waiting for a CPA slot before entering native execution. `ProjectRunError` ([stateful/run.go](../stateful/run.go#L254-L283)) maps `context.DeadlineExceeded` to `RunError{Code: "deadline_exceeded"}`. In the Go SDK client, `readRunStream` ([httpclient/stream.go](../httpclient/stream.go#L150-L162)) maps `problem.Code == "execution_unconfirmed"` to `*httpclient.UnknownOutcomeError` and every other `run.failed` code to `*httpclient.RunFailure{Problem, Evidence}`, where `Evidence.ProviderInvoked == false` proves no upstream call happened.
- **Project impact:** Changing `RunError.Code` from `"deadline_exceeded"` to `"admission_timeout"` changes the wire-level `ReferenceError.code` in `api/openapi.yaml` and any downstream consumer branching on `RunFailure.Problem.Code`. In particular, `/home/kirill/p/query-analytics` (outside the active `/home/kirill/p/harden-llm` workspace) has tests such as `TestHardenAdmissionDeadline` and `TestHardenDeadlineFailureRetainsCauseAndDispatchWithoutReplay` whose exact `Problem.Code` assertions have not been verified in this session.
- **Terminology:**
  - *Pre-dispatch queue expiry*: Request context deadline fires while waiting in `admission.Gate.Acquire`, before `e.next.Execute` sends any bytes to CPA (`ProviderInvoked = false`, `ProviderAttemptCount = 0`).
  - *`ProjectRunError`*: Canonical error mapper in [stateful/run.go](../stateful/run.go#L254-L283) converting internal errors into public `RunError` payloads for `/api/v1/run` JSON and SSE `run.failed` frames.
  - *`RunFailure` vs `UnknownOutcomeError`*: Distinct error types returned by `httpclient` ([httpclient/stream.go](../httpclient/stream.go#L156-L161)) separating safe-to-inspect definite failures (including pre-dispatch expiry) from ambiguous post-dispatch outcomes (`execution_unconfirmed`).

```go
// stateful/run.go:275-281
if errors.Is(err, context.DeadlineExceeded) {
    return &RunError{Code: "deadline_exceeded", Message: "The execution deadline expired."}
}
if errors.Is(err, context.Canceled) {
    return &RunError{Code: "canceled", Message: "The caller canceled execution."}
}
```

### 3.3 Options

- `Option A`: Introduce top-level `RunError.Code = "admission_timeout"` on `/api/v1/run` and update `api/openapi.yaml` and downstream consumers
  - **Rubrics**: `Conf:60% | Invest:i | Blast:i | Reversal:i | Fit:ii | Reuse:i | Obs:i | Surface:ii | Perf:na`
  - **Approach**: Define a typed sentinel error from `admission.Gate.Acquire` on queue deadline expiry, map it in `ProjectRunError` to `RunError{Code: "admission_timeout"}`, document it in `api/openapi.yaml`, and update downstream consumers (`httpclient`, `query-analytics`, Phoenix UI error copy) to recognize `"admission_timeout"` as a safe, non-dispatched failure.
  - **Example**: Caller receives SSE `run.failed` with `error.code = "admission_timeout"` and `result.providerInvoked = false`, distinguishing queue congestion from provider execution timeouts at the top-level error code without inspecting `StopReason`.
  - **Architecture**: Extends `ProjectRunError` ([stateful/run.go](../stateful/run.go#L254)), `referenceErrorStatus` ([internal/gateway/httpapi/reference.go](../internal/gateway/httpapi/reference.go#L428)), and `api/openapi.yaml`.
  - **SSoT**: `RunError.Code` directly encodes the admission-vs-execution deadline distinction in the OpenAPI error schema.
  - **System limits**: Zero runtime overhead (`O(1)` error type check). Exact downstream consumer assertions across `/home/kirill/p/query-analytics` and any other PRLS repos: Unknown - not available in local context.
  - **Trade-offs**: Gives callers and metrics an unmistakable top-level code for admission queue exhaustion, but introduces a breaking API change for any consumer that checks `Problem.Code == "deadline_exceeded"` until coordinated cross-repo updates land.

- `Option B`: Keep `RunError.Code = "deadline_exceeded"` with `RecordedRunOutput.StopReason = "admission_timeout"` and `ProviderInvoked = false` (and verify `/home/kirill/p/query-analytics` read-only)
  - **Rubrics**: `Conf:80% | Invest:ii | Blast:ii | Reversal:ii | Fit:i | Reuse:ii | Obs:ii | Surface:i | Perf:na`
  - **Approach**: Continue returning `context.DeadlineExceeded` from `admission.Gate.Acquire` so `ProjectRunError` emits `RunError.Code = "deadline_exceeded"` unchanged, while recording `StopReason = "admission_timeout"`, `ProviderInvoked = false`, and structured gateway log attributes (`admission_outcome="queue_deadline_exceeded"`) to distinguish pre-dispatch queue timeouts from provider timeouts. Verify `query-analytics` expectations read-only before P02 implementation.
  - **Example**: Caller receives `*httpclient.RunFailure` with `Problem.Code == "deadline_exceeded"`, `Evidence.ProviderInvoked == false`, and `Result.StopReason == "admission_timeout"`; existing `query-analytics` retry/classification logic continues working without breaking changes.
  - **Architecture**: Fits `ProjectRunError` ([stateful/run.go](../stateful/run.go#L275-L277)) and `readRunStream` ([httpclient/stream.go](../httpclient/stream.go#L156-L161)) with zero OpenAPI breaking changes.
  - **SSoT**: `ProjectRunError` stays the single error-code projector; `RecordedRunOutput.StopReason` + `ProviderInvoked` remain the SSoT for why execution stopped and whether upstream inference began.
  - **System limits**: Zero runtime overhead (`O(1)`). Exact `Problem.Code` assertions in `/home/kirill/p/query-analytics`: Unknown - not available in local context.
  - **Trade-offs**: Backwards-compatible across all existing `/api/v1/run` consumers with minimal API surface, at the cost of requiring callers that want queue-vs-provider timeout separation to inspect `StopReason` or `ProviderInvoked` in addition to `Problem.Code`.

### 3.4 Recommendation

**Recommend `3B` plus permission to inspect `/home/kirill/p/query-analytics` read-only.** Under Correctness & Verified Local Context and Architecture Fit, preserving `RunError.Code = "deadline_exceeded"` with `StopReason = "admission_timeout"` and `ProviderInvoked = false` keeps the existing `ProjectRunError` and `httpclient` wire contract intact without guessing at unverified downstream assertions. If read-only inspection shows `query-analytics` already expects or benefits from `"admission_timeout"`, we can cleanly opt into `3A`.

### 4.1 Question

How should we resolve the mismatch where `http.Server.WriteTimeout` is hardcoded to `75s` in `cmd/harden-llm-gateway/server.go:163` while ordinary `/v1/responses` and `/v1/chat/completions` endpoints accept `harden.timeout_ms` up to `HARDEN_LLM_MAX_RUN_DURATION_MS` (`180000` ms)?

### 4.2 Context & clarification

- **Why this matters:** Commit `f11e9cd` raised `runbudget.MaximumRunDuration` to `180 * time.Second` ([internal/runbudget/budget.go](../internal/runbudget/budget.go#L9)) and added `http.NewResponseController(w).SetWriteDeadline(time.Now().Add(duration + runbudget.TransportMargin))` **only** inside `referenceRun` ([internal/gateway/httpapi/reference.go](../internal/gateway/httpapi/reference.go#L397-L404)). Meanwhile, `/v1/responses` and `/v1/chat/completions` compute `api.executionTimeout(timeoutMS)` ([internal/gateway/httpapi/request_tracking.go](../internal/gateway/httpapi/request_tracking.go#L67-L72) and [internal/gateway/httpapi/handlers.go](../internal/gateway/httpapi/handlers.go#L379-L388)) up to `api.maxRunDuration` (`180s`), **without** extending the response write deadline. Under `HARDEN_LLM_MAX_RUN_DURATION_MS=180000`, any `/v1/responses` or `/v1/chat/completions` call that waits in CPA admission plus executes for more than `75s` gets its TCP socket closed mid-flight by Go's `http.Server.WriteTimeout`, causing client disconnects and orphaned/unconfirmed responses. In addition, base [docker-compose.yml](../docker-compose.yml#L73) still sets `stop_grace_period: 70s`, shorter than a `180s` synchronous run.
- **Project impact:** Directly affects long-running synchronous CPA callers (especially when combining CPA queue wait + reasoning latency under a single `180s` budget) and container shutdown behavior in non-batch deployments.
- **Terminology:**
  - *`http.Server.WriteTimeout`*: Go `net/http` server-wide socket write deadline currently hardcoded to `75 * time.Second` in [cmd/harden-llm-gateway/server.go](../cmd/harden-llm-gateway/server.go#L163).
  - *`ResponseController.SetWriteDeadline`*: Go stdlib per-request deadline extension used in `referenceRun` ([internal/gateway/httpapi/reference.go](../internal/gateway/httpapi/reference.go#L400)) with `runbudget.TransportMargin` (`15s`).
  - *`executionTimeout`*: Ordinary `/v1` budget calculation in [internal/gateway/httpapi/request_tracking.go](../internal/gateway/httpapi/request_tracking.go#L67-L72) capping caller `harden.timeout_ms` at `api.maxRunDuration`.

```go
// cmd/harden-llm-gateway/server.go:161-165
server := &http.Server{
    Handler: api.Handler(), ReadHeaderTimeout: httpReadHeaderTimeout,
    ReadTimeout: httpReadTimeout, WriteTimeout: 75 * time.Second,
    IdleTimeout: httpIdleTimeout, MaxHeaderBytes: httpMaxHeaderBytes,
```

```go
// internal/gateway/httpapi/reference.go:399-403 (present only on /api/v1/run)
if duration > runbudget.Default {
    if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(duration + runbudget.TransportMargin)); err != nil {
        writeReferenceFailure(w, http.StatusServiceUnavailable, &stateful.RunError{Code: "unavailable", Message: "Unable to set the response deadline."})
        return
    }
}
```

### 4.3 Options

- `Option A`: Extend `ResponseController.SetWriteDeadline` across `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` via one shared helper, and align base `docker-compose.yml` `stop_grace_period` to `195s`
  - **Rubrics**: `Conf:80% | Invest:i | Blast:i | Reversal:ii | Fit:i | Reuse:i | Obs:ii | Surface:i | Perf:na`
  - **Approach**: Extract the `duration > runbudget.Default` -> `http.NewResponseController(w).SetWriteDeadline(time.Now().Add(duration + runbudget.TransportMargin))` guard from `referenceRun` into a shared `httpapi` helper invoked by `/v1/responses`, `/v1/chat/completions`, and `/api/v1/run` before admission/execution begins. Raise base `docker-compose.yml` `stop_grace_period` from `70s` to `195s` (`180s` max run + `15s` margin; overridden by `330s` in the batch overlay if Option `1B` is chosen).
  - **Example**: A `/v1/responses` call with `harden.timeout_ms: 150000` extends its write deadline to `165s` before acquiring a CPA slot; if the underlying transport refuses `SetWriteDeadline`, it fails fast with `503 unavailable` before starting paid inference.
  - **Architecture**: Unifies `handlers.go`, `request_tracking.go`, and `reference.go` around `internal/runbudget` (`Default = 60s`, `MaximumRunDuration = 180s`, `TransportMargin = 15s`) while keeping the `75s` server default for ordinary metadata/health/60s routes.
  - **SSoT**: `internal/runbudget` plus one shared `httpapi` deadline helper is the SSoT for synchronous execution and HTTP transport deadlines across all gateway inference routes.
  - **System limits**: Max synchronous request duration `180s`, max HTTP write deadline `195s`, base Compose graceful stop `195s`. Reverse-proxy (`caddy-shared`) upstream read/write timeout settings on Shaman: Unknown - not available in local context.
  - **Trade-offs**: Fixes a latent bug where extended `/v1` calls silently sever at `75s`, with one uniform rule across all synchronous routes; requires verifying that Caddy upstream timeouts also permit `195s` responses.

- `Option B`: Cap `/v1/responses` and `/v1/chat/completions` `harden.timeout_ms` at `60000` ms (`runbudget.Default`) with `400 invalid_request`, reserving `180000` ms solely for `/api/v1/run` and `/v1/jobs`
  - **Rubrics**: `Conf:80% | Invest:ii | Blast:ii | Reversal:i | Fit:ii | Reuse:ii | Obs:i | Surface:ii | Perf:na`
  - **Approach**: Enforce `timeout_ms <= 60000` at ingress on `/v1/responses` and `/v1/chat/completions` (returning `400 invalid_request` if higher), leaving `http.Server.WriteTimeout: 75s` safely above every `/v1` call and restricting `>60s` execution exclusively to `/api/v1/run` and `/v1/jobs`.
  - **Example**: A `/v1/responses` request passing `harden.timeout_ms: 120000` is rejected immediately with `400 invalid_request` before touching CPA admission, steering long-running callers to `/api/v1/run` or `/v1/jobs`.
  - **Architecture**: Leaves `server.go:163` and `reference.go:400` untouched, but splits the timeout ceiling between `executionTimeout` ([internal/gateway/httpapi/request_tracking.go](../internal/gateway/httpapi/request_tracking.go#L67-L72)) and `runbudget.Reference` ([internal/runbudget/budget.go](../internal/runbudget/budget.go#L17-L24)).
  - **SSoT**: `runbudget.Default` (`60s`) governs `/v1/*`; `runbudget.MaximumRunDuration` (`180s`) governs `/api/v1/run`.
  - **System limits**: `60s` max on `/v1/*`, `75s` server write timeout, `180s` max on `/api/v1/run`. Whether any existing `/v1/responses` or `/v1/chat/completions` caller currently passes `harden.timeout_ms > 60000`: Unknown - not available in local context.
  - **Trade-offs**: Fails fast at ingress with zero risk of silent `75s` socket drops and keeps non-batch `stop_grace_period` short, but breaks any OpenAI-compatible `/v1` client that expects `HARDEN_LLM_MAX_RUN_DURATION_MS=180000` to apply across `/v1/responses` as well as `/api/v1/run`.

### 4.4 Recommendation

**Recommend `4A`.** Under Correctness, Architecture Fit, and DRY, `API.executionTimeout` already honors `api.maxRunDuration` up to `180s`; applying the exact same `ResponseController.SetWriteDeadline` guard used in `reference.go:400` across `/v1/responses` and `/v1/chat/completions` fixes a real latent `75s` socket-truncation bug with one shared helper and no surprise route divergence.

### 5.1 Question

Inside the single-egress `admission.Gate`, should canceled or timed-out CPA dispatches use a bounded post-cancel transport watchdog (`5s` grace) with explicit `DetachUnstopped` / `ConfirmStopped` slot pinning, or rely solely on synchronous Go `net/http` context cancellation with `defer lease.Release()`?

### 5.2 Context & clarification

- **Why this matters:** In the single-process model, a `Lease` acquired from `admission.Gate` naturally stays occupied while `e.next.Execute(ctx, op)` is running, so a hung HTTP request already cannot leak its slot or block the other 127 slots. The subtle case happens **after** the request context expires (`ctx.Done()`): Go's `net/http` transport normally aborts and returns promptly on context cancellation, allowing the handler to send a terminal `execution_unconfirmed` SSE event or JSON response within `runbudget.TransportMargin` (`15s`). However, if TLS/socket teardown or `resp.Body.Close()` stalls (e.g., broken peer or kernel TCP retransmit stall), a purely synchronous `Execute` call blocks the HTTP handler past `TransportMargin` and `WriteTimeout`, preventing the caller from receiving `execution_unconfirmed` and `x-should-retry: false`.
- **Project impact:** Decides the exact `admission.Lease` API surface and whether `admissionExecutor.Execute` spawns a guarded execution goroutine when dispatching to CPA.
- **Terminology:**
  - *Local stop confirmation*: Positive proof that the local HTTP call has exited and can no longer emit/receive upstream bytes (`stopped = true` in [stateful/cpa_admission.go](../stateful/cpa_admission.go#L257-L363)).
  - *`DetachUnstopped` / `ConfirmStopped`*: Proposed `admission.Lease` transitions where the HTTP handler detaches after a `5s` post-cancel grace wait so it can immediately write `execution_unconfirmed`, while the detached goroutine keeps **only that 1 slot** occupied (`cpa_gate_unstopped_slots`) until `e.next.Execute` actually returns and calls `ConfirmStopped()`.
  - *Synchronous `defer lease.Release()`*: Calling `e.next.Execute(ctx, op)` directly on the request goroutine and releasing the slot only when `Execute` returns.

### 5.3 Options

- `Option A`: Add a bounded `5s` post-cancel watchdog with `Lease.DetachUnstopped()` and `ConfirmStopped()` single-slot pinning
  - **Rubrics**: `Conf:80% | Invest:i | Blast:i | Reversal:i | Fit:i | Reuse:i | Obs:i | Surface:ii | Perf:i`
  - **Approach**: Run `e.next.Execute(ctx, op)` under a guarded helper. On normal completion (or transport return within `5s` of `ctx.Done()`), the helper reports the outcome and calls `lease.Release()`. If `ctx.Done()` fires and `Execute` still has not returned after `5s`, the helper calls `lease.DetachUnstopped()` (keeping that 1 of 128 slots occupied, incrementing `cpa_gate_unstopped_slots`, and logging a structured warning) and returns `execution_unconfirmed` immediately so the HTTP/SSE handler delivers a clean terminal response within `runbudget.TransportMargin`. When the background call eventually exits, it calls `lease.ConfirmStopped()` to free that 1 slot.
  - **Example**: A `60s` `/api/v1/run` call hangs inside `Body.Close()` after `t=60s`. At `t=65s` (well inside the `75s` `WriteTimeout`), the gateway sends SSE `run.failed` (`code: "execution_unconfirmed"`, `x-should-retry: false`) to the caller while pinning only slot #17 of 128 until the socket closes at `t=92s`.
  - **Architecture**: Encapsulates the active -> detached-unstopped -> stopped lifecycle as an explicit FSM inside `stateful/admission` reusable by both ordinary HTTP (`stateful/cpa_admission.go`) and Temporal batch activities (`stateful/batch`).
  - **SSoT**: `admission.Gate` is the single SSoT for both active leases and detached-unstopped slot counts (`active + unstopped <= Concurrency`).
  - **System limits**: Bounded to at most 128 concurrent CPA goroutines (strictly capped by `Concurrency = 128` since a detached call still holds its slot—zero unbounded goroutine growth); `5s` max post-cancel caller wait (`< 15s` `TransportMargin`). Measured frequency of Go `net/http` `Body.Close()` stalls exceeding `5s` against CPA in production: Unknown - not available in local context.
  - **Trade-offs**: Guarantees both 1-of-128 slot conservation and timely `execution_unconfirmed` terminal delivery even under pathological TCP stalls, with bounded goroutine count; adds ~40 lines of goroutine/FSM code and one extra Prometheus/OTel gauge.

- `Option B`: Pure synchronous `defer lease.Release()` relying on Go `net/http` context cancellation
  - **Rubrics**: `Conf:80% | Invest:ii | Blast:ii | Reversal:ii | Fit:ii | Reuse:ii | Obs:ii | Surface:i | Perf:ii`
  - **Approach**: Call `e.next.Execute(ctx, op)` synchronously on the request/activity goroutine after `admission.Gate.Acquire`, with `defer lease.Release()` freeing the slot when `Execute` returns. Rely on Go's `http.Transport` context cancellation to return promptly.
  - **Example**: When `ctx` expires at `t=60s`, `net/http` aborts the request and returns `context.DeadlineExceeded`; `Execute` classifies it as `execution_unconfirmed` and `defer lease.Release()` frees the slot. If `Body.Close()` stalls past `t=75s`, the client sees an abrupt socket close (`UnknownOutcomeError` on stream EOF) instead of a structured `run.failed` frame.
  - **Architecture**: Minimal `admission.Gate` interface (`Acquire` + `Release` only) with zero extra goroutines per CPA call.
  - **SSoT**: Call-stack ownership (`defer lease.Release()`) is the SSoT for slot lifetime.
  - **System limits**: Zero extra goroutines (`O(1)` per request); worst-case handler response delay is bounded only by OS/transport socket teardown and `http.Server.WriteTimeout`. Measured frequency of `net/http` teardown stalls >`5s` against CPA: Unknown - not available in local context.
  - **Trade-offs**: Simplest possible code and smallest `admission.Lease` API surface; still preserves 1-of-128 slot isolation (a stalled call holds only its own slot), but sacrifices guaranteed structured `execution_unconfirmed` delivery and explicit `unstopped_slots` visibility if a transport close ever stalls.

### 5.4 Recommendation

**Recommend `5A`.** Under Correctness, Explicit State Machines, and Observability/Fail-Fast, `5A` keeps goroutines strictly bounded by `Concurrency` (`<=128`), ensures callers reliably receive structured `execution_unconfirmed` + `x-should-retry: false` frames inside `runbudget.TransportMargin` (`15s`), and surfaces stalled transports directly via `cpa_gate_unstopped_slots`. Choose **`5B`** only if you prefer the absolute minimum `stateful/admission` API surface and accept raw SSE EOF (`UnknownOutcomeError`) on rare transport-close stalls.

### 6.1 Question

Should the PostgreSQL `/v1/jobs` schema v2 upgrade preserve existing `batch_jobs` and `batch_items` rows via additive `ALTER TABLE` while dropping only the four superseded coordination tables, or perform a clean-cut destructive `DROP TABLE` of all six `batch_*` tables? Also, should I update GitHub Issue #201 with the finalized decisions once you answer?

### 6.2 Context & clarification

- **Why this matters:** The current batch schema spans two files: user-facing job/item tables (`batch_jobs`, `batch_items`, `hllm_batch_schema_version` in [stateful/batch/schema.sql](../stateful/batch/schema.sql#L1-L30)) and multi-process coordination ledger tables (`batch_pool_generations`, `batch_pool_scope_cursors`, `batch_request_waiters`, `batch_attempts` in [stateful/batch/ledger_schema.sql](../stateful/batch/ledger_schema.sql#L1-L85)). Completed batch items store their encoded responses in Garage under either `batch-%04d-%04d.json` ([stateful/batch/activities.go](../stateful/batch/activities.go#L204)) or `attempt-<permitID>.json` ([stateful/batch/attempt_execution.go](../stateful/batch/attempt_execution.go#L37), read via [stateful/batch/types.go](../stateful/batch/types.go#L262)). Under our clean-cut policy, HLLM-owned incompatible coordination data may be dropped, whereas dropping `batch_jobs` and `batch_items` needlessly breaks historical `GET /v1/jobs/{jobID}` and `/result` lookups and orphans Garage objects.
- **Project impact:** Determines the exact SQL in `batch.ApplySchema` ([stateful/batch/store.go](../stateful/batch/store.go#L23-L54)) and `hllm_batch_schema_version` (`1` -> `2`), as well as whether Issue #201 is updated to mirror the finalized architecture before P00 starts.
- **Terminology:**
  - *Four coordination tables*: `batch_attempts`, `batch_request_waiters`, `batch_pool_scope_cursors`, and `batch_pool_generations`—pure internal scheduling metadata superseded by in-memory `admission.Gate` + Temporal `BatchJobWorkflow`.
  - *User-facing batch tables*: `batch_jobs` and `batch_items`, which back `GET /v1/jobs/{jobID}` and `GET /v1/jobs/{jobID}/result` along with Garage result objects.
  - *Schema v2 migration*: Transactional DDL executed explicitly by `harden-llm-gateway schema` (`gateway-schema` service in [docker-compose.yml](../docker-compose.yml#L75-L82)) bumping `hllm_batch_schema_version.version` from `1` to `2`.

### 6.3 Options

- `Option A`: Preserve `batch_jobs` and `batch_items` via transactional v1->v2 `ALTER TABLE`, drop only the four coordination tables, and sync GitHub Issue #201
  - **Rubrics**: `Conf:90% | Invest:i | Blast:ii | Reversal:ii | Fit:i | Reuse:i | Obs:i | Surface:ii | Perf:na`
  - **Approach**: In `batch.ApplySchema`, run a transactional v1->v2 migration that drops `batch_attempts`, `batch_request_waiters`, `batch_pool_scope_cursors`, and `batch_pool_generations`, drops obsolete ledger columns (`current_permit`, `reservation_ordinal`, `pool_id`, `enqueue_sequence`) from `batch_jobs`/`batch_items`, keeps all existing `batch_jobs` and `batch_items` rows intact (retaining `attempt-*.json` and `batch-*.json` Garage read compatibility), adds `cpa_gate_control` if `2A` is chosen, and updates `hllm_batch_schema_version` to `2`. Sync GitHub Issue #201 with the approved decisions.
  - **Example**: After deploying v2 and running `gateway-schema`, `GET /v1/jobs/<prior-job-id>/result` still streams completed JSONL records from Garage without 404s, while all four legacy coordination tables are cleanly removed.
  - **Architecture**: Fits `batch.ApplySchema` ([stateful/batch/store.go](../stateful/batch/store.go#L23-L54)) and existing Garage artifact key handling in [stateful/batch/types.go](../stateful/batch/types.go#L262) with a fresh-install path that creates v2 directly.
  - **SSoT**: `batch_jobs` and `batch_items` remain the continuous SSoT for job status and Garage artifact pointers across the v1->v2 cutover.
  - **System limits**: Single DDL transaction inside the `30s` `ApplySchema` timeout; dropping four tables and four columns is metadata-only (`O(1)` lock time in PostgreSQL once no active transactions hold locks). Current production row count in `batch_jobs` / `batch_items` and Garage bucket occupancy: Unknown - not available in local context.
  - **Trade-offs**: Zero loss of historical job results or orphaned Garage artifacts and keeps audit history intact, at the minor cost of maintaining one small `version == 1 -> 2` migration block alongside greenfield v2 DDL.

- `Option B`: Clean-cut `DROP TABLE` of all six `batch_*` tables, recreate v2 schema fresh, and sync GitHub Issue #201
  - **Rubrics**: `Conf:80% | Invest:ii | Blast:i | Reversal:i | Fit:ii | Reuse:ii | Obs:ii | Surface:i | Perf:na`
  - **Approach**: Drop all six `batch_*` tables (`batch_attempts`, `batch_request_waiters`, `batch_pool_scope_cursors`, `batch_pool_generations`, `batch_items`, `batch_jobs`), recreate only v2 `batch_jobs`, `batch_items` (and `cpa_gate_control` if `2A`), and set `hllm_batch_schema_version` to `2`. Sync GitHub Issue #201 with the approved decisions.
  - **Example**: After deploying v2, any caller querying a job submitted before the upgrade receives `404 job_not_found`, and prior Garage objects under `batch/` remain unreferenced in object storage until manual cleanup.
  - **Architecture**: Single greenfield v2 `schema.sql` with no v1->v2 `ALTER TABLE` branch.
  - **SSoT**: Clean v2 `schema.sql` is the sole schema definition.
  - **System limits**: Single `O(1)` DDL transaction. Number of completed historical batch jobs callers still expect to fetch via `GET /v1/jobs/{jobID}`: Unknown - not available in local context.
  - **Trade-offs**: Slightly simpler DDL file, but irreversibly destroys completed job records, breaks existing `GET /v1/jobs/{jobID}` / `/result` links, and leaves orphaned objects in Garage.

### 6.4 Recommendation

**Recommend `6A`.** Under Security & Data Integrity and Architecture Fit, dropping only the four obsolete coordination tables while preserving `batch_jobs` and `batch_items` takes ~15 lines of transactional SQL, avoids irreversible data loss and orphaned Garage objects, and keeps completed `/v1/jobs/{jobID}/result` downloads working across the upgrade. Syncing GitHub Issue #201 keeps the issue aligned with the approved architecture before P00 starts.
