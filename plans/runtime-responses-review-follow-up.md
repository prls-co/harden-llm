# Harden LLM runtime and Responses review follow-up

## 1. Metadata

| Project | Version | Owners | Date | Document ID |
| --- | --- | --- | --- | --- |
| Harden LLM | 1.0 | Go runtime, gateway and release maintainers | 2026-12-02 | PLAN-HLLM-RUNTIME-REVIEW-FOLLOW-UP |

**Starting decision.** The initial review called for holding the remaining edits for scoped commits. Branch `fix/runtime-responses-closeout` starts this follow-up at `aebfc03b429cfd9609eccb0811ead82a36636964`. Reviews 79–81 identified four implementation defects and one test-oracle defect. The operator documentation and release-receipt edits were local at that checkpoint. This plan specifies how to finish them and qualify the final commit. The original plan, `plans/runtime-review-and-responses-closeout-plan.md`, contains the executable historical-cache probe.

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
- **Business goal and metrics.** Avoid an extra paid attempt and avoid caching unusable answers. Require the four regression cases, independent checks of all six stage strings, all nine historical reader outcomes, and green local and hosted gates on one final SHA.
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
| REQ-008 | nfr | Every review finding has a recorded disposition. The final tracked source, local fast/race results, hosted fast result and feature-branch head identify the same commit. |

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

Read `AGENTS.md` and `docs/liveview-go-testing-guidelines.md`. Record `git status --short --branch`, `git rev-parse HEAD` and `git diff HEAD --stat` before editing. If the branch has advanced, compare the intervening diff and execute each regression against the new head before deciding what remains. Run the subtasks in order in a Bash shell initialized by section 9. Keep the existing canonical tag comment in every touched test file, including test helpers. Use the matching catalog number from section 7, for example `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-403`.

**Controls.** `branch_limits: 1` feature branch, `reflection_passes: 2` investigations per unexplained result (fixture first, owner boundary second), `early_stop%: 100` of required assertions. Any change to an acceptance threshold requires an ADR. This is a standards-informed lifecycle plan for an ordinary software change.

| Risk | Trigger | Suspension and resumption |
| --- | --- | --- |
| False RED | Zero selected cases, compile error, or fixture fails before its intended assertion | Correct setup and repeat the identical selection. Record the assertion that failed. |
| Overbroad rejection | A real assistant answer, valid extension, or native-search control fails | Narrow the condition to the specified boundary and rerun both controls. |
| False compatibility evidence | Different operation identity, missing source object or different stored digest | Recover the pinned input and repeat the affected writer/reader pairing. |
| Unrelated local edits or CI failure | Staged files exceed the scoped inventory, or the workflow fails before test execution | Preserve the edits, inspect the failing step and resume from the recorded SHA. |

Each phase proceeds when its named tests and evaluations pass. Escalate an unresolved external contract or unstable fixture. Stop on a required scope or threshold change. Checkpoints are commits after the listed steps. Percentages below are estimates; internal/external counts are interaction boundaries, YAGNI is 1–5 and 5 means directly required.

### Phase P00: Trace readers retain the v3 wire format

REQ-001. Source of truth is the released artifact and the separate public type in `types.go`. Validate a consumer’s exact-key lookup. Checkpoint the trace correction independently.

Estimates (confidence/robustness %, internal/external interactions, complexity/creep/debt %, YAGNI, priority, scope, architectural changes): 97/98 · 2/1 · 15/1/1 · 5 · Must · local · 0. A single serializer controls the nested keys.

- P00.S01 Expose the trace key regression
  - Action: Extend the cache-enabled trace test with one populated `Diagnostics.BranchCaches` element. Decode `artifacts[0].Content` into exact-key maps. Assert version, cardinality, key set, target and cache status; Go struct decoding is case-insensitive.
  - Why now: Establish the artifact-level failure before changing serialization.
  - Files/surfaces: `internal/traces/parity_test.go`, `ArtifactProjections`
  - Requirement link: REQ-001
  - Verification link: TEST-016
  - Verification mode: RED
  - Command/procedure: `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v`
  - Expected result: Lowercase nested keys fail against the v3 contract.
  - Evidence produced: Named failure and original JSON keys.
  - Stop/escalate condition: An empty slice or failed JSON decode invalidates the fixture.
  - Unlocks: P00.S02.

