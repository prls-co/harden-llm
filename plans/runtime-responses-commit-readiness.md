# Harden LLM runtime and Responses commit-readiness plan

## 1. Title and metadata

- Project: Harden LLM. Document ID: `PLAN-HLLM-RUNTIME-COMMIT-READINESS`. Version: 1.1. Date: 2026-12-03.
- Owners: Go runtime and gateway maintainers own behavior. The feature-branch maintainer owns the commit decision.
- Decision: the runtime fixes and the integration with `dev` are ready for pull-request qualification. Merge commit `68fe3c37c2f42192a16c84af83970e6e0b9c5d7d` combines feature tip `a541884` and `dev` at `a994312`. The pre-integration runtime evidence belongs to `81e4924`. Section 9 verifies the published receipt for the exact integrated feature tip.

Use this plan to reproduce the decision or to identify the first requirement that a later candidate breaks. The original seven-phase implementation record is in `plans/runtime-review-and-responses-closeout-plan.md`. The four-phase follow-up record is in `plans/runtime-responses-review-follow-up.md`. Both include historical failing selections, repairs and passing selections. RoboRev job 103 reviewed the two-file documentation delta at `81e4924` and reported zero findings. Earlier Gemini and RoboRev findings have individual dispositions in the original record, §11.1.

## 2. Design consensus and trade-offs

| Topic | Verdict | Rationale |
| --- | --- | --- |
| Further runtime refactoring | AGAINST | Existing regressions exercise errors, public types, progress, cache costs and transport output. Reopen the owner only for a reproduced contract failure. |
| Stored rows | FOR cross-version replay | A current writer and reader can agree on a format that a released reader rejects. Test each direction with bytes produced by the corresponding writer. |
| Commit decision | DECISION | Qualify one source SHA locally and on the hosted fast job. A new document, a local fix and a deployment each have their own evidence. |

## 3. PRD / stakeholder and system needs

- **Problem and users.** Go callers need stable types and errors. Responses clients need the same answer on fresh calls and replay. Maintainers need to decide whether another implementation commit would contain any work.
- **Value and business goal.** Preserve usable answers and avoid extra inference on failed cache lookups. Give the next maintainer a repeatable decision with a bounded repair path.
- **Success metrics.** Named regressions execute, nine historical reader outcomes match, every reader incurs zero calls and writes, and the ten existing fast tasks plus their shared Go build pass locally and hosted on the candidate.
- **Scope and non-goals.** Feature-branch qualification covers Go, the public HTTP client, gateway projection, retained rows, operator instructions and test execution. The integration target is a pull request to `dev`. Promotion, database migration, browser testing and live inference are separate operations.
- **Dependencies and assumptions.** Full Git history, the published qualification note, loopback networking, pinned toolchains and populated development dependencies. The principal risks are qualifying the wrong SHA and accepting a test selection that ran no matching case.

## 4. SRS / canonical requirements

| Requirement | Type | Acceptance |
| --- | --- | --- |
| REQ-001 | int | A wrapped parse failure retains its cause and one dispatched attempt. Missing-store requests preserve correlation IDs, progress and cancellation precedence with zero dispatches. Fresh assistant pointers and values preserve type. Persisted replay returns the documented value type. |
| REQ-002 | func | JSON, SSE and the typed HTTP client deliver the accepted native answer. Preserve literal aggregate text, structured numeric precision, valid reasoning metadata and opaque variants. Reject unfinished source items and malformed metadata before writing a row. |
| REQ-003 | reliability | A deadline exposed during repair encoding terminates after one dispatch with zero writes. Recovery stage names and v3 trace field spellings match existing consumers. |
| REQ-004 | data | The historical reads match §8, preserve the writer’s bytes and perform zero additional provider calls or writes. |
| REQ-005 | int | Operator guidance distinguishes worker, gateway and optional web release identities, promotion order and rollback order. Historical matrix, local test, PR head, CI checkout and release identify their actual revisions. |
| REQ-006 | nfr | All selected cases run. Four focused packages, two race packages, formatting, vet and both eleven-task fast gates pass. A focused fast Go test lane selects exactly the shared build and that suite. The branch tip, local receipt and hosted fast job identify the same SHA. |

Fresh invalid native output returns HTTP 502 with bounded `NATIVE_OUTPUT_INVALID` evidence. Incompatible replay returns Go `ErrCacheIntegrity` and HTTP 502 `upstream_error`. Preserve incurred costs and the identifiers needed to attribute them.

