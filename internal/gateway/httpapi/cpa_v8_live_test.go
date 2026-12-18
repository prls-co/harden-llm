//go:build live

package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-547
// Explicitly authorized live qualification tests for issues #194 and #195.
// Never executed by make test-fast, make verify, or make test-release.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/stateful"
)

func liveCPAGateway(t *testing.T) *API {
	t.Helper()
	key := strings.TrimSpace(os.Getenv("CPA_API_KEY"))
	if key == "" {
		t.Fatal("CPA_API_KEY is required")
	}
	base := strings.TrimSpace(os.Getenv("CPA_BASE_URL"))
	if base == "" {
		base = "https://cpa.prls.co/v1"
	}
	opts := stateful.ClientOptions{
		Connections: []hardenllm.Connection{{
			ID: "cpa", Provider: "cpa", Protocol: "responses", BaseURL: base,
			CacheDomain: "live-cpa-v8", APIKey: key, SupportsWebSearch: true,
		}},
		DefaultConnection: "cpa",
	}
	svc, err := stateful.NewService(stateful.Config{Client: opts})
	if err != nil {
		t.Fatalf("service init failed: %v", err)
	}
	client, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatalf("client init failed: %v", err)
	}
	handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc})
	if err != nil {
		t.Fatalf("httpapi init failed: %v", err)
	}
	handler.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
	return handler
}

func singleAttemptControls(timeoutMS int) map[string]any {
	return map[string]any{
		"cache":       "off",
		"timeout_ms":  timeoutMS,
		"diagnostics": true,
		"recovery": map[string]any{
			"maxAttempts": 1,
			"retryOn":     []string{},
			"jsonRepair":  nil,
			"rerun":       nil,
			"backoff":     map[string]any{"baseDelayMs": 0, "maxDelayMs": 0},
		},
	}
}

func summarizeLiveResponse(body []byte) map[string]any {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return map[string]any{"decodeError": true}
	}
	summary := map[string]any{
		"status": parsed["status"],
		"model":  parsed["model"],
		"usage":  parsed["usage"],
	}
	if errObj, ok := parsed["error"].(map[string]any); ok {
		summary["errorCode"] = errObj["code"]
		summary["errorType"] = errObj["type"]
		summary["errorParam"] = errObj["param"]
	}
	if hardenObj, ok := parsed["harden"].(map[string]any); ok {
		if sel, ok := hardenObj["selected_target"].(map[string]any); ok {
			summary["requestedModel"] = sel["modelId"]
		}
		if diag, ok := hardenObj["diagnostics"].(map[string]any); ok {
			summary["attemptsUsed"] = diag["attemptsUsed"]
			summary["stopReason"] = diag["stopReason"]
		}
		if search, ok := hardenObj["search"].(map[string]any); ok {
			summary["hardenSearch"] = search
		}
	}
	var searchCalls, completedCalls, sources, callsWithResults, textResults, imageResults, citations int
	for _, rawItem := range asSlice(parsed["output"]) {
		item, _ := rawItem.(map[string]any)
		switch item["type"] {
		case "web_search_call":
			searchCalls++
			if item["status"] == "completed" {
				completedCalls++
			}
			if action, ok := item["action"].(map[string]any); ok {
				sources += len(asSlice(action["sources"]))
			}
			if rawResults, present := item["results"]; present {
				callsWithResults++
				for _, rRaw := range asSlice(rawResults) {
					r, _ := rRaw.(map[string]any)
					switch r["type"] {
					case "text_result":
						textResults++
					case "image_result":
						imageResults++
					}
				}
			}
		case "message":
			for _, pRaw := range asSlice(item["content"]) {
				p, _ := pRaw.(map[string]any)
				for _, aRaw := range asSlice(p["annotations"]) {
					a, _ := aRaw.(map[string]any)
					if a["type"] == "url_citation" {
						citations++
					}
				}
			}
		}
	}
	summary["searchCalls"] = searchCalls
	summary["completedSearchCalls"] = completedCalls
	summary["urlSources"] = sources
	summary["callsWithResultsField"] = callsWithResults
	summary["textResults"] = textResults
	summary["imageResults"] = imageResults
	summary["urlCitations"] = citations
	return summary
}

