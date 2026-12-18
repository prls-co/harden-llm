# API and Go library

The authoritative HTTP contract is [`api/openapi.yaml`](../api/openapi.yaml).
The compatibility goal is an OpenAI `/v1` superset with optional Harden
controls. The routes and fields documented here define this release's
implemented coverage.
Harden LLM accepts standard OpenAI-style requests on these routes:

| Route | Purpose |
| --- | --- |
| `GET /v1/models` | List native model IDs from the configured default or selected upstream. |
| `POST /v1/chat/completions` | Chat Completions text, structured-output, function-tool, or final-only stream request. |
| `POST /v1/responses` | Responses text, structured-output, function-tool, web-search, or final-only stream request. |

The public bearer is `HARDEN_LLM_TOKEN`. Use that same value from the ignored
root `.env` for normal OpenAI SDK clients and the Phoenix reference app. The
upstream `CPA_API_KEY` is private to the gateway. Direct `/v1` requests are
stateless and never recorded in product history. The separate `/api/v1`
reference API composes key-scoped saved settings, cache, history and artifacts.
Both surfaces use the same bearer validator; neither requires Portal cookies.

## OpenAI-compatible request

Use an OpenAI SDK's normal base URL and token settings. This example uses
Responses input as a single string:

```bash
API=https://harden-llm.prls.co/v1
curl --fail-with-body --silent --show-error \
  "$API/responses" \
  -H "Authorization: Bearer ${HARDEN_LLM_TOKEN}" \
  -H 'Content-Type: application/json' \
  --data '{"model":"<native-model-id>","input":"Reply with OK.","store":false}'
```

An OpenAI Chat Completions client can use `/chat/completions` with ordinary
`model` and `messages` fields. Harden consumes the conversation, tool declarations, output format, stream projection and `harden` controls. It passes other native JSON members to a matching Chat or Responses endpoint, preserving explicit false, zero, null, nested objects and array order. A different destination must have a known equivalent for every supplied option. An unsupported translation returns HTTP 400 with the original field in `error.param` before that attempt makes a model or search call. Perplexity’s `/agent` has its own wire contract.

