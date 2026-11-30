# 1. Harden-LLM PR 191 implementation and verification plan

- Document ID: PLAN-HLLM-191-PHASES. Version 1.0. Date 2026-11-29.
- Owners: Go runtime maintainer for admission and recovery, provider maintainer for wire normalization, gateway maintainer for delivery, PR maintainer for compatibility qualification.
- Configuration: `fix/runtime-review-batch`; base `52afa72`, reviewed application `780c734`, RCA `584d0f9`. All implementation phases are pending.

Hold merge until native answers, cache replay, search evidence and repair diagnostics pass the same public contracts on the candidate SHA. Eight review points refine nine findings. This plan specifies their implementation, the expected historical exceptions and the conditions for merge. The [line-level RCA](pr-191-admission-and-recovery-remediation-plan.md) retains source anchors and baseline observations.

## 2. Design consensus and trade-offs

| Review point | Verdict | Decision and reason |
| --- | --- | --- |
| 1. Structured aliases | DECISION | Finish scanning the envelope before accepting an answer. Preserve source text and fill missing HTTP parts once at delivery. Public schemas require an object root, so a new structured-string renderer flag has no public use case. |
| 2. Go result types | AGAINST a one-tool minimum | Content-only typed assistants replayed with one total dispatch. Accept nonblank content or valid tool calls. A tool-shaped user JSON object remains ordinary schema data. |
| 3. Native eligibility | FOR a prepared capability | Use the active branch's optional capability on `PreparedOperation.Opaque`. The prepared path distinguishes native, translated and Jina delivery. Preserve operation keys and sparse custom executors. |
| 4. Search aggregates | FOR bounded matching | Compare exact message fragments before pruning. Four uniform joins describe the known cases. Retain semantic JSON comparison for one structured answer. Measure the full path before making an allocation claim. |
| 5. Search fidelity | DECISION | Validate canonical web evidence before publishing to Go. Project HTTP fields on owned copies. Preserve native action extensions and ordinary non-web annotations. Direct Go callers bypass the gateway. |
| 6. Version and lineage | DECISION | Default an omitted request version. A stored blank cannot establish identity. Bind search to the generation entering repair history, since a retry may have discarded an earlier generation. |
| 7. Parse artifacts | AGAINST inferring the owner | Pass the verified attempt and payload into the existing internal projector. This preserves public Trace, existing redaction and artifact names and avoids serializing successful output. |
| 8. Preparation errors | FOR cause-specific classification | Check the original context after preparation. Classify static configuration at its source. Endpoint and TLS failures can also arise during dispatch and require their own diagnosis. |

## 3. Stakeholder and system needs

- Users and value: Go callers need typed results, SDK and streaming clients need the same accepted answer, and operators need trustworthy provenance, costs and stop reasons. Avoid paid inference on a corrupt hit.
- Baseline: both ordinary routes rejected root-string schemas before dispatch. Parsed-only text calls could return a boolean, number or map. Sparse Chat rendering mutated its input. A later preparation misreported the 128 KiB repair limit after one incurred dispatch. Production frequency is unknown.
- Success: zero extra inference and writes on a valid or rejected hit, one expected cold transition where specified, zero repair-only marshals on success, and agreement across every feasible delivery case.
- Scope: stateless Go core, injected effects, provider adapter, root cache codec, trace projection and ordinary HTTP. PostgreSQL schema, Garage layout, Phoenix, Portal, deployment and live inference are outside this change.
- Dependencies and assumptions: the two historical Git objects, synthetic fixtures, pinned tools and an independent expected-output oracle. Historical custom stores may retain records indefinitely. An old record without attempt ancestry cannot prove which generation supplied its evidence.

## 4. SRS and architecture

These plan-specific requirements refine the repository's canonical contracts. The requirements below are the acceptance criteria.

| ID | Type | Acceptance |
| --- | --- | --- |
| REQ-690 | data | Compare operation hash and trimmed stored version against normalized request version before the v3 decision. Padded valid rows hit. Blank or mismatched identity fails integrity. Valid v3 remains a cold miss. |
| REQ-691 | func | Fresh and cached text accepts a nonblank string or typed assistant with content or valid calls. Validate each call and the 128 cap. Compare supplied assistant text even without a native map. Structured calls validate ordinary JSON under a non-null object-root schema, retaining exact numbers. |
| REQ-692 | int | Only eligible ordinary generations retain native envelopes. Honor branch, producer, stage, protocol and supplied terminal state. Fill permitted omissions at delivery. Go, typed HTTP, buffered and streamed outputs preserve their contracted answer, tools and producer identity. |
| REQ-693 | perf | For native search, select the final answer for exact joins of at least two nonempty messages with empty, space, LF or double LF separators. Preserve multipart bytes and single-answer JSON equivalence. Bound work per byte. Preserve 16 MiB response and 64 KiB diagnostics limits. |
| REQ-694 | data | Native calls match validated search occurrences, actions and status. URL offsets require matching text digest and valid Unicode bounds. Preserve unrelated extensions and per-request source inclusion. Rendering never modifies a caller's input or a stored row. |
| REQ-695 | reliability | Repairs use only their triggering generation's valid evidence. Escalation retains it, rerun starts fresh, and cached output and incurred accounting preserve that distinction. |
| REQ-696 | security | A redacted parse artifact identifies the attempt that supplied genuine parse evidence. Missing, canceled or uncertain evidence yields no raw artifact. Synthesized repair input is distinguishable from provider text. Required encoding failure terminates coherently after accounting. |
| REQ-697 | reliability | After first or later preparation, a confirmed parent stop prevents cache work and dispatch. Preserve effect uncertainty, typed limits, caller validation, server configuration and transport diagnoses across errors, diagnostics, trace and progress. |
| REQ-698 | nfr | At the candidate SHA, supported writer/reader pairs reproduce expected results and costs in both directions. Default deterministic, race, static and hosted PR gates pass. |

