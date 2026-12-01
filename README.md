# Harden LLM

Harden LLM provides a stateless Go hardening core, a reusable stateful wrapper,
an OpenAI-compatible gateway, and a Phoenix reference application. The core
owns retries, JSON repair, recovery, validation and accounting through injected
effects. The wrapper owns API-key-scoped profiles, cache, drafts, history and
artifacts. Ordinary `/v1` requests never enter product history.

The reference UI restores the picker/editor, input, response, statistics,
history and trace workflows from PR #95. Its reusable `HardenLlmUI` package
uses REST; shared PRLS Portal handles human access. Logins using the same host
API key share profiles/history and keep separate workspace drafts.

The incoming API bearer is `HARDEN_LLM_TOKEN`, stored in the ignored root
`.env`. `CPA_API_KEY` is used only by the gateway for its configured upstream.
The checked-in connection example is [`config/upstreams.example.json`](config/upstreams.example.json).
See [the API contract](api/openapi.yaml), [architecture](docs/architecture.md),
[request status lookup](docs/request-status.md), and [self-hosting guide](docs/self-hosting.md).

Search evidence includes supported URL sources and text-bound citations. When
optional evidence cannot be represented, `search.incomplete` and finite
`search.warnings` reasons retain the valid answer; consumers decide whether that
evidence is sufficient. See [the citation contract](docs/adr/ADR-HLLM-036-search-citation-evidence.md).

For repaired answers, `Result.Search` carries the validated evidence from the
generation that supplied the repair input. Direct Go callers should use this
field for web citations. Older cached repairs can lack the attempt information
needed to verify their citations. An explicit refresh produces a new answer
with its own evidence. A cache integrity error never triggers inference.

## Repository map

- Root Go package: stateless hardening client with one execution engine.
- `stateful/`: provider effects, scoped PostgreSQL state and Garage artifacts.
- `httpclient/`: HTTP-only Go client for ordinary Responses and the deployed profile/run reference API; no in-process provider effects or inference replay.
- `cmd/harden-llm-gateway/`: `/v1` inference and `/api/v1` reference HTTP gateway.
- `internal/`: provider transports, recovery, cache, API codecs, telemetry, and tests.
- `api/openapi.yaml`: authoritative gateway contract and Go/Phoenix boundary.
- `frontend/`: Phoenix host; `frontend/packages/harden_llm_ui/` is the reusable UI/client package.
- `deploy/` and `docker-compose.yml`: deployment and isolated test topologies.
- `plans/from_utility-llm/`: canonical Go, API, frontend, and test specifications.
- `docs/`: operating instructions, ownership, and retained release evidence.

## Development and tests

Use `make test-fast` as the repeated edit-test loop. It runs offline, credential-
free Go, static/parity, Phoenix/LiveViewTest, and plain Node checks. It does not
start Docker, Chromium, or an LLM provider.

```bash
make test-fast
make verify                 # Go verification; Docker required for integration slices
make test-release           # browser-free release certification; Docker required
```

Frontend deterministic tests use the Elixir and OTP versions pinned in
`frontend/mix.exs`. Browser and browser-containing Compose tests are explicit
opt-ins and require a direct browser-testing request. Live provider calls are
separate opt-in evidence.

See [`docs/liveview-go-testing-guidelines.md`](docs/liveview-go-testing-guidelines.md)
for test-tier selection and [`test/test-tiers.json`](test/test-tiers.json) for
the repository task graph.

The internal `reference-gateway` fixture runs the actual gateway/stateful code
against an explicitly owned SQL schema and a synthetic native upstream. Its
`scenario.v1` output step on `/v1/responses` may specify integer `delayMs` from
1 through 60000. Omission keeps existing output unchanged; null/zero/fractions,
other step kinds or paths are rejected. For delayed output the shared native
writer supplies the MIME headers, flushed before the step waits for its timer
or request cancellation without fabricating model content or consuming another
step. This models a quiet accepted model response, not a response-header timeout;
production timeouts, recovery policy and public Run/OpenAI interfaces are not
changed. The fixture remains internal test code, not a hosted service or
deployment input.

## Self-hosted setup

Copy `.env.example` to `.env`, preserve it as a private mode-0600 file, and set
the incoming token, CPA key, absolute path to a connection JSON file, database
URL, credential-encryption key, Garage settings, hostnames, and existing
Control Plane/Portal settings. Keep provider
credentials in environment variables; the connection JSON stores only an
environment-variable name. Follow [the self-hosting guide](docs/self-hosting.md)
for the one-shot schema command, startup, and browser-free HTTP checks.

OpenAI-compatible clients use the API origin as their base URL with the same
`HARDEN_LLM_TOKEN` value. For example, an SDK should use
`https://harden-llm.prls.co/v1`; it does not need a Harden-specific request
wrapper for supported OpenAI fields. See [API and Go library examples](docs/api-and-library.md)
for request examples and the supported subset.

Go services using ordinary Responses, key-scoped profiles or structured recovery
over HTTP use
[`github.com/prls-co/harden-llm/httpclient`](httpclient/README.md). It consumes
the ordinary `/v1/responses` contract and the same `/api/v1` contract as the
reusable Phoenix client. It preserves explicit execution uncertainty,
distinguishes complete inference from uncertain history recording, and never
retries an inference POST. It is separate from the root in-process stateless engine.

## CPA admission and batch jobs

Ordinary OpenAI-compatible requests and durable jobs share CPA admission.
For work that can wait several minutes, submit up to 1,000 separate requests
through `POST /v1/jobs` with a stable `Idempotency-Key`. Save the returned job ID,
poll `status_url` every five seconds for counts and waiting reasons, then
download `result_url`. `completed_with_errors` means individual items failed;
each result or error is identified by its `custom_id`.

See [batch submission, progress and results](docs/cpa-batch-jobs.md#3-submission-waiting-and-results)
and [ordinary request status lookup](docs/request-status.md). Ordinary tracking
observes its original request; it does not make that request a background job.

## Current implementation plan

[`plans/restore-reference-workflows-decoupling-plan.md`](plans/restore-reference-workflows-decoupling-plan.md)
defines the accepted v5.3 boundaries and phase gates. Its
[execution ledger](plans/evidence/harden-llm/reference-decoupling/progress.json)
distinguishes implementation and deployment; older ADRs and release reports
remain historical evidence tied to their original revisions.


## Structured output contracts

The stateless library owns the supported schema subset. Use `NormalizeSchema`
through the root package to validate a caller schema before execution. Nested
fields may use one supported type or `[type, "null"]` in either order; nullable
fields remain required and respect enum restrictions. Roots remain non-nullable
closed objects with every property required. Unsupported unions fail explicitly.

The OpenAI Responses and Chat Completions projections preserve original provider
assistant text alongside the library's parsed structured result, including key
order and whitespace. Known invalid output uses `STRUCTURED_SCHEMA` or
`STRUCTURED_PARSE`; refusal and incomplete completion retain their existing
codes. With `harden.diagnostics` enabled, a failed response includes original
`output_text` when available. It is evidence and is never repaired or scored as
success. Caller-schema rejection is HTTP 400 before dispatch; an invalid contract
generated inside the gateway is HTTP 500 `internal_contract_error`.

TEST-472 covers nullable types and the exact Model Recall consumer contracts
through the actual gateway and provider adapter with local TLS fixtures. Live
provider qualification and deployment remain separate release activities.
