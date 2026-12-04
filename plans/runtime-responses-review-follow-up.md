# Harden LLM runtime and Responses review follow-up

## 1. Metadata

| Project | Version | Owners | Date | Document ID |
| --- | --- | --- | --- | --- |
| Harden LLM | 1.1 | Go runtime, gateway and release maintainers | 2026-12-02 | PLAN-HLLM-RUNTIME-REVIEW-FOLLOW-UP |

**Complete on the feature branch.** The review began at `aebfc03`. It found a changed trace format, an extra paid retry, an unreliable stage-name oracle and Responses that could be cached but could not be delivered. All four follow-up phases and all seven phases of `plans/runtime-review-and-responses-closeout-plan.md` are complete. Section 11 identifies the qualified implementation commit. The branch includes the source, both plans and the historical-cache harness. Qualification of any later handoff commit is pending until its own §9 receipt exists. Production promotion requires a separate release decision.

## 2. Design consensus and trade-offs

| Topic | Verdict | Reason |
| --- | --- | --- |
| Trace format | DECISION | Preserve the exact keys already written under `harden-llm.trace.v3`. Public Go diagnostics have their own serialization. |
| Repair classification | FOR | JSON encoding invokes caller code. The runtime captures the category around encoding before notifying observers and applies parent deadline precedence after observation. |
| Recovery stage names | FOR | Literal expected strings let the existing test detect an accidental rename of any published stage. |
| Native Responses | DECISION | The provider sees the original item list. The runtime owns admission, including custom executors and cache hits. The gateway projects admitted answers into JSON and SSE. |
| Release scope | AGAINST an automatic promotion | The requested outcome is a verified feature-branch handoff. Production changes have a separate operator workflow. |

## 3. Stakeholder and system needs

- **Users and value.** Trace readers need stable field names. Go callers need accurate terminal errors and provider accounting. Responses clients need usable typed JSON and consistent streamed output. Operators need a reversible rollout with attributable evidence.
- **Existing work.** From base `60f11b6`, `2bdfe54` fixed traceability discovery, `849246d` restored public error, cache preflight and output-type contracts, `87d59f9` addressed aggregate projection, parsed-only search and unfinished items, and `aebfc03` restored the gateway import boundary. Preserve their regression tests.
- **Business goal and metrics.** Avoid an extra paid attempt and avoid caching unusable answers. Require the fresh, replay and typed-client regressions, independent checks of all six stage strings, all nine historical reader outcomes, and green local and hosted gates on one final SHA.
- **Scope.** Runtime diagnostics and recovery, native Responses normalization and admission, tests, existing operator docs and evidence. Excluded work includes migrations, provider calls over the public internet, browser testing, image publishing and deployment.
- **Dependencies and assumptions.** Both plan files must be available in the checkout. Historical Git objects, dependency caches, loopback TLS, pinned toolchains and access to the branch’s hosted workflow are required. Each fixture uses synthetic data and its own store.

## 4. Canonical requirements

| ID | Type | Acceptance |
| --- | --- | --- |
| REQ-001 | data | Each serialized v3 trace branch-cache object has the exact keys `Branch`, `GenerationTarget`, `Cache` with the recorded values. Outer `diagnostics.branchCaches` and public diagnostics keep their existing spellings. |
| REQ-002 | reliability | A parse error changed to wrap a deadline during successful repair-input encoding terminates as a timeout: one encoding, one dispatched attempt, one attempt’s cost, zero writes and no published output. |
| REQ-003 | int | The returned recovery stages match the six literal names in section 8 in order, including each early-success prefix. |
| REQ-004 | func | On an ordinary native request, an unsolicited search call cannot turn an aggregate plus reasoning into an admissible answer. A substantive matching assistant message in the same fixture still succeeds, with the unsolicited search omitted. |
| REQ-005 | int | Aggregate-only reasoning metadata delivered to the typed Responses client has a usable summary shape. Malformed fresh results fail before caching. Malformed retained rows fail integrity checks with zero new dispatches or writes. Valid summaries and opaque extensions survive. |
| REQ-006 | data | The three historical writer/reader combinations produce the nine statuses in section 8. Each reader preserves the stored bytes and performs zero provider calls and zero writes. |
| REQ-007 | int | Operator instructions identify coherent gateway and worker images, staged readiness and rollback. Historical matrix, local, hosted and release evidence identify their actual source commits. |
| REQ-008 | nfr | Every review finding has a recorded disposition. Each focused fast Go test lane selects the shared build and its own suite. The original ten fast tasks keep their commands and budgets. The integrated gate additionally selects `go-build`. The final tracked source, local fast/race results, hosted fast result and feature-branch head identify the same commit. |

Fresh native admission failure uses HTTP 502 and `NATIVE_OUTPUT_INVALID`; failed cache admission uses Go `ErrCacheIntegrity`. Retain provider ledger evidence for work already dispatched. Preserve provider observation ordering and the gateway’s public-client boundary.

```mermaid
flowchart LR
  Client[Responses client] --> Gateway[Gateway JSON or SSE]
  Gateway --> Core[Public Go client and runtime]
  Core --> Adapter[Provider adapter]
  Adapter --> Provider[Local TLS provider fixture]
  Core <--> Cache[Cache codec and store]
  Core --> Trace[V3 trace artifact]
```

```text
Go caller -> public client -> runtime -> injected executor or provider adapter
HTTP caller -> /v1/responses -> public client -> runtime admission
Runtime -> trace artifact and cache record
Release maintainer -> feature branch -> hosted fast workflow
```

## 5. Iterative implementation and test plan

Read `AGENTS.md` and `docs/liveview-go-testing-guidelines.md` before editing. Record `git status --short --branch`, `git rev-parse HEAD` and `git diff HEAD --stat`. Start a fresh checkout with §9. Execute the commands listed for each step separately, even when an earlier RED fails. Keep the `SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-###` tag in each touched test file.

**Controls.** `branch_limits: 1` feature branch. `reflection_passes: 2` diagnostic passes, fixture then owner. `early_stop%: 100` of required assertions. Solve one step at a time. A RED must reach its intended assertion. Commit after phase acceptance. Percentages below are estimates, ordered as confidence/robustness, internal/external interactions, complexity/feature creep/debt, YAGNI (5 = directly required), MoSCoW priority, scope and architecture changes. This plan is standards-informed.

| Risk | Trigger | Resume condition |
| --- | --- | --- |
| False regression | Empty selection, compile error or fixture setup failure | Correct the fixture and repeat the same selection. |
| Incompatible valid input | Valid assistant message, search or extension control fails | Narrow the change and pass both positive and negative controls. |
| Wrong evidence | File digest, operation identity or source differs | Recover the original input and repeat that comparison. |
| CI contention | A timed task fails while overlapping builds run | Inspect task intervals, preserve budgets and requalify the exact head. |

