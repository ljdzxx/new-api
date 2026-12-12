package common

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/tidwall/gjson"
)

const (
	MaxBillableToolCallCount = 10_000
	decimalDigits            = "0123456789"
)

// CanonicalOpenAIWebSearchToolType maps OpenAI Responses hosted web search tool
// declarations (including dated versions such as web_search_2025_08_26 and
// web_search_preview_2025_03_11) to their canonical tool key.
func CanonicalOpenAIWebSearchToolType(toolType string) string {
	name := strings.ToLower(strings.TrimSpace(toolType))
	if name == dto.BuildInToolWebSearchPreview || strings.HasPrefix(name, dto.BuildInToolWebSearchPreview+"_") {
		return dto.BuildInToolWebSearchPreview
	}
	if name == dto.BuildInToolWebSearch || strings.HasPrefix(name, dto.BuildInToolWebSearch+"_2") {
		return dto.BuildInToolWebSearch
	}
	return ""
}

func IsOpenAIWebSearchToolType(toolType string) bool {
	return CanonicalOpenAIWebSearchToolType(toolType) != ""
}

func (info *RelayInfo) ensureBuiltInTools() {
	if info.ResponsesUsageInfo == nil {
		info.ResponsesUsageInfo = &ResponsesUsageInfo{}
	}
	if info.ResponsesUsageInfo.BuiltInTools == nil {
		info.ResponsesUsageInfo.BuiltInTools = make(map[string]*BuildInToolInfo)
	}
}

// WebSearchToolKey resolves the canonical tool key ("web_search_preview" or
// "web_search") under which hosted OpenAI/Codex web search calls bill for this
// request. Preview wins when both are declared and is the fallback when neither
// was declared in BuiltInTools.
func (info *RelayInfo) WebSearchToolKey() string {
	if info == nil {
		return dto.BuildInToolWebSearchPreview
	}
	info.ensureBuiltInTools()
	preview := false
	standard := false
	var previewCtx, standardCtx string
	for name, tool := range info.ResponsesUsageInfo.BuiltInTools {
		switch CanonicalOpenAIWebSearchToolType(name) {
		case dto.BuildInToolWebSearchPreview:
			preview = true
			if tool != nil && tool.SearchContextSize != "" && (previewCtx == "" || name == dto.BuildInToolWebSearchPreview) {
				previewCtx = tool.SearchContextSize
			}
		case dto.BuildInToolWebSearch:
			standard = true
			if tool != nil && tool.SearchContextSize != "" && (standardCtx == "" || name == dto.BuildInToolWebSearch) {
				standardCtx = tool.SearchContextSize
			}
		}
	}
	if preview {
		entry := info.ensureBuiltInToolEntry(dto.BuildInToolWebSearchPreview)
		if entry.SearchContextSize == "" && previewCtx != "" {
			entry.SearchContextSize = previewCtx
		}
		return dto.BuildInToolWebSearchPreview
	}
	if standard {
		entry := info.ensureBuiltInToolEntry(dto.BuildInToolWebSearch)
		if entry.SearchContextSize == "" && standardCtx != "" {
			entry.SearchContextSize = standardCtx
		}
		return dto.BuildInToolWebSearch
	}
	return dto.BuildInToolWebSearchPreview
}

func (info *RelayInfo) ensureBuiltInToolEntry(name string) *BuildInToolInfo {
	info.ensureBuiltInTools()
	if existing, ok := info.ResponsesUsageInfo.BuiltInTools[name]; ok && existing != nil {
		if existing.ToolName == "" {
			existing.ToolName = name
		}
		return existing
	}
	entry := &BuildInToolInfo{ToolName: name}
	info.ResponsesUsageInfo.BuiltInTools[name] = entry
	return entry
}

// IsBillableOpenAIWebSearchCall reports whether a Responses web_search_call
// item counts as a billable search action. OpenAI and Codex emit separate
// web_search_call items for search, open_page, and find_in_page; only completed
// search actions are billed (open_page, find_in_page, and failed/unfinished
// items are free). Items that omit status or action.type are treated as
// searches for compatibility with older or minimal payloads.
func IsBillableOpenAIWebSearchCall(item *dto.ResponsesOutput) bool {
	if item == nil || item.Type != dto.BuildInCallWebSearchCall {
		return false
	}
	if status := strings.ToLower(strings.TrimSpace(item.Status)); status != "" && status != "completed" {
		return false
	}
	if len(item.Action) == 0 {
		return true
	}
	actionType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(item.Action, "type").String()))
	return actionType == "" || actionType == "search"
}

