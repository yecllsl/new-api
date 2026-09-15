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

func mustDecimal(t *testing.T, raw string) decimal.Decimal {
	t.Helper()
	value, err := decimal.NewFromString(raw)
	require.NoError(t, err)
	return value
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

// TestSettleUpstreamCost_NonStreamUnitPriceFromSubCosts pins the display-only
// unit price recovery for non-stream rows: litellm splits the cost into
// prompt-without-cache / cache-read / completion, and each component is divided
// by the token count it covers.
func TestSettleUpstreamCost_NonStreamUnitPriceFromSubCosts(t *testing.T) {
	usage := &dto.Usage{PromptTokens: 1000, CompletionTokens: 500}
	usage.PromptTokensDetails.CachedTokens = 200
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID:          "deployment-cost-split",
		CostRaw:          "0.230015",
		HasCost:          true,
		InputCostRaw:     "0.08",     // 800 non-cached tokens × 0.0001
		OutputCostRaw:    "0.15",     // 500 tokens × 0.0003
		CacheReadCostRaw: "0.000015", // 200 cached tokens × 0.000000075
	})

	res := SettleUpstreamCost(ri, usage)
	require.NotNil(t, res)
	require.NotNil(t, res.UnitPrice)
	assert.True(t, res.UnitPrice.In.Equal(mustDecimal(t, "0.0001")))
	assert.True(t, res.UnitPrice.Out.Equal(mustDecimal(t, "0.0003")))
	assert.True(t, res.UnitPrice.CacheRead.Equal(mustDecimal(t, "0.000000075")))
}

// TestSettleUpstreamCost_NonStreamUnitPriceFallsBackToPriceTable covers
// responses whose litellm build does not emit the sub-cost headers: the price
// still comes from the deployment table, so the log UI can render it.
func TestSettleUpstreamCost_NonStreamUnitPriceFallsBackToPriceTable(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID: "deployment1", CostRaw: "0.0241828", HasCost: true,
	})

	res := SettleUpstreamCost(ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 10})
	require.NotNil(t, res)
	require.NotNil(t, res.UnitPrice)
	assert.True(t, res.UnitPrice.In.Equal(mustDecimal(t, "0.0001")))
	assert.True(t, res.UnitPrice.Out.Equal(mustDecimal(t, "0.0003")))
	assert.True(t, res.UnitPrice.CacheRead.Equal(mustDecimal(t, "0.000000075")))
}

// TestSettleUpstreamCost_UnitPriceUnavailable keeps the settle unchanged while
// reporting no unit price: a deployment absent from the table with no sub-cost
// headers must not invent one (the log UI then keeps its ratio display).
func TestSettleUpstreamCost_UnitPriceUnavailable(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID: "deployment-absent", CostRaw: "0.01", HasCost: true,
	})

	res := SettleUpstreamCost(ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 10})
	require.NotNil(t, res)
	assert.Nil(t, res.UnitPrice)
	assert.True(t, res.CostUSD.Equal(mustDecimal(t, "0.01")))
}

// TestSettleUpstreamCost_StreamUnitPriceFromPriceTable covers the streaming
// path, where the sub-cost headers are sent before usage is known and the
// deployment table is the only price source.
func TestSettleUpstreamCost_StreamUnitPriceFromPriceTable(t *testing.T) {
	mustRegisterPriceTable(t)
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	ri.IsStream = true
	usage := &dto.Usage{PromptTokens: 1240, CompletionTokens: 35}
	usage.PromptTokensDetails.CachedTokens = 1104

	res := SettleUpstreamCost(ri, usage)
	require.NotNil(t, res)
	require.NotNil(t, res.UnitPrice)
	assert.True(t, res.UnitPrice.In.Equal(mustDecimal(t, "0.0001")))
	assert.True(t, res.UnitPrice.Out.Equal(mustDecimal(t, "0.0003")))
	assert.True(t, res.UnitPrice.CacheRead.Equal(mustDecimal(t, "0.000000075")))
}

func TestSettleUpstreamCost_UnitPriceSkipsZeroTokenComponents(t *testing.T) {
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{
		ModelID:          "deployment-partial-split",
		CostRaw:          "0.01",
		HasCost:          true,
		InputCostRaw:     "0.01",
		OutputCostRaw:    "0.02",
		CacheReadCostRaw: "0.000015",
	})
	// No completion and no cached tokens: dividing by those counts is undefined,
	// so only the input component carries a price.
	res := SettleUpstreamCost(ri, &dto.Usage{PromptTokens: 100})
	require.NotNil(t, res)
	require.NotNil(t, res.UnitPrice)
	assert.True(t, res.UnitPrice.In.Equal(mustDecimal(t, "0.0001")))
	assert.True(t, res.UnitPrice.Out.IsZero())
	assert.True(t, res.UnitPrice.CacheRead.IsZero())
}

// TestAppendUpstreamCostLogInfo_UnitPriceFields pins the log contract the web
// UI reads: per-token prices (markup applied by the renderer) plus the markup
// itself.
func TestAppendUpstreamCostLogInfo_UnitPriceFields(t *testing.T) {
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	other := map[string]interface{}{}
	summary := textQuotaSummary{UpstreamBilling: &UpstreamCostBillingResult{
		CostUSD: mustDecimal(t, "0.0241828"),
		Markup:  1.1,
		UnitPrice: &UpstreamUnitPrice{
			In:        mustDecimal(t, "0.0001"),
			Out:       mustDecimal(t, "0.0003"),
			CacheRead: mustDecimal(t, "0.000000075"),
		},
	}}

	extraContent := AppendUpstreamCostLogInfo(other, ri, summary, nil)
	assert.Equal(t, "litellm_upstream_cost", other["billing_price_source"])
	assert.Equal(t, "0.02418280", other["upstream_cost_usd"])
	assert.Equal(t, 1.1, other["upstream_markup"])
	assert.Equal(t, "deployment1", other["upstream_model_id"])
	assert.Equal(t, "0.0001", other["upstream_input_price_usd"])
	assert.Equal(t, "0.0003", other["upstream_output_price_usd"])
	assert.Equal(t, "0.000000075", other["upstream_cache_read_price_usd"])
	assert.NotEmpty(t, extraContent)
}

// TestAppendUpstreamCostLogInfo_WithoutUnitPrice keeps the ratio-fallback shape:
// a settle without a unit price writes the cost fields but no price fields.
func TestAppendUpstreamCostLogInfo_WithoutUnitPrice(t *testing.T) {
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	other := map[string]interface{}{}
	summary := textQuotaSummary{UpstreamBilling: &UpstreamCostBillingResult{
		CostUSD: mustDecimal(t, "0.0241828"),
		Markup:  1.1,
	}}

	AppendUpstreamCostLogInfo(other, ri, summary, nil)
	assert.NotContains(t, other, "upstream_input_price_usd")
	assert.NotContains(t, other, "upstream_output_price_usd")
	assert.NotContains(t, other, "upstream_cache_read_price_usd")
}

// TestAppendUpstreamCostLogInfo_RatioFallback pins the marker the recon job and
// the log UI use to tell a ratio-billed row apart from an upstream-cost row.
func TestAppendUpstreamCostLogInfo_RatioFallback(t *testing.T) {
	ri := newUpstreamRelayInfo(1.1, &relaycommon.UpstreamBillingInfo{ModelID: "deployment1"})
	other := map[string]interface{}{}

	AppendUpstreamCostLogInfo(other, ri, textQuotaSummary{}, nil)
	assert.Equal(t, "ratio_fallback", other["billing_price_source"])
	assert.NotContains(t, other, "upstream_cost_usd")
}