Proceed when every phase assertion passes. Escalate a missing external contract or unstable fixture. Stop if meeting the stated threshold requires a scope change. Changing a metric threshold requires an ADR.

### Phase P00: Trace readers retain the v3 artifact contract

REQ-001. The released trace and the separate public Go type define the two encodings. Validate the artifact a consumer actually receives.

Estimates: 97/98 · 2/1 · 15/1/1 · 5 · Must · local · 0. One internal type controls the changed keys.

- P00.S01 Expose the nested-key regression
  - Action: Populate one branch cache. Decode `artifacts[0].Content` into exact-key maps and compare cardinality, names and values.
  - Why now: Go struct unmarshalling accepts case differences.
  - Files/surfaces: `internal/traces/parity_test.go`, `ArtifactProjections`
  - Requirement link: REQ-001
  - Verification link: TEST-016
  - Verification mode: RED
  - Command/procedure: `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v`
  - Expected result: The v3 key assertion fails on camelCase.
  - Evidence produced: Failing key set.
  - Stop/escalate condition: An empty array invalidates this fixture.
  - Unlocks: P00.S02

- P00.S02 Restore the released field names
  - Action: Match the internal `BranchCache` representation at `60f11b6`. Correct the codec expectation and guard the array length.
  - Why now: The consumer failure identifies the serializer.
  - Files/surfaces: `internal/runtime/types.go`, `internal/runtime/diagnostics_test.go`
  - Requirement link: REQ-001
  - Verification link: TEST-016
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v`
  - Expected result: All three keys and values match §8.
  - Evidence produced: Matched pass and source diff.
  - Stop/escalate condition: A changed public type or schema version exceeds scope.
  - Unlocks: P00.S03

- P00.S03 Inspect the public serialization boundary
  - Action: No refactor needed. The existing JSON encoder emits the released names once the internal tags are corrected.
  - Why now: Verify the narrow scope of the green change.
  - Files/surfaces: `types.go`, `internal/runtime/types.go`
  - Requirement link: REQ-001
  - Verification link: TEST-016
  - Verification mode: VERIFY
  - Command/procedure: `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v`
  - Expected result: Redacted artifact passes. Public field spellings are preserved.
  - Evidence produced: Scoped diff and artifact result.
  - Stop/escalate condition: Revert any unintended public field change.
  - Unlocks: P00.S04

- P00.S04 Measure diagnostics round trips
  - Action: Exercise nil, zero and positive effective timeouts with a populated branch cache.
  - Why now: Confirm the other user of this representation.
  - Files/surfaces: `internal/runtime/diagnostics_test.go`
  - Requirement link: REQ-001
  - Verification link: TEST-284, EVAL-001
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v`
  - Expected result: Three duration rows and released nested fields pass.
  - Evidence produced: Codec output and P00 commit.
  - Stop/escalate condition: Any round-trip difference blocks P01.
  - Unlocks: P00 exit.

### Phase P01: Recovery uses the final attempt classification

REQ-002 and REQ-003. Validate dispatch, accounting and stage strings with an injected serializer and observer. A second scripted success makes an accidental retry visible.

Estimates: 95/97 · 3/1 · 30/2/2 · 5 · Must · local · 0. Two caller-controlled effects can change the observed error.

- P01.S01 Expose a stale retry decision
  - Action: Make successful `MarshalJSON` change the parse error to wrap a deadline. Separately let the finish observer change a nonparse error to a parse error after evidence capture. Keep the parent active.
  - Why now: Prove both unwanted second dispatches.
  - Files/surfaces: `internal/runtime/repair_test.go`
  - Requirement link: REQ-002
  - Verification link: TEST-462
  - Verification mode: RED
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v`
  - Expected result: The extra dispatch, recovered output or wrong terminal category fails.
  - Evidence produced: Per-case dispatch, encoding, ledger and write counts.
  - Stop/escalate condition: A cancelled parent masks the serialization case.
  - Unlocks: P01.S02

- P01.S02 Capture the post-encoding outcome
  - Action: Use initial classification to decide whether to extract parse evidence. Reclassify after encoding and before provider-finish observation. Apply the parent-context override after observation.
  - Why now: Only captured parse evidence can authorize repair.
  - Files/surfaces: `internal/runtime/attempt.go`, `executionRun.finalizeAttempt`
  - Requirement link: REQ-002
  - Verification link: TEST-462
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v`
  - Expected result: One paid dispatch, zero writes and the specified terminal error. Preserve cancellation and existing repair cases.
  - Evidence produced: Same-command pass.
  - Stop/escalate condition: Interface equality can panic on slice-backed errors.
  - Unlocks: P01.S03

- P01.S03 Restore independent recovery-stage expectations
  - Action: Use the six §8 literals in `recoveryStageOrder`. No refactor needed. The existing witness table covers every early-success prefix.
  - Why now: An oracle built from production constants misses a wire rename.
  - Files/surfaces: `internal/runtime/runtime_fixtures_test.go`, `internal/runtime/recovery_decisions_test.go`
  - Requirement link: REQ-003
  - Verification link: TEST-462
  - Verification mode: VERIFY
  - Command/procedure: `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v`
  - Expected result: All six success positions match the published strings.
  - Evidence produced: Witness output and literal oracle.
  - Stop/escalate condition: An expected value still derived from a production constant leaves this issue open.
  - Unlocks: P01.S04

- P01.S04 Measure the completed recovery path
  - Action: Repeat the accounting and stage selections with both changes present.
  - Why now: Qualify the combined runtime behavior.
  - Files/surfaces: `internal/runtime/repair_test.go`, `internal/runtime/recovery_decisions_test.go`
  - Requirement link: REQ-002, REQ-003
  - Verification link: EVAL-002
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v` and `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v`
  - Expected result: Deadline case has one encoding, one ledger and no published output.
  - Evidence produced: Both logs and P01 commits.
  - Stop/escalate condition: Any second dispatch blocks P02.
  - Unlocks: P01 exit.

### Phase P02: Native Responses remain deliverable on fresh and replayed calls

REQ-004 and REQ-005. Inspect original provider items before pruning, validate retained rows at runtime admission and verify delivered HTTP bytes with the public typed client.

Estimates: 94/96 · 3/2 · 43/3/3 · 5 · Must · provider, runtime and public client · 0. Each boundary sees a different representation.

- P02.S01 Expose unsolicited search before pruning
  - Action: Use the ordinary request and two fixtures in §8. Give each its own loopback gateway and counted cache. Assert status, calls, writes and original message ID.
  - Why now: Only the provider adapter sees the unmodified list.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`
  - Requirement link: REQ-004
  - Verification link: TEST-403
  - Verification mode: RED
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v`
  - Expected result: Reasoning plus unsolicited search incorrectly succeeds or writes. The assistant control succeeds.
  - Evidence produced: Both HTTP results and counters.
  - Stop/escalate condition: A request declaring search tools tests another route.
  - Unlocks: P02.S02

- P02.S02 Reject the disqualified aggregate
  - Action: Evaluate the original items before `acceptedNativeResponse` compacts its slice. Keep a substantive assistant message admissible and omit its unsolicited search item.
  - Why now: Pruning destroys evidence needed for admission.
  - Files/surfaces: `internal/providers/normalize.go`, `internal/runtime/native_admission.go`
  - Requirement link: REQ-004
  - Verification link: TEST-403
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v`
  - Expected result: Negative 502/one dispatch/zero writes. Control 200/one dispatch/one write and original ID.
  - Evidence produced: Matched gateway results.
  - Stop/escalate condition: Rejecting the positive control blocks the next step.
  - Unlocks: P02.S03

