package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-403

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/api"
	"github.com/prls-co/harden-llm/stateful"
	"github.com/tidwall/gjson"
)

type deliveryRow struct {
	ID, Public, Wire, Route, Accepted, Cache, Delivery, Expected string
}

const acceptedDeliveryText = `{"ok":true}`

func TestOpenAIContractDeliveryInteractions(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../../fixtures/interactions/public-delivery.json")
	if err != nil {
		t.Fatal(err)
	}
	var model struct{ Rows []deliveryRow }
	if err := json.Unmarshal(data, &model); err != nil || len(model.Rows) == 0 {
		t.Fatalf("read delivery rows: %v (%d rows)", err, len(model.Rows))
	}
	for _, row := range model.Rows {
		t.Run(row.ID, func(t *testing.T) {
			t.Parallel()
			testPublicDelivery(t, row)
		})
	}
}

func testPublicDelivery(t *testing.T, row deliveryRow) {
	t.Helper()
	paths := map[string]string{"chat": "/v1/chat/completions", "responses": "/v1/responses", "agent": "/v1/agent"}
	var dispatches atomic.Int32
	wantCalls := int32(1)
	if row.Accepted == "repair" {
		wantCalls = 2
	}
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := dispatches.Add(1)
		var input struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			http.Error(w, "invalid request", 400)
			return
		}
		model := "generator"
		if n == 2 {
			model = "repairer"
		}
		if matching := r.URL.Path == paths[row.Public]; matching != (row.Route == "matching") {
			t.Errorf("observed %s via %s contradicts fixture route %q", paths[row.Public], r.URL.Path, row.Route)
		}
		if r.URL.Path != paths[row.Wire] || input.Model != model || n > wantCalls {
			t.Errorf("dispatch %d: %s %q, want %s %q (%d calls)", n, r.URL.Path, input.Model, paths[row.Wire], model, wantCalls)
		}
		answer, inputTokens := acceptedDeliveryText, 2
		if n == 1 && row.Accepted == "repair" {
			answer, inputTokens = `{"ok":"incorrect type"}`, 19
		}
		w.Header().Set("Content-Type", "application/json")
		if row.Wire == "chat" {
			fmt.Fprintf(w, `{"id":"chatcmpl-provider","model":"provider-model","created":101,"object":"chat.completion","extension":"provider","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":%q}}],"usage":{"prompt_tokens":%d,"completion_tokens":3,"total_tokens":%d}}`, answer, inputTokens, inputTokens+3)
		} else {
			fmt.Fprintf(w, `{"id":"resp_provider","model":"provider-model","created_at":101,"object":"response","status":"completed","extension":"provider","output":[{"id":"msg_provider","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":%q,"annotations":[]}]}],"usage":{"input_tokens":%d,"output_tokens":3,"total_tokens":%d}}`, answer, inputTokens, inputTokens+3)
		}
	}))
	defer upstream.Close()
	cache := &countedContractCache{projectionCache: projectionCache{records: map[string]hardenllm.CacheRecord{}}}
	opts := contractClientOptions(upstream)
	switch row.Wire {
	case "chat":
		opts.Connections[0].Protocol = "chat-completions"
	case "agent":
		opts.Connections[0].Provider = "perplexity"
	}
	opts.Cache = cache
	client, err := stateful.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	gateway := newContractAPI(t, upstream)
	gateway.clientForKey = func(string) (*hardenllm.Client, error) { return client, nil }
	send := func(format string, hit bool, producer deliveryIdentity) deliveryIdentity {
		t.Helper()
		w := postOrdinary(gateway, paths[row.Public], deliveryRequest(row.Public, format))
		if w.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body)
		}
		wantReads, wantHeader := 1, ""
		if hit {
			wantReads, wantHeader = 2, "harden-llm; hit"
		}
		if dispatches.Load() != wantCalls || cache.reads != wantReads || cache.writes != 1 || w.Header().Get("Cache-Status") != wantHeader {
			t.Fatalf("delivery effects: dispatches=%d reads=%d writes=%d Cache-Status=%q, want %d/%d/1/%q", dispatches.Load(), cache.reads, cache.writes, w.Header().Get("Cache-Status"), wantCalls, wantReads, wantHeader)
		}
		return checkDelivery(t, row, w, format, hit, producer)
	}
	var producer deliveryIdentity
	if row.Cache == "hit" {
		producer = send("json", false, producer)
	}
	send(row.Delivery, row.Cache == "hit", producer)
}

