# Architecture Decision Records

This directory is the durable record for Harden LLM architecture decisions and
specification deviations. An implementation deviation is not accepted until an
ADR names the affected requirements, tests, operational impact, and rollback or
migration path.

| ADR | Status | Decision |
| --- | --- | --- |
| [ADR-HLLM-000](ADR-HLLM-000-certified-baseline.md) | Accepted | Preserve the specified single-host certification baseline while keeping gateway and frontend ownership boundaries explicit. |
| [ADR-HLLM-001](ADR-HLLM-001-intentional-portability-differences.md) | Accepted | Define the intentional JS-to-Go security and persistence projections. |
| [ADR-HLLM-002](ADR-HLLM-002-root-public-api.md) | Accepted | Replace the JavaScript export inventory with one typed Go call surface. |
| [ADR-HLLM-008](ADR-HLLM-008-rest-process-contract.md) | Accepted | Complete the redacted profile-read, historical-run, and process-bind contracts. |
| [ADR-HLLM-009](ADR-HLLM-009-liveview-security-patch.md) | Accepted | Pin patched Phoenix and LiveView releases in the host and reusable UI package. |
| [ADR-HLLM-010](ADR-HLLM-010-overlay-mount-points.md) | Accepted | Use independent read-only mount points for frontend Caddy and Grafana overlays. |
| [ADR-HLLM-011](ADR-HLLM-011-go-security-patch.md) | Accepted | Replace the vulnerable Go 1.26.0 pin with the current 1.26.9 security-patched toolchain. |
| [ADR-HLLM-012](ADR-HLLM-012-frontend-parity-adaptations.md) | Accepted | Record the self-hosted adaptations required to complete the utility-llm frontend behavior without Firebase, browser provider calls, or a second UI/backend path. |
| [ADR-HLLM-013](ADR-HLLM-013-profile-catalog-seed.md) | Historical seeding policy; superseded by ADR-HLLM-033 | Git presets are copied into explicit immutable saves; no startup/backfill seeding. |
| [ADR-HLLM-014](ADR-HLLM-014-embedded-widget-runtime-parity.md) | Accepted | Preserve the reusable no-tabs widget while aligning combobox, cache, retry projection, nested upload, and explicit profile-save behavior with utility-llm. |
| [ADR-HLLM-015](ADR-HLLM-015-parallel-test-feedback-hierarchy.md) | Accepted; P07 merged, deployed, and certified | Establish one resource-aware T0-T5 test hierarchy, canonical runner, measured four-slot fast cap, exact assertion oracles, and no initial synthetic DOM dependency. |
| [ADR-HLLM-016](ADR-HLLM-016-widget-draft-and-data-contract.md) | Partly superseded by ADR-HLLM-033 | Reusable widget ownership remains; draft refresh, snapshot saving and model discovery use the restored reference contract without a model fallback. |
| [ADR-HLLM-017](ADR-HLLM-017-durable-frontend-sessions.md) | Superseded by ADR-HLLM-030 | Historical encrypted server-side bearer-token vault decision. |
| [ADR-HLLM-018](ADR-HLLM-018-canonical-execution-accounting-and-recovery.md) | Accounting retained; storage superseded by ADR-HLLM-034 | Preserve one accounting record and strict projections; Garage path scope replaces the artifact journal. |
| [ADR-HLLM-019](ADR-HLLM-019-cached-web-search-routing.md) | Accepted | Route explicit web search to native Responses search or a server-side Jina fallback while keeping cache lookup and refresh semantics unchanged. |

