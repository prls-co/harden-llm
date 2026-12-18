package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-536

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/stateful"
)

type projectionCache struct {
	mu      sync.Mutex
	records map[string]hardenllm.CacheRecord
}

func (c *projectionCache) Get(_ context.Context, key string) (hardenllm.CacheRecord, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.records[key]
	return v, ok, nil
}
func (c *projectionCache) Set(_ context.Context, key string, v hardenllm.CacheRecord) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records[key] = v
	return nil
}
func (c *projectionCache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.records, key)
	return nil
}

func TestResponsesSearchProjection(t *testing.T) {
	t.Run("multipart_size_bound", testSearchMultipartSizeBound)
	fixture, err := os.ReadFile("../../providers/testdata/web_search/openai_responses.json")
	if err != nil {
		t.Fatal(err)
	}
	var native map[string]json.RawMessage
	if err := json.Unmarshal(fixture, &native); err != nil {
		t.Fatal(err)
	}
	native["output_text"] = json.RawMessage(`"Searching...Alpha café 🚲 beta."`)
	fixture, err = json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	structured, err := os.ReadFile("../../providers/testdata/web_search/openai_structured.json")
	if err != nil {
		t.Fatal(err)
	}
	edge, err := os.ReadFile("../../providers/testdata/web_search/openai_edge.json")
	if err != nil {
		t.Fatal(err)
	}
	// The original edge fixture ends in a completed search. Add a final answer
	// for the successful projection while keeping all original search actions.
	var answeredEdge map[string]any
	if err := json.Unmarshal(edge, &answeredEdge); err != nil {
		t.Fatal(err)
	}
	answeredEdge["output"] = append(answeredEdge["output"].([]any), map[string]any{"type": "message", "phase": "final_answer",
		"content": []any{map[string]any{"type": "output_text", "text": "Final answer"}}})
	gemini, err := os.ReadFile("../../providers/testdata/web_search/gemini.json")
	if err != nil {
		t.Fatal(err)
	}
	var dispatches atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dispatches.Add(1)
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, ":generateContent") {
			_, _ = w.Write(gemini)
			return
		}
		if strings.Contains(fmt.Sprint(input["input"]), "unanswered edge") {
			_, _ = w.Write(edge)
			return
		}
		if strings.Contains(fmt.Sprint(input["input"]), "edge request") {
			_ = json.NewEncoder(w).Encode(answeredEdge)
			return
		}
		if input["text"] != nil {
			_, _ = w.Write(structured)
			return
		}
		w.Write(fixture)
	}))
	defer upstream.Close()
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	clientOptions := stateful.ClientOptions{Connections: []hardenllm.Connection{{ID: "native", Provider: "openai", Protocol: "responses", BaseURL: upstream.URL + "/v1", CacheDomain: "test", APIKey: "synthetic", SupportsWebSearch: true}, {ID: "gemini", Provider: "google", Protocol: "gemini-generate-content", BaseURL: upstream.URL, CacheDomain: "gemini", APIKey: "synthetic", SupportsWebSearch: true}}, DefaultConnection: "native", EndpointPolicy: hardenllm.EndpointPolicy{PrivateAllowedHosts: []string{"127.0.0.1"}, PrivateAllowlist: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, TLSConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	svc, err := stateful.NewService(stateful.Config{Client: clientOptions})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc})
	if err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		t.Run(fmt.Sprintf("include=%v", include), func(t *testing.T) {
			body := `{"model":"fixture","input":"hello","tools":[{"type":"web_search"}]`
			if include {
				body += `,"include":["web_search_call.action.sources"]`
			}
			body += `}`
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+proxyTestToken)
			w := httptest.NewRecorder()
			handler.Handler().ServeHTTP(w, req)
			if w.Code != 200 {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if err := api.Validate("Response", w.Body.Bytes()); err != nil {
				t.Fatalf("public response violates OpenAPI: %v", err)
			}
			var result map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result["output_text"] != "Alpha café 🚲 beta." {
				t.Fatalf("aggregate text includes a preliminary search message: %q", result["output_text"])
			}
			items, ok := result["output"].([]any)
			if !ok || len(items) != 3 {
				t.Fatalf("search calls missing: %#v", result["output"])
			}
			first := items[0].(map[string]any)
			second := items[1].(map[string]any)
			if first["id"] != "ws_a1" || second["id"] != "ws_b2" {
				t.Fatalf("search call identity/order lost: %#v", items)
			}
			action := first["action"].(map[string]any)
			_, hasSources := action["sources"]
			if hasSources != include {
				t.Fatalf("source inclusion mismatch: %#v", action)
			}
			msg := items[2].(map[string]any)
			parts := msg["content"].([]any)
			annotations := parts[0].(map[string]any)["annotations"].([]any)
			if len(annotations) != 2 {
				t.Fatalf("citations lost: %#v", annotations)
			}
			streamBody := strings.TrimSuffix(body, "}") + `,"stream":true}`
			streamReq := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(streamBody))
			streamReq.Header.Set("Content-Type", "application/json")
			streamReq.Header.Set("Authorization", "Bearer "+proxyTestToken)
			stream := httptest.NewRecorder()
			handler.Handler().ServeHTTP(stream, streamReq)
			if stream.Code != 200 {
				t.Fatalf("stream status=%d body=%s", stream.Code, stream.Body.String())
			}
			var completed map[string]any
			var finished []any
			var names []string
			seq := 0
			for _, line := range strings.Split(stream.Body.String(), "\n") {
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				var event map[string]any
				if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
					t.Fatal(err)
				}
				if event["sequence_number"] != float64(seq) {
					t.Fatalf("bad event sequence: %#v", event)
				}
				seq++
				name, _ := event["type"].(string)
				names = append(names, name)
				if name == "response.output_item.done" {
					finished = append(finished, event["item"])
				}
				if strings.HasPrefix(name, "response.output_text.") || name == "response.content_part.added" || name == "response.content_part.done" {
					if event["item_id"] == nil {
						t.Fatalf("missing item_id: %#v", event)
					}
				}
				if name == "response.completed" {
					completed, _ = event["response"].(map[string]any)
				}
			}
			if completed == nil || completed["output_text"] != result["output_text"] || !reflect.DeepEqual(finished, completed["output"]) {
				t.Fatalf("stream output disagrees with completed response: %v / %#v", names, completed)
			}
			joined := strings.Join(names, ",")
			if !strings.Contains(joined, "response.web_search_call.in_progress,response.web_search_call.searching,response.web_search_call.completed") || !strings.Contains(joined, "response.output_text.annotation.added") {
				t.Fatalf("missing search or citation events: %v", names)
			}
		})
	}
	t.Run("edge calls", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"fixture","input":"edge request","tools":[{"type":"web_search"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		handler.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		items := body["output"].([]any)
		if len(items) != 4 || items[0].(map[string]any)["id"] != "ws_empty" || items[1].(map[string]any)["id"] != "ws_cancelled" || items[2].(map[string]any)["id"] != "ws_find" || items[3].(map[string]any)["type"] != "message" {
			t.Fatalf("edge ordering changed: %#v", items)
		}
		if _, ok := items[0].(map[string]any)["action"]; ok {
			t.Fatal("unreported action invented")
		}
	})
	t.Run("unanswered edge returns typed failure", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"fixture","input":"unanswered edge","tools":[{"type":"web_search"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		handler.Handler().ServeHTTP(w, req)
		var body struct{ Error struct{ Code string } }
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusBadGateway || body.Error.Code != "empty_response" {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	})
	t.Run("Gemini generated IDs", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"model":"fixture","input":"hello","tools":[{"type":"web_search"}],"harden":{"upstream":"gemini"}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+proxyTestToken)
		w := httptest.NewRecorder()
		handler.Handler().ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		var body map[string]any
		json.Unmarshal(w.Body.Bytes(), &body)
		items := body["output"].([]any)
		if len(items) != 3 {
			t.Fatalf("items=%#v", items)
		}
		callID := strings.TrimPrefix(items[2].(map[string]any)["id"].(string), "msg_")
		if items[0].(map[string]any)["id"] != "ws_"+callID+"_0" || items[1].(map[string]any)["id"] != "ws_"+callID+"_1" {
			t.Fatalf("generated IDs incorrect: %#v", items)
		}
	})
	t.Run("typed structured client", func(t *testing.T) {
		proxy := httptest.NewServer(handler.Handler())
		defer proxy.Close()
		client, err := httpclient.New(httpclient.Config{BaseURL: proxy.URL, APIKey: proxyTestToken, HTTPClient: proxy.Client()})
		if err != nil {
			t.Fatal(err)
		}
		input := httpclient.ResponsesInput{Model: "fixture", Input: []httpclient.ResponseMessage{{Role: "user", Content: "hello"}}, Text: httpclient.ResponseText{Format: httpclient.ResponseFormat{Type: "json_schema", Name: "answer", Strict: true, Schema: json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"},"n":{"type":"integer"}},"required":["answer","n"],"additionalProperties":false}`)}}, Tools: []json.RawMessage{json.RawMessage(`{"type":"web_search"}`)}, Include: []string{"web_search_call.action.sources"}}
		result, err := client.Responses(context.Background(), input)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Output) != 3 || result.Output[0].ID != "ws_a1" || len(result.Output[0].Action.Sources) != 2 || len(result.Output[2].Content[0].Annotations) != 1 {
			t.Fatalf("typed search result changed: %#v", result.Output)
		}
	})
	t.Run("cache replay", func(t *testing.T) {
		// Written by main (52afa72) using the synthetic OpenAI search fixture above.
		data, err := os.ReadFile("testdata/native-search-v7-cache.json")
		if err != nil {
			t.Fatal(err)
		}
		var legacy hardenllm.CacheRecord
		if err := json.Unmarshal(data, &legacy); err != nil {
			t.Fatal(err)
		}
		cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{legacy.OperationHash: legacy}}}
		opts := contractClientOptions(upstream)
		opts.Cache = cache
		opts.Connections[0].Provider = "openai"
		opts.Connections[0].SupportsWebSearch = true
		// Keep the producer endpoint in the operation hash and connect to this test's listener.
		opts.Connections[0].BaseURL = "https://127.0.0.1:38515/v1"
		opts.EndpointPolicy.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
		}
		client, err := stateful.NewClient(opts)
		if err != nil {
			t.Fatal(err)
		}
		handler.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
		before := dispatches.Load()
		send := func(stream bool) *httptest.ResponseRecorder {
			body := fmt.Sprintf(`{"model":"fixture","input":"hello","tools":[{"type":"web_search"}],"include":["web_search_call.action.sources"],"harden":{"cache":"cache"},"stream":%t}`, stream)
			return postOrdinary(handler, "/v1/responses", body)
		}
		first, second := send(false), send(false)
		if first.Code != 200 || second.Code != 200 || first.Body.String() != second.Body.String() || second.Header().Get("Cache-Status") != "harden-llm; hit" {
			t.Fatalf("fresh HTTP %d %s, replay HTTP %d %s", first.Code, first.Body, second.Code, second.Body)
		}
		var result map[string]any
		if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		answer := result["output"].([]any)[2].(map[string]any)["content"].([]any)[0].(map[string]any)
		if result["output_text"] != "Alpha café 🚲 beta." || len(answer["annotations"].([]any)) != 2 {
			t.Fatalf("unexpected final answer or citations: %s", first.Body)
		}
		stream := send(true)
		var completed map[string]any
		for _, line := range strings.Split(stream.Body.String(), "\n") {
			if data, ok := strings.CutPrefix(line, "data: "); ok {
				var event map[string]any
				if err := json.Unmarshal([]byte(data), &event); err != nil {
					t.Fatal(err)
				}
				if event["type"] == "response.completed" {
					completed, _ = event["response"].(map[string]any)
				}
			}
		}
		if stream.Code != 200 || stream.Header().Get("Cache-Status") != "harden-llm; hit" || !reflect.DeepEqual(completed, result) {
			t.Fatalf("streamed replay HTTP %d: %s", stream.Code, stream.Body)
		}
		if dispatches.Load() != before+1 || cache.writes != 1 || len(cache.records) != 2 || !reflect.DeepEqual(cache.records[legacy.OperationHash], legacy) {
			t.Fatalf("expected one new record alongside the original: dispatches=%d writes=%d rows=%d", dispatches.Load()-before, cache.writes, len(cache.records))
		}
	})
}