- P02.S03 Expose incompatible metadata and sparse decoding
  - Action: Add malformed, omitted, null and extension rows from §8 to the fresh/replay table. Decode delivered JSON through the real HTTP client. Cover null aggregate plus sparse answer and reuse of a previously populated part or annotation.
  - Why now: Protect both runtime admission and typed delivery before editing either.
  - Files/surfaces: `internal/runtime/native_admission_test.go`, `internal/gateway/httpapi/native_response_test.go`, `httpclient/responses_test.go`
  - Requirement link: REQ-005
  - Verification link: TEST-403, TEST-422
  - Verification mode: RED
  - Command/procedure: `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v` and `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v` and `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v`
  - Expected result: Each owner-specific defect fails at its assertion. Valid controls still pass.
  - Evidence produced: Separate logs for all three selections.
  - Stop/escalate condition: A different schema, request or transport error masks the defect.
  - Unlocks: P02.S04

- P02.S04 Validate declared fields and decode each item kind
  - Action: Follow `api/openapi.yaml` for known metadata fields and nullability. Decode exact lowercase wire keys by variant. Keep opaque JSON extensions. Reconstruct missing aggregate text from decoded message parts, including sparse parts. Replace prior part/annotation fields on successful decode.
  - Why now: The failing rows identify the smallest admission and decoder changes.
  - Files/surfaces: `internal/runtime/native_admission.go`, `httpclient/responses.go`, `api/openapi.yaml`
  - Requirement link: REQ-005
  - Verification link: TEST-403, TEST-422
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v` and `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v` and `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v`
  - Expected result: Bad fresh data never writes. Invalid retained data never dispatches. Sparse and ordinary structured answers reconstruct correctly.
  - Evidence produced: Same three selections and matched counters.
  - Stop/escalate condition: An unknown variant must not contribute answer text.
  - Unlocks: P02.S05

- P02.S05 Verify the projection boundary
  - Action: No refactor needed. Common runtime admission and the public client each own one conversion. Inspect imports and execute the architecture assertion.
  - Why now: A previous hosted run caught a gateway import of an internal runtime package.
  - Files/surfaces: `internal/gateway/httpapi`, `internal/testkit`
  - Requirement link: REQ-004, REQ-005
  - Verification link: EVAL-003
  - Verification mode: VERIFY
  - Command/procedure: `go test ./internal/testkit -run '^TestImplementationBoundaries$' -count=1`
  - Expected result: Gateway uses the public execution contract.
  - Evidence produced: Architecture assertion.
  - Stop/escalate condition: An internal runtime import blocks qualification.
  - Unlocks: P02.S06

- P02.S06 Measure buffered and streamed replay
  - Action: Run the ordinary and search contracts, including parsed-only answer bytes and preliminary statuses.
  - Why now: Qualify native-search controls after ordinary-path changes.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`, `internal/gateway/httpapi/web_search_projection_test.go`
  - Requirement link: REQ-004, REQ-005
  - Verification link: EVAL-003
  - Verification mode: MEASURE
  - Command/procedure: `ordinary_contract && search_contract && go test ./internal/testkit -run '^TestImplementationBoundaries$' -count=1`
  - Expected result: Expected JSON and SSE terminal payloads, literal answer and replay counters.
  - Evidence produced: Projection logs and P02 commits.
  - Stop/escalate condition: Changed valid search text or extra provider work blocks P03.
  - Unlocks: P02 exit.

### Phase P03: Operators can reproduce the branch handoff

REQ-006 through REQ-008. Exercise three source revisions, review scoped rollout instructions and compare the actual tested Git and runner identities.

Estimates: 95/97 · 4/2 · 33/2/2 · 5 · Must · repository and hosted CI · 0. Qualification depends on original stored bytes and exact source identity.

- P03.S01 Audit rollout and release attribution
  - Action: Execute the scoped controller tests and §7.4 walkthrough. Compare receipt fields and Git identities in §8.
  - Why now: The operator edits already exist and need independent evidence.
  - Files/surfaces: `docs/self-hosting.md`, `docs/cpa-batch-jobs.md`, `plans/gateway-image-build-deployment-spec.md`, historical receipt
  - Requirement link: REQ-007
  - Verification link: TEST-260
  - Verification mode: VERIFY
  - Command/procedure: `operator_contract`
  - Expected result: 42 controller cases and the Git/receipt comparisons pass.
  - Evidence produced: Controller output and operator walkthrough.
  - Stop/escalate condition: A stale worker, mismatched image or wrong checked-out SHA blocks handoff.
  - Unlocks: P03.S02

- P03.S02 Measure the historical replay matrix
  - Action: Write three isolated files per writer. Read each named file, count provider calls/writes and compare its digest with that writer’s digest.
  - Why now: Exercise retained data before qualifying the release candidate.
  - Files/surfaces: `client_cache_test.go`, parent plan §9 Go overlay
  - Requirement link: REQ-006
  - Verification link: TEST-011, EVAL-004
  - Verification mode: MEASURE
  - Command/procedure: `go test . -run '^TestCacheReplay$' -count=1` and `history_probe all`
  - Expected result: All nine §8 outcomes, zero reader work and unchanged bytes.
  - Evidence produced: Six writer digests and nine reader records.
  - Stop/escalate condition: A reader miss, mutation or unexpected hit blocks handoff.
  - Unlocks: P03.S03