```mermaid
flowchart LR
  SDK[SDK or HTTP client] --> HTTP[Go gateway]
  HTTP --> Core[Stateless Go engine]
  Go[Go caller] --> Core
  Core --> Provider[Prepared provider adapter]
  Core <--> Cache[Injected operation cache]
  Core --> Trace[Redacted trace projection]
  Stateful[Stateful wrapper] --> Cache
  Stateful --> Trace
```

```text
People       Caller or operator
Containers   Go client / HTTP gateway -> one execution engine
Components   Router prepares wire facts -> runtime admits and accounts
             Cache adapter decodes rows -> same admission -> Go result
             Gateway projects Go result -> buffered JSON / final-only SSE
             Runtime records attempt -> trace projector -> stateful artifact sink
```

## 5. Iterative implementation and test plan

Implement one subtask at a time. Use the test definitions in §7 and the numeric oracles in §6. Every changed test file carries the canonical specification tag and its applicable test ID. A RED receipt must show the intended assertion failing and its positive control passing. Preserve the assertion and command for GREEN. If a green patch adds duplicated policy, perform a REFACTOR pass under the same test before verification. Record each phase boundary as a source SHA, fixture digest and command receipt. Tags are optional. Any metric threshold change requires an ADR.

Compute controls: `branch_limits=1` active implementation branch, `reflection_passes=2` (owner and independent reviewer), `early_stop%=0` for mandatory cases. Stop on ambiguity or nondeterminism. Resume from the last verified SHA after recording the cause and rerunning its affected control. Proceed only with complete traceability. Escalate an unclassifiable supported row or ambiguous public contract. Stop for an unapproved schema, cache-key or public API change.

| Risk | Trigger | Mitigation |
| --- | --- | --- |
| Hidden replay cost | Extra dispatch/write or lost original row | Preserve bytes, record exact writer/key and block qualification. |
| Native projection drift | Go, terminal JSON or joined stream disagrees | Compare each surface to an independent expected answer and validate whole envelopes before pruning. |
| Misattributed work | Wrong source, raw artifact, stop reason or ledger | Use distinguishable attempts, deterministic clock and dispatch counters. |
| Misleading performance result | Changed host, corpus or option order | Repeat paired measurements on the same host and retain all samples. |

Phase estimates below are planning judgments. Vectors give confidence %, long-term robustness %, internal/external component interactions, complexity %, feature creep %, technical debt %, YAGNI fit out of 5, MoSCoW priority, scope and architectural changes count. External interactions count contracts exercised outside the changed package group. This is a standards-informed engineering plan for an ordinary software service. Its evidence supports repository review, without asserting regulatory certification.

### Phase P00: Historical identities produce predictable cache outcomes

Goal and lifecycle evidence: REQ-690 and REQ-698. Compare real writers with fixed input, endpoint and cache domain. The root codec owns identity validation. Save writer SHAs, digests, counter output and the phase SHA. Historical objects must be available locally. Estimates: 95/94, 2/1, 30/5/5, 5, Must, local codec plus verification tooling, 0. The correction is small and rollback depends on genuine writer data.

- P00.S01 Capture historical writers and baseline measurements
  - Action: Add a test-only replay driver for isolated worktrees and a native-delivery Go benchmark. Capture original public behavior on both historical SHAs. The driver exports the same public-API probe to each temporary checkout, records its binary SHA and row bytes, uses test-local dialing and removes only its own worktrees.
  - Why now: Baselines must precede runtime edits.
  - Files/surfaces: `scripts/qualify-pr191-replay.sh` (new), `client_cache_test.go`, `internal/gateway/httpapi/web_search_projection_test.go`, existing `internal/gateway/httpapi/testdata/native-search-v7-cache.json`.
  - Requirement link: REQ-690, REQ-698.
  - Verification link: EVAL-001, EVAL-002.
  - Verification mode: MEASURE
  - Command/procedure: After adding the driver and benchmark, run `bash scripts/qualify-pr191-replay.sh baseline` and `go test ./internal/gateway/httpapi -run '^$' -bench '^BenchmarkPR191NativeDelivery$' -benchmem -count=5`.
  - Expected result: Distinct genuine writer rows, per-reader baseline including known alias deltas, and five nonempty benchmark samples per case.
  - Evidence produced: Fixture origins, digests, counters and baseline benchmark output.
  - Stop/escalate condition: Missing revision, differing semantic endpoint, empty benchmark selection or hand-authored substitute row.
  - Unlocks: P00.S02.

- P00.S02 Expose blank stored versions before the v3 branch
  - Action: Extend identity cases for padded, blank and mismatched rows under v3 and v4.
  - Why now: The current reader defaults stored whitespace.
  - Files/surfaces: `client_cache_test.go`.
  - Requirement link: REQ-690.
  - Verification link: TEST-224.
  - Verification mode: RED
  - Command/procedure: `make test-unit`.
  - Expected result: Blank stored identity fails its expected integrity assertion. Valid padded and v3 controls pass.
  - Evidence produced: Named failing case and counters.
  - Stop/escalate condition: Failure comes from fixture decoding.
  - Unlocks: P00.S03.

- P00.S03 Compare stored identity before format dispatch
  - Action: Compare trimmed stored metadata with the normalized requested version alongside the hash.
  - Why now: The failure distinguishes integrity from an intentional cold miss.
  - Files/surfaces: `client_cache.go`.
  - Requirement link: REQ-690.
  - Verification link: TEST-224.
  - Verification mode: GREEN
  - Command/procedure: `make test-unit`.
  - Expected result: Every identity case has its stated disposition and dispatch count.
  - Evidence produced: Codec diff and passing receipt.
  - Stop/escalate condition: A legitimate padded custom version misses.
  - Unlocks: P00.S04.