- P00.S02 Restore the released nested keys
  - Action: Restore the three fields of internal `BranchCache` to the representation at `60f11b6`. Correct the lower-case expectation in the runtime codec test and check array length before indexing. Preserve the separate public type.
  - Why now: The artifact failure identifies the internal representation to change.
  - Files/surfaces: `internal/runtime/types.go`, `internal/runtime/diagnostics_test.go`
  - Requirement link: REQ-001
  - Verification link: TEST-016
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v`
  - Expected result: The exact-key reader obtains the recorded branch, target and cache status.
  - Evidence produced: Matching green artifact output and scoped diff.
  - Stop/escalate condition: Any public-codec or schema-version change exceeds this fix.
  - Unlocks: P00.S03.

- P00.S03 Measure codec compatibility
  - Action: Run the duration and branch-cache round-trip rows. Inspect the scoped diff for the three nested fields. No refactor needed: the existing JSON encoder already preserves the released names.
  - Why now: Exercise non-artifact diagnostics after the format correction.
  - Files/surfaces: `internal/runtime/diagnostics_test.go`
  - Requirement link: REQ-001
  - Verification link: TEST-284
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v`
  - Expected result: All timeout rows and the artifact observation pass.
  - Evidence produced: EVAL-001 result and checkpoint SHA.
  - Stop/escalate condition: Any round-trip failure blocks P01.
  - Unlocks: P00 exit.

### Phase P01: Repair decisions follow the terminal error

REQ-002, REQ-003. Use the actual effect ordering in `executionRun.finalizeAttempt` and the literal recovery contract. Validate that a caller cannot pay for a stale repair decision. Checkpoint the runtime and test changes together.

Estimates (confidence/robustness %, internal/external interactions, complexity/creep/debt %, YAGNI, priority, scope, architectural changes): 95/97 · 3/1 · 30/2/2 · 5 · Must · local · 0. The injected serializer can change the error before the attempt ends.

- P01.S01 Expose reclassification after encoding
  - Action: Extend `countedRepairOutput` with a test-owned callback. Return a parse-category `*retry.ProviderError`; on successful `MarshalJSON`, set that same error’s `Err` to `context.DeadlineExceeded`. Keep the parent active, enable JSON repair and provide a second successful scripted result. Assert the terminal timeout, exact ledger, counters, error chain and nil output.
  - Why now: A second scripted success makes an unintended dispatch visible.
  - Files/surfaces: `internal/runtime/repair_test.go`
  - Requirement link: REQ-002
  - Verification link: TEST-462
  - Verification mode: RED
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v`
  - Expected result: The stale category starts a second attempt or records the wrong category.
  - Evidence produced: Failing subtest with marshal and dispatch counts.
  - Stop/escalate condition: A parent cancellation would test a different path.
  - Unlocks: P01.S02.

- P01.S02 Classify the final observed failure
  - Action: Use initial classification only to choose parse-evidence extraction. After encoding, apply any replacement error and classify its outcome before finishing provider observation. Apply a parent-context override after observation and classify that override. A provider-finish callback sharing the executor’s original error must not initiate repair. Retain unconfirmed-outcome handling.
  - Why now: The failing test identifies the point at which classification is stale.
  - Files/surfaces: `internal/runtime/attempt.go`, `finalizeAttempt`
  - Requirement link: REQ-002
  - Verification link: TEST-462
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v`
  - Expected result: One encode, one dispatch, timeout, zero writes. Existing encoding-failure, cancellation and repair cases stay green.
  - Evidence produced: Same command and matched counters.
  - Stop/escalate condition: An error-interface equality comparison can panic for a slice-backed wrapper.
  - Unlocks: P01.S03.

