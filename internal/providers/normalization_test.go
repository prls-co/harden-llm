package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/pricing"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
)

type capturedProviderNormalization struct {
	Result          any             `json:"result"`
	ResponsePayload json.RawMessage `json:"responsePayload"`
	Usage           pricing.Usage   `json:"usage"`
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-013

func TestChatChoiceCardinality(t *testing.T) {
	t.Parallel()
	reply := []byte(`{"choices":[{"finish_reason":"stop","message":{"content":"first"}},{"finish_reason":"stop","message":{"content":"second"}}]}`)
	prepared := preparedRequest{protocol: "openai-compatible.chat.completions", callType: "text", nativeResponse: true}
	_, err := normalizeResponse(prepared, reply)
	var providerErr *retry.ProviderError
	if !errors.As(err, &providerErr) || providerErr.Code != "OUTPUT_MALFORMED" {
		t.Fatalf("two native choices: %v", err)
	}
	prepared.nativeResponse = false
	result, err := normalizeResponse(prepared, reply)
	if err != nil || result.Output != "first" || result.NativeResponse != nil {
		t.Fatalf("translated choices: %+v, %v", result, err)
	}
}

func TestProviderNormalization(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		protocol   string
		callType   string
		body       string
		wantOutput any
		wantUsage  runtime.Usage
		wantCost   runtime.Cost
	}{
		{
			name: "OpenAI Responses", protocol: "openai.responses", callType: "text",
			body:       `{"status":"completed","output_text":"responses-ok","usage":{"input_tokens":20,"input_tokens_details":{"cached_tokens":4},"output_tokens":8,"output_tokens_details":{"reasoning_tokens":3}}}`,
			wantOutput: "responses-ok", wantUsage: completeProviderUsage(16, 4, 0, 5, 3),
			wantCost: accounting.UnknownCost("missing_rate"),
		},
		{
			name: "Perplexity Agent USD cost", protocol: "openai.responses", callType: "text",
			body:       `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"agent-ok"}]}],"usage":{"input_tokens":30,"input_tokens_details":{"cached_tokens":0},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0},"cost":{"currency":"USD","input_cost":0.00001,"output_cost":0.00001,"total_cost":0.00002}}}`,
			wantOutput: "agent-ok", wantUsage: completeProviderUsage(30, 0, 0, 5, 0),
			wantCost: accounting.ExactCost(0.00002, "reported"),
		},
		{
			name: "OpenAI-compatible structured", protocol: "openai-compatible.chat.completions", callType: "structured",
			body:       `{"choices":[{"message":{"content":"{\"answer\":\"chat-ok\"}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"cost":0.125}}`,
			wantOutput: map[string]any{"answer": "chat-ok"}, wantUsage: completeProviderUsage(3, 0, 0, 2, 0),
			wantCost: accounting.ExactCost(0.125, "reported"),
		},
		{
			name: "Nullable prompt details", protocol: "openai-compatible.chat.completions", callType: "text",
			body:       `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":9,"prompt_tokens_details":null,"completion_tokens":27,"completion_tokens_details":{"reasoning_tokens":24},"total_tokens":36}}`,
			wantOutput: "ok", wantUsage: completeProviderUsage(9, 0, 0, 3, 24),
			wantCost: accounting.UnknownCost("missing_rate"),
		},
		{
			name: "Nullable completion details", protocol: "openai-compatible.chat.completions", callType: "structured",
			body:       `{"choices":[{"message":{"content":"{\"ok\":true}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":2,"completion_tokens_details":null,"cost":0.125}}`,
			wantOutput: map[string]any{"ok": true}, wantUsage: completeProviderUsage(3, 0, 0, 2, 0),
			wantCost: accounting.ExactCost(0.125, "reported"),
		},
		{
			name: "Responses nullable details", protocol: "openai.responses", callType: "text",
			body:       `{"status":"completed","output_text":"ok","usage":{"input_tokens":10,"input_tokens_details":null,"cached_tokens":2,"output_tokens":4,"output_tokens_details":null,"reasoning_tokens":1}}`,
			wantOutput: "ok", wantUsage: completeProviderUsage(8, 2, 0, 3, 1),
			wantCost: accounting.UnknownCost("missing_rate"),
		},
		{
			name: "Gemini", protocol: "google.gemini.generateContent", callType: "text",
			body:       `{"candidates":[{"content":{"parts":[{"text":"gemini-"},{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"cachedContentTokenCount":2,"candidatesTokenCount":4,"thoughtsTokenCount":1}}`,
			wantOutput: "gemini-", wantUsage: completeProviderUsage(8, 2, 0, 4, 1),
			wantCost: accounting.UnknownCost("missing_rate"),
		},
		{
			name: "OpenAI nullish usage precedence", protocol: "openai.responses", callType: "text",
			body:       `{"status":"completed","output_text":"ok","usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":0},"cached_tokens":5,"output_tokens":4,"output_tokens_details":{"reasoning_tokens":0},"reasoning_tokens":3}}`,
			wantOutput: "ok", wantUsage: completeProviderUsage(10, 0, 0, 4, 0),
			wantCost: accounting.UnknownCost("missing_rate"),
		},
		{
			name: "Anthropic", protocol: "anthropic.messages", callType: "text",
			body:       `{"content":[{"type":"text","text":"anthropic-"},{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"cache_read_input_tokens":2,"output_tokens":3}}`,
			wantOutput: "anthropic-ok", wantUsage: completeProviderUsage(5, 2, 0, 3, 0),
			wantCost: accounting.UnknownCost("missing_rate"),
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result, err := normalizeResponse(preparedRequest{provider: "fixture", protocol: test.protocol, callType: test.callType}, []byte(test.body))
			if err != nil {
				t.Fatalf("normalizeResponse: %v", err)
			}
			if !deepEqualJSON(result.Output, test.wantOutput) {
				t.Fatalf("output mismatch: got %#v want %#v", result.Output, test.wantOutput)
			}
			if result.Accounting.Usage != test.wantUsage {
				t.Fatalf("usage mismatch: got %#v want %#v", result.Accounting.Usage, test.wantUsage)
			}
			if !costNear(result.Accounting.Cost, test.wantCost) {
				t.Fatalf("cost mismatch: got %#v want %#v", result.Accounting.Cost, test.wantCost)
			}
		})
	}
}