- P00.S04 Audit cache cost and ownership
  - Action: No refactor needed if the existing reader comparison owns the entire change. Record hit, cold-miss and integrity counts.
  - Why now: These counts gate subsequent replay work.
  - Files/surfaces: `client_cache.go`, `client_cache_test.go`.
  - Requirement link: REQ-690.
  - Verification link: TEST-224, EVAL-003.
  - Verification mode: VERIFY
  - Command/procedure: `make test-unit`.
  - Expected result: Zero inference and writes for hits and integrity failures.
  - Evidence produced: Phase SHA and counter assertions.
  - Stop/escalate condition: Any automatic refresh.
  - Unlocks: Phase exit, then P01.S01.

### Phase P01: Fresh and cached clients receive the admitted native answer

Goal and lifecycle evidence: REQ-691 and REQ-692. Exercise both ordinary endpoints, public Go and the typed client through the existing native contract tests. Capture request counts, exact fields and terminal events at the phase SHA. Sparse injected envelopes and repaired cached producers are compatibility risks. Estimates: 90/88, 4/3, 72/10/12, 5, Must, cross-package, 0. One shared validator and one delivery projection span several public forms.

- P01.S01 Expose wrong result types and native route decisions
  - Action: Add fresh/replay controls for accepted types, eligibility and terminal state with and without a native map.
  - Why now: These failures precede all HTTP filling.
  - Files/surfaces: `client_cache_test.go`, `internal/runtime/native_admission_test.go`, `internal/providers/web_search_test.go`.
  - Requirement link: REQ-691, REQ-692.
  - Verification link: TEST-224.
  - Verification mode: RED
  - Command/procedure: `make test-unit`.
  - Expected result: A parsed-only text object or ineligible native envelope escapes. Content-only assistant and normalized repair controls pass.
  - Evidence produced: Failing type/route assertions and matched controls.
  - Stop/escalate condition: A test depends on a real provider.
  - Unlocks: P01.S02.

- P01.S02 Admit results using the active prepared generation
  - Action: Share call-type, tool, assistant-text and whole-envelope validation across fresh and cached results. Read the optional eligibility capability on each original/rerun prepared operation. Retain fresh provider refusal classifications.
  - Why now: Input and route oracles distinguish malformed hits from sparse valid envelopes.
  - Files/surfaces: `internal/runtime/{attempt,cache,native_admission,native_response,execute,recovery_execute}.go`, `internal/providers/{router,normalize}.go`.
  - Requirement link: REQ-691, REQ-692.
  - Verification link: TEST-224.
  - Verification mode: GREEN
  - Command/procedure: `make test-unit`.
  - Expected result: Exact JSON and ordered tools agree. Native repairs, translations, batch, Jina and unknown protocols fail native admission. Valid normalized repairs replay.
  - Evidence produced: Shared admission diff and fresh/hit results.
  - Stop/escalate condition: An unchanged route gets a new operation key.
  - Unlocks: P01.S03.

- P01.S03 Expose alias and terminal-stream disagreements
  - Action: Add equivalent and conflicting multipart aliases, sparse Chat and a tool call with supplied finish reason `stop`.
  - Why now: The accepted answer is independently known.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`, `httpclient/responses.go`.
  - Requirement link: REQ-692.
  - Verification link: TEST-403.
  - Verification mode: RED
  - Command/procedure: `make test-api`.
  - Expected result: Missing streamed text or a divergent finish reason fails. Existing plain-text/SDK controls pass.
  - Evidence produced: Buffered body, joined deltas and terminal choice assertions.
  - Stop/escalate condition: Test compares two implementations without an expected value.
  - Unlocks: P01.S04.

- P01.S04 Fill compatibility fields on owned HTTP projections
  - Action: Preserve original text fragments. Materialize an equivalent parsed-only answer once. Pass effective Chat identity, timestamp, model and finish reason to both renderers.
  - Why now: Runtime admission has established which answer and producer are valid.
  - Files/surfaces: `internal/gateway/httpapi/{responses,handlers,stream}.go`.
  - Requirement link: REQ-692.
  - Verification link: TEST-403.
  - Verification mode: GREEN
  - Command/procedure: `make test-api`.
  - Expected result: SDK, buffered body and reconstructed stream meet their public contract without modifying retained aliases.
  - Evidence produced: Gateway diff and JSON/SSE receipts.
  - Stop/escalate condition: A top-level scalar schema or new public result field becomes necessary.
  - Unlocks: P01.S05.

- P01.S05 Measure native delivery agreement
  - Action: Record accepted cases, mismatches and extra dispatches. Count each returned answer once.
  - Why now: Search rendering depends on these ownership rules.
  - Files/surfaces: `internal/gateway/httpapi/native_response_test.go`.
  - Requirement link: REQ-691, REQ-692.
  - Verification link: TEST-403, EVAL-003.
  - Verification mode: MEASURE
  - Command/procedure: `make test-api`.
  - Expected result: Zero contractual mismatches and zero replay dispatches.
  - Evidence produced: Phase SHA and case counts.
  - Stop/escalate condition: A supplied terminal field is silently replaced.
  - Unlocks: P01.S06.

- P01.S06 Audit admission and delivery ownership
  - Action: No refactor needed if both execution paths use one validator and both Chat forms receive the effective projection.
  - Why now: Review the measured green implementation before phase exit.
  - Files/surfaces: `internal/runtime/native_admission.go`.
  - Requirement link: REQ-691, REQ-692.
  - Verification link: TEST-224.
  - Verification mode: VERIFY
  - Command/procedure: `make test-unit`.
  - Expected result: Green controls and one owner for the decision.
  - Evidence produced: Review receipt and verified SHA.
  - Stop/escalate condition: Duplicated policy requires refactoring under the same controls.
  - Unlocks: Phase exit, then P02.S01.

### Phase P02: Search output preserves evidence and rendering independence

Goal and lifecycle evidence: REQ-693 and REQ-694. Capture final-answer text, native extensions, digest-bound ranges and option-order receipts through public Go and HTTP. Use the P00 corpus and retain before/after samples at the phase SHA. Risk is historical optional metadata. Estimates: 88/85, 4/3, 75/12/12, 5, Must, cross-package, 0. Legacy rows and copy ownership make this the least certain compatibility change.

- P02.S01 Expose aggregate separator mismatches
  - Action: Extend the search projection fixture with all four joins, empty/multipart messages, Unicode, changed order and equivalent single-answer JSON.
  - Why now: P01 established native answer selection.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-693.
  - Verification link: TEST-536.
  - Verification mode: RED
  - Command/procedure: `make test-api`.
  - Expected result: A valid LF aggregate fails. Final-only and existing directly joined controls pass.
  - Evidence produced: Named join failure and matched controls.
  - Stop/escalate condition: A supposed historical row has no writer provenance.
  - Unlocks: P02.S02.

- P02.S02 Match original message boundaries before pruning
  - Action: Compare ordered fragments using bounded byte cursors. Skip empty messages and preserve each part's exact bytes. Leave unmatched aggregates to normal admission.
  - Why now: The prior messages disappear during provider normalization.
  - Files/surfaces: `internal/providers/normalize.go`, `internal/runtime/native_response.go`, `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-693.
  - Verification link: TEST-536.
  - Verification mode: GREEN
  - Command/procedure: `make test-api`.
  - Expected result: All four join cases and the existing search projection suite pass.
  - Evidence produced: Join diff and per-subcase results.
  - Stop/escalate condition: A changed or reordered answer is accepted.
  - Unlocks: P02.S03.

