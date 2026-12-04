# Harden LLM runtime review and Responses compatibility closeout

## 1. Metadata

| Project | Version | Owners by responsibility | Date | Document ID |
| --- | --- | --- | --- | --- |
| Harden LLM | 2.0 | Go runtime, gateway, and release maintainers | 2026-12-01 | PLAN-HLLM-RUNTIME-RESPONSES-CLOSEOUT |

Restore three public Go behaviors regressed by the uncommitted RoboRev refactor, repair three existing native Responses defects, qualify historical cache replay in both directions, and correct operator instructions. Base commit: `60f11b6b920676bb65185277f1cbd74db2a4c5fa`. The starting tree has 22 modified runtime files, one traceability test and four documentation/evidence files. Its earlier fast gate passed 10/10 tasks while targeted probes still failed. Sections 11.1–11.2 record the implemented changes and qualification. Production promotion is outside this handoff.

## 2. Design consensus and trade-offs

| Topic | Verdict | Rationale |
| --- | --- | --- |
| Refactor | FOR, after compatibility fixes | Keep shared attempt machinery. Public errors, progress, dynamic types and dispatch counts are observable Go contracts. |
| Aggregate-only Responses | FOR, within the admitted shape | A completed response can contain reasoning and a verified answer without a message. Preserve the native objects and synthesize the missing message in gateway delivery. |
| Parsed-only search | DECISION | Structured equivalence governs admission. Original answer bytes govern display, streaming and citation ranges. |
| Earlier item status | DECISION | The adapter sees preliminary items before pruning. The runtime also validates retained/custom/cached results. Share the rule. |
| Historical contradictions | AGAINST permissive replay or a new cache key | An old action can disagree with normalized evidence. The existing integrity decision rejects it at zero additional cost. A rollback can reject the newly admitted aggregate. |
| Rollout | DECISION | Independently commit traceability, the corrected runtime, native Responses, then documentation. Keep local qualification, hosted checks and production evidence attributed to their respective SHAs. |

## 3. Stakeholder and system needs

- **Problem and users.** Go callers can panic, lose correlation IDs or receive a changed type. Responses clients can lose answer text or consume unfinished output. Operators need an accurate worker/gateway rollback sequence.
- **Value and business goal.** Preserve caller compatibility and usable answers without charging for rejected cache reads. Give maintainers enough evidence to commit the reviewed work.
- **Success metrics.** All six regressions turn green. Every accepted replay has exact answer text. All nine cross-revision reader cases match section 8 with zero dispatches and writes. The candidate passes the browser-free gates at its recorded SHA.
- **Scope.** Stateless runtime, native provider normalization, ordinary gateway delivery, traceability, operator documentation and an audit of the existing release receipt.
- **Non-goals.** Schema/key migrations, Phoenix changes, live inference, browser testing, tags and production promotion.
- **Dependencies and assumptions.** Start from the reviewed patch, locally available historical Git objects, pinned toolchains, populated dependency caches and synthetic fixtures. Section 5 lists the risks and suspension rules.

## 4. Canonical requirements

IDs in this section belong to this plan. Test IDs in section 7 belong to the repository catalog.

| ID | Type | Acceptance |
| --- | --- | --- |
| REQ-001 | reliability | Discover active test IDs below checkout roots named `_harden-llm`, `.harden-llm` and `testdata`. Exclude nested fixture/scratch IDs. |
| REQ-002 | func | A dispatched slice-backed parse error wrapping a provider error returns the original error chain, one attempt, one dispatch and nil output. Marshal failure retains bounded `REPAIR_INPUT_ENCODING`. |
| REQ-003 | int | All four missing-store rows in section 7 return call/trace IDs, zero attempts and zero dispatches. Preserve cancellation precedence, preparation counts and ordered progress. |
| REQ-004 | int | Fresh Go results preserve assistant pointer/value type and tool fields. Both forms replay as values through the public persisted codec with one total dispatch. |
| REQ-005 | func | Ordinary Responses accepts a verified nonblank aggregate with only typed non-answer items. Preserve native items, deliver one completed assistant message, and stream the literal answer once. |
| REQ-006 | data | A parsed-only final native search answer retains verified aggregate bytes in projected text and SSE. Preserve explicit fragments, numeric precision and bounds-checked citations. |
| REQ-007 | reliability | Reject supplied nonterminal message/function status before pruning. Fresh failure is HTTP 502 with `NATIVE_OUTPUT_INVALID`, one dispatch, zero writes and no retry. Omitted and completed status remain valid. |
| REQ-008 | data | Preserve schema 4, operation identities, stored bytes, producer output and the nine reader outcomes in section 8. A contradictory lookup returns Go `ErrCacheIntegrity` and HTTP 502 `upstream_error` with zero additional inference or writes. |
| REQ-009 | int | Promotion and rollback instructions follow the scoped controller and batch readiness contract. API and release documentation distinguish lookup cost, identity and the four historical qualification SHAs. |
| REQ-010 | nfr | Candidate record includes the actual tested SHA, focused/race/fast results, reviewed files and finding dispositions. Record hosted results separately when available. |

**Error handling and telemetry.** An ordinary preflight failure emits one start and one terminal event with the returned IDs. Preserve provider accounting and classification when rejecting native data. The release record must distinguish earlier paid attempts from the rejected lookup.

```mermaid
flowchart LR
  Go[Go caller] --> Core[Public client and runtime]
  HTTP[Responses caller] --> GW[Go gateway]
  GW --> Core
  Core --> Adapter[Provider adapter]
  Adapter --> Stub[Local TLS provider]
  Core <--> Cache[Public cache codec and store]
  GW --> Delivery[Buffered JSON or SSE]
```

```text
People: Go client author / Responses client author / release operator
  Go caller -> hardenllm.Client.Call -> internal/runtime
  HTTP caller -> /v1/responses -> same client -> normalized provider result
  Runtime -> public cache codec -> key-scoped store or isolated fixture
  Gateway -> delivery-owned projection -> JSON or SSE
  Operator -> production controller -> worker readiness -> gateway health
```

## 5. Iterative implementation and test plan

Read `AGENTS.md` and `docs/liveview-go-testing-guidelines.md`. Work on a feature branch from the reviewed tree. In the supplied dirty checkout, `git switch -c fix/runtime-responses-closeout` carries the edits. If transferring checkouts, use `git diff HEAD --binary -- docs internal/runtime internal/testkit plans` on the source, apply that patch on the same base after `git apply --check`, and copy this untracked plan separately. Never reconstruct the refactor from the base alone.

Run the section 9 Bash setup once in each implementation shell before using its commands. A RED step succeeds only when its named test executes and fails at the specified assertion. A compile error, skipped case or empty selection is a blocker. A GREEN step uses the identical command. Run steps sequentially. Commit the traceability file at P00, the runtime and public tests at P01, the combined native changes after P03, and the runbooks/evidence with this plan at P05. These are phase-boundary checkpoints. If unrelated edits must stay in the original checkout, run the final gate in a clean feature checkout of the same commit. At each boundary record `git rev-parse HEAD`, `git diff HEAD --stat` and results in section 11. Before a scoped commit inspect `git diff --cached --stat` and `git diff --cached --check`.

**Compute controls.** `branch_limits: 1` active implementation branch and one candidate change at a time. `reflection_passes: 2` per unexplained failure, first compare the fixture with the matched base and then inspect the owning boundary. `early_stop%: 100` means exit once all required assertions pass. Stop immediately on an unapproved contract change. Runtime estimates are planning budgets. An ADR is required to change an acceptance threshold.

| Risk | Trigger | Mitigation / resumption |
| --- | --- | --- |
| Wrong tree | Expected modified functions or historical object absent | Recover the exact patch/object and repeat inventory before edits. |
| Wrong failure | Missing subtest, setup error or unrelated failure | Capture first error, repair the fixture or environment, reproduce the target failure. |
| Overbroad acceptance | A refusal, explicit empty message, tool handoff or contradiction becomes a hit | Suspend the change and narrow admission. Resume when adversarial controls reject it. |
| Misattributed evidence | Operation hashes differ, reader dispatches, or candidate SHA changes | Preserve the failing row and logs. Restore identical input/identity, then repeat affected gates at the eventual SHA. |

This is a standards-informed engineering plan. It makes no certification claim. Each phase inherits these exit gates: proceed after its tests, evaluations and trace links pass, escalate a missing contract, unstable fixture or unresolved policy, and stop at any scope expansion. No policy decisions are outstanding under the stated assumptions. The estimates below are planning judgments. Interaction counts refer to distinct internal boundaries and external interfaces under test. YAGNI is scored 1–5, with 5 meaning directly required.

### Phase P00: Reviewed source and traceability are reproducible

REQ-001. Compare the checkout inventory and the prefixed-root collector fixture. Record the base SHA, patch stat and collector output. The fixture already exists in the patch. A missing patch invalidates comparisons.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 98/96 · 1/0 · 12/1/1 · 5 · Must · local · 0. The collector uses temporary directories and one root exception.

