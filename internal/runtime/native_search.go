package runtime

import (
	"maps"
	"slices"
	"strings"
)

// EqualJoinedSearchAggregate compares assistant message boundaries while the
// provider still has all the original items. Parts within a message are adjacent.
func EqualJoinedSearchAggregate(items []any, aggregate string) bool {
	for _, separator := range [...]string{"", " ", "\n", "\n\n"} {
		if matchesSearchJoin(items, aggregate, separator) {
			return true
		}
	}
	return false
}

func matchesSearchJoin(items []any, remaining, separator string) bool {
	messages := 0
	for _, raw := range items {
		item := objectValue(raw)
		if !isAssistantMessageItem(item) {
			continue
		}
		var matched, hasText bool
		remaining, hasText, matched = consumeMessageParts(arrayValue(item["content"]), remaining, separator, messages > 0)
		if !matched {
			return false
		}
		if hasText {
			messages++
		}
	}
	return messages >= 2 && remaining == ""
}

func consumeMessageParts(parts []any, remaining, separator string, requireSeparator bool) (string, bool, bool) {
	started := false
	for _, rawPart := range parts {
		text, _ := ResponsePartText(objectValue(rawPart))
		if text == "" {
			continue
		}
		var matched bool
		if !started {
			if requireSeparator {
				if remaining, matched = strings.CutPrefix(remaining, separator); !matched {
					return "", false, false
				}
			}
			started = true
		}
		if remaining, matched = strings.CutPrefix(remaining, text); !matched {
			return "", false, false
		}
	}
	return remaining, started, true
}

// ParseNativeSearchCall reads the known occurrence fields without assigning a
// source or interpreting provider extensions.
func ParseNativeSearchCall(item map[string]any) (SearchCall, bool) {
	if !hasOptionalStrings(item, "id") {
		return SearchCall{}, false
	}
	call := SearchCall{ID: stringValue(item["id"]), Status: stringValue(item["status"])}
	if actionRaw := item["action"]; actionRaw != nil {
		action, ok := actionRaw.(map[string]any)
		if !ok || !hasOptionalStrings(action, "type", "query", "url", "pattern") {
			return SearchCall{}, false
		}
		call.Action = &SearchAction{
			Type:    stringValue(action["type"]),
			Query:   stringValue(action["query"]),
			URL:     stringValue(action["url"]),
			Pattern: stringValue(action["pattern"]),
		}
	}
	return call, true
}

// NativeSearchCall preserves source compatibility for callers that validate the
// returned SearchCall via ValidSearchCall.
func NativeSearchCall(item map[string]any) SearchCall {
	call, _ := ParseNativeSearchCall(item)
	return call
}

// NativeSearchCallMatches compares the occurrence including its optional action.
func NativeSearchCallMatches(c SearchCall, item map[string]any) bool {
	other, ok := ParseNativeSearchCall(item)
	if !ok || c.ID != other.ID || c.Status != other.Status {
		return false
	}
	if c.Action == nil || other.Action == nil {
		return c.Action == other.Action
	}
	return *c.Action == *other.Action
}

func validateNativeSearchCalls(native map[string]any, rawProtocol string, search *SearchResult) error {
	if native == nil {
		return nil
	}
	protocol, _ := NormalizeNativeProtocol(rawProtocol)
	if protocol != ProtocolOpenAIResponses {
		return nil
	}
	items, present := native["output"].([]any)
	if !present { // Sparse native metadata uses the canonical output renderer.
		return nil
	}
	var calls []SearchCall
	if search != nil && search.Mode == SearchModeNative {
		calls = search.Calls
	}
	index := 0
	for _, raw := range items {
		item := objectValue(raw)
		if item["type"] != "web_search_call" {
			continue
		}
		_, storedSources := objectValue(item["action"])["sources"]
		_, storedResults := item["results"]
		if index == len(calls) || !NativeSearchCallMatches(calls[index], item) || storedSources || storedResults {
			return providerContractError("NATIVE_OUTPUT_INVALID", "native web search calls conflict with accepted evidence")
		}
		index++
	}
	if index != len(calls) {
		return providerContractError("NATIVE_OUTPUT_INVALID", "native web search calls conflict with accepted evidence")
	}
	return nil
}

func stripNativeURLCitations(native map[string]any, rawProtocol string) map[string]any {
	if native == nil {
		return nil
	}
	protocol, ok := NormalizeNativeProtocol(rawProtocol)
	if !ok {
		return native
	}
	var owned map[string]any
	if protocol == ProtocolOpenAIResponses {
		if _, present := native["output"].([]any); !present {
			return native
		}
		owned = projectObjects(native, "output", func(item map[string]any) map[string]any {
			if !isResponseMessageItem(item) {
				return nil
			}
			return projectObjects(item, "content", func(part map[string]any) map[string]any {
				if !IsResponseTextPart(part) {
					return nil
				}
				return projectNativeAnnotations(part)
			})
		})
	} else {
		owned = projectObjects(native, "choices", func(choice map[string]any) map[string]any {
			message := projectNativeAnnotations(objectValue(choice["message"]))
			if message == nil {
				return nil
			}
			updated := maps.Clone(choice)
			updated["message"] = message
			return updated
		})
	}
	if owned != nil {
		return owned
	}
	return native
}

// projectObjects copies the array and its parent only when a child changed.
// Returning nil means the original object is untouched.
func projectObjects(parent map[string]any, key string, project func(map[string]any) map[string]any) map[string]any {
	items := arrayValue(parent[key])
	var owned []any
	for i, raw := range items {
		if item := project(objectValue(raw)); item != nil {
			if owned == nil {
				owned = slices.Clone(items)
			}
			owned[i] = item
		}
	}
	if owned == nil {
		return nil
	}
	updated := maps.Clone(parent)
	updated[key] = owned
	return updated
}

func projectNativeAnnotations(part map[string]any) map[string]any {
	value, present := part["annotations"]
	if !present {
		return nil
	}
	entries, ok := value.([]any)
	omit := func(v any) bool {
		kind := stringValue(objectValue(v)["type"])
		return strings.TrimSpace(kind) == "" || kind == "url_citation"
	}
	if ok && !slices.ContainsFunc(entries, omit) {
		return nil
	}
	owned := maps.Clone(part)
	if ok {
		owned["annotations"] = slices.DeleteFunc(slices.Clone(entries), omit)
	} else {
		owned["annotations"] = []any{}
	}
	return owned
}