- P01.S03 Restore independent recovery expectations
  - Action: Return the six section 8 string literals from `recoveryStageOrder`. Compare them with the strings on actual attempts through the existing early-success and branch cases. Preserve the published production constants.
  - Why now: A test oracle must be independent of the values produced by the implementation.
  - Files/surfaces: `internal/runtime/runtime_fixtures_test.go`, `internal/runtime/recovery_decisions_test.go`
  - Requirement link: REQ-003
  - Verification link: TEST-462
  - Verification mode: VERIFY
  - Command/procedure: `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v`
  - Expected result: Every early-success prefix and branch selection matches.
  - Evidence produced: Literal oracle diff and six witnessed success positions.
  - Stop/escalate condition: A test still deriving expected strings from production constants leaves the finding open.
  - Unlocks: P01.S04.

- P01.S04 Measure final recovery behavior
  - Action: Repeat the repair table with the independent stage fixtures present. No refactor needed: both classifications serve distinct points around an injected effect.
  - Why now: Qualify the two runtime corrections before starting provider work.
  - Files/surfaces: `internal/runtime/repair_test.go`
  - Requirement link: REQ-002, REQ-003
  - Verification link: TEST-462
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v`
  - Expected result: All repair rows pass with the REQ-002 counters; stage verification already passed.
  - Evidence produced: EVAL-002 result and checkpoint SHA.
  - Stop/escalate condition: A repaired call after the timeout blocks P02.
  - Unlocks: P01 exit.

### Phase P02: Aggregate-only Responses remain deliverable

REQ-004, REQ-005. Use original provider items for pruning decisions and common runtime admission for retained rows. Validate what the public Go decoder and SSE consumer receive. Jobs 80 and 81 duplicate these two issues. Checkpoint the two fixes together.

Estimates (confidence/robustness %, internal/external interactions, complexity/creep/debt %, YAGNI, priority, scope, architectural changes): 94/96 · 3/2 · 43/3/3 · 5 · Must · provider and gateway · 0. Original and retained item lists can differ.

- P02.S01 Expose unsolicited search before pruning
  - Action: Use `searchGateway` with the ordinary body and completed fixture in section 8. Add the negative reasoning-plus-search row and the positive row with a matching assistant message. Use a fresh gateway/store per row. Assert HTTP code, provider calls, writes and delivered item kinds.
  - Why now: Only the real provider adapter exercises the destructive item pruning.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`
  - Requirement link: REQ-004
  - Verification link: TEST-403
  - Verification mode: RED
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v`
  - Expected result: The negative row currently returns success or writes a cache entry; the message control succeeds.
  - Evidence produced: HTTP body and cost counters for both rows.
  - Stop/escalate condition: Adding a web-search tool to the request changes the route under test.
  - Unlocks: P02.S02.

- P02.S02 Prevent search removal from enabling fallback
  - Action: In the native Responses path, evaluate the original items before `acceptedNativeResponse` compacts `items[:0]`. Reject the ordinary aggregate-only case when the original search item disqualifies it. Reuse the bounded native-admission error. Preserve pruning for independently admitted messages or tool calls and the separate native-search final-answer logic.
  - Why now: The original list is the last evidence of the unsolicited call.
  - Files/surfaces: `internal/providers/normalize.go`, `internal/runtime/native_admission.go`
  - Requirement link: REQ-004
  - Verification link: TEST-403
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v`
  - Expected result: Negative 502/one dispatch/zero writes. Positive 200/one dispatch/one write, original message ID, search omitted.
  - Evidence produced: Matched command and both row results.
  - Stop/escalate condition: Rejecting every unsolicited search call breaks the positive control.
  - Unlocks: P02.S03.

