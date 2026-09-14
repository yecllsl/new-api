package service

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
	roottypes "github.com/QuantumNous/new-api/types"
)

func TestCalculateTextQuotaSummary_UpstreamCostApplied(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.NoError(t, setting.UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment1":{"in":0.0001,"out":0.0003,"cache_read":0.000000075}}`))
	ri := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
		},
		UpstreamBilling: &relaycommon.UpstreamBillingInfo{
			ModelID: "deployment1", CostRaw: "0.0241828", HasCost: true,
		},
		OriginModelName: "gpt-4o-mini",
		StartTime:       time.Now(),
	}
	summary := calculateTextQuotaSummary(ctx, ri, nil)
	require.NotNil(t, summary.UpstreamBilling)
	expectCost, err := decimal.NewFromString("0.0241828")
	require.NoError(t, err)
	want, _ := common.QuotaFromDecimalChecked(
		expectCost.Mul(decimal.NewFromFloat(1.1)).Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
	assert.Equal(t, want, summary.Quota)
}

func TestCalculateTextQuotaSummary_UpstreamCostFallbackKeepsRatio(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ri := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true},
		},
		OriginModelName: "gpt-4o-mini",
		PriceData: roottypes.PriceData{
			ModelRatio: 0.075, CompletionRatio: 4, CacheRatio: 0.5,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	usage := &dto.Usage{PromptTokens: 136, CompletionTokens: 35}
	summary := calculateTextQuotaSummary(ctx, ri, usage)
	assert.Nil(t, summary.UpstreamBilling)
	assert.Greater(t, summary.Quota, 0)
}

// TestCalculateTextQuotaSummary_UpstreamCostStreamUsageMissing pins the
// design rule that a stream request without usage falls back to ratio billing
// (§4.3) instead of billing a synthesized token estimate against the price
// table.
func TestCalculateTextQuotaSummary_UpstreamCostStreamUsageMissing(t *testing.T) {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	require.NoError(t, setting.UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment1":{"in":0.0001,"out":0.0003,"cache_read":0.000000075}}`))
	ri := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
		},
		UpstreamBilling: &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"},
		OriginModelName: "gpt-4o-mini",
		IsStream:        true,
		PriceData: roottypes.PriceData{
			ModelRatio: 0.075, CompletionRatio: 4, CacheRatio: 0.5,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	ri.SetEstimatePromptTokens(100)
	summary := calculateTextQuotaSummary(ctx, ri, nil)
	assert.Nil(t, summary.UpstreamBilling)
	assert.Greater(t, summary.Quota, 0)
}

// TestAppendUpstreamCostLogInfo locks the audit-field contract the recon
// sidecar reads back (design §4.2 P5 / V1.5): enabled channel rows carry the
// four fields, fallback rows are marked ratio_fallback.
func TestAppendUpstreamCostLogInfo(t *testing.T) {
	enabled := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
		},
		UpstreamBilling: &relaycommon.UpstreamBillingInfo{ModelID: "ss1-cost"},
	}
	cost, err := decimal.NewFromString("0.06640142499999999")
	require.NoError(t, err)

	tests := []struct {
		name          string
		relayInfo     *relaycommon.RelayInfo
		summary       textQuotaSummary
		wantSource    string
		wantExtraText bool
	}{
		{"上游成本行_四字段", enabled, textQuotaSummary{UpstreamBilling: &UpstreamCostBillingResult{CostUSD: cost, Markup: 1.1}}, "litellm_upstream_cost", true},
		{"兜底行_标记回退", enabled, textQuotaSummary{}, "ratio_fallback", false},
		{"未启用渠道_不标记", &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}, textQuotaSummary{}, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			other := map[string]interface{}{}
			extra := AppendUpstreamCostLogInfo(other, tc.relayInfo, tc.summary, nil)
			if tc.wantSource == "" {
				assert.NotContains(t, other, "billing_price_source")
				assert.Empty(t, extra)
				return
			}
			assert.Equal(t, tc.wantSource, other["billing_price_source"])
			if tc.wantExtraText {
				assert.Equal(t, "ss1-cost", other["upstream_model_id"])
				assert.Equal(t, "0.06640142", other["upstream_cost_usd"])
				assert.Equal(t, 1.1, other["upstream_markup"])
				require.Len(t, extra, 1)
				assert.Contains(t, extra[0], "上游成本口径")
			} else {
				assert.NotContains(t, other, "upstream_cost_usd")
				assert.Empty(t, extra)
			}
		})
	}
}

func TestTieredSettleAllowed(t *testing.T) {
	upstream := textQuotaSummary{UpstreamBilling: &UpstreamCostBillingResult{Quota: 13300}}
	normal := textQuotaSummary{}
	usage := &dto.Usage{PromptTokens: 136, CompletionTokens: 35}
	tests := []struct {
		name        string
		originUsage *dto.Usage
		summary     textQuotaSummary
		want        bool
	}{
		{"普通行_允许分层", usage, normal, true},
		{"上游成本行_跳过分层", usage, upstream, false},
		{"无usage_跳过分层", nil, normal, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, TieredSettleAllowed(tc.originUsage, tc.summary))
		})
	}
}