```mermaid
flowchart LR
  Go[Go caller] --> Core[Public client and runtime]
  HTTP[Responses client] --> Gateway[Go gateway]
  Gateway --> Core
  Core --> Adapter[Provider adapter]
  Core <--> Row[Cache codec and store]
  Core --> Trace[V3 trace artifact]
  Gateway --> Wire[JSON or SSE]
```

```text
Person: client author -> Go client or POST /v1/responses
Container: gateway -> public Go library -> injected provider and cache
Component: runtime validates original output -> gateway projects accepted output
Person: maintainer -> Git candidate -> local runner and hosted fast job -> decision
```

## 5. Iterative implementation and test plan

Read `AGENTS.md` and `docs/liveview-go-testing-guidelines.md` first. Load the Bash helpers in §9 before invoking them. Solve one subtask at a time. Record each result and SHA before advancing. The existing fixes have passing coverage.

If a behavior assertion fails, preserve the first failure, test ID, command and fixture. The executable failing assertion is RED. If current coverage misses the symptom, add it to the specified owner test with its `// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-###` comment using the actual catalog number. Run its exact §7.3 command and require the new case to fail at the predicted assertion. Then change the smallest owning implementation and run the **identical command and test ID** for GREEN. Record both logs. Refactor only observed duplication, then repeat that selection and downstream phases for the new SHA. A changed oracle or metric threshold requires an ADR and explicit review.

Controls: `branch_limits: 1` candidate, `reflection_passes: 2` (fixture, then owner), `early_stop%: 100` of required assertions. At each phase boundary record `git rev-parse HEAD`. Proceed after all links and evidence for that phase pass. Suspend on a missing Git object, wrong SHA, empty selection, setup failure or unstable result. Resume after identifying the cause and restoring the prerequisite. Stop for a change to the public contract or a proposed release. This plan is standards-informed. Its scope is feature-branch engineering qualification.

| Risk | Observable trigger | Mitigation and resumption |
| --- | --- | --- |
| Wrong failure | A fixture fails to start or a named case is absent | Repair the fixture or selector, then reproduce the intended assertion. |
| Native answer lost | Fresh and replayed responses diverge | Inspect original items in `internal/runtime/native_admission.go`, then `materializeNativeText` in `internal/gateway/httpapi/responses.go`. For a typed-client-only failure, inspect `httpclient/responses.go`. |
| Extra provider work | A deadline case dispatches twice or a retained read writes | Inspect `finalizeAttempt` in `internal/runtime/attempt.go` for the deadline, or `internal/runtime/cache.go` for replay. Resume with the same cost assertion. |
| Misattributed CI | The run has another SHA or the fast job was skipped | Locate the exact candidate run. Preserve the historical receipt and report the new candidate as pending until its own gates pass. |

Phase estimates use confidence and long-term robustness percentages, internal/external interaction counts, complexity/feature-creep/technical-debt percentages, YAGNI on a five-point scale, MoSCoW priority, scope and architecture-change count.

### Phase P00: Public execution and Responses delivery reproduce the reviewed behavior

Goal and lifecycle evidence: establish REQ-001–REQ-003 at the candidate SHA using public entry points, synthetic providers and stored trace output. Owners are `internal/runtime/`, `internal/providers/`, `internal/traces/`, `internal/gateway/httpapi/` and `httpclient/`. An empty subtest selection is the main risk. Estimates: 98/96%, 5/2 interactions, 35/2/1%, YAGNI 5, Must, local, 0 architectural changes. Several caller surfaces share one runtime.

- P00.S01 Exercise public execution and native delivery
  - Action: Run the public error, type and progress cases, ordinary aggregate delivery, native search and the typed decoder.
  - Why now: These tests distinguish a runtime failure from a projection or client-decoding failure.
  - Files/surfaces: `stateless_contract_test.go`, `internal/gateway/httpapi/native_response_test.go`, `internal/gateway/httpapi/web_search_projection_test.go`, `httpclient/responses_test.go`.
  - Requirement link: REQ-001, REQ-002.
  - Verification link: TEST-421, TEST-403, TEST-536, TEST-422.
  - Verification mode: VERIFY.
  - Command/procedure: `public_contract && ordinary_contract && search_contract && go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v`.
  - Expected result: Each named parent and its cases execute. Accepted answers retain spelling and rejected fresh inputs produce zero writes.
  - Evidence produced: Named Go case output and exit status.
  - Stop/escalate condition: Missing case, panic, changed type, wrong wire bytes or extra provider activity.
  - Unlocks: P00.S02.