- P02.S03 Expose shared maps and unbacked search annotations
  - Action: Add old raw citations, similar calls, non-web annotations and source/diagnostic off/on/off on one result.
  - Why now: The final message and its digest now have a stable independent oracle.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-694.
  - Verification link: TEST-536.
  - Verification mode: RED
  - Command/procedure: `make test-api`.
  - Expected result: Mutation or unbacked evidence fails for affected callers. Independent renders still pass.
  - Evidence produced: Input-map digest and returned evidence assertions.
  - Stop/escalate condition: A fixture erases the raw fields before public Go observes them.
  - Unlocks: P02.S04.

- P02.S04 Bind native web metadata to canonical evidence
  - Action: Match ordered calls including optional ID, status and owned action fields. Strip raw URL decorations on owned public results before fresh write or replay publication. At delivery copy changed paths, retain extension keys, and apply digest/range-checked citations and requested sources once.
  - Why now: P02.S03 shows which callers and paths need owned projections.
  - Files/surfaces: `internal/providers/{normalize,search_result}.go`, `internal/runtime/{attempt,cache,search}.go`, `internal/gateway/httpapi/{responses,stream}.go`.
  - Requirement link: REQ-694.
  - Verification link: TEST-536.
  - Verification mode: GREEN
  - Command/procedure: `make test-api`.
  - Expected result: Direct Go and both HTTP forms pass, including partial evidence, file citations, tool-only Chat and repeated option changes. Historical bytes stay identical.
  - Evidence produced: Ownership diff and complete passing receipt.
  - Stop/escalate condition: A valid old row requires a new key or uncorroborated URL.
  - Unlocks: P02.S05.

- P02.S05 Measure multipart selection and rendering
  - Action: Compare full-path samples with P00. Retain corpus digests and sample order.
  - Why now: Both producer selection and HTTP projection affect allocations.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-693, REQ-694.
  - Verification link: EVAL-002.
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^$' -bench '^BenchmarkPR191NativeDelivery$' -benchmem -count=5`.
  - Expected result: Every sample recorded, bounds hold, and changed allocation costs are attributable.
  - Evidence produced: Phase SHA, ns/op, B/op and allocs/op for both revisions.
  - Stop/escalate condition: Superlinear growth, unexplained regression or missing baseline.
  - Unlocks: P02.S06.

- P02.S06 Audit ownership of search projections
  - Action: No refactor needed if the shared evidence policy and changed-path copies serve each public surface.
  - Why now: Review the measured green implementation before phase exit.
  - Files/surfaces: `internal/gateway/httpapi/responses.go`.
  - Requirement link: REQ-693, REQ-694.
  - Verification link: TEST-536.
  - Verification mode: VERIFY
  - Command/procedure: `make test-api`.
  - Expected result: Green controls and one owner for the decision.
  - Evidence produced: Review receipt and verified SHA.
  - Stop/escalate condition: Duplicated policy requires refactoring under the same controls.
  - Unlocks: Phase exit, then P03.S01.

### Phase P03: Repair evidence belongs to its triggering generation

Goal and lifecycle evidence: REQ-695. Use distinguishable search evidence and count model/search dispatches and cache writes. Save repair-history input, returned evidence and replay at the phase SHA. Old rows lack ancestry. Estimates: 95/92, 2/1, 40/4/5, 5, Must, local runtime, 0. The existing repair-history transition already identifies the owner.

- P03.S01 Expose evidence inherited from a discarded attempt
  - Action: Replace the old stale-evidence expectation with generation A discarded, generation B entering repair and an injected repair offering unrelated C.
  - Why now: The current test explicitly accepts A surviving into replay.
  - Files/surfaces: `internal/runtime/search_test.go`.
  - Requirement link: REQ-695.
  - Verification link: TEST-534.
  - Verification mode: RED
  - Command/procedure: `make test-observability`.
  - Expected result: Returning A or C fails. An independent generation returning its own B is the positive control.
  - Evidence produced: Attempt-number, source and dispatch assertions.
  - Stop/escalate condition: Sources cannot be distinguished in the fixture.
  - Unlocks: P03.S02.

