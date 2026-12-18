package providers

import (
	"regexp"
	"strings"

	"github.com/prls-co/harden-llm/internal/runtime"
)

var searchURLPattern = regexp.MustCompile(`https?://[^\s<>"\x60]+`)

func normalizeSearch(prepared preparedRequest, response map[string]any, assistantText string) *runtime.SearchResult {
	if prepared.searchMode == "" {
		return nil
	}
	e := &searchEvidence{
		result: &runtime.SearchResult{Mode: prepared.searchMode, Sources: []runtime.SearchSource{}, CostStatus: "unavailable"},
		seen:   map[string]bool{}, text: assistantText,
	}
	result := e.result
	if prepared.webSearch != nil {
		prepared.webSearch.state.mu.Lock()
		context := prepared.webSearch.state.result
		prepared.webSearch.state.mu.Unlock()
		result.Executed = context != ""
		var sources []runtime.SearchSource
		for _, raw := range searchURLPattern.FindAllString(context, -1) {
			sources = append(sources, runtime.SearchSource{URL: strings.TrimRight(raw, ").,;]")})
		}
		if result.Executed {
			e.addCall(runtime.SearchCall{Status: "completed", Action: &runtime.SearchAction{Type: "search", Query: prepared.webSearch.query}}, sources)
		}
	}
	finalIndex := runtime.FinalResponseOutput(response)
	citationTextSeen := false
	for i, raw := range arrayValue(response["output"]) {
		item := objectValue(raw)
		if item["type"] == "web_search_call" {
			result.Executed = result.Executed || item["status"] == "completed"
			a := objectValue(item["action"])
			var sources []runtime.SearchSource
			for _, source := range e.array(a["sources"]) {
				s := objectValue(source)
				if s["type"] != "url" {
					e.warn(runtime.SearchWarningUnsupportedSourceType)
					if url := stringValue(s["url"]); url != "" {
						e.addSource(url, stringValue(s["title"]))
					}
					continue
				}
				sources = append(sources, runtime.SearchSource{URL: stringValue(s["url"]), Title: stringValue(s["title"])})
			}
			var hasResults bool
			var callResults []runtime.SearchCallResult
			if prepared.includeResults {
				hasResults, callResults = parseWebSearchCallResults(e, item)
			}
			e.addCallWithResults(runtime.NativeSearchCall(item), sources, hasResults, callResults)
		}
		if item["type"] == "search_results" {
			result.Executed = true
			for _, source := range e.array(item["results"]) {
				s := objectValue(source)
				e.addSource(stringValue(s["url"]), stringValue(s["title"]))
			}
		}
		if kind := item["type"]; kind != nil && kind != "message" {
			continue
		}
		for _, content := range arrayValue(item["content"]) {
			part := objectValue(content)
			if !runtime.IsResponseTextPart(part) {
				continue
			}
			text, _ := runtime.ResponsePartText(part)
			firstText := !citationTextSeen && i == finalIndex && strings.TrimSpace(text) != ""
			for _, annotation := range e.array(part["annotations"]) {
				a := objectValue(annotation)
				if a["type"] != "url_citation" {
					e.warn(runtime.SearchWarningUnsupportedCitationType)
					continue
				}
				url, title := stringValue(a["url"]), stringValue(a["title"])
				if !e.addSource(url, title) {
					continue
				}
				if !firstText || text != assistantText {
					e.warn(runtime.SearchWarningCitationTextUnavailable)
					continue
				}
				start, startOK := searchIndex(a["start_index"], false)
				end, endOK := searchIndex(a["end_index"], false)
				if !startOK || !endOK {
					e.warn(runtime.SearchWarningInvalidCitation)
					continue
				}
				e.addCitation(url, title, start, end)
			}
			citationTextSeen = citationTextSeen || firstText
		}
	}
	toolResults := make(map[string]map[string]any)
	for _, raw := range arrayValue(response["content"]) {
		item := objectValue(raw)
		if item["type"] == "web_search_tool_result" {
			toolResults[stringValue(item["tool_use_id"])] = item
		}
	}
	for _, raw := range arrayValue(response["content"]) {
		item := objectValue(raw)
		if item["type"] == "server_tool_use" && item["name"] == "web_search" {
			id := stringValue(item["id"])
			if block, ok := toolResults[id]; ok && id != "" {
				var sources []runtime.SearchSource
				for _, raw := range e.array(block["content"]) {
					value := objectValue(raw)
					sources = append(sources, runtime.SearchSource{URL: stringValue(value["url"]), Title: stringValue(value["title"])})
				}
				e.addCall(runtime.SearchCall{ID: id, Status: "completed", Action: &runtime.SearchAction{Type: "search", Query: stringValue(objectValue(item["input"])["query"])}}, sources)
			} else {
				e.warn(runtime.SearchWarningInvalidCall)
			}
		}
		if item["type"] == "web_search_tool_result" {
			result.Executed = true
		}
	}
	if prepared.protocol == "anthropic.messages" {
		e.anthropicCitations(arrayValue(response["content"]))
	}
	for i, raw := range arrayValue(response["candidates"]) {
		candidate := objectValue(raw)
		grounding, groundingOK := candidate["groundingMetadata"].(map[string]any)
		if candidate["groundingMetadata"] != nil && !groundingOK {
			e.warn(runtime.SearchWarningMalformedMetadata)
		}
		if i == 0 {
			entry := stringValue(objectValue(grounding["searchEntryPoint"])["renderedContent"])
			result.EntryPointHTML = boundedWebSearchText(entry, 32768)
			if result.EntryPointHTML != entry {
				e.warn(runtime.SearchWarningEntryPointTruncated)
			}
		}
		queries := e.array(grounding["webSearchQueries"])
		result.Executed = result.Executed || len(queries) > 0
		for _, q := range queries {
			e.addCall(runtime.SearchCall{Status: "completed", Action: &runtime.SearchAction{Type: "search", Query: stringValue(q)}}, nil)
		}
		for _, chunk := range e.array(grounding["groundingChunks"]) {
			web, webOK := objectValue(chunk)["web"].(map[string]any)
			if !webOK {
				e.warn(runtime.SearchWarningUnsupportedSourceType)
				continue
			}
			e.addSource(stringValue(web["uri"]), stringValue(web["title"]))
		}
		if prepared.protocol == "google.gemini.generateContent" {
			e.geminiCitations(candidate, i == 0)
		}
	}
	for _, source := range e.array(response["search_results"]) {
		s := objectValue(source)
		e.addSource(stringValue(s["url"]), stringValue(s["title"]))
	}
	for _, source := range e.array(response["citations"]) {
		e.addSource(stringValue(source), "")
	}
	return result
}