func TestResponsesSearchProjectionGeneratedIDsOnCache(t *testing.T) {
	first := hardenllm.Result{CallID: "producer", Output: "answer", Search: &hardenllm.SearchResult{Calls: []hardenllm.SearchCall{{Status: "completed", Action: &hardenllm.SearchAction{Type: "search", Query: "q"}}}}}
	hit := first
	hit.CallID = "replay"
	hit.ProjectionCallID = "producer"
	hit.Cache.Served = true
	a, err := responsesResponse("model", first, 1, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := responsesResponse("model", hit, 2, false, false, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if a["id"] != b["id"] || !reflect.DeepEqual(a["output"], b["output"]) {
		t.Fatalf("generated IDs do not preserve the producing output: first=%#v replay=%#v", a, b)
	}
	items := b["output"].([]any)
	if items[0].(map[string]any)["id"] != "ws_producer_0" || items[1].(map[string]any)["id"] != "msg_producer" {
		t.Fatalf("generated IDs changed: %#v", items)
	}
}

func TestResponsesSearchProjectionStatusEvents(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   []string
	}{
		{"in_progress", []string{"in_progress"}}, {"searching", []string{"in_progress", "searching"}}, {"completed", []string{"in_progress", "searching", "completed"}}, {"failed", []string{"in_progress"}}, {"cancelled", []string{"in_progress"}},
	} {
		t.Run(tc.status, func(t *testing.T) {
			result := hardenllm.Result{CallID: "fixture", Output: "answer", Search: &hardenllm.SearchResult{Calls: []hardenllm.SearchCall{{ID: "ws_1", Status: tc.status}}}}
			final, err := responsesResponse("model", result, 1, false, false, false, false)
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			(&API{}).streamResponses(w, httptest.NewRequest(http.MethodPost, "/v1/responses", nil), final)
			var actual []string
			for _, line := range strings.Split(w.Body.String(), "\n") {
				if !strings.HasPrefix(line, "event: response.web_search_call.") {
					continue
				}
				actual = append(actual, strings.TrimPrefix(line, "event: response.web_search_call."))
			}
			if !reflect.DeepEqual(actual, tc.want) {
				t.Fatalf("events=%v want=%v", actual, tc.want)
			}
		})
	}
}

func TestResponsesSearchProjectionRepairAndReplay(t *testing.T) {
	for _, tc := range []struct{ name, initial string }{
		{"malformed", `{"answer":`},
		{"schema_invalid", `{"answer":"wrong","n":"bad"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count := calls.Add(1)
				var request map[string]any
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					return
				}
				text := `{"answer":"fixed","n":1}`
				output := []any{}
				if count == 1 {
					if len(request["tools"].([]any)) != 1 {
						t.Error("generation omitted search")
					}
					text = tc.initial
					output = append(output, map[string]any{"id": "ws_1", "type": "web_search_call", "status": "completed", "action": map[string]any{"type": "search", "query": "q", "sources": []any{map[string]any{"type": "url", "url": "https://example.test/a"}}}})
				} else if _, ok := request["tools"]; ok {
					t.Error("repair unexpectedly performed search")
				}
				annotation := []any{}
				if count == 1 {
					annotation = append(annotation, map[string]any{"type": "url_citation", "start_index": 0, "end_index": 1, "url": "https://example.test/a", "title": "A"})
				}
				output = append(output, map[string]any{"type": "message", "content": []any{map[string]any{"type": "output_text", "text": text, "annotations": annotation}}})
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"status": "completed", "output": output})
			}))
			defer upstream.Close()
			roots := x509.NewCertPool()
			roots.AddCert(upstream.Certificate())
			opts := stateful.ClientOptions{Connections: []hardenllm.Connection{{ID: "native", Provider: "openai", Protocol: "responses", BaseURL: upstream.URL + "/v1", CacheDomain: "test", APIKey: "synthetic", SupportsWebSearch: true}}, DefaultConnection: "native", EndpointPolicy: hardenllm.EndpointPolicy{PrivateAllowedHosts: []string{"127.0.0.1"}, PrivateAllowlist: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}, TLSConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}, Cache: &projectionCache{records: make(map[string]hardenllm.CacheRecord)}}
			svc, err := stateful.NewService(stateful.Config{Client: opts})
			if err != nil {
				t.Fatal(err)
			}
			handler, err := New(Config{APIKeys: []string{proxyTestToken}, Service: svc})
			if err != nil {
				t.Fatal(err)
			}
			client, err := stateful.NewClient(opts)
			if err != nil {
				t.Fatal(err)
			}
			handler.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
			request := `{"model":"fixture","input":"hello","tools":[{"type":"web_search"}],"tool_choice":"required","include":["web_search_call.action.sources"],"harden":{"cache":"cache"},"text":{"format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object","properties":{"answer":{"type":"string"},"n":{"type":"integer"}},"required":["answer","n"],"additionalProperties":false}}}}`
			send := func() *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(request))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+proxyTestToken)
				w := httptest.NewRecorder()
				handler.Handler().ServeHTTP(w, req)
				return w
			}
			first, second := send(), send()
			if first.Code != 200 || second.Code != 200 {
				t.Fatalf("first=%d %s; second=%d %s", first.Code, first.Body.String(), second.Code, second.Body.String())
			}
			if calls.Load() != 2 || second.Header().Get("Cache-Status") != "harden-llm; hit" {
				t.Fatalf("unexpected dispatch or cache: calls=%d header=%s", calls.Load(), second.Header().Get("Cache-Status"))
			}
			var a, b map[string]any
			json.Unmarshal(first.Body.Bytes(), &a)
			json.Unmarshal(second.Body.Bytes(), &b)
			if !reflect.DeepEqual(a["output"], b["output"]) {
				t.Fatal("cache lost repaired provenance")
			}
			items := a["output"].([]any)
			if len(items) != 2 || items[0].(map[string]any)["id"] != "ws_1" {
				t.Fatalf("search item lost: %#v", items)
			}
			action := items[0].(map[string]any)["action"].(map[string]any)
			if len(action["sources"].([]any)) != 1 {
				t.Fatal("search sources lost")
			}
			part := items[1].(map[string]any)["content"].([]any)[0].(map[string]any)
			if len(part["annotations"].([]any)) != 0 || !json.Valid([]byte(part["text"].(string))) {
				t.Fatalf("repaired JSON/citations invalid: %#v", part)
			}
		})
	}
}

func TestResponsesSearchProjectionNoReportedSearch(t *testing.T) {
	for _, search := range []*hardenllm.SearchResult{nil, {Mode: "native", Sources: []hardenllm.SearchSource{}, CostStatus: "unavailable"}} {
		result := hardenllm.Result{CallID: "fixture", Output: "answer", Search: search}
		got, err := responsesResponse("model", result, 1, false, true, false, false)
		if err != nil {
			t.Fatal(err)
		}
		expected := `{"created_at":1,"id":"resp_fixture","model":"model","object":"response","output":[{"content":[{"annotations":[],"text":"answer","type":"output_text"}],"id":"msg_fixture","role":"assistant","status":"completed","type":"message"}],"output_text":"answer","parallel_tool_calls":true,"status":"completed"}`
		raw, err := json.Marshal(got)
		if err != nil || string(raw) != expected {
			t.Fatalf("no-search golden changed: %s %v", raw, err)
		}
	}
}

func searchGateway(t *testing.T, protocol string, wire []byte) (*API, *hardenllm.Client, *countedContractCache, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(wire)
	}))
	t.Cleanup(up.Close)
	cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{}}}
	opts := contractClientOptions(up)
	opts.Connections[0].Protocol = protocol
	opts.Connections[0].SupportsWebSearch = true
	opts.Cache = cache
	client, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	gateway := newContractAPI(t, up)
	gateway.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
	return gateway, client, cache, calls
}

func searchAggregateWire(t *testing.T, messages [][]string, aggregate string) []byte {
	t.Helper()
	var items []any
	for i, msg := range messages {
		if i == len(messages)-1 {
			items = append(items, map[string]any{"type": "web_search_call", "status": "completed"})
		}
		var parts []any
		for _, part := range msg {
			parts = append(parts, map[string]any{"type": "output_text", "text": part})
		}
		items = append(items, map[string]any{"type": "message", "role": "assistant", "content": parts})
	}
	wire, err := json.Marshal(map[string]any{"status": "completed", "output": items, "output_text": aggregate})
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

const searchProjectionRequest = `{"model":"fixture","input":"hello","tools":[{"type":"web_search"}]}`

func testSearchMultipartSizeBound(t *testing.T) {
	large := strings.Repeat("x", maximumResponseBytes/2-512)
	const answer = "final 🚲"
	wire := searchAggregateWire(t, [][]string{{large[:len(large)/2], large[len(large)/2:]}, {answer}}, large+"\n"+answer)
	if len(wire) >= maximumResponseBytes || len(wire) < maximumResponseBytes-2048 {
		t.Fatalf("bad fixture size: %d", len(wire))
	}
	for _, tc := range []struct {
		name  string
		bytes []byte
		want  int
	}{
		{"over bound", append(append([]byte(nil), wire...), []byte(strings.Repeat(" ", maximumResponseBytes+1-len(wire)))...), http.StatusBadGateway},
		{"under bound", wire, http.StatusOK},
	} {
		gate, _, _, calls := searchGateway(t, "responses", tc.bytes)
		w := postOrdinary(gate, "/v1/responses", searchProjectionRequest)
		t.Logf("%s: bytes=%d max=%d status=%d calls=%d", tc.name, len(tc.bytes), maximumResponseBytes, w.Code, calls.Load())
		if w.Code != tc.want || calls.Load() != 1 {
			t.Fatalf("%s: HTTP %d want %d, calls=%d", tc.name, w.Code, tc.want, calls.Load())
		}
		if tc.want == http.StatusBadGateway && !strings.Contains(w.Body.String(), `"code":"RESPONSE_TOO_LARGE"`) {
			t.Fatalf("expected existing size limit: %s", w.Body)
		}
		if w.Code == http.StatusOK {
			var r struct {
				Text string `json:"output_text"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.Text != answer {
				t.Fatalf("unexpected final text: %q, %v", r.Text, err)
			}
		}
	}
}

