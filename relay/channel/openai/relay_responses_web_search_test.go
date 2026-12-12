package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIResponsesWebSearchBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		searchCall     = `{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"go"}}`
		searchNoAction = `{"id":"ws_2","type":"web_search_call","status":"completed"}`
		openPageCall   = `{"id":"ws_3","type":"web_search_call","status":"completed","action":{"type":"open_page","url":"https://go.dev"}}`
		findInPageCall = `{"id":"ws_4","type":"web_search_call","status":"completed","action":{"type":"find_in_page","pattern":"go"}}`
		failedCall     = `{"id":"ws_5","type":"web_search_call","status":"failed","action":{"type":"search","query":"go"}}`
		messageItem    = `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Go 1.25"}]}`
	)

	tests := []struct {
		name           string
		declaredTool   string
		items          []string
		toolUsageField string
		wantCount      int
		wantTool       string
		wantBillable   bool
	}{
		{
			name:         "codex web_search tool declaration only without calls bills zero",
			declaredTool: dto.BuildInToolWebSearch,
			items:        []string{messageItem},
			wantCount:    0,
			wantTool:     "",
			wantBillable: true, // message delta sets billable stream output in stream mode
		},
		{
			name:         "codex web_search counts completed search actions and skips open_page/find_in_page/failed",
			declaredTool: dto.BuildInToolWebSearch,
			items:        []string{searchCall, searchNoAction, openPageCall, findInPageCall, failedCall},
			wantCount:    2,
			wantTool:     dto.BuildInToolWebSearch,
			wantBillable: true,
		},
		{
			name:         "dated web_search_2025_08_26 normalizes to web_search",
			declaredTool: "web_search_2025_08_26",
			items:        []string{searchCall, openPageCall},
			wantCount:    1,
			wantTool:     dto.BuildInToolWebSearch,
			wantBillable: true,
		},
		{
			name:         "passthrough request without pre-declared BuiltInTools falls back to web_search_preview",
			declaredTool: "",
			items:        []string{searchCall, openPageCall},
			wantCount:    1,
			wantTool:     dto.BuildInToolWebSearchPreview,
			wantBillable: true,
		},
		{
			name:           "tool_usage.web_search.num_requests overrides per-item count",
			declaredTool:   dto.BuildInToolWebSearch,
			items:          []string{searchCall},
			toolUsageField: `,"tool_usage":{"web_search":{"num_requests":4}}`,
			wantCount:      4,
			wantTool:       dto.BuildInToolWebSearch,
			wantBillable:   true,
		},
		{
			name:           "tool_usage.web_search.num_requests=0 silences per-item count",
			declaredTool:   dto.BuildInToolWebSearch,
			items:          []string{searchCall, searchNoAction},
			toolUsageField: `,"tool_usage":{"web_search":{"num_requests":0}}`,
			wantCount:      0,
			wantTool:       "",
			wantBillable:   true,
		},
		{
			name:         "open_page only without text output does not mark billable search",
			declaredTool: dto.BuildInToolWebSearch,
			items:        []string{openPageCall, findInPageCall, failedCall},
			wantCount:    0,
			wantTool:     "",
			wantBillable: false,
		},
	}

	for _, tt := range tests {
		for _, isStream := range []bool{false, true} {
			mode := "json"
			if isStream {
				mode = "stream"
			}
			t.Run(tt.name+"/"+mode, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

				info := &relaycommon.RelayInfo{
					RelayMode:       relayconstant.RelayModeResponses,
					RelayFormat:     types.RelayFormatOpenAIResponses,
					OriginModelName: "gpt-5-codex",
					IsStream:        isStream,
					DisablePing:     true,
					ChannelMeta: &relaycommon.ChannelMeta{
						ChannelType:       constant.ChannelTypeOpenAI,
						UpstreamModelName: "gpt-5-codex",
					},
				}
				if tt.declaredTool != "" {
					info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{
						BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
							tt.declaredTool: {ToolName: tt.declaredTool, SearchContextSize: "medium"},
						},
					}
				}

				outputJSON := "[" + strings.Join(tt.items, ",") + "]"
				// Include echoed tools array in terminal response to verify non-stream never counts declarations.
				terminalResp := `{"id":"resp_1","object":"response","model":"gpt-5-codex","status":"completed","tools":[{"type":"web_search"}],"output":` + outputJSON + `,"usage":{"input_tokens":50,"output_tokens":10,"total_tokens":60}` + tt.toolUsageField + `}`

				var resp *http.Response
				if !isStream {
					resp = &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(terminalResp)),
					}
					_, apiErr := OaiResponsesHandler(c, info, resp)
					require.Nil(t, apiErr)
				} else {
					var frames []string
					for i, item := range tt.items {
						if item == messageItem {
							frames = append(frames, `data: {"type":"response.output_text.delta","delta":"Go 1.25"}`)
						}
						frames = append(frames, `data: {"type":"response.output_item.done","output_index":`+strings.TrimSpace(string(rune('0'+i)))+`,"item":`+item+`}`)
					}
					frames = append(frames, `data: {"type":"response.completed","response":`+terminalResp+`}`)
					streamPayload := strings.Join(frames, "\n\n") + "\n\n"
					resp = &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
						Body:       io.NopCloser(strings.NewReader(streamPayload)),
					}
					_, apiErr := OaiResponsesStreamHandler(c, info, resp)
					require.Nil(t, apiErr)
					assert.Equal(t, tt.wantBillable, common.GetContextKeyBool(c, constant.ContextKeyResponsesBillableStreamOutput))
				}

				gotCount, gotTool, _ := info.OpenAIWebSearchUsage()
				assert.Equal(t, tt.wantCount, gotCount)
				assert.Equal(t, tt.wantTool, gotTool)
			})
		}
	}
}