- P03.S03 Expose CLI fixture and scheduling regressions
  - Action: Send an unrelated GET to the CLI stub; exercise missing and valid credentials. For runner changes assert focused selection and ordering with process events. Exercise sequential and overlapping benchmark intervals. Inject exit codes 71 and 72 into the gateway and released-reader helpers.
  - Why now: Two hosted API timeouts and an unbounded failing fixture need reproducible oracles.
  - Files/surfaces: `scripts/test/run_progress_test.mjs`, `scripts/test/run_test_tier_test.mjs`, `scripts/test/test_resource_measurement_test.mjs`, parent plan §9
  - Requirement link: REQ-008
  - Verification link: TEST-257, TEST-049, TEST-275, EVAL-006
  - Verification mode: RED
  - Command/procedure: Use the P03.S03 replay block in §9 for `node --test scripts/test/run_progress_test.mjs`, `node --test --test-name-pattern 'TEST-049 fast' scripts/test/run_test_tier_test.mjs` and `node --test --test-name-pattern 'TEST-275 parallel benchmark' scripts/test/test_resource_measurement_test.mjs`. For EVAL-006 execute the separate historical subshell in §9 whose final command is `check_gate_status`.
  - Expected result: Before CLI fixture isolation, the unrelated request fails the fixture assertion. With the `81e4924` scheduling test and the `48ef14c` manifest, the Go ordering, focused selection and invalid-edge checks pass. Both `frontend-ui-package` and `frontend-deterministic` fail because contracts start first. Against the `84d8215` benchmark implementation, the interval assertion sees 30 ms instead of 65 ms. Against the `939236e` Bash helpers, EVAL-006 sees two zero statuses and exits 1.
  - Evidence produced: Named REDs and the original hosted reports.
  - Stop/escalate condition: Keep fixture authorization, request-body assertions and timeout thresholds.
  - Unlocks: P03.S04

- P03.S04 Isolate the fixture and order only selected workloads
  - Action: Accept CLI assertions only on `/v1/responses`. Finish malformed requests with 400 and surface the captured assertion. Give parity, API and observability `runAfter` edges to the selected unit suite. Order the runner-contract suite after both selected Phoenix builds. Validate unknown edges and cycles. Measure combined wall time from first start to last finish. Propagate critical shell command failures explicitly, including in Bash conditionals.
  - Why now: Failures distinguish fixture ownership, scheduler ordering and incorrect elapsed-time accounting.
  - Files/surfaces: `scripts/test/run_progress_test.mjs`, `test/test-tiers.json`, `scripts/run-test-tier.mjs`, `scripts/benchmark-test-feedback.mjs`, parent plan §9
  - Requirement link: REQ-008
  - Verification link: TEST-257, TEST-049, TEST-275, EVAL-006
  - Verification mode: GREEN
  - Command/procedure: `node --test scripts/test/run_progress_test.mjs` and `node --test --test-name-pattern 'TEST-049 fast' scripts/test/run_test_tier_test.mjs` and `node --test --test-name-pattern 'TEST-275 parallel benchmark' scripts/test/test_resource_measurement_test.mjs` and `check_gate_status`
  - Expected result: Missing token sends zero calls. Valid CLI sends one. Focused suites run alone. Combined Go suites start after unit, and runner contracts follow the selected Phoenix builds. Benchmark yields 65 ms and 35 ms. Injected exit codes reach the caller.
  - Evidence produced: Matched passes and hosted task intervals.
  - Stop/escalate condition: Changing a timeout, skipping a task or synthesizing a missing interval invalidates acceptance.
  - Unlocks: P03.S05

- P03.S05 Reconcile findings and inspect the checkpoint
  - Action: Reconcile the parent plan §11 ledger. Inject gateway status 71 and released-reader status 72 with `check_gate_status` and require both statuses to propagate inside a Bash conditional. Inspect `git diff --cached --stat`, `git diff --cached --check` and the staged patch. No refactor needed. The runner already owns selection, task ordering and elapsed timestamps.
  - Why now: A clean, complete checkpoint is the input to final gates.
  - Files/surfaces: Parent plan §11, `scripts/verify-test-tiers.mjs`, both tracked plans
  - Requirement link: REQ-008
  - Verification link: EVAL-006, TEST-279
  - Verification mode: VERIFY
  - Command/procedure: `check_gate_status` and `node scripts/verify-test-tiers.mjs`
  - Expected result: Eleven selected fast tasks, including `go-build`, and a scoped, clean commit.
  - Evidence produced: Finding dispositions and commit ID.
  - Stop/escalate condition: Unrelated or missing source blocks qualification.
  - Unlocks: P03.S06

- P03.S06 Qualify the exact feature-branch head
  - Action: Run the three local gates, push the feature branch and follow §9 to verify hosted fast. Repeat on a documentation-only final head. Retain the receipt outside tracked source.
  - Why now: The tested source, branch head and hosted checkout must agree.
  - Files/surfaces: `Makefile`, `.github/workflows/test-hierarchy.yml`, parent plan §9
  - Requirement link: REQ-006, REQ-007, REQ-008
  - Verification link: EVAL-005
  - Verification mode: MEASURE
  - Command/procedure: `operator_contract && history_probe all && final_gate`
  - Expected result: Local and hosted gates pass on the same SHA. Tree is clean.
  - Evidence produced: Local report, hosted URL, remote SHA and matrix.
  - Stop/escalate condition: Diagnose the first failing assertion or task before resuming.
  - Unlocks: P03 exit.

## 6. Evaluations

```yaml
- {id: EVAL-001, purpose: dev, metrics: [artifact_key_set, duration_round_trips], thresholds: [exact_released_keys, all_rows_pass], seeds: [fixed_UTC], runtime_budget: 30s}
- {id: EVAL-002, purpose: adversarial, metrics: [encodes, dispatches, writes, stages], thresholds: [1, 1, 0, 6_exact_names], seeds: [scripted_executor], runtime_budget: 30s}
- {id: EVAL-003, purpose: adversarial, metrics: [negative_HTTP, positive_HTTP, extra_replay_dispatches, architecture_violations], thresholds: [502, 200, 0, 0], seeds: [private_TLS_response], runtime_budget: 90s}
- {id: EVAL-004, purpose: holdout, metrics: [matching_cells, reader_calls, reader_writes, altered_files], thresholds: [9, 0, 0, 0], seeds: [aggregate, valid, conflict], runtime_budget: 5m}
- {id: EVAL-005, purpose: holdout, metrics: [failed_local_gates, failed_hosted_fast_jobs, distinct_final_SHAs], thresholds: [0, 0, 1], seeds: [committed_candidate], runtime_budget: "30m plus hosted queue"}
- {id: EVAL-006, purpose: adversarial, metrics: [ordinary_status, historical_reader_status], thresholds: [71, 72], seeds: [injected_gateway_failure, injected_reader_failure], runtime_budget: 30s}
```

Use the exact phase commands. For EVAL-001 combine the P00 artifact and codec results. For EVAL-002 combine the two P01 test selections. The thresholds describe behavior; elapsed-time budgets guide scheduling.

## 7. Tests

### 7.1 Test inventory

