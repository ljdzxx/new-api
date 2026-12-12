package common

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonicalOpenAIWebSearchToolType(t *testing.T) {
	assert.Equal(t, dto.BuildInToolWebSearch, CanonicalOpenAIWebSearchToolType("web_search"))
	assert.Equal(t, dto.BuildInToolWebSearch, CanonicalOpenAIWebSearchToolType("web_search_2025_08_26"))
	assert.Equal(t, dto.BuildInToolWebSearchPreview, CanonicalOpenAIWebSearchToolType("web_search_preview"))
	assert.Equal(t, dto.BuildInToolWebSearchPreview, CanonicalOpenAIWebSearchToolType("web_search_preview_2025_03_11"))
	assert.Equal(t, "", CanonicalOpenAIWebSearchToolType("file_search"))
	assert.Equal(t, "", CanonicalOpenAIWebSearchToolType("web_search_custom"))
}

func TestIsBillableOpenAIWebSearchCall(t *testing.T) {
	tests := []struct {
		name string
		item *dto.ResponsesOutput
		want bool
	}{
		{
			name: "completed search action",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, Status: "completed", Action: json.RawMessage(`{"type":"search","query":"golang"}`)},
			want: true,
		},
		{
			name: "minimal payload without action or status",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall},
			want: true,
		},
		{
			name: "open_page action is free",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, Status: "completed", Action: json.RawMessage(`{"type":"open_page","url":"https://go.dev"}`)},
			want: false,
		},
		{
			name: "case-insensitive open_page is free",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, Status: "completed", Action: json.RawMessage(`{"type":" OPEN_PAGE "}`)},
			want: false,
		},
		{
			name: "find_in_page action is free",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, Status: "completed", Action: json.RawMessage(`{"type":"find_in_page","pattern":"chan"}`)},
			want: false,
		},
		{
			name: "failed search is free",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, Status: "failed", Action: json.RawMessage(`{"type":"search","query":"golang"}`)},
			want: false,
		},
		{
			name: "in_progress search is not yet billable",
			item: &dto.ResponsesOutput{Type: dto.BuildInCallWebSearchCall, Status: "in_progress", Action: json.RawMessage(`{"type":"search","query":"golang"}`)},
			want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsBillableOpenAIWebSearchCall(tt.item))
		})
	}
}

func TestBillableCountFromJSONNumber(t *testing.T) {
	tests := []struct {
		literal string
		want    int
		ok      bool
	}{
		{"0", 0, true},
		{"0.0", 0, true},
		{"3", 3, true},
		{"1e2", 100, true},
		{"2.5e1", 25, true},
		{"10000", MaxBillableToolCallCount, true},
		{"10001", MaxBillableToolCallCount, true},
		{"1e100000000", MaxBillableToolCallCount, true},
		{"-1", 0, false},
		{"-0", 0, true},
		{"1.5", 0, false},
		{"9999.9999999999999", 0, false},
		{"1e-5", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		got, ok := BillableCountFromJSONNumber(tt.literal)
		assert.Equal(t, tt.ok, ok, tt.literal)
		if tt.ok {
			assert.Equal(t, tt.want, got, tt.literal)
		}
	}
}

func TestApplyOpenAIResponsesToolUsageOverridesFallback(t *testing.T) {
	info := &RelayInfo{
		ResponsesUsageInfo: &ResponsesUsageInfo{
			BuiltInTools: map[string]*BuildInToolInfo{
				"web_search_2025_08_26": {ToolName: "web_search_2025_08_26", SearchContextSize: "high"},
			},
		},
	}
	require.True(t, info.CountOpenAIWebSearchCall(&dto.ResponsesOutput{
		Type:   dto.BuildInCallWebSearchCall,
		Status: "completed",
		Action: json.RawMessage(`{"type":"search","query":"first"}`),
	}))
	count, tool, ctxSize := info.OpenAIWebSearchUsage()
	assert.Equal(t, 1, count)
	assert.Equal(t, dto.BuildInToolWebSearch, tool)
	assert.Equal(t, "high", ctxSize)

	// Invalid fractional count leaves fallback count intact.
	_, ok := info.ApplyOpenAIResponsesToolUsage([]byte(`{"tool_usage":{"web_search":{"num_requests":1.5}}}`))
	assert.False(t, ok)
	count, _, _ = info.OpenAIWebSearchUsage()
	assert.Equal(t, 1, count)

	// Authoritative terminal count overrides fallback count.
	applied, ok := info.ApplyOpenAIResponsesToolUsage([]byte(`{"type":"response.completed","response":{"tool_usage":{"web_search":{"num_requests":4}}}}`))
	assert.True(t, ok)
	assert.Equal(t, 4, applied)
	count, tool, ctxSize = info.OpenAIWebSearchUsage()
	assert.Equal(t, 4, count)
	assert.Equal(t, dto.BuildInToolWebSearch, tool)
	assert.Equal(t, "high", ctxSize)

	// Explicit zero silences per-item counts.
	applied, ok = info.ApplyOpenAIResponsesToolUsage([]byte(`{"tool_usage":{"web_search":{"num_requests":0}}}`))
	assert.True(t, ok)
	assert.Equal(t, 0, applied)
	count, _, _ = info.OpenAIWebSearchUsage()
	assert.Equal(t, 0, count)
}

func TestGenRelayInfoResponsesAndRetryReset(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

	req := &dto.OpenAIResponsesRequest{
		Model: "gpt-5-codex",
		Input: json.RawMessage(`"search latest go release"`),
		Tools: json.RawMessage(`[{"type":"web_search","search_context_size":"high"}]`),
	}
	info := GenRelayInfoResponses(c, req)
	require.NotNil(t, info.ResponsesUsageInfo)
	require.Contains(t, info.ResponsesUsageInfo.BuiltInTools, dto.BuildInToolWebSearch)
	assert.Equal(t, "high", info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearch].SearchContextSize)

	require.True(t, info.CountOpenAIWebSearchCall(&dto.ResponsesOutput{
		Type:   dto.BuildInCallWebSearchCall,
		Status: "completed",
	}))
	count, _, _ := info.OpenAIWebSearchUsage()
	assert.Equal(t, 1, count)

	// Channel retry must reset accumulated CallCount without losing declared tool metadata.
	info.InitChannelMeta(c)
	count, _, _ = info.OpenAIWebSearchUsage()
	assert.Equal(t, 0, count)
	assert.Equal(t, "high", info.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearch].SearchContextSize)
}
