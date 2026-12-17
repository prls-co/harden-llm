package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
)

func (api *API) streamChat(writer http.ResponseWriter, request *http.Request, final chatCompletionResponse, includeUsage bool) {
	if request.Context().Err() != nil {
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("Connection", "keep-alive")
	flusher := http.NewResponseController(writer)
	writeChunk := func(chunk map[string]any) bool {
		chunk["id"], chunk["object"], chunk["created"], chunk["model"] = final.ID, "chat.completion.chunk", final.Created, final.Model
		return writeSSEData(writer, flusher, chunk)
	}
	if !writeChunk(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant"}, "finish_reason": nil}}}) {
		return
	}
	message := final.Choices[0].Message
	content, _ := message.Content.(string)
	chunks := outputChunks(content, 64<<10)
	if len(chunks) == 0 && len(message.Annotations) > 0 {
		chunks = []string{""}
	}
	for i, chunk := range chunks {
		delta := map[string]any{"content": chunk}
		if i == len(chunks)-1 && len(message.Annotations) > 0 {
			delta["annotations"] = message.Annotations
		}
		if !writeChunk(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}}) {
			return
		}
	}
	for index, call := range message.ToolCalls {
		arguments := outputChunks(call.Function.Arguments, 64<<10)
		if len(arguments) == 0 {
			arguments = []string{""}
		}
		for partIndex, value := range arguments {
			function := map[string]any{"arguments": value}
			toolCall := map[string]any{"index": index, "function": function}
			if partIndex == 0 {
				toolCall["id"], toolCall["type"] = call.ID, "function"
				function["name"] = call.Function.Name
			}
			if !writeChunk(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"tool_calls": []any{toolCall}}, "finish_reason": nil}}}) {
				return
			}
		}
	}
	terminal := map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": final.Choices[0].FinishReason}}}
	if final.Harden != nil {
		terminal["harden"] = final.Harden
	}
	if !writeChunk(terminal) {
		return
	}
	if usage := final.Usage; includeUsage && usage != nil {
		if !writeChunk(map[string]any{"choices": []any{}, "usage": usage}) {
			return
		}
	}
	_, _ = fmt.Fprint(writer, "data: [DONE]\n\n")
	_ = flusher.Flush()
}