Go uses `testing`, loopback `net/http/httptest` and the repository’s scripted executors in root and `internal/**/*_test.go`. Controller tests use Node’s built-in runner under `scripts/test/*_test.mjs`. The existing fast gate also selects Phoenix ExUnit/LiveViewTest under `frontend/**/test/**/*_test.exs` and dependency-free client tests. Use the selectors below from the repository root.

### 7.2 Test suites overview

| Suite | Purpose and runner | Command | Budget and timing |
| --- | --- | --- | --- |
| Unit | Go diagnostics, repair and recovery | `go test ./internal/runtime ./internal/traces -count=1` | 60 s, before checkpoint |
| Integration | In-process provider and gateway contracts | `go test ./internal/providers ./internal/gateway/httpapi -count=1` | 2 min, before checkpoint |
| Static | Formatting, vet and task registration | `make format && make lint && node scripts/verify-test-tiers.mjs` | 5 min, final local gate |
| Data compatibility | Go overlay, archived revisions and schema-4 rows | `history_probe all` | 5 min, final local gate |
| Fast CI | Browser-free Go, Phoenix and Node hierarchy | `make test-fast` | 20 min, final local and hosted candidate |

### 7.3 Test definitions

Run from the repository root. Go uses `-count=1`, the default test timeout, scripted providers, per-case storage and fixed inputs. Node tests use private processes or literal intervals. Section 9 loads Bash helper commands. Times below are warm estimates.

| ID and name | Type | Verifies | Test path | Exact command | Fixture and pass criteria | Time |
| --- | --- | --- | --- | --- | --- | --- |
| TEST-016 V3 artifact | unit | REQ-001 | `internal/traces/parity_test.go` | `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v` | One populated exact-key artifact matches §8. | 2–15 s |
| TEST-284 Diagnostics codec | unit | REQ-001 | `internal/runtime/diagnostics_test.go` | `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v` | Nil, zero and positive timeouts round-trip in milliseconds. | 2–15 s |
| TEST-462 Attempt outcome | unit | REQ-002 | `internal/runtime/repair_test.go` | `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v` | Active parent, two scripted attempts. Only the first ledger is charged. | 2–15 s |
| TEST-462 Stage names | unit | REQ-003 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v` | Success at each of six positions yields the exact prefix in §8. | 2–15 s |
| TEST-403 HTTP delivery | integration | REQ-004, REQ-005 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v` | Private TLS provider and counted cache. Assert JSON, SSE, status, IDs and cost. | 2–30 s |
| TEST-403 Admission | unit | REQ-005 | `internal/runtime/native_admission_test.go` | `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v` | Scripted fresh and seeded malformed results meet §4. Valid extensions survive replay. | 2–15 s |
| TEST-422 Public decoder | integration | REQ-005 | `httpclient/responses_test.go` | `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v` | One loopback call per response. Exact keys, opaque variants, sparse text and receiver reuse satisfy §8. | 2–15 s |
| TEST-011 Cache replay | integration | REQ-006 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` | Private store returns the original result and producer identity. §8 adds the cross-version holdout. | 2–15 s |
| TEST-260 Scoped controller | unit | REQ-007 | `scripts/test/production_config_test.mjs` | `operator_contract` | Synthetic descriptor and five historical Git identities agree with the receipt and two-path release delta. | 2–30 s |
| TEST-257 Headless CLI | integration | REQ-008 | `scripts/test/run_progress_test.mjs` | `node --test scripts/test/run_progress_test.mjs` | Private loopback, inert token and local subprocess. Expect GET 404, zero/one Responses calls and terminal SSE. | 1–15 s |
| TEST-049 Selected task order | integration | REQ-008 | `scripts/test/run_test_tier_test.mjs` | `node --test --test-name-pattern 'TEST-049 fast' scripts/test/run_test_tier_test.mjs` | Real manifest and owned fixture processes. Assert focused membership, event order and invalid-edge rejection. | 1–10 s |
| TEST-275 Elapsed time | unit | REQ-008 | `scripts/test/test_resource_measurement_test.mjs` | `node --test --test-name-pattern 'TEST-275 parallel benchmark' scripts/test/test_resource_measurement_test.mjs` | Fixed intervals yield 65 and 35 ms. A missing multi-task interval gives an unaccepted measurement. | <2 s |
| TEST-279 Registration | static | REQ-008 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` | The fast selection includes the ten original tasks and `go-build` and passes repository selection checks. | 2–30 s |

### 7.4 Operator reading

**CHECK-001.** Read section 2 of `docs/self-hosting.md`, sections 5–6 of `plans/gateway-image-build-deployment-spec.md` and section 2.1 of `docs/cpa-batch-jobs.md`. Walk promotion and rollback separately. Write down the two service images and SHAs, descriptor fields, scoped check/apply order, controller exit-code actions, worker readiness output, poller and gateway health checks, and when the web image has a separate SHA. Compare with section 8. Record the heading for any discrepancy. This is a document walkthrough using synthetic identities.

## 8. Data contract

