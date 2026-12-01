package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-403

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/httpclient"
	"github.com/prls-co/harden-llm/stateful"
)

func TestOpenAIContractNativeResponseReplay(t *testing.T) {
	const response = `{"id":"resp_original","model":"provider-model","created_at":123,"object":"response","status":"completed","parallel_tool_calls":false,"extension":{"n":9007199254740993,"optional":null},"usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5,"extra":true},"output":[{"type":"reasoning","id":"rs_original","summary":[{"type":"summary_text","text":"why"}]},{"type":"future_item","future":true},{"type":"message","id":"msg_original","status":"completed","role":"assistant","content":[{"type":"output_text","annotations":[],"text":"answer","extra":false}]}]}`
	const chat = `{"id":"chatcmpl-original","object":"chat.completion","created":456,"model":"provider-model","system_fingerprint":"fp_original","extension":{"n":9007199254740993,"optional":null},"choices":[{"index":0,"finish_reason":"stop","logprobs":null,"message":{"role":"assistant","content":"answer","extra":false}}],"usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5,"extra":true}}`
	for _, tc := range []struct {
		name, protocol, path, input, reply, schema string
		upstreamSSE                                bool
	}{
		{"responses-sse", "responses", "/v1/responses", `"input":"hello","reasoning":{"summary":"auto","effort":"low"}`, response, "Response", true},
		{"responses-json", "responses", "/v1/responses", `"input":"hello"`, response, "Response", false},
		{"chat", "chat-completions", "/v1/chat/completions", `"messages":[{"role":"user","content":"hello"}]`, chat, "ChatCompletion", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path != tc.path {
					t.Errorf("upstream path: %s", r.URL.Path)
				}
				var input map[string]any
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
				}
				if tc.upstreamSSE && !reflect.DeepEqual(input["reasoning"], map[string]any{"summary": "auto", "effort": "low"}) {
					t.Errorf("upstream reasoning = %v", input["reasoning"])
				}
				reply := strings.Replace(tc.reply, `"extension":`, `"harden":{"spoof":true},"extension":`, 1)
				reply = strings.Replace(reply, `"id":"rs_original"`, `"id":"rs_original","encrypted_content":"opaque_marker"`, 1)
				if tc.upstreamSSE {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":%s}\n\n", reply)
				} else {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, reply)
				}
			}))
			defer upstream.Close()
			cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{}}}
			opts := contractClientOptions(upstream)
			opts.Connections[0].Protocol = tc.protocol
			opts.Cache = cache
			client, err := stateful.NewClient(opts)
			if err != nil {
				t.Fatal(err)
			}
			gateway := newContractAPI(t, upstream)
			gateway.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
			send := func(stream, diag bool) *httptest.ResponseRecorder {
				body := fmt.Sprintf(`{"model":"fixture",%s,"stream":%t,"harden":{"cache":"cache","diagnostics":%t}}`, tc.input, stream, diag)
				w := postOrdinary(gateway, tc.path, body)
				if w.Code != 200 {
					t.Fatalf("HTTP %d: %s", w.Code, w.Body)
				}
				return w
			}
			decode := func(body string) map[string]any {
				t.Helper()
				var v map[string]any
				dec := json.NewDecoder(strings.NewReader(body))
				dec.UseNumber()
				if err := dec.Decode(&v); err != nil {
					t.Fatal(err)
				}
				return v
			}
			want := decode(tc.reply)
			if tc.protocol == "responses" {
				want["output_text"] = "answer"
			}
			var firstExec string
			for i := 0; i < 2; i++ {
				w := send(false, true)
				if err := api.Validate(tc.schema, w.Body.Bytes()); err != nil {
					t.Fatal(err)
				}
				got := decode(w.Body.String())
				d := got["harden"].(map[string]any)
				delete(got, "harden")
				id, _ := d["execution_id"].(string)
				if !reflect.DeepEqual(want, got) || id == "" || id == firstExec || d["spoof"] != nil || d["cache"].(map[string]any)["served"] != (i == 1) {
					t.Fatalf("delivery %d: %s", i, w.Body)
				}
				firstExec = id
			}
			if public := send(false, false); !reflect.DeepEqual(decode(public.Body.String()), want) {
				t.Fatal(public.Body)
			}
			stream := send(true, false)
			if tc.protocol == "responses" {
				var completed map[string]any
				var done []any
				var summaryText strings.Builder
				for _, line := range strings.Split(stream.Body.String(), "\n") {
					if strings.HasPrefix(line, "data: ") {
						event := decode(strings.TrimPrefix(line, "data: "))
						switch event["type"] {
						case "response.reasoning_summary_text.delta":
							summaryText.WriteString(event["delta"].(string))
						case "response.completed":
							completed = event["response"].(map[string]any)
						case "response.output_item.done":
							done = append(done, event["item"])
						}
					}
				}
				if summaryText.String() != "why" || !reflect.DeepEqual(completed, want) || !reflect.DeepEqual(done, want["output"]) {
					t.Fatalf("stream mismatch: %s", stream.Body)
				}
			} else if !strings.Contains(stream.Body.String(), "chatcmpl-original") || !strings.Contains(stream.Body.String(), "[DONE]") {
				t.Fatal(stream.Body)
			}
			if calls.Load() != 1 || cache.writes != 1 || stream.Header().Get("Cache-Status") != "harden-llm; hit" {
				t.Fatalf("calls=%d writes=%d", calls.Load(), cache.writes)
			}
			for key, record := range cache.records {
				if strings.Contains(string(record.ProviderResult), "opaque_marker") || strings.Contains(string(record.ProviderResult), "spoof") {
					t.Fatal("cached excluded provider fields")
				}
				rejectReplay := func(t *testing.T, native map[string]any) {
					t.Helper()
					projection := decode(string(record.ProviderResult))
					projection["nativeResponse"] = native
					body, err := json.Marshal(projection)
					if err != nil {
						t.Fatal(err)
					}
					corrupt := record
					corrupt.ProviderResult = body
					cache.records[key] = corrupt
					for _, stream := range []bool{false, true} {
						body := fmt.Sprintf(`{"model":"fixture",%s,"stream":%t,"harden":{"cache":"cache","diagnostics":true}}`, tc.input, stream)
						failed := postOrdinary(gateway, tc.path, body)
						if failed.Code != http.StatusBadGateway || strings.Contains(failed.Body.String(), "private text") ||
							strings.Contains(failed.Body.String(), "response.completed") || strings.Contains(failed.Body.String(), "data: ") ||
							calls.Load() != 1 || cache.writes != 1 {
							t.Fatalf("corrupted replay stream=%t HTTP %d body=%s calls=%d writes=%d", stream, failed.Code, failed.Body, calls.Load(), cache.writes)
						}
					}
				}
				native := decode(string(record.ProviderResult))["nativeResponse"].(map[string]any)
				if tc.protocol == "responses" {
					native["output_text"] = "contradictory private text"
				} else {
					choices := native["choices"].([]any)
					for _, invalid := range []struct {
						name    string
						choices any
					}{
						{"two choices", append(choices, decode(`{"index":1,"finish_reason":"stop","message":{"role":"assistant","content":"second private text"}}`))},
						{"zero choices", []any{}}, {"null choices", nil}, {"invalid choices type", "invalid"},
					} {
						t.Run(invalid.name, func(t *testing.T) {
							native["choices"] = invalid.choices
							rejectReplay(t, native)
						})
					}
					delete(native, "choices")
					t.Run("missing choices", func(t *testing.T) { rejectReplay(t, native) })
					t.Run("empty envelope", func(t *testing.T) { rejectReplay(t, map[string]any{}) })
					native["choices"] = choices
					choices[0].(map[string]any)["message"].(map[string]any)["content"] = "contradictory private text"
				}
				rejectReplay(t, native)
			}
		})
	}
}

