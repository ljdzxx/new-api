package service

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/billing_policy"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWebSearchPricingTiersAndPolicySettlement(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		modelName      string
		toolName       string
		calls          int
		wantPrice      float64
		wantPolicyTool string
		wantToolQuota  int
	}{
		{
			name:           "codex gpt-5-codex with web_search bills standard $10/1K",
			modelName:      "gpt-5-codex",
			toolName:       dto.BuildInToolWebSearch,
			calls:          2,
			wantPrice:      10.0,
			wantPolicyTool: billing_policy.ToolWebSearchStandard,
			wantToolQuota:  10000, // 2 * $10 / 1000 * 500000
		},
		{
			name:           "codex-mini-latest without gpt-5 prefix bills standard $10/1K",
			modelName:      "codex-mini-latest",
			toolName:       dto.BuildInToolWebSearchPreview,
			calls:          1,
			wantPrice:      10.0,
			wantPolicyTool: billing_policy.ToolWebSearchStandard,
			wantToolQuota:  5000,
		},
		{
			name:           "gpt-4o with standard web_search bills standard $10/1K",
			modelName:      "gpt-4o",
			toolName:       dto.BuildInToolWebSearch,
			calls:          1,
			wantPrice:      10.0,
			wantPolicyTool: billing_policy.ToolWebSearchStandard,
			wantToolQuota:  5000,
		},
		{
			name:           "gpt-4o with web_search_preview bills premium $25/1K",
			modelName:      "gpt-4o",
			toolName:       dto.BuildInToolWebSearchPreview,
			calls:          1,
			wantPrice:      25.0,
			wantPolicyTool: billing_policy.ToolWebSearchPremium,
			wantToolQuota:  12500, // 1 * $25 / 1000 * 500000
		},
		{
			name:           "gpt-4.1-mini with web_search_preview bills premium $25/1K",
			modelName:      "gpt-4.1-mini",
			toolName:       dto.BuildInToolWebSearchPreview,
			calls:          2,
			wantPrice:      25.0,
			wantPolicyTool: billing_policy.ToolWebSearchPremium,
			wantToolQuota:  25000,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+"/legacy", func(t *testing.T) {
			assert.Equal(t, tt.wantPrice, operation_setting.GetWebSearchPriceForToolPerThousand(tt.toolName, tt.modelName, "medium"))

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{
				OriginModelName: tt.modelName,
				StartTime:       time.Now(),
				PriceData: types.PriceData{
					ModelRatio:                1,
					CompletionRatio:           1,
					GlobalModelRatio:          1,
					GlobalRatioConfigSnapshot: true,
					GroupRatioInfo:            types.GroupRatioInfo{GroupRatio: 1},
				},
				ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
					BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
						tt.toolName: {ToolName: tt.toolName, CallCount: tt.calls, SearchContextSize: "medium"},
					},
				},
			}
			summary := calculateTextQuotaSummary(c, info, &dto.Usage{PromptTokens: 100, TotalTokens: 100})
			assert.Equal(t, tt.calls, summary.WebSearchCallCount)
			assert.Equal(t, tt.wantPrice, summary.WebSearchPrice)
			assert.Equal(t, 100+tt.wantToolQuota, summary.Quota)
			assert.EqualValues(t, tt.calls, billingPolicyToolUsage(c, summary)[tt.wantPolicyTool])
		})

		t.Run(tt.name+"/active_billing_policy", func(t *testing.T) {
			policy := fullTextBillingPolicy()
			policy.Prices = billing_policy.Prices{Input: "0", Output: "0"}
			policy.Tools = map[string]billing_policy.ToolPrice{
				billing_policy.ToolWebSearchStandard: {Unit: "per_thousand_calls", Price: "10"},
				billing_policy.ToolWebSearchPremium:  {Unit: "per_thousand_calls", Price: "25"},
			}
			installActiveBillingPolicyForTest(t, tt.modelName, policy)

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			info := &relaycommon.RelayInfo{
				OriginModelName: tt.modelName,
				StartTime:       time.Now(),
				PriceData: types.PriceData{
					GlobalModelRatio:          1,
					GlobalRatioConfigSnapshot: true,
					GroupRatioInfo:            types.GroupRatioInfo{GroupRatio: 1},
				},
				ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
					BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
						tt.toolName: {ToolName: tt.toolName, CallCount: tt.calls, SearchContextSize: "medium"},
					},
				},
			}
			summary := calculateTextQuotaSummary(c, info, &dto.Usage{})
			require.Nil(t, summary.PolicyError)
			assert.Equal(t, tt.calls, summary.WebSearchCallCount)
			assert.Equal(t, tt.wantPrice, summary.WebSearchPrice)
			assert.Equal(t, tt.wantToolQuota, summary.Quota)
		})
	}
}

func TestAlphaSearchZeroTokenSettlementChargesSingleWebSearch(t *testing.T) {
	gin.SetMode(gin.TestMode)

	policy := fullTextBillingPolicy()
	policy.Prices = billing_policy.Prices{Input: "2", Output: "8"}
	policy.Tools = map[string]billing_policy.ToolPrice{
		billing_policy.ToolWebSearchStandard: {Unit: "per_thousand_calls", Price: "15"},
	}
	installActiveBillingPolicyForTest(t, "gpt-5-codex-alpha", policy)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/alpha/search", nil)

	info := relaycommon.GenRelayInfoAlphaSearch(c, &dto.AlphaSearchRequest{Model: "gpt-5-codex-alpha"})
	info.OriginModelName = "gpt-5-codex-alpha"
	info.RelayMode = relayconstant.RelayModeAlphaSearch
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeCodex, UpstreamModelName: "gpt-5-codex"}
	info.StartTime = time.Now()
	info.FinalPreConsumedQuota = 50000
	info.PriceData = types.PriceData{
		GlobalModelRatio:          1,
		GlobalRatioConfigSnapshot: true,
		GroupRatioInfo:            types.GroupRatioInfo{GroupRatio: 1},
	}

	// Simulate AlphaSearchHelper completion: zero token usage recorded + 1 web_search call.
	zeroUsage := &dto.Usage{}
	info.RecordUpstreamUsage(zeroUsage)
	info.SetBillableToolCount(dto.BuildInToolWebSearch, 1)

	settledUsage := usageForSettlement(info, zeroUsage)
	require.NotNil(t, settledUsage)

	summary := calculateTextQuotaSummary(c, info, settledUsage)
	assert.False(t, summary.MissingUpstreamUsage)
	assert.True(t, hasBillableTokenUsage(summary))
	assert.Equal(t, 1, summary.WebSearchCallCount)
	assert.Equal(t, 15.0, summary.WebSearchPrice)
	assert.Equal(t, 7500, summary.Quota) // $15 / 1000 * 500000 = 7500 quota ($0.015)
}
