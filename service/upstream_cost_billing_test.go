package service

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
)

func newUpstreamRelayInfo(markup float64, billing *relaycommon.UpstreamBillingInfo) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  markup,
			},
		},
		UpstreamBilling: billing,
	}
}

func mustRegisterPriceTable(t *testing.T) {
	t.Helper()
	require.NoError(t, setting.UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment1":{"in":0.0001,"out":0.0003,"cache_read":0.000000075}}`))
}

func TestSettleUpstreamCost_NonStreamAuthority(t *testing.T) {
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID: "deployment1", CostRaw: "0.0241828", HasCost: true,
	})
	res := SettleUpstreamCost(ri, nil)
	require.NotNil(t, res)
	cost, err := decimal.NewFromString("0.0241828")
	require.NoError(t, err)
	expect := cost.Mul(decimal.NewFromFloat(1.1)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	quota, _ := common.QuotaFromDecimalChecked(expect)
	assert.Equal(t, quota, res.Quota)
	assert.True(t, res.CostUSD.Equal(cost))
	assert.Nil(t, res.Clamp)
}

func TestSettleUpstreamCost_InvalidCostFallsBack(t *testing.T) {
	for _, raw := range []string{"NaN", "-1", "abc"} {
		ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
			ModelID: "deployment1", CostRaw: raw, HasCost: true,
		})
		assert.Nil(t, SettleUpstreamCost(ri, nil), raw)
	}
}

func TestSettleUpstreamCost_StreamPriceTable(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	ri.IsStream = true
	usage := &dto.Usage{PromptTokens: 1240, CompletionTokens: 35}
	usage.PromptTokensDetails.CachedTokens = 1104
	res := SettleUpstreamCost(ri, usage)
	require.NotNil(t, res)
	// cost = (1240-1104)×0.0001 + 1104×0.000000075 + 35×0.0003 = 0.0241828
	expectCost, err := decimal.NewFromString("0.0241828")
	require.NoError(t, err)
	assert.True(t, res.CostUSD.Equal(expectCost))
}

func TestSettleUpstreamCost_StreamUnknownDeployment(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "missing"})
	ri.IsStream = true
	usage := &dto.Usage{PromptTokens: 100, CompletionTokens: 10}
	assert.Nil(t, SettleUpstreamCost(ri, usage))
}

// TestSettleUpstreamCost_NonStreamWithoutCostHeader pins design §4.5 / R13:
// the cost header is authoritative for non-stream responses, so a missing
// header must fall back to ratio billing instead of being priced from the
// deployment table (which for a usage-less response would bill zero).
func TestSettleUpstreamCost_NonStreamWithoutCostHeader(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	usage := &dto.Usage{PromptTokens: 100, CompletionTokens: 10}
	assert.Nil(t, SettleUpstreamCost(ri, usage))
}

// TestSettleUpstreamCost_NegativeUsageFallsBack pins the billing-safety
// invariant: negative token counts from the upstream payload must not turn
// into a negative charge (a credit).
func TestSettleUpstreamCost_NegativeUsageFallsBack(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	ri.IsStream = true
	assert.Nil(t, SettleUpstreamCost(ri, &dto.Usage{PromptTokens: 10, CompletionTokens: -1000}))
}

func TestSettleUpstreamCost_SaturationClamps(t *testing.T) {
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID: "deployment1", CostRaw: "1e12", HasCost: true,
	})
	res := SettleUpstreamCost(ri, nil)
	require.NotNil(t, res)
	assert.NotNil(t, res.Clamp)
	assert.Greater(t, res.Quota, 0)
}

func TestSettleUpstreamCost_MarkupNormalization(t *testing.T) {
	base := newUpstreamRelayInfo(1.0, &relaycommon.UpstreamBillingInfo{
		ModelID: "deployment1", CostRaw: "0.0241828", HasCost: true,
	})
	want := SettleUpstreamCost(base, nil)
	require.NotNil(t, want)
	for _, m := range []float64{0, -1} {
		ri := newUpstreamRelayInfo(m, &relaycommon.UpstreamBillingInfo{
			ModelID: "deployment1", CostRaw: "0.0241828", HasCost: true,
		})
		got := SettleUpstreamCost(ri, nil)
		require.NotNil(t, got)
		assert.Equal(t, want.Quota, got.Quota, m)
		assert.Equal(t, 1.0, got.Markup)
	}
}

func TestSettleUpstreamCost_StreamNonStreamConsistency(t *testing.T) {
	mustRegisterPriceTable(t)
	nonStream := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID: "deployment1", CostRaw: "0.0241828", HasCost: true,
	})
	usage := &dto.Usage{PromptTokens: 1240, CompletionTokens: 35}
	usage.PromptTokensDetails.CachedTokens = 1104
	stream := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	stream.IsStream = true
	a := SettleUpstreamCost(nonStream, nil)
	b := SettleUpstreamCost(stream, usage)
	require.NotNil(t, a)
	require.NotNil(t, b)
	assert.Equal(t, a.Quota, b.Quota)
}

func TestSettleUpstreamCost_DisabledChannel(t *testing.T) {
	ri := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{},
		UpstreamBilling: &relaycommon.UpstreamBillingInfo{ModelID: "deployment1", CostRaw: "1", HasCost: true},
	}
	assert.Nil(t, SettleUpstreamCost(ri, nil))
}
