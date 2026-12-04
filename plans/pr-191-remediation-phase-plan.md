# 1. Harden-LLM PR 191 implementation and verification plan

- Document ID: PLAN-HLLM-191-PHASES. Version 1.3. Closed 2026-12-01.
- Owners: Go runtime maintainer for admission and recovery, provider maintainer for wire normalization, gateway maintainer for delivery, PR maintainer for compatibility qualification.
- Configuration: `fix/runtime-review-batch`; base `52afa72`, reviewed application `780c734`, RCA `584d0f9`. Phase receipts are recorded in §11.

The merge criteria covered native answers, cache replay, search evidence and repair diagnostics on the candidate SHA. Eight review points refined nine findings. Section 11 records the results and expected historical exceptions. The [line-level RCA](pr-191-admission-and-recovery-remediation-plan.md) retains source anchors and baseline observations.

## 2. Design consensus and trade-offs

| Review point | Verdict | Decision and reason |
| --- | --- | --- |
| 1. Structured aliases | DECISION | Finish scanning the envelope before accepting an answer. Preserve source text and fill missing HTTP parts once at delivery. Public schemas require an object root, so a new structured-string renderer flag has no public use case. |
| 2. Go result types | AGAINST a one-tool minimum | Content-only typed assistants replayed with one total dispatch. Accept nonblank content or valid tool calls. A tool-shaped user JSON object remains ordinary schema data. |
| 3. Native eligibility | FOR a prepared capability | Keep the router’s capture decision on its existing prepared request. Expose that one fact to admission with a single method on the existing opaque value. Every executor follows the same protocol, stage and answer checks. Keep the public executor contract and existing keys. Matching ordinary Responses and Jina can share `v7-native`; route eligibility cannot be inferred from that version. |
| 4. Search aggregates | FOR bounded matching | Use the selected message texts and standard Go string operations before pruning. Retain semantic JSON comparison for one structured answer. |
| 5. Search fidelity | DECISION | Validate canonical web evidence before publishing to Go. Project HTTP fields on owned copies. Preserve native action extensions and ordinary non-web annotations. Direct Go callers bypass the gateway. |
| 6. Version and lineage | DECISION | Default an omitted request version. A stored blank cannot establish identity. Bind search to the generation entering repair history, since a retry may have discarded an earlier generation. |
| 7. Parse artifacts | AGAINST inferring the owner | Pass the verified attempt and payload into the existing internal projector. This preserves public Trace, existing redaction and artifact names and avoids serializing successful output. |
| 8. Preparation errors | FOR cause-specific classification | Check the original context after preparation. Classify static configuration at its source. Endpoint and TLS failures can also arise during dispatch and require their own diagnosis. |

The owner approved **1B, 2B and 3B** in the [decision record](../ask_me/pr-191-cache-and-citation-decisions.md). Preserve producer-only normalized replay in the existing validator. Apply evidence attribution prospectively. Qualify direct Go and both HTTP delivery modes in the existing contract suites. No historical customer case or additional downstream dependency was identified.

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
| REQ-693 | func | For native search, select the final answer for exact joins of at least two nonempty messages with empty, space, LF or double LF separators. Preserve multipart bytes and single-answer JSON equivalence. Preserve the existing 16 MiB response and 64 KiB diagnostics limits. The fixed four separators bound comparisons to four passes. |
| REQ-694 | data | Native calls match validated search occurrences, actions and status. URL offsets require matching text digest and valid Unicode bounds. Preserve unrelated extensions and per-request source inclusion. Rendering never modifies a caller's input or a stored row. |
| REQ-695 | reliability | Repairs use only their triggering generation's valid evidence. Escalation retains it, rerun starts fresh, and cached output and incurred accounting preserve that distinction. |
| REQ-696 | security | A redacted parse artifact identifies the attempt that supplied genuine parse evidence. Missing, canceled or uncertain evidence yields no raw artifact. Synthesized repair input is distinguishable from provider text. Required encoding failure terminates coherently after accounting. |
| REQ-697 | reliability | After first or later preparation, a confirmed parent stop prevents cache work and dispatch. Preserve effect uncertainty, typed limits, caller validation, server configuration and transport diagnoses across errors, diagnostics, trace and progress. |
| REQ-698 | nfr | At the candidate SHA, actual writer/reader pairs covering each changed stored behavior reproduce expected results and costs in both directions. Default deterministic, race, static and hosted PR gates pass. |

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

Compute controls: `branch_limits=1` active implementation branch, `reflection_passes=2` maximum (implementation review and final evidence review within the existing PR workflow), `early_stop%=0` for mandatory cases. Stop on ambiguity or nondeterminism. Resume from the last verified SHA after recording the cause and rerunning its affected control. Proceed only with complete traceability. Escalate an unclassifiable supported row or ambiguous public contract. Stop for an unapproved schema, cache-key or public API change.

