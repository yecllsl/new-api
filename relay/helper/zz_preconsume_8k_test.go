package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelPriceHelper_Tiered8kPreConsume(t *testing.T) {
	gin.SetMode(gin.TestMode)

	savedRatios := ratio_setting.ModelRatio2JSONString()
	savedComp := ratio_setting.CompletionRatio2JSONString()
	t.Cleanup(func() {
		_ = ratio_setting.UpdateModelRatioByJSONString(savedRatios)
		_ = ratio_setting.UpdateCompletionRatioByJSONString(savedComp)
	})

	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"test-gpt-5":1.5}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"test-gpt-5":5.0}`))

	// 1. Scoped 1R-Full channel (via ChannelMeta) with max_rate=0.2 -> (1000 + 8192*5.0) * 1.5 * 0.2 = 41960 * 0.3 = 12588
	c1, _ := gin.CreateTestContext(httptest.NewRecorder())
	c1.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c1.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
	c1.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","max_rate":0.2}`)
	info1 := &relaycommon.RelayInfo{
		OriginModelName:  "test-gpt-5",
		UserGroup:        "default",
		UsingGroup:       "route-cost",
		RelayFormat:      types.RelayFormatOpenAI,
		RelayMode:        relayconstant.RelayModeChatCompletions,
		ZZScopeMode:      "scoped",
		ZZSelectionScope: `{"mode":"routed","max_rate":0.2}`,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true},
		},
	}
	p1, err := ModelPriceHelper(c1, info1, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 12588, p1.QuotaToPreConsume)

	// 2. Unscoped 1R-Full channel (before InitChannelMeta, reading ContextKeyChannelSetting from Distributor!)
	// -> P75 (1.0) * markup (1.1) = 1.1 -> 41960 * 1.5 * 1.1 = 69234
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c2.Request.Header.Set("X-ZZ-Scope-Mode", "none")
	common.SetContextKey(c2, constant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamCostBilling: true})
	info2 := &relaycommon.RelayInfo{
		OriginModelName: "test-gpt-5",
		UserGroup:       "default",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		ZZScopeMode:     "none",
	}
	p2, err := ModelPriceHelper(c2, info2, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 69234, p2.QuotaToPreConsume)

	// 3. P1-6: Non-1R / legacy channel (UpstreamCostBilling=false) MUST NOT hit 8k pre-consume or 1.1 markup,
	// even if ZZ_PRECONSUME_8K_ENABLED=true or scope headers are present.
	t.Setenv("ZZ_PRECONSUME_8K_ENABLED", "true")
	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	common.SetContextKey(c3, constant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamCostBilling: false})
	info3 := &relaycommon.RelayInfo{
		OriginModelName: "test-gpt-5",
		UserGroup:       "default",
		UsingGroup:      "baidu",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		ZZScopeMode:     "none",
	}
	p3, err := ModelPriceHelper(c3, info3, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	// Legacy prompt-only pre-consume: 1000 * 1.5 * 1.0 = 1500 (no 8192 output cap, no 1.1 markup)
	assert.Equal(t, 1500, p3.QuotaToPreConsume)

	// 4. P1-6: Gemini embedContent path is excluded from 8k pre-consume even on UpstreamCostBilling=true channel.
	c4, _ := gin.CreateTestContext(httptest.NewRecorder())
	c4.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-embedding-001:embedContent", nil)
	common.SetContextKey(c4, constant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamCostBilling: true})
	info4 := &relaycommon.RelayInfo{
		OriginModelName: "test-gpt-5",
		UserGroup:       "default",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatGemini,
		RelayMode:       relayconstant.RelayModeGemini,
		RequestURLPath:  "/v1beta/models/gemini-embedding-001:embedContent",
		ZZScopeMode:     "none",
	}
	p4, err := ModelPriceHelper(c4, info4, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 1500, p4.QuotaToPreConsume)

	// 5. P1-6: Non-1R channel via ChannelMeta (UpstreamCostBilling=false) MUST NOT enter 8k pre-consume,
	// even if scoped headers + max_rate + ZZ_PRECONSUME_8K_ENABLED=true are set or context had stale true.
	c5, _ := gin.CreateTestContext(httptest.NewRecorder())
	c5.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c5.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
	c5.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","max_rate":0.2}`)
	common.SetContextKey(c5, constant.ContextKeyChannelSetting, dto.ChannelSettings{UpstreamCostBilling: true})
	info5 := &relaycommon.RelayInfo{
		OriginModelName:  "test-gpt-5",
		UserGroup:        "default",
		UsingGroup:       "baidu",
		RelayFormat:      types.RelayFormatOpenAI,
		RelayMode:        relayconstant.RelayModeChatCompletions,
		ZZScopeMode:      "scoped",
		ZZSelectionScope: `{"mode":"routed","max_rate":0.2}`,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: false},
		},
	}
	p5, err := ModelPriceHelper(c5, info5, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 1500, p5.QuotaToPreConsume)

	// 6. P1-6: Before InitChannelMeta (ChannelMeta=nil) without ContextKeyChannelSetting on c -> must NOT enter 8k pre-consume.
	c6, _ := gin.CreateTestContext(httptest.NewRecorder())
	c6.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info6 := &relaycommon.RelayInfo{
		OriginModelName:  "test-gpt-5",
		UserGroup:        "default",
		UsingGroup:       "baidu",
		RelayFormat:      types.RelayFormatOpenAI,
		RelayMode:        relayconstant.RelayModeChatCompletions,
		ZZScopeMode:      "scoped",
		ZZSelectionScope: `{"mode":"routed","max_rate":0.2}`,
	}
	p6, err := ModelPriceHelper(c6, info6, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 1500, p6.QuotaToPreConsume)

	// 7. P1-6: Retail markup precedence:
	// ZZ_RETAIL_MARKUP -> ZZ_DEFAULT_RETAIL_MARKUP -> GATEWAY_SYNC_UPSTREAM_MARKUP -> 1.1.
	t.Setenv("GATEWAY_SYNC_UPSTREAM_MARKUP", "1.75")
	t.Setenv("ZZ_DEFAULT_RETAIL_MARKUP", "1.5")
	t.Setenv("ZZ_RETAIL_MARKUP", "1.25")
	assert.InDelta(t, 1.25, getPreConsumeRetailMarkup(), 1e-9)
	t.Setenv("ZZ_RETAIL_MARKUP", "0")
	assert.InDelta(t, 1.5, getPreConsumeRetailMarkup(), 1e-9)
	t.Setenv("ZZ_RETAIL_MARKUP", "")
	assert.InDelta(t, 1.5, getPreConsumeRetailMarkup(), 1e-9)
	t.Setenv("ZZ_DEFAULT_RETAIL_MARKUP", "-1")
	assert.InDelta(t, 1.75, getPreConsumeRetailMarkup(), 1e-9)
	t.Setenv("ZZ_DEFAULT_RETAIL_MARKUP", "")
	assert.InDelta(t, 1.75, getPreConsumeRetailMarkup(), 1e-9)
	t.Setenv("GATEWAY_SYNC_UPSTREAM_MARKUP", "not-a-number")
	assert.InDelta(t, 1.1, getPreConsumeRetailMarkup(), 1e-9)
	t.Setenv("GATEWAY_SYNC_UPSTREAM_MARKUP", "")
	assert.InDelta(t, 1.1, getPreConsumeRetailMarkup(), 1e-9)
}
