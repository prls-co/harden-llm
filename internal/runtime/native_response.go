package runtime

import (
	"encoding/json"
	"strings"

	contractschema "github.com/prls-co/harden-llm/internal/schema"
)

const (
	ProtocolOpenAIResponses       = "openai.responses"
	ProtocolOpenAIChatCompletions = "openai.chat.completions"
	MaxAssistantCalls             = 128
)

// NormalizeNativeProtocol maps wire and connection protocol aliases onto the
// canonical Responses or Chat Completions family identifier.
func NormalizeNativeProtocol(protocol string) (string, bool) {
	switch protocol {
	case "responses", ProtocolOpenAIResponses:
		return ProtocolOpenAIResponses, true
	case "chat-completions", ProtocolOpenAIChatCompletions, "openai-compatible.chat.completions":
		return ProtocolOpenAIChatCompletions, true
	default:
		return "", false
	}
}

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
	canonical, ok := NormalizeNativeProtocol(protocol)
	if !ok {
		return NativeOutput{Malformed: true}
	}
	if canonical == ProtocolOpenAIResponses {
		return extractResponsesOutput(response, finalOnly)
	}
	return extractChatOutput(response)
}

func extractResponsesOutput(response map[string]any, finalOnly bool) NativeOutput {
	if !validResponsesOutputShape(response) {
		return NativeOutput{Malformed: true}
	}
	if status, _ := response["status"].(string); status == "incomplete" {
		if details := objectValue(response["incomplete_details"]); stringValue(details["reason"]) == "content_filter" {
			return NativeOutput{Refusal: true}
		}
	}
	acc := responseAccumulator{finalOnly: finalOnly, finalIndex: -1}
	if finalOnly {
		acc.finalIndex = FinalResponseOutputIndex(response)
	}
	for index, raw := range arrayValue(response["output"]) {
		if early, stop := acc.accumulateItem(index, objectValue(raw)); stop {
			return early
		}
	}
	return acc.finalize(response)
}

type responseAccumulator struct {
	finalOnly         bool
	finalIndex        int
	selected          any
	hasParsedOnlyPart bool
	hasOpaquePart     bool
	contentText       strings.Builder
	toolCalls         []AssistantToolCall
	textItems         int
}

func (acc *responseAccumulator) accumulateItem(index int, item map[string]any) (NativeOutput, bool) {
	switch item["type"] {
	case "function_call":
		call, ok := responsesToolCall(item)
		if !ok || len(acc.toolCalls) == MaxAssistantCalls {
			return NativeOutput{Malformed: true}, true
		}
		acc.toolCalls = append(acc.toolCalls, call)
		return NativeOutput{}, false
	case "message", nil:
		parts, present := item["content"]
		if !present && item["type"] == "message" {
			return NativeOutput{Malformed: true}, true
		}
		before := acc.contentText.Len()
		for _, rawPart := range arrayValue(parts) {
			if early, stop := acc.accumulatePart(index, objectValue(rawPart)); stop {
				return early, true
			}
		}
		if before < acc.contentText.Len() {
			acc.textItems++
		}
	}
	return NativeOutput{}, false
}

func (acc *responseAccumulator) accumulatePart(itemIndex int, part map[string]any) (NativeOutput, bool) {
	if part["type"] == "refusal" {
		return NativeOutput{Refusal: true}, true
	}
	if !IsResponseTextPart(part) {
		if !acc.finalOnly || acc.finalIndex == itemIndex {
			acc.hasOpaquePart = true
		}
		return NativeOutput{}, false
	}
	if strings.TrimSpace(stringValue(part["refusal"])) != "" {
		return NativeOutput{Refusal: true}, true
	}
	if acc.finalOnly && acc.finalIndex != itemIndex {
		return NativeOutput{}, false
	}
	for _, key := range [...]string{"parsed", "json"} {
		v := part[key]
		if v == nil {
			continue
		}
		if acc.selected != nil && !contractschema.EqualJSONValue(acc.selected, v) {
			return NativeOutput{Malformed: true}, true
		}
		acc.selected = v
	}
	if text, ok := ResponsePartText(part); ok {
		acc.contentText.WriteString(text)
	} else if part["parsed"] != nil || part["json"] != nil {
		acc.hasParsedOnlyPart = true
	}
	return NativeOutput{}, false
}

