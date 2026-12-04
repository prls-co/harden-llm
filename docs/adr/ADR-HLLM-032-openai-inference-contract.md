
# ADR-HLLM-032: OpenAI-compatible inference API

- Status: Accepted for implementation
- Date: 2026-10-06
- Requirements: REQ-400–405, REQ-409, REQ-414–415
- Tests: TEST-400, TEST-401, TEST-403, TEST-404, TEST-408–409

## Context

The custom /api/v1/run contract accepts string prompts. Ordinary OpenAI clients send ordered conversations, native model IDs, function calls and protocol-specific streams. CPA exposes Chat Completions and Responses.

## Decision

- Keep GET /v1/models and POST /v1/chat/completions and /v1/responses as the ordinary-client contract. ADR-HLLM-033 adds the reference /api/v1/run companion using the same engine and bearer boundary. `api/openapi.yaml` is authoritative. Clients use Harden-LLM's /v1 base URL and existing `HARDEN_LLM_TOKEN` as API key.
- Support stateless text, JSON schema, function call/results and native generation options through the ordinary OpenAPI contracts. Two codecs call one Go model and one engine.
- Clients carry conversation state. Reject stored conversation state, background execution, unsupported hosted tools and media. Do not claim full OpenAI/CPA parity.
- Optional controls/diagnostics use one `harden` property. Normal requests work without it. Go/OpenAPI own defaults; Phoenix does not duplicate engine decisions.
- Streaming validates/repairs first, then emits standard endpoint-specific SSE, delaying first content. No provisional output, custom progress protocol or retry after disconnect.
- Keep 256 KiB request, 16 MiB upstream response and 60 s inference limits; cap encoded outcomes at 16 MiB including at most 64 KiB diagnostics. Reject before headers, never truncate.
- Optional `X-HLLM-Tracking-ID` and key-scoped `GET /v1/requests/{trackingID}` retain bounded execution metadata in the existing stateful PostgreSQL pool. They preserve request-bound execution and do not retain responses, add reference history, retry inference, or implement background/result retrieval. The root core remains stateless. See `docs/request-status.md` and issue #136.
- `CPA_API_KEY` authenticates upstream only. The binary reads process environment and does not parse dotenv.

## 2026-11-23 amendment for issue 186

The gateway consumes fields it executes or renders and forwards remaining JSON to a matching wire protocol. The existing provider builder performs each known cross-protocol translation. An unrepresentable field yields a named local error for that attempt. Ordinary caller options survive model changes, and a recovery target's native tuning applies to that attempt. Inference cache identity continues to describe the prepared operation. Batch idempotency continues to describe the serialized job items.

Explicit false storage is forwarded and omission delegates to the upstream. Ordinary function declarations support all three cache modes. The operation cache persists the complete accepted result and the producing response identity. Replay preserves function-call types and arguments, timestamps and response IDs. Harden diagnostics describe each execution. Explicit search selection requires a search declaration. Supported output formats preserve sibling tuning; unsupported output requests name the rejected field. REQ-600–610 and TEST-600 cover this amendment. [Implementation plan](../../plans/protocol-aware-option-forwarding-plan.md)

## 2026-11-24 amendment for issue 188

Matching ordinary routes carry the admitted native response through the existing engine and operation cache. Missing compatibility fields are filled at delivery, and optional Harden diagnostics describe each request. The prepared endpoint and producing attempt determine eligibility. Batch, translation, JSON repair and Jina keep their normalized representations. Native search applies its established answer and evidence rules. Exclude upstream `harden` and opaque encrypted reasoning from the native cache payload. A separate response projection identity isolates older or translated records. [Public contract](../api-and-library.md) · [TEST-403](../../internal/gateway/httpapi/native_response_test.go)

## 2026-12-01 clarification for PR 191

The prepared generation determines native eligibility for its own branch. The CPA admission wrapper forwards the router’s decision. A matching ordinary Responses route using native web search selects `v8-native-search` so a prior aggregate containing preliminary text cannot replay as the final answer. Rolling that route back restores its previous key. Translated and Jina fallback routes retain their existing projection versions. The gateway fills missing alias text on delivery and uses the accepted Chat finish reason for buffered output and SSE. [Native admission and delivery qualification](../../plans/pr-191-remediation-phase-plan.md#111-deviations-from-the-approved-plan)

## 2026-12-04 clarification for PR 193

Ordinary `Responses` accepts verified metadata-only (`reasoning` and extension) aggregates and projects a synthetic assistant message when no delivered item carries the accepted answer. Shared OpenAPI `Response` envelope, output-item and `reasoning.summary` validation runs across all items on both fresh normalization and cache replay. Admission preserves `output_text: null` when output items establish the answer and `status: null` on completed items, accepts typeless preliminary `content: null` items before native-search pruning, and rejects nonterminal statuses on the response envelope, assistant messages and function calls, unsolicited-search aggregates without answer-bearing items, and retained native envelopes containing reserved `harden` fields. [Runtime and Responses closeout](../../plans/runtime-responses-commit-readiness.md) · [TEST-403](../../internal/gateway/httpapi/native_response_test.go)

## Consequences and verification

Requests become conversation-aware. Adapters preserve supported order/tool linkage. Native reasoning survives or is rejected. Default structured repair uses the selected model with no implicit alternate. The custom REST path/diagnostic stream retire. TEST-403 exercises local handlers with the pinned OpenAI SDK and retries disabled.