- P02.S03 Expose malformed retained reasoning summaries
  - Action: Add string summary, nonobject array member and nonstring `text` rows to the owner table. Add valid omitted, empty and populated summary controls with an opaque extension. Use a structured aggregate that matches the accepted Go value. At the gateway add a structured negative and decode a successful response as `httpclient.ResponsesOutput`. Include a null role, omitted summary keys, explicit null string fields and case-distinct extension keys. Exercise the actual HTTP client with the section 7.3 exact-key case.
  - Why now: Both sides of the adapter need coverage before changing common admission.
  - Files/surfaces: `internal/runtime/native_admission_test.go`, `internal/gateway/httpapi/native_response_test.go`, `httpclient/responses.go`
  - Requirement link: REQ-005
  - Verification link: TEST-403, TEST-422
  - Verification mode: RED
  - Command/procedure: `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v && go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v && go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v`
  - Expected result: Bad fresh rows are accepted or cached. The typed decoder demonstrates the incompatible string shape.
  - Evidence produced: Owner and HTTP failure receipts; positive controls.
  - Stop/escalate condition: A schema or top-level aggregate mismatch masks the intended failure.
  - Unlocks: P02.S04.

- P02.S04 Validate known reasoning summary fields
  - Action: In the metadata-only admission path validate a supplied reasoning summary as an array of objects with string fields used by `ResponseSummaryPart`; preserve omitted summaries, valid empty arrays, valid parts and extension fields. Apply the same rule to custom executors and cache reads. Validate declared metadata fields using the OpenAPI nullability rules. Decode only exact lowercase summary keys in the typed Go client; the gateway preserves extension fields.
  - Why now: The runtime makes the common fresh and cache admission decision.
  - Files/surfaces: `internal/runtime/native_admission.go`, `responsesMetadataOnly`
  - Requirement link: REQ-005
  - Verification link: TEST-403, TEST-422
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v && go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v && go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v`
  - Expected result: Invalid fresh rows fail before write; invalid replay refuses with zero new work. Accepted summaries decode and stream.
  - Evidence produced: Matched owner and gateway results.
  - Stop/escalate condition: Stripping a malformed field would conceal invalid upstream data.
  - Unlocks: P02.S05.

- P02.S05 Measure JSON and streamed replay
  - Action: Run the ordinary and search selections from the original plan, including parsed-only final text and preliminary status. No refactor needed if the common admission predicate owns the rule and public boundaries stay intact.
  - Why now: Qualify both new rules against the earlier Responses fixes.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`, `internal/gateway/httpapi/web_search_projection_test.go`, `internal/runtime/native_admission_test.go`
  - Requirement link: REQ-004, REQ-005
  - Verification link: EVAL-003
  - Verification mode: MEASURE
  - Command/procedure: `ordinary_contract && search_contract && go test ./internal/testkit -run '^TestImplementationBoundaries$' -count=1`
  - Expected result: Correct literal answer, exactly one projected message when needed, stable stored bytes, correct cost.
  - Evidence produced: EVAL-003 output and checkpoint SHA.
  - Stop/escalate condition: A gateway import of internal runtime or changed valid search projection blocks P03.
  - Unlocks: P02 exit.

### Phase P03: The feature-branch handoff is reproducible

REQ-006, REQ-007, REQ-008. Compare independently written schema-4 records, review the operator’s steps and identify the tested source. The clean committed candidate is the final qualification input. Dependencies include historical Git objects and hosted fast CI.

Estimates (confidence/robustness %, internal/external interactions, complexity/creep/debt %, YAGNI, priority, scope, architectural changes): 95/97 · 4/2 · 33/2/2 · 5 · Must · repository and CI · 0. Source identity makes the evidence reproducible.

- P03.S01 Audit operator steps and evidence attribution
  - Action: Inspect the nine starting documentation/receipt edits from section 8 and the linked batch runbook clarification. In `operator_contract`, assert `certification.localQualificationSource` equals the full `a49bb79` commit and `sameSourceLocalAndHostedPRQualification` is false. Execute the controller cases and perform CHECK-001.
  - Why now: The earlier edits already exist and need comparison with their actual operator contract.
  - Files/surfaces: `docs/self-hosting.md`, `plans/gateway-image-build-deployment-spec.md`, original plan section 9 and historical release receipt
  - Requirement link: REQ-007
  - Verification link: TEST-260
  - Verification mode: VERIFY
  - Command/procedure: `operator_contract`
  - Expected result: Controller cases pass and both procedures identify scopes, images, readiness, exit codes and sources.
  - Evidence produced: Controller output and section-by-section operator reading.
  - Stop/escalate condition: A mismatch between the receipt and Git objects blocks the docs checkpoint.
  - Unlocks: P03.S02.