func (acc *responseAccumulator) finalize(response map[string]any) NativeOutput {
	fragments := acc.contentText.String()
	text := fragments
	if aggregate, ok := response["output_text"].(string); !acc.finalOnly && ok && strings.TrimSpace(aggregate) != "" {
		if items, present := response["output"].([]any); present && len(items) == 0 {
			return NativeOutput{Empty: true}
		}
		text = aggregate
	}
	if acc.selected != nil {
		if len(acc.toolCalls) > 0 || (fragments == "" && !acc.hasParsedOnlyPart) {
			// Tool calls or explicitly empty display text contradict a parsed structured value.
			return NativeOutput{Malformed: true}
		}
		fragmentsMatch := fragments == "" || matchesNativeText(acc.selected, fragments, true)
		aggregateMatches := text == fragments || matchesNativeText(acc.selected, text, true)
		if !fragmentsMatch || !aggregateMatches {
			return NativeOutput{Malformed: true}
		}
		return NativeOutput{Value: acc.selected, Text: text, TextItems: acc.textItems}
	}
	if len(acc.toolCalls) > 0 {
		return NativeOutput{Value: AssistantOutput{Content: text, ToolCalls: acc.toolCalls}, TextItems: acc.textItems}
	}
	if strings.TrimSpace(text) != "" {
		return NativeOutput{Text: text, TextItems: acc.textItems}
	}
	if acc.hasOpaquePart {
		// An unrecognized payload does not establish a retryable empty response.
		return NativeOutput{Malformed: true}
	}
	if _, ok := response["output"]; ok || response["output_text"] != nil {
		return NativeOutput{Empty: true}
	}
	return NativeOutput{Malformed: true}
}

func extractChatOutput(response map[string]any) NativeOutput {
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
	if !present || !hasOptionalStrings(message, "content") {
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

const maxAssistantCalls = MaxAssistantCalls

func validAssistantCall(call AssistantToolCall) bool {
	return call.Type == "function" &&
		strings.TrimSpace(call.ID) != "" &&
		strings.TrimSpace(call.Function.Name) != "" &&
		json.Valid([]byte(call.Function.Arguments))
}

func responsesToolCall(message map[string]any) (AssistantToolCall, bool) {
	call := AssistantToolCall{
		ID:     stringValue(message["call_id"]),
		ItemID: stringValue(message["id"]),
		Type:   "function",
		Function: FunctionCall{
			Name:      stringValue(message["name"]),
			Arguments: stringValue(message["arguments"]),
		},
	}
	return call, validAssistantCall(call)
}

func chatToolCalls(value any) ([]AssistantToolCall, bool) {
	if value == nil {
		return nil, true
	}
	items, ok := value.([]any)
	if !ok || len(items) > MaxAssistantCalls {
		return nil, false
	}
	calls := make([]AssistantToolCall, 0, len(items))
	for _, raw := range items {
		item := objectValue(raw)
		function := objectValue(item["function"])
		call := AssistantToolCall{
			ID:   stringValue(item["id"]),
			Type: stringValue(item["type"]),
			Function: FunctionCall{
				Name:      stringValue(function["name"]),
				Arguments: stringValue(function["arguments"]),
			},
		}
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
	if !hasOptionalStrings(response, "output_text") {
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
		if !validResponseItemShape(itemValue) {
			return false
		}
	}
	return true
}

func validResponseItemShape(itemValue any) bool {
	item, ok := itemValue.(map[string]any)
	if !ok {
		return false
	}
	if value, present := item["type"]; present && strings.TrimSpace(stringValue(value)) == "" {
		return false
	}
	if !isResponseMessageItem(item) {
		return true
	}
	contentValue, contentPresent := item["content"]
	if !contentPresent || contentValue == nil {
		return true
	}
	content, ok := contentValue.([]any)
	if !ok {
		return false
	}
	for _, partValue := range content {
		if !validResponsePartShape(partValue) {
			return false
		}
	}
	return true
}

func validResponsePartShape(partValue any) bool {
	part, ok := partValue.(map[string]any)
	if !ok {
		return false
	}
	if kind, present := part["type"]; present && strings.TrimSpace(stringValue(kind)) == "" {
		return false
	}
	if !IsResponseTextPart(part) && part["type"] != "refusal" {
		return true
	}
	if text, ok := part["text"].(string); ok && part["content"] != nil && part["content"] != text {
		return false
	}
	return hasOptionalStrings(part, "type", "text", "content", "refusal")
}

// FinalResponseOutputIndex identifies the assistant message whose text owns the citations.
// An explicit final answer takes precedence even when its content is empty.
func FinalResponseOutputIndex(response map[string]any) int {
	explicit, unlabeled := -1, -1
	for i, raw := range arrayValue(response["output"]) {
		item := objectValue(raw)
		if item["type"] == "web_search_call" && item["status"] == "completed" {
			unlabeled = -1
			continue
		}
		if !isAssistantMessageItem(item) {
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

// FinalResponseOutput preserves source compatibility for callers using the legacy function name.
func FinalResponseOutput(response map[string]any) int {
	return FinalResponseOutputIndex(response)
}

func isResponseMessageItem(item map[string]any) bool {
	return item["type"] == nil || item["type"] == "message"
}

func isAssistantMessageItem(item map[string]any) bool {
	return isResponseMessageItem(item) && (item["role"] == nil || item["role"] == "assistant")
}

func hasOptionalStrings(obj map[string]any, keys ...string) bool {
	for _, key := range keys {
		if value := obj[key]; value != nil && !isString(value) {
			return false
		}
	}
	return true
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
