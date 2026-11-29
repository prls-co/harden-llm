//go:build integration

package httpapi

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-441

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	hardenllm "github.com/prls-co/harden-llm"
	"github.com/prls-co/harden-llm/stateful"
)

func testReferenceRecoveryReplay(t *testing.T) {
	// The local provider supplies different token and cost amounts at each model,
	// so substituting historical charges for the current dispatch is observable.
	type modelReply struct {
		text          string
		input, output int
		cost          float64
	}
	replies := map[string]modelReply{
		"original-model": {`{"ok":false}`, 10, 1, 0.125},
		"rerun-model":    {`{"ok":false}`, 20, 2, 0.25},
		"repair-model":   {`{"ok":true}`, 40, 4, 0.5},
	}
	var mu sync.Mutex
	var dispatches []string
	f := referenceHTTPConfigured(t, true, false, nil, func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model  string
			Stream bool
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/responses" || json.NewDecoder(r.Body).Decode(&request) != nil {
			http.Error(w, "unexpected provider request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		dispatches = append(dispatches, request.Model)
		mu.Unlock()
		reply, ok := replies[request.Model]
		if !ok {
			http.Error(w, "unexpected provider model", http.StatusBadRequest)
			return
		}
		body := fmt.Sprintf(`{"id":"resp_fixture","object":"response","status":"completed","model":%q,"output":[{"type":"message","content":[{"type":"output_text","text":%q}]}],"usage":{"input_tokens":%d,"output_tokens":%d,"total_tokens":%d,"cost":%g}}`, request.Model, reply.text, reply.input, reply.output, reply.input+reply.output, reply.cost)
		if request.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", body)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	})
	input := stateful.RunInput{
		ProfileID: "CPA Responses", ModelID: "original-model", UserPrompt: "Return the accepted object.",
		CallType: hardenllm.CallTypeStructured, CacheMode: hardenllm.CacheModeCache,
		Schema: json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean","enum":[true]}},"required":["ok"],"additionalProperties":false}`),
		RecoveryPolicy: json.RawMessage(`{"maxAttempts":3,"retryOn":[],"backoff":{"baseDelayMs":0,"maxDelayMs":0},"jsonRepair":null,
			"rerun":{"target":{"source":"profile","profileId":"Repair Provider","modelId":"rerun-model"},
			"jsonRepair":{"initial":{"source":"profile","profileId":"CPA Responses","modelId":"repair-model"},"escalation":null}}}`),
	}

	var fresh struct{ Result stateful.RunOutput }
	referenceBody(t, f.request(t, f.keyA, "POST", "/api/v1/run", input, ""), 200, "RunEnvelope", &fresh)
	assertModels := func(want ...string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(dispatches, want) {
			t.Fatalf("provider dispatches = %v, want %v", dispatches, want)
		}
	}
	assertModels("original-model", "rerun-model", "repair-model")
	if !fresh.Result.Cache.Written || fresh.Result.ResultSource.Kind != "provider" || fresh.Result.ResultSource.AttemptNumber != 3 ||
		fresh.Result.Accounting.Provider.Usage.TotalTokens != 77 || fresh.Result.Accounting.Provider.Cost.KnownSubtotalUSD != 0.875 ||
		fresh.Result.History.Status != "saved" {
		t.Fatalf("fresh run: cache=%+v source=%+v provider=%+v history=%+v", fresh.Result.Cache, fresh.Result.ResultSource, fresh.Result.Accounting.Provider, fresh.Result.History)
	}

	events := readReferenceEvents(t, f.request(t, f.keyA, "POST", "/api/v1/run", input, "text/event-stream"))
	assertModels("original-model", "rerun-model", "repair-model", "original-model")
	if len(events) < 3 || events[len(events)-2].Type != "run.completed" || events[len(events)-1].Type != "history.recorded" {
		t.Fatalf("missing successful terminal and recording events: %+v", events)
	}
	for _, event := range events[:len(events)-2] {
		if event.Type != "run.started" && event.Type != "run.progress" {
			t.Fatalf("unexpected %s at sequence %d before completion", event.Type, event.Sequence)
		}
	}
	var last struct {
		RunID, Stage, Branch string
		Terminal             bool
		Attempt              *int
		AttemptsUsed         int
		Attempts             []struct{ Stage string }
	}
	progress := events[len(events)-3]
	if err := json.Unmarshal(progress.Data, &last); err != nil {
		t.Fatal(err)
	}
	if progress.Type != "run.progress" || !last.Terminal || last.Stage != "rerun.generate" || last.Branch != "rerun" ||
		last.Attempt != nil || last.AttemptsUsed != 1 || len(last.Attempts) != 1 || last.Attempts[0].Stage != "original.generate" {
		t.Fatalf("rerun progress reported the wrong work: %+v", last)
	}
	var terminal struct{ Result json.RawMessage }
	if err := json.Unmarshal(events[len(events)-2].Data, &terminal); err != nil {
		t.Fatal(err)
	}
	var replay stateful.RecordedRunOutput
	if err := json.Unmarshal(terminal.Result, &replay); err != nil {
		t.Fatal(err)
	}
	var recording stateful.RecordingOutcome
	if err := json.Unmarshal(events[len(events)-1].Data, &recording); err != nil || recording.Status != "saved" || recording.RunID != replay.RunID {
		t.Fatalf("replay recording = %+v, err = %v", recording, err)
	}
	if progress.RunID != replay.RunID || replay.RunID == fresh.Result.RunID || last.RunID != replay.RunID || !replay.Cache.Served || replay.Cache.Written ||
		replay.ResultSource.Kind != "cache" || replay.ResultSource.AttemptNumber != 0 || !replay.ProviderInvoked ||
		replay.Diagnostics == nil || replay.Diagnostics.Stage != "rerun.generate" || replay.Diagnostics.Branch != "rerun" ||
		replay.Diagnostics.AttemptsUsed != 1 || len(replay.Attempts) != 1 || replay.Attempts[0].Target.ModelID != "original-model" {
		t.Fatalf("unexpected replay result: %+v", replay)
	}
	for _, result := range []stateful.RecordedRunOutput{fresh.Result.RecordedRunOutput, replay} {
		generation, producer := result.GenerationTarget, result.ResultSource.Producer
		if generation == nil || generation.ProfileID != "Repair Provider" || generation.ModelID != "rerun-model" ||
			producer == nil || producer.ProfileID != "CPA Responses" || producer.ModelID != "repair-model" ||
			result.Accounting.Result.Usage.TotalTokens != 44 || result.Accounting.Result.Cost.KnownSubtotalUSD != 0.5 {
			t.Fatalf("generation=%+v producer=%+v result ledger=%+v", generation, producer, result.Accounting.Result)
		}
		if output, ok := result.Output.(map[string]any); !ok || output["ok"] != true {
			t.Fatalf("accepted repair output = %#v", result.Output)
		}
	}
	var history stateful.HistoryRecord
	referenceBody(t, f.request(t, f.keyA, "GET", "/api/v1/history/"+replay.RunID, nil, ""), 200, "HistoryRecord", &history)
	if replay.Accounting.Provider.Usage.TotalTokens != 11 || replay.Accounting.Provider.Cost.KnownSubtotalUSD != 0.125 ||
		history.Summary.ProviderTokens != 11 || history.Summary.ResultTokens != 44 || history.Summary.KnownCostUSD != 0.125 ||
		!bytes.Equal(canonicalReferenceJSON(t, terminal.Result), canonicalReferenceJSON(t, history.Result)) {
		t.Fatalf("terminal and history disagree with replay: provider=%+v summary=%+v history=%s", replay.Accounting.Provider, history.Summary, history.Result)
	}
}