| Risk | Trigger | Mitigation |
| --- | --- | --- |
| Hidden replay cost | Extra dispatch/write or lost original row | Preserve bytes, record exact writer/key and block qualification. |
| Native projection drift | Go, terminal JSON or joined stream disagrees | Compare each surface to an independent expected answer and validate whole envelopes before pruning. |
| Misattributed work | Wrong source, raw artifact, stop reason or ledger | Use distinguishable attempts, deterministic clock and dispatch counters. |
| Misleading performance result | Changed host, corpus or option order | Repeat paired measurements on the same host and retain all samples. |

For a given SHA, a passing receipt with the same command and assertions can serve multiple subtasks, including measurement and ownership review. Record it once. Re-execute after a relevant code or fixture change. Section 7.3 identifies the owning test for each behavior.

Phase estimates below are planning judgments. Vectors give confidence %, long-term robustness %, internal/external component interactions, complexity %, feature creep %, technical debt %, YAGNI fit out of 5, MoSCoW priority, scope and architectural changes count. External interactions count contracts exercised outside the changed package group. This is a standards-informed engineering plan for an ordinary software service. Its evidence supports repository review, without asserting regulatory certification.

### Phase P00: Historical identities produce predictable cache outcomes

Goal and lifecycle evidence: REQ-690 and REQ-698. Compare real writers with fixed input, endpoint and cache domain. The root codec owns identity validation. Save writer SHAs, digests, counter output and the phase SHA. Historical objects must be available locally. Estimates: 95/94, 2/1, 30/5/5, 5, Must, local cache codec, 0. The correction is small and rollback depends on genuine writer data.

- P00.S01 Record baseline cache behavior from the existing fixture
  - Action: Reuse the genuine v7 search record and the existing replay test; retain fixture hash, fresh/hit counts and the untouched original row. For newly affected shapes capture the missing real writer bytes during §8 qualification.
  - Why now: The stored fixture already came from the base binary. It supplies a reproducible cost control.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`, `internal/gateway/httpapi/testdata/native-search-v7-cache.json`.
  - Requirement link: REQ-690, REQ-698.
  - Verification link: TEST-536, EVAL-001.
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestResponsesSearchProjection$/^cache_replay$' -count=1`.
  - Expected result: One new call/write for the v7→v8 operation, then valid buffered and streamed hits. Both rows coexist.
  - Evidence produced: Original digest, writer SHA and test receipt.
  - Stop/escalate condition: The fixture provenance, operation identity or observed counts differ.
  - Unlocks: P00.S02.

- P00.S02 Expose blank stored versions before the v3 branch
  - Action: Extend identity cases for padded, blank and mismatched rows under v3 and v4.
  - Why now: The current reader defaults stored whitespace.
  - Files/surfaces: `client_cache_test.go`.
  - Requirement link: REQ-690.
  - Verification link: TEST-224.
  - Verification mode: RED
  - Command/procedure: `go test . ./internal/runtime ./internal/providers -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/providers -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/providers -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/providers -count=1`.
  - Expected result: A parsed-only text object or ineligible native envelope escapes. Content-only assistant and normalized repair controls pass.
  - Evidence produced: Failing type/route assertions and matched controls.
  - Stop/escalate condition: A test depends on a real provider.
  - Unlocks: P01.S02.

- P01.S02 Admit results using the active prepared generation
  - Action: Share call-type, tool, assistant-text and whole-envelope validation across fresh and cached results. Read the optional eligibility capability on each original/rerun prepared operation. Retain fresh provider refusal classifications. The stock router computes capture eligibility once after selecting search mode. Its single-method accessor carries the decision across this boundary. The existing stateful CPA admission wrapper delegates the accessor to its underlying prepared operation. This preserves the decision when dispatch permits are enabled. Pass the current prepared branch to admission. A custom executor supplies its own operation, subject to the same recognized protocol, stage, terminal-state and answer rules.
  - Why now: Input and route oracles distinguish malformed hits from sparse valid envelopes.
  - Files/surfaces: `internal/runtime/{attempt,cache,native_admission,native_response,execute,recovery_execute}.go`, `internal/providers/{router,normalize}.go`.
  - Requirement link: REQ-691, REQ-692.
  - Verification link: TEST-224.
  - Verification mode: GREEN
  - Command/procedure: `go test . ./internal/runtime ./internal/providers -count=1`.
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
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContract' -count=1`.
  - Expected result: Missing streamed text or a divergent finish reason fails. Existing plain-text/SDK controls pass.
  - Evidence produced: Buffered body, joined deltas and terminal choice assertions.
  - Stop/escalate condition: Test compares two implementations without an expected value.
  - Unlocks: P01.S04.