func TestResponsesSummaryOnIncompatibleTarget(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer upstream.Close()
	cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{}}}
	opts := contractClientOptions(upstream)
	opts.Connections[0].Protocol = "chat-completions"
	opts.Cache = cache
	client, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	gateway := newContractAPI(t, upstream)
	gateway.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
	w := postOrdinary(gateway, "/v1/responses", `{"model":"fixture","input":"hi","reasoning":{"summary":"auto"},"harden":{"cache":"cache"}}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"param":"reasoning.summary"`) || calls.Load() != 0 || cache.reads != 0 || cache.writes != 0 {
		t.Fatalf("incompatible target: %d %s, dispatch=%d cache=%d/%d", w.Code, w.Body, calls.Load(), cache.reads, cache.writes)
	}
}

func TestOpenAIContractStructuredAliasDelivery(t *testing.T) {
	const schema = `{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}`
	const compact = `{"n":9007199254740993}`
	const spaced = `{ "n": 9007199254740993 }`
	for _, tc := range []struct{ name, parts, aggregate, wantParts, wantAggregate string }{
		{"parsed twice", `[{"parsed":` + compact + `},{"json":` + compact + `}]`, "", compact, compact},
		{"original aggregate", `[{"parsed":` + compact + `}]`, spaced, spaced, spaced},
		{"empty fragment with fillable parsed part", `[{"text":""},{"parsed":` + compact + `}]`, "", compact, compact},
		{"opaque future part alongside parsed answer", `[{"type":"future_part","text":"metadata","json":false,"content":{"vendor":true}},{"parsed":` + compact + `}]`, "", compact, compact},
		{"multipart aliases", `[{"parsed":` + compact + `,"content":"{ \"n\": "},{"text":"9007199254740993 }"}]`, "", spaced, spaced},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				body := map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "content": json.RawMessage(tc.parts)}}}
				if tc.aggregate != "" {
					body["output_text"] = tc.aggregate
				}
				json.NewEncoder(w).Encode(body)
			}))
			t.Cleanup(upstream.Close)
			opts := contractClientOptions(upstream)
			cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{}}}
			opts.Cache = cache
			client, err := stateful.NewClient(opts)
			if err != nil {
				t.Fatal(err)
			}
			gateway := newContractAPI(t, upstream)
			gateway.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
			input := `{"model":"fixture","input":"hello","harden":{"cache":"cache"},"text":{"format":{"type":"json_schema","name":"result","strict":true,"schema":` + schema + `}}`
			buffered := postOrdinary(gateway, "/v1/responses", input+"}")
			var resp httpclient.ResponsesOutput
			if buffered.Code != 200 || json.Unmarshal(buffered.Body.Bytes(), &resp) != nil {
				t.Fatalf("buffered %d %s", buffered.Code, buffered.Body)
			}
			if tc.name == "opaque future part alongside parsed answer" && !strings.Contains(buffered.Body.String(), `"content":{"vendor":true}`) {
				t.Fatal("lost the future part extension")
			}
			server := httptest.NewServer(gateway.Handler())
			t.Cleanup(server.Close)
			typed, err := httpclient.New(httpclient.Config{BaseURL: server.URL, APIKey: proxyTestToken, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			got, err := typed.Responses(t.Context(), httpclient.ResponsesInput{Model: "fixture", Input: []httpclient.ResponseMessage{{Role: "user", Content: "hello"}}, Text: httpclient.ResponseText{Format: httpclient.ResponseFormat{Type: "json_schema", Name: "result", Schema: json.RawMessage(schema), Strict: true}}, Harden: httpclient.ResponseControls{Cache: hardenllm.CacheModeCache, Diagnostics: true}})
			if err != nil || got.OutputText != tc.wantAggregate {
				t.Fatalf("typed output=%q err=%v", got.OutputText, err)
			}
			var text strings.Builder
			for _, p := range resp.Output[0].Content {
				if p.Type == "output_text" {
					text.WriteString(p.Text)
				}
			}
			if text.String() != tc.wantParts || resp.OutputText != tc.wantAggregate {
				t.Fatalf("parts=%q aggregate=%q", text.String(), resp.OutputText)
			}
			sse := postOrdinary(gateway, "/v1/responses", input+`,"stream":true}`)
			text.Reset()
			var completed httpclient.ResponsesOutput
			for _, line := range strings.Split(sse.Body.String(), "\n") {
				if data, ok := strings.CutPrefix(line, "data: "); ok {
					var event struct {
						Type, Delta string
						Response    httpclient.ResponsesOutput
					}
					if json.Unmarshal([]byte(data), &event) != nil {
						continue
					}
					switch event.Type {
					case "response.output_text.delta":
						text.WriteString(event.Delta)
					case "response.completed":
						completed = event.Response
					}
				}
			}
			if text.String() != tc.wantParts || completed.OutputText != tc.wantAggregate || calls.Load() != 1 || cache.writes != 1 {
				t.Fatalf("stream=%q aggregate=%q calls=%d writes=%d", text.String(), completed.OutputText, calls.Load(), cache.writes)
			}
		})
	}
}

