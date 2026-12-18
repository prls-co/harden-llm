package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-535, TEST-536, TEST-538, TEST-467

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/stateful"
)

func TestGatewayCPASearchResultsMatrix(t *testing.T) {
	t.Parallel()
	const rawSentinelSnippet = "PRIVATE_RAW_SNIPPET_SENTINEL_9911"
	const rawSentinelCaption = "PRIVATE_IMAGE_CAPTION_SENTINEL_8822"
	var logBuf bytes.Buffer
	var logMu sync.Mutex
	logger := slog.New(slog.NewJSONHandler(&lockedWriter{mu: &logMu, buf: &logBuf}, &slog.HandlerOptions{Level: slog.LevelDebug}))

	var dispatches atomic.Int32
	var repairToggle atomic.Int32
	var lastIncludesMu sync.Mutex
	var seenIncludes [][]string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dispatches.Add(1)
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var includes []string
		for _, v := range asSlice(req["include"]) {
			if s, ok := v.(string); ok {
				includes = append(includes, s)
			}
		}
		lastIncludesMu.Lock()
		seenIncludes = append(seenIncludes, includes)
		lastIncludesMu.Unlock()

		hasSources := sliceHas(includes, hardenllm.WebSearchIncludeActionSources)
		hasResults := sliceHas(includes, hardenllm.WebSearchIncludeResults)
		inputStr := fmt.Sprint(req["input"])

		// Repair call after malformed structured JSON.
		if strings.Contains(inputStr, "Repair the prior response") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"completed","model":"gpt-5.6-luna","output":[{"id":"msg_fix","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"{\"url\":\"https://docs.example/repaired\"}","annotations":[]}]}],"usage":{"input_tokens":20,"output_tokens":10}}`))
			return
		}

		wsCall := map[string]any{
			"id":     "ws_cpa_1",
			"type":   "web_search_call",
			"status": "completed",
			"action": map[string]any{"type": "search", "query": "openai responses docs"},
		}
		if hasSources {
			wsCall["action"].(map[string]any)["sources"] = []any{
				map[string]any{"type": "url", "url": "https://source.example/a"},
			}
		}
		if hasResults {
			switch {
			case strings.Contains(inputStr, "case:absent"):
				// Intentionally omit results even though caller asked for it.
			case strings.Contains(inputStr, "case:empty"):
				wsCall["results"] = []any{}
			case strings.Contains(inputStr, "case:image"):
				wsCall["results"] = []any{
					map[string]any{"type": "text_result", "url": "https://raw.example/bridge", "title": "Bridge", "snippet": rawSentinelSnippet},
					map[string]any{"type": "text_result", "url": "https://raw.example/bridge", "title": "Bridge", "snippet": rawSentinelSnippet},
					map[string]any{"type": "image_result", "image_url": "https://img.example/bridge.jpg", "thumbnail_url": "https://img.example/thumb.jpg", "source_website_url": "https://page.example/bridge", "caption": rawSentinelCaption, "image_width": 1200, "image_height": 800},
				}
			default:
				wsCall["results"] = []any{
					map[string]any{"type": "text_result", "url": "https://raw.example/doc", "title": "Official Docs", "snippet": rawSentinelSnippet},
					map[string]any{"type": "text_result", "url": "https://raw.example/doc", "title": "Official Docs", "snippet": rawSentinelSnippet},
				}
			}
		}

		text := "See official docs."
		if req["text"] != nil {
			if strings.Contains(inputStr, "case:repair") && repairToggle.Add(1) == 1 {
				text = "{not-valid-json"
			} else {
				text = `{"url":"https://docs.example/api"}`
			}
		}
		annotations := []any{
			map[string]any{"type": "url_citation", "url": "https://cite.example/ref", "title": "Citation", "start_index": 4, "end_index": 12},
		}
		if req["text"] != nil {
			annotations = []any{}
		}
		respObj := map[string]any{
			"id":          "resp_cpa_1",
			"object":      "response",
			"created_at":  1700000000,
			"status":      "completed",
			"model":       "gpt-5.6-luna",
			"output_text": nil,
			"output": []any{
				map[string]any{"id": "msg_prelim", "type": "message", "status": "completed", "role": "assistant", "phase": "commentary", "content": []any{map[string]any{"type": "output_text", "text": "Searching...", "annotations": []any{}}}},
				wsCall,
				map[string]any{"id": "msg_final", "type": "message", "status": "completed", "role": "assistant", "phase": "final_answer", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": annotations}}},
			},
			"usage": map[string]any{"input_tokens": 100, "output_tokens": 25},
		}
		if req["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			rawResp, _ := json.Marshal(respObj)
			fmt.Fprintf(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_cpa_1\",\"status\":\"in_progress\",\"model\":\"gpt-5.6-luna\"}}\n\n")
			fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", rawResp)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(respObj)
	}))
	defer upstream.Close()

	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	cache := &projectionCache{records: map[string]hardenllm.CacheRecord{}}
	opts := stateful.ClientOptions{
		Connections: []hardenllm.Connection{{
			ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: upstream.URL + "/v1",
			CacheDomain: "cpa-test", APIKey: "synthetic", SupportsWebSearch: true,
		}},
		DefaultConnection: "cpa",
		Cache:             cache,
		Logger:            logger,
		EndpointPolicy: hardenllm.EndpointPolicy{
			PrivateAllowedHosts: []string{"127.0.0.1"},
			PrivateAllowlist:    []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
			TLSConfig:           &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		},
	}
	svc, err := stateful.NewService(stateful.Config{Client: opts})
	if err != nil {
		t.Fatal(err)
	}
	client, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	handler.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		handler.Handler().ServeHTTP(w, req)
		return w
	}

	t.Run("sources only, results only, both + cache isolation + duplicate canonicalization", func(t *testing.T) {
		// 1. Sources only (cached).
		w1 := post(`{"model":"gpt-5.6-luna","input":"case:matrix","tools":[{"type":"web_search"}],"include":["web_search_call.action.sources"],"harden":{"cache":"cache","diagnostics":true}}`)
		if w1.Code != 200 {
			t.Fatalf("sources-only HTTP %d: %s", w1.Code, w1.Body.String())
		}
		if err := api.Validate("Response", w1.Body.Bytes()); err != nil {
			t.Fatalf("OpenAPI validation failed: %v", err)
		}
		var r1 map[string]any
		_ = json.Unmarshal(w1.Body.Bytes(), &r1)
		ws1 := findItem(r1["output"], "web_search_call")
		if len(asSlice(ws1["action"].(map[string]any)["sources"])) != 1 || ws1["results"] != nil {
			t.Fatalf("sources-only projection wrong: %#v", ws1)
		}

		// 2. Results only must miss sources-only cache and return results without action.sources.
		before := dispatches.Load()
		w2 := post(`{"model":"gpt-5.6-luna","input":"case:matrix","tools":[{"type":"web_search"}],"include":["web_search_call.results"],"harden":{"cache":"cache","diagnostics":true}}`)
		if w2.Code != 200 || dispatches.Load() != before+1 || w2.Header().Get("Cache-Status") != "" {
			t.Fatalf("results-only should miss sources-only cache: status=%d dispatches=%d cache=%q body=%s", w2.Code, dispatches.Load()-before, w2.Header().Get("Cache-Status"), w2.Body.String())
		}
		var r2 map[string]any
		_ = json.Unmarshal(w2.Body.Bytes(), &r2)
		ws2 := findItem(r2["output"], "web_search_call")
		if _, hasSources := ws2["action"].(map[string]any)["sources"]; hasSources {
			t.Fatalf("results-only leaked action.sources: %#v", ws2)
		}
		results2 := asSlice(ws2["results"])
		if len(results2) != 1 || results2[0].(map[string]any)["type"] != "text_result" {
			t.Fatalf("results-only did not deduplicate/project text_result: %#v", ws2)
		}

		// 3. Both includes -> cache miss, then reversed + duplicate includes -> cache hit!
		before = dispatches.Load()
		w3 := post(`{"model":"gpt-5.6-luna","input":"case:matrix","tools":[{"type":"web_search"}],"include":["web_search_call.action.sources","web_search_call.results"],"harden":{"cache":"cache","diagnostics":true}}`)
		if w3.Code != 200 || dispatches.Load() != before+1 {
			t.Fatalf("both-includes failed: status=%d dispatches=%d body=%s", w3.Code, dispatches.Load()-before, w3.Body.String())
		}
		w4 := post(`{"model":"gpt-5.6-luna","input":"case:matrix","tools":[{"type":"web_search"}],"include":["web_search_call.results","web_search_call.action.sources","web_search_call.results"],"harden":{"cache":"cache","diagnostics":true}}`)
		if w4.Code != 200 || dispatches.Load() != before+1 || !strings.Contains(w4.Header().Get("Cache-Status"), "hit") {
			t.Fatalf("reordered/duplicate includes did not hit cache: status=%d dispatches=%d cache=%q", w4.Code, dispatches.Load()-before, w4.Header().Get("Cache-Status"))
		}
		var r4 map[string]any
		_ = json.Unmarshal(w4.Body.Bytes(), &r4)
		ws4 := findItem(r4["output"], "web_search_call")
		if len(asSlice(ws4["action"].(map[string]any)["sources"])) != 1 || len(asSlice(ws4["results"])) != 1 {
			t.Fatalf("cached both-includes missing sources or results: %#v", ws4)
		}
		// Harden diagnostics must never contain raw snippet.
		hardenRaw, _ := json.Marshal(r4["harden"])
		if strings.Contains(string(hardenRaw), rawSentinelSnippet) {
			t.Fatalf("raw snippet leaked into harden diagnostics: %s", hardenRaw)
		}
	})

	t.Run("absent vs empty vs image+text results and SSE streaming", func(t *testing.T) {
		wAbsent := post(`{"model":"gpt-5.6-luna","input":"case:absent","tools":[{"type":"web_search"}],"include":["web_search_call.results"]}`)
		if wAbsent.Code != 200 {
			t.Fatalf("absent HTTP %d: %s", wAbsent.Code, wAbsent.Body.String())
		}
		var rAbsent map[string]any
		_ = json.Unmarshal(wAbsent.Body.Bytes(), &rAbsent)
		wsAbsent := findItem(rAbsent["output"], "web_search_call")
		if _, present := wsAbsent["results"]; present {
			t.Fatalf("absent upstream results should not fabricate results field: %#v", wsAbsent)
		}

		wEmpty := post(`{"model":"gpt-5.6-luna","input":"case:empty","tools":[{"type":"web_search"}],"include":["web_search_call.results"]}`)
		if wEmpty.Code != 200 {
			t.Fatalf("empty HTTP %d: %s", wEmpty.Code, wEmpty.Body.String())
		}
		var rEmpty map[string]any
		_ = json.Unmarshal(wEmpty.Body.Bytes(), &rEmpty)
		wsEmpty := findItem(rEmpty["output"], "web_search_call")
		if rawResults, present := wsEmpty["results"]; !present || len(asSlice(rawResults)) != 0 {
			t.Fatalf("empty upstream results [] should project empty slice: %#v", wsEmpty)
		}

		// Image + text search with streaming SSE.
		wStream := post(`{"model":"gpt-5.6-luna","input":"case:image","stream":true,"tools":[{"type":"web_search","search_content_types":["image","text"]}],"include":["web_search_call.action.sources","web_search_call.results"]}`)
		if wStream.Code != 200 {
			t.Fatalf("stream HTTP %d: %s", wStream.Code, wStream.Body.String())
		}
		var addedWS, doneWS map[string]any
		for _, block := range strings.Split(wStream.Body.String(), "\n\n") {
			var evType, data string
			for _, line := range strings.Split(block, "\n") {
				if strings.HasPrefix(line, "event: ") {
					evType = strings.TrimPrefix(line, "event: ")
				} else if strings.HasPrefix(line, "data: ") {
					data = strings.TrimPrefix(line, "data: ")
				}
			}
			if data == "" {
				continue
			}
			var ev map[string]any
			_ = json.Unmarshal([]byte(data), &ev)
			if evType == "response.output_item.added" {
				if item, ok := ev["item"].(map[string]any); ok && item["type"] == "web_search_call" {
					addedWS = item
				}
			}
			if evType == "response.output_item.done" {
				if item, ok := ev["item"].(map[string]any); ok && item["type"] == "web_search_call" {
					doneWS = item
				}
			}
		}
		if addedWS == nil || doneWS == nil {
			t.Fatalf("missing web_search_call SSE events: body=%s", wStream.Body.String())
		}
		if _, leaked := addedWS["results"]; leaked {
			t.Fatalf("output_item.added leaked results before completion: %#v", addedWS)
		}
		if action, ok := addedWS["action"].(map[string]any); ok {
			if _, leaked := action["sources"]; leaked {
				t.Fatalf("output_item.added leaked action.sources before completion: %#v", addedWS)
			}
		}
		doneResults := asSlice(doneWS["results"])
		if len(doneResults) != 2 || doneResults[0].(map[string]any)["type"] != "text_result" || doneResults[1].(map[string]any)["type"] != "image_result" {
			t.Fatalf("output_item.done missing distinct text+image results: %#v", doneWS)
		}
	})

	t.Run("strict JSON with repair preserves web_search_call.results and httpclient decodes them", func(t *testing.T) {
		gw := httptest.NewServer(handler.Handler())
		defer gw.Close()
		cli, err := httpclient.New(httpclient.Config{BaseURL: gw.URL, APIKey: proxyTestToken})
		if err != nil {
			t.Fatal(err)
		}
		out, err := cli.Responses(context.Background(), httpclient.ResponsesInput{
			Model: "gpt-5.6-luna",
			Input: []httpclient.ResponseMessage{{Role: "user", Content: "case:repair"}},
			Text: httpclient.ResponseText{Format: httpclient.ResponseFormat{
				Type: "json_schema", Name: "doc", Strict: true,
				Schema: json.RawMessage(`{"type":"object","properties":{"url":{"type":"string"}},"required":["url"],"additionalProperties":false}`),
			}},
			Tools:   []json.RawMessage{json.RawMessage(`{"type":"web_search"}`)},
			Include: []string{hardenllm.WebSearchIncludeActionSources, hardenllm.WebSearchIncludeResults},
			Harden:  httpclient.ResponseControls{Cache: "off"},
		})
		if err != nil {
			t.Fatalf("httpclient.Responses failed: %v", err)
		}
		var ws *httpclient.ResponseOutputItem
		for i := range out.Output {
			if out.Output[i].Type == "web_search_call" {
				ws = &out.Output[i]
				break
			}
		}
		if ws == nil || ws.Action == nil || len(ws.Action.Sources) != 1 || len(ws.Results) != 1 || ws.Results[0].Type != "text_result" || ws.Results[0].URL != "https://raw.example/doc" {
			t.Fatalf("repaired structured output lost search sources/results: %#v", out.Output)
		}
	})

	// Ensure no raw provider snippet or image caption ever entered structured logs.
	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	if strings.Contains(logs, rawSentinelSnippet) || strings.Contains(logs, rawSentinelCaption) {
		t.Fatalf("raw search result data leaked into logs: %s", logs)
	}
}

func TestGatewayGemini4NeonCarbonRoutes(t *testing.T) {
	t.Parallel()
	var mode string
	var dispatches atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"agy/gemini-4-neon"},{"id":"agy/gemini-4-carbon"}]}`))
			return
		}
		dispatches.Add(1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		requested, _ := body["model"].(string)
		resolved := strings.TrimPrefix(requested, "agy/") + "-low"
		if body["stream"] != true {
			t.Errorf("CPA responses must auto-stream upstream: %#v", body)
		}
		if !reflect.DeepEqual(body["reasoning"], map[string]any{"effort": "low"}) {
			t.Errorf("reasoning.effort low was not preserved: %#v", body["reasoning"])
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if mode == "interrupted" {
			fmt.Fprintf(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_int\",\"status\":\"in_progress\",\"model\":%q}}\n\n", resolved)
			fmt.Fprintf(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
			return
		}
		text := "OK"
		if body["text"] != nil {
			text = `{"ok":true}`
		}
		fmt.Fprintf(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_g4\",\"status\":\"in_progress\",\"model\":%q}}\n\n", resolved)
		fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_g4\",\"object\":\"response\",\"created_at\":1700000000,\"status\":\"completed\",\"model\":%q,\"output\":[{\"id\":\"msg_1\",\"type\":\"message\",\"status\":\"completed\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":%q,\"annotations\":[]}]}],\"usage\":{\"input_tokens\":50,\"output_tokens\":20,\"output_tokens_details\":{\"reasoning_tokens\":12}}}}\n\n", resolved, text)
	}))
	defer upstream.Close()

	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	cache := &projectionCache{records: map[string]hardenllm.CacheRecord{}}
	opts := stateful.ClientOptions{
		Connections: []hardenllm.Connection{{
			ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: upstream.URL + "/v1",
			CacheDomain: "cpa-g4", APIKey: "synthetic", SupportsWebSearch: true,
		}},
		DefaultConnection: "cpa",
		Cache:             cache,
		EndpointPolicy: hardenllm.EndpointPolicy{
			PrivateAllowedHosts: []string{"127.0.0.1"},
			PrivateAllowlist:    []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
			TLSConfig:           &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		},
	}
	svc, err := stateful.NewService(stateful.Config{Client: opts})
	if err != nil {
		t.Fatal(err)
	}
	client, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	handler.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }

	// Verify /v1/models preserves agy/ prefixes verbatim.
	mReq := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	mReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
	mW := httptest.NewRecorder()
	handler.Handler().ServeHTTP(mW, mReq)
	if mW.Code != 200 || !strings.Contains(mW.Body.String(), `"agy/gemini-4-neon"`) || !strings.Contains(mW.Body.String(), `"agy/gemini-4-carbon"`) {
		t.Fatalf("/v1/models lost agy/ IDs: status=%d body=%s", mW.Code, mW.Body.String())
	}

	for _, tc := range []struct {
		requested, resolved string
	}{
		{"agy/gemini-4-neon", "gemini-4-neon-low"},
		{"agy/gemini-4-carbon", "gemini-4-carbon-low"},
	} {
		t.Run(tc.requested, func(t *testing.T) {
			mode = "ok"
			body := fmt.Sprintf(`{"model":%q,"input":"ping","reasoning":{"effort":"low"},"text":{"format":{"type":"json_schema","name":"check","strict":true,"schema":{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}}},"harden":{"cache":"cache","diagnostics":true}}`, tc.requested)
			before := dispatches.Load()
			for i := 0; i < 2; i++ {
				req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+proxyTestToken)
				w := httptest.NewRecorder()
				handler.Handler().ServeHTTP(w, req)
				if w.Code != 200 {
					t.Fatalf("call %d HTTP %d: %s", i, w.Code, w.Body.String())
				}
				var resp map[string]any
				_ = json.Unmarshal(w.Body.Bytes(), &resp)
				if resp["model"] != tc.resolved {
					t.Fatalf("call %d top-level model = %v, want %q", i, resp["model"], tc.resolved)
				}
				hardenObj := resp["harden"].(map[string]any)
				selected := hardenObj["selected_target"].(map[string]any)
				if selected["modelId"] != tc.requested {
					t.Fatalf("call %d selected_target.modelId = %v, want %q", i, selected["modelId"], tc.requested)
				}
			}
			if dispatches.Load() != before+1 {
				t.Fatalf("second identical call missed cache: dispatches=%d", dispatches.Load()-before)
			}

			// Interrupted stream must not replay and must return x-should-retry: false.
			mode = "interrupted"
			before = dispatches.Load()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(fmt.Sprintf(`{"model":%q,"input":"interrupted","reasoning":{"effort":"low"},"harden":{"cache":"off"}}`, tc.requested)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+proxyTestToken)
			w := httptest.NewRecorder()
			handler.Handler().ServeHTTP(w, req)
			if w.Code != 502 || w.Header().Get("x-should-retry") != "false" || dispatches.Load() != before+1 {
				t.Fatalf("interrupted stream replayed or omitted x-should-retry: status=%d hdr=%v dispatches=%d body=%s", w.Code, w.Header(), dispatches.Load()-before, w.Body.String())
			}

			// Downstream stream: true delivers valid OpenAPI response.completed SSE preserving model/usage.
			mode = "ok"
			sReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(fmt.Sprintf(`{"model":%q,"input":"stream-check","stream":true,"reasoning":{"effort":"low"},"harden":{"cache":"off","diagnostics":true}}`, tc.requested)))
			sReq.Header.Set("Content-Type", "application/json")
			sReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
			sW := httptest.NewRecorder()
			handler.Handler().ServeHTTP(sW, sReq)
			if sW.Code != 200 || !strings.Contains(sW.Header().Get("Content-Type"), "text/event-stream") || !strings.Contains(sW.Body.String(), `"type":"response.completed"`) {
				t.Fatalf("downstream SSE failed for %s: status=%d hdr=%v body=%s", tc.requested, sW.Code, sW.Header(), sW.Body.String())
			}
		})
	}
}