- P03.S02 Measure forward and rollback replay
  - Action: Run the public replay test and the original three-revision harness. Compare each reader’s `fileSHA256` with its own writer’s digest, observe calls/writes, and record the nine outcomes. Separate digests from independently generated files.
  - Why now: The native admission implementation is complete enough to test older rows.
  - Files/surfaces: `client_cache_test.go`, original plan section 9, `cache.go`
  - Requirement link: REQ-006
  - Verification link: TEST-011, EVAL-004
  - Verification mode: MEASURE
  - Command/procedure: `go test . -run '^TestCacheReplay$' -count=1 && history_probe all`
  - Expected result: All nine cells match section 8 with unchanged row bytes and zero reader work.
  - Evidence produced: EVAL-004 matrix, source SHAs and per-file digests.
  - Stop/escalate condition: An unexpected success on the conflicting historical row blocks handoff.
  - Unlocks: P03.S03.

- P03.S03 Reconcile findings and prepare the scoped checkpoint
  - Action: In the original plan’s execution log record completed steps and evidence for jobs 30, 33–36, 45, 46, 48, 50, 53 and 79–81. Record fixed, already covered or intentionally retained with a reason and test for each finding. Stage explicit paths after reviewing `git diff --cached --stat` and `git diff --cached --check`; inspect final patch before commit. Include both plans so a fresh clone can run the harness.
  - Why now: The clean-tree final gate needs all sources and the harness committed.
  - Files/surfaces: Original plan sections 9–11, documentation inventory in section 8, `scripts/verify-test-tiers.mjs`
  - Requirement link: REQ-008
  - Verification link: TEST-279
  - Verification mode: VERIFY
  - Command/procedure: `node scripts/verify-test-tiers.mjs`
  - Expected result: Registered tasks are consistent, the checkpoint is scoped and its SHA is available.
  - Evidence produced: Finding ledger and staged path inventory; commit SHA at the phase boundary.
  - Stop/escalate condition: Unrelated staged changes or an untracked harness block final qualification.
  - Unlocks: P03.S04.

- P03.S04 Qualify the exact branch head
  - Action: Apply section 9 final commands to the clean committed candidate, push the feature branch and identify its hosted fast run. For a docs-only head dispatch the fast workflow if push produces none. Wait for fast success and compare local, remote and workflow SHAs. Save the final receipt outside tracked source to avoid moving the qualified SHA.
  - Why now: Only an immutable candidate supports the final commit decision.
  - Files/surfaces: `Makefile`, `.github/workflows/test-hierarchy.yml`, original plan section 9
  - Requirement link: REQ-006, REQ-007, REQ-008
  - Verification link: EVAL-005
  - Verification mode: VERIFY
  - Command/procedure: `operator_contract && history_probe all && final_gate`
  - Expected result: Focused Go, race, format, vet, local fast, historical rows and hosted fast pass on the recorded head.
  - Evidence produced: EVAL-005 local log, remote SHA, hosted run URL/conclusion and clean status.
  - Stop/escalate condition: Fix a genuine failure, record its first cause, and repeat qualification at the resulting SHA.
  - Unlocks: P03 exit.

## 6. Evaluations

