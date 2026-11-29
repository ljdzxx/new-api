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
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponseModel(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	previous := settings.OpenAIForceRequestModelEnabled
	t.Cleanup(func() { settings.OpenAIForceRequestModelEnabled = previous })
	for _, tc := range []struct {
		name    string
		channel int
		enabled bool
		format  types.RelayFormat
		mode    int
		want    string
	}{
		{"chat", constant.ChannelTypeOpenAI, true, types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions, "alias"},
		{"disabled", constant.ChannelTypeOpenAI, false, types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions, "provider"},
		{"shared adapter", constant.ChannelTypeAzure, true, types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions, "provider"},
		{"responses", constant.ChannelTypeOpenAI, true, types.RelayFormatOpenAIResponses, relayconstant.RelayModeResponses, "alias"},
		{"compact", constant.ChannelTypeOpenAI, true, types.RelayFormatOpenAIResponsesCompaction, relayconstant.RelayModeResponsesCompact, "alias"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings.OpenAIForceRequestModelEnabled = tc.enabled
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			common.SetContextKey(c, constant.ContextKeyChannelType, tc.channel)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "alias")
			if tc.mode == relayconstant.RelayModeResponsesCompact {
				common.SetContextKey(c, constant.ContextKeyClientModel, "alias")
				common.SetContextKey(c, constant.ContextKeyOriginalModel, ratio_setting.WithCompactModelSuffix("alias"))
			}
			info := relaycommon.GenRelayInfoOpenAI(c, nil)
			info.RelayFormat, info.RelayMode = tc.format, tc.mode
			info.InitChannelMeta(c)
			c.Set("model_mapping", `{"alias":"mapped"}`)
			require.NoError(t, helper.ModelMappedHelper(c, info, &dto.GeneralOpenAIRequest{Model: "alias"}))
			body := `{"model":"provider","extension":{"model":"nested","number":18446744073709551615},"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
			_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			require.Equal(t, tc.want, gjson.Get(recorder.Body.String(), "model").String())
			require.Equal(t, gjson.Get(body, "extension").Raw, gjson.Get(recorder.Body.String(), "extension").Raw)
			require.Equal(t, "mapped", info.UpstreamModelName)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenRouter)
			info.InitChannelMeta(c)
			require.Empty(t, info.ForcedResponseModel())
		})
	}
}

func TestOpenAIResponseModelSSE(t *testing.T) {
	settings := model_setting.GetGlobalSettings()
	previous := settings.OpenAIForceRequestModelEnabled
	settings.OpenAIForceRequestModelEnabled = true
	t.Cleanup(func() { settings.OpenAIForceRequestModelEnabled = previous })
	for _, tc := range []struct {
		name   string
		format types.RelayFormat
		mode   int
		events []string
		paths  []string
	}{
		{"chat including synthetic usage", types.RelayFormatOpenAI, relayconstant.RelayModeChatCompletions, []string{
			`{"id":"chat","model":"provider","choices":[{"delta":{"role":"assistant"}}]}`,
			`{"id":"chat","choices":[{"delta":{},"finish_reason":"stop"}]}`,
			"[DONE]",
		}, []string{"model", "model", "model"}},
		{"responses", types.RelayFormatOpenAIResponses, relayconstant.RelayModeResponses, []string{
			`{"type":"response.created","response":{"model":"provider"}}`,
			`{"type":"response.output_text.delta","delta":"provider"}`,
			`{"type":"response.completed","response":{"model":"provider","usage":{"input_tokens":2,"output_tokens":1,"total_tokens":3}}}`,
		}, []string{"response.model", "", "response.model"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "alias")
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			info := relaycommon.GenRelayInfoOpenAI(c, nil)
			info.InitChannelMeta(c)
			info.RelayFormat, info.RelayMode = tc.format, tc.mode
			c.Set("model_mapping", `{"alias":"mapped"}`)
			require.NoError(t, helper.ModelMappedHelper(c, info, &dto.GeneralOpenAIRequest{Model: "alias"}))
			info.IsStream, info.ShouldIncludeUsage, info.DisablePing = true, true, true
			resp := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("data: " + strings.Join(tc.events, "\n\ndata: ") + "\n\n"))}
			_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
			require.Nil(t, apiErr)
			var data []string
			for _, line := range strings.Split(recorder.Body.String(), "\n") {
				if payload, ok := strings.CutPrefix(line, "data: "); ok && payload != "[DONE]" {
					data = append(data, payload)
				}
			}
			require.Len(t, data, len(tc.paths))
			for i, path := range tc.paths {
				if path == "" {
					require.JSONEq(t, tc.events[i], data[i])
				} else {
					require.Equal(t, "alias", gjson.Get(data[i], path).String())
				}
			}
			if tc.format == types.RelayFormatOpenAI {
				require.Contains(t, recorder.Body.String(), "data: [DONE]")
				require.True(t, gjson.Get(data[2], "usage").IsObject())
			}
		})
	}
}