func TestProviderToolCallNormalizationPreservesIDs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		protocol string
		body     string
		wantID   string
		wantItem string
		wantArgs string
	}{
		{
			name: "Responses", protocol: "openai.responses",
			body:   `{"status":"completed","output":[{"type":"function_call","id":"fc_item_1","call_id":"call_1","name":"lookup","arguments":"{\"q\":\"x\"}"}]}`,
			wantID: "call_1", wantItem: "fc_item_1", wantArgs: `{"q":"x"}`,
		},
		{
			name: "Chat Completions", protocol: "openai.chat.completions",
			body:   `{"choices":[{"message":{"content":null,"tool_calls":[{"id":"call_2","type":"function","function":{"name":"lookup","arguments":"{\"q\":\"y\"}"}}]},"finish_reason":"tool_calls"}]}`,
			wantID: "call_2", wantArgs: `{"q":"y"}`,
		},
		{
			name: "Gemini", protocol: "google.gemini.generateContent",
			body:   `{"candidates":[{"content":{"parts":[{"functionCall":{"id":"call_3","name":"lookup","args":{"q":"z"}}}]},"finishReason":"STOP"}]}`,
			wantID: "call_3", wantArgs: `{"q":"z"}`,
		},
		{
			name: "Anthropic", protocol: "anthropic.messages",
			body:   `{"content":[{"type":"tool_use","id":"call_4","name":"lookup","input":{"q":"w"}}],"stop_reason":"tool_use"}`,
			wantID: "call_4", wantArgs: `{"q":"w"}`,
		},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result, err := normalizeResponse(preparedRequest{protocol: test.protocol, callType: "text"}, []byte(test.body))
			if err != nil {
				t.Fatalf("normalizeResponse: %v", err)
			}
			output, ok := result.Output.(runtime.AssistantOutput)
			if !ok || len(output.ToolCalls) != 1 {
				t.Fatalf("expected one normalized function call, got %#v", result.Output)
			}
			call := output.ToolCalls[0]
			if call.ID != test.wantID || call.ItemID != test.wantItem || call.Function.Name != "lookup" || call.Function.Arguments != test.wantArgs {
				t.Fatalf("normalized function call lost provider linkage: %#v", call)
			}
		})
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-401
func TestGeminiToolCallsWithoutIDsReceiveUniqueClientIDs(t *testing.T) {
	t.Parallel()
	response := []byte(`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"lookup","args":{"q":"same"}}},{"functionCall":{"name":"lookup","args":{"q":"same"}}}]},"finishReason":"STOP"}]}`)
	result, err := normalizeResponse(preparedRequest{protocol: "google.gemini.generateContent", callType: "text"}, response)
	if err != nil {
		t.Fatalf("normalizeResponse: %v", err)
	}
	output, ok := result.Output.(runtime.AssistantOutput)
	if !ok || len(output.ToolCalls) != 2 {
		t.Fatalf("expected two normalized function calls, got %#v", result.Output)
	}
	first, second := output.ToolCalls[0].ID, output.ToolCalls[1].ID
	if first == "" || second == "" || first == second {
		t.Fatalf("Gemini function call IDs are missing or collide: %q %q", first, second)
	}
}

