package providers

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-535, TEST-536, TEST-545

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/prls-co/harden-llm/internal/accounting"
	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
	"github.com/prls-co/harden-llm/internal/runtime"
)

func TestCPAResponsesSearchIncludeMapping(t *testing.T) {
	t.Parallel()
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`))
	}))
	defer upstream.Close()
	router := newTLSTestRouter(t, upstream, nil)
	cpaConn := runtime.Connection{ID: "cpa", Provider: "cpa", APIInferenceType: "responses", BaseURL: upstream.URL + "/v1", SupportsWebSearch: true}

	t.Run("default and explicit include combinations", func(t *testing.T) {
		cases := []struct {
			name    string
			include []string
			want    []any
		}{
			{"omitted defaults to sources", nil, []any{runtime.WebSearchIncludeActionSources}},
			{"sources only", []string{runtime.WebSearchIncludeActionSources}, []any{runtime.WebSearchIncludeActionSources}},
			{"results only", []string{runtime.WebSearchIncludeResults}, []any{runtime.WebSearchIncludeResults}},
			{"both ordered", []string{runtime.WebSearchIncludeActionSources, runtime.WebSearchIncludeResults}, []any{runtime.WebSearchIncludeActionSources, runtime.WebSearchIncludeResults}},
			{"both reversed and duplicated", []string{runtime.WebSearchIncludeResults, runtime.WebSearchIncludeActionSources, runtime.WebSearchIncludeResults}, []any{runtime.WebSearchIncludeActionSources, runtime.WebSearchIncludeResults}},
		}
		hashes := map[string]string{}
		for _, tc := range cases {
			call := runtime.Call{
				ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "search docs"),
				WebSearch: true, WebSearchInclude: tc.include, OptionProtocol: "responses",
			}
			prepared, err := router.Prepare(context.Background(), cpaConn, runtime.Credential{APIKey: "synthetic"}, call)
			if err != nil {
				t.Fatalf("%s: Prepare failed: %v", tc.name, err)
			}
			gotInclude := arrayValue(objectValue(prepared.Operation.Payload)["include"])
			if !reflect.DeepEqual(gotInclude, tc.want) {
				t.Fatalf("%s: payload include = %#v, want %#v", tc.name, gotInclude, tc.want)
			}
			hash, err := cachekey.Hash(prepared.Operation, "v1")
			if err != nil {
				t.Fatalf("%s: hash error: %v", tc.name, err)
			}
			hashes[tc.name] = hash
		}
		if hashes["omitted defaults to sources"] != hashes["sources only"] {
			t.Fatal("omitted include should keep identical operation hash to explicit sources-only")
		}
		if hashes["sources only"] == hashes["results only"] || hashes["results only"] == hashes["both ordered"] || hashes["sources only"] == hashes["both ordered"] {
			t.Fatalf("distinct include sets collided in cache hash: %#v", hashes)
		}
		if hashes["both ordered"] != hashes["both reversed and duplicated"] {
			t.Fatalf("canonicalization failed for duplicate/reordered includes: %#v", hashes)
		}
	})

	t.Run("incapable routes reject web_search_call.results", func(t *testing.T) {
		cases := []struct {
			name string
			conn runtime.Connection
			call runtime.Call
		}{
			{
				name: "fallback responses without native web search",
				conn: runtime.Connection{ID: "fb", Provider: "cpa", APIInferenceType: "responses", BaseURL: upstream.URL + "/v1", SupportsWebSearch: false},
				call: runtime.Call{ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "q"), WebSearch: true, WebSearchInclude: []string{runtime.WebSearchIncludeResults}},
			},
			{
				name: "perplexity responses agent route",
				conn: runtime.Connection{ID: "pplx", Provider: "perplexity", APIInferenceType: "responses", BaseURL: upstream.URL, SupportsWebSearch: true},
				call: runtime.Call{ModelID: "sonar", CallType: "text", Messages: providerMessages("", "q"), WebSearch: true, WebSearchInclude: []string{runtime.WebSearchIncludeResults}},
			},
			{
				name: "chat completions protocol",
				conn: runtime.Connection{ID: "chat", Provider: "openai", APIInferenceType: "chat-completions", BaseURL: upstream.URL + "/v1", SupportsWebSearch: true},
				call: runtime.Call{ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "q"), WebSearch: true, WebSearchInclude: []string{runtime.WebSearchIncludeResults}},
			},
			{
				name: "gemini protocol",
				conn: runtime.Connection{ID: "gem", Provider: "google", APIInferenceType: "gemini-generate-content", BaseURL: upstream.URL, SupportsWebSearch: true},
				call: runtime.Call{ModelID: "gemini-3.5-flash", CallType: "text", Messages: providerMessages("", "q"), WebSearch: true, WebSearchInclude: []string{runtime.WebSearchIncludeResults}},
			},
			{
				name: "no web_search tool enabled",
				conn: cpaConn,
				call: runtime.Call{ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "q"), WebSearch: false, WebSearchInclude: []string{runtime.WebSearchIncludeResults}},
			},
			{
				name: "tool_choice none disables search",
				conn: cpaConn,
				call: runtime.Call{ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "q"), WebSearch: true, ToolChoice: runtime.ToolChoice{Mode: "none"}, WebSearchInclude: []string{runtime.WebSearchIncludeResults}},
			},
			{
				name: "unsupported include value",
				conn: cpaConn,
				call: runtime.Call{ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "q"), WebSearch: true, WebSearchInclude: []string{"reasoning.encrypted_content"}},
			},
		}
		for _, tc := range cases {
			_, err := router.Prepare(context.Background(), tc.conn, runtime.Credential{APIKey: "synthetic"}, tc.call)
			var valErr *retry.ValidationError
			if !errors.As(err, &valErr) || valErr.Field != "include" {
				t.Errorf("%s: got err=%v, want ValidationError on field include", tc.name, err)
			}
		}
	})

	t.Run("repair clears web_search_call includes", func(t *testing.T) {
		call := runtime.Call{
			ModelID: "gpt-5.6-luna", CallType: "structured",
			Schema:   json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`),
			Messages: providerMessages("", "q"), WebSearch: true, WebSearchInclude: []string{runtime.WebSearchIncludeResults},
			Repair: &runtime.RepairRequest{
				Attempt: 2, MaxAttempts: 4, Stage: "repair_initial",
				TargetSchema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`),
				History:      []runtime.RepairHistoryEntry{{Stage: "generate", Attempt: 1, Output: "bad", ValidationError: "parse error"}},
			},
		}
		_, _, _, payload, _, err := buildPayload(cpaConn, call)
		if err != nil {
			t.Fatalf("buildPayload repair failed: %v", err)
		}
		if _, hasInclude := payload["include"]; hasInclude {
			t.Fatalf("repair leaked web_search include: %#v", payload)
		}
		if _, hasTools := payload["tools"]; hasTools {
			t.Fatalf("repair leaked web_search tool: %#v", payload)
		}
	})
}

func TestCPAResponsesSearchResultsNormalization(t *testing.T) {
	t.Parallel()
	longSnippet := strings.Repeat("a", runtime.MaxSearchSnippetBytes+64)
	body := fmt.Sprintf(`{
		"status":"completed",
		"model":"gpt-5.6-luna",
		"output":[
			{
				"id":"ws_absent",
				"type":"web_search_call",
				"status":"completed",
				"action":{"type":"search","query":"sources only","sources":[{"type":"url","url":"https://sources.example/a"}]}
			},
			{
				"id":"ws_empty",
				"type":"web_search_call",
				"status":"completed",
				"action":{"type":"search","query":"empty results"},
				"results":[]
			},
			{
				"id":"ws_populated",
				"type":"web_search_call",
				"status":"completed",
				"action":{"type":"search","query":"docs and photo","sources":[{"type":"url","url":"https://sources.example/b"}]},
				"results":[
					{"type":"text_result","url":"https://text.example/doc","title":"Docs","snippet":"Short snippet"},
					{"type":"text_result","url":"https://text.example/doc","title":"Docs","snippet":"Short snippet"},
					{"type":"text_result","url":"https://text.example/long","title":"Long","snippet":%q},
					{"type":"text_result","url":"javascript:alert(1)","title":"Bad","snippet":"bad"},
					{"type":"image_result","image_url":"https://img.example/bridge.jpg","thumbnail_url":"https://img.example/thumb.jpg","source_website_url":"https://page.example/bridge","caption":"Golden Gate","image_width":1920,"image_height":1080},
					{"type":"image_result","image_url":"https://img.example/bridge.jpg","thumbnail_url":"https://img.example/thumb.jpg","source_website_url":"https://page.example/bridge","caption":"Golden Gate","image_width":1920,"image_height":1080},
					{"type":"video_result","url":"https://video.example/1"}
				]
			},
			{
				"id":"ws_malformed",
				"type":"web_search_call",
				"status":"completed",
				"action":{"type":"search","query":"malformed"},
				"results":"not-an-array"
			},
			{
				"id":"msg_final",
				"type":"message",
				"status":"completed",
				"role":"assistant",
				"content":[{"type":"output_text","text":"See docs.","annotations":[{"type":"url_citation","url":"https://cite.example/c","title":"Cited","start_index":4,"end_index":8}]}]
			}
		],
		"usage":{"input_tokens":100,"output_tokens":20}
	}`, longSnippet)

	decoded, err := decodeJSONObject([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	prepared := preparedRequest{protocol: "openai.responses", callType: "text", searchMode: "native", nativeResponse: true, includeResults: true}
	result, err := normalizeDecodedResponse(prepared, decoded, nil)
	if err != nil {
		t.Fatalf("normalizeDecodedResponse failed: %v", err)
	}
	if err := runtime.ValidateSearchResult(result.Search); err != nil {
		t.Fatalf("ValidateSearchResult failed: %v", err)
	}
	if len(result.Search.Calls) != 4 {
		t.Fatalf("calls = %d, want 4", len(result.Search.Calls))
	}
	if result.Search.Calls[0].HasResults || len(result.Search.Calls[0].Results) != 0 {
		t.Fatalf("absent results should have HasResults=false: %#v", result.Search.Calls[0])
	}
	if !result.Search.Calls[1].HasResults || len(result.Search.Calls[1].Results) != 0 {
		t.Fatalf("empty results [] should have HasResults=true and len=0: %#v", result.Search.Calls[1])
	}
	pop := result.Search.Calls[2]
	if !pop.HasResults || len(pop.Results) != 3 {
		t.Fatalf("populated results = %#v, want 3 deduplicated valid entries (2 text + 1 image)", pop.Results)
	}
	if pop.Results[0].Type != runtime.SearchResultTypeText || pop.Results[0].URL != "https://text.example/doc" || pop.Results[0].Snippet != "Short snippet" {
		t.Fatalf("first text result unexpected: %#v", pop.Results[0])
	}
	if len(pop.Results[1].Snippet) != runtime.MaxSearchSnippetBytes {
		t.Fatalf("long snippet len = %d, want %d", len(pop.Results[1].Snippet), runtime.MaxSearchSnippetBytes)
	}
	img := pop.Results[2]
	if img.Type != runtime.SearchResultTypeImage || img.ImageURL != "https://img.example/bridge.jpg" || img.SourceWebsiteURL != "https://page.example/bridge" || img.ImageWidth == nil || *img.ImageWidth != 1920 || img.ImageHeight == nil || *img.ImageHeight != 1080 {
		t.Fatalf("image result unexpected: %#v", img)
	}
	// Verify URL sources, citations, raw text results, and images stay strictly distinct.
	for _, s := range result.Search.Sources {
		if strings.Contains(s.URL, "text.example") || strings.Contains(s.URL, "img.example") || strings.Contains(s.URL, "page.example") {
			t.Fatalf("raw result leaked into SearchResult.Sources: %#v", result.Search.Sources)
		}
	}
	if len(result.Search.Citations) != 1 || result.Search.Citations[0].URL != "https://cite.example/c" {
		t.Fatalf("citations corrupted: %#v", result.Search.Citations)
	}
	for _, wantWarn := range []string{runtime.SearchWarningResultTruncated, runtime.SearchWarningInvalidResult, runtime.SearchWarningUnsupportedResultType, runtime.SearchWarningMalformedMetadata} {
		found := false
		for _, got := range result.Search.Warnings {
			if got == wantWarn {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing expected warning %q in %#v", wantWarn, result.Search.Warnings)
		}
	}
	// Verify acceptedNativeResponse stripped both action.sources and results.
	for _, rawItem := range arrayValue(result.NativeResponse["output"]) {
		item := objectValue(rawItem)
		if item["type"] == "web_search_call" {
			if _, has := item["results"]; has {
				t.Fatalf("acceptedNativeResponse leaked raw results: %#v", item)
			}
			if _, has := objectValue(item["action"])["sources"]; has {
				t.Fatalf("acceptedNativeResponse leaked raw action.sources: %#v", item)
			}
		}
	}
}

func TestCPAResponsesGemini4NeonCarbonFixtures(t *testing.T) {
	t.Parallel()
	models := []struct {
		requested string
		resolved  string
	}{
		{"agy/gemini-4-neon", "gemini-4-neon-low"},
		{"agy/gemini-4-carbon", "gemini-4-carbon-low"},
	}

	for _, m := range models {
		t.Run(m.requested+"/stream_text_and_strict_json", func(t *testing.T) {
			var gotBody map[string]any
			var gotPath string
			var mode string
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				_ = json.NewDecoder(r.Body).Decode(&gotBody)
				if mode == "event_prefix_no_ct" {
					w.Header().Set("Content-Type", "text/plain")
					fmt.Fprintf(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\",\"model\":%q}}\n\n", m.resolved)
					fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"created_at\":1700000000,\"status\":\"completed\",\"model\":%q,\"output\":[{\"id\":\"msg_1\",\"type\":\"message\",\"status\":\"completed\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"OK\",\"annotations\":[]}]}],\"usage\":{\"input_tokens\":10,\"output_tokens\":4,\"output_tokens_details\":{\"reasoning_tokens\":2}}}}\n\n", m.resolved)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				flusher, _ := w.(http.Flusher)
				fmt.Fprintf(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\",\"model\":%q}}\n\n", m.resolved)
				if flusher != nil {
					flusher.Flush()
				}
				text := "Hello from " + m.resolved
				if mode == "structured" {
					text = `{"verdict":"ok"}`
				}
				fmt.Fprintf(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", text)
				if flusher != nil {
					flusher.Flush()
				}
				fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"created_at\":1700000000,\"status\":\"completed\",\"model\":%q,\"output\":[{\"id\":\"rs_1\",\"type\":\"reasoning\",\"summary\":[{\"type\":\"summary_text\",\"text\":\"brief thought\"}]},{\"id\":\"msg_1\",\"type\":\"message\",\"status\":\"completed\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":%q,\"annotations\":[]}]}],\"usage\":{\"input_tokens\":120,\"input_tokens_details\":{\"cached_tokens\":20},\"output_tokens\":50,\"output_tokens_details\":{\"reasoning_tokens\":30},\"total_tokens\":170}}}\n\n", m.resolved, text)
			}))
			defer upstream.Close()
			router := newTLSTestRouter(t, upstream, nil)
			conn := runtime.Connection{ID: "cpa", Provider: "cpa", APIInferenceType: "responses", BaseURL: upstream.URL + "/v1", SupportsWebSearch: true}

			// Plain text with explicit low effort and auto-stream=true.
			mode = "text"
			call := runtime.Call{ModelID: m.requested, CallType: "text", Messages: providerMessages("", "ping"), ReasoningEffort: "low", OptionProtocol: "responses"}
			prepared, err := router.Prepare(context.Background(), conn, runtime.Credential{APIKey: "synthetic"}, call)
			if err != nil {
				t.Fatal(err)
			}
			res, err := router.Execute(context.Background(), prepared)
			if err != nil {
				t.Fatalf("text execute failed: %v", err)
			}
			if gotPath != "/v1/responses" || gotBody["model"] != m.requested || gotBody["stream"] != true {
				t.Fatalf("unexpected upstream request: path=%q body=%#v", gotPath, gotBody)
			}
			if !reflect.DeepEqual(gotBody["reasoning"], map[string]any{"effort": "low"}) {
				t.Fatalf("reasoning effort lost: %#v", gotBody["reasoning"])
			}
			if res.NativeResponse["model"] != m.resolved {
				t.Fatalf("echoed resolved model = %v, want %q", res.NativeResponse["model"], m.resolved)
			}
			// Usage split: input=120-20=100, cached=20, output=50-30=20, reasoning=30.
			u := res.Accounting.Usage
			if u.Status != accounting.UsageComplete || u.InputTokens != 100 || u.CacheReadTokens != 20 || u.OutputTokens != 20 || u.ReasoningTokens != 30 {
				t.Fatalf("unexpected usage accounting: %#v", u)
			}

			// Strict JSON schema.
			mode = "structured"
			schema := json.RawMessage(`{"type":"object","properties":{"verdict":{"type":"string"}},"required":["verdict"],"additionalProperties":false}`)
			sCall := runtime.Call{ModelID: m.requested, CallType: "structured", Schema: schema, Messages: providerMessages("", "ping"), ReasoningEffort: "low", OptionProtocol: "responses"}
			sPrepared, err := router.Prepare(context.Background(), conn, runtime.Credential{APIKey: "synthetic"}, sCall)
			if err != nil {
				t.Fatal(err)
			}
			sRes, err := router.Execute(context.Background(), sPrepared)
			if err != nil {
				t.Fatalf("structured execute failed: %v", err)
			}
			if !reflect.DeepEqual(sRes.Output, map[string]any{"verdict": "ok"}) {
				t.Fatalf("structured output = %#v", sRes.Output)
			}

			// Event-prefixed SSE body when Content-Type is not text/event-stream.
			mode = "event_prefix_no_ct"
			eRes, err := router.Execute(context.Background(), prepared)
			if err != nil || eRes.Output != "OK" {
				t.Fatalf("event-prefixed SSE failed: res=%#v err=%v", eRes, err)
			}
		})

		t.Run(m.requested+"/interrupted_stream_never_replays_without_admission", func(t *testing.T) {
			for _, phase := range []string{"after_created", "after_delta"} {
				t.Run(phase, func(t *testing.T) {
					var dispatches atomic.Int32
					upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						dispatches.Add(1)
						w.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprintf(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_cut\",\"status\":\"in_progress\",\"model\":%q}}\n\n", m.resolved)
						if phase == "after_delta" {
							_, _ = w.Write([]byte("event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"))
						}
					}))
					defer upstream.Close()
					router := newTLSTestRouter(t, upstream, nil)
					conn := runtime.Connection{ID: "cpa", Provider: "cpa", APIInferenceType: "responses", BaseURL: upstream.URL + "/v1"}
					policy := retry.DefaultPolicy()
					policy.Backoff = retry.Backoff{}
					record, err := runtime.Execute(context.Background(), router, runtime.Call{
						ModelID: m.requested, CallType: runtime.CallTypeText, Messages: providerMessages("", "ping"), ReasoningEffort: "low",
					}, retry.Config{Policy: policy}, runtime.Invocation{
						Binding: runtime.ResolvedConnection{Connection: conn, Credential: runtime.Credential{APIKey: "synthetic"}},
						Cache:   runtime.CacheOptions{Mode: cachekey.ModeOff},
						CallID:  "call", TraceID: "trace",
					})
					if err == nil {
						t.Fatal("expected interrupted stream error")
					}
					var uncertain runtime.UnconfirmedError
					if !errors.As(err, &uncertain) || !uncertain.InferenceUnconfirmed() {
						t.Fatalf("interrupted stream error did not mark InferenceUnconfirmed: %T %v", err, err)
					}
					if dispatches.Load() != 1 || len(record.Attempts) != 1 || record.Attempts[0].Retryable {
						t.Fatalf("interrupted stream replayed! dispatches=%d attempts=%#v", dispatches.Load(), record.Attempts)
					}
					if record.Accounting.Provider.Usage.Status != accounting.UsageUnavailable || record.Accounting.Provider.Cost.Status != accounting.CostUnknown {
						t.Fatalf("interrupted stream accounting should be unavailable/unknown: %#v", record.Accounting.Provider)
					}
				})
			}
		})
	}

	t.Run("responses reasoning tokens exceeding output tokens rejected as ACCOUNTING_INVALID", func(t *testing.T) {
		decoded, err := decodeJSONObject([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"output_tokens_details":{"reasoning_tokens":12}}}`))
		if err != nil {
			t.Fatal(err)
		}
		_, err = normalizeDecodedResponse(preparedRequest{protocol: "openai.responses", callType: "text"}, decoded, nil)
		var providerErr *retry.ProviderError
		if !errors.As(err, &providerErr) || providerErr.Code != "ACCOUNTING_INVALID" {
			t.Fatalf("expected ACCOUNTING_INVALID, got %v", err)
		}
	})

	t.Run("unrequested upstream results do not pollute warnings or retain results", func(t *testing.T) {
		decoded, err := decodeJSONObject([]byte(`{
			"status":"completed",
			"model":"gpt-5.6-luna",
			"output":[
				{
					"id":"ws_1",
					"type":"web_search_call",
					"status":"completed",
					"action":{"type":"search","query":"q","sources":[{"type":"url","url":"https://sources.example/a"}]},
					"results":[{"type":"unsupported_video","url":"javascript:alert(1)"}]
				},
				{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"answer"}]}
			]
		}`))
		if err != nil {
			t.Fatal(err)
		}
		res, err := normalizeDecodedResponse(preparedRequest{protocol: "openai.responses", callType: "text", searchMode: "native", nativeResponse: true, includeResults: false}, decoded, nil)
		if err != nil {
			t.Fatalf("normalizeDecodedResponse failed: %v", err)
		}
		if res.Search == nil || len(res.Search.Calls) != 1 {
			t.Fatalf("unexpected search result: %#v", res.Search)
		}
		if res.Search.Incomplete || len(res.Search.Warnings) != 0 {
			t.Fatalf("unrequested results polluted warnings/incomplete: %#v", res.Search)
		}
		if res.Search.Calls[0].HasResults || len(res.Search.Calls[0].Results) != 0 {
			t.Fatalf("unrequested results were retained: %#v", res.Search.Calls[0])
		}
		nativeItem := res.NativeResponse["output"].([]any)[0].(map[string]any)
		if _, leaked := nativeItem["results"]; leaked {
			t.Fatalf("unrequested results leaked into NativeResponse: %#v", nativeItem)
		}
	})

	t.Run("ProviderOptions include web_search_call.results enforces capability gate", func(t *testing.T) {
		upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}]}`))
		}))
		defer upstream.Close()
		router := newTLSTestRouter(t, upstream, nil)
		fallback := runtime.Connection{ID: "fb", Provider: "cpa", APIInferenceType: "responses", BaseURL: upstream.URL + "/v1", SupportsWebSearch: false}
		_, err := router.Prepare(context.Background(), fallback, runtime.Credential{APIKey: "synthetic"}, runtime.Call{
			ModelID: "gpt-5.6-luna", CallType: "text", Messages: providerMessages("", "q"),
			WebSearch: true, ProviderOptions: map[string]any{"include": []string{runtime.WebSearchIncludeResults}},
		})
		var valErr *retry.ValidationError
		if !errors.As(err, &valErr) || valErr.Field != "include" {
			t.Fatalf("ProviderOptions include bypass was not rejected: %v", err)
		}
	})

	t.Run("mid-stream read error after event and post-output SSE error never replay", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body func() io.ReadCloser
			ct   string
		}{
			{
				name: "unexpected EOF after created event on text/event-stream",
				ct:   "text/event-stream",
				body: func() io.ReadCloser {
					return &errorReadCloser{
						reader: strings.NewReader("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n"),
						err:    io.ErrUnexpectedEOF,
					}
				},
			},
			{
				name: "unexpected EOF after created event without SSE content-type",
				ct:   "text/plain",
				body: func() io.ReadCloser {
					return &errorReadCloser{
						reader: strings.NewReader("event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n"),
						err:    io.ErrUnexpectedEOF,
					}
				},
			},
			{
				name: "SSE error event after partial output delta",
				ct:   "text/event-stream",
				body: func() io.ReadCloser {
					return io.NopCloser(strings.NewReader(
						"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n" +
							"event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"status\":\"failed\",\"error\":{\"code\":\"server_error\",\"message\":\"boom\"}}}\n\n",
					))
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var dispatches atomic.Int32
				guard, err := newEndpointGuard(EndpointPolicy{PrivateAllowedHosts: []string{"fixture.invalid"}})
				if err != nil {
					t.Fatal(err)
				}
				router := &Router{
					client: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
						dispatches.Add(1)
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": {tc.ct}},
							Body:       tc.body(),
						}, nil
					})},
					guard:            guard,
					maxResponseBytes: defaultMaxResponseBytes,
				}
				conn := runtime.Connection{ID: "cpa", Provider: "cpa", APIInferenceType: "responses", BaseURL: "https://fixture.invalid/v1"}
				policy := retry.DefaultPolicy()
				policy.Backoff = retry.Backoff{}
				record, err := runtime.Execute(context.Background(), router, runtime.Call{
					ModelID: "agy/gemini-4-neon", CallType: runtime.CallTypeText, Messages: providerMessages("", "hi"), ReasoningEffort: "low",
				}, retry.Config{Policy: policy}, runtime.Invocation{
					Binding: runtime.ResolvedConnection{Connection: conn, Credential: runtime.Credential{APIKey: "synthetic"}},
					Cache:   runtime.CacheOptions{Mode: cachekey.ModeOff},
					CallID:  "call", TraceID: "trace",
				})
				if err == nil {
					t.Fatal("expected stream failure")
				}
				var uncertain runtime.UnconfirmedError
				if !errors.As(err, &uncertain) || !uncertain.InferenceUnconfirmed() {
					t.Fatalf("expected InferenceUnconfirmed error, got %T: %v", err, err)
				}
				if dispatches.Load() != 1 || len(record.Attempts) != 1 || record.Attempts[0].Retryable {
					t.Fatalf("ambiguous stream failure replayed: dispatches=%d attempts=%#v", dispatches.Load(), record.Attempts)
				}
			})
		}
	})
}