- P00.S02 Measure retry cost and trace compatibility
  - Action: Exercise the encoding-time deadline, recovery-stage witnesses, millisecond codec and populated trace artifact.
  - Why now: Successful HTTP delivery alone cannot expose an extra dispatch or a changed trace key.
  - Files/surfaces: `internal/runtime/repair_test.go`, `internal/runtime/recovery_decisions_test.go`, `internal/runtime/diagnostics_test.go`, `internal/traces/parity_test.go`.
  - Requirement link: REQ-003.
  - Verification link: TEST-462, TEST-284, TEST-016, EVAL-001.
  - Verification mode: MEASURE.
  - Command/procedure: `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v && go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v && go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v && go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v`.
  - Expected result: One charged dispatch, zero writes, the six established stage names, exact v3 keys and correct duration units.
  - Evidence produced: Named accounting, stage and artifact results.
  - Stop/escalate condition: A second dispatch, a missing stage witness or a changed stored key.
  - Unlocks: P00 exit. No refactor needed because existing tests observe each owning boundary.

### Phase P01: Stored rows and operator instructions survive handoff

Goal and lifecycle evidence: prove REQ-004–REQ-005 using actual archived readers, the candidate codec and the scoped controller fixtures. Record writer and reader identities with the candidate SHA. Risks are mixing writer digests and attributing older CI to another commit. Estimates: 97/95%, 3/2 interactions, 40/1/1%, YAGNI 5, Must, cross-revision, 0 architectural changes. The matrix crosses three source revisions.

- P01.S01 Measure forward and rollback reads
  - Action: Read three synthetic rows in each writer/reader pairing. Compare each file hash to its own writer and inspect cost counters.
  - Why now: Same-version tests cannot establish compatibility with the released reader.
  - Files/surfaces: `client_cache_test.go`, `internal/runtime/cache.go`, the Go overlay embedded in `plans/runtime-review-and-responses-closeout-plan.md`.
  - Requirement link: REQ-004.
  - Verification link: TEST-011, EVAL-002.
  - Verification mode: MEASURE.
  - Command/procedure: `go test . -run '^TestCacheReplay$' -count=1 && history_probe all`.
  - Expected result: Six writer files and nine matching cells in §8. All readers preserve stored bytes with zero calls and writes.
  - Evidence produced: Writer and reader log lines with mode, status, counters and SHA-256.
  - Stop/escalate condition: Missing row, mismatched digest from the same file, unexpected success or additional work.
  - Unlocks: P01.S02.

- P01.S02 Verify controller behavior and release attribution
  - Action: Exercise the scoped controller and compare historical receipt identities. Walk the operator sequence in §8 against both runbooks.
  - Why now: Runtime compatibility and operational rollback have different owners.
  - Files/surfaces: `scripts/test/production_config_test.mjs`, `docs/self-hosting.md`, `plans/gateway-image-build-deployment-spec.md`, `docs/cpa-batch-jobs.md`.
  - Requirement link: REQ-005.
  - Verification link: TEST-260, CHECK-001.
  - Verification mode: VERIFY.
  - Command/procedure: `operator_contract`, then §7.4.
  - Expected result: 42 controller cases pass, Git matches the release receipt and both directions have an executable sequence.
  - Evidence produced: Controller TAP counts, provenance assertions and operator walkthrough.
  - Stop/escalate condition: A missing readiness step, ambiguous image identity or assertion failure.
  - Unlocks: P01 exit. No refactor needed because the fixture and runbooks already expose the required controls.

### Phase P02: The tested commit has a defensible staging decision

Goal and lifecycle evidence: prove REQ-006 with the manifest, local runner report, CI job and Git note. Use the same clean candidate for the focused, race and fast gates. Risk: a green workflow with the fast job skipped. Estimates: 99/96%, 2/2 interactions, 20/1/1%, YAGNI 5, Must, local and hosted, 0 architectural changes. All evidence refers to one Git object.

- P02.S01 Qualify the candidate locally
  - Action: Validate task registration, shell failure propagation and the clean-checkout gate.
  - Why now: A swallowed subcommand failure would invalidate the aggregate result.
  - Files/surfaces: `scripts/verify-test-tiers.mjs`, `test/test-tiers.json`, `Makefile` and the §9 helpers.
  - Requirement link: REQ-006.
  - Verification link: TEST-279, EVAL-003.
  - Verification mode: MEASURE.
  - Command/procedure: `node scripts/verify-test-tiers.mjs && check_gate_status && final_gate`.
  - Expected result: Injected codes 71/72 propagate. Four focused packages, two race packages, format, vet, whitespace and eleven fast tasks pass.
  - Evidence produced: Exit status, complete local log and runner JSON.
  - Stop/escalate condition: Timeout, cleanup error, missing task or unexpected worktree change.
  - Unlocks: P02.S02.