func TestReportedCostObjectsRejectInvalidTotals(t *testing.T) {
	t.Parallel()
	for _, cost := range []string{
		`{"currency":"EUR","total_cost":1}`,
		`{"total_cost":1}`,
		`{"currency":"USD"}`,
		`{"currency":"USD","total_cost":null}`,
		`{"currency":"USD","total_cost":-1}`,
		`{"currency":"USD","total_cost":"invalid"}`,
	} {
		t.Run(cost, func(t *testing.T) {
			t.Parallel()
			result, err := normalizeResponse(preparedRequest{protocol: "openai.responses", callType: "text"}, []byte(`{"status":"completed","output_text":"ok","usage":{"input_tokens":1,"output_tokens":1,"cost":`+cost+`}}`))
			var providerError *retry.ProviderError
			if !errors.As(err, &providerError) || providerError.Code != "ACCOUNTING_INVALID" || result.Accounting.Usage.Status != accounting.UsageComplete || result.Accounting.Cost.Status != accounting.CostUnavailable {
				t.Fatalf("invalid reported cost accepted or valid usage lost: %#v %v", result, err)
			}
		})
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-013
func TestProviderNormalizationRejectsInconsistentReasoning(t *testing.T) {
	t.Parallel()
	result, err := normalizeResponse(preparedRequest{protocol: "openai-compatible.chat.completions", callType: "text"}, []byte(`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":24,"completion_tokens":34,"completion_tokens_details":{"reasoning_tokens":37},"total_tokens":58,"cost":0.0001477608}}`))
	var providerError *retry.ProviderError
	if !errors.As(err, &providerError) || providerError.Code != "ACCOUNTING_INVALID" || result.Output != nil || result.Accounting.Usage.Status != accounting.UsageUnavailable || result.Accounting.Cost != accounting.ExactCost(0.0001477608, "reported") {
		t.Fatalf("contradictory usage accepted or valid reported cost lost: %#v %v", result, err)
	}
}

func TestProviderNormalizationParityCapturedSource(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../fixtures/parity/generated/provider-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name                 string                        `json:"name"`
			Operation            cachekey.Operation            `json:"operation"`
			Normalized           capturedProviderNormalization `json:"normalized"`
			StructuredOperation  cachekey.Operation            `json:"structuredOperation"`
			StructuredNormalized capturedProviderNormalization `json:"structuredNormalized"`
		} `json:"cases"`
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	for _, captured := range fixture.Cases {
		captured := captured
		t.Run(captured.Name, func(t *testing.T) {
			t.Parallel()
			for _, variant := range []struct {
				name       string
				callType   string
				operation  cachekey.Operation
				normalized capturedProviderNormalization
			}{
				{name: "text", callType: "text", operation: captured.Operation, normalized: captured.Normalized},
				{name: "structured", callType: "structured", operation: captured.StructuredOperation, normalized: captured.StructuredNormalized},
			} {
				variant := variant
				t.Run(variant.name, func(t *testing.T) {
					rates := variant.normalized.Usage.Items
					prepared := preparedRequest{
						provider: variant.operation.ResponseProjection.Provider, protocol: variant.operation.Protocol, callType: variant.callType,
					}
					responsePayload := variant.normalized.ResponsePayload
					if variant.operation.Protocol == "openai.responses" {
						var response map[string]any
						if err := json.Unmarshal(responsePayload, &response); err != nil {
							t.Fatalf("decode captured Responses payload: %v", err)
						}
						response["status"] = "completed"
						annotated, marshalErr := json.Marshal(response)
						if marshalErr != nil {
							t.Fatalf("annotate captured Responses payload: %v", marshalErr)
						}
						responsePayload = annotated
					}
					result, normalizeErr := normalizeResponse(prepared, responsePayload)
					if normalizeErr != nil {
						t.Fatalf("normalizeResponse: %v", normalizeErr)
					}
					if !deepEqualJSON(result.Output, variant.normalized.Result) {
						t.Fatalf("output mismatch: got %#v want %#v", result.Output, variant.normalized.Result)
					}
					wantUsage := completeProviderUsage(
						rates[pricing.ItemInput].Tokens, rates[pricing.ItemCacheRead].Tokens,
						rates[pricing.ItemCacheCreation].Tokens, rates[pricing.ItemOutput].Tokens,
						rates[pricing.ItemReasoning].Tokens,
					)
					if result.Accounting.Usage != wantUsage {
						t.Fatalf("usage mismatch: got %#v want %#v", result.Accounting.Usage, wantUsage)
					}
					if result.Accounting.Cost != accounting.UnknownCost("missing_rate") {
						t.Fatalf("unconfigured pricing must stay unknown: %#v", result.Accounting.Cost)
					}
				})
			}
		})
	}
}

func TestProviderNormalizationClassifiesSafeFailures(t *testing.T) {
	t.Parallel()
	policy := retry.DefaultPolicy()
	providerCases := []struct {
		name         string
		protocol     string
		body         string
		wantCategory retry.Category
	}{
		{"refusal", "openai-compatible.chat.completions", `{"choices":[{"finish_reason":"content_filter","message":{"content":""}}]}`, retry.CategoryRefusal},
		{"empty", "anthropic.messages", `{"content":[],"stop_reason":"end_turn"}`, retry.CategoryEmpty},
		{"empty response message", "openai.responses", `{"output":[{"content":[],"type":"message"}],"status":"completed"}`, retry.CategoryEmpty},
		{"unsupported response part", "openai.responses", `{"status":"completed","output":[{"type":"message","content":[{"type":"future_part","text":"metadata"}]}]}`, retry.CategoryOther},
		{"malformed", "openai.responses", `{not-json`, retry.CategoryOther},
		{"structured malformed", "openai-compatible.chat.completions", `{"choices":[{"finish_reason":"stop","message":{"content":"{\"answer\":\"\\uZZZZ\"}"}}]}`, retry.CategoryParse},
	}
	for _, test := range providerCases {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := normalizeResponse(preparedRequest{provider: "fixture", protocol: test.protocol, callType: map[bool]string{true: "structured", false: "text"}[test.name == "structured malformed"]}, []byte(test.body))
			if err == nil {
				t.Fatal("expected normalization failure")
			}
			if got := retry.Classify(err, policy).Category; got != test.wantCategory {
				t.Fatalf("category mismatch: got %q want %q (%v)", got, test.wantCategory, err)
			}
			if test.wantCategory == retry.CategoryEmpty {
				providerErr, ok := err.(*retry.ProviderError)
				if !ok || providerErr.RawResponse != test.body {
					t.Fatalf("empty response evidence = %#v, want %q", err, test.body)
				}
			}
		})
	}
	partial, parseErr := normalizeResponse(
		preparedRequest{provider: "fixture", protocol: "openai-compatible.chat.completions", callType: "structured"},
		[]byte(`{"choices":[{"message":{"content":"{\"answer\":\"\\uZZZZ\"}"}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`),
	)
	if parseErr == nil || partial.Accounting.Usage != completeProviderUsage(3, 0, 0, 2, 0) {
		t.Fatalf("structured parse failure lost billable usage: %#v %v", partial, parseErr)
	}

	httpCases := []struct {
		status       int
		body         string
		wantCategory retry.Category
		wantRetry    bool
	}{
		{400, `{"error":{"message":"Bearer super-secret","type":"invalid_request_error"}}`, retry.CategoryOther, false},
		{429, `{"error":{"message":"Bearer super-secret","type":"rate_limit"}}`, retry.CategoryRateLimit, true},
		{503, `{"error":{"message":"Bearer super-secret","type":"service_unavailable"}}`, retry.CategoryServer, true},
	}
	for _, test := range httpCases {
		response := &http.Response{StatusCode: test.status, Header: http.Header{"Retry-After": {"2"}}}
		err := providerHTTPError(response, []byte(test.body))
		classification := retry.Classify(err, policy)
		if classification.Category != test.wantCategory || classification.Retryable != test.wantRetry {
			t.Fatalf("HTTP %d classification mismatch: %#v", test.status, classification)
		}
		if strings.Contains(err.Error(), "super-secret") || strings.Contains(err.Error(), "Bearer") {
			t.Fatalf("HTTP %d error leaked credential material: %v", test.status, err)
		}
	}
}