- P01.S04 Fill compatibility fields on owned HTTP projections
  - Action: Preserve original text fragments. Materialize an equivalent parsed-only answer once. Resolve Chat identity, timestamp, model, finish reason and annotations in a single delivery projection consumed by both buffered and streamed Chat.
  - Why now: Runtime admission has established which answer and producer are valid.
  - Files/surfaces: `internal/gateway/httpapi/{responses,handlers,stream}.go`.
  - Requirement link: REQ-692.
  - Verification link: TEST-403.
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContract' -count=1`.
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
  - Command/procedure: `go test ./internal/gateway/httpapi -run '^TestOpenAIContract' -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/providers -count=1`.
  - Expected result: Green controls and one owner for the decision.
  - Evidence produced: Review receipt and verified SHA.
  - Stop/escalate condition: Duplicated policy requires refactoring under the same controls.
  - Unlocks: Phase exit, then P02.S01.

### Phase P02: Search output preserves evidence and rendering independence

Goal and lifecycle evidence: REQ-693 and REQ-694. Capture final-answer text, native extensions, digest-bound ranges and option-order receipts through public Go and HTTP. Use the P00 corpus and retain before/after samples at the phase SHA. Risk is historical optional metadata. Estimates: 88/85, 4/3, 75/12/12, 5, Must, cross-package, 0. Legacy rows and copy ownership make this the least certain compatibility change.

- P02.S01 Expose aggregate separator mismatches
  - Action: Extend the existing search projection fixture with all four joins, empty/multipart messages, Unicode, changed order, equivalent single-answer JSON and one near-limit input using the existing response bound.
  - Why now: P01 established native answer selection.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-693.
  - Verification link: TEST-536.
  - Verification mode: RED
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1`.
  - Expected result: A valid LF aggregate fails. Final-only and existing directly joined controls pass.
  - Evidence produced: Named join failure and matched controls.
  - Stop/escalate condition: A supposed historical row has no writer provenance.
  - Unlocks: P02.S02.

- P02.S02 Match original message boundaries before pruning
  - Action: Reuse the answer scan’s message texts; skip empty messages and preserve all bytes within each message. Use one exact comparison for each of the four separators: consume each expected message and separator with `strings.CutPrefix` and require an empty remainder. This standard-library loop can compare the existing strings directly. Leave an unmatched aggregate to normal admission.
  - Why now: The prior messages disappear during provider normalization.
  - Files/surfaces: `internal/providers/normalize.go`, `internal/runtime/native_response.go`, `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-693.
  - Verification link: TEST-536.
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1`.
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
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1`.
  - Expected result: Mutation or unbacked evidence fails for affected callers. Independent renders still pass.
  - Evidence produced: Input-map digest and returned evidence assertions.
  - Stop/escalate condition: A fixture erases the raw fields before public Go observes them.
  - Unlocks: P02.S04.