- **Trace.** Parse the redacted trace artifact stored by `ArtifactProjections`. Use an exact string-key map at the branch-cache level. Verify the sample branch `original`, the populated target and `miss` status. Preserve the outer v3 schema and the public camelCase fields in `types.go`.
- **Repair.** Use a ten-token, exact-cost synthetic ledger for the first dispatched attempt. The runtime fixture already supplies seven input tokens, three output tokens and cost 0.25. Require `errors.Is(err, context.DeadlineExceeded)`, a timeout attempt classification, nonretryable outcome and zero cache writes. Stage literals in order are `original.generate`, `original.repair.initial`, `original.repair.escalation`, `rerun.generate`, `rerun.repair.initial`, `rerun.repair.escalation`.
- **Ordinary search fixture.** Request body `{"model":"fixture","input":"hello","harden":{"cache":"cache"}}`. Provider body has `status:"completed"`, `output_text:"answer"` and output items `{"type":"reasoning","summary":[]}` and `{"type":"web_search_call","status":"completed"}`. Positive control appends `{"type":"message","id":"msg_original","role":"assistant","content":[{"type":"output_text","text":"answer"}]}`.
- **Reasoning fixture.** Use the strict integer-`n` request format from `TestResponsesSearchProjectionStructuredAggregate` with ordinary routing: omit search tools. Supply aggregate string `{ "n": 1 }`; Go value is the equivalent object. Test `summary:"bad"`, `summary:[1]` and `summary:[{"type":"summary_text","text":7}]`. Controls include omitted summary, `[]`, and `[{"type":"summary_text","text":"why","vendor":"keep"}]`. Preserve an opaque top-level item extension as well. Distinguish omitted fields from explicit null according to OpenAPI. `Summary`, `Type` and `TEXT` are case-distinct extensions. With null `output_text`, an assistant message and an omitted part discriminator can supply the only answer. Opaque variants must neither contribute text nor retain a previous decode’s fields.
- **History.** In order, use aggregate-only, valid native search, then conflicting ID-less historical search actions. Retain cache payload schema 4 and `operation-v2`. Each writer dispatches once and writes once per fixture. Each reader dispatches and writes zero times. Compare the digest from the same produced file.
- **Operator procedure.** Update gateway and worker image overrides, expected image identities and release metadata before the first scoped check. Check/apply the worker, run `batch-upgrade` and require `v2_ready`, expected pool and matching active generation, and fresh workflow, control-activity and provider-activity pollers. Check/apply gateway at the same SHA, verify identity and health. Before a selected web check, set its image override, expected image ID, and both release variables to the separately certified web identity. Base-descriptor rollback starts at gateway. Run batch readiness against the checked worker container ID with the controller’s Docker transport settings. A positive current V2 permit count is compatible with readiness. Exit 0 means equivalent, 2 requires review of differences, 1 requires diagnosis. Rollback restores only relevant checkpoint fields into the current descriptor.
- **Evidence inventory.** Review `docs/adr/ADR-HLLM-022-recovery-integrity-boundaries.md`, `docs/adr/ADR-HLLM-032-openai-inference-contract.md`, `docs/adr/ADR-HLLM-036-search-citation-evidence.md`, `docs/api-and-library.md`, `docs/release-certification.md`, `docs/self-hosting.md`, `plans/gateway-image-build-deployment-spec.md`, `plans/pr-191-remediation-phase-plan.md` and `plans/evidence/harden-llm/pr-191/production-release/receipt.json`. Historical sources are matrix `215f704`, local gates `a49bb79`, PR head `082d846` and hosted fast merge ref `10a9185`, release `c43f467`. Only `test/test-tiers.json` and the historical remediation plan differ between the matrix and release. Keep new candidate outcomes in its own execution log.
- **Privacy.** Use synthetic errors, provider responses and isolated cache files. Persist bounded test observations and digests. Keep bearer tokens, raw production rows and private session material outside the repository.

| Writer → reader | Aggregate | Valid search | Conflicting historical actions |
| --- | ---: | ---: | ---: |
| Historical `780c734` → released `c43f467` | 502 | 200 | 502 |
| Historical → candidate | 200 | 200 | 502 |
| Candidate → released | 502 | 200 | 200 |

The last cell is a hit because the candidate writer retains the correct action. The qualified implementation reproduced all nine cells. Repeat the matrix after any subsequent change to native admission or the cache codec.

## 9. Reproducibility

Use Linux, Bash, Git, Python 3, Go 1.26.11, Node 22.22.1, Elixir 1.20.2 and OTP 28.4.3. One ordinary development machine with loopback TCP suffices. Use a full checkout with historical objects and existing frontend dependencies. The release probe works in temporary archives; it needs neither Docker nor a GPU. The following setup reads the executable harness from the original plan.

```bash
export PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH
source <(awk '/^<!-- closeout-commands -->$/ {getline; active=1; next} active && /^\x60\x60\x60$/ {exit} active {print}' plans/runtime-review-and-responses-closeout-plan.md)
declare -F check_gate_status operator_contract ordinary_contract search_contract history_probe final_gate
```

For P03.S03, run this block from the repository root. It combines the regressions from the qualified `81e4924` checkout with their unfixed implementations. That checkout predates the shared Go build prerequisite. The CLI fixture comes from `3b63dbc`; insert one GET with a bounded signal before its credential checks. The original request handler sees missing authorization and expects its synthetic bearer. The runner uses the `48ef14c` manifest, where Go selection already passes and each frontend ordering edge fails. The benchmark uses the interval assertion from that checkout with only its implementation taken from `84d8215`. Each Node command must exit 1 with its exact pass/fail population and zero skipped or cancelled cases. The two Go groups must pass and each frontend failure must report its event-order assertion. The complete block exits 0 only after matching the three historical regressions. The printed directory contains the three logs. For GREEN execute the same Node commands from the current checkout as listed in P03.S04.

```bash
(
  set -euo pipefail
  scratch_red=$(mktemp -d)
  printf 'P03 RED evidence directory %s\n' "$scratch_red"
  git archive 81e492446c76c2491e81d8c3433308fcc919189f scripts test frontend/packages/harden_llm_ui/assets/js | tar -x -C "$scratch_red"
  git show 48ef14c:test/test-tiers.json > "$scratch_red/test/test-tiers.json"
  git show 84d8215:scripts/benchmark-test-feedback.mjs > "$scratch_red/scripts/benchmark-test-feedback.mjs"
  git show 3b63dbc:scripts/test/run_progress_test.mjs > "$scratch_red/scripts/test/run_progress_test.mjs"
  cd "$scratch_red"

  python3 - <<'PY'
from pathlib import Path
path = Path("scripts/test/run_progress_test.mjs")
source = path.read_text()
anchor = "  const execute = (environment, args) =>"
assert source.count(anchor) == 1
stimulus = '  await fetch(new URL("/", endpoint), { signal: AbortSignal.timeout(2_000) });\n'
path.write_text(source.replace(anchor, stimulus + anchor))
PY

  expect_red() {
    local log=$1 passes=$2 failures=$3 status=0
    shift 3
    "$@" > "$log" 2>&1 || status=$?
    cat "$log"
    test "$status" -eq 1
    grep -Fxq "# pass $passes" "$log"
    grep -Fxq "# fail $failures" "$log"
    grep -Fxq "# skipped 0" "$log"
    grep -Fxq "# cancelled 0" "$log"
  }

  expect_red cli.log 6 1 node --test scripts/test/run_progress_test.mjs
  grep -Fq '+ undefined' cli.log
  grep -Eq "^[[:space:]]*expected: 'Bearer fixture-api-token'$" cli.log
  expect_red ordering.log 2 3 node --test --test-name-pattern 'TEST-049 fast' scripts/test/run_test_tier_test.mjs
  grep -Eq '^ok [0-9]+ - TEST-049 fast Go suites reuse the unit build and can run independently$' ordering.log
  grep -Eq '^ok [0-9]+ - TEST-049 fast Go suites reject invalid scheduling edges$' ordering.log
  for build in frontend-ui-package frontend-deterministic; do
    grep -Eq "^[[:space:]]*not ok [0-9]+ - $build$" ordering.log
    # Only the event-order assertion uses the bare build ID as its error.
    grep -Eq "^[[:space:]]*error: '$build'$" ordering.log
  done
  expect_red interval.log 0 1 node --test --test-name-pattern 'TEST-275 parallel benchmark' scripts/test/test_resource_measurement_test.mjs
  grep -Fq '30 !== 65' interval.log
  grep -Eq '^[[:space:]]*expected: 65$' interval.log
  grep -Eq '^[[:space:]]*actual: 30$' interval.log
)
```