func TestLiveCPAv8127SearchAndModels(t *testing.T) {
	if os.Getenv("HLLM_CPA_V8_CONFIRMED") != "yes" {
		t.Skip("explicit HLLM_CPA_V8_CONFIRMED=yes required")
	}
	gw := liveCPAGateway(t)
	h := gw.Handler()

	// 1. /v1/models check + diff against shipped CPA presets + Claude OAuth status.
	mReq := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	mReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
	mW := httptest.NewRecorder()
	h.ServeHTTP(mW, mReq)
	if mW.Code != http.StatusOK {
		t.Fatalf("/v1/models HTTP %d", mW.Code)
	}
	var mDoc struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(mW.Body.Bytes(), &mDoc); err != nil {
		t.Fatalf("decode /v1/models: %v", err)
	}
	advertised := make([]string, 0, len(mDoc.Data))
	claudeModels := []string{}
	for _, m := range mDoc.Data {
		advertised = append(advertised, m.ID)
		if strings.Contains(strings.ToLower(m.ID), "claude") {
			claudeModels = append(claudeModels, m.ID)
		}
	}
	slices.Sort(advertised)
	presets, err := stateful.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	advertisedSet := map[string]bool{}
	for _, id := range advertised {
		advertisedSet[id] = true
	}
	var presetPresent, presetMissing []string
	for name, snap := range presets {
		var def stateful.Profile
		_ = json.Unmarshal(snap.Definition, &def)
		if def.Provider != "cpa" {
			continue
		}
		label := name + " (" + def.ModelID + ")"
		if advertisedSet[def.ModelID] {
			presetPresent = append(presetPresent, label)
		} else {
			presetMissing = append(presetMissing, label)
		}
	}
	slices.Sort(presetPresent)
	slices.Sort(presetMissing)

	cases := []struct {
		name    string
		payload map[string]any
		stream  bool
	}{
		{
			name: "sources-only",
			payload: map[string]any{
				"model": "gpt-5.6-luna", "reasoning": map[string]any{"effort": "low"},
				"input":       "Search the web for the official OpenAI Responses API documentation. Briefly describe it and cite the source.",
				"tools":       []any{map[string]any{"type": "web_search"}},
				"tool_choice": map[string]any{"type": "web_search"},
				"include":     []string{"web_search_call.action.sources"},
				"harden":      singleAttemptControls(30000),
			},
		},
		{
			name: "results-only",
			payload: map[string]any{
				"model": "gpt-5.6-luna", "reasoning": map[string]any{"effort": "low"},
				"input":       "Use web search to find the official OpenAI Responses API documentation and return its URL.",
				"tools":       []any{map[string]any{"type": "web_search"}},
				"tool_choice": map[string]any{"type": "web_search"},
				"include":     []string{"web_search_call.results"},
				"harden":      singleAttemptControls(30000),
			},
		},
		{
			name: "both-includes-strict-json",
			payload: map[string]any{
				"model": "gpt-5.6-luna", "reasoning": map[string]any{"effort": "low"},
				"input":       "Search the web for the official OpenAI Responses API documentation. Return its official URL and a short description.",
				"tools":       []any{map[string]any{"type": "web_search"}},
				"tool_choice": map[string]any{"type": "web_search"},
				"include":     []string{"web_search_call.action.sources", "web_search_call.results"},
				"text": map[string]any{"format": map[string]any{
					"type": "json_schema", "name": "official_source", "strict": true,
					"schema": map[string]any{
						"type": "object", "additionalProperties": false,
						"properties": map[string]any{"url": map[string]any{"type": "string"}, "description": map[string]any{"type": "string"}},
						"required":   []string{"url", "description"},
					},
				}},
				"harden": singleAttemptControls(30000),
			},
		},
		{
			name: "image-and-text-search-results",
			payload: map[string]any{
				"model": "gpt-5.6-luna", "reasoning": map[string]any{"effort": "low"},
				"input": "Use web search to find one photograph of the Golden Gate Bridge. Give a short description of the image and its source.",
				"tools": []any{map[string]any{
					"type": "web_search", "search_content_types": []string{"image", "text"},
					"image_settings": map[string]any{"max_results": 1, "caption": true},
				}},
				"tool_choice": map[string]any{"type": "web_search"},
				"include":     []string{"web_search_call.results"},
				"harden":      singleAttemptControls(30000),
			},
		},
		{
			name:   "stream-both-includes",
			stream: true,
			payload: map[string]any{
				"model": "gpt-5.6-luna", "stream": true, "reasoning": map[string]any{"effort": "low"},
				"input":       "Search the web for the official Go documentation URL and state it in one sentence.",
				"tools":       []any{map[string]any{"type": "web_search"}},
				"tool_choice": map[string]any{"type": "web_search"},
				"include":     []string{"web_search_call.action.sources", "web_search_call.results"},
				"harden":      singleAttemptControls(30000),
			},
		},
	}

	results := make([]map[string]any, 0, len(cases))
	for _, tc := range cases {
		rawReq, _ := json.Marshal(tc.payload)
		started := time.Now()
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(rawReq)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		elapsed := time.Since(started).Milliseconds()

		row := map[string]any{"name": tc.name, "httpStatus": w.Code, "durationMs": elapsed}
		if tc.stream && w.Code == http.StatusOK {
			var finalBytes []byte
			var addedHasResults, addedHasSources, sawDone bool
			for _, block := range strings.Split(w.Body.String(), "\n\n") {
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
						_, addedHasResults = item["results"]
						if a, ok := item["action"].(map[string]any); ok {
							_, addedHasSources = a["sources"]
						}
					}
				}
				if evType == "response.output_item.done" {
					if item, ok := ev["item"].(map[string]any); ok && item["type"] == "web_search_call" {
						sawDone = true
					}
				}
				if evType == "response.completed" {
					finalBytes, _ = json.Marshal(ev["response"])
				}
			}
			row["sseAddedLeakedResults"] = addedHasResults
			row["sseAddedLeakedSources"] = addedHasSources
			row["sseSawSearchDone"] = sawDone
			if len(finalBytes) > 0 {
				row["summary"] = summarizeLiveResponse(finalBytes)
				row["openAPIValid"] = api.Validate("Response", finalBytes) == nil
			}
		} else {
			row["summary"] = summarizeLiveResponse(w.Body.Bytes())
			if w.Code == http.StatusOK {
				row["openAPIValid"] = api.Validate("Response", w.Body.Bytes()) == nil
			}
		}
		results = append(results, row)
	}

	// Bounded client cancellation test before completion: cancel request context after 500ms on a high-effort prompt.
	cancelStarted := time.Now()
	cancelCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	cancelReqBody, _ := json.Marshal(map[string]any{
		"model": "gpt-5.6-luna", "reasoning": map[string]any{"effort": "xhigh"},
		"input":  "Write a 400-word explanation of deterministic concurrency testing in Go.",
		"harden": singleAttemptControls(20000),
	})
	cReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(cancelReqBody))).WithContext(cancelCtx)
	cReq.Header.Set("Content-Type", "application/json")
	cReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
	cW := httptest.NewRecorder()
	h.ServeHTTP(cW, cReq)
	results = append(results, map[string]any{
		"name":         "client-cancel-in-flight",
		"httpStatus":   cW.Code,
		"durationMs":   time.Since(cancelStarted).Milliseconds(),
		"xShouldRetry": cW.Header().Get("x-should-retry"),
		"summary":      summarizeLiveResponse(cW.Body.Bytes()),
	})

	report := map[string]any{
		"observedAt":        time.Now().UTC().Format(time.RFC3339),
		"advertisedCount":   len(advertised),
		"advertisedModels":  advertised,
		"claudeModels":      claudeModels,
		"cpaPresetsPresent": presetPresent,
		"cpaPresetsMissing": presetMissing,
		"cases":             results,
	}
	encoded, _ := json.MarshalIndent(report, "", "  ")
	t.Log("\n" + string(encoded))
	if outPath := os.Getenv("HLLM_CPA_V8_REPORT"); outPath != "" {
		if _, err := os.Stat(outPath); err == nil {
			t.Fatalf("refusing to overwrite existing report path %s", outPath)
		}
		if err := os.WriteFile(outPath, append(encoded, '\n'), 0o600); err != nil {
			t.Fatalf("write report: %v", err)
		}
	}
}

