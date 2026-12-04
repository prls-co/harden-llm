package runtime

import (
	"errors"
	"slices"
	"strings"

	"github.com/prls-co/harden-llm/internal/retry"
	contractschema "github.com/prls-co/harden-llm/internal/schema"
)

func providerContractError(code, message string) *retry.ProviderError {
	return &retry.ProviderError{Err: errors.New(message), Code: code, Category: retry.CategoryOther}
}

func invalidNativeAnswer() error {
	return providerContractError("NATIVE_OUTPUT_INVALID", "native response conflicts with the accepted answer")
}

// PermitsNativeResponse reads the prepared router decision through effect wrappers.
// Injected executors own their routes and still satisfy the common envelope contract.
func PermitsNativeResponse(prepared PreparedOperation) bool {
	route, ok := prepared.Opaque.(NativeResponseRoute)
	return !ok || route.PermitsNativeResponse()
}

// HasOneChatChoice checks the cardinality required when retaining a native Chat envelope.
func HasOneChatChoice(response map[string]any) bool {
	return len(arrayValue(response["choices"])) == 1
}

func nativeAnswerMatches(result ProviderResult, rawProtocol string, structured bool) bool {
	protocol, ok := NormalizeNativeProtocol(rawProtocol)
	if !ok {
		return false
	}
	response := result.NativeResponse
	if _, present := response["harden"]; present {
		return false
	}
	var finalOnly, hasAggregate bool
	if protocol == ProtocolOpenAIResponses {
		var acceptedEarly bool
		response, finalOnly, hasAggregate, acceptedEarly, ok = prepareResponsesAdmission(result, structured)
		if !ok {
			return false
		}
		if acceptedEarly {
			return true
		}
	} else if !validChatAdmissionEnvelope(response) {
		return false
	}
	output := ExtractNativeOutput(protocol, response, finalOnly)
	if output.Malformed || output.Refusal {
		return false
	}
	if output.Empty {
		assistant, _ := asAssistantOutput(result.Output)
		return protocol == ProtocolOpenAIResponses && !finalOnly && hasAggregate &&
			len(assistant.ToolCalls) == 0 && responsesMetadataOnly(arrayValue(response["output"]))
	}
	return reconcileNativeOutput(protocol, result.Output, structured, finalOnly, hasAggregate, output)
}

// responsesMetadataOnly reports whether a nonempty item list leaves the verified
// top-level aggregate as the only answer available for message projection.
func responsesMetadataOnly(items []any) bool {
	for _, raw := range items {
		item := objectValue(raw)
		if item == nil || !validResponsesOutputItem(item) {
			return false
		}
		switch stringValue(item["type"]) {
		case "", "message", "function_call", "web_search_call", "refusal":
			return false
		}
	}
	return len(items) > 0
}

func validResponsesEnvelopeFields(response map[string]any) bool {
	if status, present := response["status"]; present && status != "completed" {
		return false
	}
	if response["incomplete_details"] != nil || response["error"] != nil {
		return false
	}
	if !stringsWhenPresent(response, "id", "model") {
		return false
	}
	if object, present := response["object"]; present && object != "response" {
		return false
	}
	if createdAt, present := response["created_at"]; present && !contractschema.IsInteger(createdAt) {
		return false
	}
	if parallel, present := response["parallel_tool_calls"]; present && !isBool(parallel) {
		return false
	}
	if usage, present := response["usage"]; present && usage != nil && objectValue(usage) == nil {
		return false
	}
	return true
}

func validResponsesOutputItem(item map[string]any) bool {
	if kind, present := item["type"]; present && strings.TrimSpace(stringValue(kind)) == "" {
		return false
	}
	if item["type"] == "reasoning" && !validReasoningSummary(item) {
		return false
	}
	if !stringsWhenPresent(item, "id", "role", "call_id", "name", "arguments") || !hasOptionalStrings(item, "status") {
		return false
	}
	if content := item["content"]; content != nil && !objectArray(content) {
		return false
	}
	return true
}

func isBool(value any) bool {
	_, ok := value.(bool)
	return ok
}

func objectArray(value any) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, value := range items {
		if objectValue(value) == nil {
			return false
		}
	}
	return true
}

func validReasoningSummary(item map[string]any) bool {
	raw, present := item["summary"]
	if !present {
		return true
	}
	parts, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, rawPart := range parts {
		part := objectValue(rawPart)
		if part == nil || !stringsWhenPresent(part, "type", "text") {
			return false
		}
	}
	return true
}

func stringsWhenPresent(object map[string]any, keys ...string) bool {
	for _, key := range keys {
		if value, present := object[key]; present && !isString(value) {
			return false
		}
	}
	return true
}