- P00.S01 Verify the reviewed collector
  - Action: Compare the 27 tracked modifications against the stated base. Inspect `collectTargetTestIDs` for the `path != root` exclusion guard and run the three checkout fixtures.
  - Why now: Establish source identity before attributing any failure.
  - Files/surfaces: `internal/testkit/static_traceability_test.go`
  - Requirement link: REQ-001
  - Verification link: TEST-005
  - Verification mode: VERIFY
  - Command/procedure: `git status --short --branch && git rev-parse HEAD && go test ./internal/testkit -run '^TestTraceability$' -count=1 -v`
  - Expected result: Active ID found in all three roots, nested scratch ID absent. No refactor needed because the change is one traversal guard.
  - Evidence produced: Inventory and named passing subtest.
  - Stop/escalate condition: Wrong base, missing runtime patch or nested fixture discovered.
  - Unlocks: P00 exit.

### Phase P01: Public Go callers retain error, progress and type contracts

REQ-002–004. Compare public calls made with injected effects to the same tests on the reviewed base. Save public failure/pass output and diff of both execution paths. Risk: the runtime memory cache retains pointer types that the public codec serializes.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 95/94 · 4/1 · 51/3/6 · 5 · Must · Go client and runtime · 0. Two execution paths and two cache representations require distinct assertions.

- P01.S01 Add the slice-backed error case
  - Action: Add `parse_error_with_slice_wrapper` under `TestStatelessContract` with fixture A in section 7.3.
  - Why now: Capture the panic before editing the attempt.
  - Files/surfaces: `stateless_contract_test.go`
  - Requirement link: REQ-002
  - Verification link: TEST-421
  - Verification mode: RED
  - Command/procedure: `public_case parse_error_with_slice_wrapper`
  - Expected result: Panic at `updated != failure`.
  - Evidence produced: Failing public test and stack.
  - Stop/escalate condition: Panic comes from the fixture.
  - Unlocks: P01.S02.

- P01.S02 Preserve the original parse failure
  - Action: In `extractParseEvidence` return `(raw, raw, nil)` on ordinary early return and `("", string(encoded), nil)` on successful fallback. Return a replacement only on marshal failure. In `finalizeAttempt` replace and reclassify only a nonnil replacement. Preserve span and context-check ordering.
  - Why now: The preceding case isolates unsafe interface comparison.
  - Files/surfaces: `internal/runtime/attempt.go`
  - Requirement link: REQ-002
  - Verification link: TEST-421
  - Verification mode: GREEN
  - Command/procedure: `public_case parse_error_with_slice_wrapper`
  - Expected result: Original error is reachable and all attempt counters match.
  - Evidence produced: Attempt diff and passing log.
  - Stop/escalate condition: Repair encoding loses its bounded error.
  - Unlocks: P01.S03.

- P01.S03 Add the missing-store matrix
  - Action: Add `missing_cache_store` using fixture B and assert every event and counter.
  - Why now: The two call paths historically reject at different points.
  - Files/surfaces: `stateless_contract_test.go`
  - Requirement link: REQ-003
  - Verification link: TEST-421
  - Verification mode: RED
  - Command/procedure: `public_case missing_cache_store`
  - Expected result: IDs are empty or cancellation is masked on the reviewed patch.
  - Evidence produced: Four named rows and their failures.
  - Stop/escalate condition: A request fails schema validation before the preflight.
  - Unlocks: P01.S04.

- P01.S04 Restore the two preflight positions
  - Action: Remove the missing-store return from `Execute`, retaining cache-mode parsing. In `executeOrdinary` check after `prepareOperation` and before `setGenerationHash`. In `executeRecoveryPlan` check after record creation and context cancellation, before `startTiming` or stage preparation.
  - Why now: Both positions were established by the matched base.
  - Files/surfaces: `internal/runtime/execute.go`, `internal/runtime/recovery_execute.go`
  - Requirement link: REQ-003
  - Verification link: TEST-421
  - Verification mode: GREEN
  - Command/procedure: `public_case missing_cache_store`
  - Expected result: All four rows match fixture B.
  - Evidence produced: Runtime diff and four row results.
  - Stop/escalate condition: Any dispatch, missing ID or extra progress.
  - Unlocks: P01.S05.

- P01.S05 Add public assistant type round trips
  - Action: Add `assistant_output_type` with both rows of fixture C. Use the public cache adapter.
  - Why now: A runtime-only cache cannot establish persisted types.
  - Files/surfaces: `stateless_contract_test.go`
  - Requirement link: REQ-004
  - Verification link: TEST-421
  - Verification mode: RED
  - Command/procedure: `public_case assistant_output_type`
  - Expected result: Fresh pointer row incorrectly returns a value.
  - Evidence produced: Failing Go type assertion.
  - Stop/escalate condition: Only a generic map or test cache was exercised.
  - Unlocks: P01.S06.

- P01.S06 Preserve the fresh assistant type
  - Action: Remove the `result.Output = assistant` conversion in `admitObservedResult`. Keep `acceptedOutput` and local comparisons. Update the existing native admission fixture to expect its supplied fresh type. Put the persisted replay assertion in the public test.
  - Why now: The failing test distinguishes fresh normalization from cache decoding.
  - Files/surfaces: `internal/runtime/attempt.go`, `internal/runtime/native_admission_test.go`, `client_cache.go`
  - Requirement link: REQ-004
  - Verification link: TEST-421
  - Verification mode: GREEN
  - Command/procedure: `public_case assistant_output_type`
  - Expected result: Fresh pointer and value survive. Both replay as values with one total dispatch per row.
  - Evidence produced: Type and tool-field assertions.
  - Stop/escalate condition: A change to the public codec appears necessary.
  - Unlocks: P01.S07.

- P01.S07 Measure public compatibility
  - Action: Run the public suite and two owner controls. For the matched comparison copy only the updated public test into a temporary `git archive 60f11b6` checkout and run the public suite there.
  - Why now: All public repairs now coexist.
  - Files/surfaces: `stateless_contract_test.go`, `internal/runtime/repair_test.go`, `internal/runtime/native_admission_test.go`
  - Requirement link: REQ-002, REQ-003, REQ-004
  - Verification link: EVAL-001
  - Verification mode: MEASURE
  - Command/procedure: `public_contract`
  - Expected result: Public and owner controls pass, including repair-input encoding. The base passes the new public cases.
  - Evidence produced: Matched-base and candidate logs.
  - Stop/escalate condition: Behavior differs between the public base and repaired candidate.
  - Unlocks: P01.S08.

- P01.S08 Inspect the corrected runtime diff
  - Action: Review the original runtime edits with the compatibility tests. No refactor needed if type conversion is gone and each preflight guard sits at its contract boundary. Refactor any new duplication and repeat the same gate.
  - Why now: The matched controls now protect the refactor.
  - Files/surfaces: `internal/runtime`, `stateless_contract_test.go`
  - Requirement link: REQ-002, REQ-003, REQ-004
  - Verification link: TEST-421
  - Verification mode: VERIFY
  - Command/procedure: `go test . -run '^TestStatelessContract$' -count=1`
  - Expected result: All public contract subtests pass.
  - Evidence produced: Runtime checkpoint eligible for scoped commit.
  - Stop/escalate condition: An unrelated runtime change lacks a disposition.
  - Unlocks: P01 exit.

### Phase P02: Ordinary aggregate answers reach Go, JSON and SSE

REQ-005. Compare accepted Go output, projected message and deltas for fixture D. Save before/after response and cache counters. Risk: a fallback could admit explicit contradictory or tool-bearing content.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 91/91 · 3/2 · 55/5/7 · 5 · Must · runtime and gateway · 0. Admission and projection share an answer decision.

- P02.S01 Add aggregate delivery and rejection cases
  - Action: Add `TestOpenAIContractReasoningOnlyAggregate` and the controls in fixture D.
  - Why now: Capture the current 502 before accepting a new shape.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`
  - Requirement link: REQ-005
  - Verification link: TEST-403
  - Verification mode: RED
  - Command/procedure: `gateway_case TestOpenAIContractReasoningOnlyAggregate`
  - Expected result: Valid reasoning-plus-answer fails with `NATIVE_OUTPUT_INVALID`.
  - Evidence produced: HTTP failure and controls.
  - Stop/escalate condition: A public provider or a fabricated native map is needed for the main case.
  - Unlocks: P02.S02.

- P02.S02 Admit and project the verified answer
  - Action: In `nativeAnswerMatches` after `prepareResponsesAdmission`, accept empty extracted output only for fixture D's eligible shape. Check malformed/refusal first. In `responsesResponse`, append one canonical assistant message to the owned output slice and assign the resized slice back. Use the verified text, existing projection ID and annotations.
  - Why now: Admission and rendering must both pass the same public test.
  - Files/surfaces: `internal/runtime/native_admission.go`, `internal/gateway/httpapi/responses.go`
  - Requirement link: REQ-005
  - Verification link: TEST-403
  - Verification mode: GREEN
  - Command/procedure: `gateway_case TestOpenAIContractReasoningOnlyAggregate`
  - Expected result: Go, JSON, deltas and terminal event agree, and the cache row retains the provider items.
  - Evidence produced: Passing acceptance and rejection cases.
  - Stop/escalate condition: Acceptance expands to messages with missing text or native search without a final answer.
  - Unlocks: P02.S03.

- P02.S03 Measure delivery and inspect shared rules
  - Action: Compare named public cases and runtime admission controls. No refactor needed when both boundaries use the same shape rule without exposing a new public API.
  - Why now: Inspect both fresh and replay delivery once the valid case passes.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`, `internal/runtime/native_admission_test.go`
  - Requirement link: REQ-005
  - Verification link: EVAL-002
  - Verification mode: MEASURE
  - Command/procedure: `ordinary_contract`
  - Expected result: Exact answer once in deltas and zero additional calls or writes on replay.
  - Evidence produced: Answer, identity and counter results.
  - Stop/escalate condition: Projection mutates stored bytes.
  - Unlocks: P02.S04.