func TestGatewayBatchRejectsInclude(t *testing.T) {
	t.Parallel()
	apiServer := &API{jobs: &jobFixture{}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", strings.NewReader(`{"items":[{"custom_id":"one","request":{"model":"gpt-6-luna","input":"hi","reasoning":{"effort":"low"},"include":["web_search_call.results"]}}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "batch-include-reject-1")
	apiServer.createJob(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"param":"include"`) {
		t.Fatalf("batch route accepted include: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestGatewayCPARetryAfterAndAuthUnavailableHeaders(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "1")
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":"auth_unavailable","type":"server_error","message":"cooldown"}}`))
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"code":"rate_limit_exceeded","type":"rate_limit_error","message":"quota"}}`))
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	svc, err := stateful.NewService(stateful.Config{
		Client: stateful.ClientOptions{
			Connections: []hardenllm.Connection{{
				ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: upstream.URL + "/v1",
				CacheDomain: "cpa-err", APIKey: "synthetic",
			}},
			DefaultConnection: "cpa",
			EndpointPolicy: hardenllm.EndpointPolicy{
				PrivateAllowedHosts: []string{"127.0.0.1"},
				PrivateAllowlist:    []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
				TLSConfig:           &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		wantStatus int
		wantCode   string
	}{
		{http.StatusBadGateway, "auth_unavailable"},
		{http.StatusTooManyRequests, "rate_limit_exceeded"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.6-luna","input":"hi","harden":{"cache":"off","timeout_ms":5000,"recovery":{"maxAttempts":1,"retryOn":[],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		handler.Handler().ServeHTTP(w, req)
		if w.Code != tc.wantStatus || w.Header().Get("Retry-After") != "1" || !strings.Contains(w.Body.String(), `"code":"`+tc.wantCode+`"`) {
			t.Fatalf("status=%d retry-after=%q body=%s, want status=%d code=%q", w.Code, w.Header().Get("Retry-After"), w.Body.String(), tc.wantStatus, tc.wantCode)
		}
	}
	// Deadline-clipped retry must not wait past timeout_ms.
	start := time.Now()
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.6-luna","input":"hi","harden":{"cache":"off","timeout_ms":200,"recovery":{"maxAttempts":3,"retryOn":["rate_limit","server_error"],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+proxyTestToken)
	w := httptest.NewRecorder()
	handler.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusGatewayTimeout || time.Since(start) >= 900*time.Millisecond {
		t.Fatalf("deadline-clipped retry waited too long or wrong status: status=%d elapsed=%v body=%s", w.Code, time.Since(start), w.Body.String())
	}

	// Non-admission policy refusals (503 auth_unavailable without Retry-After, 429 insufficient_quota) fail fast without retry loops.
	for _, tc := range []struct {
		name       string
		status     int
		code       string
		wantStatus int
	}{
		{"503 auth_unavailable without retry-after", http.StatusServiceUnavailable, "auth_unavailable", http.StatusBadGateway},
		{"429 insufficient_quota", http.StatusTooManyRequests, "insufficient_quota", http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var policyCalls atomic.Int32
			pUp := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				policyCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"error":{"code":%q,"message":"blocked"}}`, tc.code)
			}))
			defer pUp.Close()
			pRoots := x509.NewCertPool()
			pRoots.AddCert(pUp.Certificate())
			pSvc, err := stateful.NewService(stateful.Config{
				Client: stateful.ClientOptions{
					Connections:       []hardenllm.Connection{{ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: pUp.URL + "/v1", CacheDomain: "cpa-policy", APIKey: "synthetic"}},
					DefaultConnection: "cpa",
					EndpointPolicy: hardenllm.EndpointPolicy{
						PrivateAllowedHosts: []string{"127.0.0.1"},
						PrivateAllowlist:    []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
						TLSConfig:           &tls.Config{RootCAs: pRoots, MinVersion: tls.VersionTLS12},
					},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			pHandler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: pSvc})
			if err != nil {
				t.Fatal(err)
			}
			pReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"gpt-5.6-luna","input":"hi","harden":{"cache":"off","timeout_ms":5000,"recovery":{"maxAttempts":3,"retryOn":["rate_limit","server_error"],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}}}`))
			pReq.Header.Set("Content-Type", "application/json")
			pReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
			pW := httptest.NewRecorder()
			pHandler.Handler().ServeHTTP(pW, pReq)
			if pW.Code != tc.wantStatus || policyCalls.Load() != 1 || !strings.Contains(pW.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("policy refusal retried or wrong status: status=%d calls=%d body=%s", pW.Code, policyCalls.Load(), pW.Body.String())
			}
		})
	}
}

func TestReferenceRunWebSearchResultsProjection(t *testing.T) {
	t.Parallel()
	var lastInclude []any
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		lastInclude = asSlice(req["include"])
		w.Header().Set("Content-Type", "text/event-stream")
		resp := map[string]any{
			"id": "resp_ref_search", "object": "response", "created_at": 1700000000, "status": "completed", "model": "gpt-5.6-luna",
			"output": []any{
				map[string]any{
					"id": "ws_1", "type": "web_search_call", "status": "completed",
					"action": map[string]any{"type": "search", "query": "docs", "sources": []any{map[string]any{"type": "url", "url": "https://sources.example/s"}}},
					"results": []any{
						map[string]any{"type": "text_result", "url": "https://text.example/doc", "title": "Docs", "snippet": "Bounded snippet"},
						map[string]any{"type": "image_result", "image_url": "https://img.example/a.png", "caption": "Diagram", "image_width": 800, "image_height": 600},
					},
				},
				map[string]any{
					"id": "msg_1", "type": "message", "status": "completed", "role": "assistant",
					"content": []any{map[string]any{
						"type": "output_text", "text": "See docs.",
						"annotations": []any{map[string]any{"type": "url_citation", "url": "https://cite.example/c", "title": "Cite", "start_index": 4, "end_index": 8}},
					}},
				},
			},
			"usage": map[string]any{"input_tokens": 50, "output_tokens": 10},
		}
		ev, _ := json.Marshal(map[string]any{"type": "response.completed", "response": resp})
		_, _ = w.Write([]byte("event: response.completed\ndata: " + string(ev) + "\n\n"))
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	preset := stateful.Preset{
		Name: "CPA Search Preset",
		Definition: json.RawMessage(fmt.Sprintf(`{
			"schemaVersion":4,"provider":"cpa","apiInferenceType":"responses","baseUrl":%q,"modelId":"gpt-5.6-luna",
			"pricing":{},"supportsTemperature":false,"supportsContractedStructuredOutput":true,"tokensParam":null,"responsesTokensParam":"max_output_tokens",
			"defaultOptions":{"stream":true},"supportsWebSearch":true,
			"recoveryPolicy":{"maxAttempts":1,"retryOn":[],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}
		}`, upstream.URL+"/v1")),
		Inputs:  json.RawMessage(`{"modelId":"gpt-5.6-luna","callType":"text","userPrompt":"hi"}`),
		Binding: stateful.ProfileCredentialBinding{Source: "deployment", DeploymentUpstreamID: "cpa"},
	}
	svc, err := stateful.NewService(stateful.Config{
		Presets: stateful.Catalog{"CPA Search Preset": preset},
		Client: stateful.ClientOptions{
			Connections:       []hardenllm.Connection{{ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: upstream.URL + "/v1", CacheDomain: "ref-search", APIKey: "synthetic", SupportsWebSearch: true}},
			DefaultConnection: "cpa",
			EndpointPolicy: hardenllm.EndpointPolicy{
				PrivateAllowedHosts: []string{"127.0.0.1"},
				PrivateAllowlist:    []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
				TLSConfig:           &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	postRun := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/run", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		handler.Handler().ServeHTTP(w, req)
		return w
	}

	// Default run omits raw results and validates strictly against RunEnvelope.
	wDefault := postRun(`{"profileId":"CPA Search Preset","userPrompt":"hi","callType":"text","webSearch":true,"cacheMode":"off","recoveryPolicy":{"maxAttempts":1,"retryOn":[],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}}`)
	if wDefault.Code != http.StatusOK {
		t.Fatalf("default run HTTP %d: %s", wDefault.Code, wDefault.Body.String())
	}
	if err := api.Validate("RunEnvelope", wDefault.Body.Bytes()); err != nil {
		t.Fatalf("default RunEnvelope invalid: %v", err)
	}
	if strings.Contains(wDefault.Body.String(), `"Bounded snippet"`) || strings.Contains(wDefault.Body.String(), `"hasResults"`) {
		t.Fatalf("default run leaked results or hasResults: %s", wDefault.Body.String())
	}

	// Opt-in webSearchInclude retains bounded text_result & image_result and stays OpenAPI valid.
	wOptIn := postRun(`{"profileId":"CPA Search Preset","userPrompt":"hi","callType":"text","webSearch":true,"webSearchInclude":["web_search_call.action.sources","web_search_call.results"],"cacheMode":"off","recoveryPolicy":{"maxAttempts":1,"retryOn":[],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}}`)
	if wOptIn.Code != http.StatusOK {
		t.Fatalf("opt-in run HTTP %d: %s", wOptIn.Code, wOptIn.Body.String())
	}
	if err := api.Validate("RunEnvelope", wOptIn.Body.Bytes()); err != nil {
		t.Fatalf("opt-in RunEnvelope invalid: %v\nbody=%s", err, wOptIn.Body.String())
	}
	if len(lastInclude) != 2 || lastInclude[0] != "web_search_call.action.sources" || lastInclude[1] != "web_search_call.results" {
		t.Fatalf("upstream include unexpected: %#v", lastInclude)
	}
	if !strings.Contains(wOptIn.Body.String(), `"Bounded snippet"`) || !strings.Contains(wOptIn.Body.String(), `"imageUrl":"https://img.example/a.png"`) || strings.Contains(wOptIn.Body.String(), `"hasResults"`) {
		t.Fatalf("opt-in run missing results or leaked hasResults: %s", wOptIn.Body.String())
	}

	// webSearchInclude without webSearch enabled is rejected with HTTP 400.
	wBad := postRun(`{"profileId":"CPA Search Preset","userPrompt":"hi","callType":"text","webSearch":false,"webSearchInclude":["web_search_call.results"],"cacheMode":"off","recoveryPolicy":{"maxAttempts":1,"retryOn":[],"jsonRepair":null,"rerun":null,"backoff":{"baseDelayMs":0,"maxDelayMs":0}}}`)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when webSearch is false, got %d: %s", wBad.Code, wBad.Body.String())
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func sliceHas(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

func findItem(output any, kind string) map[string]any {
	for _, raw := range asSlice(output) {
		if m, ok := raw.(map[string]any); ok && m["type"] == kind {
			return m
		}
	}
	return nil
}
