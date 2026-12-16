# CPA batch jobs

Production is enabled at `https://harden-llm.prls.co/v1` as of 2026-11-04.
The [production receipt](../plans/evidence/harden-llm/cpa-admission/2026-11-04-production-cpa.json)
records exact application source/images, the 30-task release and 1,000 distinct
live CPA results. Limits below are configured operating estimates; the recorded
short-output result is not a universal account quota or completion guarantee.

## 1. Execution contract

Explicit batch submission accepts up to 1,000 separate CPA generations. Ten
jobs can represent 10,000 calls and share the same dispatcher. Every item uses
the deployment's CPA Responses connection, `gpt-6-luna`, reasoning `low`, no
response cache and one generation. Function-call output is returned, not
executed. Multi-step recovery and web search are outside this release.

The root Go core executes the request and validates structured output. The
stateful wrapper owns PostgreSQL manifests/outcomes and Garage result objects.
Self-hosted Temporal owns admission, timers and worker restart recovery. The
provider activity has one attempt; explicit quota refusals return to the shared
queue. Other failures become item errors. No prompt/result or credential is
placed in Temporal histories. `/v1/jobs` does not write reference history.

The canonical interface is `api/openapi.yaml`. Storage scope comes from the
existing matched bearer, never the request body. CPA pool identity comes from
deployment configuration. All participating replicas must use the same
namespace, task queue and pool ID. Queue service is round-robin across jobs,
not a weighted allocation across clients; submitting more jobs can change a
client's share. With V2 admission enabled, ordinary HLLM generation, repair and
retry calls to the configured CPA origin share the same authority with jobs.
Ordinary calls remain request-bound; use `/v1/jobs` for durable multi-minute
waits. Direct CPA clients and separate Temporal namespaces remain outside this
authority. Route participating shared-account work through the same configured
HLLM pool to obtain a shared limit.

## 2. Self-hosted configuration

Use the existing Agent Platform Temporal service and HLLM database/role. Have
the infrastructure owner provision the environment's HLLM Temporal namespace;
the gateway does not create namespaces. Configure the existing PostgreSQL and
Garage settings, plus these non-secret settings on gateway and worker:

