package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-403

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/prls-co/harden-llm/internal/cachekey"
	"github.com/prls-co/harden-llm/internal/retry"
)

func TestNativeAnswerAdmissionPreservesDeliveryContracts(t *testing.T) {
	t.Parallel()
	message := func(text string, phase string) map[string]any {
		return map[string]any{"type": "message", "phase": phase, "content": []any{
			map[string]any{"type": "output_text", "text": text},
		}}
	}
	tool := AssistantToolCall{ID: "call_native", ItemID: "fc_native", Type: "function", Function: FunctionCall{Name: "lookup", Arguments: `{"id":1}`}}
	toolItem := func(args string) map[string]any {
		return map[string]any{"type": "function_call", "id": tool.ItemID, "call_id": tool.ID, "name": tool.Function.Name, "arguments": args}
	}
	assistant := AssistantOutput{Content: "answer", ToolCalls: []AssistantToolCall{tool}}
	structured := map[string]any{"id": json.Number("9007199254740993")}
	const structuredText = ` {"id": 9007199254740993} `
	for _, tc := range []struct {
		name       string
		output     any
		text       string
		native     map[string]any
		search     *SearchResult
		structured bool
		reject     bool
	}{
		{name: "sparse alias and extension", output: "answer", native: map[string]any{
			"model": "upstream-model", "extension": map[string]any{"n": json.Number("9007199254740993")},
		}},
		{name: "aggregate selects answer across several items", output: "answer", native: map[string]any{
			"output_text": "answer", "output": []any{message("commentary", "commentary"), message("answer", "final_answer")},
		}},
		{name: "native search selects final message", output: "answer", search: nativeSearchFixture(), native: map[string]any{
			"output_text": "answer", "output": []any{message("commentary", "commentary"), message("answer", "final_answer")},
		}},
		{name: "native search rejects contradictory aggregate", output: "answer", search: nativeSearchFixture(), reject: true, native: map[string]any{
			"output_text": "commentary", "output": []any{message("commentary", "commentary"), message("answer", "final_answer")},
		}},
		{name: "typed assistant and tool call", output: assistant, native: map[string]any{
			"output_text": "answer", "output": []any{message("answer", ""), toolItem(tool.Function.Arguments)},
		}},
		{name: "contradictory tool arguments", output: assistant, reject: true, native: map[string]any{
			"output_text": "answer", "output": []any{message("answer", ""), toolItem(`{"id":2}`)},
		}},
		{name: "structured JSON equivalence keeps the original text", output: structured, text: structuredText, structured: true, native: map[string]any{
			"output_text": `{"id":9007199254740993.0}`, "output": []any{message(structuredText, "")},
		}},
		{name: "structured comparison preserves number precision", output: structured, text: structuredText, structured: true, reject: true, native: map[string]any{
			"output_text": `{"id":9007199254740992}`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := Call{CallType: "text", ModelID: "fixture"}
			policy := retry.Policy{MaxAttempts: 1, RetryOn: []retry.Category{}}
			if tc.structured {
				call.CallType = "structured"
				call.ValidateStructured = func(any) error { return nil }
			}
			cache := &singleEntryCache{}
			result := progressResult(tc.output, StreamDiagnostics{}, 1)
			result.AssistantText, result.NativeResponse, result.Search = tc.text, tc.native, tc.search
			invocation := Invocation{
				Binding: ResolvedConnection{Connection: progressConnection("primary")},
				Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache},
			}
			config := retry.Config{Policy: policy}
			executor := newScriptedExecutor(t, "v1", scriptedAttempt{result: result})
			fresh, err := Execute(t.Context(), executor, call, config, invocation)
			if tc.reject {
				var providerError *retry.ProviderError
				if !errors.As(err, &providerError) || providerError.Code != "NATIVE_OUTPUT_INVALID" || cache.writes != 0 || fresh.Output != nil {
					t.Fatalf("fresh=%#v writes=%d err=%v", fresh, cache.writes, err)
				}
				return
			}
			if err != nil || cache.writes != 1 || fresh.AssistantText != tc.text {
				t.Fatalf("fresh=%#v writes=%d err=%v", fresh, cache.writes, err)
			}
			cache.found = true
			replay, err := Execute(t.Context(), newScriptedExecutor(t, "v1"), call, config, invocation)
			if err != nil || !replay.Cache.Served || replay.AssistantText != tc.text {
				t.Fatalf("replay=%#v err=%v", replay, err)
			}
		})
	}
}