func TestProviderNormalizationNetworkAndTimeoutErrorsAreSafe(t *testing.T) {
	t.Parallel()
	operation := cachekey.Operation{Protocol: "openai.responses", Endpoint: cachekey.Endpoint{Identity: "https://api.example", Path: "/responses"}}
	parsedURL, _ := url.Parse("https://api.example/responses")
	prepared := preparedRequest{url: parsedURL, headers: http.Header{"Authorization": {"Bearer super-secret"}}, body: []byte(`{}`), protocol: operation.Protocol, operation: operation}

	networkRouter := &Router{client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial failed with super-secret")
	})}}
	_, err := networkRouter.Execute(context.Background(), runtime.PreparedOperation{Operation: operation, Opaque: prepared})
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryNetwork {
		t.Fatalf("network error classification mismatch: %v", err)
	}
	if strings.Contains(err.Error(), "super-secret") {
		t.Fatalf("network error leaked credential: %v", err)
	}

	timeoutRouter := &Router{client: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	_, err = timeoutRouter.Execute(ctx, runtime.PreparedOperation{Operation: operation, Opaque: prepared})
	if !errors.Is(err, context.DeadlineExceeded) || retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryTimeout {
		t.Fatalf("timeout classification mismatch: %v", err)
	}

	perRequest := prepared
	perRequest.timeout = 10 * time.Millisecond
	perRequestRouter := &Router{client: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}}
	started := time.Now()
	_, err = perRequestRouter.Execute(context.Background(), runtime.PreparedOperation{Operation: operation, Opaque: perRequest})
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryNetwork || time.Since(started) > time.Second {
		t.Fatalf("provider option timeout was not bounded: elapsed=%s error=%v", time.Since(started), err)
	}
	for input, want := range map[any]time.Duration{float64(12.9): 12*time.Millisecond + 900*time.Microsecond, "15": 15 * time.Millisecond} {
		got, timeoutErr := requestTimeout(map[string]any{"timeout": input})
		if timeoutErr != nil || got != want {
			t.Fatalf("request timeout %#v = %s/%v, want %s", input, got, timeoutErr, want)
		}
	}
}