- P02.S04 Inspect the projection boundary
  - Action: No refactor needed if synthesis uses the existing canonical message fields and the test includes an existing-message control. Consolidate duplicated construction if introduced.
  - Why now: Protect message identity on the final diff.
  - Files/surfaces: `internal/gateway/httpapi/responses.go`
  - Requirement link: REQ-005
  - Verification link: TEST-403
  - Verification mode: VERIFY
  - Command/procedure: `gateway_case TestOpenAIContractReasoningOnlyAggregate`
  - Expected result: Exactly one assistant message on fresh and replay projections.
  - Evidence produced: Named suite result.
  - Stop/escalate condition: Duplicate message or unstable replay ID.
  - Unlocks: P02 exit.

### Phase P03: Native search preserves answer bytes and rejects unfinished items

REQ-006–007. Use the real adapter and public Go/HTTP gateway for fixtures E and F. Save exact projected strings, error codes and cost. Risk: pruning can hide the invalid item permanently.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 92/93 · 4/2 · 62/4/7 · 5 · Must · provider, runtime and gateway · 0. Byte equivalence and pre-prune validation belong at different boundaries.

- P03.S01 Add parsed-only projection coverage
  - Action: Extend `TestResponsesSearchProjectionStructuredAggregate` with fixture E and controls.
  - Why now: The existing explicit-text case misses materialization.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`
  - Requirement link: REQ-006
  - Verification link: TEST-536
  - Verification mode: RED
  - Command/procedure: `gateway_case TestResponsesSearchProjectionStructuredAggregate`
  - Expected result: Message and deltas compact the JSON while the aggregate retains spaces.
  - Evidence produced: Wire fixture and byte difference.
  - Stop/escalate condition: Mismatch is caused by the test's own JSON encoder.
  - Unlocks: P03.S02.

- P03.S02 Materialize the admitted display bytes
  - Action: Pass the retained aggregate to `completeNativeItems`/`materializeNativeText` when the selected parsed-only answer has no display fragment. Use `outputContent` fallback when absent. Keep explicit fragments, materialize once and apply citation checks to delivered text.
  - Why now: The byte-level regression isolates the projection owner.
  - Files/surfaces: `internal/gateway/httpapi/responses.go`
  - Requirement link: REQ-006
  - Verification link: TEST-536
  - Verification mode: GREEN
  - Command/procedure: `gateway_case TestResponsesSearchProjectionStructuredAggregate`
  - Expected result: Top-level, part, SSE and terminal strings match fixture E. Structured Go output remains an object.
  - Evidence produced: JSON, deltas and precision assertions.
  - Stop/escalate condition: Existing text or citation ranges are overwritten.
  - Unlocks: P03.S03.

- P03.S03 Add pre-prune status coverage
  - Action: Add `TestResponsesSearchProjectionPreliminaryStatus` with fixture F and valid controls.
  - Why now: The retained-item validator cannot see a pruned preliminary message.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`
  - Requirement link: REQ-007
  - Verification link: TEST-536
  - Verification mode: RED
  - Command/procedure: `gateway_case TestResponsesSearchProjectionPreliminaryStatus`
  - Expected result: Invalid fresh response returns 200 and writes once.
  - Evidence produced: Failing status and write count.
  - Stop/escalate condition: Fixture bypasses the real provider normalizer.
  - Unlocks: P03.S04.

- P03.S04 Validate original items before pruning
  - Action: Reuse the runtime's `validResponsesAdmissionItems` rule for known message/function items. Call it on original eligible native Responses items in `normalizeDecodedResponse` before `acceptedNativeResponse`. Return the partial accounting result and bounded error. Keep retained-item admission for custom executors and replay.
  - Why now: The first invalid item still exists at this boundary.
  - Files/surfaces: `internal/providers/normalize.go`, `internal/runtime/native_admission.go`
  - Requirement link: REQ-007
  - Verification link: TEST-536
  - Verification mode: GREEN
  - Command/procedure: `gateway_case TestResponsesSearchProjectionPreliminaryStatus`
  - Expected result: Bad statuses cost one dispatch and zero writes. Completed and omitted controls return the final answer.
  - Evidence produced: Provider diff and fixture counters.
  - Stop/escalate condition: Refusal/top-level errors or web-search status semantics change.
  - Unlocks: P03.S05.