```dotenv
HARDEN_LLM_BATCH_ENABLED=true
HARDEN_LLM_TEMPORAL_ADDRESS=temporal:7233
HARDEN_LLM_TEMPORAL_NAMESPACE=harden-llm-dev
HARDEN_LLM_BATCH_TASK_QUEUE=harden-llm-batch-v1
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
`protocol: responses` connection. Existing connection metadata names protected
credential environment values. Keep Temporal on the private service network;
it is not an internet-facing endpoint. No Firebase or Google Cloud service is
required. The feature is disabled unless explicitly enabled.

Run the same backend image with these commands:

```sh
harden-llm-gateway schema
harden-llm-gateway serve
harden-llm-gateway worker
```

`schema` preserves existing HLLM records and adds versioned batch tables.
Serving does not apply DDL. `serve` exposes HTTP; `worker` processes Temporal
tasks. Workers use the same HLLM pool configuration and Garage credential path.

For the root Compose deployment, explicitly add `deploy/batch/compose.yml`.
This overlay runs `harden-llm-batch-worker` from the gateway image, inherits
the protected database/Garage/provider configuration and connects both API and
worker to `HARDEN_LLM_TEMPORAL_NETWORK`, an existing private service network.
It starts no additional database or Temporal service. It is not part of the
default production or preview deployment. The current preview template needs
its approved Garage and Temporal settings provisioned before jobs can be enabled.

Rollout gates are: provision the environment's namespace/network access and
HLLM-scoped Garage access; build the verified gateway SHA; run explicit additive
`schema`; enable the overlay for API and worker together; confirm namespace
task-queue pollers, authorized status reads and image identities. Then perform
an explicitly opted-in provider canary. An HTTP health check alone does not
prove provider acceptance. Worker startup verifies storage/namespace, and its
process exit triggers restart; it serves no HTTP health endpoint. Monitor its
Temporal pollers and job heartbeats/deadlines. Preserve accepted manifests,
results and workflow histories during rollback. Disable new batch submissions
and drain accepted work before removing workers or changing workflow versions.

### 2.1. Production controller rollout

Use `scripts/production-config.mjs` and the protected production descriptor.
The controller accepts either the existing root/frontend graph or exactly that
graph followed by `deploy/batch/compose.yml`. The batch graph requires both
gateway and worker descriptor identities, sharing the accepted image ID,
connection configuration, database, Garage and Temporal/pool policy. It does
not permit arbitrary overlay files or a different worker authority.

After the exact merged source passes the browser-free release workflow, build
the gateway image according to `SPEC-HLLM-IMAGE-DEPLOYMENT-001`. Preserve the
protected descriptor/environment and existing data before updating image and
batch settings. Rebuild the frontend when its runtime inputs change; retain its
accepted image only when those inputs are unchanged. Then:

1. Provision or verify the private production namespace and existing network.
   Set the same namespace, queue, stable account pool, upstream and policy for
   gateway and worker in the protected production environment.
2. Run controller `check`, then `apply --services harden-llm-batch-worker
   --expected-release FULL_SOURCE_SHA`. Schema runs with the accepted gateway
   image before the worker starts. Only the selected worker is created;
   dependencies/shared services are not restarted. First creation requires a
   successful daemon listing proving its configured container is absent, plus
   explicit `runtime` permission in `allowedDifferenceFields`.
   Worker apply is a separate stage: it omits Compose `--wait`, which rejects a
   service without an HTTP health check. Final process/image checks still run;
   the next step establishes Temporal readiness. Mixed worker/application apply
   is rejected. HTTP application apply retains `--wait`.
3. From the repository root use the [checked-container batch-upgrade command](../plans/gateway-image-build-deployment-spec.md#5-deployment-contract).
   It uses the controller's Docker transport and the container ID returned by
   the fresh worker check. Require `status: v2_ready`, the configured pool
   and a workflow generation matching the active database marker. Its
   `outstanding` count describes current V2 permits and may be positive.
   The command performs
   the explicit V1 drain/handoff when needed. Do not change pool identity to
   bypass a drain or restriction. Before gateway apply, verify a fresh workflow
   poller and control-activity poller on the configured queue, and a fresh
   provider-activity poller on its `/provider` queue. Match their worker
   identity and last access to the checked container and its start time.
4. Apply `harden-llm-gateway` with the same `--expected-release`. If web
   inputs changed, set its own image and both release identities and apply
   web separately with its accepted SHA. Recheck
   gateway/worker image IDs, source labels, controller equivalence and Temporal
   control/provider pollers. Gateway retains its HTTP health check. The worker
   must be running with its intentionally disabled HTTP health check; pollers
   and authenticated job progress establish operational readiness.
5. Check public health/authentication without inference. Perform any authorized
   live-provider qualification separately, validate all result IDs/counts, and
   record it as provider evidence rather than an automatic deployment smoke.

Worker Compose stop grace is 120 seconds: the provider and control SDK workers
stop sequentially with up to 45 seconds each, leaving time for process cleanup.
This does not extend a generation deadline. An unknown provider outcome remains
unconfirmed and is never automatically replayed.

The dispatcher initially releases up to 200 calls, then paces starts at 100/second,
with at most 128 active calls. Every 100 unthrottled validated completions
doubles the launch rate, up to 200/second. These are caller controls, not a
claim about provider entitlement. Concurrency and start rate are independent.

The optional admission window reserves at most `WINDOW_REQUESTS` starts per
`WINDOW_MS` from the first dispatch. Fast completions do not refill this budget.
Explicit same-window refusals refund their reservation; ordinary errors retain
it. A recovery probe can run after the provider's cooldown even when the budget
is occupied. Setting `WINDOW_REQUESTS=0` disables this estimate for aggressive
probing or a differently qualified provider. This is a configurable caller
estimate based on measurements, not a declaration of universal provider RPM.
Queued jobs report `admission_window` and `next_attempt_at` while it is exhausted.
Defaults select 128 active slots, a 200-start budget and 61 seconds based on
the retained experiments. Both this estimate and the launch pace are tunable.
Each new admission window replenishes its configured burst, still bounded by
the window budget and active-call ceiling. Elapsed launch credits accumulate
between Temporal decisions, with idle catch-up bounded by the configured burst.
This avoids limiting a 100-start/second policy to one request per workflow task,
and avoids turning a 10 ms pacing timer into one expensive task per request.

One explicit throttle closes pool admission. Existing calls finish; one queued
item becomes the recovery probe after `Retry-After`. Without a supplied delay,
61 seconds from the admission episode's first start is the initial recovery
estimate. Failed probes back off; a successful probe reopens admission. The
launch rate halves once per throttle episode. A successful recovery probe
reopens at that adapted pace without granting another initial burst; one
accepted request does not establish that a whole burst is available. Delayed responses from the prior
episode cannot reopen the gate or invalidate a successful recovery.

A positive provider `Retry-After` on an ordinary failed or uncertain attempt also
pauses new admission and selects one later queued item as the recovery probe.
The failed item remains terminal and keeps its window reservation; honoring the
hint never makes an ambiguous inference safe to replay. Old Temporal histories
retain their recorded admission behavior through a workflow version marker.

Policy persists in the dispatcher. To change it, restart workers with the new
transport/concurrency settings, then send the configured policy explicitly:

```sh
harden-llm-gateway batch-policy
```

The acknowledgement means the signal was durably accepted. Inspect the
dispatcher's `state` query in Temporal to confirm application. Updating policy
does not grant another initial burst or override cooldown/account restrictions.
After resolving an account restriction, an operator can send the dispatcher's
`resume` signal with JSON `true`. This causes one recovery probe.
Account restrictions and pending recovery survive an idle queue; completing all
jobs or expiring their deadlines does not reset the account gate.

## 3. Submission, waiting and results

Submit `POST /v1/jobs` with the existing HLLM bearer and a stable
`Idempotency-Key` header:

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

The response is `202` only after Temporal acknowledges workflow start. Retry an
uncertain submission with the same key and input; changed input with that key
returns `409`. Each item has a distinct `custom_id`. Manifests are bounded to
32 MiB, and individual requests retain the ordinary 256 KiB limit. The shared
production ingress currently applies a separate 8 MB API-body bound, so the
gateway manifest bound does not guarantee a public request of that size is
admitted. Limit-owner research is tracked in #149; this release changes none
of these bounds.

Poll `status_url`. Counts distinguish queued, active, retry-waiting, succeeded
and failed items. `observed_at` is the status read time;
`last_worker_heartbeat_at` reports worker activity;
`last_progress_at` reports actual state/transport progress. A fresh status read
does not imply a fresh worker heartbeat. Cooldowns expose `waiting_reason`
and `next_attempt_at`. Authentication/account/billing restrictions pause the pool.

`result_url` returns `202` while pending, then NDJSON containing one response or
error per item. Check the distinct ID count against `counts.total`. An
interrupted download is incomplete and can be repeated without inference.
`httpclient.Client` provides `SubmitJob`, `JobStatus`, `WaitJob` and
`DownloadJobResult`, validated against OpenAPI. The downloader checks IDs,
counts, per-item schemas and success/error totals.
`JobStatus.ExecutionDeadline` and `JobStatus.FinalizationDeadline` expose the
optional V2 timestamps, including progress callbacks; older status responses
leave both nil. `Deadline` remains the existing compatibility field.

With the existing protected `HARDEN_LLM_TOKEN` environment value:

```sh
harden-llm-gateway wait-job \
  --base-url https://harden-llm-dev.prls.co \
  --job JOB_UUID --timeout 30m --result-file results.ndjson