func TestProviderNormalizationCollectsResponsesEventStream(t *testing.T) {
	t.Parallel()
	body := strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"stream-"}`,
		`data: {"type":"response.output_text.done","text":"stream-ok"}`,
		`data: {"type":"response.completed","response":{"status":"completed","output_text":"stream-ok","usage":{"input_tokens":2,"output_tokens":1}}}`,
		`data: [DONE]`,
	}, "\n\n")
	collected, err := collectResponsesEventStream([]byte(body))
	if err != nil {
		t.Fatalf("collectResponsesEventStream: %v", err)
	}
	result, err := normalizeDecodedResponse(preparedRequest{provider: "openai", protocol: "openai.responses", callType: "text"}, collected, nil)
	if err != nil {
		t.Fatalf("normalizeResponse: %v", err)
	}
	if result.Output != "stream-ok" || result.Accounting.Usage.TotalTokens() != 3 {
		t.Fatalf("unexpected stream result: %#v", result)
	}
}

// TEST-247: a completed Responses event is authoritative even when the
// upstream keeps the HTTP connection open after it.
func TestProviderResponsesStreamReturnsBeforeEOF(t *testing.T) {
	t.Parallel()
	operation := cachekey.Operation{
		Protocol: "openai.responses",
		Endpoint: cachekey.Endpoint{Identity: "https://api.example", Method: http.MethodPost, Path: "/v1/responses"},
	}
	parsedURL, err := url.Parse("https://api.example/v1/responses")
	if err != nil {
		t.Fatal(err)
	}
	body := `data: {"type":"response.completed","response":{"status":"completed","output_text":"done","usage":{"input_tokens":1,"output_tokens":1}}}` + "\n\n"
	router := &Router{client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: &terminalThenOpenBody{first: []byte(body)}}, nil
	})}, maxResponseBytes: defaultMaxResponseBytes}
	started := time.Now()
	var progress []runtime.StreamDiagnostics
	result, err := router.Execute(context.Background(), runtime.PreparedOperation{
		Operation:      operation,
		Opaque:         preparedRequest{url: parsedURL, headers: http.Header{}, body: []byte(`{}`), protocol: operation.Protocol, operation: operation},
		StreamProgress: func(snapshot runtime.StreamDiagnostics) { progress = append(progress, snapshot) },
	})
	if err != nil || result.Output != "done" || time.Since(started) > time.Second {
		t.Fatalf("stream completion = %#v / %v elapsed=%s", result, err, time.Since(started))
	}
	if result.Stream.TerminalState != "completed" || result.Stream.EventCount != 1 {
		t.Fatalf("stream diagnostics = %#v", result.Stream)
	}
	if len(progress) == 0 || progress[len(progress)-1].TerminalState != "completed" {
		t.Fatalf("stream progress callback = %#v", progress)
	}
}

// TEST-247: SSE comments, heartbeats, and the [DONE] sentinel are transport
// activity, not parsed model events or progress timestamps.
func TestProviderResponsesStreamIgnoresHeartbeatForEventDiagnostics(t *testing.T) {
	t.Parallel()
	body := strings.Join([]string{
		": keep-alive",
		`data: {"type":"response.completed","response":{"status":"completed","output_text":"done"}}`,
		`data: [DONE]`,
	}, "\n\n") + "\n\n"
	_, err, diagnostics := collectResponsesEventStreamReader(strings.NewReader(body), defaultMaxResponseBytes)
	if err != nil {
		t.Fatalf("stream with heartbeat: %v", err)
	}
	if diagnostics.EventCount != 1 || diagnostics.FirstEventMs == nil || diagnostics.LastEventAt == nil || diagnostics.TerminalState != "completed" {
		t.Fatalf("heartbeat affected stream diagnostics: %#v", diagnostics)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-248
func TestProviderResponsesStreamByteBudget(t *testing.T) {
	t.Parallel()
	const maximum = int64(64 << 10)
	completed := `data: {"type":"response.completed","response":{"status":"completed","output_text":"done"}}` + "\n\n"
	delta := `data: {"type":"response.output_text.delta","delta":"` + strings.Repeat("x", 20<<10) + `"}` + "\n\n"
	for _, test := range []struct {
		name, body string
		tooLarge   bool
	}{
		{"completion exactly at budget", ": " + strings.Repeat("x", int(maximum)-len(completed)-4) + "\n\n" + completed, false},
		{"completion one byte over budget", ": " + strings.Repeat("x", int(maximum)-len(completed)-3) + "\n\n" + completed, true},
		{"single oversized event", `data: {"type":"response.completed","response":{"status":"completed","output_text":"` + strings.Repeat("x", int(maximum)) + `"}}` + "\n\n", true},
		{"small events exceed cumulative budget", strings.Repeat(delta, 4) + completed, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err, diagnostics := collectResponsesEventStreamReader(strings.NewReader(test.body), maximum)
			if test.tooLarge {
				var providerErr *retry.ProviderError
				if !errors.As(err, &providerErr) || providerErr.Code != "RESPONSE_TOO_LARGE" || providerErr.Category != retry.CategoryOther || result != nil || diagnostics.ReceivedBytes != maximum || diagnostics.TerminalState != "missing" {
					t.Fatalf("oversized stream result=%#v diagnostics=%#v error=%v", result, diagnostics, err)
				}
				return
			}
			if err != nil || result["output_text"] != "done" || diagnostics.ReceivedBytes != maximum || diagnostics.EventCount != 1 || diagnostics.TerminalState != "completed" {
				t.Fatalf("within-budget completion result=%#v diagnostics=%#v error=%v", result, diagnostics, err)
			}
		})
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-248
func TestProviderResponsesStreamBoundsNeverEndingDeltas(t *testing.T) {
	t.Parallel()
	const maximum = int64(64 << 10)
	started := time.Now()
	_, err, diagnostics := collectResponsesEventStreamReader(continuousStreamReader{chunk: []byte(`data: {"type":"response.output_text.delta","delta":"x"}`)}, maximum)
	if err == nil || time.Since(started) > time.Second {
		t.Fatalf("never-ending stream did not terminate at the byte bound: err=%v elapsed=%s", err, time.Since(started))
	}
	var providerErr *retry.ProviderError
	if !errors.As(err, &providerErr) || providerErr.Code != "RESPONSE_TOO_LARGE" || diagnostics.ReceivedBytes != maximum || diagnostics.OutputBytes != 0 || diagnostics.TerminalState != "missing" {
		t.Fatalf("bounded stream diagnostics=%#v error=%v", diagnostics, err)
	}
}

func TestProviderResponsesStreamCancellationPreservesParentContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err, diagnostics := collectResponsesEventStreamReaderContext(ctx, ctx, blockingStreamReader{ctx: ctx}, defaultMaxResponseBytes)
	if !errors.Is(err, context.Canceled) || diagnostics.TerminalState != "missing" {
		t.Fatalf("stream cancellation=%v diagnostics=%#v", err, diagnostics)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-216
func TestRecoveryBoundaryCompletion(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		body     string
		wantKind retry.Category
		wantCode string
	}{
		{name: "Responses delta only is interrupted", body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n", wantKind: retry.CategoryNetwork, wantCode: "STREAM_TERMINAL_REQUIRED"},
		{name: "Responses done without terminal is interrupted", body: "data: {\"type\":\"response.output_text.done\",\"text\":\"partial\"}\n\n", wantKind: retry.CategoryNetwork, wantCode: "STREAM_TERMINAL_REQUIRED"},
		{name: "Responses incomplete is terminal rejection", body: `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output_text":"looks complete"}`, wantKind: retry.CategoryOther, wantCode: "COMPLETION_INCOMPLETE"},
		{name: "Responses missing status is rejected", body: `{"output_text":"looks complete"}`, wantKind: retry.CategoryOther, wantCode: "COMPLETION_REQUIRED"},
		{name: "Responses malformed output is terminal rejection", body: `{"status":"completed","output":123}`, wantKind: retry.CategoryOther, wantCode: "OUTPUT_MALFORMED"},
		{name: "Responses malformed secondary output is not hidden", body: `{"status":"completed","output_text":"ok","output":123}`, wantKind: retry.CategoryOther, wantCode: "OUTPUT_MALFORMED"},
		{name: "Chat length is terminal rejection", body: `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`, wantKind: retry.CategoryOther, wantCode: "COMPLETION_LIMIT"},
		{name: "Chat malformed content is terminal rejection", body: `{"choices":[{"finish_reason":"stop","message":{"content":[]}}]}`, wantKind: retry.CategoryOther, wantCode: "OUTPUT_MALFORMED"},
		{name: "Gemini max tokens is terminal rejection", body: `{"candidates":[{"finishReason":"MAX_TOKENS","content":{"parts":[{"text":"partial"}]}}]}`, wantKind: retry.CategoryOther, wantCode: "COMPLETION_LIMIT"},
		{name: "Gemini malformed content is terminal rejection", body: `{"candidates":[{"finishReason":"STOP","content":"partial"}]}`, wantKind: retry.CategoryOther, wantCode: "OUTPUT_MALFORMED"},
		{name: "Anthropic max tokens is terminal rejection", body: `{"stop_reason":"max_tokens","content":[{"type":"text","text":"partial"}]}`, wantKind: retry.CategoryOther, wantCode: "COMPLETION_LIMIT"},
		{name: "Anthropic malformed content is terminal rejection", body: `{"stop_reason":"end_turn","content":{}}`, wantKind: retry.CategoryOther, wantCode: "OUTPUT_MALFORMED"},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			prepared := preparedRequest{provider: "fixture", protocol: "openai.responses", callType: "text"}
			if strings.HasPrefix(test.name, "Chat") {
				prepared.protocol = "openai-compatible.chat.completions"
			} else if strings.HasPrefix(test.name, "Gemini") {
				prepared.protocol = "google.gemini.generateContent"
			} else if strings.HasPrefix(test.name, "Anthropic") {
				prepared.protocol = "anthropic.messages"
			}
			var err error
			if strings.HasPrefix(test.name, "Responses ") && strings.Contains(test.name, "only") || strings.Contains(test.name, "without terminal") {
				_, err = collectResponsesEventStream([]byte(test.body))
			} else {
				_, err = normalizeResponse(prepared, []byte(test.body))
			}
			if err == nil {
				t.Fatal("completion failure was accepted")
			}
			classification := retry.Classify(err, retry.DefaultPolicy())
			if classification.Category != test.wantKind || classification.Code != test.wantCode {
				t.Fatalf("completion classification = %#v, want %s/%s", classification, test.wantKind, test.wantCode)
			}
		})
	}

	collected, err := collectResponsesEventStream([]byte(strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"stale"}`,
		`data: {"type":"response.completed","response":{"status":"completed","output_text":"authoritative"}}`,
	}, "\n\n")))
	if err != nil {
		t.Fatal(err)
	}
	result, err := normalizeDecodedResponse(preparedRequest{provider: "fixture", protocol: "openai.responses", callType: "text"}, collected, nil)
	if err != nil || result.Output != "authoritative" {
		t.Fatalf("terminal output authority = %#v / %v", result, err)
	}

	structured, err := normalizeResponse(preparedRequest{provider: "fixture", protocol: "openai-compatible.chat.completions", callType: "structured"}, []byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{not-json"}}]}`))
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryParse || structured.Output != nil {
		t.Fatalf("completed invalid structured output = %#v / %v", structured, err)
	}

	_, err = collectResponsesEventStream([]byte(`data: {"type":"response.completed" ,"response":"invalid"}`))
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Code != "COMPLETION_MALFORMED" {
		t.Fatalf("malformed completed event = %v", err)
	}
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-217
func TestRecoveryBoundaryAccountingCache(t *testing.T) {
	t.Parallel()
	prepared := preparedRequest{provider: "fixture", protocol: "openai.responses", callType: "text"}

	failed, err := normalizeResponse(prepared, []byte(`{"status":"completed","output_text":"","usage":{"input_tokens":11,"output_tokens":3,"cost":0.1}}`))
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryEmpty {
		t.Fatalf("completed empty response = %#v / %v", failed, err)
	}
	if failed.Accounting.Usage.Status != accounting.UsageComplete || failed.Accounting.Usage.PromptTokens() != 11 || failed.Accounting.Usage.CompletionTokens() != 3 || failed.Accounting.Cost != accounting.ExactCost(0.1, "reported") {
		t.Fatalf("failed response accounting = %#v", failed.Accounting)
	}

	partial, err := normalizeResponse(prepared, []byte(`{"status":"completed","output_text":"known","usage":{"input_tokens":11}}`))
	if err != nil || partial.Accounting.Usage.Status != accounting.UsagePartial || partial.Accounting.Cost != accounting.UnknownCost("missing_rate") {
		t.Fatalf("partial accounting = %#v / %v", partial, err)
	}

	for _, body := range []string{
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":-1,"output_tokens":2}}`,
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":1.5,"output_tokens":2}}`,
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":2,"input_tokens_details":{"cached_tokens":3},"output_tokens":2}}`,
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":2,"input_tokens_details":123,"output_tokens":2}}`,
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":2,"input_tokens_details":{"cached_tokens":null},"output_tokens":2}}`,
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":2,"output_tokens":2,"output_tokens_details":{"reasoning_tokens":null}}}`,
		`{"status":"completed","output_text":"ok","usage":{"input_tokens":null,"output_tokens":2}}`,
		`{"status":"completed","output_text":"ok","usage":null}`,
	} {
		result, normalizeErr := normalizeResponse(prepared, []byte(body))
		if normalizeErr == nil || retry.Classify(normalizeErr, retry.DefaultPolicy()).Code != "ACCOUNTING_INVALID" || result.Accounting.Usage.Status == accounting.UsageInconsistent {
			t.Fatalf("invalid accounting accepted: result=%#v error=%v", result, normalizeErr)
		}
	}

	reportedPartial, err := normalizeResponse(prepared, []byte(`{"status":"completed","output_text":"ok","usage":{"input_tokens":11,"cost":0.1}}`))
	if err != nil || reportedPartial.Accounting.Usage.Status != accounting.UsagePartial || reportedPartial.Accounting.Cost != accounting.ExactCost(0.1, "reported") {
		t.Fatalf("reported exact cost with partial usage = %#v / %v", reportedPartial.Accounting, err)
	}

	maxValue, err := normalizeResponse(prepared, []byte(`{"status":"completed","output_text":"ok","usage":{"input_tokens":9223372036854775807.0,"output_tokens":0}}`))
	if err != nil || maxValue.Accounting.Usage.InputTokens != math.MaxInt64 {
		t.Fatalf("maximum integral token count = %#v / %v", maxValue.Accounting.Usage, err)
	}
	overflow, err := normalizeResponse(prepared, []byte(`{"status":"completed","output_text":"ok","usage":{"input_tokens":9223372036854775808.0,"output_tokens":0}}`))
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Code != "ACCOUNTING_INVALID" || overflow.Accounting.Usage.Status == accounting.UsageInconsistent {
		t.Fatalf("overflow token count accepted: %#v / %v", overflow, err)
	}
}