```yaml
- {id: EVAL-001, purpose: dev, metrics: [artifact_key_set, duration_round_trips], thresholds: [exact_released_keys, all_rows_pass], seeds: [fixed_UTC], runtime_budget: 30s}
- {id: EVAL-002, purpose: adversarial, metrics: [encodes, dispatches, writes, stages], thresholds: [1, 1, 0, 6_exact_names], seeds: [scripted_executor], runtime_budget: 30s}
- {id: EVAL-003, purpose: adversarial, metrics: [negative_HTTP, positive_HTTP, extra_replay_dispatches, architecture_violations], thresholds: [502, 200, 0, 0], seeds: [private_TLS_response], runtime_budget: 90s}
- {id: EVAL-004, purpose: holdout, metrics: [matching_cells, reader_calls, reader_writes, altered_files], thresholds: [9, 0, 0, 0], seeds: [aggregate, valid, conflict], runtime_budget: 5m}
- {id: EVAL-005, purpose: holdout, metrics: [failed_local_gates, failed_hosted_fast_jobs, distinct_final_SHAs], thresholds: [0, 0, 1], seeds: [committed_candidate], runtime_budget: "30m plus hosted queue"}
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

Commands use deterministic program inputs, per-test storage, the default Go test timeout and `-count=1` for Go selections. Each row with a shared catalog ID names the distinct subcase and file. `operator_contract`, `history_probe` and `final_gate` are existing Bash functions loaded in section 9.

| ID and name | Type | Verifies | Location | Exact command | Fixture and pass criteria | Warm runtime |
| --- | --- | --- | --- | --- | --- | --- |
| TEST-016 V3 artifact | unit | REQ-001 | `internal/traces/parity_test.go` | `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v` | Decode the actual trace artifact as a map. One branch cache, exact key set and values from the record. | 2–15 s |
| TEST-284 Diagnostics codec | unit | REQ-001 | `internal/runtime/diagnostics_test.go` | `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v` | Nil, zero and positive effective timeouts round-trip with millisecond precision and the released nested keys. | 2–15 s |
| TEST-462 Final attempt category | unit | REQ-002 | `internal/runtime/repair_test.go` | `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v` | Active parent, two-attempt budget, one synthetic dispatched ledger. The mutated error has the counts and timeout in REQ-002; all existing rows pass. | 2–15 s |
| TEST-462 Recovery stage wire names | unit | REQ-003 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v` | An ordered executor succeeds at each of six positions. Actual attempt strings equal the literal prefixes in section 8. | 2–15 s |
| TEST-403 Fresh and replayed Responses | integration | REQ-004, REQ-005 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContractReasoningOnlyAggregate$' -count=1 -v` | Loopback TLS, synthetic provider response and private counted cache. Failures return the bounded code. Valid rows yield the expected typed response, retained items, SSE deltas and counters. | 2–30 s |
| TEST-403 Injected and cached Responses | unit | REQ-005 | `internal/runtime/native_admission_test.go` | `go test ./internal/runtime -run '^TestNativeAnswerAdmissionPreservesDeliveryContracts$' -count=1 -v` | Fresh invalid results yield the provider error; seeded retained invalid results yield cache integrity failure. Valid pairs pass both paths and preserve unknown fields. | 2–15 s |
| TEST-011 Public cache replay | integration | REQ-006 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` | The existing private executor and store replay the recorded result and producer identity. The independent three-revision probe supplies the nine-cell holdout. | 2–15 s |
| TEST-260 Controller and release provenance | unit | REQ-007 | `scripts/test/production_config_test.mjs` | `operator_contract` | All existing scoped-controller cases pass. The receipt, four Git identities and two-file matrix-to-release delta agree with section 8. | 2–30 s |
| TEST-279 Registered fast gate | static | REQ-008 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` | The repository’s manifest and test-tier verifier agree. Final local and hosted evidence must also pass the SHA comparison in P03. | 2–30 s |
| TEST-422 Exact summary keys | integration | REQ-005 | `httpclient/responses_test.go` | `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v` | One loopback request. Provider extension keys named `Type` and `TEXT` survive transport and never set the lowercase typed fields. | 2–15 s |
| TEST-257 CLI fixture isolation | integration | REQ-008 | `scripts/test/run_progress_test.mjs` | `node --test scripts/test/run_progress_test.mjs` | A private loopback fixture returns 404 on an unrelated route. Missing credentials make zero Responses requests. The authenticated CLI sends exactly one valid POST and consumes its SSE terminal. | 1–15 s |

### 7.4 Operator reading

**CHECK-001.** Read section 2 of `docs/self-hosting.md`, sections 5–6 of `plans/gateway-image-build-deployment-spec.md` and section 2.1 of `docs/cpa-batch-jobs.md`. Walk promotion and rollback separately. Write down the two service images and SHAs, descriptor fields, scoped check/apply order, controller exit-code actions, worker readiness output, poller and gateway health checks, and when the web image has a separate SHA. Compare with section 8. Record the heading for any discrepancy. This is a document walkthrough using synthetic identities.

