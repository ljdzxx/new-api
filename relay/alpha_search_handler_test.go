package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestBuildAlphaSearchRequestBodyPreservesUnknownFieldsAndLargeInts(t *testing.T) {
	raw := []byte(`{
		"id":"req_1",
		"model":"gpt-5.1",
		"trace_id":9007199254740993,
		"commands":{"search_query":[{"q":"weather","recency":1}]},
		"future_field":{"nested":true}
	}`)

	// Unmapped model keeps exact slice.
	unchanged, err := buildAlphaSearchRequestBody(raw, "gpt-5.1", "gpt-5.1")
	require.NoError(t, err)
	assert.Equal(t, raw, unchanged)

	// Mapped model rewrites only "model" and preserves large integer precision.
	mapped, err := buildAlphaSearchRequestBody(raw, "gpt-5.1", "gpt-5.1-codex")
	require.NoError(t, err)
	assert.Equal(t, "gpt-5.1-codex", gjson.GetBytes(mapped, "model").String())
	assert.Equal(t, "req_1", gjson.GetBytes(mapped, "id").String())
	assert.Equal(t, "9007199254740993", gjson.GetBytes(mapped, "trace_id").Raw)
	assert.Equal(t, "weather", gjson.GetBytes(mapped, "commands.search_query.0.q").String())
	assert.True(t, gjson.GetBytes(mapped, "future_field.nested").Bool())

	_, err = buildAlphaSearchRequestBody(nil, "gpt-5.1", "gpt-5.1")
	require.Error(t, err)
	_, err = buildAlphaSearchRequestBody([]byte(`["not-an-object"]`), "gpt-5.1", "gpt-5.1")
	require.Error(t, err)
}

func TestAlphaSearchHelperRejectsUnsupportedChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", nil)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeAnthropic)

	req := &dto.AlphaSearchRequest{
		Model:   "claude-sonnet-4-5",
		RawBody: json.RawMessage(`{"model":"claude-sonnet-4-5"}`),
	}
	info := relaycommon.GenRelayInfoAlphaSearch(c, req)
	info.StartTime = time.Now()

	apiErr := AlphaSearchHelper(c, info)
	require.NotNil(t, apiErr)
	assert.Contains(t, apiErr.Error(), "channel does not support /v1/alpha/search")
	assert.False(t, types.IsSkipRetryError(apiErr))
	count, _, _ := info.OpenAIWebSearchUsage()
	assert.Zero(t, count)
}

func TestAlphaSearchHelperForwardsCodexSearchRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	var gotPath, gotAuth, gotAccountID, gotBodyModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotAccountID = r.Header.Get("chatgpt-account-id")
		body, _ := io.ReadAll(r.Body)
		gotBodyModel = gjson.GetBytes(body, "model").String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Go 1.25","url":"https://go.dev"}]}`))
	}))
	defer upstream.Close()

	// Verify Codex request URL & OAuth header setup via DoRequest directly without DB consume logs.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", nil)
	common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeCodex)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, upstream.URL)
	common.SetContextKey(c, constant.ContextKeyChannelKey, `{"access_token":"tok_test","account_id":"acc_123"}`)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-5-codex")

	req := &dto.AlphaSearchRequest{
		Model:   "gpt-5-codex",
		RawBody: json.RawMessage(`{"model":"gpt-5-codex","commands":{"search_query":[{"q":"go 1.25"}]}}`),
	}
	info := relaycommon.GenRelayInfoAlphaSearch(c, req)
	info.RelayMode = relayconstant.RelayModeAlphaSearch
	info.InitChannelMeta(c)

	bodyBytes, err := buildAlphaSearchRequestBody(req.RawBody, info.OriginModelName, "gpt-5.2-codex")
	require.NoError(t, err)
	body, size, closer, err := relaycommon.NewOutboundJSONBody(bodyBytes)
	require.NoError(t, err)
	defer closer.Close()
	info.UpstreamRequestBodySize = size

	adaptor := GetAdaptor(info.ApiType)
	require.NotNil(t, adaptor)
	adaptor.Init(info)
	resp, err := adaptor.DoRequest(c, info, body)
	require.NoError(t, err)
	httpResp := resp.(*http.Response)
	defer httpResp.Body.Close()
	respBytes, err := io.ReadAll(httpResp.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, httpResp.StatusCode)
	assert.Equal(t, "/backend-api/codex/alpha/search", gotPath)
	assert.Equal(t, "Bearer tok_test", gotAuth)
	assert.Equal(t, "acc_123", gotAccountID)
	assert.Equal(t, "gpt-5.2-codex", gotBodyModel)
	assert.Contains(t, string(respBytes), "Go 1.25")
}
