# Gateway Image Build and Deployment KERs

- Specification: `SPEC-HLLM-IMAGE-DEPLOYMENT-001`.
- Meaning: KER means Key Engineering Requirement in this document.
- Decision authority: [ADR-HLLM-028](../docs/adr/ADR-HLLM-028-local-image-build-deployment.md).

| KER | Type | Requirement | Verification/evidence |
| --- | --- | --- | --- |
| KER-IBD-001 | Reproducibility | Every production gateway image identifies the full merged source SHA checked out by a specific successful release workflow run and attempt. The same SHA is used for the build context, local release tag, and OCI version/revision metadata. A documentation-only change does not relabel an existing image. The Go builder base remains digest-pinned. | Recorded release run ID/attempt/URL/SHA; merged ancestry; image inspection; isolated `version` output. |
| KER-IBD-002 | Simplicity | The supported production image path builds on the existing target host and uses its local Docker image store. No active GHCR publisher, package-write workflow, registry abstraction, or registry pull dependency is required. | Search active source/config; production descriptor check; release record. |
| KER-IBD-003 | Artifact identity | The tag is `harden-llm-gateway:release-<full-source-sha>` and must never be overwritten with a different image. The host descriptor records the exact Docker image ID and source SHA. | Inspect local tag/ID and descriptor; `production-config check --expected-release`. |
| KER-IBD-004 | Scope safety | Promotion and rollback may change only the gateway identity/image fields unless a separate approved change explicitly expands scope. The Compose graph, web, infrastructure, secrets, data, sessions, and volumes remain unchanged. | Scoped `production-config check`/`apply`; normalized before/after descriptor comparison; service inventory. |
| KER-IBD-005 | Safe application | A candidate is applied only after exact-SHA release certification, local image metadata validation, and review of every scoped difference. An old running release may differ from a valid desired candidate; desired-candidate errors, unapproved fields, and unexplained changes block application. A reference-only change to the currently running exact image must not force an unnecessary restart, and a successful apply must converge to equivalence. | Existing release gate; image inspection; TEST-269 production-config contract; post-apply equivalence and health evidence. |
| KER-IBD-006 | Rollback | The prior known-good image and a private descriptor checkpoint remain available through the rollback window. Image-only rollback requires schema compatibility; an approved destructive clean cut must explicitly record that the old data-dependent application is not a usable rollback target. The checkpoint supplies prior gateway values; rollback must not restore an old whole descriptor over unrelated later changes. Rollback uses the same service-specific identity checks and does not mutate data or remove unrelated resources. | Descriptor/image-ID checkpoint and rollback runbook evidence. |
| KER-IBD-007 | Security | Secrets, credentials, bearer/session data, registry tokens, and unredacted runtime configuration stay out of Git, the archive, build report, and release record. The production descriptor stays host-local and mode `0600`. | Content/mode review; archive inspection; redacted release record. |
| KER-IBD-008 | Historical recoverability | Removing publication code from active gates must preserve a compact historical implementation reference, its source commit, contents, and SHA-256, plus the decision/specification needed to restore it deliberately. | `docs/archive/README.md` and verified compressed bundle. |
| KER-IBD-009 | Bounded architecture | Do not add a second scheduler, publisher abstraction, image database, automatic prune job, or host-side deployment daemon for a single local image. | Repository review and ADR-HLLM-028. |
| KER-IBD-010 | Reconsideration | Reintroduce remote image publication only after a concrete distribution/recovery need is documented and a new decision covers ownership, private access, provenance, retention, restore, verification, and rollback. | New accepted ADR and approved release plan. |

## Acceptance summary

