# ADR-HLLM-035: Self-hosted CPA batch jobs

- Status: Accepted by user instruction on 2026-10-16; implementation qualification is recorded separately.
- Extends: ADR-HLLM-033 and ADR-HLLM-034 for explicitly submitted batch jobs.

## 1. Decision

Add key-scoped `/v1/jobs` admission and status/result reads to the existing Go
gateway. Use the existing self-hosted Temporal deployment, HLLM PostgreSQL
database/role, Garage client and diagnostic infrastructure. No Firebase or
Google Cloud service is introduced.

`stateful/batch` owns durable orchestration and persistence. The gateway command
owns Temporal connection/worker composition. Root execution and retry decisions
remain stateless and contain no Temporal dependency. The previous global SDK
ban is replaced by a machine-checked import boundary; all other excluded
dependencies remain excluded.

## 2. First release

Each item runs one generation against the configured CPA Responses connection,
`gpt-6-luna`, reasoning `low`. The core and Temporal provider activity each have
one attempt. A shared dispatcher owns retries for explicit capacity refusals,
durable cooldown timers, fair admission and one recovery probe. Ordinary errors
are item errors; no additional outcome-reconciliation service is introduced.
A positive retry hint on a failed attempt delays independent queued work without
replaying that inference or refunding its uncertain window reservation.

Batch jobs are separate from reference history. Phoenix retains Portal
admission, host routes and its existing interactive async lifecycle. Job
requests/results remain outside Temporal histories; workflows carry references
and bounded diagnostics. Incoming keys select storage scope only after bearer
validation, and no caller controls the CPA pool identity.

## 3. Limits and evidence

Concurrency, launch pace and estimated refill timing are independent controls.
The measured cold burst of 200 is not declared a universal RPM or concurrency
limit. Token usage and native CPA retries remain observable; unavailable values
stay unknown. Account restrictions pause admission.

The API is opt-in. Shared CPA configuration changes, consumer migrations,
deployment and production promotion each require their own recorded acceptance.
See [CPA batch jobs](../cpa-batch-jobs.md) for configuration and qualification.

## 4. Retry ownership accepted on December 16, 2026

The shared CPA gateway allows **zero additional retry rounds**. Harden-LLM
owns retry decisions for requests it handles. Retrying inside both layers
could hide provider attempts and consume a test's deadline before Harden-LLM
observed the first refusal. The tradeoff is that direct CPA clients, including
guests, must handle transient failures themselves.

- **Ordinary requests** use the stateless core's recovery policy within the
  original deadline. Each managed attempt obtains a new permit from the
  shared pool. The POST stays open during recovery and has no dedicated
  Temporal workflow. [Request tracking](../request-status.md) distinguishes time
  waiting for admission from time waiting for a retry.
- **Batch jobs** use the Temporal dispatcher to requeue explicit capacity
  refusals after cooldown. The provider activity runs once per attempt.
  A timeout, lost acknowledgement or partial result cannot by itself
  authorize replay.

The CPA operator owns the [deployment policy and rollback](<https://github.com/prls-co/CLIProxyAPI-setup/blob/main/docs/temporal-retry-policy.md>).
Harden-LLM needs only inference access. Provider cooling remains enabled.
Changing the deployment policy does not change job deadlines, concurrency
or the treatment of unknown usage.

The v0.2.2 gateway and worker shared an active Temporal pool. The isolated
`go-temporal-integration` suite verified shared cooldown and retry ownership.
`TestRequestTrackingActualRetryWait` covered visible waits after simulated
429 and 503 responses. These tests establish behavior under controlled
failures. They do not establish a live provider quota.
