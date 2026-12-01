# PR 191 decisions on cache replay and citation evidence

**Accepted at `dbb749b`: 1B, 2B and 3B.** Preserve producer-only normalized replay, bind new repair citations to the triggering generation, and qualify the public Go and HTTP contracts in this repository. The owner identified no historical customer case or downstream fixture for this plan. The options below record the trade-offs considered at `711878e`. [Phase closeout](../plans/pr-191-remediation-phase-plan.md#111-deviations-from-the-approved-plan)

SSoT means *single source of truth*, the place that owns a rule or fact. The rubrics compare options within each question. `Conf` is confidence in the evidence for the option. Rank `i` means most investment, widest impact, hardest reversal, strongest architecture fit, greatest reuse, clearest observable outcome or smallest new surface, respectively. `Perf:na` means performance does not distinguish the choices.

### 1.1 Question

Should PR 191 require explicit generation-stage metadata on every cached result, or keep the existing narrow replay rule for normalized results that identify only their producer?

### 1.2 Context & clarification

A *normalized result* is Harden’s typed answer. A *native response* also retains the provider’s endpoint-specific body. Older rows can identify the producing target in `CachedResult.Producer` while omitting `GenerationTarget` and `CompletedBy`. Today `validateCacheProvenance` accepts a matching producer in that case. A regression test covers both a matching and a different producer. Both options reject a native body whose producing stage cannot be established. A separate rule treats a valid cache record in schema version 3 as a miss, allowing fresh inference. The number of deployed producer-only rows is unknown. [Cache admission](../internal/runtime/cache.go#L109-L135) · [Regression cases](../internal/runtime/recovery_plan_test.go#L268-L276) · [Schema-v3 handling](../client_cache.go#L34-L41)

### 1.3 Options

- **Option A — Require explicit stage on every result**
  - **Rubrics**: `Conf:80% | Invest:i | Blast:i | Reversal:i | Fit:ii | Reuse:i | Obs:i | Surface:i | Perf:na`
  - **Approach**: Retire the producer-only rule and update the public replay expectation.
  - **Example**: A normalized row naming the correct model and endpoint but missing its stage returns `ErrCacheIntegrity`. The caller can explicitly request a refresh.
  - **Architecture**: The runtime applies one provenance requirement to every result.
  - **SSoT**: The stored generation target and completion stage establish provenance in `validateCacheProvenance`.
  - **System limits**: One cache lookup. Rejection triggers zero provider calls and zero cache writes.
  - **Trade-offs**: Removes one compatibility branch. Previously usable rows can fail, and a caller-requested refresh can incur inference cost.

- **Option B — Keep matching normalized results readable**
  - **Rubrics**: `Conf:90% | Invest:ii | Blast:ii | Reversal:ii | Fit:i | Reuse:i | Obs:ii | Surface:ii | Perf:na`
  - **Approach**: Retain the existing producer comparison for normalized output. Require sufficient stage evidence whenever a native body is present.
  - **Example**: The matching normalized row replays. A different producer or an ambiguous native body fails integrity.
  - **Architecture**: The existing validator owns both cases. Replay uses the current reader and operation key.
  - **SSoT**: `validateCacheProducer` compares provider, protocol, endpoint and model and requires a populated connection ID.
  - **System limits**: One cache lookup and a fixed set of field comparisons. An accepted hit adds zero provider calls and writes.
  - **Trade-offs**: Preserves a tested caller behavior at the cost of one existing conditional. The historical stage remains unknown.

### 1.4 Recommendation

**1B (90% confidence).** Producer identity is enough to admit a normalized answer under the tested contract. A native body also requires evidence that its stage was eligible to produce it. Those rules fit in the existing validator. The decision for you is whether removing one historical branch is worth rejecting previously readable rows. If it is, choose 1A.

### 2.1 Question

Is there a specific customer report, production run or cache entry whose historical citations need investigation?

### 2.2 Context & clarification

An empty generation attempt can collect source A and then be discarded. A later attempt supplies the answer sent for repair. If the later attempt has no search evidence, the loop can carry A into the repaired result. The planned fix binds evidence when the runtime appends that generation to `branch.history`. A stored `CachedResult` can identify the repair producer but lacks the attempt number that supplied the search evidence. A citation’s text digest can confirm that its offsets refer to the same text. Two attempts can produce identical text, so the digest cannot establish which attempt found the source. No affected customer result has been identified in this review. [Recovery loop](../internal/runtime/recovery_execute.go#L119-L192) · [Stored fields](../internal/runtime/cache.go#L28-L35) · [Citation contract](../docs/adr/ADR-HLLM-036-search-citation-evidence.md)

### 2.3 Options

- **Option A — Include a named historical case in the remediation**
  - **Rubrics**: `Conf:70% | Invest:i | Blast:i | Reversal:i | Fit:i | Reuse:i | Obs:i | Surface:i | Perf:na`
  - **Approach**: Apply the same prospective fix as 2B and investigate the named case. Use retained evidence to decide whether the report needs correction.
  - **Example**: A delivered report cites source A. Compare the published answer with retained evidence for its run. If ancestry cannot be established, record that finding. A refresh produces a new answer.
  - **Architecture**: The stateful owner handles the identified record. Any authorized refresh uses the existing cache policy and inference path.
  - **SSoT**: Retained evidence governs claims about the old report. A newly generated result is evidence about its own execution.
  - **System limits**: One named case. Evidence retention and refresh cost for that case — Unknown - not available in local context.
  - **Trade-offs**: Addresses a concrete customer impact. Investigation takes operator time, and even a fresh answer cannot prove the old citation’s ancestry.

- **Option B — Apply the fix prospectively**
  - **Rubrics**: `Conf:90% | Invest:ii | Blast:ii | Reversal:ii | Fit:i | Reuse:i | Obs:ii | Surface:i | Perf:na`
  - **Approach**: Bind future repaired results to the generation that entered repair. Document the limit on historical attribution and leave existing entries to their configured expiry or explicit refresh.
  - **Example**: If B triggered repair, the new result carries only B’s validated evidence. An older result with missing ancestry stays as recorded.
  - **Architecture**: The runtime already owns the transition into repair. The cache keeps its existing read and write paths.
  - **SSoT**: The generation’s repair-history entry identifies which attempt may supply evidence.
  - **System limits**: Zero retrospective scans, provider calls or writes. A custom store can retain an old entry indefinitely.
  - **Trade-offs**: Fixes the verified cause without speculative changes to stored data. An affected historical report would still need individual attention.

### 2.4 Recommendation

**2B unless you can name an affected result.** If you can, choose **2A** and share its identifier. Confidence is high in preventing recurrence and low in any estimate of historical incidence.

### 3.1 Question

Do you know of a Go consumer that reads citation fields directly from `Result.NativeResponse` and should supply a compatibility fixture?

### 3.2 Context & clarification

`Result.NativeResponse` is the retained provider-shaped body returned to direct Go callers. `Result.Search` carries Harden’s canonical search evidence. The plan removes unverified raw URL annotations before publishing the native body and renders supported HTTP citations from canonical evidence. A consumer reading raw annotations can therefore observe a change even when HTTP output is correct. I found no direct `NativeResponse` references in the non-test Go source examined in the local NER, Clustering and Query Analytics checkouts. Other consumers remain unverified. [Public result field](../types.go#L159-L160) · [Go result projection](../client.go#L325-L331)

### 3.3 Options

- **Option A — Qualify a named downstream dependency**
  - **Rubrics**: `Conf:70% | Invest:i | Blast:i | Reversal:i | Fit:i | Reuse:i | Obs:i | Surface:ii | Perf:na`
  - **Approach**: Identify the consumer, call site and field. Add its smallest synthetic input as a case in the existing owner suite if it exercises a distinct assertion.
  - **Example**: A caller reads a file citation alongside URL annotations. Assert that the file citation survives and that supported web evidence remains available through `Result.Search`.
  - **Architecture**: Exercise the public Go result with a local provider fixture and cache. The same projection serves every consumer.
  - **SSoT**: The consumer establishes which field it reads. Harden’s search contract determines which web evidence it can substantiate.
  - **System limits**: One representative fixture with local effects and zero public provider calls.
  - **Trade-offs**: Tests a real dependency and exposes any migration need. The fixture earns its maintenance cost only if the existing cases miss that behavior.

- **Option B — Use the existing public-contract suites**
  - **Rubrics**: `Conf:80% | Invest:ii | Blast:ii | Reversal:ii | Fit:i | Reuse:i | Obs:ii | Surface:i | Perf:na`
  - **Approach**: Exercise direct Go, buffered HTTP and streaming with the planned historical-writer cases.
  - **Example**: Replay a row with an unsupported raw URL annotation and compare the Go result and HTTP projections with independent expected values.
  - **Architecture**: Extend the existing runtime admission and gateway search projection tests at their current boundaries.
  - **SSoT**: The public result and citation contracts supply the expected behavior. [Admission suite](../internal/runtime/native_admission_test.go#L14) · [Search projection suite](../internal/gateway/httpapi/web_search_projection_test.go#L52)
  - **System limits**: Process-local Go tests and loopback HTTP. A valid replay adds zero provider calls or cache writes.
  - **Trade-offs**: Covers the declared contract with the least additional test surface. An undocumented downstream dependency remains possible.

### 3.4 Recommendation

**3B unless you know a consumer with a distinct dependency.** A repository and field name are enough to choose 3A and verify the call site. Either answer preserves one production implementation.
