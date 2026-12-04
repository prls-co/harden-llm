package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-403

import (
	"bytes"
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

func publicResponsesRequest(t *testing.T, body string) hardenllm.Request {
	t.Helper()
	var decoded responsesRequest
	w := httptest.NewRecorder()
	if !decodeGeneration(w, []byte(body), &decoded, true) {
		t.Fatal(w.Body)
	}
	prepared, ok := prepareResponses(w, decoded)
	if !ok {
		t.Fatal(w.Body)
	}
	req := prepared.Request
	req.ConnectionID, req.RecoveryPolicy, req.CacheMode = prepared.Connection, prepared.Recovery, prepared.Cache
	return req
}

type replayResponse struct {
	Text  string            `json:"output_text"`
	Items []json.RawMessage `json:"output"`
}

// Compare public Go and both HTTP delivery paths against the same persisted row.
func checkResponsesReplay(t *testing.T, body, wire, wantAggregate, wantDeltas string) (hardenllm.Result, replayResponse) {
	t.Helper()
	gate, client, cache, calls := searchGateway(t, "responses", []byte(wire))
	fresh, err := client.Call(t.Context(), publicResponsesRequest(t, body))
	if err != nil || !fresh.Cache.Written || calls.Load() != 1 || cache.writes != 1 {
		t.Fatalf("fresh result: err=%v written=%t calls=%d writes=%d", err, fresh.Cache.Written, calls.Load(), cache.writes)
	}
	row := cache.records[fresh.Cache.OperationHash]
	before := bytes.Clone(row.ProviderResult)
	var stored struct {
		Native map[string]any `json:"nativeResponse"`
	}
	decoder := json.NewDecoder(bytes.NewReader(before))
	decoder.UseNumber()
	if err := decoder.Decode(&stored); err != nil || !reflect.DeepEqual(stored.Native, fresh.NativeResponse) {
		t.Fatalf("persisted native output differs from fresh output: %s, err=%v", before, err)
	}
	read := func(request string) *httptest.ResponseRecorder {
		t.Helper()
		w := postOrdinary(gate, "/v1/responses", request)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Status") != "harden-llm; hit" {
			t.Fatalf("expected cached HTTP response, got %d %s", w.Code, w.Body)
		}
		return w
	}
	var buffered replayResponse
	bufferedBytes := read(body).Body.Bytes()
	if err := api.Validate("Response", bufferedBytes); err != nil {
		t.Fatalf("buffered response violates OpenAPI: %v", err)
	}
	var typed httpclient.ResponsesOutput
	if err := json.Unmarshal(bufferedBytes, &typed); err != nil || typed.OutputText != wantAggregate {
		t.Fatalf("typed Responses output=%q err=%v", typed.OutputText, err)
	}
	if err := json.Unmarshal(bufferedBytes, &buffered); err != nil || buffered.Text != wantAggregate {
		t.Fatalf("buffered aggregate=%q err=%v", buffered.Text, err)
	}
	stream := read(strings.TrimSuffix(body, "}") + `,"stream":true}`)
	var deltas strings.Builder
	completed := 0
	for line := range strings.SplitSeq(stream.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var event struct {
			Type, Delta string
			Response    replayResponse
		}
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			t.Fatal(err)
		}
		switch event.Type {
		case "response.output_text.delta":
			deltas.WriteString(event.Delta)
		case "response.completed":
			completed++
			if !reflect.DeepEqual(event.Response, buffered) {
				t.Fatalf("completed output=%s, buffered=%s", event.Response.Items, buffered.Items)
			}
		}
	}
	if completed != 1 || deltas.String() != wantDeltas || calls.Load() != 1 || cache.writes != 1 ||
		!bytes.Equal(before, cache.records[fresh.Cache.OperationHash].ProviderResult) {
		t.Fatalf("completed=%d deltas=%q calls=%d writes=%d", completed, deltas.String(), calls.Load(), cache.writes)
	}
	return fresh, buffered
}