```

The waiter emits status every five seconds and preserves the overall deadline.
It publishes a new mode-0600 result file only after validating the download.
It exits unsuccessfully for item errors. A job's default two-hour deadline is
separate from the provider's default 300-second generation budget for new jobs. An item may
select 1 through 900 seconds through `harden.timeout_ms`; queue/cooldown waits do not use it. Existing accepted snapshots keep their prior budget, including the legacy 180-second interpretation of old zero snapshots.

## 4. Diagnostics and CPA ownership

Attempt logs include job/item/attempt IDs, dispatch/completion timestamps,
queue/retry wait, generation duration, time to headers/first output, token
usage, safe error/status codes and the bounded CPA trace-ID suffix. Raw CPA
trace prefixes, prompts, credentials and generated text are not diagnostic
fields. `cpaInternalAttempts: null` means CPA did not expose an attempt count;
it must not be interpreted as zero. Reasoning tokens are a subset of reported
completion tokens, not an additional charge added to that total.
`headers_ms` measures request start to first response byte. The existing
`first_output_ms` starts when SSE collection begins, so it has a different
origin and must not be compared directly with `headers_ms` as an end-to-end
timestamp. Generation duration spans core execution and response collection.

The worker sets its provider transport capacity explicitly, so changing the
admission ceiling does not leave an undisclosed 128-connection transport cap.
HTTP/2 multiplexing and actual HTTP overlap are measured separately.

On December 16, 2026, the operator disabled additional retry rounds on the
shared CPA gateway. [ADR-HLLM-035](adr/ADR-HLLM-035-self-hosted-cpa-batch-jobs.md)
records why Harden-LLM owns retries. The operator controls the
[CPA retry policy](<https://github.com/prls-co/CLIProxyAPI-setup/blob/main/docs/temporal-retry-policy.md>).
The example configuration for a fresh CPA
installation still allows three extra rounds, so verify the policy after a
restore or machine move.

For a slow job, check `waiting_reason` and `next_attempt_at` in
`GET /v1/jobs/{jobID}`, then compare queue and generation time in the logs.
For ordinary tests, set `harden.timeout_ms` to a short budget such as
`10000` and use [request tracking](request-status.md) to see
`admission_wait`, `retry_wait` or `provider_attempt`. A shorter generation
budget on a batch item still leaves queue and cooldown time outside that
budget. [CPA issue #6](<https://github.com/prls-co/CLIProxyAPI-setup/issues/6>)
covers separate admission and keepalive qualification.

## 5. Verification

Cheap tests cover controller timing, stragglers, fairness, API validation and
client waiting/download invariants. The canonical runner owns the isolated
Temporal/PostgreSQL/Garage integration stack and unique test namespaces:

```sh
make test-fast
node scripts/run-test-tier.mjs --task go-temporal-integration
```

The real-stack cases prove 1,000 distinct local provider requests, native SSE,
durable results, scope isolation, idempotent submission and worker restart
during cooldown. Public CPA measurements require explicit live opt-in and are
recorded separately; deterministic tests do not establish upstream capacity.

The output-token study is under
`plans/evidence/harden-llm/cpa-output-token-study/2026-10-16/`. CPA's pinned Codex
translator strips `max_output_tokens`. The study varies actual output length;
no token quota should be configured from a requested output cap alone.

The [Temporal batch qualification report](../plans/evidence/harden-llm/cpa-temporal-batch/2026-10-16/report.md)
records three matched 1,000-result windowed runs: 254.287–367.589 seconds,
median 256.557 seconds. A fresh run after merging current main qualified in
308.439 seconds. These are complete validated results; earlier network failures
and a mixed-array pilot timeout remain failures in the same report. The final
merged-source browser-free release passed all 30 tasks. This evidence does not
establish a universal provider quota or guarantee completion within six minutes.


The [shared scheduling qualification](../plans/evidence/harden-llm/cpa-strategy-qualification/2026-10-16/report.md)
compares independent and shared clients, admission-window versus unrestricted
probing, competing traffic that stops, and sustained output length. The final
real CPA test qualified three 1,000-item jobs from two bearer clients: all 3,000
distinct results, 300 bounded long outputs, exactly 3,000 observed main caller
attempts, peak overlap 128 and no observed refusal/error outcomes. Results were
ready in 1,032.482 seconds; one short response took 167.377 seconds. CPA internal
attempt totals remain unknown. The final local browser-free release passed all
30 tasks on `edaea2a`, using the recorded host resource setting; earlier failed
samples and release attempts remain in the evidence.

Use continuous submission through one shared dispatcher with the measured
200-start/61-second estimate and adaptive recovery. In ordinary dispatch, an
unfinished response does not block later eligible work. History rollover drains
active activities before the next run, so long responses can briefly delay
queued work at that boundary. The measured burst boundary is not a universal
simultaneous-generation ceiling, RPM contract or suspension-safe rate. All
participating clients must share the configured authority. Direct CPA traffic
remains outside it; the current V2 release also admits ordinary HLLM calls to
the configured CPA origin through that same authority. Requalify changed models, request shapes
and account limits before retuning policy.