func TestProviderNormalizationParityClassifiesResponsesProviderRetryDirective(t *testing.T) {
	t.Parallel()
	fixtureBytes, err := os.ReadFile("../../fixtures/parity/source/providers/openai-responses-stream-retry-error.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		PositiveCase struct {
			Message  string `json:"message"`
			Expected struct {
				Code              string `json:"code"`
				ProviderRequestID string `json:"providerRequestId"`
			} `json:"expected"`
		} `json:"positiveCase"`
	}
	if err := json.Unmarshal(fixtureBytes, &fixture); err != nil {
		t.Fatal(err)
	}
	positive := fixture.PositiveCase.Message
	_, err = collectResponsesEventStream([]byte(
		`data: {"type":"response.output_text.delta","delta":"{\"stale\":"}` + "\n\n" +
			`data: {"type":"response.failed","error":{"message":"` + positive + `"}}` + "\n\n" +
			"data: [DONE]\n\n",
	))
	if err == nil {
		t.Fatal("expected provider retry directive to fail the stream")
	}
	providerErr, ok := err.(*retry.ProviderError)
	if !ok {
		t.Fatalf("error type = %T, want *retry.ProviderError", err)
	}
	classification := retry.Classify(err, retry.Policy{RetryOn: []retry.Category{retry.CategoryProvider}})
	if classification.Category != retry.CategoryProvider || !classification.Retryable || providerErr.Code != fixture.PositiveCase.Expected.Code ||
		providerErr.ProviderRequestID != fixture.PositiveCase.Expected.ProviderRequestID || providerErr.Status != 0 || providerErr.Type != "" {
		t.Fatalf("provider retry normalization = %#v / %#v", providerErr, classification)
	}

	structured := `data: {"type":"response.failed","error":{"message":"` + positive + `","status":503,"code":"server_error","type":"server_error"}}` + "\n\n"
	_, err = collectResponsesEventStream([]byte(structured))
	if err == nil {
		t.Fatal("expected structured provider failure")
	}
	providerErr, ok = err.(*retry.ProviderError)
	if !ok || providerErr.Code != "server_error" || providerErr.Type != "server_error" || providerErr.ProviderRequestID != "" || providerErr.Status != 503 ||
		retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryServer {
		t.Fatalf("structured provider failure = %#v / %#v", providerErr, retry.Classify(err, retry.DefaultPolicy()))
	}
}