To reproduce the historical EVAL-006 failure, first load the current harness above. In a subshell, replace its helpers with the definitions from `939236e`, which has no `check_gate_status` function. The current fault injector remains available in that subshell. The outer shell retains the corrected helpers for the matching GREEN command.

```bash
(
  source <(git show 939236e:plans/runtime-review-and-responses-closeout-plan.md |
    awk '/^<!-- closeout-commands -->$/ {getline; active=1; next} active && /^\x60\x60\x60$/ {exit} active {print}')
  check_gate_status
)
```

Expect `ordinary=0 history=0` and process status 1 at RED. In the original shell run `check_gate_status` and expect `ordinary=71 history=72` and status 0. The printed temporary archive can be removed after saving the result. Record this evaluation separately from the TEST-049 Node scheduling test.

Before each checkpoint, inspect `git diff --cached --stat`, `git diff --cached --check` and `git diff --cached`. Use explicit paths. After committing, `final_gate` requires a clean tree, runs the four focused Go packages, root/runtime race tests, format, vet and `make test-fast`, then checks whitespace and cleanliness again. Save stdout/stderr with the command exit code in ignored `tmp/test-feedback/runtime-closeout/`. Use a shell with `set -o pipefail` when piping output through `tee`.

For the checkpointed feature branch, push and locate the exact-SHA fast run. Push events ignore docs and plans. If the push did not schedule fast CI, run the dispatch line once. Inspect the fast job as well as the workflow conclusion.

```bash
branch=$(git branch --show-current)
candidate=$(git rev-parse HEAD)
test "$branch" = fix/runtime-responses-closeout
git push origin "$branch"
git ls-remote --exit-code origin "refs/heads/$branch"
gh run list --workflow test-hierarchy.yml --branch "$branch" --commit "$candidate" --json databaseId,headSha,status,conclusion,url
# Only if an exact-SHA run is absent after the push is registered
gh workflow run test-hierarchy.yml --ref "$branch" -f suite=fast
# After the run appears, use its actual ID from the list
```

Choose the feature branch's push or manual fast run from the list. With `run_id` set to that ID, wait for completion and pin the qualifying attempt.

```bash
gh run watch "$run_id" --exit-status
attempt=$(gh run view "$run_id" --json attempt --jq .attempt)
attempt_api="repos/{owner}/{repo}/actions/runs/$run_id/attempts/$attempt"
attempt_json=$(gh api "$attempt_api")
hosted_head=$(jq -er '.head_sha' <<< "$attempt_json")
hosted_run=$(gh run view "$run_id" --json url --jq .url)
jq -e --arg sha "$candidate" --arg branch "$branch" --argjson n "$attempt" '
  .head_sha == $sha and .head_branch == $branch and .run_attempt == $n
  and .path == ".github/workflows/test-hierarchy.yml" and .conclusion == "success"
  and (.event == "push" or .event == "workflow_dispatch")' <<< "$attempt_json"
fast_job=$(gh api "$attempt_api/jobs" | jq -er '.jobs[] | select(.name == "fast T0-T2" and .conclusion == "success") | .html_url')
artifact_dir=$(mktemp -d)
printf 'Downloaded hosted report directory %s\n' "$artifact_dir"
gh run download "$run_id" --dir "$artifact_dir" --name "harden-llm-runner-reports-${run_id}-${attempt}-fast"
# Remove $artifact_dir after recording its SHA-256 and timings in final-receipt.json.
```

Write the final receipt to `tmp/test-feedback/runtime-closeout/final-receipt.json` using the following observations.

