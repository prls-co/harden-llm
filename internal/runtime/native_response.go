package runtime

import (
	"encoding/json"
	"strings"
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
		if finalOnly {
			output := arrayValue(response["output"])
			if index := FinalResponseOutput(response); index >= 0 {
				output = output[index : index+1]
			} else {
				output = []any{}
			}
			response = map[string]any{"output": output}
		}
		outputText, outputTextPresent := response["output_text"]
		var text string
		textItems := 0
		if outputTextPresent && outputText != nil {
			value, ok := outputText.(string)
			if !ok {
				return NativeOutput{Malformed: true}
			}
			text = value
		}
		outputValue, outputPresent := response["output"]
		toolCalls := make([]AssistantToolCall, 0)
		if outputPresent && outputValue != nil {
			outputArray, ok := outputValue.([]any)
			if !ok {
				return NativeOutput{Malformed: true}
			}
			if len(outputArray) == 0 && outputTextPresent {
				return NativeOutput{Empty: true}
			}
			var contentText strings.Builder
			for _, messageValue := range outputArray {
				message, ok := messageValue.(map[string]any)
				if !ok {
					return NativeOutput{Malformed: true}
				}
				messageType := stringValue(message["type"])
				if messageType == "function_call" {
					call, valid := responsesToolCall(message)
					if !valid || len(toolCalls) == 128 {
						return NativeOutput{Malformed: true}
					}
					toolCalls = append(toolCalls, call)
					continue
				}
				contentValue, contentPresent := message["content"]
				if !contentPresent {
					if messageType == "message" {
						return NativeOutput{Malformed: true}
					}
					continue
				}
				if contentValue == nil {
					continue
				}
				content, ok := contentValue.([]any)
				if !ok {
					return NativeOutput{Malformed: true}
				}
				before := contentText.Len()
				for _, partValue := range content {
					part, ok := partValue.(map[string]any)
					if !ok {
						return NativeOutput{Malformed: true}
					}
					if stringValue(part["type"]) == "refusal" || strings.TrimSpace(stringValue(part["refusal"])) != "" {
						return NativeOutput{Refusal: true}
					}
					if parsed := part["parsed"]; parsed != nil {
						return NativeOutput{Value: parsed}
					}
					if parsed := part["json"]; parsed != nil {
						return NativeOutput{Value: parsed}
					}
					for _, key := range []string{"text", "content"} {
						value, present := part[key]
						if !present || value == nil {
							continue
						}
						partText, ok := value.(string)
						if !ok {
							return NativeOutput{Malformed: true}
						}
						contentText.WriteString(partText)
						break
					}
				}
				if contentText.Len() > before {
					textItems++
				}
			}
			if strings.TrimSpace(text) == "" {
				text = contentText.String()
			}
		}
		if len(toolCalls) > 0 {
			return NativeOutput{Value: AssistantOutput{Content: text, ToolCalls: toolCalls}, TextItems: textItems}
		}
		if strings.TrimSpace(text) != "" {
			return NativeOutput{Text: text, TextItems: textItems}
		}
		if outputPresent || outputTextPresent {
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
		if !valid || len(toolCalls) > 128 {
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

func responsesToolCall(message map[string]any) (AssistantToolCall, bool) {
	id, idOK := message["call_id"].(string)
	name, nameOK := message["name"].(string)
	arguments, argumentsOK := message["arguments"].(string)
	itemID := stringValue(message["id"])
	if !idOK || strings.TrimSpace(id) == "" || !nameOK || strings.TrimSpace(name) == "" || !argumentsOK || !json.Valid([]byte(arguments)) {
		return AssistantToolCall{}, false
	}
	return AssistantToolCall{
		ID: id, ItemID: itemID, Type: "function",
		Function: FunctionCall{Name: name, Arguments: arguments},
	}, true
}

func chatToolCalls(value any) ([]AssistantToolCall, bool) {
	if value == nil {
		return nil, true
	}
	items, ok := value.([]any)
	if !ok {
		return nil, false
	}
	calls := make([]AssistantToolCall, 0, len(items))
	for _, itemValue := range items {
		item, ok := itemValue.(map[string]any)
		if !ok || stringValue(item["type"]) != "function" {
			return nil, false
		}
		function := objectValue(item["function"])
		arguments, argumentsOK := function["arguments"].(string)
		name := stringValue(function["name"])
		id := stringValue(item["id"])
		if strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" || !argumentsOK || !json.Valid([]byte(arguments)) {
			return nil, false
		}
		calls = append(calls, AssistantToolCall{
			ID: id, Type: "function", Function: FunctionCall{Name: name, Arguments: arguments},
		})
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
		for _, key := range []string{"type"} {
			if value, present := item[key]; present && value != nil && !isString(value) {
				return false
			}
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