func TestProviderNormalizationClassifiesResponsesIteratorReadDirective(t *testing.T) {
	t.Parallel()
	message := "An error occurred while processing your request. You can retry your request. Please include the request ID req_fixture_0002 in your message."
	operation := cachekey.Operation{
		Protocol: "openai.responses",
		Endpoint: cachekey.Endpoint{Identity: "https://api.example", Method: http.MethodPost, Path: "/v1/responses"},
	}
	parsedURL, err := url.Parse("https://api.example/v1/responses")
	if err != nil {
		t.Fatal(err)
	}
	router := &Router{
		client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       &errorReadCloser{reader: strings.NewReader(`data: {"type":"response.output_text.delta","delta":"{"}`), err: errors.New(message)},
			}, nil
		})},
		maxResponseBytes: defaultMaxResponseBytes,
	}
	_, err = router.Execute(context.Background(), runtime.PreparedOperation{
		Operation: operation,
		Opaque:    preparedRequest{url: parsedURL, headers: http.Header{}, body: []byte(`{}`), protocol: operation.Protocol, operation: operation},
	})
	if err == nil || retry.Classify(err, retry.DefaultPolicy()).Category != retry.CategoryProvider {
		t.Fatalf("iterator read error = %v / %#v", err, retry.Classify(err, retry.DefaultPolicy()))
	}
	providerErr, ok := err.(*retry.ProviderError)
	if !ok || providerErr.Code != "provider_retry" || providerErr.ProviderRequestID != "req_fixture_0002" {
		t.Fatalf("iterator read provider error = %#v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (function roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

type errorReadCloser struct {
	reader *strings.Reader
	err    error
}

type terminalThenOpenBody struct {
	first []byte
}

type blockingStreamReader struct{ ctx context.Context }

func (reader blockingStreamReader) Read([]byte) (int, error) {
	<-reader.ctx.Done()
	return 0, reader.ctx.Err()
}

func (blockingStreamReader) Close() error { return nil }

type continuousStreamReader struct{ chunk []byte }

func (reader continuousStreamReader) Read(target []byte) (int, error) {
	for index := range target {
		target[index] = reader.chunk[index%len(reader.chunk)]
	}
	return len(target), nil
}

func (body *terminalThenOpenBody) Read(target []byte) (int, error) {
	if len(body.first) == 0 {
		return 0, errors.New("upstream intentionally remains open")
	}
	count := copy(target, body.first)
	body.first = body.first[count:]
	return count, nil
}

func (body *terminalThenOpenBody) Close() error { return nil }

func (reader *errorReadCloser) Read(buffer []byte) (int, error) {
	count, err := reader.reader.Read(buffer)
	if count > 0 {
		return count, nil
	}
	if err == io.EOF {
		return 0, reader.err
	}
	return count, err
}

func (reader *errorReadCloser) Close() error { return nil }

func deepEqualJSON(left, right any) bool {
	leftJSON, _ := jsonMarshal(left)
	rightJSON, _ := jsonMarshal(right)
	return string(leftJSON) == string(rightJSON)
}

func jsonMarshal(value any) ([]byte, error) {
	return json.Marshal(value)
}

func costNear(left, right runtime.Cost) bool {
	return left.Status == right.Status && left.Source == right.Source &&
		left.KnownObservations == right.KnownObservations && left.UnknownObservations == right.UnknownObservations &&
		math.Abs(left.KnownSubtotalUSD-right.KnownSubtotalUSD) < 1e-12
}

func completeProviderUsage(input, cacheRead, cacheCreation, output, reasoning int64) runtime.Usage {
	usage, err := accounting.CompleteUsage(input, cacheRead, cacheCreation, output, reasoning)
	if err != nil {
		panic(err)
	}
	return usage
}

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-472
func TestIncompleteResponseRetainsOriginalAssistantText(t *testing.T) {
	const partial = `{"schema_version": "5.`
	response := map[string]any{"status": "incomplete", "incomplete_details": map[string]any{"reason": "max_output_tokens"}, "output": []any{map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": partial}}}}, "output_text": partial, "usage": map[string]any{"input_tokens": 4, "output_tokens": 3, "total_tokens": 7}}
	result, err := normalizeDecodedResponse(preparedRequest{protocol: "openai.responses", callType: "structured"}, response, nil)
	if err == nil || result.AssistantText != partial {
		t.Fatalf("partial evidence changed: text=%q err=%v", result.AssistantText, err)
	}
}

func normalizeResponse(prepared preparedRequest, body []byte) (runtime.ProviderResult, error) {
	response, _ := decodeJSONObject(body)
	return normalizeDecodedResponse(prepared, response, nil)
}