func deliveryRequest(public, format string) string {
	const schema = `"name":"answer","schema":{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}`
	fields := `"input":"hello","text":{"format":{"type":"json_schema",` + schema + `}}`
	if public == "chat" {
		fields = `"messages":[{"role":"user","content":"hello"}],"response_format":{"type":"json_schema","json_schema":{` + schema + `}}`
		if format == "sse" {
			fields += `,"stream_options":{"include_usage":true}`
		}
	}
	const harden = `"harden":{"cache":"cache","diagnostics":true,"recovery":{"maxAttempts":2,"retryOn":[],"backoff":{"baseDelayMs":0,"maxDelayMs":0},"jsonRepair":{"initial":{"source":"model","upstream":"cpa","modelId":"repairer"},"escalation":null},"rerun":null}}`
	return fmt.Sprintf(`{"model":"generator",%s,"stream":%t,%s}`, fields, format == "sse", harden)
}

type deliveryIdentity struct {
	execution string
	created   int64
}

func checkDelivery(t *testing.T, row deliveryRow, w *httptest.ResponseRecorder, format string, hit bool, producer deliveryIdentity) deliveryIdentity {
	t.Helper()
	body := gjson.ParseBytes(w.Body.Bytes())
	usage, diagnostics := body.Get("usage"), body.Get("harden")
	var chunks []gjson.Result
	if format == "sse" {
		if w.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatal("SSE content type:", w.Header())
		}
		chunks = deliveryFrames(t, w.Body.String(), row.Public)
		if row.Public == "responses" {
			body = chunks[len(chunks)-1].Get("response")
			usage, diagnostics = body.Get("usage"), body.Get("harden")
		} else {
			body = chunks[0]
			usage, diagnostics = chunks[len(chunks)-1].Get("usage"), chunks[len(chunks)-2].Get("harden")
		}
	} else if !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") {
		t.Fatal("JSON content type:", w.Header())
	}
	execution := diagnostics.Get("execution_id").String()
	if execution == "" || (hit && execution == producer.execution) {
		t.Fatalf("expected distinct delivery execution ID, got %q (producer %q)", execution, producer.execution)
	}
	deliveryFields(t, diagnostics, map[string]any{"cache.served": hit})
	if !hit {
		producer.execution = execution
	}
	wantID, itemID, createdField := "resp_"+producer.execution, "msg_"+producer.execution, "created_at"
	if row.Public == "chat" {
		wantID, createdField = "chatcmpl-"+producer.execution, "created"
	}
	created := body.Get(createdField).Int()
	model := "generator"
	switch row.Expected {
	case "native":
		model, itemID = "provider-model", "msg_provider"
		wantID = map[string]string{"chat": "chatcmpl-provider", "responses": "resp_provider"}[row.Public]
		if created != 101 {
			t.Errorf("native creation time = %d, want 101", created)
		}
	case "normalized":
		if created <= 101 {
			t.Errorf("normalized creation time = %d", created)
		}
	default:
		t.Fatalf("unknown expected projection %q", row.Expected)
	}
	if hit && created != producer.created {
		t.Errorf("cache replay creation time = %d, want producer time %d", created, producer.created)
	}
	producer.created = created
	if row.Public == "responses" || format == "json" {
		schema := map[string]string{"chat": "ChatCompletion", "responses": "Response"}[row.Public]
		if err := api.Validate(schema, []byte(body.Raw)); err != nil {
			t.Fatal(err)
		}
		if row.Expected == "native" {
			deliveryFields(t, body, map[string]any{"extension": "provider"})
		} else if body.Get("extension").Exists() {
			t.Error("normalized delivery retained provider-only extension")
		}
	}
	deliveryFields(t, body, map[string]any{"id": wantID, "model": model, createdField: int(created)})
	if row.Public == "responses" {
		checkResponsesDelivery(t, body, usage, chunks, wantID, itemID, model, created)
	} else {
		checkChatDelivery(t, body, usage, chunks, wantID, model, created)
	}
	return producer
}

func checkResponsesDelivery(t *testing.T, body, usage gjson.Result, chunks []gjson.Result, wantID, itemID, model string, created int64) {
	t.Helper()
	deliveryFields(t, usage, map[string]any{"input_tokens": 2, "output_tokens": 3, "total_tokens": 5})
	deliveryFields(t, body, map[string]any{"object": "response", "status": "completed", "output_text": acceptedDeliveryText, "output.#": 1, "output.0.id": itemID, "output.0.type": "message", "output.0.status": "completed", "output.0.role": "assistant", "output.0.content.#": 1, "output.0.content.0.type": "output_text", "output.0.content.0.text": acceptedDeliveryText})
	if chunks != nil {
		for _, frame := range chunks[:2] {
			deliveryFields(t, frame, map[string]any{"response.id": wantID, "response.model": model, "response.created_at": int(created), "response.status": "in_progress"})
		}
		for _, frame := range chunks[2 : len(chunks)-1] {
			deliveryFields(t, frame, map[string]any{"output_index": 0})
		}
		deliveryFields(t, chunks[2], map[string]any{"item.id": itemID, "item.status": "in_progress"})
		for _, frame := range chunks[3 : len(chunks)-2] {
			deliveryFields(t, frame, map[string]any{"item_id": itemID, "content_index": 0})
		}
		checkDeliveryDeltas(t, chunks[4:len(chunks)-4], "delta")
		deliveryFields(t, chunks[len(chunks)-4], map[string]any{"text": acceptedDeliveryText})
		deliveryFields(t, chunks[len(chunks)-3], map[string]any{"part.text": acceptedDeliveryText})
		if !reflect.DeepEqual(chunks[len(chunks)-2].Get("item").Value(), body.Get("output.0").Value()) {
			t.Error("response.output_item.done differs from response.completed output")
		}
	}
}