- P02.S02 Match the hosted result and decide what to stage
  - Action: Execute the identity block in §9. Inspect the reported branch, exact fast job, review scope and path inventory.
  - Why now: Only a completed local gate can be attributed to the hosted source.
  - Files/surfaces: `.github/workflows/test-hierarchy.yml`, the feature branch and `refs/notes/hllm-runtime-closeout`.
  - Requirement link: REQ-006.
  - Verification link: TEST-279, EVAL-004.
  - Verification mode: VERIFY.
  - Command/procedure: Execute the §9 `EVAL-004` Bash block verbatim.
  - Expected result: The published candidate matches, the fast job succeeded and every review finding has a disposition. An empty implementation diff means there is nothing to stage for the fix.
  - Evidence produced: SHA, review verdict, fast-job URL and Git status. Identify any newly authored planning document separately.
  - Stop/escalate condition: Unowned edits, another head, missing note or skipped fast job. Attribute a later candidate using its own evidence.
  - Unlocks: P02 exit. No refactor needed because the result is a commit decision.

## 6. Evaluations

```yaml
- {id: EVAL-001, purpose: adversarial, metrics: [dispatches, writes, stage_names, trace_keys], thresholds: [1, 0, 6, "exact keys in section 8"], seeds: [fixed], runtime_budget: 60s}
- {id: EVAL-002, purpose: holdout, metrics: [writer_files, matching_reader_cells, reader_calls, reader_writes], thresholds: [6, 9, 0, 0], seeds: [fixed], runtime_budget: 10m}
- {id: EVAL-003, purpose: dev, metrics: [injected_statuses, focused_packages, race_packages, local_fast_passes], thresholds: ["71/72", 4, 2, 11], seeds: [104729], runtime_budget: 20m}
- {id: EVAL-004, purpose: holdout, metrics: [distinct_candidate_SHAs, hosted_fast_passes, review_findings], thresholds: [1, 11, 0], seeds: [104729], runtime_budget: 2m}
```

## 7. Tests

### 7.1 Test inventory

Go uses `testing` and `httptest` in root, `internal/**/*_test.go` and `httpclient/*_test.go`. Node uses `scripts/test/*_test.mjs` and static manifest validation. The fast runner includes ExUnit/LiveViewTest under `frontend/` and plain Node client tests. Existing entry points include `make test-unit`, `make test-api`, `make test-parity` and `make test-fast`. The canonical catalog is `plans/from_utility-llm/harden-llm-self-hosted-test-spec.md`.

### 7.2 Test suites overview

| Suite | Purpose and runner | Command | Warm budget | When |
| --- | --- | --- | --- | --- |
| Unit | Public Go behavior and recovery | `public_contract` | 2 min | Pre-commit |
| Integration | Handler, adapter, loopback provider | `ordinary_contract && search_contract` | 4 min | Pre-commit |
| Data compatibility | Archived Go writers and readers | `history_probe all` | 10 min | Candidate |
| Static | Manifest and controller provenance | `node scripts/verify-test-tiers.mjs && operator_contract` | 1 min | Pre-commit |
| Fast | Go, ExUnit and Node | `make test-fast` | 20 min | Local candidate and CI |

### 7.3 Test definitions

Each command runs from the repo root with §9 loaded. Go uses `-count=1`, fixed fixtures and private stores. HTTP fixtures bind to loopback. Times are warm estimates. Treat missing named cases as failures.

