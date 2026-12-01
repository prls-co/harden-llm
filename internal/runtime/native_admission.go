package runtime

import (
	"errors"
	"slices"
	"strings"

	"github.com/prls-co/harden-llm/internal/retry"
	contractschema "github.com/prls-co/harden-llm/internal/schema"
)

func invalidNativeAnswer() error {
	return &retry.ProviderError{Err: errors.New("native response conflicts with the accepted answer"), Code: "NATIVE_OUTPUT_INVALID", Category: retry.CategoryOther}
}

// PermitsNativeResponse reads the prepared router decision through effect wrappers.
// Injected executors own their routes and still satisfy the common envelope contract.
func PermitsNativeResponse(prepared PreparedOperation) bool {
	route, ok := prepared.Opaque.(interface{ PermitsNativeResponse() bool })
	return !ok || route.PermitsNativeResponse()
}

// HasOneChatChoice checks the cardinality required when retaining a native Chat envelope.
func HasOneChatChoice(response map[string]any) bool {
	return len(arrayValue(response["choices"])) == 1
}

func nativeAnswerMatches(result ProviderResult, protocol string, structured bool) bool {
	response := result.NativeResponse
	finalOnly, hasAggregate := false, false
	switch protocol {
	case "responses", "openai.responses":
		protocol = "openai.responses"
		if status, present := response["status"]; present && status != "completed" || response["incomplete_details"] != nil || response["error"] != nil {
			return false
		}
		if aggregate, present := response["output_text"]; present {
			text, ok := aggregate.(string)
			hasAggregate = strings.TrimSpace(text) != ""
			if !ok || !matchesNativeText(result.Output, text, structured) {
				return false
			}
		}
		if items, present := response["output"]; !present {
			return true
		} else if len(arrayValue(items)) == 0 {
			return false
		}
		for _, raw := range arrayValue(response["output"]) {
			item := objectValue(raw)
			switch item["type"] {
			case "message", nil:
				if role, ok := item["role"]; ok && role != "assistant" {
					return false
				}
			case "function_call":
			default:
				continue
			}
			if status, ok := item["status"]; ok && status != "completed" {
				return false
			}
		}
		finalOnly = result.Search != nil && result.Search.Mode == "native"
		// The aggregate is checked separately. With multiple messages, the
		// protocol's selected aggregate need not equal any one item's text.
		response = map[string]any{"output": response["output"]}
	case "chat-completions", "openai.chat.completions", "openai-compatible.chat.completions":
		protocol = "openai.chat.completions"
		if !HasOneChatChoice(response) {
			return false
		}
		choice := objectValue(arrayValue(response["choices"])[0])
		message := objectValue(choice["message"])
		if idx, ok := choice["index"]; ok && !contractschema.EqualJSONValue(idx, 0) {
			return false
		}
		if role, ok := message["role"]; ok && role != "assistant" {
			return false
		}
		if reason, ok := choice["finish_reason"]; ok && reason != "stop" && reason != "tool_calls" {
			return false
		}
	default:
		return false
	}
	output := ExtractNativeOutput(protocol, response, finalOnly)
	if output.Malformed || output.Refusal || output.Empty {
		return false
	}
	selectedText := output.Text
	if assistant, ok := output.Value.(AssistantOutput); ok {
		accepted, ok := asAssistantOutput(result.Output)
		if !ok || !slices.EqualFunc(accepted.ToolCalls, assistant.ToolCalls, func(a, b AssistantToolCall) bool {
			if protocol == "openai.chat.completions" {
				a.ItemID = ""
			}
			return a == b
		}) {
			return false
		}
		if protocol == "openai.chat.completions" {
			return accepted.Content == assistant.Content
		}
		selectedText = assistant.Content
	} else if accepted, ok := asAssistantOutput(result.Output); ok && len(accepted.ToolCalls) > 0 {
		return false
	} else if output.Value != nil {
		return contractschema.EqualJSONValue(result.Output, output.Value)
	}
	// With multiple ordinary items, a supplied aggregate is the selected text.
	// Their separate messages can contain material outside that aggregate.
	if hasAggregate && !finalOnly && output.TextItems > 1 {
		return true
	}
	return matchesNativeText(result.Output, selectedText, structured)
}

func matchesNativeText(output any, text string, structured bool) bool {
	if !structured {
		if accepted, ok := output.(string); ok {
			return accepted == text
		}
		if assistant, ok := asAssistantOutput(output); ok {
			return assistant.Content == text
		}
		return false
	}
	value, _, err := contractschema.ParseProviderOutput(text)
	return err == nil && contractschema.EqualJSONValue(output, value)
}

func asAssistantOutput(value any) (AssistantOutput, bool) {
	switch output := value.(type) {
	case AssistantOutput:
		return output, true
	case *AssistantOutput:
		if output != nil {
			return *output, true
		}
	}
	return AssistantOutput{}, false
}