func TestLiveCPAGemini4NeonCarbon(t *testing.T) {
	if os.Getenv("HLLM_CPA_GEMINI4_CONFIRMED") != "yes" {
		t.Skip("explicit HLLM_CPA_GEMINI4_CONFIRMED=yes required")
	}
	gw := liveCPAGateway(t)
	h := gw.Handler()

	models := []string{"agy/gemini-4-neon", "agy/gemini-4-carbon"}
	rows := []map[string]any{}
	for _, model := range models {
		for _, mode := range []string{"text", "structured"} {
			payload := map[string]any{
				"model":     model,
				"reasoning": map[string]any{"effort": "low"},
				"input":     "Reply with exactly OK.",
				"harden":    singleAttemptControls(30000),
			}
			if mode == "structured" {
				payload["input"] = "Return a JSON object with status set to ok."
				payload["text"] = map[string]any{"format": map[string]any{
					"type": "json_schema", "name": "probe", "strict": true,
					"schema": map[string]any{
						"type": "object", "additionalProperties": false,
						"properties": map[string]any{"status": map[string]any{"type": "string"}},
						"required":   []string{"status"},
					},
				}}
			}
			rawReq, _ := json.Marshal(payload)
			started := time.Now()
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(rawReq)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+proxyTestToken)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			elapsed := time.Since(started).Milliseconds()

			row := map[string]any{
				"requestedModel": model,
				"mode":           mode,
				"httpStatus":     w.Code,
				"durationMs":     elapsed,
				"xShouldRetry":   w.Header().Get("x-should-retry"),
				"summary":        summarizeLiveResponse(w.Body.Bytes()),
			}
			if w.Code == http.StatusOK {
				row["openAPIValid"] = api.Validate("Response", w.Body.Bytes()) == nil
			}
			rows = append(rows, row)
		}
	}
	encoded, _ := json.MarshalIndent(map[string]any{
		"observedAt": time.Now().UTC().Format(time.RFC3339),
		"cases":      rows,
	}, "", "  ")
	t.Log("\n" + string(encoded))
	if outPath := os.Getenv("HLLM_CPA_GEMINI4_REPORT"); outPath != "" {
		if _, err := os.Stat(outPath); err == nil {
			t.Fatalf("refusing to overwrite existing report path %s", outPath)
		}
		if err := os.WriteFile(outPath, append(encoded, '\n'), 0o600); err != nil {
			t.Fatalf("write report: %v", err)
		}
	}
}