| ID and name | Type | Verifies | Test path | Command | Fixture and pass criteria | Time |
| --- | --- | --- | --- | --- | --- | --- |
| TEST-421 Public behavior | unit | REQ-001 | `stateless_contract_test.go` | `public_contract` | Slice-wrapped error, four preflight cases, pointer/value outputs. Exact causes, IDs, progress, types and counts match. | 30 s |
| TEST-403 Aggregate delivery | integration | REQ-002 | `internal/gateway/httpapi/native_response_test.go` | `ordinary_contract` | Reasoning-only aggregate and malformed controls. Go, JSON and SSE agree on delivery or rejection. | 30 s |
| TEST-536 Search projection | integration | REQ-002 | `internal/gateway/httpapi/web_search_projection_test.go` | `search_contract` | Parsed-only answer, large integer, unfinished preliminary item. Preserve bytes and precision, reject before pruning. | 45 s |
| TEST-422 Typed client | integration | REQ-002 | `httpclient/responses_test.go` | `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v` | Sparse and opaque items preserve intended answer and clear reused decoder fields. | 15 s |
| TEST-462 Deadline | unit | REQ-003 | `internal/runtime/repair_test.go` | `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v` | Scripted attempt costs 0.25 for ten tokens. The deadline exposed during encoding terminates recovery. | 15 s |
| TEST-462 Stage names | unit | REQ-003 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v` | Scripted early successes yield the expected prefix of the six literal names. | 15 s |
| TEST-284 Duration codec | unit | REQ-003 | `internal/runtime/diagnostics_test.go` | `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v` | Nil, zero and positive timeouts round-trip in milliseconds. | 15 s |
| TEST-016 Trace payload | unit | REQ-003 | `internal/traces/parity_test.go` | `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v` | One populated v3 artifact matches all three nested keys and their values. | 15 s |
| TEST-011 Cache replay | integration | REQ-004 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` | Isolated store replays producer identity and output. Cross-version acceptance also requires EVAL-002. | 15 s |
| TEST-260 Controller | unit | REQ-005 | `scripts/test/production_config_test.mjs` | `operator_contract` | Synthetic descriptor, 42 passing controller cases and historical identity assertions. | 30 s |
| TEST-279 Task registration | static | REQ-006 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` | Real manifest and selections validate. Source and execution additionally require EVAL-003 and EVAL-004. | 30 s |

### 7.4 Operator walkthrough

CHECK-001. Read §2 of `docs/self-hosting.md`, §§5–6 of `plans/gateway-image-build-deployment-spec.md` and §2.1 of `docs/cpa-batch-jobs.md`. Trace promotion, batch rollback and base rollback with distinct synthetic image IDs. Record the order, identity checks and controller exit actions. Pass when each sequence gives the §8 result. No infrastructure command is executed.

## 8. Data contract

| Writer → reader | Aggregate | Valid search | Conflicting action fixture |
| --- | ---: | ---: | ---: |
| Historical `780c734` → released `c43f467` | 502 | 200 | 502 |
| Historical → candidate | 200 | 200 | 502 |
| Candidate → released | 502 | 200 | 200 |

- Keep cache schema 4 and `operation-v2`. The candidate writer stores the correct native action in the last fixture. Compare each reader digest with that file’s writer digest. Writer timestamps can vary by run.
- V3 trace branch-cache keys are exactly `Branch`, `GenerationTarget` and `Cache`. Recovery stages in execution order are `original.generate`, `original.repair.initial`, `original.repair.escalation`, `rerun.generate`, `rerun.repair.initial`, `rerun.repair.escalation`.
- Batch promotion and batch rollback gate the worker before the gateway. Require `v2_ready`, matching pool and generation, fresh pollers and the checked worker identity. Base-descriptor rollback starts at the gateway. A selected web stage uses its own image and release identity. Controller exit 0 means equivalent, 2 requires reviewing differences and 1 requires diagnosis.
- Historical evidence has five identities: matrix `215f704`, local qualification `a49bb79`, PR head `082d846`, CI merge checkout `10a9185`, release `c43f467`. The historical same-source criterion was unmet. The new branch has its own receipt.
- Use synthetic data. Retain redacted counts, source identities and digests. Keep credentials, sessions and production rows out of artifacts.

## 9. Reproducibility

Use Linux, Bash, Git, Python 3, jq, Go 1.26.11, Node 22.22.1, Elixir 1.20.2 and OTP 28.4.3. Ordinary CPU hardware and loopback suffice. Use the configured GitHub CLI for the hosted read. The identity block fetches the published note into a local notes ref. Prepare Go and Phoenix dependencies using `.github/workflows/test-hierarchy.yml` before starting the offline gate.

Run the gates in a clean checkout of the feature tip. If the working copy has local edits, preserve them and use an isolated checkout:

```bash
audit_parent=$(mktemp -d)
git fetch origin fix/runtime-responses-closeout
git worktree add --detach "$audit_parent/source" origin/fix/runtime-responses-closeout
cd "$audit_parent/source"
go mod download
(cd frontend && PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH mix deps.get)
```

Use the host’s configured private dependency access. Branch identity comes from the remote ref, including in a detached checkout.

```bash
set -euo pipefail
export PATH=/home/kirill/.local/elixir-1.20.2/bin:/home/kirill/.local/otp-28.4.3/bin:$PATH
export ERL_FLAGS='+S 4:4'
source <(awk '/^<!-- closeout-commands -->$/ {getline; active=1; next} active && /^\x60\x60\x60$/ {exit} active {print}' plans/runtime-review-and-responses-closeout-plan.md)
declare -F public_contract ordinary_contract search_contract history_probe operator_contract check_gate_status final_gate
```

EVAL-004 verifies the current feature tip. After both gates pass, the publisher attaches their receipt to the exact tested commit. Until this note exists and the checks below pass, qualification is pending. A documentation-only push can skip CI. If there is no exact-source run, dispatch the fast workflow as specified in §9 of `plans/runtime-responses-review-follow-up.md`. Pull-request CI may check out a synthetic merge commit and has a separate check result. The historical receipt can be read with `git notes --ref=hllm-runtime-closeout show 81e4924`.

```bash
(
set -euo pipefail
candidate=$(git rev-parse HEAD)
branch=fix/runtime-responses-closeout
git merge-base --is-ancestor 68fe3c37c2f42192a16c84af83970e6e0b9c5d7d "$candidate"
test "$(git ls-remote --exit-code origin "refs/heads/$branch" | cut -f1)" = "$candidate"
if [[ -n ${HLLM_RECEIPT_FILE:-} ]]; then
  receipt=$(cat -- "$HLLM_RECEIPT_FILE")
else
  git fetch --quiet origin refs/notes/hllm-runtime-closeout:refs/notes/hllm-runtime-closeout
  receipt=$(git notes --ref=hllm-runtime-closeout show "$candidate")
fi
jq -e --arg sha "$candidate" '
  .localHead == $sha and .remoteHead == $sha and .hostedHead == $sha
  and (.hostedAttempt | type == "number" and . >= 1)
  and .focusedPackages == 4 and .racePackages == 2
  and .roborev.head == $sha and .roborev.verdict == "pass" and .roborev.findings == 0
  and .controllerTests == 42 and .worktree == "clean"
  and .format == "pass" and .lint == "pass" and .diffCheck == "pass"
  and ([.localAndHostedReports[].source] | sort == ["github-actions","local"])
  and all(.localAndHostedReports[]; .accepted and .seed == 104729
    and (.tasks | has("go-build") and length == 11))
  and (.localAndHostedReports | map(.manifestSha256) | unique | length == 1)' <<< "$receipt"
attempt=$(jq -er '.hostedAttempt' <<< "$receipt")
repo_url=$(gh repo view --json url --jq .url)
run_id=$(jq -er --arg prefix "$repo_url/actions/runs/" --argjson attempt "$attempt" '
  .hostedRun | select(startswith($prefix)) | ltrimstr($prefix)
  | capture("^(?<id>[1-9][0-9]*)(/attempts/(?<n>[1-9][0-9]*))?$")
  | select(.n == null or (.n | tonumber) == $attempt) | .id' <<< "$receipt")
attempt_api="repos/{owner}/{repo}/actions/runs/$run_id/attempts/$attempt"
gh api "$attempt_api" | jq -e --arg sha "$candidate" --arg branch "$branch" --argjson n "$attempt" '
  .head_sha == $sha and .head_branch == $branch and .run_attempt == $n
  and .path == ".github/workflows/test-hierarchy.yml"
  and (.event == "push" or .event == "workflow_dispatch") and .conclusion == "success"'
fast_job=$(jq -er '.fastJob' <<< "$receipt")
gh api "$attempt_api/jobs" | jq -e --arg job "$fast_job" '
  any(.jobs[]; .html_url == $job and .name == "fast T0-T2" and .conclusion == "success")'
local_entry=$(jq -ce '.localAndHostedReports[] | select(.source == "local")' <<< "$receipt")
hosted_entry=$(jq -ce '.localAndHostedReports[] | select(.source == "github-actions")' <<< "$receipt")
local_report=${HLLM_LOCAL_REPORT:-$(jq -er '.path' <<< "$local_entry")}
evidence_dir=$(mktemp -d)
trap 'rm -rf "$evidence_dir"' EXIT
gh run download "$run_id" --dir "$evidence_dir" --name "harden-llm-runner-reports-${run_id}-${attempt}-fast"
hosted_report="$evidence_dir/$(basename "$(jq -er '.path' <<< "$hosted_entry")")"
manifest_digest=$(sha256sum test/test-tiers.json | cut -d' ' -f1)
local_digest=$(sha256sum "$local_report" | cut -d' ' -f1)
hosted_digest=$(sha256sum "$hosted_report" | cut -d' ' -f1)
test "$local_digest" != "$hosted_digest"
test "$local_digest" = "$(jq -er '.sha256' <<< "$local_entry")"
test "$hosted_digest" = "$(jq -er '.sha256' <<< "$hosted_entry")"
expected_tasks=$(node --input-type=module -e '
  import {readFileSync} from "node:fs";
  import {selectTasks} from "./scripts/run-test-tier.mjs";
  const manifest = JSON.parse(readFileSync("test/test-tiers.json", "utf8"));
  console.log(JSON.stringify(selectTasks(manifest, "fast").map(task => task.id).sort()));')
for entry in "$local_entry" "$hosted_entry"; do
  report="$local_report"
  if [[ $(jq -r .source <<< "$entry") == github-actions ]]; then report="$hosted_report"; fi
  jq -e --arg sha "$candidate" --arg digest "$manifest_digest" --argjson tasks "$expected_tasks" --argjson entry "$entry" '
    .accepted and .sourceSHA == $sha and .sourceClean == true and .selector == "fast" and .seed == 104729
    and .manifestSHA256 == $digest and (.cleanupErrors | length == 0)
    and .firstFailure == null and .preflightFailure == null
    and ([.results[].taskId] | sort == $tasks)
    and ($entry.accepted == .accepted and $entry.seed == .seed and $entry.manifestSha256 == .manifestSHA256)
    and ($entry.tasks == (.results | map({key: .taskId, value: .wallTimeMs}) | from_entries))
    and all(.results[]; .status == 0 and (.timedOut | not) and .cleanupError == null)' "$report"
done
git diff HEAD --name-status
git status --short --branch
)
```

Each raw report records the Git revision at the test root. Qualification requires a clean root at startup and the same clean revision when execution ends. Dirty checkouts, unversioned trees and nested archives retain diagnostic reports. The local report path is relative to the reference checkout. For a fresh checkout, copy the recorded report and set `HLLM_LOCAL_REPORT` to its path. GitHub retains the hosted artifact for 14 days. After expiry the note preserves the digests and result summary. A missing raw report leaves independent byte verification unavailable.

## 10. Requirements Traceability Matrix

| Phase | REQ-### | TEST-### | Test Path | Command |
| --- | --- | --- | --- | --- |
| P00 | REQ-001 | TEST-421 | `stateless_contract_test.go` | `public_contract` |
| P00 | REQ-002 | TEST-403 | `internal/gateway/httpapi/native_response_test.go` | `ordinary_contract` |
| P00 | REQ-002 | TEST-536 | `internal/gateway/httpapi/web_search_projection_test.go` | `search_contract` |
| P00 | REQ-002 | TEST-422 | `httpclient/responses_test.go` | `go test ./httpclient -run '^TestResponsesClientContract$' -count=1 -v` |
| P00 | REQ-003 | TEST-462 | `internal/runtime/repair_test.go` | `go test ./internal/runtime -run '^TestRepairEncodingFollowsTheAttemptOutcome$' -count=1 -v` |
| P00 | REQ-003 | TEST-462 | `internal/runtime/recovery_decisions_test.go` | `go test ./internal/runtime -run '^TestRecoveryDecisionWitnesses$' -count=1 -v` |
| P00 | REQ-003 | TEST-284 | `internal/runtime/diagnostics_test.go` | `go test ./internal/runtime -run '^TestDiagnosticsMillisecondRoundTrip$' -count=1 -v` |
| P00 | REQ-003 | TEST-016 | `internal/traces/parity_test.go` | `go test ./internal/traces -run '^TestParityTraceProjectionAndObservations$' -count=1 -v` |
| P01 | REQ-004 | TEST-011 | `client_cache_test.go` | `go test . -run '^TestCacheReplay$' -count=1` |
| P01 | REQ-005 | TEST-260 | `scripts/test/production_config_test.mjs` | `operator_contract` |
| P02 | REQ-006 | TEST-279 | `scripts/verify-test-tiers.mjs` | `node scripts/verify-test-tiers.mjs` |

## 11. Execution log template

Use one row per phase and candidate. For a single observation record the count and `n=1`. SD and 95% CI require repeated independent observations. The tracked rows below remain `Pending` so publishing the exact-SHA receipt in `refs/notes/hllm-runtime-closeout` (verified by §9 `EVAL-004`) does not modify `HEAD`.

| Phase | Phase status (Pending/Done) | Completed steps | Counts, mean ± SD, 95% CI | Issues/resolutions | Failed attempts | Deviations | Lessons learned | ADR updates | SHA/evidence |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| P00 | Pending | | | | | | | | |
| P01 | Pending | | | | | | | | |
| P02 | Pending | | | | | | | | |

The pre-integration procedure passed on 2026-12-03 at `81e4924`. Its ten-task result predates the integration requirements in P02. The fresh local gate passed four focused Go packages, both race packages, format, vet and 10/10 fast tasks. The fast task span was 259.982 s (n=1). All 42 controller cases passed. All nine reader cells matched their writer digests with zero calls and writes. The three focused Node selections passed 7/7, 5/5 and 1/1. The historical replay reproduced the CLI assertion, both frontend ordering failures and the 30-versus-65 ms benchmark discrepancy.

Local evidence is in `tmp/test-feedback/runtime-closeout/recheck-Z1JKqLC0/current.log` and `tmp/test-feedback/runner-1796315256020-403170-8f204ed24bae7e82.json`. The existing hosted report passed 10/10 at the same SHA. Both archived report digests matched the published note. This was the pre-integration feature branch. Hosted fast job <https://github.com/prls-co/harden-llm/actions/runs/46967339605/job/143771990790>.

The shared build adds one task to the ten measured above. All five fast Go test lanes depend on `go-build`. When the whole fast suite runs, parity, API and observability also wait for `go-unit`, and runner contracts wait for both selected frontend builds. A focused fast Go test lane selects exactly `go-build` and itself. The Go policy failed for all three unresolved lanes, and the scheduler test reproduced the missing ordering with the build-only resolution. Both focused gates passed after combining the rules. The historical regression replay uses the scheduler fixture that predates the shared build.

At the integration checkpoint, four focused packages, both race packages, all 42 controller cases and all nine historical reads passed locally. The first fast run passed 10 of 11 tasks. The runner contract task reported 70 of 72 cases passing. The bounded report omitted the two failure names. A diagnostic execution with complete TAP output passed 72 of 72 in 190.482 s, outside the fast task's 180 s budget. It is diagnostic evidence only. For the integrated candidate, use §9 to determine P02 status. A missing receipt or a failed check leaves P02 pending. The failed and diagnostic logs are retained in `tmp/test-feedback/runtime-closeout/dev-integration-BjubEjHh/` on the reference host.

RoboRev job 109 identified an incorrect traceability marker in the incoming quota-clock fixture. Job 110 identified two stale ten-task expectations in the executable follow-up plan. Commit `8675eee` corrected both findings. The rejection and unconfirmed quota cases passed with the original clock and assertions, and job 111 passed the correction.

PR #193 review found that OpenAPI item, reasoning-summary and top-level envelope field checks in `native_admission.go` ran only when `output.Empty` was true, allowing malformed metadata or wrong-typed envelope/item IDs to pass admission and enter the cache when accompanied by an answer-bearing item. Shared `Responses` envelope and item validation now runs across all items and top-level fields on both fresh normalization and cache replay, and `TestRepairEncodingFollowsTheAttemptOutcome` allocates mutable `ProviderError` fixtures per subtest. RoboRev job 118 on `dcc89d3` additionally caught nullable `output_text` and item `status` acceptance, typeless preliminary items with `content: null` in native search, and reserved `harden` rejection/stripping on retained native envelopes; all four were covered with regression tests and resolved. Final PR head `a8f52d2` passed local and hosted `fast T0-T2` (`47276874800`), published `refs/notes/hllm-runtime-closeout`, merged to `dev`/`main`, and shipped in `v0.2.2` (`713e8ea`, [production receipt](evidence/harden-llm/pr-193/production-release/receipt.json)) alongside bounded OTLP telemetry shutdown (`TEST-031`).

## 12. Appendix: ADR index

- `ADR-HLLM-015` governs test tiers and feedback budgets.
- `ADR-HLLM-022` governs recovery integrity and cache failure accounting.
- `ADR-HLLM-032` governs ordinary OpenAI inference.
- `ADR-HLLM-033` places execution and injected effects in the stateless core.
- `ADR-HLLM-036` governs native search and citation evidence.

## 13. Consistency check

Six requirements map to eleven selections across ten catalog test IDs. Three phases contain six ordered qualification steps and four evaluations. CHECK-001 supplements the controller test. Every behavior repair requires a reproduced RED followed by the same named command for GREEN. The qualified branch needs no further implementation commit.