// IsBillableCompletedWebSearchGJSON checks a gjson-decoded Responses output
// item where the caller requires an explicit completed status (e.g. when both
// output_item.added and output_item.done pass through the same observer).
func IsBillableCompletedWebSearchGJSON(item gjson.Result) bool {
	if item.Get("type").String() != dto.BuildInCallWebSearchCall {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(item.Get("status").String()), "completed") {
		return false
	}
	action := item.Get("action")
	if !action.Exists() || action.Type == gjson.Null {
		return true
	}
	actionType := strings.ToLower(strings.TrimSpace(action.Get("type").String()))
	return actionType == "" || actionType == "search"
}

// CountOpenAIWebSearchCall increments the request's web search call count by 1
// when item is a billable completed search action.
func (info *RelayInfo) CountOpenAIWebSearchCall(item *dto.ResponsesOutput) bool {
	if info == nil || !IsBillableOpenAIWebSearchCall(item) {
		return false
	}
	key := info.WebSearchToolKey()
	entry := info.ensureBuiltInToolEntry(key)
	if entry.CallCount >= MaxBillableToolCallCount {
		common.SysError("OpenAI web search count exceeded billing bound")
		entry.CallCount = MaxBillableToolCallCount
		return true
	}
	entry.CallCount++
	return true
}

// CountResponsesFileSearchCall increments the request's file_search call count.
func (info *RelayInfo) CountResponsesFileSearchCall() bool {
	if info == nil {
		return false
	}
	entry := info.ensureBuiltInToolEntry(dto.BuildInToolFileSearch)
	if entry.CallCount >= MaxBillableToolCallCount {
		common.SysError("OpenAI file search count exceeded billing bound")
		entry.CallCount = MaxBillableToolCallCount
		return true
	}
	entry.CallCount++
	return true
}

// ResponsesWebSearchRequests extracts an exact whole-number count from
// tool_usage.web_search.num_requests (or response.tool_usage.web_search.num_requests
// on terminal stream events). Missing, negative, fractional, or non-numeric
// values return ok=false so per-item fallback counts remain intact.
func ResponsesWebSearchRequests(raw []byte) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	count := gjson.GetBytes(raw, "tool_usage.web_search.num_requests")
	if !count.Exists() {
		count = gjson.GetBytes(raw, "response.tool_usage.web_search.num_requests")
	}
	if count.Type != gjson.Number {
		return 0, false
	}
	return BillableCountFromJSONNumber(strings.TrimSpace(count.Raw))
}

// BillableCountFromJSONNumber parses a JSON number literal as an exact non-negative
// integer without float rounding or large-exponent allocation. Counts exceeding
// MaxBillableToolCallCount are clamped to MaxBillableToolCallCount.
func BillableCountFromJSONNumber(literal string) (int, bool) {
	negative := false
	if rest, ok := strings.CutPrefix(literal, "-"); ok {
		negative, literal = true, rest
	}
	mantissa, exponent, hasExponent := literal, "", false
	if i := strings.IndexAny(literal, "eE"); i >= 0 {
		mantissa, exponent, hasExponent = literal[:i], literal[i+1:], true
	}
	intPart, fracPart, hasFraction := strings.Cut(mantissa, ".")
	if intPart == "" || strings.Trim(intPart, decimalDigits) != "" ||
		(hasFraction && (fracPart == "" || strings.Trim(fracPart, decimalDigits) != "")) {
		return 0, false
	}
	exponentNegative := false
	if hasExponent {
		if rest, ok := strings.CutPrefix(exponent, "-"); ok {
			exponentNegative, exponent = true, rest
		} else {
			exponent = strings.TrimPrefix(exponent, "+")
		}
		if exponent == "" || strings.Trim(exponent, decimalDigits) != "" {
			return 0, false
		}
	}

	digits := strings.TrimLeft(intPart+fracPart, "0")
	if digits == "" {
		return 0, true
	}
	if negative {
		return 0, false
	}
	significant := strings.TrimRight(digits, "0")

	const exponentLimit = int64(1) << 40
	var exp int64
	for _, d := range exponent {
		exp = min(exp*10+int64(d-'0'), exponentLimit)
	}
	if exponentNegative {
		exp = -exp
	}
	scale := exp + int64(len(digits)-len(significant)) - int64(len(fracPart))
	if scale < 0 {
		return 0, false
	}

	value := int64(0)
	for _, d := range significant {
		value = value*10 + int64(d-'0')
		if value > MaxBillableToolCallCount {
			common.SysError("OpenAI web search tool_usage count exceeded billing bound")
			return MaxBillableToolCallCount, true
		}
	}
	for range scale {
		value *= 10
		if value > MaxBillableToolCallCount {
			common.SysError("OpenAI web search tool_usage count exceeded billing bound")
			return MaxBillableToolCallCount, true
		}
	}
	return int(value), true
}

