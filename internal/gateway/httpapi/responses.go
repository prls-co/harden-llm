package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"unicode/utf8"

	hardenllm "github.com/prls-co/harden-llm"
)

type chatCompletionResponse struct {
	ID      any                    `json:"id"`
	Object  string                 `json:"object"`
	Created any                    `json:"created"`
	Model   any                    `json:"model"`
	Choices []chatCompletionChoice `json:"choices"`
	Usage   any                    `json:"usage,omitempty"`
	native  map[string]any
	Harden  map[string]any `json:"harden,omitempty"`
}

type chatCompletionChoice struct {
	Index        int               `json:"index"`
	Message      chatMessageOutput `json:"message"`
	FinishReason string            `json:"finish_reason"`
}

type chatMessageOutput struct {
	Role        string               `json:"role"`
	Content     any                  `json:"content"`
	ToolCalls   []chatToolCallOutput `json:"tool_calls,omitempty"`
	Annotations []any                `json:"annotations,omitempty"`
}

type chatToolCallOutput struct {
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Function hardenllm.FunctionCall `json:"function"`
}

type chatCompletionUsage struct {
	PromptTokens     int64                      `json:"prompt_tokens"`
	CompletionTokens int64                      `json:"completion_tokens"`
	TotalTokens      int64                      `json:"total_tokens"`
	PromptDetails    *chatPromptTokenDetail     `json:"prompt_tokens_details,omitempty"`
	CompletionDetail *chatCompletionTokenDetail `json:"completion_tokens_details,omitempty"`
}

type chatPromptTokenDetail struct {
	CachedTokens int64 `json:"cached_tokens,omitempty"`
}

type chatCompletionTokenDetail struct {
	ReasoningTokens int64 `json:"reasoning_tokens,omitempty"`
}

func chatResponse(model string, result hardenllm.Result, created int64, includeUsage, diagnostics bool) (chatCompletionResponse, error) {
	content, calls, err := outputContent(result)
	if err != nil {
		return chatCompletionResponse{}, err
	}
	message := chatMessageOutput{Role: "assistant"}

	if content != "" || len(calls) == 0 {
		message.Content = content
	}
	for _, call := range calls {
		message.ToolCalls = append(message.ToolCalls, chatToolCallOutput{
			ID: call.ID, Type: "function", Function: call.Function,
		})
	}
	finish := "stop"
	if len(calls) > 0 {
		finish = "tool_calls"
	}
	response := chatCompletionResponse{
		ID: "chatcmpl-" + projectionCallID(result), Object: "chat.completion", Created: created, Model: model,
		Choices: []chatCompletionChoice{{Index: 0, Message: message, FinishReason: finish}},
	}
	if includeUsage {
		if usage := chatUsage(result.Accounting.Result.Usage); usage != nil {
			response.Usage = usage
		}
	}
	if diagnostics {
		response.Harden = hardenExtension(result)
	}
	if err := validateHardenSize(response.Harden); err != nil {
		return chatCompletionResponse{}, err
	}
	var originalAnnotations []any
	if result.NativeResponse != nil {
		native := maps.Clone(result.NativeResponse)
		for key, value := range map[string]any{"id": response.ID, "object": response.Object, "model": response.Model, "created": response.Created} {
			fillField(native, key, value)
		}
		response.ID, response.Created, response.Model = native["id"], native["created"], native["model"]
		choices := native["choices"].([]any)
		choice := maps.Clone(choices[0].(map[string]any))
		msg := maps.Clone(choice["message"].(map[string]any))
		native["choices"] = []any{choice}
		choice["message"] = msg
		fillField(choice, "index", 0)
		fillField(choice, "finish_reason", finish)
		response.Choices[0].FinishReason = choice["finish_reason"].(string)
		fillField(msg, "role", "assistant")
		originalAnnotations, _ = msg["annotations"].([]any)
		if usage, present := native["usage"]; present {
			response.Usage = usage
		} else if response.Usage != nil {
			native["usage"] = response.Usage
		}
		delete(native, "harden")
		if diagnostics {
			native["harden"] = response.Harden
		}
		response.native = native
		effective := chatAnnotations(originalAnnotations, result, content)
		if len(effective) > 0 || originalAnnotations != nil {
			msg["annotations"] = effective
		}
		response.Choices[0].Message.Annotations = effective
	} else {
		response.Choices[0].Message.Annotations = annotations(result, content, chatCitation)
	}
	return response, nil
}

func ownedObject(original map[string]any) map[string]any {
	if original == nil {
		return make(map[string]any)
	}
	return maps.Clone(original)
}