For `v0.3.0`, the [issue #201 release record](evidence/harden-llm/issue-201/production-release/receipt.json) ties successful release run `52590638339` attempt 1 to the single-container gateway (embedding the `harden-llm-batch-v3` Temporal worker) and Phoenix web images, verifies the running gateway binary, `hllm_batch_schema_version = 2` cutover, `hllm_cpa_gate_*` Prometheus gauges/alerts, Temporal `harden-llm-batch-v3` pollers, and `TEST-435` HTTP checks. The [active deployment specification](gateway-image-build-deployment-spec.md#2-artifact-and-production-identity) identifies the pre-cutover checkpoint (`checkpoints/production-before-v0.3.0.json`).

All KERs must hold for the active local lifecycle. KER-IBD-008 is met by a
non-executable compressed source bundle, not by leaving the retired workflow
or its publisher-specific regression in routine CI. Existing records of the
one completed private GHCR publication remain historical facts and are not
rewritten as if the publication never occurred. The registry package itself
was separately deleted with owner approval on 2026-09-22; the compressed bundle
preserves source code, not the removed image artifact. See ADR-HLLM-028 for
verification and operational implications.

## Reference decoupling acceptance and exceptions (2026-10-13)

| KERs | Applied scope and actual evidence |
| --- | --- |
| 001, 003 | Application `bbdb5d77bc76424804427ca30a7bf9ddc453d0cf`, release run 38377471293 attempt 1; gateway/frontend immutable identities in P06. Run URL and attempt URL are checked against their respective API shapes. Later operator/docs commits do not relabel images. |
| 004 | Explicit P05/P06 authorization covers both apps, shared HLLM database/role/bucket/key, Caddy routing and deletion of the exact obsolete HLLM database resources. Shared owner containers and other products' data/routes remain unchanged. |
| 005 | Exact-image schema exit 0 before applications; TEST-450 sequence coverage, TEST-234 physical-network comparison and TEST-434/435 deployed checks. Initial false postcheck is retained; corrected apply is a no-op. |
| 006 | The approved incompatible-data reset makes the pre-cutover PR #97 app unsuitable for image-only rollback. Protected checkpoints and old images are retained; recover only a schema-compatible image or a newly certified forward fix. No old database restore is claimed. |
| 007 | Evidence is redacted; protected settings/checkpoints stay outside Git, mode 0600. Cleanup removes disposable helpers/build artifacts, not live secrets or rollback evidence. |
| 002, 008–010 | Local image lifecycle, historical publisher archive and one deployment path remain unchanged; no registry, daemon, scheduler or automatic prune job added. |

[ADR-HLLM-028](../docs/adr/ADR-HLLM-028-local-image-build-deployment.md) records
these boundaries. [P06](evidence/harden-llm/reference-decoupling/phase-p06.md)
and the [audit](evidence/harden-llm/reference-decoupling/plan-conformance-audit.md)
separate runtime acceptance from documentation and cleanup.

## Reference UI correction acceptance (2026-10-13)

KER-IBD-001/003/005 are satisfied by application source
`739cfda1ea6a67fb7a2ee737e31d8342c58f36d0`, release 38439024276 attempt 1
(28 tasks passed), clean exact-source local builds and final scoped/full
equivalence. Actual image IDs and HTTP acceptance are in the
[RCA](../docs/rca/reference-preset-schema-and-recovery-ui.md#7-merged-and-deployed-acceptance).
Docs-only closeout revisions do not relabel those images.

The explicit #109 scope expands KER-IBD-004 to both application images/release
identities, nonsecret metadata for four existing provider credentials, and a
single exact faulty-default draft schema/revision correction. Protected settings,
shared owner containers/images and ingress are verified unchanged; no new
database/service, broader data reset or permission model is added. The prior
schema-compatible images and mode-0600 operator checkpoints are retained for
KER-IBD-006/007. The failed first gate and its port-allocation correction remain
in evidence; success is from corrected source, not an ambiguous retry.

## Preset workflow correction acceptance (#115, 2026-10-13)

KER-IBD-001/003/005 are satisfied by application source
`ff5c968bc3c2263956fb1f946935395506347bfc`, exact release 38455292756 attempt 1
(29 tasks, no cleanup issues), clean local builds, image/version verification,
schema-before-apps application and scoped/full equivalence. The
[RCA](../docs/rca/preset-draft-persistence-and-live-qualification.md#5-acceptance-and-rollout)
links immutable image IDs and deployed HTTP/catalog acceptance. Docs-only
closeout revisions do not relabel those images.

The authorized #115 scope covers both apps and the qualified Git preset catalog.
KER-IBD-004 comparison permits only their image/release fields; keys, upstream
metadata, data, shared/telemetry containers and ingress are unchanged. No draft
correction or provisioning occurs. Schema-compatible prior images and private
mode-0600 checkpoints satisfy KER-IBD-006/007. KER-IBD-002/008–010 remain unchanged:
one local build/operator path, without a registry, scheduler or compatibility
fallback. Failed live-provider candidates remain recorded separately from
release acceptance and are absent from active presets.

## Mixed recovery-profile correction acceptance (#119, 2026-10-13)

KER-IBD-001/003/005 are satisfied by application source
`0773784111baf5858fb799a730e169dfb052a3c1`, exact release 38474634696 attempt 1
(29 tasks, no cleanup issues), clean local builds, isolated gateway version and
image metadata verification, schema-before-apps application and scoped/full
equivalence. The [RCA](../docs/rca/mixed-recovery-profile-reasoning.md#5-release-and-scope)
links exact images and public HTTP/catalog acceptance.

KER-IBD-004 permits only the two application image/release identities. The full
reported failed record, keys, metadata, shared/telemetry owners and routing are
unchanged. No provisioning, SQL draft repair or data reset is required. Previous
schema-compatible images and protected checkpoints satisfy KER-IBD-006/007.
Other KERs and the one local build/operator path remain unchanged. Docs-only
closeout commits do not rebuild or relabel application images.

## Schema initialization correction under #122 (2026-10-14)

KER-IBD-005 retains schema-before-apps and atomic failure behavior. The schema
command's administrative acquisition/DDL/commit budget is 30 s; ordinary request
600/500 ms, history and inference limits are unchanged. TEST-466 provides the
offline deadline regression and TEST-424 verifies actual SQL limits and rollback.
The ineffective fixture warm-up is removed; both failed releases are retained.
This changes no schema/data, service, reset/retry path or release acceptance gate.

## Workflow coverage production acceptance (#122, 2026-10-14)

KER-IBD-001/003/005 are satisfied by source `4ad4072425a0e67ad48b3c5170008a1a362004e6`, exact
release 38575382378 attempt 1, clean local builds and verified image/version identities,
schema-before-apps application and scoped/full equivalence. The
[ledger](evidence/harden-llm/workflow-test-coverage/acceptance.md) records all 29
successful tasks and actual deployed HTTP/auth/catalog checks. KER-IBD-004 allows
only both application image/release identities; shared/telemetry/identity/ingress
owners, protected settings, metadata and data are unchanged. Previous compatible
images and mode-0600 checkpoints remain for KER-IBD-006/007. Other KERs and the
single local build/operator path remain unchanged; no browser or paid canary is
implied by release acceptance.

## Model Recall prerequisite acceptance (2026-10-16)

| KERs | Applied scope and actual evidence |
| --- | --- |
| 001, 003 | Gateway `474342a2bbf7273df9b050b386447dc0d7954ea7`, release 38869145461 attempt 1, image `sha256:3920032b73966b05f0a942de2eabb2a366c1e8615c54b92bdfb737036d7f455f`; frontend `5f908f62d244b5b19d86c2ff9691c3deea24e11c`, release 38864492320 attempt 1, image `sha256:406a42a19ca73a9cbb5135510689a9b470ebeef69ef2417c31e63aaa156872d7`. Docs-only follow-ups do not relabel images. |
| 004 | Authorized prerequisite includes both application images because security audits required frontend dependency fixes. The later Go-only change reused that qualified frontend. Data, credentials, support/ingress and infrastructure are preserved. |
| 005 | Both exact-main explicitly browser-free CI releases passed all 29 tasks; image scans have zero HIGH/CRITICAL findings. Existing schema-before-start and scoped/full seven-service equivalence passed. The earlier local release failure/stopped attempt are disclosed, not counted as passes. Native consumer schemas and deployed consumer text/URL/edited rerun passed separately. |
| 006, 007 | Protected checkpoints, descriptor mode 0600 and known-good/current images remain. Private consumer release evidence archive was member/hash-verified before removing disposable H runner/build logs. Only unused rejected gateway `sha256:1c9c297c...` was removed after zero container/descriptor-use checks; the live frontend with the same source label remains. No credentials or raw private payloads enter Git or the historical publisher source archive. |
| 002, 008–010 | The existing host-local build/scoped apply and historical publisher bundle remain the single lifecycle. No registry, daemon, scheduler, automatic pruning, adapter or fallback was added. |

The [release record](../docs/release-certification.md#october-16-model-recall-prerequisite-production-qualification)
contains exact runtime evidence. [ADR-HLLM-028](../docs/adr/ADR-HLLM-028-local-image-build-deployment.md#model-recall-prerequisite-scope-and-conformance--october-16-2026)
and the [single consumer plan](https://github.com/prls-co/masked-recall/blob/main/plans/model-recall-public-access.md#175-conformance-deviations-and-cleanup--october-16)
record scope amendments and process deviations without rewriting the original
baseline. This documentation audit introduces no H implementation or release task.
