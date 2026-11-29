package runtime

import (
	"errors"
	"slices"
	"strings"

	"github.com/prls-co/harden-llm/internal/retry"
	contractschema "github.com/prls-co/harden-llm/internal/schema"
)

func validateNativeAnswer(result ProviderResult, target ExecutionTarget, structured bool) error {
	if result.NativeResponse == nil {
		return nil
	}
	if nativeAnswerMatches(result, target.Protocol, structured) &&
		(result.AssistantText == "" || matchesNativeText(result.Output, result.AssistantText, structured)) {
		return nil
	}
	return &retry.ProviderError{
		Err:  errors.New("native response conflicts with the accepted answer"),
		Code: "NATIVE_OUTPUT_INVALID", Category: retry.CategoryOther,
	}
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
		if aggregate := response["output_text"]; aggregate != nil {
			text, ok := aggregate.(string)
			hasAggregate = strings.TrimSpace(text) != ""
			if !ok || (hasAggregate && !matchesNativeText(result.Output, text, structured)) {
				return false
			}
		}
		if response["output"] == nil {
			return true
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
	default:
		return true
	}
	output := ExtractNativeOutput(protocol, response, finalOnly)
	if output.Malformed || output.Refusal {
		return false
	}
	selectedText := output.Text
	if assistant, ok := output.Value.(AssistantOutput); ok {
		accepted, ok := asAssistantOutput(result.Output)
		if !ok || !slices.Equal(accepted.ToolCalls, assistant.ToolCalls) {
			return false
		}
		if protocol == "openai.chat.completions" {
			return accepted.Content == assistant.Content
		}
		selectedText = assistant.Content
	} else if output.Value != nil {
		return contractschema.EqualJSONValue(result.Output, output.Value)
	}
	// With multiple ordinary items, a supplied aggregate is the selected text.
	// Their separate messages can contain material outside that aggregate.
	if hasAggregate && !finalOnly && output.TextItems > 1 {
		return true
	}
	return selectedText == "" || matchesNativeText(result.Output, selectedText, structured)
}

func matchesNativeText(output any, text string, structured bool) bool {
	if !structured {
		if accepted, ok := output.(string); ok {
			return accepted == text
		}
		if assistant, ok := asAssistantOutput(output); ok {
			return assistant.Content == text
		}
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