// Native maps are owned by this delivery. Preserve provider values and fill only
// compatibility fields missing from an otherwise accepted response.
func fillField(object map[string]any, key string, value any) {
	if _, present := object[key]; !present {
		object[key] = value
	}
}

func outputItemID(id, prefix, callID string, index int) string {
	if id != "" {
		return id
	}
	return prefix + "_" + callID + "_" + strconv.Itoa(index)
}

// The public response belongs to the producer. Harden diagnostics identify the current execution.
func projectionCallID(result hardenllm.Result) string {
	if result.ProjectionCallID != "" {
		return result.ProjectionCallID
	}
	return result.CallID
}

func searchCallItems(result hardenllm.Result, includeSources, includeResults bool) []any {
	items := []any{}
	if result.Search == nil {
		return items
	}
	for index := range result.Search.Calls {
		items = append(items, searchCallItem(nil, result, index, includeSources, includeResults))
	}
	return items
}

// A search call owns its published identity, action fields, and optional results.
// All other provider extension keys stay with their original validated occurrence.
func searchCallItem(original map[string]any, result hardenllm.Result, index int, includeSources, includeResults bool) map[string]any {
	call := result.Search.Calls[index]
	item := ownedObject(original)
	item["id"] = outputItemID(call.ID, "ws", projectionCallID(result), index)
	item["type"], item["status"] = "web_search_call", call.Status
	delete(item, "results")
	if includeResults && call.HasResults {
		projected := make([]any, 0, len(call.Results))
		for _, entry := range call.Results {
			projected = append(projected, searchCallResultWire(entry))
		}
		item["results"] = projected
	}
	if call.Action == nil {
		delete(item, "action")
		return item
	}
	raw, _ := item["action"].(map[string]any)
	action := ownedObject(raw)
	item["action"] = action
	action["type"] = call.Action.Type
	for key, value := range map[string]string{"query": call.Action.Query, "url": call.Action.URL, "pattern": call.Action.Pattern} {
		if value != "" {
			action[key] = value
		} else {
			delete(action, key)
		}
	}
	delete(action, "sources")
	if includeSources {
		sources := make([]any, 0, len(call.Sources))
		for _, s := range call.Sources {
			sources = append(sources, map[string]any{"type": "url", "url": s.URL})
		}
		action["sources"] = sources
	}
	return item
}

func searchCallResultWire(entry hardenllm.SearchCallResult) map[string]any {
	if entry.Type == hardenllm.SearchResultTypeImage {
		wire := map[string]any{"type": entry.Type, "image_url": entry.ImageURL}
		if entry.ThumbnailURL != "" {
			wire["thumbnail_url"] = entry.ThumbnailURL
		}
		if entry.SourceWebsiteURL != "" {
			wire["source_website_url"] = entry.SourceWebsiteURL
		}
		if entry.Caption != "" {
			wire["caption"] = entry.Caption
		}
		if entry.ImageWidth != nil {
			wire["image_width"] = *entry.ImageWidth
		}
		if entry.ImageHeight != nil {
			wire["image_height"] = *entry.ImageHeight
		}
		return wire
	}
	wire := map[string]any{"type": entry.Type}
	if entry.URL != "" {
		wire["url"] = entry.URL
	}
	if entry.Title != "" {
		wire["title"] = entry.Title
	}
	if entry.Snippet != "" {
		wire["snippet"] = entry.Snippet
	}
	return wire
}

func annotations(result hardenllm.Result, text string, shape func(hardenllm.SearchCitation) any) []any {
	output := []any{}
	if result.Search == nil || len(result.Search.Citations) == 0 {
		return output
	}
	sum := sha256.Sum256([]byte(text))
	if hex.EncodeToString(sum[:]) != result.Search.CitationTextSHA256 {
		return output
	}
	length := utf8.RuneCountInString(text)
	for _, citation := range result.Search.Citations {
		if citation.StartIndex >= 0 && citation.EndIndex > citation.StartIndex && citation.EndIndex <= length {
			output = append(output, shape(citation))
		}
	}
	return output
}

func chatAnnotations(native []any, result hardenllm.Result, content string) []any {
	return append(slices.Clone(native), annotations(result, content, chatCitation)...)
}

func responsesCitation(c hardenllm.SearchCitation) any {
	return map[string]any{"type": "url_citation", "start_index": c.StartIndex, "end_index": c.EndIndex, "url": c.URL, "title": c.Title}
}

func chatCitation(c hardenllm.SearchCitation) any {
	return map[string]any{"type": "url_citation", "url_citation": map[string]any{"start_index": c.StartIndex, "end_index": c.EndIndex, "url": c.URL, "title": c.Title}}
}