- P03.S05 Measure search delivery and costs
  - Action: Run both gateway suites and the existing provider controls together.
  - Why now: Prove the two changes coexist.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`, `internal/providers`
  - Requirement link: REQ-006, REQ-007
  - Verification link: EVAL-003
  - Verification mode: MEASURE
  - Command/procedure: `search_contract`
  - Expected result: All E/F answers, bounds and write counts match.
  - Evidence produced: Search and provider logs.
  - Stop/escalate condition: Any mismatch or extra attempt.
  - Unlocks: P03.S06.

- P03.S06 Inspect status-rule ownership
  - Action: No refactor needed when the adapter and retained-item path call one runtime rule and the gateway owns text projection. Consolidate a duplicated status predicate before exit.
  - Why now: Guard against validation drift.
  - Files/surfaces: `internal/providers/normalize.go`, `internal/runtime/native_admission.go`, `internal/gateway/httpapi/responses.go`
  - Requirement link: REQ-006, REQ-007
  - Verification link: TEST-536
  - Verification mode: VERIFY
  - Command/procedure: `search_contract`
  - Expected result: All controls pass after inspection.
  - Evidence produced: Native Responses checkpoint eligible for commit.
  - Stop/escalate condition: Rule duplicated or a translated protocol changes.
  - Unlocks: P03 exit.

### Phase P04: Stored rows have measured forward and rollback outcomes

REQ-008. Exercise the real writer and reader codecs using section 9 and fixed operation identity. Save hashes, source SHAs and counters. Missing historical Git objects or a changed cache key blocks this phase.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 95/94 · 2/2 · 43/2/3 · 5 · Must · cross-revision · 0. Fresh archives and retained bytes distinguish real rollback from same-process replay.

- P04.S01 Reproduce the released reader baseline
  - Action: Run the old writer and released reader from section 9. Compare row digests between producer and reader.
  - Why now: Validate the holdout before qualifying the candidate.
  - Files/surfaces: `plans/runtime-review-and-responses-closeout-plan.md`
  - Requirement link: REQ-008
  - Verification link: EVAL-004
  - Verification mode: VERIFY
  - Command/procedure: `history_probe baseline`
  - Expected result: All three old writes succeed. The released reader returns 502, 200, 502 in section 8 order.
  - Evidence produced: Writer and baseline reader receipts.
  - Stop/escalate condition: Wrong operation hash, missing row or nonzero reader cost.
  - Unlocks: P04.S02.

- P04.S02 Measure candidate and rollback readers
  - Action: Run the baseline, candidate read, candidate write and released rollback read with the same fixtures.
  - Why now: The six application repairs are ready for cross-revision qualification.
  - Files/surfaces: `plans/runtime-review-and-responses-closeout-plan.md`, `client_cache_test.go`
  - Requirement link: REQ-008
  - Verification link: EVAL-004
  - Verification mode: MEASURE
  - Command/procedure: `history_probe all`
  - Expected result: All nine cells match section 8 and writer/reader digests agree per file.
  - Evidence produced: Five mode logs and three reader triplets.
  - Stop/escalate condition: Any unexpected charge, hit, rejection or byte change.
  - Unlocks: P04.S03.

- P04.S03 Verify ordinary persisted replay
  - Action: No refactor needed because the product codec and key space are preserved. Reconfirm existing public replay alongside the historical check.
  - Why now: Retain the ordinary producer/replay control.
  - Files/surfaces: `client_cache_test.go`
  - Requirement link: REQ-008
  - Verification link: TEST-011
  - Verification mode: VERIFY
  - Command/procedure: `go test . -run '^TestCacheReplay$' -count=1`
  - Expected result: Ordinary replay passes with the producer identity retained.
  - Evidence produced: Public codec log and compatibility checkpoint.
  - Stop/escalate condition: Codec migration appears necessary.
  - Unlocks: P04 exit.

### Phase P05: Operators can reproduce rollout and attribute release evidence

REQ-009. Validate existing controller fixtures and independent Git/receipt identities, then inspect published instructions against the normative batch procedure. Risk: controller tests alone cannot prove the prose is usable.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 95/91 · 2/1 · 32/2/2 · 5 · Must · docs and operational contract · 0. Only operator instructions and evidence attribution change.

- P05.S01 Correct promotion and rollback instructions
  - Action: Update the two runbooks to the worker-first sequence in section 8. Use matching candidate or previous service fields for both components. Describe controller exit codes and the readiness barrier.
  - Why now: Use the already accepted controller behavior as the oracle.
  - Files/surfaces: `plans/gateway-image-build-deployment-spec.md`, `docs/self-hosting.md`, `docs/cpa-batch-jobs.md`
  - Requirement link: REQ-009
  - Verification link: TEST-260
  - Verification mode: VERIFY
  - Command/procedure: `operator_contract`
  - Expected result: Controller fixtures and Git provenance checks pass. Runbook covers both directions.
  - Evidence produced: Documentation diff and fixture output.
  - Stop/escalate condition: Instructions imply a simultaneous apply or a whole-descriptor rollback.
  - Unlocks: P05.S02.

- P05.S02 Reconcile cost and release attribution
  - Action: Correct the API guide, release guide and historical receipt where needed using section 8. Compare the earlier phase log and accepted ADRs. No refactor needed because the controller and API behavior already exist.
  - Why now: The previous matrix and release ran on different trees.
  - Files/surfaces: `docs/api-and-library.md`, `docs/release-certification.md`, `plans/evidence/harden-llm/pr-191/production-release/receipt.json`, `plans/pr-191-remediation-phase-plan.md`
  - Requirement link: REQ-009
  - Verification link: TEST-260, CHECK-001
  - Verification mode: VERIFY
  - Command/procedure: `operator_contract`
  - Expected result: Four SHAs attributed accurately and both runbooks pass the section 7.4 reading procedure.
  - Evidence produced: Controller output and signed-off reading notes.
  - Stop/escalate condition: A same-SHA claim conflicts with Git or the receipt.
  - Unlocks: P05 exit.

### Phase P06: Verified candidate is ready for a scoped commit handoff

REQ-010. Record the SHA of each verified checkpoint and run the final gates on the actual candidate. Scope includes originally modified files. Risk: a passing result is attached to a different tree.

Phase estimates (confidence/long-term robustness %, internal/external interactions, complexity/feature creep/technical debt %, YAGNI, MoSCoW, scope, architectural changes): 96/94 · 3/1 · 25/1/2 · 5 · Must · repository-wide verification · 0. The existing runner owns the fast gate.

- P06.S01 Audit the candidate and review dispositions
  - Action: Record job 36 against traceability, Gemini jobs 45/46/48/50/53 against the corrected refactor and job 50's pointer decision. Map job 30 findings 1/3/4 to native fixes, finding 2 to integrity, and its evidence finding plus jobs 33–35 to documentation. Account for each finding and each scoped diff.
  - Why now: Tie every staged file to a reviewed purpose before final qualification.
  - Files/surfaces: `test/test-tiers.json`, `scripts/verify-test-tiers.mjs`, working-tree diff
  - Requirement link: REQ-010
  - Verification link: TEST-279
  - Verification mode: VERIFY
  - Command/procedure: `node scripts/verify-test-tiers.mjs`
  - Expected result: Registry passes. No refactor needed because existing runners select the new cases by parent or prefix.
  - Evidence produced: Review ledger and scoped commit SHAs.
  - Stop/escalate condition: Unexplained file, undisposed finding, or unregistered case.
  - Unlocks: P06.S02.

- P06.S02 Measure the final candidate
  - Action: On the committed feature tree run the final gates. Record the fast report path, source, race outcome and section 8 evidence. For an authorized branch handoff record pushed SHA and hosted conclusions separately.
  - Why now: Only this result certifies the final local tree.
  - Files/surfaces: `Makefile`, `scripts/run-test-tier.mjs`, `test/test-tiers.json`
  - Requirement link: REQ-010
  - Verification link: EVAL-005
  - Verification mode: MEASURE
  - Command/procedure: `final_gate`
  - Expected result: All commands exit zero. Source is clean and the recorded SHA equals the tested SHA.
  - Evidence produced: Local receipt and any independent hosted receipt.
  - Stop/escalate condition: Tree changed after verification or a gate failed.
  - Unlocks: P06 exit.

## 6. Evaluations

Each metric uses named deterministic cases. The timing budgets are warm-cache estimates, separate from acceptance thresholds. Run the command in the same initialized Bash shell described in section 9.

```yaml
- id: EVAL-001
  purpose: dev
  command: public_contract
  metrics: [public_contract_failures, owner_control_failures]
  thresholds: {public_contract_failures: 0, owner_control_failures: 0}
  seeds: [fixed-public-A-B-C]
  runtime_budget: 120s
- id: EVAL-002
  purpose: adversarial
  command: ordinary_contract
  metrics: [answer_mismatches, incorrect_acceptances, additional_replay_calls, additional_replay_writes]
  thresholds: {answer_mismatches: 0, incorrect_acceptances: 0, additional_replay_calls: 0, additional_replay_writes: 0}
  seeds: [fixed-native-D]
  runtime_budget: 120s
- id: EVAL-003
  purpose: adversarial
  command: search_contract
  metrics: [display_mismatches, invalid_item_acceptances, writes_after_rejection]
  thresholds: {display_mismatches: 0, invalid_item_acceptances: 0, writes_after_rejection: 0}
  seeds: [fixed-search-E-F]
  runtime_budget: 120s
- id: EVAL-004
  purpose: holdout
  command: history_probe all
  metrics: [matching_reader_cells, replay_dispatches, replay_writes, mutated_rows]
  thresholds: {matching_reader_cells: 9, replay_dispatches: 0, replay_writes: 0, mutated_rows: 0}
  seeds: [fixed-aggregate, fixed-valid-search, fixed-conflicting-search]
  runtime_budget: 10m
- id: EVAL-005
  purpose: dev
  command: final_gate
  metrics: [failed_commands, failed_fast_tasks, race_reports, dirty_paths]
  thresholds: {failed_commands: 0, failed_fast_tasks: 0, race_reports: 0, dirty_paths: 0}
  seeds: [repository-defaults]
  runtime_budget: 15m