func parseWebSearchCallResults(e *searchEvidence, item map[string]any) (bool, []runtime.SearchCallResult) {
	raw, present := item["results"]
	if !present || raw == nil {
		return false, nil
	}
	entries, ok := raw.([]any)
	if !ok {
		e.warn(runtime.SearchWarningMalformedMetadata)
		return false, nil
	}
	results := make([]runtime.SearchCallResult, 0, len(entries))
	for _, entryRaw := range entries {
		entry, ok := entryRaw.(map[string]any)
		if !ok {
			e.warn(runtime.SearchWarningInvalidResult)
			continue
		}
		kind := stringValue(entry["type"])
		switch kind {
		case runtime.SearchResultTypeText:
			urlStr := strings.TrimSpace(stringValue(entry["url"]))
			if urlStr != "" && !runtime.ValidSearchURL(urlStr) {
				e.warn(runtime.SearchWarningInvalidResult)
				continue
			}
			titleRaw := strings.ToValidUTF8(stringValue(entry["title"]), "")
			title := boundedWebSearchText(titleRaw, runtime.MaxSearchTitleBytes)
			if title != titleRaw {
				e.warn(runtime.SearchWarningResultTruncated)
			}
			snippetRaw := stringValue(entry["snippet"])
			if snippetRaw == "" {
				snippetRaw = stringValue(entry["text"])
			}
			if snippetRaw == "" {
				snippetRaw = stringValue(entry["content"])
			}
			snippetRaw = strings.ToValidUTF8(snippetRaw, "")
			snippet := boundedWebSearchText(snippetRaw, runtime.MaxSearchSnippetBytes)
			if snippet != snippetRaw {
				e.warn(runtime.SearchWarningResultTruncated)
			}
			if urlStr == "" && title == "" && snippet == "" {
				e.warn(runtime.SearchWarningInvalidResult)
				continue
			}
			results = append(results, runtime.SearchCallResult{
				Type:    runtime.SearchResultTypeText,
				URL:     urlStr,
				Title:   title,
				Snippet: snippet,
			})
		case runtime.SearchResultTypeImage:
			imageURL := strings.TrimSpace(stringValue(entry["image_url"]))
			if !runtime.ValidSearchURL(imageURL) {
				e.warn(runtime.SearchWarningInvalidResult)
				continue
			}
			thumbURL := strings.TrimSpace(stringValue(entry["thumbnail_url"]))
			if thumbURL != "" && !runtime.ValidSearchURL(thumbURL) {
				e.warn(runtime.SearchWarningInvalidResult)
				continue
			}
			sourceWebsiteURL := strings.TrimSpace(stringValue(entry["source_website_url"]))
			if sourceWebsiteURL != "" && !runtime.ValidSearchURL(sourceWebsiteURL) {
				e.warn(runtime.SearchWarningInvalidResult)
				continue
			}
			captionRaw := strings.ToValidUTF8(stringValue(entry["caption"]), "")
			caption := boundedWebSearchText(captionRaw, runtime.MaxSearchCaptionBytes)
			if caption != captionRaw {
				e.warn(runtime.SearchWarningResultTruncated)
			}
			var widthPtr, heightPtr *int
			if rawW, hasW := entry["image_width"]; hasW && rawW != nil {
				w, validW := searchIndex(rawW, false)
				if !validW {
					e.warn(runtime.SearchWarningInvalidResult)
					continue
				}
				widthPtr = &w
			}
			if rawH, hasH := entry["image_height"]; hasH && rawH != nil {
				h, validH := searchIndex(rawH, false)
				if !validH {
					e.warn(runtime.SearchWarningInvalidResult)
					continue
				}
				heightPtr = &h
			}
			results = append(results, runtime.SearchCallResult{
				Type:             runtime.SearchResultTypeImage,
				ImageURL:         imageURL,
				ThumbnailURL:     thumbURL,
				SourceWebsiteURL: sourceWebsiteURL,
				Caption:          caption,
				ImageWidth:       widthPtr,
				ImageHeight:      heightPtr,
			})
		default:
			e.warn(runtime.SearchWarningUnsupportedResultType)
		}
	}
	return true, results
}