- P03.S02 Bind search when appending repair history
  - Action: Assign or clear validated generation evidence at history append. Use it exclusively on repair, retain it through escalation and reset on rerun.
  - Why now: Generation identity and output are still available together.
  - Files/surfaces: `internal/runtime/recovery_execute.go`.
  - Requirement link: REQ-695.
  - Verification link: TEST-534.
  - Verification mode: GREEN
  - Command/procedure: `make test-observability`.
  - Expected result: Only admissible B survives. Jina retrieval attached to an actual generation remains attributable.
  - Evidence produced: Runtime diff and fresh/replay ledger.
  - Stop/escalate condition: A discarded attempt disappears from incurred cost.
  - Unlocks: P03.S03.

- P03.S03 Measure lineage across retries and reruns
  - Action: Record provenance mismatches and dispatch counts. Include escalation and the first rerun.
  - Why now: Escalation and rerun share recovery machinery.
  - Files/surfaces: `internal/runtime/search_test.go`, `internal/providers/web_search_test.go`.
  - Requirement link: REQ-695.
  - Verification link: TEST-534, EVAL-003.
  - Verification mode: MEASURE
  - Command/procedure: `make test-observability` and `make test-unit`.
  - Expected result: Zero cross-generation evidence, one memoized retrieval in its control and zero replay dispatches.
  - Evidence produced: Phase SHA, model/search counters and cache receipts.
  - Stop/escalate condition: A reader claims to reconstruct ancestry absent from storage.
  - Unlocks: P03.S04.

- P03.S04 Audit generation evidence ownership
  - Action: No refactor needed if the history transition already owns the generation and the triggering attempt.
  - Why now: Review the measured green implementation before phase exit.
  - Files/surfaces: `internal/runtime/recovery_execute.go`.
  - Requirement link: REQ-695.
  - Verification link: TEST-534.
  - Verification mode: VERIFY
  - Command/procedure: `make test-observability`.
  - Expected result: Green controls and one owner for the decision.
  - Evidence produced: Review receipt and verified SHA.
  - Stop/escalate condition: Duplicated policy requires refactoring under the same controls.
  - Unlocks: Phase exit, then P04.S01.

### Phase P04: Attempts, artifacts and preparation report the actual outcome

Goal and lifecycle evidence: REQ-696 and REQ-697. Exercise ordinary/planned calls, public capture, loopback provider and the real gateway error mapper. Record observation, redaction, accounting and error-chain evidence at the phase SHA. A local timeout can coexist with remote uncertainty. Estimates: 92/90, 4/2, 65/6/8, 5, Must, cross-package, 0. Both loops already share accounting and final classification.

- P04.S01 Expose misattributed parse artifacts and eager encoding
  - Action: Add two parses with raw text first on attempt two, absent-body, counted-success, encoder-failure and canceled/unconfirmed cases.
  - Why now: The projector currently guesses from the first parse category.
  - Files/surfaces: `internal/traces/parity_test.go`, `stateless_contract_test.go`, `internal/runtime/repair_test.go`.
  - Requirement link: REQ-696.
  - Verification link: TEST-016.
  - Verification mode: RED
  - Command/procedure: `make test-unit`.
  - Expected result: Wrong artifact ID, spurious artifact or extra success marshal fails. A genuine first-attempt raw artifact remains valid.
  - Evidence produced: Artifact IDs, marshal and dispatch counts.
  - Stop/escalate condition: Capture bypasses the public callback entirely.
  - Unlocks: P04.S02.

- P04.S02 Carry verified parse evidence to the projector
  - Action: Account first, prepare needed repair input before finalization, and capture genuine evidence only after confirmed parse classification. Pass attempt and payload directly to the internal projector.
  - Why now: The tests distinguish repair input from raw provider evidence.
  - Files/surfaces: `internal/runtime/{execute,recovery_execute,attempt,types}.go`, `internal/traces/traces.go`, `client.go`.
  - Requirement link: REQ-696.
  - Verification link: TEST-016.
  - Verification mode: GREEN
  - Command/procedure: `make test-unit`.
  - Expected result: Correct redacted artifact or trace alone, zero success marshals, preserved incurred cost on encoding failure.
  - Evidence produced: Public callback receipt and projector diff.
  - Stop/escalate condition: A public Trace field or guessed attempt is needed.
  - Unlocks: P04.S03.

- P04.S03 Expose preparation error precedence
  - Action: Inject cancellation on prepare return, logical deadlines and uncertainty. Compare first/later prepare, caller validation, runtime missing binding, static configuration, transport and actual repair-input limit.
  - Why now: The later branch forces a configuration reason regardless of cause.
  - Files/surfaces: `internal/runtime/recovery_decisions_test.go`, `internal/gateway/httpapi/native_recovery_test.go`.
  - Requirement link: REQ-697.
  - Verification link: TEST-462.
  - Verification mode: RED
  - Command/procedure: `make test-observability`.
  - Expected result: Later preparation misclassifies a known cancellation or size bound. Existing first-prepare and caller-error controls pass.
  - Evidence produced: Error chain, status, progress and remaining-effect counts.
  - Stop/escalate condition: Wall-clock sleeps determine the result.
  - Unlocks: P04.S04.

- P04.S04 Classify preparation failures at their owner
  - Action: Recheck original context and injected clock after Prepare returns success or error. Preserve uncertainty and last dispatched stage. Mark genuine configuration locally and retain typed limits and HTTP ownership.
  - Why now: The same endpoint error family can originate during dispatch.
  - Files/surfaces: `internal/runtime/{execute,recovery_execute}.go`, `internal/providers/router.go`, `client.go`, `internal/gateway/httpapi/{handlers,reference}.go`.
  - Requirement link: REQ-697.
  - Verification link: TEST-462.
  - Verification mode: GREEN
  - Command/procedure: `make test-observability`.
  - Expected result: No additional cache/dispatch after a confirmed stop. Invalid caller options retain HTTP 400, missing server configuration retains a server error, and dispatch TLS retains its transport diagnosis.
  - Evidence produced: Matched initial/later receipts.
  - Stop/escalate condition: Public preflight and runtime defense are conflated.
  - Unlocks: P04.S05.