## 8. Data contract

- **Trace.** Parse the redacted trace artifact stored by `ArtifactProjections`. Use an exact string-key map at the branch-cache level. Verify the sample branch `original`, the populated target and `miss` status. Preserve the outer v3 schema and the public camelCase fields in `types.go`.
- **Repair.** Use a ten-token, exact-cost synthetic ledger for the first dispatched attempt. The runtime fixture already supplies seven input tokens, three output tokens and cost 0.25. Require `errors.Is(err, context.DeadlineExceeded)`, a timeout attempt classification, nonretryable outcome and zero cache writes. Stage literals in order are `original.generate`, `original.repair.initial`, `original.repair.escalation`, `rerun.generate`, `rerun.repair.initial`, `rerun.repair.escalation`.
- **Ordinary search fixture.** Request body `{"model":"fixture","input":"hello","harden":{"cache":"cache"}}`. Provider body has `status:"completed"`, `output_text:"answer"` and output items `{"type":"reasoning","summary":[]}` and `{"type":"web_search_call","status":"completed"}`. Positive control appends `{"type":"message","id":"msg_original","role":"assistant","content":[{"type":"output_text","text":"answer"}]}`.
- **Reasoning fixture.** Use the strict integer-`n` request format from `TestResponsesSearchProjectionStructuredAggregate` with ordinary routing: omit search tools. Supply aggregate string `{ "n": 1 }`; Go value is the equivalent object. Test `summary:"bad"`, `summary:[1]` and `summary:[{"type":"summary_text","text":7}]`. Controls include omitted summary, `[]`, and `[{"type":"summary_text","text":"why","vendor":"keep"}]`. Preserve an opaque top-level item extension as well. Bound the change to known reasoning fields used in aggregate-only admission.
- **History.** In order, use aggregate-only, valid native search, then conflicting ID-less historical search actions. Retain cache payload schema 4 and `operation-v2`. Each writer dispatches once and writes once per fixture. Each reader dispatches and writes zero times. Compare the digest from the same produced file.
- **Operator procedure.** Update gateway and worker image overrides, expected image identities and release metadata before the first scoped check. Check/apply the worker, run `batch-upgrade` and require `v2_ready`, expected pool and matching active generation, and fresh workflow, control-activity and provider-activity pollers. Check/apply gateway at the same SHA, verify identity and health. Before a selected web check, set its image override, expected image ID, and both release variables to the separately certified web identity. Base-descriptor rollback starts at gateway. Run batch readiness against the checked worker container ID with the controller’s Docker transport settings. A positive current V2 permit count is compatible with readiness. Exit 0 means equivalent, 2 requires review of differences, 1 requires diagnosis. Rollback restores only relevant checkpoint fields into the current descriptor.
- **Evidence inventory.** Review `docs/adr/ADR-HLLM-022-recovery-integrity-boundaries.md`, `docs/adr/ADR-HLLM-032-openai-inference-contract.md`, `docs/adr/ADR-HLLM-036-search-citation-evidence.md`, `docs/api-and-library.md`, `docs/release-certification.md`, `docs/self-hosting.md`, `plans/gateway-image-build-deployment-spec.md`, `plans/pr-191-remediation-phase-plan.md` and `plans/evidence/harden-llm/pr-191/production-release/receipt.json`. Historical sources are matrix `215f704`, local gates `a49bb79`, PR head `082d846` and hosted fast merge ref `10a9185`, release `c43f467`. Only `test/test-tiers.json` and the historical remediation plan differ between the matrix and release. Keep new candidate outcomes in its own execution log.
- **Privacy.** Use synthetic errors, provider responses and isolated cache files. Persist bounded test observations and digests. Keep bearer tokens, raw production rows and private session material outside the repository.