- P02.S04 Bind native web metadata to canonical evidence
  - Action: Match ordered calls including optional ID, status and owned action fields. Strip raw URL decorations on owned public results before fresh write or replay publication. For each delivery own the mutable JSON before filling it. Use standard map/slice copies at the existing editing sites, sharing read-only extensions. Keep collection of raw web evidence at the provider, stripping of its decorations at public-result publication and formatting of canonical citations at HTTP delivery; each operation has one owner. Keep one web-citation rule for both transports and both writer ages. Preserve extension keys and apply requested sources once.
  - Why now: P02.S03 shows which callers and paths need owned projections.
  - Files/surfaces: `internal/providers/{normalize,search_result}.go`, `internal/runtime/{attempt,cache,search}.go`, `internal/gateway/httpapi/{responses,stream}.go`.
  - Requirement link: REQ-694.
  - Verification link: TEST-536.
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1`.
  - Expected result: Direct Go and both HTTP forms pass, including partial evidence, file citations, tool-only Chat and repeated option changes. Historical bytes stay identical.
  - Evidence produced: Ownership diff and complete passing receipt.
  - Stop/escalate condition: A valid current-format row fails shared admission or returns uncorroborated web evidence.
  - Unlocks: P02.S05.

- P02.S05 Measure search outcomes on the existing projection cases
  - Action: Collect join, citation, source-toggle and input-mutation outcomes from the same owner tests used for GREEN. Use the near-limit fixture to exercise the existing size bound.
  - Why now: The regressions concern returned values and ownership. There is no measured allocation defect.
  - Files/surfaces: `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-693, REQ-694.
  - Verification link: TEST-536, EVAL-002.
  - Verification mode: MEASURE
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1`. For the five samples use the §6 command.
  - Expected result: All accepted joins render the final answer and valid offsets. Mixed joins reject, repeated renders leave input untouched, and the documented response-size contract holds.
  - Evidence produced: Case counts and near-limit result at the phase SHA.
  - Stop/escalate condition: Wrong answer, wrong offset, input mutation or size-bound regression.
  - Unlocks: P02.S06.

- P02.S06 Audit ownership of search projections
  - Action: No refactor needed if the shared evidence policy and changed-path copies serve each public surface.
  - Why now: Review the measured green implementation before phase exit.
  - Files/surfaces: `internal/gateway/httpapi/responses.go`.
  - Requirement link: REQ-693, REQ-694.
  - Verification link: TEST-536.
  - Verification mode: VERIFY
  - Command/procedure: `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1`.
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
  - Command/procedure: `go test ./internal/runtime -run '^TestRecoverySearchEvidenceStaysOnItsGenerationBranch$' -count=1`.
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
  - Command/procedure: `go test ./internal/runtime -run '^TestRecoverySearchEvidenceStaysOnItsGenerationBranch$' -count=1`.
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
  - Command/procedure: `go test ./internal/runtime -run '^TestRecoverySearchEvidenceStaysOnItsGenerationBranch$' -count=1` and `go test ./internal/providers -run '^TestJinaFallbackSearchIsExecutedAfterPrepareAndBoundToProviderPayload$' -count=1`.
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
  - Command/procedure: `go test ./internal/runtime -run '^TestRecoverySearchEvidenceStaysOnItsGenerationBranch$' -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/traces -count=1`.
  - Expected result: Wrong artifact ID, spurious artifact or extra success marshal fails. A genuine first-attempt raw artifact remains valid.
  - Evidence produced: Artifact IDs, marshal and dispatch counts.
  - Stop/escalate condition: Capture bypasses the public callback entirely.
  - Unlocks: P04.S02.

- P04.S02 Carry verified parse evidence to the projector
  - Action: Account first, prepare needed repair input before finalization, and capture genuine evidence only after confirmed parse classification. Pass attempt and payload directly to the internal projector. Replace eager `encodeRepairOutput` and the projector’s first-parse search. Both execution loops use the same ordering.
  - Why now: The tests distinguish repair input from raw provider evidence.
  - Files/surfaces: `internal/runtime/{execute,recovery_execute,attempt,types}.go`, `internal/traces/traces.go`, `client.go`.
  - Requirement link: REQ-696.
  - Verification link: TEST-016.
  - Verification mode: GREEN
  - Command/procedure: `go test . ./internal/runtime ./internal/traces -count=1`.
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
  - Command/procedure: `go test ./internal/runtime ./internal/gateway/httpapi -run Recovery -count=1`.
  - Expected result: Later preparation misclassifies a known cancellation or size bound. Existing first-prepare and caller-error controls pass.
  - Evidence produced: Error chain, status, progress and remaining-effect counts.
  - Stop/escalate condition: Wall-clock sleeps determine the result.
  - Unlocks: P04.S04.

- P04.S04 Classify preparation failures at their owner
  - Action: Recheck original context and injected clock after Prepare returns success or error. Preserve uncertainty and last dispatched stage. Classify genuine static configuration at the site that knows it. Reuse existing context/limit error handling and preserve the underlying cause. Keep the dispatched transport classifier and current HTTP mappings intact.
  - Why now: The same endpoint error family can originate during dispatch.
  - Files/surfaces: `internal/runtime/{execute,recovery_execute}.go`, `internal/providers/router.go`, `client.go`, `internal/gateway/httpapi/{handlers,reference}.go`.
  - Requirement link: REQ-697.
  - Verification link: TEST-462.
  - Verification mode: GREEN
  - Command/procedure: `go test ./internal/runtime ./internal/gateway/httpapi -run Recovery -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/traces -count=1` and `go test ./internal/runtime ./internal/gateway/httpapi -run Recovery -count=1`.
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
  - Command/procedure: `go test . ./internal/runtime ./internal/traces -count=1` and `go test ./internal/runtime ./internal/gateway/httpapi -run Recovery -count=1`.
  - Expected result: Green controls and one owner for the decision.
  - Evidence produced: Review receipt and verified SHA.
  - Stop/escalate condition: Duplicated policy requires refactoring under the same controls.
  - Unlocks: Phase exit, then P05.S01.

### Phase P05: The candidate is qualified for a merge decision

Goal and lifecycle evidence: REQ-698. Run old/new readers using independent writer bytes, then certify the exact candidate. Archive receipts by SHA. Historical compatibility is medium-high confidence until measured. Estimates: 85/92, 4/3, 55/4/4, 5, Must, cross-revision, 0. Actual binaries expose regressions a same-revision round trip cannot.

- P05.S01 Qualify changed stored behaviors in both directions
  - Action: Use the §8 cases and §9 temporary-worktree procedure. Reuse the existing cache test, synthetic inputs and writer artifacts. Record producer, old-reader behavior, both HTTP forms, direct Go, dispatches and writes.
  - Why now: Candidate writes now exercise every change to stored content. Repeating unrelated reader combinations adds no distinct assertion.
  - Files/surfaces: `client_cache_test.go`, `internal/gateway/httpapi/web_search_projection_test.go`.
  - Requirement link: REQ-690, REQ-692, REQ-694, REQ-698.
  - Verification link: TEST-011, TEST-536, EVAL-001.
  - Verification mode: MEASURE
  - Command/procedure: Run `go test . -run '^TestCacheReplay$' -count=1` and `go test ./internal/gateway/httpapi -run '^TestResponsesSearchProjection$/^cache_replay$' -count=1` on the candidate. Run the reader probe from §9 in the candidate and applicable historical checkouts.
  - Expected result: Each changed row class has a real writer and reader receipt. The former search key survives the one expected cold call.
  - Evidence produced: Writer/reader SHAs, original and served row digests, hit/error, counts and public result assertions.
  - Stop/escalate condition: Extra cost, unsupported loss on rollback, or an absent reader receipt.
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

Budgets are estimates on a warm local toolchain. Use existing test entry points and collect counters from their assertions. The plan has no numerical latency or allocation ceiling. An observed breach of an existing resource budget warrants a focused profile.

```yaml
- id: EVAL-001
  purpose: holdout
  metrics: [writer_reader_pairs, outcome_mismatches, provider_calls, cache_writes, changed_rows]
  thresholds: {required_pairs_executed_pct: 100, outcome_mismatches: 0, unexpected_calls: 0, unexpected_writes: 0, changed_rows_on_read: 0}
  seeds: [191]
  runtime_budget: 10 min per representative writer/reader set