func checkChatDelivery(t *testing.T, body, usage gjson.Result, chunks []gjson.Result, wantID, model string, created int64) {
	t.Helper()
	deliveryFields(t, usage, map[string]any{"prompt_tokens": 2, "completion_tokens": 3, "total_tokens": 5})
	if chunks == nil {
		deliveryFields(t, body, map[string]any{"object": "chat.completion", "choices.#": 1, "choices.0.index": 0, "choices.0.message.role": "assistant", "choices.0.message.content": acceptedDeliveryText, "choices.0.finish_reason": "stop"})
	} else {
		for _, chunk := range chunks {
			deliveryFields(t, chunk, map[string]any{"id": wantID, "model": model, "created": int(created), "object": "chat.completion.chunk"})
		}
		deliveryFields(t, chunks[0], map[string]any{"choices.0.index": 0, "choices.0.delta.role": "assistant"})
		for _, chunk := range chunks[1 : len(chunks)-2] {
			deliveryFields(t, chunk, map[string]any{"choices.0.index": 0})
		}
		checkDeliveryDeltas(t, chunks[1:len(chunks)-2], "choices.0.delta.content")
		deliveryFields(t, chunks[len(chunks)-2], map[string]any{"choices.0.index": 0, "choices.0.finish_reason": "stop"})
		deliveryFields(t, chunks[len(chunks)-1], map[string]any{"choices.#": 0})
	}
}

// The SSE wire order and public JSON fields are independent of the gateway projectors.
func deliveryFrames(t *testing.T, body, public string) []gjson.Result {
	t.Helper()
	frames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
	var chunks []gjson.Result
	if public == "chat" {
		if len(frames) < 5 || frames[len(frames)-1] != "data: [DONE]" {
			t.Fatalf("unexpected Chat SSE frames: %q", frames)
		}
		frames = frames[:len(frames)-1]
	} else if len(frames) < 9 {
		t.Fatalf("unexpected Responses SSE frames: %q", frames)
	}
	var names []string
	if public == "responses" {
		names = []string{"response.created", "response.in_progress", "response.output_item.added", "response.content_part.added"}
		for len(names) < len(frames)-4 {
			names = append(names, "response.output_text.delta")
		}
		names = append(names, "response.output_text.done", "response.content_part.done", "response.output_item.done", "response.completed")
	}
	for i, frame := range frames {
		prefix := "data: "
		if public == "responses" {
			prefix = "event: " + names[i] + "\ndata: "
		}
		payload, ok := strings.CutPrefix(frame, prefix)
		if !ok || !gjson.Valid(payload) {
			t.Fatalf("invalid SSE frame %d, want %q: %q", i, prefix, frame)
		}
		chunk := gjson.Parse(payload)
		if public == "responses" {
			deliveryFields(t, chunk, map[string]any{"type": names[i], "sequence_number": i})
		}
		chunks = append(chunks, chunk)
	}
	return chunks
}

func checkDeliveryDeltas(t *testing.T, chunks []gjson.Result, path string) {
	t.Helper()
	var text strings.Builder
	for _, frame := range chunks {
		field := frame.Get(path)
		if field.Type != gjson.String {
			t.Fatalf("%s is not a text delta: %s", path, frame.Raw)
		}
		text.WriteString(field.String())
	}
	if text.String() != acceptedDeliveryText {
		t.Errorf("streamed text = %q, want %q", text.String(), acceptedDeliveryText)
	}
}

func deliveryFields(t *testing.T, actual gjson.Result, fields map[string]any) {
	t.Helper()
	for path, expected := range fields {
		if n, ok := expected.(int); ok {
			expected = float64(n)
		}
		field := actual.Get(path)
		if !field.Exists() || !reflect.DeepEqual(field.Value(), expected) {
			t.Errorf("%s = %s, want %#v", path, field.Raw, expected)
		}
	}
}