func responsesResponse(model string, result hardenllm.Result, created int64, diagnostics bool, parallelToolCalls bool, includeSources, includeResults bool) (map[string]any, error) {
	content, calls, err := outputContent(result)
	if err != nil {
		return nil, err
	}
	response := ownedObject(result.NativeResponse)
	fillField(response, "id", "resp_"+projectionCallID(result))
	fillField(response, "object", "response")
	fillField(response, "created_at", created)
	fillField(response, "status", "completed")
	fillField(response, "model", model)
	fillField(response, "output_text", content)
	fillField(response, "parallel_tool_calls", parallelToolCalls)
	if _, present := response["usage"]; !present {
		if usage := responsesUsage(result.Accounting.Result.Usage); usage != nil {
			response["usage"] = usage
		}
	}
	if items, ok := response["output"].([]any); ok {
		items, err = completeNativeItems(slices.Clone(items), result, includeSources, includeResults, content)
		if err != nil {
			return nil, err
		}
		response["output"] = items
	} else {
		output := searchCallItems(result, includeSources, includeResults)
		if content != "" || len(calls) == 0 {
			output = append(output, responseMessage(result, content))
		}
		for index, call := range calls {
			output = append(output, map[string]any{
				"id": outputItemID(call.ItemID, "fc", projectionCallID(result), index), "type": "function_call", "status": "completed", "call_id": call.ID,
				"name": call.Function.Name, "arguments": call.Function.Arguments,
			})
		}
		response["output"] = output
	}
	delete(response, "harden")
	if diagnostics {
		extension := hardenExtension(result)
		if err := validateHardenSize(extension); err != nil {
			return nil, err
		}
		response["harden"] = extension
	}
	return response, nil
}

func responseMessage(result hardenllm.Result, text string) map[string]any {
	return map[string]any{
		"id": "msg_" + projectionCallID(result), "type": "message", "status": "completed", "role": "assistant",
		"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": annotations(result, text, responsesCitation)}},
	}
}

// Materialize parsed-only answers once and return the display text used for citation checks.
func materializeNativeText(items []any, text, aggregate string) string {
	var firstParsed map[string]any
	hasText := false
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if kind := item["type"]; kind != nil && kind != "message" {
			continue
		}
		parts, _ := item["content"].([]any)
		for _, rawPart := range parts {
			part, _ := rawPart.(map[string]any)
			if kind, present := part["type"]; present && kind != "output_text" {
				continue
			}
			if alias, ok := part["content"].(string); ok && part["text"] == nil {
				part["text"] = alias
			}
			if fragment, ok := part["text"].(string); ok {
				hasText = hasText || fragment != ""
			} else if part["parsed"] != nil || part["json"] != nil {
				if firstParsed == nil {
					firstParsed = part
				}
				part["text"] = ""
			}
		}
	}
	if !hasText && firstParsed != nil {
		if aggregate != "" {
			text = aggregate
		}
		firstParsed["text"] = text
	}
	return text
}

func completeNativeItems(items []any, result hardenllm.Result, includeSources, includeResults bool, text string) ([]any, error) {
	// Only known message contents and function-call fields are changed below.
	for i, raw := range items {
		item, _ := raw.(map[string]any)
		switch item["type"] {
		case "message", nil:
			item = maps.Clone(item)
			items[i] = item
			if parts, ok := item["content"].([]any); ok {
				parts = slices.Clone(parts)
				item["content"] = parts
				for j, rawPart := range parts {
					if part, ok := rawPart.(map[string]any); ok {
						parts[j] = maps.Clone(part)
					}
				}
			}
		case "function_call":
			items[i] = maps.Clone(item)
		}
	}
	aggregate, _ := result.NativeResponse["output_text"].(string)
	text = materializeNativeText(items, text, aggregate)
	projected := false
	hasAnswerItem := false
	callIndex := 0
	for i, raw := range items {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("invalid native output item")
		}
		if _, ok := item["content"].([]any); ok {
			fillField(item, "type", "message")
		}
		switch item["type"] {
		case "message":
			hasAnswerItem = true
			fillField(item, "id", outputItemID("", "msg", projectionCallID(result), i))
			fillField(item, "status", "completed")
			fillField(item, "role", "assistant")
			parts, _ := item["content"].([]any)
			for _, rawPart := range parts {
				part, ok := rawPart.(map[string]any)
				if !ok {
					return nil, errors.New("invalid native message part")
				}
				if _, ok := part["text"].(string); ok {
					fillField(part, "type", "output_text")
				}
				if part["type"] == "output_text" {
					fillField(part, "annotations", []any{})
					if !projected && part["text"] == text {
						if canonical := annotations(result, text, responsesCitation); len(canonical) != 0 {
							original, _ := part["annotations"].([]any)
							part["annotations"] = append(slices.Clone(original), canonical...)
						}
						projected = true
					}
				}
			}
		case "function_call":
			hasAnswerItem = true
			fillField(item, "id", outputItemID("", "fc", projectionCallID(result), i))
			fillField(item, "status", "completed")
		case "web_search_call":
			if result.Search == nil || callIndex >= len(result.Search.Calls) {
				return nil, errors.New("missing search call evidence")
			}
			items[i] = searchCallItem(item, result, callIndex, includeSources, includeResults)
			callIndex++
		}
	}
	// Admission already verified the aggregate. Give streaming clients a
	// message to consume when no delivered item carries the accepted answer.
	if !hasAnswerItem && aggregate != "" {
		items = append(items, responseMessage(result, aggregate))
	}
	return items, nil
}

