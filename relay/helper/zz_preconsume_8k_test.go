package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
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

	// 1. Scoped with max_rate=0.2 -> (1000 + 8192*5.0) * 1.5 * 0.2 = 41960 * 0.3 = 12588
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
	}
	p1, err := ModelPriceHelper(c1, info1, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	assert.Equal(t, 12588, p1.QuotaToPreConsume)

	// 2. Unscoped (X-ZZ-Scope-Mode=none) -> P75 (1.0) * markup (1.1) = 1.1 -> 41960 * 1.5 * 1.1 = 69234
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c2.Request.Header.Set("X-ZZ-Scope-Mode", "none")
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
}