func TestOpenAIContractReasoningOnlyAggregate(t *testing.T) {
	const body = `{"model":"fixture","input":"hello","harden":{"cache":"cache"}}`
	const reasoning = `{"type":"reasoning","id":"rs_1","summary":[],"extension":"keep"}`
	const opaque = `{"type":"future_item","vendor":true}`
	const message = `{"type":"message","id":"msg_original","role":"assistant","content":[{"type":"output_text","text":"answer"}]}`
	const unsolicited = `{"type":"web_search_call","status":"completed"}`
	t.Run("structured malformed reasoning summary", func(t *testing.T) {
		const structured = `{"model":"fixture","input":"hello","text":{"format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}}},"harden":{"cache":"cache"}}`
		const wire = `{"status":"completed","output_text":"{ \"n\": 1 }","output":[{"type":"reasoning","summary":"bad"}]}`
		checkNativeAggregateRejected(t, structured, wire)
	})
	t.Run("malformed reasoning summary alongside assistant message", func(t *testing.T) {
		const structured = `{"model":"fixture","input":"hello","text":{"format":{"type":"json_schema","name":"answer","strict":true,"schema":{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"],"additionalProperties":false}}},"harden":{"cache":"cache"}}`
		const wire = `{"status":"completed","output":[{"type":"reasoning","summary":"bad"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"{ \"n\": 1 }"}]}]}`
		checkNativeAggregateRejected(t, structured, wire)
	})
	t.Run("malformed message item ID", func(t *testing.T) {
		const wire = `{"status":"completed","output":[{"type":"message","id":7,"role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`
		checkNativeAggregateRejected(t, body, wire)
	})
	t.Run("malformed top-level response ID", func(t *testing.T) {
		const wire = `{"id":123,"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`
		checkNativeAggregateRejected(t, body, wire)
	})
	t.Run("explicit null summary text", func(t *testing.T) {
		const wire = `{"status":"completed","output_text":"answer","output":[{"type":"reasoning","summary":[{"type":"extension","text":null}]}]}`
		checkNativeAggregateRejected(t, body, wire)
	})
	t.Run("invalid reasoning role", func(t *testing.T) {
		const wire = `{"status":"completed","output_text":"answer","output":[{"type":"reasoning","summary":[{"text":"why"}],"role":null}]}`
		checkNativeAggregateRejected(t, body, wire)
	})
	t.Run("unsolicited search without a message", func(t *testing.T) {
		wire := `{"status":"completed","output_text":"answer","output":[` + reasoning + "," + unsolicited + "]}"
		checkNativeAggregateRejected(t, body, wire)
	})
	t.Run("unsolicited search with typeless null content", func(t *testing.T) {
		wire := `{"status":"completed","output_text":"answer","output":[` + unsolicited + `,{"role":"assistant","content":null}]}`
		checkNativeAggregateRejected(t, body, wire)
	})
	t.Run("null aggregate with valid assistant message", func(t *testing.T) {
		const structuredWire = `{"status":"completed","output_text":null,"output":[{"type":"message","id":"msg_original","role":"assistant","content":[{"type":"output_text","text":"{}"}]}]}`
		gate, _, cache, calls := searchGateway(t, "responses", []byte(structuredWire))
		srv := httptest.NewTLSServer(gate.Handler())
		t.Cleanup(srv.Close)
		hc, err := httpclient.New(httpclient.Config{BaseURL: srv.URL, APIKey: proxyTestToken, HTTPClient: srv.Client()})
		if err != nil {
			t.Fatal(err)
		}
		in := httpclient.ResponsesInput{
			Model:  "fixture",
			Input:  []httpclient.ResponseMessage{{Role: "user", Content: "hello"}},
			Text:   httpclient.ResponseText{Format: httpclient.ResponseFormat{Type: "json_schema", Name: "empty", Schema: json.RawMessage(`{"type":"object","properties":{},"required":[],"additionalProperties":false}`), Strict: true}},
			Harden: httpclient.ResponseControls{Cache: hardenllm.CacheModeCache},
		}
		for i := 0; i < 2; i++ {
			got, err := hc.Responses(t.Context(), in)
			if err != nil || got.OutputText != "{}" {
				t.Fatalf("attempt %d: got=%+v err=%v", i, got, err)
			}
		}
		if calls.Load() != 1 || cache.writes != 1 {
			t.Fatalf("calls=%d writes=%d", calls.Load(), cache.writes)
		}
		const structuredReq = `{"model":"fixture","input":[{"role":"user","content":"hello"}],"text":{"format":{"type":"json_schema","name":"empty","strict":true,"schema":{"type":"object","properties":{},"required":[],"additionalProperties":false}}},"harden":{"cache":"cache"}}`
		rawJSON := postOrdinary(gate, "/v1/responses", structuredReq)
		var bufferedFields map[string]json.RawMessage
		if rawJSON.Code != http.StatusOK || json.Unmarshal(rawJSON.Body.Bytes(), &bufferedFields) != nil || string(bufferedFields["output_text"]) != "null" {
			t.Fatalf("expected explicit null output_text in buffered JSON: status=%d body=%s", rawJSON.Code, rawJSON.Body)
		}
		rawSSE := postOrdinary(gate, "/v1/responses", strings.TrimSuffix(structuredReq, "}")+`,"stream":true}`)
		if rawSSE.Code != http.StatusOK || !strings.HasPrefix(rawSSE.Header().Get("Content-Type"), "text/event-stream") {
			t.Fatalf("expected SSE stream: status=%d content-type=%q", rawSSE.Code, rawSSE.Header().Get("Content-Type"))
		}
		completedCount := 0
		for line := range strings.SplitSeq(rawSSE.Body.String(), "\n") {
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			var event struct {
				Type     string                     `json:"type"`
				Response map[string]json.RawMessage `json:"response"`
			}
			if err := json.Unmarshal([]byte(data), &event); err != nil {
				t.Fatal(err)
			}
			if event.Type == "response.completed" {
				completedCount++
				if string(event.Response["output_text"]) != "null" {
					t.Fatalf("expected explicit null output_text in response.completed: %s", data)
				}
			}
		}
		if completedCount != 1 {
			t.Fatalf("completedCount=%d body=%s", completedCount, rawSSE.Body)
		}
	})
	t.Run("null status on assistant message", func(t *testing.T) {
		const wire = `{"status":"completed","output_text":"answer","output":[{"type":"message","id":"msg_original","status":null,"role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}`
		_, buffered := checkResponsesReplay(t, body, wire, "answer", "answer")
		var itemFields map[string]json.RawMessage
		if len(buffered.Items) != 1 || json.Unmarshal(buffered.Items[0], &itemFields) != nil || string(itemFields["status"]) != "null" {
			t.Fatalf("expected explicit null item status in delivered output: %s", buffered.Items)
		}
	})
	t.Run("native search typeless preliminary null content", func(t *testing.T) {
		const searchReq = `{"model":"fixture","input":"hello","tools":[{"type":"web_search"}],"harden":{"cache":"cache"}}`
		const wire = `{"status":"completed","output":[{"role":"assistant","content":null},{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","query":"q"}},{"type":"message","id":"msg_final","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"answer"}]}]}`
		checkResponsesReplay(t, searchReq, wire, "answer", "answer")
	})
	t.Run("cached record with malformed harden field rejected", func(t *testing.T) {
		wire := `{"status":"completed","output_text":"answer","output":[` + message + "]}"
		gate, client, cache, calls := searchGateway(t, "responses", []byte(wire))
		fresh, err := client.Call(t.Context(), publicResponsesRequest(t, body))
		if err != nil {
			t.Fatal(err)
		}
		row := cache.records[fresh.Cache.OperationHash]
		var stored map[string]any
		if err := json.Unmarshal(row.ProviderResult, &stored); err != nil {
			t.Fatal(err)
		}
		stored["nativeResponse"].(map[string]any)["harden"] = "spoof"
		row.ProviderResult, err = json.Marshal(stored)
		if err != nil {
			t.Fatal(err)
		}
		cache.records[fresh.Cache.OperationHash] = row
		w := postOrdinary(gate, "/v1/responses", body)
		if w.Code != http.StatusBadGateway || calls.Load() != 1 || cache.writes != 1 {
			t.Fatalf("HTTP=%d calls=%d writes=%d body=%s", w.Code, calls.Load(), cache.writes, w.Body)
		}
	})
	t.Run("unsolicited search with a message", func(t *testing.T) {
		wire := `{"status":"completed","output_text":"answer","output":[` + reasoning + "," + unsolicited + "," + message + "]}"
		fresh, buffered := checkResponsesReplay(t, body, wire, "answer", "answer")
		var output []httpclient.ResponseOutputItem
		for _, raw := range buffered.Items {
			var item httpclient.ResponseOutputItem
			if err := json.Unmarshal(raw, &item); err != nil {
				t.Fatal(err)
			}
			output = append(output, item)
		}
		if len(fresh.NativeResponse["output"].([]any)) != 2 || len(output) != 2 || output[0].Type != "reasoning" || output[1].Type != "message" || output[1].ID != "msg_original" {
			t.Fatalf("native=%v delivered=%s", fresh.NativeResponse, buffered.Items)
		}
	})
	for _, tc := range []struct {
		name     string
		items    []string
		existing bool
	}{
		{"reasoning", []string{reasoning}, false},
		{"omitted summary", []string{`{"type":"reasoning"}`}, false},
		{"optional summary fields", []string{`{"type":"reasoning","summary":[{"text":"why"},{"type":"summary_text"},{"vendor":"keep"}]}`}, false},
		{"case-sensitive summary extensions", []string{`{"type":"reasoning","summary":[{"text":"why","Type":42,"TEXT":false}]}`}, false},
		{"opaque item content and case variants", []string{`{"type":"reasoning","Summary":42}`, `{"type":"future_item","content":[{"text":7}],"action":"vendor"}`}, false},
		{"populated summary", []string{`{"type":"reasoning","summary":[{"type":"summary_text","text":"why","vendor":"keep"}],"extension":"keep"}`}, false},
		{"with extension", []string{reasoning, opaque}, false},
		{"existing message", []string{reasoning, message}, true},
		{"valid summary and extensions alongside existing message", []string{`{"type":"reasoning","summary":[{"type":"summary_text","text":"why","Type":42}],"Summary":99}`, `{"type":"future_item","content":[{"text":7}],"action":"vendor"}`, message}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := `{"status":"completed","output_text":"answer","output":[` + strings.Join(tc.items, ",") + "]}"
			fresh, buffered := checkResponsesReplay(t, body, wire, "answer", "answer")
			native := fresh.NativeResponse["output"].([]any)
			if fresh.Output != "answer" || len(native) != len(tc.items) {
				t.Fatalf("Go output=%v native=%v", fresh.Output, native)
			}
			messageIndex := len(tc.items)
			wantID := "msg_" + fresh.CallID
			if tc.existing {
				messageIndex--
				wantID = "msg_original"
			}
			if len(buffered.Items) != messageIndex+1 {
				t.Fatalf("delivered items=%s", buffered.Items)
			}
			for i := 0; i < messageIndex; i++ {
				var want, got map[string]any
				original := json.NewDecoder(strings.NewReader(tc.items[i]))
				original.UseNumber()
				if err := original.Decode(&want); err != nil {
					t.Fatal(err)
				}
				delivered := json.NewDecoder(bytes.NewReader(buffered.Items[i]))
				delivered.UseNumber()
				if err := delivered.Decode(&got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(native[i], want) {
					t.Fatalf("item %d: native=%v delivered=%v want=%v", i, native[i], got, want)
				}
			}
			var msg struct {
				ID, Role, Status, Type string
				Content                []httpclient.ResponseOutputContent
			}
			if err := json.Unmarshal(buffered.Items[messageIndex], &msg); err != nil {
				t.Fatal(err)
			}
			if msg.ID != wantID || msg.Role != "assistant" || msg.Status != "completed" || msg.Type != "message" ||
				len(msg.Content) != 1 || msg.Content[0].Type != "output_text" || msg.Content[0].Text != "answer" {
				t.Fatalf("projected assistant message=%s", buffered.Items[messageIndex])
			}
		})
	}
}

func checkNativeAggregateRejected(t *testing.T, body, wire string) {
	t.Helper()
	gate, _, cache, calls := searchGateway(t, "responses", []byte(wire))
	rec := postOrdinary(gate, "/v1/responses", body)
	var failure struct{ Error struct{ Code string } }
	if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil || rec.Code != 502 || failure.Error.Code != "NATIVE_OUTPUT_INVALID" || calls.Load() != 1 || cache.writes != 0 {
		t.Fatalf("HTTP=%d code=%q calls=%d writes=%d err=%v", rec.Code, failure.Error.Code, calls.Load(), cache.writes, err)
	}
}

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
