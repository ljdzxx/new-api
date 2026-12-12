package codex

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCodexGetRequestURL(t *testing.T) {
	adaptor := &Adaptor{}
	tests := []struct {
		mode    int
		wantURL string
		wantErr bool
	}{
		{relayconstant.RelayModeResponses, "https://chatgpt.com/backend-api/codex/responses", false},
		{relayconstant.RelayModeResponsesCompact, "https://chatgpt.com/backend-api/codex/responses/compact", false},
		{relayconstant.RelayModeAlphaSearch, "https://chatgpt.com/backend-api/codex/alpha/search", false},
		{relayconstant.RelayModeChatCompletions, "", true},
	}
	for _, tt := range tests {
		info := &relaycommon.RelayInfo{
			RelayMode: tt.mode,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType:    constant.ChannelTypeCodex,
				ChannelBaseUrl: "https://chatgpt.com",
			},
		}
		got, err := adaptor.GetRequestURL(info)
		if tt.wantErr {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, tt.wantURL, got)
	}
}

func TestCodexDoResponseBillsSearchActionsOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &Adaptor{}

	streamBody := strings.Join([]string{
		`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"codex web search"}}}`,
		`data: {"type":"response.output_item.done","output_index":1,"item":{"id":"ws_2","type":"web_search_call","status":"completed","action":{"type":"open_page","url":"https://openai.com"}}}`,
		`data: {"type":"response.output_item.done","output_index":2,"item":{"id":"ws_3","type":"web_search_call","status":"completed","action":{"type":"find_in_page","pattern":"pricing"}}}`,
		`data: {"type":"response.completed","response":{"id":"resp_codex_1","status":"completed","usage":{"input_tokens":120,"output_tokens":30,"total_tokens":150}}}`,
		"",
	}, "\n\n")

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: "gpt-5-codex",
		IsStream:        true,
		DisablePing:     true,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeCodex,
			UpstreamModelName: "gpt-5-codex",
		},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
				dto.BuildInToolWebSearch: {ToolName: dto.BuildInToolWebSearch},
			},
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(streamBody)),
	}

	usage, apiErr := adaptor.DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	count, toolName, _ := info.OpenAIWebSearchUsage()
	assert.Equal(t, 1, count)
	assert.Equal(t, dto.BuildInToolWebSearch, toolName)
}