- P04.S05 Measure recovery accounting and diagnostic agreement
  - Action: Record discrepancies across trace, terminal progress, returned error, observation and ledger. Include pre-dispatch and post-dispatch cases.
  - Why now: Each failure can affect several independently consumed outputs.
  - Files/surfaces: `stateless_contract_test.go`, `internal/runtime/recovery_decisions_test.go`.
  - Requirement link: REQ-696, REQ-697.
  - Verification link: TEST-016, TEST-462, EVAL-003.
  - Verification mode: MEASURE
  - Command/procedure: `make test-unit` and `make test-observability`.
  - Expected result: Zero false raw artifacts, classification disagreements and unaccounted dispatches.
  - Evidence produced: Phase SHA and per-attempt receipts.
  - Stop/escalate condition: An uncertain dispatch is replayed.
  - Unlocks: P04.S06.

- P04.S06 Audit shared attempt finalization
  - Action: No refactor needed if both loops share classification and the artifact projector accepts a verified pair.
  - Why now: Review the measured green implementation before phase exit.
  - Files/surfaces: `internal/runtime/attempt.go`.
  - Requirement link: REQ-696, REQ-697.
  - Verification link: TEST-016, TEST-462.
  - Verification mode: VERIFY
  - Command/procedure: `make test-unit` and `make test-observability`.
  - Expected result: Green controls and one owner for the decision.
  - Evidence produced: Review receipt and verified SHA.
  - Stop/escalate condition: Duplicated policy requires refactoring under the same controls.
  - Unlocks: Phase exit, then P05.S01.

### Phase P05: The candidate is qualified for a merge decision

Goal and lifecycle evidence: REQ-698. Run old/new readers using independent writer bytes, then certify the exact candidate. Archive receipts by SHA. Historical compatibility is medium-high confidence until measured. Estimates: 85/92, 4/3, 55/4/4, 5, Must, cross-revision, 0. Actual binaries expose regressions a same-revision round trip cannot.

- P05.S01 Measure both upgrade and rollback
  - Action: Execute the §8 matrix against historical writers and the candidate, including result bytes, direct Go, buffered HTTP, SSE, counters and known old-reader limitations.
  - Why now: The complete candidate determines the observable projection.
  - Files/surfaces: `scripts/qualify-pr191-replay.sh`, `internal/gateway/httpapi/testdata/native-search-v7-cache.json`.
  - Requirement link: REQ-690, REQ-692, REQ-694, REQ-698.
  - Verification link: TEST-011, EVAL-001.
  - Verification mode: MEASURE
  - Command/procedure: `bash scripts/qualify-pr191-replay.sh candidate`.
  - Expected result: Every writer/reader row matches its stated hit, cold or integrity outcome.
  - Evidence produced: Pairwise receipts and row digests.
  - Stop/escalate condition: Extra cost, unreadable supported row or loss beyond the old reader's baseline.
  - Unlocks: P05.S02.

- P05.S02 Qualify the final candidate SHA
  - Action: Run deterministic, race and static gates on a clean checkout and inspect hosted fast and CodeQL conclusions for that SHA. No refactor needed for this evidence-only phase.
  - Why now: All owner phases and rollback receipts must refer to the same code.
  - Files/surfaces: `Makefile`, `.github/workflows/test-hierarchy.yml`, PR 191.
  - Requirement link: REQ-698.
  - Verification link: TEST-210, EVAL-001.
  - Verification mode: VERIFY
  - Command/procedure: `make test-fast`, `make test-race`, `make lint`, `git diff HEAD --check`, `gh pr checks 191`. Match PR head using `gh pr view 191 --json headRefOid`.
  - Expected result: Local gates pass, hosted conclusions pass at the candidate SHA and the receipt records any historical limitations.
  - Evidence produced: Final SHA, command results, CI URLs and merge recommendation.
  - Stop/escalate condition: Pending or failed required check, changed SHA or incomplete matrix.
  - Unlocks: Phase exit and maintainer merge decision.

## 6. Evaluations

Budgets are estimates on a warm local toolchain. New benchmark and history-driver entry points are introduced in P00.S01 before their first execution. Correctness thresholds are binding. Timing and allocation measurements are descriptive until an ADR adopts a numerical limit.

```yaml
- id: EVAL-001
  purpose: holdout
  metrics: [writer_reader_pairs, outcome_mismatches, provider_calls, cache_writes, changed_rows]
  thresholds: {required_pairs_executed_pct: 100, outcome_mismatches: 0, unexpected_calls: 0, unexpected_writes: 0, changed_rows_on_read: 0}
  seeds: [191]
  runtime_budget: 10 min per driver mode
- id: EVAL-002
  purpose: dev
  metrics: [ns_per_op, bytes_per_op, allocations_per_op, aggregate_bytes_examined, success_repair_marshals]
  thresholds: {samples_per_input_per_revision: 5, full_aggregate_join_copies: 0, allowed_separator_candidates: 4, success_repair_marshals: 0}
  seeds: [191]
  runtime_budget: 5 min per revision
- id: EVAL-003
  purpose: adversarial
  metrics: [delivery_mismatches, wrong_evidence_attempts, wrong_artifact_ids, post_stop_effects, unaccounted_dispatches]
  thresholds: {delivery_mismatches: 0, wrong_evidence_attempts: 0, wrong_artifact_ids: 0, post_stop_effects: 0, unaccounted_dispatches: 0}
  seeds: [191]
  runtime_budget: 10 min across focused owner suites
```