func TestOpenAIContractSparseChatProjection(t *testing.T) {
	const reply = `{"choices":[{"finish_reason":"stop","message":{"content":null,"tool_calls":[{"id":"c","type":"function","function":{"name":"lookup","arguments":"{}"}}]}}]}`
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, reply) }))
	t.Cleanup(upstream.Close)
	opts := contractClientOptions(upstream)
	opts.Connections[0].Protocol = "chat-completions"
	opts.Cache = &projectionCache{records: map[string]hardenllm.CacheRecord{}}
	c, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	gateway := newContractAPI(t, upstream)
	gateway.clientForKey = func(string) (*hardenllm.Client, error) { return c, nil }
	const input = `{"model":"fixture","messages":[{"role":"user","content":"hello"}],"harden":{"cache":"cache"}`
	var body struct {
		ID, Model string
		Created   int64
		Choices   []struct {
			Finish string `json:"finish_reason"`
		}
	}
	w := postOrdinary(gateway, "/v1/chat/completions", input+"}")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || len(body.Choices) != 1 || body.Choices[0].Finish != "stop" || body.ID == "" || body.Created == 0 || body.Model != "fixture" {
		t.Fatalf("buffered %d %s", w.Code, w.Body)
	}
	w = postOrdinary(gateway, "/v1/chat/completions", input+`,"stream":true}`)
	terminal := ""
	for _, line := range strings.Split(w.Body.String(), "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok && data != "[DONE]" {
			var chunk struct {
				ID, Model string
				Created   int64
				Choices   []struct {
					Finish string `json:"finish_reason"`
				}
			}
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				t.Fatal(err)
			}
			if chunk.ID != body.ID || chunk.Created != body.Created || chunk.Model != body.Model {
				t.Fatalf("chunk identity %s", data)
			}
			if len(chunk.Choices) > 0 && chunk.Choices[0].Finish != "" {
				terminal = chunk.Choices[0].Finish
			}
		}
	}
	if terminal != "stop" {
		t.Fatalf("stream finish reason = %q", terminal)
	}
}