| Writer → reader | Aggregate | Valid search | Conflicting historical actions |
| --- | ---: | ---: | ---: |
| Historical `780c734` → released `c43f467` | 502 | 200 | 502 |
| Historical → candidate | 200 | 200 | 502 |
| Candidate → released | 502 | 200 | 200 |

The last cell is a hit because the candidate writer retains the correct action. All nine outcomes were observed at the earlier checkpoint `aebfc03`. Repeat the matrix after the final implementation changes.

## 9. Reproducibility

Use Linux, Bash, Git, Python 3, Go 1.26.11, Node 22.22.1, Elixir 1.20.2 and OTP 28.4.3. One ordinary development machine with loopback TCP suffices. Use a full checkout with historical objects and existing frontend dependencies. The release probe works in temporary archives; it needs neither Docker nor a GPU. The following setup reads the executable harness from the original plan.

```bash
export PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH
source <(awk '/^<!-- closeout-commands -->$/ {getline; active=1; next} active && /^\x60\x60\x60$/ {exit} active {print}' plans/runtime-review-and-responses-closeout-plan.md)
declare -F operator_contract ordinary_contract search_contract history_probe final_gate
```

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

With `run_id` set to that returned ID, run `gh run watch "$run_id" --exit-status`, then `gh run view "$run_id" --json headSha,conclusion,jobs,url`. Compare the exact Git SHA locally, on the remote branch and on the successful fast job. Keep deployment, browser and live-provider acceptance outside this receipt.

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
| P03 | REQ-008 | TEST-279 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` |

## 11. Execution log template

Fill a row only after its receipts exist. For a single deterministic measurement record the observed count and `n=1`; SD and a 95% CI require repeated independent samples. Preserve first failures and same-command passes. The rows below record the follow-up beginning at `aebfc03`. Scratch receipts are under `tmp/test-feedback/runtime-closeout/`. The parent plan section 11 records the original phases and findings. The local fast gate once received an unauthenticated request of unknown origin. A synthetic unrelated-route probe reproduced the fixture failure. Its authenticated route still checks method, credentials, body and exact call counts.

| Phase | Phase Status (Pending/Done) | Completed Steps | Quantitative Results (mean ± SD, 95% CI if applicable) | Issues/Resolutions | Failed Attempts | Deviations | Lessons Learned | ADR Updates | SHA / receipts |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Done | S01–S03 | One exact v3 object, three duration cases | Restored internal keys | Artifact emitted camelCase | None | Decode exact-case map | None | `cf1b677`, `follow-trace-*.log` |
| P01 | Done | S01–S04 | One dispatched attempt and ledger; six stage names | Captured encoding outcome before observation | Both deadline and observer regressions dispatched twice | Review 83 added an observer mutation case | Parent context can still stop work | None | `975e65e`, `e3bd25d`, `follow-repair-*.log`, `follow-observer-*.log` |
| P02 | Done | S01–S05 | Negative 502/one dispatch/zero writes; positive 200/one dispatch/one write | Original search exclusion and typed summary validation | Invalid replies were cached; optional fields initially rejected | Reviews 84/86/87/89 cover omission, nullability, exact keys, item kinds and sparse messages | Run OpenAPI and typed decoding on delivered bytes | None | `955812f`, `6271bcb`, `7941522`, `follow-optional-*.log`, `follow-metadata-*.log` |
| P03 | Pending | | | | | | | | |

## 12. Appendix: ADR index

- `ADR-HLLM-015` establishes the test-feedback hierarchy and browser opt-in.
- `ADR-HLLM-022` defines recovery integrity and failed-attempt evidence.
- `ADR-HLLM-032` governs the public OpenAI-compatible inference contract.
- `ADR-HLLM-036` governs native search and citation evidence.

## 13. Consistency check

All eight requirements appear in the RTM. Section 7.3 defines the catalog cases, paths and commands used there. Each behavioral fix follows a failing assertion with the identical selection, including both owner and gateway commands for malformed summaries. Each phase records its owner, validation purpose, risks, assumptions, checkpoint and estimates. The historical nine-cell result belongs to its recorded checkpoint. Final acceptance requires fresh evidence from the committed feature-branch head.