| Receipt fields | Evidence |
| --- | --- |
| `localHead`, `remoteHead` | Local gate's clean checkout and the remote feature-branch ref. |
| `hostedHead`, `hostedRun`, `hostedAttempt`, `fastJob` | Save `hosted_head` (the pinned attempt's `head_sha`), `hosted_run` (the canonical URL from the workflow-run lookup), integer `attempt` and `fast_job` from the commands above. |
| `localAndHostedReports` | Two entries. Read the local gate's named report for `source: local` and the downloaded attempt artifact for `source: github-actions`. Record the original path, raw byte `sha256`, `manifestSha256`, `seed`, `accepted` and the `tasks` map of task ID to wall time in milliseconds. |
| `focusedPackages`, `racePackages`, `controllerTests`, `format`, `lint`, `diffCheck`, `worktree` | Record counts from the local gates and their observed pass and cleanliness results. §9 of the commit-readiness plan defines the accepted types and values. |
| `roborev` | Record the reviewed `head`, job, verdict and number of findings from that commit's review. |
| `history`, `localLog` | Record the three fixtures, both writer digest sets, the nine reader outcomes with costs and digests, and the local gate log path. |

Before adding a Git note, set `HLLM_RECEIPT_FILE` to the absolute path of this file and execute the EVAL-004 block in §9 of `plans/runtime-responses-commit-readiness.md` in a subshell. A failed check leaves the commit pending. For an independent read after publication, leave `HLLM_RECEIPT_FILE` unset and repeat EVAL-004 against the fetched Git note. Production, browser and live-provider acceptance have separate receipts.

Fetch the existing published notes history first, then append the receipt once for the tested SHA. A concurrent non-fast-forward rejection requires reconciling the newer notes history before publishing. Preserve both writers’ receipts.

```bash
git fetch origin refs/notes/hllm-runtime-closeout:refs/notes/hllm-runtime-closeout
receipt_blob=$(git hash-object -w --no-filters -- tmp/test-feedback/runtime-closeout/final-receipt.json)
git notes --ref=hllm-runtime-closeout add -C "$receipt_blob" "$candidate"
git push origin refs/notes/hllm-runtime-closeout
```

Bypassing Git clean filters retains the exact receipt bytes, including CRLF and the presence or absence of a final newline. If another publisher advances the ref between fetch and push, keep the local note. Run this block from the same checkout with the original `candidate` variable. It fetches the newer notes into a separate ref, merges distinct receipts, checks all remote note/object pairs and compares the local candidate receipt byte for byte. A second concurrent push can require the same recovery again.

```bash
(
  set -euo pipefail
  local_notes=refs/notes/hllm-runtime-closeout
  upstream_notes=refs/notes/hllm-runtime-closeout-upstream
  git fetch origin "$local_notes:$upstream_notes"
  git notes --ref="$local_notes" merge "$upstream_notes"
  published_pairs=$(git notes --ref="$upstream_notes" list)
  while read -r note object; do
    test -n "$note" || continue
    test "$(git notes --ref="$local_notes" list "$object")" = "$note"
  done <<< "$published_pairs"
  git notes --ref="$local_notes" show "$candidate" | cmp - tmp/test-feedback/runtime-closeout/final-receipt.json
  git push origin "$local_notes"
)
```

A merge conflict on the same target SHA stops the block. Inspect both source notes, preserve the receipt already published and retain the other observation locally for review. To abandon an in-progress notes merge use `git notes --ref=hllm-runtime-closeout merge --abort`.

A reviewer with a fresh checkout can retrieve it with:

```bash
git fetch origin refs/notes/hllm-runtime-closeout:refs/notes/hllm-runtime-closeout
git notes --ref=hllm-runtime-closeout show HEAD
```

## 10. Requirements Traceability Matrix

| Phase | REQ-### | TEST-### | Test Path | Command |
| --- | --- | --- | --- | --- |
| P00 | REQ-001 | TEST-016 | `internal/traces/parity_test.go` | `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v` |
| P00 | REQ-001 | TEST-284 | `internal/runtime/diagnostics_test.go` | `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v` |
| P01 | REQ-002 | TEST-462 | `internal/runtime/repair_test.go` | `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v` |
| P01 | REQ-003 | TEST-462 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v` |
| P02 | REQ-004 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v` |
| P02 | REQ-005 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v` |
| P02 | REQ-005 | TEST-403 | `internal/runtime/native_admission_test.go` | `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v` |
| P02 | REQ-005 | TEST-422 | `httpclient/responses_test.go` | `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v` |
| P03 | REQ-006 | TEST-011 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` |
| P03 | REQ-007 | TEST-260 | `scripts/test/production_config_test.mjs` | `operator_contract` |
| P03 | REQ-008 | TEST-257 | `scripts/test/run_progress_test.mjs` | `node --test scripts/test/run_progress_test.mjs` |
| P03 | REQ-008 | TEST-049 | `scripts/test/run_test_tier_test.mjs` | `node --test --test-name-pattern 'TEST-049 fast' scripts/test/run_test_tier_test.mjs` |
| P03 | REQ-008 | TEST-275 | `scripts/test/test_resource_measurement_test.mjs` | `node --test --test-name-pattern 'TEST-275 parallel benchmark' scripts/test/test_resource_measurement_test.mjs` |
| P03 | REQ-008 | TEST-279 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` |

## 11. Execution log template

Record the tested SHA, completed steps, observations and counts. For a single deterministic run report `n=1`. SD and a 95% CI require repeated independent samples. Existing RED/GREEN logs are under `tmp/test-feedback/runtime-closeout/`. The parent plan §11 retains the review dispositions, historical sources and six representative writer digests.

| Phase | Status | Steps | Quantitative result | Issue and resolution | Failed attempt | Deviation | Lesson | ADR update | Checkpoint |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Done | S01–S04 | 1 artifact, 3 duration cases | Restored exact nested keys | camelCase broke the artifact reader | None | Decode the actual stored JSON | None | `cf1b677` |
| P01 | Done | S01–S04 | 1 dispatch, 0 writes, 6 stage names | Captured category after encoding | Serializer and observer each triggered a second dispatch | Added observer case | Read mutable inputs at the ownership boundary | None | `975e65e`, `e3bd25d` |
| P02 | Done | S01–S06 | Invalid 502/0 writes, valid 200/1 write | Validated original items and exact-key delivery | Malformed output was admitted and sparse output was lost | Covered the actual Go HTTP client | Exercise fresh, replay and typed decoding | None | `955812f` through `087fab4` |
| P03 | Done | S01–S06 | 42/42 controller, 9/9 historical cells, 10/10 fast locally and hosted | Corrected fixture routing, task selection and timing | Two hosted API timeouts and one extra focused suite | Kept a three-suite ordering rule in the runner | Compare real task intervals and exact SHAs | None | `d8d92ae6d2fb4cdbd8d25dd17003a3668091036c` |

The original CLI failure recorded an unauthenticated request of unknown origin. A loopback GET reproduced the fixture failure. A deliberately malformed authenticated POST subsequently surfaced its original assertion and exited before its timeout. Hosted `go-api` timed out at 240.031 and 240.042 seconds in runs 46954676518 and 46955972236. With the Go suites ordered, it passed in 21.841 seconds at `84d8215`. The implementation at `68d73c2` also preserves independent focused selection. Its hosted API task took 17.125 seconds. Every duration is one observation. [Qualified implementation and hosted fast job]( https://github.com/prls-co/harden-llm/actions/runs/46958350182 )

Documentation checkpoint `939236e` has an independently recorded receipt. A subsequent handoff commit acquires its own receipt after both gates finish. Read the note for the SHA you intend to use with the §9 commands. An absent note means that handoff is pending. [Documentation checkpoint fast job]( https://github.com/prls-co/harden-llm/actions/runs/46959246965 )

At `2153741`, hosted fast passed, but the shared local 12-CPU host reached a load average above 90. The local `runner-contracts` task exceeded 180 seconds and reported that the fake Docker fixture failed during pre-cleanup volume inventory. Retain that failed run. For the subsequent local qualification, limit BEAM to four schedulers per VM with `ERL_FLAGS="+S 4:4"`. At `48ef14c` the cleanup case passed, while the combined runner suite timed out at 180.154 seconds during the Phoenix builds. A scheduler regression then proved that the runner could start before the selected builds completed. The final manifest orders it after both. The four manifest CPU slots, all test assertions and task deadlines stay in effect. Hosted fast uses the workflow defaults.

The completed implementation at `d8d92ae6d2fb4cdbd8d25dd17003a3668091036c` passed all ten fast tasks locally and on GitHub. The runner-contract suite began after both selected frontend builds and completed in 77.287 seconds locally and 32.223 seconds hosted, each a single observation under the 180-second budget. The exact-SHA Git note records the focused and race gates, controller cases, row digests and task reports. [Implementation fast job]( https://github.com/prls-co/harden-llm/actions/runs/46963440736/job/143757716426 )

The implementation scope ends at the verified feature branch. Integration services, browsers, live inference and production rollout have separate qualification gates.

## 12. Appendix: ADR index

- `ADR-HLLM-015` defines the test hierarchy, feedback budgets and browser opt-in.
- `ADR-HLLM-022` defines recovery integrity and failed-attempt evidence.
- `ADR-HLLM-032` defines the public OpenAI inference contract.
- `ADR-HLLM-036` defines native search and citation evidence.

## 13. Consistency check

The RTM covers all eight requirements. Section 7.3 supplies the exact commands and test paths for every row. The four phases contain 20 ordered subtasks and six evaluations. Each behavior change has a preceding failing assertion and a matching passing selection. The operator walkthrough supplements executable coverage. All acceptance thresholds retain their original values.