func prepareResponsesAdmission(result ProviderResult, structured bool) (extracted map[string]any, finalOnly, hasAggregate, acceptedEarly, ok bool) {
	response := result.NativeResponse
	if !validResponsesEnvelopeFields(response) {
		return nil, false, false, false, false
	}
	nullAggregate := false
	if aggregate, present := response["output_text"]; present {
		if aggregate == nil {
			nullAggregate = true
		} else {
			text, isStr := aggregate.(string)
			hasAggregate = strings.TrimSpace(text) != ""
			if !isStr || !matchesNativeText(result.Output, text, structured) {
				return nil, false, false, false, false
			}
		}
	}
	itemsRaw, present := response["output"]
	if !present {
		if nullAggregate {
			return nil, false, false, false, false
		}
		return nil, false, hasAggregate, true, true
	}
	finalOnly = result.Search != nil && result.Search.Mode == SearchModeNative
	items, isArray := itemsRaw.([]any)
	if !isArray || len(items) == 0 || ValidateResponsesAdmissionItems(response, finalOnly) != nil {
		return nil, false, false, false, false
	}
	// The aggregate is checked separately. With multiple messages, the
	// protocol's selected aggregate need not equal any one item's text.
	return map[string]any{"output": items}, finalOnly, hasAggregate, false, true
}

// ValidateResponsesAdmissionItems checks the original provider envelope before
// pruning and the retained envelope when admitting a fresh or cached result.
func ValidateResponsesAdmissionItems(response map[string]any, nativeSearch bool) error {
	if !validResponsesEnvelopeFields(response) {
		return invalidNativeAnswer()
	}
	var hasAnswerItem, hasSearchCall bool
	for _, raw := range arrayValue(response["output"]) {
		item := objectValue(raw)
		if item == nil || !validResponsesOutputItem(item) {
			return invalidNativeAnswer()
		}
		switch item["type"] {
		case "message":
			hasAnswerItem = true
			if role, present := item["role"]; present && role != "assistant" {
				return invalidNativeAnswer()
			}
		case nil:
			if hasAnswerContent(item) {
				hasAnswerItem = true
			}
			if role, present := item["role"]; present && role != "assistant" {
				return invalidNativeAnswer()
			}
		case "function_call":
			hasAnswerItem = true
		case "refusal":
			return invalidNativeAnswer()
		case "web_search_call":
			hasSearchCall = true
			continue
		default:
			continue
		}
		if status := item["status"]; status != nil && status != "completed" {
			return invalidNativeAnswer()
		}
	}
	// Removing an unsolicited search call must not make an ordinary aggregate
	// eligible for message projection when no answer-bearing item was supplied.
	if !nativeSearch && hasSearchCall && !hasAnswerItem && strings.TrimSpace(stringValue(response["output_text"])) != "" {
		return invalidNativeAnswer()
	}
	return nil
}

func hasAnswerContent(item map[string]any) bool {
	for _, rawPart := range arrayValue(item["content"]) {
		part := objectValue(rawPart)
		if part == nil || !IsResponseTextPart(part) {
			continue
		}
		if text, ok := ResponsePartText(part); ok && strings.TrimSpace(text) != "" {
			return true
		}
		if part["parsed"] != nil || part["json"] != nil {
			return true
		}
	}
	return false
}

func validChatAdmissionEnvelope(response map[string]any) bool {
	if !HasOneChatChoice(response) {
		return false
	}
	choice := objectValue(arrayValue(response["choices"])[0])
	message := objectValue(choice["message"])
	if idx, present := choice["index"]; present && !contractschema.EqualJSONValue(idx, 0) {
		return false
	}
	if role, present := message["role"]; present && role != "assistant" {
		return false
	}
	reason, present := choice["finish_reason"]
	return !present || reason == "stop" || reason == "tool_calls"
}

func reconcileNativeOutput(protocol string, acceptedOutput any, structured, finalOnly, hasAggregate bool, output NativeOutput) bool {
	selectedText := output.Text
	if assistant, ok := output.Value.(AssistantOutput); ok {
		accepted, ok := asAssistantOutput(acceptedOutput)
		if !ok || !equalAssistantToolCalls(protocol, accepted.ToolCalls, assistant.ToolCalls) {
			return false
		}
		if protocol == ProtocolOpenAIChatCompletions {
			return accepted.Content == assistant.Content
		}
		selectedText = assistant.Content
	} else if accepted, ok := asAssistantOutput(acceptedOutput); ok && len(accepted.ToolCalls) > 0 {
		return false
	} else if output.Value != nil {
		return contractschema.EqualJSONValue(acceptedOutput, output.Value)
	}
	// With multiple ordinary items, a supplied aggregate is the selected text.
	// Their separate messages can contain material outside that aggregate.
	if hasAggregate && !finalOnly && output.TextItems > 1 {
		return true
	}
	return matchesNativeText(acceptedOutput, selectedText, structured)
}

func equalAssistantToolCalls(protocol string, accepted, extracted []AssistantToolCall) bool {
	return slices.EqualFunc(accepted, extracted, func(a, b AssistantToolCall) bool {
		if protocol == ProtocolOpenAIChatCompletions {
			a.ItemID = ""
		}
		return a == b
	})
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