func outputContent(result hardenllm.Result) (string, []hardenllm.AssistantToolCall, error) {
	var content string
	var calls []hardenllm.AssistantToolCall
	switch output := result.Output.(type) {
	case string:
		content = output
	case hardenllm.AssistantOutput:
		content, calls = output.Content, output.ToolCalls
	case *hardenllm.AssistantOutput:
		if output == nil {
			return "", nil, errors.New("the provider returned no output")
		}
		content, calls = output.Content, output.ToolCalls
	default:
		// Native object outputs have no original text. Text-based structured
		// responses use their exact original string instead of reserialization.
		if result.AssistantText == "" {
			encoded, err := json.Marshal(result.Output)
			if err != nil {
				return "", nil, errors.New("the structured result could not be encoded")
			}
			content = string(encoded)
		}
	}
	if result.AssistantText != "" {
		content = result.AssistantText
	}
	return content, calls, nil
}

func chatUsage(value hardenllm.Usage) *chatCompletionUsage {
	if value.Status != "complete" {
		return nil
	}
	usage := &chatCompletionUsage{
		PromptTokens: value.PromptTokens, CompletionTokens: value.CompletionTokens,
		TotalTokens: value.PromptTokens + value.CompletionTokens,
	}
	if value.CacheReadTokens > 0 {
		usage.PromptDetails = &chatPromptTokenDetail{CachedTokens: value.CacheReadTokens}
	}
	if value.ReasoningTokens > 0 {
		usage.CompletionDetail = &chatCompletionTokenDetail{ReasoningTokens: value.ReasoningTokens}
	}
	return usage
}

func responsesUsage(value hardenllm.Usage) map[string]any {
	if value.Status != "complete" {
		return nil
	}
	return map[string]any{
		"input_tokens": value.PromptTokens, "output_tokens": value.CompletionTokens,
		"total_tokens":          value.PromptTokens + value.CompletionTokens,
		"input_tokens_details":  map[string]any{"cached_tokens": value.CacheReadTokens},
		"output_tokens_details": map[string]any{"reasoning_tokens": value.ReasoningTokens},
	}
}

func hardenExtension(result hardenllm.Result) map[string]any {
	extension := map[string]any{
		"execution_id": result.CallID, "trace_id": result.TraceID,
		"selected_target": result.SelectedTarget, "generation_target": result.GenerationTarget,
		"result_source": result.ResultSource, "accounting": result.Accounting,
		"attempts": result.Attempts, "cache": result.Cache, "diagnostics": result.Diagnostics,
	}
	if result.Search != nil {
		search := map[string]any{"incomplete": result.Search.Incomplete}
		if len(result.Search.Warnings) > 0 {
			search["warnings"] = result.Search.Warnings
		}
		extension["search"] = search
	}
	return extension
}

func validateHardenSize(value any) error {
	if value == nil {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > maximumHardenBytes {
		return fmt.Errorf("harden diagnostics exceed the %d byte limit", maximumHardenBytes)
	}
	return nil
}

func validateResponseSize(value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return errors.New("response could not be encoded")
	}
	if len(encoded) > maximumResponseBytes {
		return errors.New("response exceeds the 16 MiB limit")
	}
	return nil
}

func outputChunks(value string, maximum int) []string {
	if maximum < 1 {
		return nil
	}
	chunks := make([]string, 0)
	for len(value) > maximum {
		end := maximum
		for end > 0 && end < len(value) && !utf8.RuneStart(value[end]) {
			end--
		}
		chunks = append(chunks, value[:end])
		value = value[end:]
	}
	if value != "" {
		chunks = append(chunks, value)
	}
	return chunks
}
