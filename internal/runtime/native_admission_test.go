package runtime

// SPEC-HARDEN-LLM-SELF-HOSTED-TESTS-001 TEST-403

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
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
	aggregate := func(items ...any) map[string]any {
		return map[string]any{"output_text": "answer", "output": items}
	}
	reasoning := map[string]any{"type": "reasoning"}
	structuredSummary := func(summary any) map[string]any {
		return map[string]any{"output_text": structuredText, "output": []any{map[string]any{"type": "reasoning", "summary": summary}}}
	}
	for _, tc := range []struct {
		name       string
		output     any
		text       string
		native     map[string]any
		search     *SearchResult
		structured bool
		protocol   string
		reject     bool
	}{
		{name: "verified aggregate with reasoning", output: "answer", native: aggregate(reasoning)},
		{name: "structured summary string", structured: true, output: structured, native: structuredSummary("bad"), reject: true},
		{name: "reasoning ID incompatible with delivery", output: "answer", native: aggregate(map[string]any{"type": "reasoning", "id": 7}), reject: true},
		{name: "reasoning null ID", output: "answer", native: aggregate(map[string]any{"type": "reasoning", "id": nil}), reject: true},
		{name: "reasoning null role", output: "answer", native: aggregate(map[string]any{"type": "reasoning", "role": nil}), reject: true},
		{name: "metadata numeric call ID", output: "answer", native: aggregate(map[string]any{"type": "future_item", "call_id": 7}), reject: true},
		{name: "metadata object name", output: "answer", native: aggregate(map[string]any{"type": "future_item", "name": map[string]any{}}), reject: true},
		{name: "metadata null arguments", output: "answer", native: aggregate(map[string]any{"type": "future_item", "arguments": nil}), reject: true},
		{name: "metadata wrong content shape", output: "answer", native: aggregate(map[string]any{"type": "future_item", "content": "bad"}), reject: true},
		{name: "metadata malformed content member", output: "answer", native: aggregate(map[string]any{"type": "future_item", "content": []any{7}}), reject: true},
		{name: "metadata nullable content", output: "answer", native: aggregate(map[string]any{"type": "reasoning", "content": nil})},
		{name: "reasoning nullable status", output: "answer", native: aggregate(map[string]any{"type": "reasoning", "status": nil})},
		{name: "reasoning status incompatible with delivery", output: "answer", native: aggregate(map[string]any{"type": "reasoning", "status": map[string]any{}}), reject: true},
		{name: "structured summary nonobject", structured: true, output: structured, native: structuredSummary([]any{1}), reject: true},
		{name: "structured summary invalid text", structured: true, output: structured, native: structuredSummary([]any{map[string]any{"type": "summary_text", "text": 7}}), reject: true},
		{name: "structured summary null type", structured: true, output: structured, native: structuredSummary([]any{map[string]any{"type": nil}}), reject: true},
		{name: "structured summary null text", structured: true, output: structured, native: structuredSummary([]any{map[string]any{"type": "extension", "text": nil}}), reject: true},
		{name: "structured summary optional fields", structured: true, output: structured, native: structuredSummary([]any{map[string]any{"text": "why"}, map[string]any{"type": "summary_text"}, map[string]any{"vendor": "keep"}})},
		{name: "structured summary extension", structured: true, output: structured, native: structuredSummary([]any{map[string]any{"type": "summary_text", "text": "why", "vendor": "keep"}})},
		{name: "mixed message with malformed reasoning summary", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "reasoning", "summary": "bad"}, message("answer", "")}}, reject: true},
		{name: "mixed message with nonstring summary text", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "reasoning", "summary": []any{map[string]any{"type": "summary_text", "text": 7}}}, message("answer", "")}}, reject: true},
		{name: "mixed message with null summary text", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "reasoning", "summary": []any{map[string]any{"type": "extension", "text": nil}}}, message("answer", "")}}, reject: true},
		{name: "mixed message with numeric reasoning ID", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "reasoning", "id": 7}, message("answer", "")}}, reject: true},
		{name: "mixed message with malformed future item content", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "future_item", "content": "bad"}, message("answer", "")}}, reject: true},
		{name: "mixed message with numeric future call ID", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "future_item", "call_id": 7}, message("answer", "")}}, reject: true},
		{name: "mixed message with top-level refusal item", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "refusal"}, message("answer", "")}}, reject: true},
		{name: "message with numeric ID", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "message", "id": 7, "content": []any{map[string]any{"type": "output_text", "text": "answer"}}}}}, reject: true},
		{name: "message with null ID", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "message", "id": nil, "content": []any{map[string]any{"type": "output_text", "text": "answer"}}}}}, reject: true},
		{name: "function call with numeric item ID", output: assistant, native: map[string]any{"output_text": "answer", "output": []any{message("answer", ""), map[string]any{"type": "function_call", "id": 7, "call_id": tool.ID, "name": tool.Function.Name, "arguments": tool.Function.Arguments}}}, reject: true},
		{name: "top-level numeric response ID", output: "answer", native: map[string]any{"id": 123, "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level null response ID", output: "answer", native: map[string]any{"id": nil, "output_text": "answer"}, reject: true},
		{name: "top-level wrong response object", output: "answer", native: map[string]any{"object": "chat.completion", "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level noninteger created_at", output: "answer", native: map[string]any{"created_at": "yesterday", "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level fractional created_at", output: "answer", native: map[string]any{"created_at": json.Number("12.5"), "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level numeric model", output: "answer", native: map[string]any{"model": 7, "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level null parallel_tool_calls", output: "answer", native: map[string]any{"parallel_tool_calls": nil, "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level nonobject usage", output: "answer", native: map[string]any{"usage": "bad", "output": []any{message("answer", "")}}, reject: true},
		{name: "top-level integer created_at and nullable usage", output: "answer", native: map[string]any{"id": "resp_ok", "object": "response", "created_at": json.Number("123"), "model": "m", "parallel_tool_calls": false, "usage": nil, "output": []any{message("answer", "")}}},
		{name: "aggregate contradicts Go output", output: "different", native: aggregate(reasoning), reject: true},
		{name: "aggregate with empty array", output: "answer", native: aggregate([]any{}...), reject: true},
		{name: "aggregate with empty message", output: "answer", native: aggregate(message("", "")), reject: true},
		{name: "aggregate with untyped empty item", output: "answer", native: aggregate(map[string]any{}), reject: true},
		{name: "aggregate with malformed item", output: "answer", native: aggregate(42), reject: true},
		{name: "aggregate with refusal item", output: "answer", native: aggregate(map[string]any{"type": "refusal"}), reject: true},
		{name: "aggregate with refused message", output: "answer", native: aggregate(map[string]any{"type": "message", "content": []any{map[string]any{"type": "refusal"}}}), reject: true},
		{name: "aggregate with missing tool handoff", output: assistant, native: aggregate(reasoning), reject: true},
		{name: "aggregate with unexpected tool handoff", output: "answer", native: aggregate(toolItem(tool.Function.Arguments)), reject: true},
		{name: "aggregate with search call only", output: "answer", native: aggregate(map[string]any{"type": "web_search_call"}), reject: true},
		{name: "aggregate with search missing final answer", output: "answer", native: aggregate(reasoning), search: nativeSearchFixture(), reject: true},
		{name: "unknown native protocol", protocol: "other", output: "a", native: map[string]any{"output_text": "a"}, reject: true},
		{name: "nonterminal native message", output: "a", native: map[string]any{"output": []any{map[string]any{"type": "message", "status": "in_progress", "content": []any{map[string]any{"text": "a"}}}}}, reject: true},
		{name: "wrong role", protocol: "chat-completions", output: "a", native: map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "user", "content": "a"}}}}, reject: true},
		{name: "nonzero choice", protocol: "chat-completions", output: "a", native: map[string]any{"choices": []any{map[string]any{"index": 1, "message": map[string]any{"content": "a"}}}}, reject: true},
		{name: "unfinished choice", protocol: "chat-completions", output: "a", native: map[string]any{"choices": []any{map[string]any{"finish_reason": "length", "message": map[string]any{"content": "a"}}}}, reject: true},
		{name: "no native map conflicting assistant text", output: "answer", text: "different", reject: true},
		{name: "empty supplied output", output: "answer", native: map[string]any{"output": []any{}}, reject: true},
		{name: "explicit null aggregate", output: "answer", native: map[string]any{"output_text": nil}, reject: true},
		{name: "failed sparse response", output: "answer", native: map[string]any{"status": "failed"}, reject: true},
		{name: "incomplete details", output: "answer", native: map[string]any{"status": "completed", "incomplete_details": map[string]any{"reason": "max_output_tokens"}}, reject: true},
		{name: "typed assistant missing calls in native message", output: assistant, native: map[string]any{"output": []any{message("answer", "")}}, reject: true},
		{name: "content only typed assistant", output: AssistantOutput{Content: "answer"}, native: map[string]any{"output": []any{message("answer", "")}}},
		{name: "pointer typed assistant retains its type", output: &AssistantOutput{Content: "answer"}, native: map[string]any{"output": []any{message("answer", "")}}},
		{name: "parsed aliases conflict", output: structured, structured: true, native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"parsed": structured, "json": false}}}}}, reject: true},
		{name: "explicit null message discriminator", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": nil, "content": []any{map[string]any{"text": "answer"}}}}}, reject: true},
		{name: "explicit null part discriminator", output: "answer", native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"type": nil, "text": "answer"}}}}}, reject: true},
		{name: "unknown part cannot supply the answer", output: "answer", native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"type": "future_part", "text": "answer"}}}}}, reject: true},
		{name: "parsed value contradicts explicitly empty display", output: structured, structured: true, native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"type": "output_text", "text": "", "parsed": structured}}}}}, reject: true},
		{name: "trailing refusal after parsed", output: structured, structured: true, native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"parsed": structured}, map[string]any{"type": "refusal"}}}}}, reject: true},
		{name: "trailing malformed function after parsed", output: structured, structured: true, native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"parsed": structured}}}, map[string]any{"type": "function_call"}}}, reject: true},
		{name: "null aggregate with assistant message", output: "answer", native: map[string]any{"output_text": nil, "output": []any{message("answer", "")}}},
		{name: "null aggregate with tool call", output: AssistantOutput{ToolCalls: []AssistantToolCall{tool}}, native: map[string]any{"output_text": nil, "output": []any{toolItem(tool.Function.Arguments)}}},
		{name: "null aggregate without items", output: "answer", native: map[string]any{"output_text": nil}, reject: true},
		{name: "null aggregate with reasoning-only items", output: "answer", native: map[string]any{"output_text": nil, "output": []any{map[string]any{"type": "reasoning", "summary": []any{}}}}, reject: true},
		{name: "non-string aggregate", output: "answer", native: map[string]any{"output_text": 7, "output": []any{message("answer", "")}}, reject: true},
		{name: "null status on assistant message", output: "answer", native: map[string]any{"output": []any{map[string]any{"type": "message", "status": nil, "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "answer"}}}}}},
		{name: "null status on function call", output: AssistantOutput{ToolCalls: []AssistantToolCall{tool}}, native: map[string]any{"output": []any{map[string]any{"type": "function_call", "status": nil, "id": tool.ItemID, "call_id": tool.ID, "name": tool.Function.Name, "arguments": tool.Function.Arguments}}}},
		{name: "typeless null-content item alongside message", output: "answer", native: map[string]any{"output": []any{map[string]any{"role": "assistant", "content": nil}, message("answer", "")}}},
		{name: "typeless content-bearing message item", output: "answer", native: map[string]any{"output": []any{map[string]any{"content": []any{map[string]any{"text": "answer"}}}}}},
		{name: "reserved harden field in retained responses envelope", output: "answer", native: map[string]any{"harden": "spoof", "output": []any{message("answer", "")}}, reject: true},
		{name: "reserved harden field in retained chat envelope", output: "answer", protocol: ProtocolOpenAIChatCompletions, native: map[string]any{"harden": "spoof", "choices": []any{map[string]any{"message": map[string]any{"content": "answer"}}}}, reject: true},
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
			call := Call{CallType: CallTypeText, ModelID: "fixture"}
			policy := retry.Policy{MaxAttempts: 1, RetryOn: []retry.Category{}}
			if tc.structured {
				call.CallType = CallTypeStructured
				call.ValidateStructured = func(any) error { return nil }
			}
			cache := &singleEntryCache{}
			result := progressResult(tc.output, StreamDiagnostics{}, 1)
			result.AssistantText, result.NativeResponse, result.Search = tc.text, tc.native, tc.search
			invocation := Invocation{
				Binding: ResolvedConnection{Connection: progressConnection("primary")},
				Cache:   CacheOptions{Store: cache, Mode: cachekey.ModeCache},
			}
			if tc.protocol != "" {
				invocation.Binding.Connection.APIInferenceType = tc.protocol
			}
			config := retry.Config{Policy: policy}
			executor := newScriptedExecutor(t, "v1", scriptedAttempt{result: result})
			fresh, err := Execute(t.Context(), executor, call, config, invocation)
			if tc.reject {
				var providerError *retry.ProviderError
				if !errors.As(err, &providerError) || providerError.Code != "NATIVE_OUTPUT_INVALID" || cache.writes != 0 || fresh.Output != nil {
					t.Fatalf("fresh=%#v writes=%d err=%v", fresh, cache.writes, err)
				}
				cache.hash, cache.version, cache.found = fresh.Cache.OperationHash, fresh.Cache.Version, true
				cache.record = CachedResult{ProviderResult: result, GenerationTarget: fresh.GenerationTarget, Producer: fresh.GenerationTarget, CompletedBy: CompletedByGeneration}
				got, err := Execute(t.Context(), newScriptedExecutor(t, "v1"), call, config, invocation)
				if !errors.Is(err, ErrCacheIntegrity) || cache.writes != 0 || got.Output != nil || got.Cache.Served {
					t.Fatalf("cached rejected result=%v err=%v", got.Output, err)
				}
				return
			}
			if err != nil || cache.writes != 1 || fresh.AssistantText != tc.text {
				t.Fatalf("fresh=%#v writes=%d err=%v", fresh, cache.writes, err)
			}
			if reflect.TypeOf(fresh.Output) != reflect.TypeOf(tc.output) {
				t.Fatalf("fresh output type = %T, want %T", fresh.Output, tc.output)
			}
			cache.enableReplay()
			replay, err := Execute(t.Context(), newScriptedExecutor(t, "v1"), call, config, invocation)
			if err != nil || !replay.Cache.Served || replay.AssistantText != tc.text {
				t.Fatalf("replay=%#v err=%v", replay, err)
			}
		})
	}
	if out := ExtractNativeOutput("responses", map[string]any{"output_text": "ok"}, false); out.Malformed || out.Text != "ok" {
		t.Fatalf("shorthand responses protocol rejected by ExtractNativeOutput: %+v", out)
	}
	if out := ExtractNativeOutput("chat-completions", map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "ok"}}}}, false); out.Malformed || out.Text != "ok" {
		t.Fatalf("shorthand chat-completions protocol rejected by ExtractNativeOutput: %+v", out)
	}
	if err := ValidateResponsesAdmissionItems(map[string]any{"output_text": "answer", "output": []any{map[string]any{"type": "web_search_call", "status": "completed"}, map[string]any{}}}, false); err == nil {
		t.Fatal("ValidateResponsesAdmissionItems accepted a typeless non-content item alongside an unsolicited search call")
	}
	if err := ValidateResponsesAdmissionItems(map[string]any{"output_text": "answer", "output": []any{map[string]any{"type": "web_search_call", "status": "completed"}, map[string]any{"role": "assistant", "content": []any{}}}}, false); err == nil {
		t.Fatal("ValidateResponsesAdmissionItems accepted a typeless empty-content item alongside an unsolicited search call")
	}
	if err := ValidateResponsesAdmissionItems(map[string]any{"output_text": "answer", "output": []any{map[string]any{"role": "assistant", "content": nil}, map[string]any{"type": "web_search_call", "status": "completed"}, message("answer", "final_answer")}}, true); err != nil {
		t.Fatalf("ValidateResponsesAdmissionItems rejected typeless preliminary item in native search: %v", err)
	}
}

