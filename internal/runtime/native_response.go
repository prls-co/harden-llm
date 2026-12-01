package runtime

import (
	"encoding/json"
	"strings"

	contractschema "github.com/prls-co/harden-llm/internal/schema"
)

// NativeOutput is the answer selected from a native Responses or Chat envelope.
type NativeOutput struct {
	Value     any
	Text      string
	TextItems int
	Refusal   bool
	Empty     bool
	Malformed bool
}

// ExtractNativeOutput applies the same answer selection in normalization and
// replay. Native search selects the final message and its citation text.
func ExtractNativeOutput(protocol string, response map[string]any, finalOnly bool) NativeOutput {
	switch protocol {
	case "openai.responses":
		if !validResponsesOutputShape(response) {
			return NativeOutput{Malformed: true}
		}
		if status, _ := response["status"].(string); status == "incomplete" {
			if details := objectValue(response["incomplete_details"]); stringValue(details["reason"]) == "content_filter" {
				return NativeOutput{Refusal: true}
			}
		}
		var selected any
		hasParsedOnlyPart := false
		hasOpaquePart := false
		var contentText strings.Builder
		var toolCalls []AssistantToolCall
		textItems := 0
		final := -1
		if finalOnly {
			final = FinalResponseOutput(response)
		}
		for i, raw := range arrayValue(response["output"]) {
			item := objectValue(raw)
			switch item["type"] {
			case "function_call":
				call, ok := responsesToolCall(item)
				if !ok || len(toolCalls) == maxAssistantCalls {
					return NativeOutput{Malformed: true}
				}
				toolCalls = append(toolCalls, call)
				continue
			case "message", nil:
			default:
				continue
			}
			parts, present := item["content"]
			if !present && item["type"] == "message" {
				return NativeOutput{Malformed: true}
			}
			before := contentText.Len()
			for _, rawPart := range arrayValue(parts) {
				part := objectValue(rawPart)
				if part["type"] == "refusal" {
					return NativeOutput{Refusal: true}
				}
				if !IsResponseTextPart(part) {
					if !finalOnly || final == i {
						hasOpaquePart = true
					}
					continue
				}
				if strings.TrimSpace(stringValue(part["refusal"])) != "" {
					return NativeOutput{Refusal: true}
				}
				if finalOnly && final != i {
					continue
				}
				for _, key := range []string{"parsed", "json"} {
					if v := part[key]; v != nil {
						if selected != nil && !contractschema.EqualJSONValue(selected, v) {
							return NativeOutput{Malformed: true}
						}
						selected = v
					}
				}
				if text, ok := ResponsePartText(part); ok {
					contentText.WriteString(text)
				} else if part["parsed"] != nil || part["json"] != nil {
					hasParsedOnlyPart = true
				}
			}
			if before < contentText.Len() {
				textItems++
			}
		}
		text := contentText.String()
		if aggregate, ok := response["output_text"].(string); !finalOnly && ok && strings.TrimSpace(aggregate) != "" {
			if items, present := response["output"].([]any); present && len(items) == 0 {
				return NativeOutput{Empty: true}
			}
			text = aggregate
		}
		if selected != nil {
			if len(toolCalls) > 0 {
				return NativeOutput{Malformed: true}
			}
			fragments := contentText.String()
			if fragments == "" && !hasParsedOnlyPart {
				// Every parsed candidate has explicitly empty display text.
				return NativeOutput{Malformed: true}
			}
			if fragments != "" && !matchesNativeText(selected, fragments, true) || text != fragments && !matchesNativeText(selected, text, true) {
				return NativeOutput{Malformed: true}
			}
			return NativeOutput{Value: selected, Text: text, TextItems: textItems}
		}
		if len(toolCalls) > 0 {
			return NativeOutput{Value: AssistantOutput{Content: text, ToolCalls: toolCalls}, TextItems: textItems}
		}
		if strings.TrimSpace(text) != "" {
			return NativeOutput{Text: text, TextItems: textItems}
		}
		if hasOpaquePart {
			// An unrecognized payload does not establish a retryable empty response.
			return NativeOutput{Malformed: true}
		}
		if _, ok := response["output"]; ok || response["output_text"] != nil {
			return NativeOutput{Empty: true}
		}
		return NativeOutput{Malformed: true}
	case "openai.chat.completions", "openai-compatible.chat.completions":
		choices, ok := response["choices"].([]any)
		if !ok || len(choices) == 0 {
			return NativeOutput{Malformed: true}
		}
		choice, ok := choices[0].(map[string]any)
		if !ok {
			return NativeOutput{Malformed: true}
		}
		if stringValue(choice["finish_reason"]) == "content_filter" {
			return NativeOutput{Refusal: true}
		}
		message, ok := choice["message"].(map[string]any)
		if !ok {
			return NativeOutput{Malformed: true}
		}
		if strings.TrimSpace(stringValue(message["refusal"])) != "" {
			return NativeOutput{Refusal: true}
		}
		content, present := message["content"]
		if !present || (content != nil && !isString(content)) {
			return NativeOutput{Malformed: true}
		}
		toolCalls, valid := chatToolCalls(message["tool_calls"])
		if !valid {
			return NativeOutput{Malformed: true}
		}
		text := stringValue(content)
		if len(toolCalls) > 0 {
			return NativeOutput{Value: AssistantOutput{Content: text, ToolCalls: toolCalls}}
		}
		if strings.TrimSpace(text) != "" {
			return NativeOutput{Text: text}
		}
		return NativeOutput{Empty: true}
	default:
		return NativeOutput{Malformed: true}
	}
}