For example, `{"store":false,"max_output_tokens":128}` reaches a matching Responses endpoint with both members present. Omitting `store` delegates storage behavior to the upstream. Explicit true requests server-side state and receives HTTP 400. The pinned CPA Codex translator sets `store` to false independently, removes `temperature` and retains the requested token limit. Delivery at the CPA boundary and enforcement by the model are separate observations. [CPA translator](https://github.com/router-for-me/CLIProxyAPI/blob/f7ae8feeb3710319f524730849fbe32fde1751e4/internal/translator/codex/openai/responses/codex_openai-responses_request.go#L31-L46)

Responses accepts `text.verbosity` alone or beside `text.format`. Ordinary Responses forwards `reasoning.summary` (auto, concise, detailed or null) on matching endpoints. An incompatible target rejects that option before dispatch. Chat requests for `logprobs: true` or `top_logprobs` receive a field-specific 400. Model IDs come directly from the upstream. Durable jobs retain their closed request format.

## Web search

Responses accepts the `web_search`, `web_search_preview`,
`web_search_preview_2025_03_11`, and `web_search_2025_08_26` tool types.
Request `include: ["web_search_call.action.sources"]` to receive URL sources
associated with individual search calls, `include: ["web_search_call.results"]`
to receive bounded `text_result` and `image_result` entries on native
OpenAI/CPA Responses routes, or both together. Selecting a web-search tool
requires a web-search declaration. A contradiction returns HTTP 400 naming
`tool_choice` before search or inference. Other include values are rejected,
and `web_search_call.results` is rejected on non-Responses routes, Perplexity
`/agent`, and Jina fallback connections.
OpenAI search tool options are forwarded to OpenAI; other upstreams accept only
`type`, `search_context_size`, and `user_location` as ignored hints and reject
other search options. Chat Completions accepts `web_search_options` with search
context and approximate location hints. Combining search with function tools
on `/v1` is not supported.

`tool_choice: "none"` disables search. The default or `"auto"` lets native
providers decide, while the Jina fallback runs a search. `"required"` forces
native OpenAI search and runs the Jina fallback; Anthropic and Gemini may still
decide whether to search. Go library callers that need search must set
`ToolChoice{Mode: "required"}` along with `WebSearch: true`. Inspect returned
calls to establish whether a search actually took place.

Responses returns observed search calls in their original order, followed by
the final answer. Chat returns URL citations on the message. Harden reports a
call only when the producer reports it or Harden performed it; it does not
assign unassociated sources to a call. Missing call IDs are generated. The
reference result retains unassociated sources, and its `incomplete` field
indicates dropped or unrepresentable search evidence. Image results, non-URL
sources, and Anthropic and Gemini citation offsets are not exposed as `/v1`
annotations. Citations are returned only when their indexed answer text is
unchanged. Harden uses Unicode code-point offsets. A two-call OpenAI probe on
2026-11-10 using `gpt-5` for Responses and `gpt-5-search-api` for Chat was
inconclusive for both APIs: code points, UTF-16 units and UTF-8 bytes all met
the probe's criterion. OpenAI's offset units therefore remain unverified.

Streams are generated from the completed result. Chat emits annotations in the
last content chunk. The probe observed a streamed Chat annotation in chunk 3
(zero-indexed) but did not record its position relative to the final content
chunk. An approved Chat-only follow-up on 2026-11-10 received HTTP 429 and
produced no further placement evidence, so placement remains unverified against
OpenAI. Search lifecycle events reflect the final status, not the timing of
upstream work. A
`Cache-Status: harden-llm; hit` header means the search evidence and answer
were replayed from cache. The response ID, creation time and output item IDs
belong to the producing call. Each request has its own Harden execution ID.

Search answers use the same manual cache controls as other answers. Callers
accept saved answers when using `cache` and select `refresh` or `off` when they
want new execution. There is no separate search freshness check or cache-age
setting. The existing generic cache expiration still applies.

The November 11 release added reference search fields and required strict
`httpclient` decoders to upgrade with that schema. The
[client audit](../plans/evidence/harden-llm/web-search-parity/2026-11-11-main-client-closeout.md)
records those deployments. Versions `v0.2.0` through `v0.2.2` use the same OpenAPI
schema. Ordinary API callers continue to select their own model.

## Optional hardening fields

Ordinary OpenAI requests need no Harden-specific wrapper. Add `harden` only
when the caller needs one of these controls:

```json
{
  "model": "<native-model-id>",
  "input": "Return a valid JSON object containing an answer.",
  "text": {
    "format": {
      "type": "json_schema",
      "name": "answer",
      "strict": true,
      "schema": {
        "type": "object",
        "properties": {"answer": {"type": "string"}},
        "required": ["answer"],
        "additionalProperties": false
      }
    }
  },
  "harden": {
    "cache": "off",
    "diagnostics": true,
    "timeout_ms": 30000,
    "recovery": {
      "maxAttempts": 1,
      "retryOn": [],
      "backoff": {"baseDelayMs": 0, "maxDelayMs": 0},
      "jsonRepair": null,
      "rerun": null
    }
  }
}
```

`harden.cache` accepts `off`, `cache`, or `refresh`; the default is `off`.
On matching ordinary Responses and Chat Completions routes the admitted provider body supplies the response ID, timestamp, model, usage, extensions and ordered items. Harden fills missing compatibility fields on sparse envelopes, including aggregate `output_text`, and projects an assistant message for verified reasoning-only Responses aggregates so JSON and final-only SSE clients observe a message item. Responses admission preserves `output_text: null` when output items establish the answer and `status: null` on completed items, while validating OpenAPI `Response` envelope, output-item and `reasoning.summary` types across all items on both fresh normalization and cache replay. The provider's model can differ from the requested alias. The top-level `harden` member belongs to the current execution. Harden strips any upstream collision, omits reasoning-item `encrypted_content` before caching, and rejects retained cache entries containing reserved `harden` data. Readers should accept additional fields and item types.

Cross-protocol calls, structured repairs and Jina-assisted generations use the normalized public representation. This binds the answer to the accepted attempt and retains validated search evidence without replaying repair instructions or injected context. Native search retains its final-answer selection, citation validation and opt-in URL source list. Native Responses web search has a separate cache projection. The first cache-enabled request for an operation previously stored under `v7-native` can make a billable provider call and write a new record. The old record remains available for rollback until it expires.

Responses final-only streams deliver summaries, item order and the accepted terminal object. Items with a new type receive the generic added/done events. Chat streams retain their chunk format, native response identity and optional usage. Arbitrary response-level Chat extensions are available in buffered JSON.

Both ordinary endpoints cache the complete successful Harden result, including function calls. For the same request, a hit reproduces the original response body or final-only stream, including the creation time, IDs, arguments, item order, usage and finish reason. The optional `harden` diagnostics describe the current execution. The client executes any requested function and submits its output separately.

- `cache` reads a saved answer and writes successful misses.
- `refresh` bypasses reads and replaces the saved answer after successful execution.
- `off` bypasses both cache reads and writes; it leaves existing entries intact.

The reference UI toggles between `cache` and `refresh`; the API also supports
`off`.

`harden.timeout_ms` can lower the deployment's synchronous limit. Recovery
policies are explicit and bounded. Ordinary tuning follows each reached model. An explicit target override applies only on that target, so a target can raise a caller limit of 128 to 512 while a following target inherits 128. When `diagnostics` is enabled, the response
includes bounded hardening metadata. The reserved names in OpenAPI protect execution, transport and key scope.

Streaming uses standard endpoint-specific SSE event formats, but the gateway
emits only the completed hardened result after validation and recovery. It does
not forward provisional provider tokens. Clients requiring first-token
streaming should not treat this final-only stream as equivalent.

Ordinary HTTP request bodies remain limited to 256 KiB of encoded JSON; this
does not guarantee a particular token count. Provider response reads remain
limited to 16 MiB. For upstream SSE (Server-Sent Events), that budget counts
all received bytes, including event framing and heartbeats. It also bounds
each pending event before accumulation, so no second equal-sized event limit
is needed. Gateway response envelopes and client readers retain their separate
byte bounds. Model token limits do not replace these local read limits.
The [issue #149 review](https://github.com/prls-co/harden-llm/issues/149)
retains request inspections and the existing limits; larger-token admission
requires a separately measured workload and coordinated contract change.

## Go library

For built-in provider transports and telemetry composition, use the public
`stateful` package with explicit configuration. This client requires no database
or HTTP server:

```go
apiKey := os.Getenv("CPA_API_KEY")
client, err := stateful.NewClient(stateful.ClientOptions{
    DefaultConnection: "cpa",
    Connections: []hardenllm.Connection{{
        ID: "cpa", Provider: "cpa", Protocol: "responses",
        BaseURL: "https://cpa.prls.co/v1", APIKey: apiKey,
        SupportsWebSearch: true,
    }},
})
if err != nil {
    return err
}

result, err := client.Call(ctx, hardenllm.Request{
    ModelID: "<native-model-id>",
    Messages: []hardenllm.Message{{
        Role: "user", Content: json.RawMessage(`"Reply with OK."`),
    }},
    CallType: hardenllm.CallTypeText,
    RecoveryPolicy: hardenllm.DefaultRecoveryPolicy(),
})
```

Install the tagged Go module with `go get github.com/prls-co/harden-llm@v0.2.3`.

Read web citations from `Result.Search`. For a repaired answer, this field carries
validated evidence from the generation that supplied the repair input. Older
cached repairs may lack that attribution. Select `refresh` to request a fresh
execution that bypasses cached reads, and inspect `Result.Search` for usable
citations before relying on them. A rejected cache lookup stops execution with zero additional
provider calls or cache writes. Earlier recovery attempts can already have
incurred provider usage. The `v8-native-search` key applies to a matching
ordinary Responses route with native web search. Jina fallback and translated
routes retain their own projection versions.

Import `github.com/prls-co/harden-llm` as `hardenllm` and
`github.com/prls-co/harden-llm/stateful`. Libraries do not read `.env`.
`stateful.NewClient` creates the provider effects; `stateful.NewService` adds
reference storage using an application-supplied pool, credential vault, catalog
and artifact client. Neither requires an HLLM access token when used in process.

For fully injected effects, the root `hardenllm.New(hardenllm.Options{...})`
accepts a `ConnectionCatalog`, executor and optional cache/observer/model
discovery functions. It owns no authentication, SQL or telemetry SDK. All entry
points use this one engine; `Client.Call` returns results/accounting without
creating a history record.

## Access, health, and history boundaries

`GET /healthz` reports process liveness. `GET /readyz` reports that the proxy
loaded valid startup configuration; neither probe calls CPA. The `/v1/*`
routes require `Authorization: Bearer <HARDEN_LLM_TOKEN>`.

The `/api/v1` reference surface exposes profile snapshots/bundles, drafts,
runs, history, statistics and authenticated artifact downloads. The server
derives the storage scope from the validated key. Equal keys share data;
different keys are isolated. Callers cannot submit an owner, user ID or key hash
to select another scope. Human login belongs only to the Phoenix host and shared
Portal; the host sends its configured HLLM key to the gateway server-side.

Git presets contain metadata and starting values. Explicit Save creates a new
complete snapshot with a UUID and date suffix, after one bounded provider
probe; supplied provider secrets are encrypted in PostgreSQL. Environment-bound
presets use explicitly configured deployment credentials. Editing alone saves
only a draft. History summaries load first and full records load on expansion.
See OpenAPI and [architecture](architecture.md) for the reference contracts and
persistence failure outcomes.

## Reference run outcomes

Reference JSON errors and `run.failed` events use `ReferenceError.code` to
distinguish provider uncertainty. `execution_unconfirmed` means the provider
may have completed or billed the request. Never automatically repeat the
inference POST. Local execution statuses such as `failed` and `timeout` do not
establish the provider outcome; history recording has its own independent
outcome.

The Go HTTP client returns `UnknownOutcomeError` for this explicit uncertainty.
The shared Phoenix client preserves it in the workspace and loaded history.
A missing recording tail does not erase an already validated unconfirmed
terminal. Malformed failure errors are rejected as protocol errors before
callback delivery. See the [HTTP client contract](../httpclient/README.md)
and the [provider uncertainty RCA](rca/reference-provider-uncertainty-162.md).