| [ADR-HLLM-020](ADR-HLLM-020-recovery-policy-and-execution.md) | Accepted for implementation | Use one complete recovery policy, selected target, execution loop and shared editor, with a finite standard data migration. |
| [ADR-HLLM-021](ADR-HLLM-021-recovery-boundary-ownership.md) | Implemented and locally certified | Assign failure, dispatch, completion, accounting, cache, host-policy and ordered-persistence facts to one existing owner. |
| [ADR-HLLM-022](ADR-HLLM-022-recovery-integrity-boundaries.md) | Accepted and implemented | Correct nested timeout and dispatched-accounting coverage, validate lossless cache replay, remove redundant cache sidecars, and preserve accepted inference after a cache-write failure. |
| [ADR-HLLM-023](ADR-HLLM-023-reusable-numbered-pagination.md) | Accepted and implemented | Use a neutral in-house Phoenix pager/state layer after the Petal dependency gate failed; add strict numbered History reads without breaking cursor clients. |
| [ADR-HLLM-024](ADR-HLLM-024-bounded-recovery-and-progress.md) | Accepted for implementation | Use one finite two-target repair shape per generation branch, one global budget/deadline, request-bound progress, and incremental provider terminal diagnostics; preserve existing accounting, cache, and ownership boundaries. |
| [ADR-HLLM-025](ADR-HLLM-025-recursive-profile-widget.md) | Accepted and implemented locally | Reuse the complete LLM profile widget for six fixed recovery nodes while keeping role capabilities, explicit bindings, and finite runtime execution. |
| [ADR-HLLM-026](ADR-HLLM-026-recovery-closeout-verification.md) | Accepted and implemented | Require independent candidate-release intent, preserve pending SSE outcomes under the existing deadline, render inherited retry controls through the shared widget, and record two-application production evidence without increasing timeouts. |
| [ADR-HLLM-027](ADR-HLLM-027-resource-ownership-and-measured-capacity.md) | Accepted for test-harness implementation | Add durable ownership and local-daemon coordination for managed test Docker resources, bounded redacted receipts, and opt-in capacity measurement; production SLO and architecture migration remain separate decisions. |
| [ADR-HLLM-028](ADR-HLLM-028-local-image-build-deployment.md) | Accepted and implemented | Retire GHCR publication from the active lifecycle; build and deploy the gateway image locally by exact source SHA, with a compressed historical publisher reference. |
| [ADR-HLLM-029](ADR-HLLM-029-retire-langfuse.md) | Accepted | Remove Langfuse, its route, credentials, persistent data, and deployment dependencies; keep HLLM product history and Laminar traces. |
| [ADR-HLLM-030](ADR-HLLM-030-control-plane-identity.md) | Historical; superseded by ADR-HLLM-031 | Make Control Plane the sole human identity/access authority. |
| [ADR-HLLM-031](ADR-HLLM-031-proxy-reference-boundary.md) | Historical; superseded by ADR-HLLM-033/034 | Recorded the former profile-free proxy and Phoenix history transition. |
| [ADR-HLLM-032](ADR-HLLM-032-openai-inference-contract.md) | Accepted for implementation | Use OpenAI Chat Completions and Responses over one hardening engine. |
| [ADR-HLLM-033](ADR-HLLM-033-stateless-core-stateful-reference.md) | Accepted; implemented and deployed 2026-10-13 | One stateless engine, key-scoped stateful wrapper, complete snapshots and reusable Phoenix UI. |
| [ADR-HLLM-034](ADR-HLLM-034-reference-history-owner.md) | Accepted; implemented and deployed 2026-10-13 | PostgreSQL reference history, Garage path scope, truthful recording and manual orphan cleanup. |
| [ADR-HLLM-035](ADR-HLLM-035-self-hosted-cpa-batch-jobs.md) | Partly superseded by ADR-HLLM-037 | Shared CPA admission, ordinary request recovery and Temporal retry scheduling for batch jobs. |
| [ADR-HLLM-036](ADR-HLLM-036-search-citation-evidence.md) | Accepted for implementation | Verifiable native citation mappings and bounded partial-evidence warnings; live qualification recorded separately. |
| [ADR-HLLM-037](ADR-HLLM-037-single-egress-cpa-gate-and-temporal-jobs.md) | Accepted | Co-locate CPA admission in stdlib-only `stateful/admission`, route HTTP and embedded Temporal `HLLMBatchJobV3` through one `stateful.Service` (`300s` batch budget, `195s`/`330s` drain), and cut batch storage cleanly to `hllm_batch_schema_version = 2`. |

The remaining planned deviation triggers are ADR-HLLM-003 through ADR-HLLM-007
in the canonical implementation plan. Create one of those records only when its
trigger occurs; do not pre-approve a deviation.