func TestResponsesSearchProjectionMessageJoins(t *testing.T) {
	const first, second, last = "α β", " two ", "answer 🚲"
	messages := [][]string{{"α", " β"}, {""}, {second}, {last}}
	for _, tc := range []struct {
		name, aggregate string
		want            int
	}{
		{"final only", last, 200}, {"empty join", first + second + last, 200}, {"space", first + " " + second + " " + last, 200},
		{"LF", first + "\n" + second + "\n" + last, 200}, {"two LF", first + "\n\n" + second + "\n\n" + last, 200},
		{"mixed", first + " " + second + "\n" + last, 502}, {"reordered", second + first + last, 502}, {"changed part", "αβ" + second + last, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate, _, _, calls := searchGateway(t, "responses", searchAggregateWire(t, messages, tc.aggregate))
			w := postOrdinary(gate, "/v1/responses", searchProjectionRequest)
			if w.Code != tc.want || calls.Load() != 1 {
				t.Fatalf("HTTP %d, want %d, calls=%d", w.Code, tc.want, calls.Load())
			}
			if tc.want == 200 {
				var r struct {
					Text string `json:"output_text"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.Text != last {
					t.Fatalf("final-only text=%q err=%v", r.Text, err)
				}
			}
		})
	}
}

func TestResponsesSearchProjectionPublicGoAndDelivery(t *testing.T) {
	const answer = "café 🚲"
	const file = `{"type":"file_citation","file_id":"f"}`
	const web = `{"type":"url_citation","start_index":5,"end_index":6,"url":"https://example.test/a","title":"A"}`
	const wire = `{"status":"completed","output":[
{"type":"web_search_call","status":"completed","action":{"type":"unknown action","queries":["dropped"]}},
{"type":"web_search_call","id":"","status":"completed","action":{"type":"search","query":"q","queries":["retained"],"sources":[{"type":"url","url":"https://example.test/a"}]}},
{"type":"web_search_call","status":"completed"},
{"type":"message","role":"assistant","content":[{"type":"output_text","content":"` + answer + `","annotations":[` + file + `,"unexpected",{"type":null},` + web + `]}]}]}`
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("search=%t", enabled), func(t *testing.T) {
			gate, client, cache, calls := searchGateway(t, "responses", []byte(wire))
			input := `{"model":"fixture","input":"hello"`
			if enabled {
				input += `,"tools":[{"type":"web_search"}]`
			}
			base := input + `,"harden":{"cache":"cache"}}`
			var decoded responsesRequest
			w := httptest.NewRecorder()
			if !decodeGeneration(w, []byte(base), &decoded, true) {
				t.Fatal(w.Body)
			}
			prepared, ok := prepareResponses(w, decoded)
			if !ok {
				t.Fatal(w.Body)
			}
			req := prepared.Request
			req.ConnectionID, req.RecoveryPolicy, req.CacheMode = prepared.Connection, prepared.Recovery, prepared.Cache
			fresh, err := client.Call(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			rawPart := func(native map[string]any) map[string]any {
				items := native["output"].([]any)
				return items[len(items)-1].(map[string]any)["content"].([]any)[0].(map[string]any)
			}
			assertGo := func(r hardenllm.Result) {
				t.Helper()
				part := rawPart(r.NativeResponse)
				a := part["annotations"].([]any)
				if len(a) != 1 || a[0].(map[string]any)["type"] != "file_citation" {
					t.Errorf("public Go annotations = %v", a)
				}
				items := r.NativeResponse["output"].([]any)
				if enabled {
					if len(items) != 3 || len(r.Search.Calls) != 2 || len(r.Search.Citations) != 1 || items[0].(map[string]any)["action"].(map[string]any)["type"] != "search" {
						t.Errorf("unexpected call occurrences: %v", items)
					}
				} else if len(items) != 1 || r.Search != nil {
					t.Errorf("unrequested search retained: %v", items)
				}
			}
			assertGo(fresh)
			rec := cache.records[fresh.Cache.OperationHash]
			if len(rec.ProviderResult) == 0 {
				t.Fatal("missing fresh row")
			}
			var record map[string]any
			if err := json.Unmarshal(rec.ProviderResult, &record); err != nil {
				t.Fatal(err)
			}
			part := rawPart(record["nativeResponse"].(map[string]any))
			var legacy []any
			if err := json.Unmarshal([]byte("["+file+","+web+"]"), &legacy); err != nil {
				t.Fatal(err)
			}
			part["annotations"] = legacy
			rec.ProviderResult, err = json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			cache.records[rec.OperationHash] = rec
			hit, err := client.Call(context.Background(), req)
			if err != nil || !hit.Cache.Served || calls.Load() != 1 || cache.writes != 1 {
				t.Fatalf("replay served=%t calls=%d writes=%d err=%v", hit.Cache.Served, calls.Load(), cache.writes, err)
			}
			assertGo(hit)
			before, err := json.Marshal(hit.NativeResponse)
			if err != nil {
				t.Fatal(err)
			}
			for _, include := range []bool{false, true, false} {
				r, err := responsesResponse("fixture", hit, 1, include, false, include, false)
				if err != nil {
					t.Fatal(err)
				}
				items := r["output"].([]any)
				if enabled && len(items) == 3 {
					call := items[0].(map[string]any)
					action := call["action"].(map[string]any)
					_, has := action["sources"]
					if has != include || call["id"] != "ws_"+fresh.CallID+"_0" || fmt.Sprint(action["queries"]) != "[retained]" || items[1].(map[string]any)["action"] != nil {
						t.Errorf("call options/identity/extensions: %v", items[:2])
					}
				}
				wantAnnotations := 1
				if enabled {
					wantAnnotations++
				}
				a := rawPart(r)["annotations"].([]any)
				if len(a) != wantAnnotations || a[0].(map[string]any)["type"] != "file_citation" || enabled && a[1].(map[string]any)["type"] != "url_citation" {
					t.Errorf("rendered annotations = %v", a)
				}
				options := `,"harden":{"cache":"cache","diagnostics":false}}`
				if include {
					options = `,"include":["web_search_call.action.sources"],"harden":{"cache":"cache","diagnostics":true}}`
				}
				httpReply := postOrdinary(gate, "/v1/responses", input+options)
				var body map[string]any
				if httpReply.Code != http.StatusOK || httpReply.Header().Get("Cache-Status") != "harden-llm; hit" || json.Unmarshal(httpReply.Body.Bytes(), &body) != nil {
					t.Fatalf("HTTP cache read: %d %s", httpReply.Code, httpReply.Body)
				}
				want, _ := json.Marshal(r["output"])
				got, _ := json.Marshal(body["output"])
				if string(got) != string(want) || (body["harden"] != nil) != include {
					t.Errorf("HTTP options/projection: %s", httpReply.Body)
				}
				after, err := json.Marshal(hit.NativeResponse)
				if err != nil || string(before) != string(after) || string(cache.records[rec.OperationHash].ProviderResult) != string(rec.ProviderResult) || calls.Load() != 1 || cache.writes != 1 {
					t.Errorf("render changed input, row or execution costs")
				}
			}
			if enabled {
				for _, tc := range []struct {
					name   string
					change func([]any) []any
				}{
					{"missing", func(items []any) []any { return items[1:] }},
					{"extra", func(items []any) []any { return append(items, items[0]) }},
					{"reordered", func(items []any) []any { items[0], items[1] = items[1], items[0]; return items }},
					{"persisted sources", func(items []any) []any {
						items[0].(map[string]any)["action"].(map[string]any)["sources"] = []any{}
						return items
					}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						var candidate map[string]any
						if err := json.Unmarshal(rec.ProviderResult, &candidate); err != nil {
							t.Fatal(err)
						}
						native := candidate["nativeResponse"].(map[string]any)
						native["output"] = tc.change(native["output"].([]any))
						testRecord := rec
						testRecord.ProviderResult, err = json.Marshal(candidate)
						if err != nil {
							t.Fatal(err)
						}
						cache.records[testRecord.OperationHash] = testRecord
						_, err := client.Call(context.Background(), req)
						got := cache.records[testRecord.OperationHash]
						if !errors.Is(err, hardenllm.ErrCacheIntegrity) || calls.Load() != 1 || cache.writes != 1 || string(got.ProviderResult) != string(testRecord.ProviderResult) {
							t.Fatalf("inconsistent stored occurrence: err=%v calls=%d writes=%d", err, calls.Load(), cache.writes)
						}
					})
				}
			}
		})
	}
}

func TestResponsesSearchProjectionToolOnlyChat(t *testing.T) {
	const wire = `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,"annotations":[{"type":"file_citation","file_id":"f"},"unexpected",{"type":"url_citation","url_citation":{"url":"https://example.test/a","start_index":0,"end_index":1}}],"tool_calls":[{"id":"c","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}]}`
	gate, _, cache, calls := searchGateway(t, "chat-completions", []byte(wire))
	const base = `{"model":"fixture","messages":[{"role":"user","content":"hello"}],"harden":{"cache":"cache"}`
	for _, stream := range []bool{false, true} {
		w := postOrdinary(gate, "/v1/chat/completions", base+fmt.Sprintf(`,"stream":%t}`, stream))
		body := w.Body.String()
		if w.Code != 200 || strings.Count(body, `"file_id":"f"`) != 1 || strings.Contains(body, "unexpected") || strings.Contains(body, `"url_citation"`) || !strings.Contains(body, `"finish_reason":"tool_calls"`) || stream && !strings.Contains(body, "[DONE]") {
			t.Fatalf("chat stream=%v HTTP %d: %s", stream, w.Code, body)
		}
	}
	if calls.Load() != 1 || cache.writes != 1 {
		t.Fatalf("calls=%d writes=%d", calls.Load(), cache.writes)
	}
}

func TestResponsesSearchProjectionMalformedAnnotationArray(t *testing.T) {
	const wire = `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok","annotations":{"type":"file_citation"}}]}]}`
	gate, _, _, _ := searchGateway(t, "responses", []byte(wire))
	w := postOrdinary(gate, "/v1/responses", searchProjectionRequest)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"annotations":[]`) {
		t.Fatalf("annotations must be an array: HTTP %d %s", w.Code, w.Body)
	}
}

func TestResponsesSearchProjectionStructuredAggregate(t *testing.T) {
	const answer = `{"n":1}`
	gate, _, _, calls := searchGateway(t, "responses", searchAggregateWire(t, [][]string{{answer}}, `{ "n": 1 }`))
	const request = `{"model":"fixture","input":"hello","tools":[{"type":"web_search"}],"text":{"format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}}}}`
	w := postOrdinary(gate, "/v1/responses", request)
	if w.Code != 200 || calls.Load() != 1 {
		t.Fatalf("single equivalent JSON aggregate: HTTP %d %s", w.Code, w.Body)
	}
	var got struct {
		Text string `json:"output_text"`
	}
	if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Text != `{ "n": 1 }` {
		t.Fatalf("provider aggregate changed: %q", got.Text)
	}
	cacheRequest := strings.TrimSuffix(request, "}") + `,"harden":{"cache":"cache"}}`
	const spaced = `{ "n": 1 }`
	const precise = `{"n":9007199254740993}`
	const preciseSpaced = `{ "n": 9007199254740993 }`
	for _, tc := range []struct {
		name, parts, aggregate, wantObject string
		wantParts                          []string
	}{
		{"parsed_only", `[{"type":"output_text","parsed":{"n":1}}]`, spaced, answer, []string{spaced}},
		{"absent_aggregate", `[{"parsed":{"n":1}}]`, "", answer, []string{answer}},
		{"explicit_text", `[{"text":"{\"n\":1}","parsed":{"n":1}}]`, spaced, answer, []string{answer}},
		{"explicit_alias", `[{"content":"{\"n\":1}","parsed":{"n":1}}]`, spaced, answer, []string{answer}},
		{"multiple_parsed", `[{"parsed":{"n":1}},{"json":{"n":1}}]`, spaced, answer, []string{spaced, ""}},
		{"large_integer", `[{"parsed":` + precise + `}]`, preciseSpaced, precise, []string{preciseSpaced}},
		{"contradiction", `[{"parsed":{"n":1}}]`, `{"n":2}`, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := `{"status":"completed","output":[{"type":"web_search_call","status":"completed"},{"type":"message","role":"assistant","phase":"final_answer","content":` + tc.parts + `}]`
			if tc.aggregate != "" {
				wire += `,"output_text":` + fmt.Sprintf("%q", tc.aggregate)
			}
			wire += "}"
			if tc.wantParts == nil {
				gate, _, cache, calls := searchGateway(t, "responses", []byte(wire))
				rec := postOrdinary(gate, "/v1/responses", cacheRequest)
				if rec.Code != 502 || !strings.Contains(rec.Body.String(), `"NATIVE_OUTPUT_INVALID"`) || calls.Load() != 1 || cache.writes != 0 {
					t.Fatalf("HTTP=%d body=%s calls=%d writes=%d", rec.Code, rec.Body, calls.Load(), cache.writes)
				}
				return
			}
			wantAggregate := tc.aggregate
			if wantAggregate == "" {
				wantAggregate = tc.wantObject
			}
			fresh, buffered := checkResponsesReplay(t, cacheRequest, wire, wantAggregate, strings.Join(tc.wantParts, ""))
			object, ok := fresh.Output.(map[string]any)
			encoded, err := json.Marshal(object)
			if !ok || err != nil || string(encoded) != tc.wantObject || len(buffered.Items) != 2 {
				t.Fatalf("Go output=%#v items=%s", fresh.Output, buffered.Items)
			}
			var msg httpclient.ResponseOutputItem
			if err := json.Unmarshal(buffered.Items[1], &msg); err != nil {
				t.Fatal(err)
			}
			var parts []string
			for _, part := range msg.Content {
				parts = append(parts, part.Text)
			}
			if msg.Type != "message" || !reflect.DeepEqual(parts, tc.wantParts) {
				t.Fatalf("message=%s want parts=%q", buffered.Items[1], tc.wantParts)
			}
		})
	}
}

func TestResponsesSearchProjectionPreliminaryStatus(t *testing.T) {
	const body = `{"model":"fixture","input":"hello","tools":[{"type":"web_search"}],"harden":{"cache":"cache"}}`
	const preliminary = `{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"looking"}]}`
	const final = `{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"done"}]}`
	const search = `{"type":"web_search_call","status":"completed"}`
	const tool = `{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}","status":"in_progress"}`
	withStatus := func(item, status string) string { return strings.TrimSuffix(item, "}") + `,"status":"` + status + `"}` }
	for _, tc := range []struct {
		name, first, last string
		reject            bool
	}{
		{"preliminary unfinished", withStatus(preliminary, "in_progress"), withStatus(final, "completed"), true},
		{"completed", withStatus(preliminary, "completed"), withStatus(final, "completed"), false},
		{"omitted", preliminary, final, false},
		{"final unfinished", preliminary, withStatus(final, "in_progress"), true},
		{"function unfinished", tool, final, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := `{"status":"completed","output_text":"done","output":[` + tc.first + "," + search + "," + tc.last + "]}"
			if !tc.reject {
				fresh, delivered := checkResponsesReplay(t, body, wire, "done", "done")
				if fresh.Output != "done" || len(delivered.Items) != 2 {
					t.Fatalf("Go output=%v delivered=%s", fresh.Output, delivered.Items)
				}
				return
			}
			_, client, cache, calls := searchGateway(t, "responses", []byte(wire))
			result, err := client.Call(t.Context(), publicResponsesRequest(t, body))
			var provider *hardenllm.ProviderError
			if !errors.As(err, &provider) || provider.Code != "NATIVE_OUTPUT_INVALID" || result.Output != nil ||
				len(result.Attempts) != 1 || calls.Load() != 1 || cache.writes != 0 {
				t.Errorf("Go rejection: err=%v output=%v attempts=%d calls=%d writes=%d", err, result.Output, len(result.Attempts), calls.Load(), cache.writes)
			}
			gate, _, httpCache, httpCalls := searchGateway(t, "responses", []byte(wire))
			rec := postOrdinary(gate, "/v1/responses", body)
			var failure struct{ Error struct{ Code string } }
			if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
				t.Fatal(err)
			}
			if rec.Code != 502 || failure.Error.Code != "NATIVE_OUTPUT_INVALID" || httpCalls.Load() != 1 || httpCache.writes != 0 {
				t.Errorf("HTTP=%d code=%q calls=%d writes=%d", rec.Code, failure.Error.Code, httpCalls.Load(), httpCache.writes)
			}
		})
	}
}

func TestResponsesSearchProjectionCitationBounds(t *testing.T) {
	const answer = "a🚲"
	sum := sha256.Sum256([]byte(answer))
	search := &hardenllm.SearchResult{CitationTextSHA256: fmt.Sprintf("%x", sum), Citations: []hardenllm.SearchCitation{
		{StartIndex: 1, EndIndex: 2}, {StartIndex: 1, EndIndex: 3}, {StartIndex: -1, EndIndex: 1}, {StartIndex: 1, EndIndex: 1},
	}}
	for _, shape := range []func(hardenllm.SearchCitation) any{responsesCitation, chatCitation} {
		r := hardenllm.Result{Search: search}
		if got := annotations(r, answer, shape); len(got) != 1 {
			t.Errorf("want one bounded citation: %v", got)
		}
		if got := annotations(r, "other", shape); len(got) != 0 {
			t.Errorf("different text: %v", got)
		}
	}
}