EVAL-002 uses fixed multipart corpora at increasing sizes within the response cap, including a near-limit instance. Benchmark normalizing the original provider object and rendering independent HTTP options on the result. Report join work from the test harness and inspect the implementation for whole-string joins. Record success-marshaler calls in the P04 fixture. For EVAL-003 use the exact owner commands in §7.3 and record the named subcase population and counters. A vacuous selection is a failed evaluation. Candidate thresholds apply when the owning phase is complete. Keep all baseline failures as measured observations.

## 7. Tests

### 7.1 Inventory

Go uses `testing`, `httptest`, official SDK fixtures and local injected effects in `*_test.go`. The `Makefile` owns `make test-unit`, `make test-api`, `make test-observability`, `make test-parity`, `make test-integration`, `make test-race`, `make lint` and `make test-fast`. The fast scheduler is `scripts/run-test-tier.mjs`. It includes deterministic Phoenix/ExUnit in `frontend/**/test/` and dependency-free Node tests. The canonical catalog is `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`. Tag new cases with `SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001` and their canonical ID, e.g. `// TEST-224`. Keep existing registered test entry points discoverable.

### 7.2 Suites

| Suite | Purpose and runner | Command | Estimated budget and schedule |
| --- | --- | --- | --- |
| Unit | Go runtime, public Go and cache fixtures | `make test-unit` | 3 min, pre-commit and CI |
| Integration | In-process ordinary HTTP, SDK and SSE; runtime/trace observers | `make test-api`, `make test-observability` | 2 min each, affected pre-commit and CI |
| Integration | Actual writer/reader worktrees with synthetic local data | `bash scripts/qualify-pr191-replay.sh candidate` | 10 min, candidate qualification |
| Perf | Go benchmark, matched multipart and near-limit inputs | `go test ./internal/gateway/httpapi -run '^$' -bench '^BenchmarkPR191NativeDelivery$' -benchmem -count=5` | 5 min per revision, baseline and candidate |
| Static | Go vet, parity and scheduler policy | `make lint`, `make test-parity` | 3 min each, pre-merge/CI |
| Integration | Race detector and full offline fast gate | `make test-race`, `make test-fast` | 20 min each, candidate/CI as configured |

### 7.3 Definitions

All test data is synthetic and process-owned. Use fixed case order or seed 191, injected clock and IDs, bounded loopback HTTP, isolated cache, no paid credentials and no SDK retries. Runtime estimates include each selected command's broader suite.

| ID and name | Type and requirements | Location | Exact command | Fixtures, controls and pass criteria | Expected runtime |
| --- | --- | --- | --- | --- | --- |
| TEST-011 Writer/reader parity | integration; REQ-690, REQ-692, REQ-694, REQ-698 | `scripts/qualify-pr191-replay.sh` | `bash scripts/qualify-pr191-replay.sh candidate` | P00-created driver runs portable public-API fixture probes in detached historical/candidate worktrees. Use the same endpoint identity with test-local dialing, capture each writer's actual bytes, then read under each binary. All §8 dispositions, costs, digests and old-reader controls agree. | 10 min |
| TEST-224 Lossless cache and result admission | unit; REQ-690, REQ-691, REQ-692 | `client_cache_test.go` | `make test-unit` | Seed blank/padded/v3/v4 rows, metadata-only custom Responses, content-only typed assistant, 0/128/129 tools, parsed-only text objects, false and zero, nested large integer and conflicting assistant text. Compare absent/null/empty fields, ordered tools and producer/stage. Hits and integrity failures add zero dispatches/writes. | 3 min |
| TEST-403 Native delivery | integration; REQ-691, REQ-692 | `internal/gateway/httpapi/native_response_test.go` | `make test-api` | Loopback Chat/Responses, typed client and SDK. Include trailing refusal or malformed call, conflicting and repeated parsed/json aliases, multipart content, sparse metadata and stop-with-tools. Native generation/rerun is eligible per branch. Repairs, batch, translation, Jina and Perplexity agent use normalized delivery. Root-string schemas reject before dispatch. Compare Go types, exact text and independent terminal/tool oracles. | 2 min |
| TEST-536 Search projection | integration; REQ-693, REQ-694 | `internal/gateway/httpapi/web_search_projection_test.go` | `make test-api` | Final-only, four joins, mixed/reordered, empty messages, Unicode, split parts and equivalent single-message JSON. Include v7/v8 replay, duplicate-looking calls, zero/missing action, `queries`, file citation, bad offset/digest and tool-only Chat. Off/on/off leaves input and row identical; URL citations appear once only when supported, with sources only on opt-in. | 2 min |
| TEST-534 Generation evidence | unit; REQ-695 | `internal/runtime/search_test.go` | `make test-observability` | A supplies discarded empty output, B triggers repair with absent/invalid/valid evidence, C offers unrelated evidence on repair. Verify actual history attempt, escalation, fresh rerun and cached output. Only valid B is inherited. Count every incurred dispatch and use the existing Jina memoization control in the full Go suite. | 2 min |
| TEST-016 Parse artifact attribution | unit; REQ-696 | `internal/traces/parity_test.go` | `make test-unit` | Extend parity plus public capture in `stateless_contract_test.go`. Two genuine parses, raw body first on attempt 2; canceled/uncertain and no-body controls; counting and failing marshalers. Actual ID names attempt 2, original text is redacted, empty evidence yields trace alone, failed encoding retains costs and stops, successful repair-only marshals equal zero. | 3 min |
| TEST-462 Preparation outcomes | integration; REQ-697 | `internal/runtime/recovery_decisions_test.go` | `make test-observability` | Inject first/later prepare success and error across deadline, narrower timeout and uncertainty. Use real router repair input above 128 KiB, caller-invalid field, server binding and transport controls. Prior attempts and ledger survive. Context, typed limits, HTTP and trace agree, with zero further cache/model effects after confirmed stop. | 2 min |
| TEST-210 Aggregate qualification | static; REQ-698 | `internal/testkit/test_tier_policy_test.go` | `make test-fast` | Existing browser-free fast runner discovers all affected default-tag cases. All tasks pass at candidate SHA; record runtime, task outcomes and hosted conclusions separately. | 20 min |