func (api *API) streamResponses(writer http.ResponseWriter, request *http.Request, final map[string]any) {
	if request.Context().Err() != nil {
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("Connection", "keep-alive")
	flusher := http.NewResponseController(writer)
	sequence := 0
	base := map[string]any{"id": final["id"], "object": "response", "created_at": final["created_at"], "status": "in_progress", "model": final["model"], "output": []any{}}
	if !writeResponseEvent(writer, flusher, &sequence, "response.created", map[string]any{"response": base}) {
		return
	}
	if !writeResponseEvent(writer, flusher, &sequence, "response.in_progress", map[string]any{"response": base}) {
		return
	}
	for index, raw := range final["output"].([]any) {
		item := raw.(map[string]any)
		id, _ := item["id"].(string)
		added := make(map[string]any, len(item))
		for key, value := range item {
			added[key] = value
		}
		added["status"] = "in_progress"
		switch item["type"] {
		case "reasoning":
			added["summary"] = []any{}
			if !writeResponseEvent(writer, flusher, &sequence, "response.output_item.added", map[string]any{"output_index": index, "item": added}) {
				return
			}
			summaries, _ := item["summary"].([]any)
			for summaryIndex, rawPart := range summaries {
				part, _ := rawPart.(map[string]any)
				text, ok := part["text"].(string)
				if !ok || part["type"] != "summary_text" {
					continue
				}
				emit := func(event, key string, value any) bool {
					return writeResponseEvent(writer, flusher, &sequence, event, map[string]any{"item_id": id, "output_index": index, "summary_index": summaryIndex, key: value})
				}
				if !emit("response.reasoning_summary_part.added", "part", map[string]any{"type": "summary_text", "text": ""}) {
					return
				}
				for _, chunk := range outputChunks(text, 64<<10) {
					if !emit("response.reasoning_summary_text.delta", "delta", chunk) {
						return
					}
				}
				if !emit("response.reasoning_summary_text.done", "text", text) || !emit("response.reasoning_summary_part.done", "part", part) {
					return
				}
			}
		case "web_search_call":
			delete(added, "results")
			if actionRaw, ok := added["action"].(map[string]any); ok {
				actionAdded := make(map[string]any, len(actionRaw))
				for key, value := range actionRaw {
					if key != "sources" {
						actionAdded[key] = value
					}
				}
				added["action"] = actionAdded
			}
			if !writeResponseEvent(writer, flusher, &sequence, "response.output_item.added", map[string]any{"output_index": index, "item": added}) {
				return
			}
			events := []string{"in_progress"}
			status, _ := item["status"].(string)
			if status == "searching" || status == "completed" {
				events = append(events, "searching")
			}
			if status == "completed" {
				events = append(events, "completed")
			}
			for _, status := range events {
				if !writeResponseEvent(writer, flusher, &sequence, "response.web_search_call."+status, map[string]any{"output_index": index, "item_id": id}) {
					return
				}
			}
		case "message":
			added["content"] = []any{}
			if !writeResponseEvent(writer, flusher, &sequence, "response.output_item.added", map[string]any{"output_index": index, "item": added}) {
				return
			}
			parts, _ := item["content"].([]any)
			for partIndex, partRaw := range parts {
				part := partRaw.(map[string]any)
				if part["type"] != "output_text" {
					continue
				}
				text, _ := part["text"].(string)
				blank := map[string]any{"type": "output_text", "text": "", "annotations": []any{}}
				fields := func() map[string]any {
					return map[string]any{"output_index": index, "content_index": partIndex, "item_id": id}
				}
				f := fields()
				f["part"] = blank
				if !writeResponseEvent(writer, flusher, &sequence, "response.content_part.added", f) {
					return
				}
				for _, chunk := range outputChunks(text, 64<<10) {
					f = fields()
					f["delta"] = chunk
					if !writeResponseEvent(writer, flusher, &sequence, "response.output_text.delta", f) {
						return
					}
				}
				annotations, _ := part["annotations"].([]any)
				for annotationIndex, annotation := range annotations {
					f = fields()
					f["annotation_index"] = annotationIndex
					f["annotation"] = annotation
					if !writeResponseEvent(writer, flusher, &sequence, "response.output_text.annotation.added", f) {
						return
					}
				}
				f = fields()
				f["text"] = text
				if !writeResponseEvent(writer, flusher, &sequence, "response.output_text.done", f) {
					return
				}
				f = fields()
				f["part"] = part
				if !writeResponseEvent(writer, flusher, &sequence, "response.content_part.done", f) {
					return
				}
			}
		case "function_call":
			added["arguments"] = ""
			if !writeResponseEvent(writer, flusher, &sequence, "response.output_item.added", map[string]any{"output_index": index, "item": added}) {
				return
			}
			args, _ := item["arguments"].(string)
			for _, chunk := range outputChunks(args, 64<<10) {
				if !writeResponseEvent(writer, flusher, &sequence, "response.function_call_arguments.delta", map[string]any{"output_index": index, "item_id": id, "delta": chunk}) {
					return
				}
			}
			if !writeResponseEvent(writer, flusher, &sequence, "response.function_call_arguments.done", map[string]any{"output_index": index, "item_id": id, "arguments": args}) {
				return
			}
		default:
			// Unknown native items still participate in the ordered final-only lifecycle.
			if !writeResponseEvent(writer, flusher, &sequence, "response.output_item.added", map[string]any{"output_index": index, "item": item}) {
				return
			}
		}
		if !writeResponseEvent(writer, flusher, &sequence, "response.output_item.done", map[string]any{"output_index": index, "item": item}) {
			return
		}
	}
	writeResponseEvent(writer, flusher, &sequence, "response.completed", map[string]any{"response": final})
}

func writeResponseEvent(writer http.ResponseWriter, flusher *http.ResponseController, sequence *int, name string, fields map[string]any) bool {
	fields["type"] = name
	fields["sequence_number"] = *sequence
	(*sequence)++
	return writeSSEEvent(writer, flusher, name, fields)
}

func writeSSEEvent(writer http.ResponseWriter, flusher *http.ResponseController, name string, value any) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", name, encoded); err != nil {
		return false
	}
	return flusher.Flush() == nil
}

func writeSSEData(writer http.ResponseWriter, flusher *http.ResponseController, value any) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(writer, "data: %s\n\n", encoded); err != nil {
		return false
	}
	return flusher.Flush() == nil
}