// ApplyOpenAIResponsesToolUsage overrides per-item web_search_call counts when
// the upstream response explicitly reports tool_usage.web_search.num_requests.
func (info *RelayInfo) ApplyOpenAIResponsesToolUsage(raw []byte) (int, bool) {
	if info == nil {
		return 0, false
	}
	count, ok := ResponsesWebSearchRequests(raw)
	if !ok {
		return 0, false
	}
	key := info.WebSearchToolKey()
	entry := info.ensureBuiltInToolEntry(key)
	entry.CallCount = count
	for name, tool := range info.ResponsesUsageInfo.BuiltInTools {
		if name != key && IsOpenAIWebSearchToolType(name) && tool != nil {
			tool.CallCount = 0
		}
	}
	return count, true
}

// OpenAIWebSearchUsage aggregates the recorded OpenAI/Codex web search call
// count, canonical tool key ("web_search" or "web_search_preview"), and search
// context size for settlement.
func (info *RelayInfo) OpenAIWebSearchUsage() (count int, canonicalTool string, searchContextSize string) {
	if info == nil || info.ResponsesUsageInfo == nil || len(info.ResponsesUsageInfo.BuiltInTools) == 0 {
		return 0, "", ""
	}
	hasPreviewCall := false
	hasStandardCall := false
	hasPreviewDeclared := false
	hasStandardDeclared := false
	var previewCtx, standardCtx string

	for name, tool := range info.ResponsesUsageInfo.BuiltInTools {
		if tool == nil {
			continue
		}
		kind := CanonicalOpenAIWebSearchToolType(name)
		switch kind {
		case dto.BuildInToolWebSearchPreview:
			hasPreviewDeclared = true
			if tool.SearchContextSize != "" && previewCtx == "" {
				previewCtx = tool.SearchContextSize
			}
			if tool.CallCount > 0 {
				hasPreviewCall = true
				count += tool.CallCount
			}
		case dto.BuildInToolWebSearch:
			hasStandardDeclared = true
			if tool.SearchContextSize != "" && standardCtx == "" {
				standardCtx = tool.SearchContextSize
			}
			if tool.CallCount > 0 {
				hasStandardCall = true
				count += tool.CallCount
			}
		}
	}
	if count <= 0 {
		return 0, "", ""
	}
	if count > MaxBillableToolCallCount {
		count = MaxBillableToolCallCount
	}
	switch {
	case hasPreviewCall:
		canonicalTool = dto.BuildInToolWebSearchPreview
		searchContextSize = previewCtx
	case hasStandardCall:
		canonicalTool = dto.BuildInToolWebSearch
		searchContextSize = standardCtx
	case hasPreviewDeclared:
		canonicalTool = dto.BuildInToolWebSearchPreview
		searchContextSize = previewCtx
	case hasStandardDeclared:
		canonicalTool = dto.BuildInToolWebSearch
		searchContextSize = standardCtx
	default:
		canonicalTool = dto.BuildInToolWebSearchPreview
	}
	if searchContextSize == "" {
		searchContextSize = "medium"
	}
	return count, canonicalTool, searchContextSize
}