// IsResponseTextPart accepts output_text and the supported untyped answer aliases.
func IsResponseTextPart(part map[string]any) bool {
	kind, present := part["type"]
	return !present || kind == "output_text"
}

// ResponsePartText returns the exact text fragment of a recognized answer part.
func ResponsePartText(part map[string]any) (string, bool) {
	if !IsResponseTextPart(part) {
		return "", false
	}
	if text, ok := part["text"].(string); ok {
		return text, true
	}
	text, ok := part["content"].(string)
	return text, ok
}

const maxAssistantCalls = 128

func validAssistantCall(call AssistantToolCall) bool {
	return call.Type == "function" && strings.TrimSpace(call.ID) != "" && strings.TrimSpace(call.Function.Name) != "" && json.Valid([]byte(call.Function.Arguments))
}

func responsesToolCall(message map[string]any) (AssistantToolCall, bool) {
	call := AssistantToolCall{ID: stringValue(message["call_id"]), ItemID: stringValue(message["id"]), Type: "function", Function: FunctionCall{Name: stringValue(message["name"]), Arguments: stringValue(message["arguments"])}}
	return call, validAssistantCall(call)
}

func chatToolCalls(value any) ([]AssistantToolCall, bool) {
	if value == nil {
		return nil, true
	}
	items, ok := value.([]any)
	if !ok || len(items) > maxAssistantCalls {
		return nil, false
	}
	calls := make([]AssistantToolCall, 0, len(items))
	for _, raw := range items {
		item := objectValue(raw)
		function := objectValue(item["function"])
		call := AssistantToolCall{ID: stringValue(item["id"]), Type: stringValue(item["type"]), Function: FunctionCall{Name: stringValue(function["name"]), Arguments: stringValue(function["arguments"])}}
		if !validAssistantCall(call) {
			return nil, false
		}
		calls = append(calls, call)
	}
	return calls, true
}

// validResponsesOutputShape protects the native-search projection from
// hiding malformed fields before output extraction selects the final message.
// It deliberately validates only envelope shape; parsed/json values remain
// opaque model data and are checked by the structured-schema boundary.
func validResponsesOutputShape(response map[string]any) bool {
	if value, present := response["output_text"]; present && value != nil && !isString(value) {
		return false
	}
	value, present := response["output"]
	if !present || value == nil {
		return true
	}
	output, ok := value.([]any)
	if !ok {
		return false
	}
	for _, itemValue := range output {
		item, ok := itemValue.(map[string]any)
		if !ok {
			return false
		}
		if value, present := item["type"]; present && strings.TrimSpace(stringValue(value)) == "" {
			return false
		}
		if item["type"] != nil && item["type"] != "message" {
			continue
		}
		contentValue, contentPresent := item["content"]
		if !contentPresent || contentValue == nil {
			continue
		}
		content, ok := contentValue.([]any)
		if !ok {
			return false
		}
		for _, partValue := range content {
			part, ok := partValue.(map[string]any)
			if !ok {
				return false
			}
			if kind, present := part["type"]; present && strings.TrimSpace(stringValue(kind)) == "" {
				return false
			}
			if !IsResponseTextPart(part) && part["type"] != "refusal" {
				continue
			}
			if text, ok := part["text"].(string); ok && part["content"] != nil && part["content"] != text {
				return false
			}
			for _, key := range []string{"type", "text", "content", "refusal"} {
				if value, present := part[key]; present && value != nil && !isString(value) {
					return false
				}
			}
		}
	}
	return true
}

// FinalResponseOutput identifies the assistant message whose text owns the citations.
// An explicit final answer takes precedence even when its content is empty.
func FinalResponseOutput(response map[string]any) int {
	explicit, unlabeled := -1, -1
	for i, raw := range arrayValue(response["output"]) {
		item := objectValue(raw)
		if item["type"] == "web_search_call" && item["status"] == "completed" {
			unlabeled = -1
			continue
		}
		if (item["type"] != nil && item["type"] != "message") || (item["role"] != nil && item["role"] != "assistant") {
			continue
		}
		switch item["phase"] {
		case "final_answer":
			explicit = i
		case nil, "":
			if len(arrayValue(item["content"])) > 0 {
				unlabeled = i
			}
		}
	}
	if explicit >= 0 {
		return explicit
	}
	return unlabeled
}

func objectValue(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

func arrayValue(value any) []any {
	array, _ := value.([]any)
	return array
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func isString(value any) bool {
	_, ok := value.(string)
	return ok
}
