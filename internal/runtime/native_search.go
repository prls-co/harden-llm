package runtime

import (
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/prls-co/harden-llm/internal/retry"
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
		if (item["type"] != nil && item["type"] != "message") || (item["role"] != nil && item["role"] != "assistant") {
			continue
		}
		started := false
		for _, rawPart := range arrayValue(item["content"]) {
			text, _ := ResponsePartText(objectValue(rawPart))
			if text == "" {
				continue
			}
			var matched bool
			if !started {
				if messages > 0 {
					if remaining, matched = strings.CutPrefix(remaining, separator); !matched {
						return false
					}
				}
				started = true
				messages++
			}
			if remaining, matched = strings.CutPrefix(remaining, text); !matched {
				return false
			}
		}
	}
	return messages >= 2 && remaining == ""
}

// NativeSearchCall reads the known occurrence fields without assigning a
// source or interpreting provider extensions. Invalid shapes fail ValidSearchCall.
func NativeSearchCall(item map[string]any) SearchCall {
	if item["id"] != nil && !isString(item["id"]) {
		return SearchCall{}
	}
	call := SearchCall{ID: stringValue(item["id"]), Status: stringValue(item["status"])}
	if item["action"] != nil {
		a := objectValue(item["action"])
		for _, key := range [...]string{"type", "query", "url", "pattern"} {
			if a[key] != nil && !isString(a[key]) {
				return SearchCall{}
			}
		}
		call.Action = &SearchAction{Type: stringValue(a["type"]), Query: stringValue(a["query"]), URL: stringValue(a["url"]), Pattern: stringValue(a["pattern"])}
	}
	return call
}

// NativeSearchCallMatches compares the occurrence including its optional action.
func NativeSearchCallMatches(c SearchCall, item map[string]any) bool {
	other := NativeSearchCall(item)
	if c.ID != other.ID || c.Status != other.Status {
		return false
	}
	if c.Action == nil || other.Action == nil {
		return c.Action == other.Action
	}
	return *c.Action == *other.Action
}

func projectNativeSearch(result *ProviderResult, protocol string) error {
	native := result.NativeResponse
	if native == nil {
		return nil
	}
	var owned map[string]any
	if protocol == "responses" || protocol == "openai.responses" {
		items, present := native["output"].([]any)
		if !present { // Sparse native metadata uses the canonical output renderer.
			return nil
		}
		var calls []SearchCall
		if result.Search != nil && result.Search.Mode == "native" {
			calls = result.Search.Calls
		}
		index := 0
		for _, raw := range items {
			item := objectValue(raw)
			if item["type"] != "web_search_call" {
				continue
			}
			_, storedSources := objectValue(item["action"])["sources"]
			if index == len(calls) || !NativeSearchCallMatches(calls[index], item) || storedSources {
				return nativeSearchError()
			}
			index++
		}
		if index != len(calls) {
			return nativeSearchError()
		}
		owned = projectObjects(native, "output", func(item map[string]any) map[string]any {
			if item["type"] != "message" && item["type"] != nil {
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
			owned := maps.Clone(choice)
			owned["message"] = message
			return owned
		})
	}
	if owned != nil {
		result.NativeResponse = owned
	}
	return nil
}

func nativeSearchError() error {
	return &retry.ProviderError{Err: errors.New("native web search calls conflict with accepted evidence"), Code: "NATIVE_OUTPUT_INVALID", Category: retry.CategoryOther}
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