```

## 7. Tests

### 7.1 Test inventory

The catalog is `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`. Preserve `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-nnn` with the actual catalog number in **every** new or modified Go/JS test file, including the section 9 overlay. Preserve existing tags. A new subtest under an existing selected parent needs no new catalog ID. Run source commands from the repository root.

| Existing runner | Locations | Existing entry point |
| --- | --- | --- |
| Go testing and httptest | Root and `internal/**/*_test.go` | `make test-unit`, `make test-api` |
| Node test runner and static policy | `scripts/test/*_test.mjs`, `scripts/verify-test-tiers.mjs` | `node --test scripts/test/production_config_test.mjs`, `node scripts/verify-test-tiers.mjs` |
| Phoenix ExUnit/LiveView and plain Node client tests | `frontend/test`, `frontend/packages`, `frontend/assets` | `make test-fast` through `scripts/run-test-tier.mjs` |
| Additional repository tracks | `internal/integrationtest`, `test/test-tiers.json` | `make test-integration` uses Docker. `make test-browser` is explicit opt-in. Neither is needed for this scope. |

### 7.2 Test suites overview

| Suite | Purpose and runner | Command | Warm budget | When |
| --- | --- | --- | --- | --- |
| Unit | Go public client and owner contracts | `public_contract` | 2 min | Focused pre-commit |
| Integration | Go handler + real normalizer + loopback provider | `ordinary_contract && search_contract` | 4 min | Focused pre-commit |
| Integration | Archived writer/reader binaries, public codec | `history_probe all` | 10 min | Candidate qualification |
| Static | Controller fixtures, evidence attribution and task policy | `operator_contract && node scripts/verify-test-tiers.mjs` | 1 min | Pre-commit |
| Aggregate | Deterministic Go, Phoenix and Node, plus focused race detection | `final_gate` | 15 min | Final local candidate. Hosted fast CI uses its own receipt. |

### 7.3 Test definitions

Each row gives the smallest executable selection used in the RTM. Section 9 defines shell helpers. Use fixed synthetic input, no random seed, one invocation per named case, loopback-only HTTP, a clean per-case cache and `-count=1` for Go selections. P01 adds the public subtests. P02 and P03 add or extend the named gateway cases before the first invocation. A passing parent with no matching child is invalid.

| ID and test | Type | Verifies | Location | Command | Data and pass criteria | Warm runtime |
| --- | --- | --- | --- | --- | --- | --- |
| TEST-005 Root discovery | static | REQ-001 | `internal/testkit/static_traceability_test.go` | `go test ./internal/testkit -run '^TestTraceability$' -count=1 -v` | Three prefixed roots, active ID discovered, excluded descendant ID absent. | 5–30 s |
| TEST-421 Wrapped parse failure | unit | REQ-002 | `stateless_contract_test.go` | `public_case parse_error_with_slice_wrapper` | Fixture A returns the wrapped cause and exact counters. | 2–15 s |
| TEST-421 Cache preflight | unit | REQ-003 | `stateless_contract_test.go` | `public_case missing_cache_store` | All four B rows match error, IDs, progress and cost. | 2–15 s |
| TEST-421 Assistant type | unit | REQ-004 | `stateless_contract_test.go` | `public_case assistant_output_type` | Both C rows preserve type and tool fields across the specified boundaries. | 2–15 s |
| TEST-403 Ordinary aggregate | integration | REQ-005 | `internal/gateway/httpapi/native_response_test.go` | `gateway_case TestOpenAIContractReasoningOnlyAggregate` | Fixture D and its negative controls agree across Go, buffered and streamed delivery. | 5–30 s |
| TEST-536 Parsed-only text | integration | REQ-006 | `internal/gateway/httpapi/web_search_projection_test.go` | `gateway_case TestResponsesSearchProjectionStructuredAggregate` | Fixture E preserves display spelling and the structured Go value. | 5–30 s |
| TEST-536 Original status | integration | REQ-007 | `internal/gateway/httpapi/web_search_projection_test.go` | `gateway_case TestResponsesSearchProjectionPreliminaryStatus` | Fixture F rejects before writing and accepts both valid controls. | 5–30 s |
| TEST-011 Cache replay | integration | REQ-008 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` | Existing isolated executor/store preserves producer identity. Cross-version acceptance additionally requires EVAL-004. | 5–30 s |
| TEST-260 Controller and provenance | unit | REQ-009 | `scripts/test/production_config_test.mjs` | `operator_contract` | Scoped fake-controller cases pass and the independently resolved Git SHAs match the receipt. Section 7.4 checks the operator text. | 5–30 s |
| TEST-279 Task registration | static | REQ-010 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` | Current manifest, catalog, runner and CI policy agree. Final SHA also requires EVAL-005. | 5–15 s |

**A — wrapped error.** Reuse `contractExecutor`, `coreContractOptions`, `coreContractRequest`, one attempt. Define `type contractParseErrors []error` with `Error() string` returning a constant and `Unwrap() []error` returning the slice. Return `ProviderResult{ProviderDispatched:true}` and `contractParseErrors{cause}` where `cause := &hardenllm.ProviderError{Category:"parse_error", RawResponse:"partial"}`. Assert `errors.Is(err,cause)`, one dispatch, one attempt, nil output. Let a comparison panic fail naturally.

**B — missing store.** Set `Options.Cache=nil`, `request.CacheMode=CacheModeCache` and a buffered eight-event progress channel. For planned calls set `CallTypeStructured`, `DefaultStructuredRecoveryPolicy()` and schema `{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`. Cancel before the call in canceled rows. Count preparations separately from dispatch. Drain buffered events after synchronous return without waiting for channel closure. All rows return nonempty call and trace IDs, zero attempts and zero dispatches.

| Path / context | Error | Preparations | Ordered events |
| --- | --- | ---: | --- |
| Ordinary active | `runtime cache is required when cache mode is active` | 1 | `run.started`, `run.terminal`, both with returned IDs |
| Ordinary canceled | `errors.Is(err, context.Canceled)` | 0 | Same two events and IDs |
| Planned active | Same missing-store error | 0 | Empty |
| Planned canceled | `errors.Is(err, context.Canceled)` | 0 | Empty |

**C — assistant type.** Run value and pointer rows with content `answer`, function call ID `call_1`, type `function`, name `lookup`, arguments `{}`. Give each row its own `contractCache{records: make(map[string]hardenllm.CacheRecord)}`, enable caching, call twice. Assert both calls' content/tool fields, fresh dynamic type identical to executor type, `fresh.Cache.Written`, value type on replay, `replay.Cache.Served`, one total dispatch. The runtime's in-memory `singleEntryCache` does not serialize the result.

**D–F common gateway setup.** In package `httpapi` use `searchGateway(t,"responses",wire)`, `postOrdinary` and the prepared request pattern in `TestResponsesSearchProjectionPublicGoAndDelivery`. For accepted rows use one fresh Go call followed by buffered and SSE cache hits. Require one total dispatch/write and unchanged `ProviderResult` bytes. For a fresh HTTP failure use a fresh fixture. Join only `response.output_text.delta` payloads and independently inspect `response.completed.response.output`.

**D — ordinary aggregate.** Request `{"model":"fixture","input":"hello","harden":{"cache":"cache"}}`. Provider reply:

```json
{"status":"completed","output_text":"answer","output":[{"type":"reasoning","id":"rs_1","summary":[],"extension":"keep"}]}
```

Require Go `"answer"`, HTTP 200, reasoning item intact at index 0, one completed assistant message at index 1, stable replay message ID and exact joined deltas. Restrict the fallback to a verified nonblank aggregate with a nonempty array of well-formed, explicitly typed non-answer items and no tool handoff. Cover a named opaque extension, ordinary message without duplication, empty array, explicit empty message, mismatched aggregate, refusal, malformed item, function/web-search calls and a search lacking a final answer. Preserve existing rules for sparse metadata without an `output` property. Fresh contradictions retain bounded errors, conflicting cached content retains `ErrCacheIntegrity`.

**E — formatted structured search.** Use the strict integer-`n` schema from `TestResponsesSearchProjectionStructuredAggregate`, enable native web search and cache. Provider reply:

```json
{"status":"completed","output_text":"{ \"n\": 1 }","output":[{"type":"web_search_call","status":"completed"},{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","parsed":{"n":1}}]}]}
```

Require the literal `{ "n": 1 }` in the aggregate, materialized part, joined deltas and terminal response. Controls: absent aggregate uses existing fallback, explicit text or `content` alias keeps its spelling, multiple parsed-only parts materialize once, `9007199254740993` retains precision, contradictory `n:2` fails with zero writes. Preserve citation digest and bounds on actual output.

**F — preliminary status.** Add `"tools":[{"type":"web_search"}]` to request D. Provider reply:

```json
{"status":"completed","output_text":"done","output":[{"type":"message","role":"assistant","status":"in_progress","phase":"commentary","content":[{"type":"output_text","text":"looking"}]},{"type":"web_search_call","status":"completed"},{"type":"message","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":"done"}]}]}
```

Reject the fresh reply with the REQ-007 error and cost. Changing only the first status to `completed`, or removing it, returns `done` and writes once. Also cover nonterminal final-message and function-call status, existing role/refusal rules, and the search-call-specific status contract. Historic pruning cannot reconstruct a discarded status.

### 7.4 Operator reading

**CHECK-001.** Read sections 5 and 6 of `plans/gateway-image-build-deployment-spec.md` and section 2 of `docs/self-hosting.md` as an operator with a candidate descriptor and a previous checkpoint. For promotion and rollback, list the two service identities, scoped command order, readiness output, allowed exit codes and final health checks. Compare each item with section 8 and `docs/cpa-batch-jobs.md` section 2.1. Record a missing or ambiguous instruction against its exact heading. Passing means both procedures can be followed without inferring a command, scope or identity.

## 8. Data contract and operational invariants

- **Cache.** `cache.go` defines `CacheRecord`, including operation hash, cache version and raw `ProviderResult`. Preserve payload schema 4, `operation-v2` and existing native operation keys. Only the matching native Responses web-search path selects `v8-native-search`. Refresh bypasses reads and can incur another inference. Inspect `Result.Search` for usable citations.
- **Cost and integrity.** Per fixture each writer calls once and writes once. Every reader calls and writes zero times. A lookup rejection can follow earlier paid attempts. Compare the same file's SHA-256 on write and read, and compare provider bytes before and after delivery. Independent writes can have different timestamps.
- **Privacy.** Use synthetic `answer` and fixture tool data, local TLS listeners and test-only stores. Keep scratch archives, rows and overlays out of commits. Preserve production secrets and live customer data in their current owners.
- **Controller instructions.** For batch-enabled promotion or rollback set both gateway/worker `serviceImageOverrides`, `expectedImage` and corresponding release environment fields to the same tag/digest and source before the first scoped check. On rollback select only the relevant fields from the previous checkpoint after verifying schema and batch compatibility. Preserve unrelated later settings. Check and apply worker with its full source SHA. Run the documented `batch-upgrade` and require `v2_ready`, the expected pool and matching active generation, and ready pollers. A positive count of current V2 permits is compatible with a successful handoff. Then check/apply gateway at the same SHA. Include web only when its runtime inputs change, using its accepted image and SHA. Controller check exit 0 means equivalent, 2 means review each difference, 1 means stop and diagnose. Verify final identities, pollers and health without inference.
- **Historical release.** Matrix `215f704`, local gates `a49bb79`, PR head `082d846`, hosted fast merge-ref checkout `10a9185`, release certification `c43f467`. Two files changed from matrix to release: `test/test-tiers.json` and `plans/pr-191-remediation-phase-plan.md`. Document the same-SHA deviation. Keep this candidate's results separate from the historical production receipt.

| Writer → reader | Reasoning plus aggregate | Valid native search | Two ID-less search calls, first action invalid |
| --- | --- | --- | --- |
| Historical `780c734` → released `c43f467` | Integrity rejection | Hit | Integrity rejection |
| Historical → candidate | Hit | Hit | Integrity rejection |
| Candidate → released | Integrity rejection | Hit | Hit with the correct retained action |

Historical writer and released reader were exercised during planning. On the reviewed patch the candidate reader failed only the aggregate case with `CACHE_INTEGRITY`. Both search controls passed. Section 11.2 records the subsequent candidate-write and rollback measurements.

## 9. Reproducibility

Use Linux with Git, Bash, Python 3, warmed Go modules, frontend dependencies and loopback TCP. The reference CI pins Go via `go.mod` (1.26.11), Node 22.22.1, Elixir 1.20.2 and OTP 28.4.3 in `.github/workflows/test-hierarchy.yml`. No GPU, container, external credentials, public provider or browser is required. The history probe remaps a fixed logical loopback URL to a fresh TLS listener so operation hashes match across processes. Each run prints its private evidence directory. Remove it after saving results. No cross-run timing or random data is an acceptance oracle.

Load the Bash block below from the repository root. To load it without copying, execute:

```bash
source <(awk '/^<!-- closeout-commands -->$/ { getline; active=1; next } active && /^\x60\x60\x60$/ { exit } active { print }' plans/runtime-review-and-responses-closeout-plan.md)
```

<!-- closeout-commands -->
```bash
export PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH

public_case() { go test . -run "^TestStatelessContract$/^${1}$" -count=1 -v; }
gateway_case() { go test ./internal/gateway/httpapi -run "^${1}$" -count=1 -v; }
public_contract() (
  set -e
  go test . -run '^TestStatelessContract$' -count=1 -v || return
  go test ./internal/runtime -run '^(TestRepairEncodingFollowsTheAttemptOutcome|TestNativeAnswerAdmissionPreservesDeliveryContracts)$' -count=1 -v
)
ordinary_contract() (
  set -e
  gateway_case TestOpenAIContractReasoningOnlyAggregate || return
  go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v
)
search_contract() (
  set -e
  gateway_case TestResponsesSearchProjectionStructuredAggregate || return
  gateway_case TestResponsesSearchProjectionPreliminaryStatus || return
  go test ./internal/providers -run 'TestNativeResponsesFinalAnswer|TestSearchEvidenceAndToolFailures' -count=1 -v
)
operator_contract() (
  set -e
  node --test scripts/test/production_config_test.mjs || return
  python3 - <<'PY'
import json, pathlib, subprocess
def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()
receipt = json.loads(pathlib.Path("plans/evidence/harden-llm/pr-191/production-release/receipt.json").read_text())
phase = pathlib.Path("plans/pr-191-remediation-phase-plan.md").read_text()
assert receipt["source"] == git("rev-parse", "c43f467")
assert receipt["pullRequest"]["head"] == git("rev-parse", "082d846")
assert receipt["certification"]["cacheCompatibility"]["candidateSource"] == git("rev-parse", "215f704")
assert receipt["certification"]["localQualificationSource"] == git("rev-parse", "a49bb79")
assert receipt["certification"]["sameSourceLocalAndHostedPRQualification"] is False
pr_fast = receipt["certification"]["hostedPRFast"]
assert pr_fast["checkoutSha"] == "10a9185489686ce2f6480a640ece82d86d83eecc"
assert pr_fast["checkoutRef"] == "refs/remotes/pull/191/merge" and pr_fast["conclusion"] == "success"
assert "a49bb79" in phase and "082d846" in phase
assert git("diff", "--name-only", "a49bb79", "082d846") == "plans/pr-191-remediation-phase-plan.md"
assert set(git("diff", "--name-only", "215f704", "c43f467").splitlines()) == {
    "plans/pr-191-remediation-phase-plan.md", "test/test-tiers.json"}
PY
)
final_gate() (
  set -e
  changes=$(git status --porcelain) || return
  test -z "$changes" || return 1
  git rev-parse HEAD || return
  go test . ./internal/runtime ./internal/providers ./internal/gateway/httpapi -count=1 || return
  go test -race . ./internal/runtime -count=1 || return
  make format || return
  make lint || return
  make test-fast || return
  git diff HEAD --check || return
  changes=$(git status --porcelain) || return
  test -z "$changes" || return 1
)
history_probe() (
set -euo pipefail
repo=$(git rev-parse --show-toplevel) || return
plan="$repo/plans/runtime-review-and-responses-closeout-plan.md"
scratch=$(mktemp -d) || return
printf 'History evidence directory %s\n' "$scratch" || return
mkdir -p "$scratch/old" "$scratch/released" "$scratch/old-rows" "$scratch/candidate-rows" || return
git -C "$repo" archive 780c7341d392479be1d544c5b1903405ea9ce0d7 | tar -x -C "$scratch/old" || return
git -C "$repo" archive c43f467a1210ea4ccb4312669a41aedd9b1bbe01 | tar -x -C "$scratch/released" || return
python3 - "$plan" "$scratch/probe.go" <<'PY' || return
import pathlib, sys
plan, out = map(pathlib.Path, sys.argv[1:])
start = "<!-- history-probe -->\n\x60\x60\x60go\n"
out.write_text(plan.read_text().split(start, 1)[1].split("\n\x60\x60\x60", 1)[0] + "\n")
PY
run_probe() (
  tree=$1
  mode=$2
  rows=$3
  overlay="$scratch/$mode.json"
  python3 - "$tree" "$scratch/probe.go" "$overlay" <<'PY' || return
import json, pathlib, sys
tree, probe, overlay = map(pathlib.Path, sys.argv[1:])
virtual = tree / "internal/gateway/httpapi/closeout_historical_test.go"
overlay.write_text(json.dumps({"Replace": {str(virtual): str(probe)}}))
PY
  cd "$tree" || return
  HLLM_ROW_MODE="$mode" HLLM_ROW_DIR="$rows" go test -overlay "$overlay" \
    ./internal/gateway/httpapi -run '^TestCloseoutHistoricalRows$' -count=1 -v
)
verify_rows() {
  python3 - "$1" "$2" <<'PY'
import json, pathlib, sys
rows, writer = pathlib.Path(sys.argv[1]), sys.argv[2]
for name in ("aggregate", "valid", "conflict"):
    row = json.loads((rows / (name + ".json")).read_text())
    assert row["schemaVersion"] == 4 and row["cacheVersion"] == "operation-v2", name
    if name == "aggregate":
        continue
    result = row["providerResult"]
    expected = {"type": "search", "query": "valid"}
    assert result["search"]["calls"][0]["action"] == expected, name
    native = result["nativeResponse"]["output"][0]["action"]
    if writer == "old" and name == "conflict":
        assert native == {"type": "unknown action", "query": "dropped"}, name
    else:
        assert native == expected, name
PY
}
run_probe "$scratch/old" old-write "$scratch/old-rows" || return
verify_rows "$scratch/old-rows" old || return
run_probe "$scratch/released" base-read "$scratch/old-rows" || return
case "$1" in
  baseline) ;;
  all)
    run_probe "$repo" candidate-read "$scratch/old-rows" || return
    run_probe "$repo" candidate-write "$scratch/candidate-rows" || return
    verify_rows "$scratch/candidate-rows" candidate || return
    run_probe "$scratch/released" rollback-read "$scratch/candidate-rows" || return
    ;;
  *) return 2 ;;
esac
)

# EVAL-006 in plans/runtime-responses-review-follow-up.md
check_gate_status() (
  gateway_case() { return 71; }
  go() {
    if [[ ${HLLM_ROW_MODE:-} == base-read ]]; then return 72; fi
    command go "$@"
  }
  ordinary_status=0
  history_status=0
  ordinary_contract || ordinary_status=$?
  history_probe all || history_status=$?
  printf 'Injected failures: ordinary=%s history=%s\n' "$ordinary_status" "$history_status"
  [[ $ordinary_status == 71 && $history_status == 72 ]]
)
```

The Go block below is a temporary overlay at `internal/gateway/httpapi/closeout_historical_test.go` for each checkout. The source is in this plan because the old writer lacks the current gateway fixture. Always compare the cost and delivery observed through the actual public codec.

<!-- history-probe -->
```go
package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-011

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/stateful"
)

func TestCloseoutHistoricalRows(t *testing.T) {
	mode := os.Getenv("HLLM_ROW_MODE")
	rows := os.Getenv("HLLM_ROW_DIR")
	switch mode {
	case "old-write", "base-read", "candidate-read", "candidate-write", "rollback-read":
	default:
		t.Fatal("unknown HLLM_ROW_MODE:", mode)
	}
	const message = `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}`
	const valid = `{"type":"web_search_call","status":"completed","action":{"type":"search","query":"valid"}}`
	const invalid = `{"type":"web_search_call","status":"completed","action":{"type":"unknown action","query":"dropped"}}`
	for _, tc := range []struct {
		name, wire string
		search     bool
	}{
		{"aggregate", `{"status":"completed","output_text":"answer","output":[{"type":"reasoning","id":"rs_1","summary":[]}]}`, false},
		{"valid", `{"status":"completed","output":[` + valid + "," + message + "]}", true},
		{"conflict", `{"status":"completed","output":[` + invalid + "," + valid + "," + message + "]}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, tc.wire)
			}))
			defer up.Close()
			opts := contractClientOptions(up)
			opts.Connections[0].BaseURL = "https://127.0.0.1:38515/v1"
			opts.Connections[0].SupportsWebSearch = true
			opts.EndpointPolicy.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, up.Listener.Addr().String())
			}
			cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{}}}
			opts.Cache = cache
			client, err := stateful.NewClient(opts)
			if err != nil {
				t.Fatal(err)
			}
			gate := newContractAPI(t, up)
			gate.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
			body := `{"model":"fixture","input":"hello","harden":{"cache":"cache"}`
			if tc.search {
				body += `,"tools":[{"type":"web_search"}]`
			}
			body += "}"
			path := filepath.Join(rows, tc.name+".json")

			if strings.HasSuffix(mode, "-write") {
				w := postOrdinary(gate, "/v1/responses", body)
				if w.Code != 200 || calls.Load() != 1 || cache.writes != 1 || len(cache.records) != 1 {
					t.Fatalf("writer HTTP=%d calls=%d writes=%d body=%s", w.Code, calls.Load(), cache.writes, w.Body)
				}
				for _, row := range cache.records {
					raw, err := json.Marshal(row)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, raw, 0600); err != nil {
						t.Fatal(err)
					}
					t.Logf("writer mode=%s version=%s hash=%s fileSHA256=%x", mode, row.CacheVersion, row.OperationHash, sha256.Sum256(raw))
				}
				return
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var row hardenllm.CacheRecord
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			cache.records[row.OperationHash] = row
			before := bytes.Clone(row.ProviderResult)
			wantReject := (tc.name == "conflict" && mode != "rollback-read") ||
				(tc.name == "aggregate" && mode != "candidate-read")

			var decoded responsesRequest
			w := httptest.NewRecorder()
			if !decodeGeneration(w, []byte(body), &decoded, true) {
				t.Fatal(w.Body)
			}
			prepared, ok := prepareResponses(w, decoded)
			if !ok {
				t.Fatal(w.Body)
			}
			req := prepared.Request
			req.ConnectionID, req.RecoveryPolicy, req.CacheMode = prepared.Connection, prepared.Recovery, prepared.Cache
			got, err := client.Call(t.Context(), req)
			if wantReject {
				if !errors.Is(err, hardenllm.ErrCacheIntegrity) || got.Cache.Served || got.Output != nil {
					t.Fatalf("expected cache integrity refusal: output=%v served=%t err=%v", got.Output, got.Cache.Served, err)
				}
			} else if err != nil || !got.Cache.Served || got.Output != "answer" {
				t.Fatalf("expected cached answer: output=%v served=%t err=%v", got.Output, got.Cache.Served, err)
			}
			wantHTTP := 200
			if wantReject {
				wantHTTP = 502
			}
			for _, stream := range []bool{false, true} {
				request := body
				if stream {
					request = strings.TrimSuffix(body, "}") + `,"stream":true}`
				}
				rec := postOrdinary(gate, "/v1/responses", request)
				if rec.Code != wantHTTP {
					t.Fatalf("stream=%t HTTP=%d body=%s", stream, rec.Code, rec.Body)
				}
				if wantReject {
					var resp struct{ Error struct{ Code string } }
					if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Error.Code != "upstream_error" {
						t.Fatalf("unexpected HTTP error: %s", rec.Body)
					}
				} else if !stream {
					var resp struct {
						Text string `json:"output_text"`
					}
					if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Text != "answer" {
						t.Fatalf("unexpected buffered answer: %s", rec.Body)
					}
				} else {
					var deltas strings.Builder
					for _, line := range strings.Split(rec.Body.String(), "\n") {
						data, ok := strings.CutPrefix(line, "data: ")
						if !ok {
							continue
						}
						var event struct{ Type, Delta string }
						if err := json.Unmarshal([]byte(data), &event); err != nil {
							t.Fatal(err)
						}
						if event.Type == "response.output_text.delta" {
							deltas.WriteString(event.Delta)
						}
					}
					if deltas.String() != "answer" {
						t.Fatalf("joined deltas=%q", deltas.String())
					}
				}
			}
			if calls.Load() != 0 || cache.writes != 0 || !bytes.Equal(before, cache.records[row.OperationHash].ProviderResult) {
				t.Fatalf("replay changed costs or persisted bytes: calls=%d writes=%d", calls.Load(), cache.writes)
			}
			t.Logf("reader mode=%s HTTP=%d calls=%d writes=%d fileSHA256=%x", mode, wantHTTP, calls.Load(), cache.writes, sha256.Sum256(raw))
		})
	}
}
```

## 10. Requirements Traceability Matrix

| Phase | REQ-### | TEST-### | Test Path | Command |
| --- | --- | --- | --- | --- |
| P00 | REQ-001 | TEST-005 | `internal/testkit/static_traceability_test.go` | `go test ./internal/testkit -run '^TestTraceability$' -count=1 -v` |
| P01 | REQ-002 | TEST-421 | `stateless_contract_test.go` | `public_case parse_error_with_slice_wrapper` |
| P01 | REQ-003 | TEST-421 | `stateless_contract_test.go` | `public_case missing_cache_store` |
| P01 | REQ-004 | TEST-421 | `stateless_contract_test.go` | `public_case assistant_output_type` |
| P02 | REQ-005 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `gateway_case TestOpenAIContractReasoningOnlyAggregate` |
| P03 | REQ-006 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `gateway_case TestResponsesSearchProjectionStructuredAggregate` |
| P03 | REQ-007 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `gateway_case TestResponsesSearchProjectionPreliminaryStatus` |
| P04 | REQ-008 | TEST-011 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` |
| P05 | REQ-009 | TEST-260 | `scripts/test/production_config_test.mjs` | `operator_contract` |
| P06 | REQ-010 | TEST-279 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` |

## 11. Execution log template

Start each phase Pending. Write implementation receipts in section 11 or a scratch log before the corresponding checkpoint. Keep final verification receipts against the tested commit in ignored `tmp/test-feedback/` or the review record so recording a result does not change the tested tree. Record exact counts for deterministic cases. For one timing observation, record n=1 and leave standard deviation and 95% CI inapplicable.

| Phase | Phase Status (Pending/Done) | Completed Steps | Quantitative Results (n, mean ± SD, 95% CI) | Issues/Resolutions | Failed Attempts | Deviations | Lessons Learned | ADR Updates | SHA and evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Done | S01 | 3/3 root names | Exempt checkout root | Prefix previously skipped root | None | Distinguish root from nested fixtures | None | `2bdfe54`, `p00.log` |
| P01 | Done | S01–S08 | 3 matched RED/GREEN selections and base control | Preserved error chain, progress, dynamic types | Slice panic, missing IDs, changed pointer | Re-reviewed trace and retry effects | Exercise public result and codec | None | `849246d`, `p01-*.log`; follow-up §11.1 |
| P02 | Done | S01–S04 | Exact Go, buffered and SSE replay | Admit verified aggregate, project on delivery | Native admission rejected reasoning-only answer | Follow-up constrained metadata | Keep native row separate from projected message | None | `87d59f9`, `aebfc03`, `p02-*.log` |
| P03 | Done | S01–S06 | Parsed search text and item status selections pass | Materialize original bytes; validate before pruning | Preliminary in-progress reply returned 200 and wrote one row | Hosted import failure resolved | Run architecture check alongside projection | None | `87d59f9`, `aebfc03`, `p03-*.log` |
| P04 | Done | S01–S03 | 9/9 reader cells; 0 additional calls/writes | Contradictory historical hit is rejected | Candidate aggregate initially rejected | Repeated after native fixes | Match digests within one writer | None | §11.2, `follow-holdout.log` |
| P05 | Done | S01–S02 | 42/42 controller tests; matrix, local, PR head, checked-out merge ref and release identified | Separate worker, gateway and changed web stages | Historical same-SHA evidence absent | Historical P05 criterion marked unmet | Read both directions with separate service identities | 022, 032, 036 clarifications | `follow-operator.log`, historical receipt and Git comparisons |
| P06 | Done | S01–S02 | 4 focused Go packages, 2 race packages, 10/10 local and hosted fast tasks | Preserved focused selectors and measured combined wall time | Gateway import failure, CLI fixture failure and timed-out hosted Go API runs and two local runner timeouts | Isolated the fixture and ordered overlapping suites | Verify the job and all task results at the same SHA | None | `d8d92ae6d2fb4cdbd8d25dd17003a3668091036c`, `p06-d8d92ae.log`, [hosted fast]( https://github.com/prls-co/harden-llm/actions/runs/46963440736/job/143757716426 ) |

### 11.1 Finding dispositions

| Review | Disposition and evidence |
| --- | --- |
| 30.1–4 | Reasoning-only aggregates replay and project an assistant message. Parsed-only native search keeps original answer bytes. Incomplete original items fail before pruning. The contradictory historical row deliberately fails integrity at the same cache key. See the P02–P04 cases and the writer/reader receipt below. |
| 30.5, 33.4, 34.1 | The PR 191 plan and release receipt identify the combined implementation, matrix, local, hosted and release sources. Independent per-phase receipts from that historical run are unavailable. The historical same-SHA criterion is recorded as unmet. |
| 33.1–3, 34.2–4 | API and ADR text attributes zero extra work to the failed lookup, identifies the components in the recorded release, confines v8 to eligible native search and explains why an explicit refresh may produce no usable citations. |
| 35.1–2 | Both runbooks restore the worker and gateway image/release identities before rollback checks. Worker readiness precedes gateway, with a separate web SHA when applicable. The controller suite and CHECK-001 exercise and audit these instructions, respectively. |
| 36.1 | Root-directory exemption covers all three names while nested excluded directories remain excluded. See P00. |
| Gemini 45.1–7, 46.1–6 | `executionRun` owns shared dispatch/attempt and cache sequencing. Clone helpers and `maps.Clone` replace repeated copying. Canonical protocol, contract errors, redacted observer starters and diagnostics counter copying have common owners. `runtime_fixtures_test.go` shares scripted executors, progress/deadline and cache fixtures. Path-specific preparation, clock and progress expectations are covered by the public and runtime suites. |
| Gemini 48.1–6 | Protocol-specific extraction, `executionRun`, `decideRecoveryStep`, separate search validation and copy-on-write projection, shared copies and fixtures implement the six consolidation suggestions. Preserve separate checks for refusal, malformed and absent data because their published outcomes differ. |
| Gemini 50, design 1–8 | Normalize protocol aliases, retain public constants and distinct type layouts, test duration units and trace keys, preserve the legacy search adapter and named observer arguments, bound error projection, verify path-specific progress and share copying while preserving serialized fields. The public client owns the outer call observation. |
| Gemini 50, usability 1–6 | Named optional effect interfaces, `Call.forExecutor`, explicit dispatch/cache-write facts, `NewSearchResult`, fresh pointer versus persisted value coverage and nil-safe `ConfigurationError` cover the six findings. Preserve the public execution interface, stage names and pointer behavior. A public API split or unconditional pointer normalization would change existing callers. |
| Gemini 53.1–6 | `extractParseEvidence` and final classification delimit repair effects. `prepareResponsesAdmission` isolates envelope setup. Public preflight matrices protect the two paths. Canonical protocols, `forExecutor` and the stage/attempt fixtures address the remaining sites. Test oracles use externally observable outcomes and independent stage strings. |
| 79.1–3 | `cf1b677` proves the exact three v3 artifact keys. `975e65e` proves encoding-time deadlines stop repair and restores literal stage expectations. `e3bd25d` bounds the subsequent observer effect. |
| 80.1–2, 81.1–2 | `955812f` rejects a pruned search-only answer and maltyped reasoning summaries on fresh and retained data. It preserves a substantive assistant answer and its original ID. `6271bcb` checks optional summary fields against OpenAPI and the typed decoder. |
| 83.1, 84.1 | Follow-up REDs reproduced an observer initiating a second dispatch with zero captured input, and OpenAPI allowing omitted fields while rejecting explicit null strings. Both now pass their respective owner and gateway tests. Job 85 produced no review because its agent failed workspace routing. |
| 86.1–2 | `7941522` checks declared OpenAPI metadata fields before caching. Case-distinct summary extensions survive JSON/SSE and the typed client reads only exact lowercase summary keys. The owner, gateway and actual HTTP-client regressions each failed first and then passed. |
| 87.1–2, 89.1–2 | Typed output decoding uses exact keys, selects semantic fields by item kind and preserves sparse assistant content. Unknown item, part and annotation fields survive delivery and cannot invalidate the typed answer. Actual HTTP-client and gateway tests failed first. |
| 88.1–6 | Base rollback starts at gateway. Batch readiness uses the controller transport and immutable checked worker ID. A selected web stage updates the image and both release variables. V2 permits, additive schema transactions and the historical PR merge-ref checkout are attributed to their actual owners. |
| 90.1 | The loopback CLI fixture returns an HTTP error on a broken authenticated request, then reports the captured assertion to the test. A deliberately malformed CLI body now fails promptly without waiting for the CLI timeout. The original fast-gate failure recorded a request without authorization but did not record its origin or path. |
| 91.1–3 | `087fab4` restores null-aggregate fallback when the only answer is sparse, clears stale decoded fields across opaque variants and makes the pre-gateway poller check explicit in the batch runbook. The public HTTP test failed before the fix and passed after it. Job 92 passed. |
| 93.1 | `68d73c2` gives the API, parity and observability suites an ordering rule only when the unit suite is already selected. Focused runner and benchmark selections execute the requested suite alone. Multi-task elapsed time spans earliest start to latest finish. The original hard dependency added an unrelated task and reported 30 ms for a 65 ms interval. Job 94 passed. |
| 95.1–2 | A deliberately failing gateway case and historical released reader returned success in a Bash conditional. The helpers now preserve each failing status; `check_gate_status` tests both paths. The tracked source records the qualified implementation and completed receipts separately. Read the exact-head local/hosted receipt from the Git notes ref named in the follow-up plan. |
| 96.1–3 | The notes publisher fetches the existing notes ref before appending. A fresh-clone fixture reproduced the rejected push and preserved both receipts with the corrected order. Section 9 of the follow-up plan loads the current injector against the historical helper definitions to reproduce the RED. EVAL-006 owns the shell fault experiment; TEST-049 retains its independently executable Node runner coverage. |
| 97.1–2 | P03.S03 explicitly invokes the historical RED subshell in the follow-up plan §9. A two-publisher fixture reproduced the race and verified three notes after fetching the remote tip into a separate ref, merging it, checking remote note/object identities and pushing the local receipt. |
| 98.1–3 | The receipt publisher attaches an exact blob with `git notes add -C`; a JSON fixture without a final newline survived a notes merge byte for byte. The plan combines current scheduling tests with the `48ef14c` manifest for a reproducible RED. Each frontend build is exercised independently. Dropping either ordering edge fails the corresponding subtest, dropping both fails both, and the full manifest passes. The test name uses the repository’s generic frontend terminology so the existing backend boundary check also passes. |
| 99.1–2 | Under `core.autocrlf=input`, default hashing normalized the CRLF JSON fixture. The publisher disables filters and preserves its original bytes, including an absent final newline. P03.S03 identifies the reversed start order and both failing one-slot subtests. |
| 100.1 | The retained output for the `48ef14c` manifest shows both Go test groups passing and both frontend subtests failing. P03.S03 attributes those observations to that manifest and identifies the separate benchmark and shell baselines. |
| 101.1 | The P03.S03 replay block reconstructs the unrelated GET against the old `3b63dbc` CLI fixture and runs the current interval assertion against the `84d8215` benchmark. It independently checks exit 1 and the expected missing-bearer, frontend-order and 30-versus-65 ms signatures. The current checkout executes the same Node selections for GREEN. |
| 102.1 | The replay checks both Go group passes, both frontend event-order assertion messages, exact suite pass/fail counts and zero skipped/cancelled cases. A distinct fixture-process failure produced the same subtest names and counts but the replay rejected it. The intended historical run passed the evidence checks. |

### 11.2 Historical compatibility receipt

Candidate implementation `6271bcb81e4b6cd08ec10bac5cacc81f21ef1354`. Each writer issued three provider calls and three writes, one per fixture. All nine readers used zero provider calls and zero writes. The local log `tmp/test-feedback/runtime-closeout/follow-holdout.log` records each per-file digest. The two search fixtures share an operation identity but use isolated files. A comparison to the digest of a different writer would be invalid because completion timestamps differ.

| Fixture | Old file SHA-256 | Candidate file SHA-256 | Old → released | Old → candidate | Candidate → released |
| --- | --- | --- | ---: | ---: | ---: |
| Aggregate | `ea1e5b2c5a6d390ef6ea4a0e35d851fbb2c4551ab9d7121a14c713d3943d14a4` | `69d7af4561b50a11facf0ee4120b01a5520479e830fa19ff799a9adde0572a49` | 502 | 200 | 502 |
| Valid search | `e3ca1809c1e68de26a1929442b70bfbd1ccbf354227a9b00f4469bcd6b7ea334` | `de1804d5dba321f03f155d4c2beee22dfd7892086e3348c50b0cf44d5e61c6d1` | 200 | 200 | 200 |
| Conflicting historical action | `339c51ec447904ff10b478e53f5a6e7ea8c1df63ba458f43538723f930c7cf6c` | `4599657b66d4b9879c053fcbdcb9f43f1c26bbdb96ada3c9ef144a16c3a9c8d3` | 502 | 502 | 200 |

## 12. Appendix: ADR index

See `docs/adr/README.md` for the indexed decisions.

- ADR-HLLM-015 — Use the lowest sufficient test tier, retain the assertion and measure existing gates.
- ADR-HLLM-022 — Preserve accounting and lossless replay, and bound cache integrity failures.
- ADR-HLLM-032 — Serve ordinary OpenAI Chat and Responses through one engine.
- ADR-HLLM-033 — The stateless core owns execution with injected effects, and the stateful wrapper owns their concrete construction.
- ADR-HLLM-036 — Project substantiated search evidence and enforce text-bound citation ranges.

## 13. Consistency check

The RTM covers ten requirements using existing catalog families and exact section 7.3 commands. P01–P03 add failing coverage before each behavioral repair and repeat the same selection after it. P00 qualifies an existing change, P04 measures cross-version behavior, P05 edits operator documentation and P06 qualifies the candidate. The operator reading complements the executable controller tests. Document validation found 13 required sections, seven ordered phases, 26 fully specified subtasks, six matched RED/GREEN pairs, ten matching RTM rows and five parseable evaluations. The historical writer and released reader passed all three fixtures, with zero reader calls and writes. The operator helper passed 42 controller tests and its Git/receipt comparisons. The six implementation changes passed their matched tests and the candidate and rollback readers produced all nine expected outcomes.