- id: EVAL-002
  purpose: dev
  metrics: [uniform_joins_accepted, contradictory_joins_accepted, wrong_unicode_ranges, mutated_inputs, success_repair_marshals, full_aggregate_join_copies, samples_per_input_per_revision]
  thresholds: {uniform_joins_accepted: 4, allowed_separator_candidates: 4, contradictory_joins_accepted: 0, wrong_unicode_ranges: 0, mutated_inputs: 0, success_repair_marshals: 0, full_aggregate_join_copies: 0, samples_per_input_per_revision: 5}
  seeds: [191]
  runtime_budget: 2 min per owner suite
- id: EVAL-003
  purpose: adversarial
  metrics: [delivery_mismatches, wrong_evidence_attempts, wrong_artifact_ids, post_stop_effects, unaccounted_dispatches]
  thresholds: {delivery_mismatches: 0, wrong_evidence_attempts: 0, wrong_artifact_ids: 0, post_stop_effects: 0, unaccounted_dispatches: 0}
  seeds: [191]
  runtime_budget: 10 min across focused owner suites
```

EVAL-002 uses the P02 multipart/near-limit cases and the P04 success-marshaler control. Use the same test-only fixture on the reviewed application and candidate with `go test ./internal/gateway/httpapi -run '^TestResponsesSearchProjection$/^multipart_size_bound$' -count=5 -v`. Name that subcase in P02.S01 and record its input sizes and five results per revision. Inspect the comparison for whole-aggregate joins. This retains the original sampling and copy bounds without a benchmark runner. EVAL-003 uses the owner commands in §7.3. Record the named subcase population and counters from the same run. An empty selection fails qualification. Candidate thresholds apply when the owning phase is complete. Keep the observed baseline failures.

## 7. Tests

### 7.1 Inventory

Go uses `testing`, `httptest`, official SDK fixtures and local injected effects in `*_test.go`. The `Makefile` owns `make test-unit`, `make test-api`, `make test-observability`, `make test-parity`, `make test-integration`, `make test-race`, `make lint` and `make test-fast`. The fast scheduler is `scripts/run-test-tier.mjs`. It includes deterministic Phoenix/ExUnit in `frontend/**/test/` and dependency-free Node tests. The canonical catalog is `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`. Tag new cases with `SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001` and their canonical ID, e.g. `// TEST-224`. Keep existing registered test entry points discoverable.

### 7.2 Suites

| Suite | Purpose and runner | Command | Estimated budget and schedule |
| --- | --- | --- | --- |
| Unit | Go runtime, public Go and cache fixtures | `make test-unit` | 3 min, pre-commit and CI |
| Integration | In-process ordinary HTTP, SDK and SSE; runtime/trace observers | `make test-api`, `make test-observability` | 2 min each, affected pre-commit and CI |
| Integration | Real writer fixtures and historical readers, using existing Go tests | §9 reader procedure | 10 min per changed row class, candidate qualification |

| Static | Go vet, parity and scheduler policy | `make lint`, `make test-parity` | 3 min each, pre-merge/CI |
| Integration | Race detector and full offline fast gate | `make test-race`, `make test-fast` | 20 min each, candidate/CI as configured |

### 7.3 Definitions

All test data is synthetic and process-owned. Use fixed case order or seed 191, injected clock and IDs, bounded loopback HTTP, isolated cache, no paid credentials and no SDK retries. Runtime estimates include each selected command's broader suite.