## 8. Data contract and historical compatibility

Current cache envelope uses `SchemaVersion=4`, `OperationHash`, `CacheVersion` and `ProviderResult`. Preserve number precision, typed assistant vs ordinary JSON, provider/result ledgers, producer identity, `GenerationTarget` and `CompletedBy`. Preserve `harden-llm.trace.v3` and existing redacted artifact paths. Synthetic cache records contain no credentials, bearer material or real customer output.

| Stored class | Required result |
| --- | --- |
| Valid shared key, including sparse native and normalized repaired output | Hit with zero dispatches/writes, preserve identity. Include a retired repair producer and supported legacy producer-only normalized rows. |
| Historical alias-only or raw URL annotations | Go receives validated output/evidence. Gateway fills admitted text once, preserves non-web extensions and emits only substantiated web ranges. Read leaves row bytes intact. Old reader is judged against its measured baseline, including known alias-stream limitations. |
| Native Responses web search formerly at v7 | Candidate incurs one cold provider call and one write at `v8-native-search`; old reader still hits its v7 row. Existing valid v8 hits. Ordinary, translated and Jina keys keep their established versions. |
| Blank identity, contradictory calls, unsolicited legacy web call or ambiguous native stage | Bounded integrity error, zero repair, dispatch or rewrite. Explicit refresh or expiry belongs to the caller. Valid identity on schema v3 follows its established cold path. |
| Old repaired result missing evidence ancestry | No automatic reconstruction or paid replay. Record the limitation and use explicit refresh or expiry for an identified key. Old redacted artifacts cannot be reassigned from their content. |

## 9. Reproducibility

Use a clean Linux checkout with both historical Git objects and locally available dependencies. CI uses `ubuntu-latest`, Go 1.26.11, Node 22.22.1, Elixir 1.20.2 and OTP 28.4.3. Record actual kernel, architecture, tool versions, CPU, worker settings, SHA and fixture hashes for each measurement. Use the same idle host and process-owned loopback fixtures across samples. On the reference host export `PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH`. The Makefile supplies its existing GOPRIVATE and race-worker defaults. Default suites require no browser, Docker, GPU or provider key. Revisit the separate PostgreSQL/Garage integration gate if a persistence contract change is proposed.

## 10. Requirements Traceability Matrix

| Phase | REQ-### | TEST-### | Test Path | Command |
| --- | --- | --- | --- | --- |
| P00 | REQ-690 | TEST-224 | `client_cache_test.go` | `make test-unit` |
| P01 | REQ-691 | TEST-224 | `client_cache_test.go` | `make test-unit` |
| P01 | REQ-691 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `make test-api` |
| P01 | REQ-692 | TEST-224 | `client_cache_test.go` | `make test-unit` |
| P01 | REQ-692 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `make test-api` |
| P02 | REQ-693 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `make test-api` |
| P02 | REQ-694 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `make test-api` |
| P03 | REQ-695 | TEST-534 | `internal/runtime/search_test.go` | `make test-observability` |
| P04 | REQ-696 | TEST-016 | `internal/traces/parity_test.go` | `make test-unit` |
| P04 | REQ-697 | TEST-462 | `internal/runtime/recovery_decisions_test.go` | `make test-observability` |
| P05 | REQ-690 | TEST-011 | `scripts/qualify-pr191-replay.sh` | `bash scripts/qualify-pr191-replay.sh candidate` |
| P05 | REQ-692 | TEST-011 | `scripts/qualify-pr191-replay.sh` | `bash scripts/qualify-pr191-replay.sh candidate` |
| P05 | REQ-694 | TEST-011 | `scripts/qualify-pr191-replay.sh` | `bash scripts/qualify-pr191-replay.sh candidate` |
| P05 | REQ-698 | TEST-011 | `scripts/qualify-pr191-replay.sh` | `bash scripts/qualify-pr191-replay.sh candidate` |
| P05 | REQ-698 | TEST-210 | `internal/testkit/test_tier_policy_test.go` | `make test-fast` |

## 11. Execution log template

Copy one entry per phase. Use counts and denominators for discrete results. For repeated measurements report sample size, mean ± sample standard deviation and 95% confidence interval. A single observation has no estimated interval.

| Phase | Phase Status (Pending/Done) | Completed Steps | Quantitative Results | Issues/Resolutions | Failed Attempts | Deviations | Lessons Learned | ADR Updates | SHA and evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Pending | | | | | | | | |
| P01 | Pending | | | | | | | | |
| P02 | Pending | | | | | | | | |
| P03 | Pending | | | | | | | | |
| P04 | Pending | | | | | | | | |
| P05 | Pending | | | | | | | | |

## 12. ADR index

- ADR-HLLM-015 — use the lowest sufficient deterministic test tier.
- ADR-HLLM-018 — canonical execution, attempt budget and accounting.
- ADR-HLLM-021 — execution, preparation and effects have explicit owners.
- ADR-HLLM-022 — replay validates identity, producer and exact values.
- ADR-HLLM-024 — bounded recovery and progress share execution facts.
- ADR-HLLM-032 — matching ordinary routes retain native output and fill compatibility fields at delivery.
- ADR-HLLM-033 — stateless core and stateful composition share one engine.
- ADR-HLLM-036 — URL citations bind to selected text and partial evidence remains explicit.

## 13. Consistency check

- Nine requirements map to eight defined tests. Each RTM row uses its definition's path and command.
- Six ordered phases use explicit verification modes, red-before-green pairs and phase-boundary evidence. New qualification tooling is introduced in P00.
- The evaluations distinguish verified historical behavior, measured costs and future merge gates. Implementation, historical qualification and candidate CI remain pending.