// TEST-224. Cache admission must use the newly prepared rerun, even if an
// earlier branch of the same execution used a different delivery route.
type nativeRoute bool

func (r nativeRoute) PermitsNativeResponse() bool { return bool(r) }

type branchRouteExecutor struct {
	*scriptedExecutor
	nativeModel string
}

func (e branchRouteExecutor) Prepare(ctx context.Context, c Connection, k Credential, call Call) (PreparedOperation, error) {
	op, err := e.scriptedExecutor.Prepare(ctx, c, k, call)
	op.Opaque = nativeRoute(call.ModelID == e.nativeModel)
	return op, err
}

func TestNativeAdmissionOnRerunAndRepair(t *testing.T) {
	call := decisionCall()
	conn := progressConnection("primary")
	for _, tc := range []struct {
		name              string
		repair, permitted bool
	}{
		{"eligible rerun", false, true}, {"ineligible rerun", false, false}, {"repair on matching route", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := retry.RecoveryTarget{Source: "model", ModelID: "next-model"}
			policy := retry.Policy{MaxAttempts: 2, RetryOn: []retry.Category{}}
			if tc.repair {
				policy.JSONRepair = &retry.RepairPlan{Initial: next}
			} else {
				policy.Rerun = &retry.RerunPlan{Target: next}
			}
			config := retry.Config{Policy: policy}
			nativeModel := call.ModelID
			if tc.permitted {
				nativeModel = next.ModelID
			}
			first := scriptedAttempt{result: progressResult(map[string]any{"ok": false}, StreamDiagnostics{}, 1)}
			result := progressResult(map[string]any{"ok": true}, StreamDiagnostics{}, 1)
			result.NativeResponse = map[string]any{"output_text": `{"ok":true}`}
			executor := branchRouteExecutor{newScriptedExecutor(t, "fixture", first, scriptedAttempt{result: result}), nativeModel}
			cache := &singleEntryCache{}
			invocation := Invocation{Binding: ResolvedConnection{Connection: conn}, Cache: CacheOptions{Store: cache, Mode: cachekey.ModeCache}}
			fresh, err := Execute(t.Context(), executor, call, config, invocation)
			if executor.executes != 2 {
				t.Fatalf("dispatches=%d error=%v", executor.executes, err)
			}
			if !tc.permitted || tc.repair {
				var rejection *retry.ProviderError
				if !errors.As(err, &rejection) || rejection.Code != "NATIVE_OUTPUT_INVALID" || fresh.Output != nil || cache.writes != 0 {
					t.Fatalf("invalid native published: %v %v", fresh.Output, err)
				}
				return
			}
			if err != nil || fresh.NativeResponse == nil || cache.writes != 1 {
				t.Fatalf("fresh native=%v, writes=%d, err=%v", fresh.NativeResponse, cache.writes, err)
			}
			cache.enableReplay()
			for _, readable := range []bool{true, false} {
				model := nativeModel
				if !readable {
					model = call.ModelID
				}
				reader := branchRouteExecutor{newScriptedExecutor(t, "fixture", first), model}
				hit, err := Execute(t.Context(), reader, call, config, invocation)
				assertRerunCacheReplay(t, readable, reader.executes, cache.writes, hit, err)
			}
		})
	}
}

func assertRerunCacheReplay(t *testing.T, readable bool, dispatches, writes int, hit CallRecord, err error) {
	t.Helper()
	if dispatches != 1 || writes != 1 {
		t.Fatalf("readable=%v dispatches=%d writes=%d, want 1/1", readable, dispatches, writes)
	}
	if readable {
		if err != nil || !hit.Cache.Served || hit.NativeResponse == nil {
			t.Fatalf("readable rerun hit failed: served=%v native=%v err=%v", hit.Cache.Served, hit.NativeResponse, err)
		}
		return
	}
	if !errors.Is(err, ErrCacheIntegrity) || hit.Cache.Served || hit.Output != nil {
		t.Fatalf("ineligible rerun hit was not rejected: served=%v output=%v err=%v", hit.Cache.Served, hit.Output, err)
	}
}