| ID and name | Type and requirements | Location | Exact command | Fixtures, controls and pass criteria | Expected runtime |
| --- | --- | --- | --- | --- | --- |
| TEST-011 Public cache replay | integration; REQ-698 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` | The existing counting cache and executor exercise normal public Go replay. Two equivalent requests prepare twice and dispatch once. The second result is a hit with the original producer and no extra write. Pair this control with EVAL-001 historical-reader receipts. | 30 s |
| TEST-224 Lossless cache and result admission | unit; REQ-690, REQ-691, REQ-692 | `client_cache_test.go` | `go test . ./internal/runtime ./internal/providers -count=1` | Seed blank/padded/v3/v4 rows, metadata-only custom Responses, content-only typed assistant, 0/128/129 tools, parsed-only text objects, false and zero, nested large integer and conflicting assistant text. Compare absent/null/empty fields, ordered tools and producer/stage. Hits and integrity failures add zero dispatches/writes. | 3 min |
| TEST-403 Native delivery | integration; REQ-691, REQ-692 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContract' -count=1` | Loopback Chat/Responses, typed client and SDK. Include trailing refusal or malformed call, conflicting and repeated parsed/json aliases, multipart content, sparse metadata and stop-with-tools. Native generation/rerun is eligible per branch. Repairs, batch, translation, Jina and Perplexity agent use normalized delivery. Root-string schemas reject before dispatch. Compare Go types, exact text and independent terminal/tool oracles. | 2 min |
| TEST-536 Search projection | integration; REQ-693, REQ-694 | `internal/gateway/httpapi/web_search_projection_test.go` | `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1` | Near-limit `multipart_size_bound`, final-only, four joins, mixed/reordered, empty messages, Unicode, split parts and equivalent single-message JSON. Include v7/v8 replay, duplicate-looking calls, zero/missing action, `queries`, file citation, bad offset/digest and tool-only Chat. Off/on/off leaves input and row identical; URL citations appear once only when supported, with sources only on opt-in. | 2 min |
| TEST-534 Generation evidence | unit; REQ-695 | `internal/runtime/search_test.go` | `go test ./internal/runtime -run '^TestRecoverySearchEvidenceStaysOnItsGenerationBranch$' -count=1` | A supplies discarded empty output, B triggers repair with absent/invalid/valid evidence, C offers unrelated evidence on repair. Verify actual history attempt, escalation, fresh rerun and cached output. Only valid B is inherited. Count every incurred dispatch and use the existing Jina memoization control in the full Go suite. | 2 min |
| TEST-016 Parse artifact attribution | unit; REQ-696 | `internal/traces/parity_test.go` | `go test . ./internal/runtime ./internal/traces -count=1` | Extend parity plus public capture in `stateless_contract_test.go`. Two genuine parses, raw body first on attempt 2; canceled/uncertain and no-body controls; counting and failing marshalers. Actual ID names attempt 2, original text is redacted, empty evidence yields trace alone, failed encoding retains costs and stops, successful repair-only marshals equal zero. | 3 min |
| TEST-462 Preparation outcomes | integration; REQ-697 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime ./internal/gateway/httpapi -run Recovery -count=1` | Inject first/later prepare success and error across deadline, narrower timeout and uncertainty. Use real router repair input above 128 KiB, caller-invalid field, server binding and transport controls. Prior attempts and ledger survive. Context, typed limits, HTTP and trace agree, with zero further cache/model effects after confirmed stop. | 2 min |
| TEST-210 Aggregate qualification | static; REQ-698 | `internal/testkit/test_tier_policy_test.go` | `make test-fast` | Existing browser-free fast runner discovers all affected default-tag cases. All tasks pass at candidate SHA; record runtime, task outcomes and hosted conclusions separately. | 20 min |

## 8. Data contract and historical compatibility

Use one current-result reader. Apply the same admission and web-evidence projection to valid v4 results regardless of writer. A missing required native fact or contradictory call fails before any output, cache write or inference. The v3 branch recognizes an obsolete identity and returns a miss before decoding. The existing producer-only rule applies to admitted normalized output; native output requires sufficient stage evidence. Keep these two tested outcomes in their current locations. A second decoder, old-key lookup, guessed provenance, read repair or automatic inference on an integrity failure would change this contract.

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

For EVAL-001, qualify distinct changes to stored data: alias-only native, historical web annotations/auxiliary action fields, and the blank-version rejection. Use the checked-in v7 fixture for the already-isolated search key. Reuse one representative for writer revisions with the same encoding and behavior; record why it covers both. For shared keys exercise historical writer → candidate reader and candidate writer → historical reader. A candidate cannot emit a blank stored identity: that case has only a historical writer direction.

Use temporary detached checkouts of `52afa72` and `780c734` only for the affected writer or reader. In the existing test-owned cache, capture `CacheRecord` at Set and preload those exact bytes at Get using the same endpoint and input. For the historical-reader run, use a test-only local copy of the existing fixture case with its input/output assertions set to that revision’s observed baseline. Run `go test ./internal/gateway/httpapi -run '^TestResponsesSearchProjection$/^cache_replay$' -count=1` for search, `go test ./internal/gateway/httpapi -run '^TestOpenAIContractNativeResponseReplay$' -count=1` for native HTTP aliases and `go test . -run '^TestCacheReplay$' -count=1` for public Go. Record which input and which actual reader each command exercised. A same-binary round trip is insufficient for a rollback claim. Keep the probe local and retain the receipt on the PR; keep only fixtures exercising a distinct ongoing regression in the repository.

## 10. Requirements Traceability Matrix

| Phase | REQ-### | TEST-### | Test Path | Command |
| --- | --- | --- | --- | --- |
| P00 | REQ-690 | TEST-224 | `client_cache_test.go` | `go test . ./internal/runtime ./internal/providers -count=1` |
| P01 | REQ-691 | TEST-224 | `client_cache_test.go` | `go test . ./internal/runtime ./internal/providers -count=1` |
| P01 | REQ-691 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContract' -count=1` |
| P01 | REQ-692 | TEST-224 | `client_cache_test.go` | `go test . ./internal/runtime ./internal/providers -count=1` |
| P01 | REQ-692 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `go test ./internal/gateway/httpapi -run '^TestOpenAIContract' -count=1` |
| P02 | REQ-693 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1` |
| P02 | REQ-694 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `go test ./internal/gateway/httpapi ./httpclient -run 'TestResponsesSearchProjection' -count=1` |
| P03 | REQ-695 | TEST-534 | `internal/runtime/search_test.go` | `go test ./internal/runtime -run '^TestRecoverySearchEvidenceStaysOnItsGenerationBranch$' -count=1` |
| P04 | REQ-696 | TEST-016 | `internal/traces/parity_test.go` | `go test . ./internal/runtime ./internal/traces -count=1` |
| P04 | REQ-697 | TEST-462 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime ./internal/gateway/httpapi -run Recovery -count=1` |
| P05 | REQ-698 | TEST-011 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` |
| P05 | REQ-698 | TEST-210 | `internal/testkit/test_tier_policy_test.go` | `make test-fast` |

## 11. Execution log

Copy one entry per phase. Use counts and denominators for discrete results. For repeated measurements report sample size, mean ± sample standard deviation and 95% confidence interval. A single observation has no estimated interval.

| Phase | Phase Status (Pending/Done) | Completed Steps | Quantitative Results | Issues/Resolutions | Failed Attempts | Deviations | Lessons Learned | ADR Updates | SHA and evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Done | S01–S04 | v3/v4 blank/mismatched identities reject with zero dispatches and writes. Padded identity replays. | Existing reader owns the comparison. | Blank stored version originally triggered a second dispatch. | | | None | TEST-224 and TEST-536/cache_replay passed. v7 fixture SHA-256 starts with `b85a0da6e9ed`. |
| P01 | Done | S01–S06 | Text, tool, structured alias and terminal-state cases pass on fresh and cached results. Joined SSE deltas and typed Go HTTP output match independent expected values. | The existing CPA permit wrapper forwards the router decision. | A sparse tool call streamed the wrong finish reason. Historical aliases produced no text deltas. | Kept normalized Chat’s byte-exact golden. | | None | TEST-224, TEST-403 and TestCPAAdmissionPreservesNativeRoute. Combined source `215f704`, recorded in [phase deviations](#111-deviations-from-the-approved-plan). |
| P02 | Done | S01–S06 | Four uniform joins accepted. 5/5 candidate responses of 16,776,511 bytes returned 200 versus 0/5 on 780c734. Both revisions rejected 5/5 responses of 16,777,217 bytes. | Validate call occurrences and strip unverified annotations before publication. | Three joins failed under the old normalizer. | | | None | TEST-536 and EVAL-002. Combined source `215f704`, recorded in [phase deviations](#111-deviations-from-the-approved-plan). |
| P03 | Done | S01–S04 | Seven lineage cases cover retry, escalation, rerun and replay. | Bind validated evidence to the attempt entering repair. | The old test expected evidence from a discarded generation. | | | None | TEST-534 and Jina memoization control. Combined source `215f704`, recorded in [phase deviations](#111-deviations-from-the-approved-plan). |
| P04 | Done | S01–S06 | Two public capture suites and the owner tests cover real, absent and synthetic evidence. Verified 15 preparation cases plus stock-router HTTP checks. | A required encoding failure preserves the incurred dispatch and writes no cache entry. | A later repair-input limit was labeled configuration_error. | | | None | TEST-016 and TEST-462, including race checks. Combined source `215f704`, recorded in [phase deviations](#111-deviations-from-the-approved-plan). |
| P05 | Closed with deviation | S01 complete. S02 exact-SHA local/hosted criterion unmet. | 35/35 cases, 105 Go/HTTP/SSE observations at `215f704`. All 24 shared-key hits and three integrity rejections had zero dispatches or writes. Seven fresh writes and one expected v7→v8 cold write. | Both hosted fast jobs timed out at 180 s in runner-contracts while it compiled Go cases concurrently with Go unit, parity and static tasks. Running it after go-unit passed in 37.3 seconds in hosted PR CI with the original 180-second limit. | Initial local run under concurrent race/lint load exceeded worker startup deadlines. The isolated rerun passed all 10 fast tasks. | | | None | [Historical reader and rollback receipt]( https://github.com/prls-co/harden-llm/pull/191#issuecomment-7301403136 ). |

### 11.1 Deviations from the approved plan

| Where | What happened and why |
| --- | --- |
| §5, phase checkpoints | P00 has its own commit, `dbb749b`. P01–P04 were developed with overlapping owner tests and landed together in `215f704`. Admission, publication and recovery all use the same provider result. Integrating the changes let the tests exercise that boundary end to end. One intermediate gateway build failed on a missing `ownedObject` helper during integration. The combined commit passed the owner tests. Separate phase SHAs and a full command-for-command RED/GREEN history for every subtask are unavailable. |
| P01.S02/S04, managed routes and Chat | The CPA permit wrapper replaced the router's opaque prepared value, hiding the native-route decision. The existing wrapper now forwards that decision to the runtime. The matching, translated, Jina and reference controls failed before the fix. Buffered and streamed Chat share the projected identity, terminal reason and annotations. The normalized buffered path retains its byte-exact golden encoding. [CPA regression](../stateful/cpa_admission_test.go) · [Chat projection](../internal/gateway/httpapi/responses.go) |
| P02.S02, aggregate matching | The implementation walks original message parts with `strings.CutPrefix` for each of the four separators. This preserves multipart boundaries without first allocating per-message strings. Each revision ran five samples at each size. The candidate accepted 5/5 below the limit, the baseline accepted 0/5, and both rejected 5/5 above it. These are discrete HTTP outcomes. [Matcher](../internal/runtime/native_search.go) |
| P05.S01 and §9, historical qualification | The three proposed ordinary test selectors cover current behavior. To read exact bytes from another binary, temporary Go overlays supplied `TestP05CrossRevision` and `TestP05Chat` to the gateway test package at the actual writer and reader revisions. They ran the same input through direct Go, buffered HTTP and SSE and counted calls, writes and row digests. The first probe covered 32 cases. The tool-only Chat probe added three. The receipt identifies the input, writer and outcome for each. [35-case receipt]( https://github.com/prls-co/harden-llm/pull/191#issuecomment-7301403136 ) |
| P05.S02, CI and exact source | P05 was planned as evidence-only. After two hosted timeouts, `a49bb79` made `runner-contracts` wait for `go-unit`. The historical matrix used `215f704`, the clean local gates used `a49bb79`, the PR head was `082d846` and its hosted fast job checked out merge ref `10a9185`, and all 30 release tasks ran on merge commit `c43f467`. The required same-SHA local and hosted pair was never recorded. Only this plan changed between the local source and PR head. The [hosted fast checkout log]( https://github.com/prls-co/harden-llm/actions/runs/46581564943/job/142417201739 ) records the merge-ref source. The later release certification stands on its own. The only tree differences between the matrix and release commits were the scheduler dependency and this plan. [Scheduling RCA](../ker/test-feedback/README.md#pr-191-hosted-runner-contracts) · [Certified source](evidence/harden-llm/pr-191/production-release/receipt.json) |

For P02, the recorded subtest times in seconds were `0.28, 0.25, 0.25, 0.29, 0.22` on `780c734` and `0.36, 0.24, 0.25, 0.26, 0.26` on the candidate. The mean ± sample SD was 0.258 ± 0.028 s and 0.274 ± 0.049 s respectively. Approximate 95% t intervals for the means were 0.224–0.292 s and 0.213–0.335 s. Each observation covers both payload sizes. The baseline rejected the smaller request and the candidate served it, so the timings cannot establish a throughput improvement.

Release publication and production rollout were separately authorized after P05. The gateway and worker were the only components with changed runtime inputs. Historical citation incidence remains unknown, as recorded in decision 2B. No plan requirement depends on a client rollout.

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
- The six planned phases specify verification modes and red-before-green pairs. Section 11.1 identifies the actual commit boundaries and limits of the historical receipts. Existing owner suites supply ongoing coverage. Cross-revision receipts use the same fixture inputs.
- The application changes and owner tests are implemented. At `a49bb79`, the clean checkout passed `make test-fast` (10/10), `make test-race`, `make lint` and `git diff HEAD --check`. The only change after the historical application receipt at `215f704` was the test scheduling dependency and its plan entry. Both hosted fast jobs and CodeQL passed. [Push fast checks]( https://github.com/prls-co/harden-llm/actions/runs/46580779180 ) · [PR fast checks]( https://github.com/prls-co/harden-llm/actions/runs/46580785677 ) · [CodeQL]( https://github.com/prls-co/harden-llm/runs/142414678392 )
- PR #191 merged into `main` at `c43f467`. The gateway and worker deployed from that commit as `v0.2.1`. [Release certification and production evidence](../docs/release-certification.md#2026-12-01-runtime-admission-cache-replay-and-repair-citations)
