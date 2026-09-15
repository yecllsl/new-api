package service

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
)

// UpstreamCostBillingResult is the settle outcome when the litellm
// upstream-cost billing branch applies to a text request (design §4.3).
type UpstreamCostBillingResult struct {
	Quota   int
	Clamp   *common.QuotaClamp
	CostUSD decimal.Decimal
	Markup  float64
	// UnitPrice is the upstream unit price (USD per token) behind this settle,
	// recorded for log display only. Nil when neither the litellm sub-cost
	// headers nor the deployment price table could provide it.
	UnitPrice *UpstreamUnitPrice
}

// UpstreamUnitPrice is one request's effective litellm unit price in USD per
// token. A zero component does not apply to the request.
type UpstreamUnitPrice struct {
	In        decimal.Decimal
	Out       decimal.Decimal
	CacheRead decimal.Decimal
}

// SettleUpstreamCost computes fee = litellm cost × markup for a channel with
// UpstreamCostBilling enabled. Non-stream requests use the authoritative
// x-litellm-response-cost header; stream requests use usage × deployment
// price table (x-litellm-model-id). Returns nil when the branch does not
// apply — disabled channel, missing/invalid cost header, unknown deployment —
// and the caller must fall back to ratio billing with
// billing_price_source=ratio_fallback (design §4.5).
// All arithmetic is decimal end-to-end; header strings convert directly via
// decimal.NewFromString, never via float64 (AGENTS.md billing invariants).
func SettleUpstreamCost(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) *UpstreamCostBillingResult {
	// ChannelMeta is an embedded pointer: accessing the promoted field through
	// a nil ChannelMeta panics, so guard before reading ChannelSetting.
	if relayInfo == nil || relayInfo.ChannelMeta == nil || !relayInfo.ChannelSetting.UpstreamCostBilling {
		return nil
	}
	billing := relayInfo.UpstreamBilling
	if billing == nil {
		logUpstreamCostFallback(relayInfo, "no litellm billing headers captured")
		return nil
	}
	markup := relayInfo.ChannelSetting.UpstreamCostMarkup
	if markup <= 0 {
		markup = 1.0
	}
	dMarkup := decimal.NewFromFloat(markup)                    // config value conversion, not arithmetic
	dQuotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit) // QuotaPerUnit is an env-tunable float64 global

	var cost decimal.Decimal
	var unitPrice *UpstreamUnitPrice
	if billing.HasCost {
		parsed, err := decimal.NewFromString(strings.TrimSpace(billing.CostRaw))
		if err != nil {
			logUpstreamCostFallback(relayInfo, fmt.Sprintf("invalid cost header %q", billing.CostRaw))
			return nil
		}
		if parsed.IsNegative() {
			logUpstreamCostFallback(relayInfo, fmt.Sprintf("negative cost header %q", billing.CostRaw))
			return nil
		}
		cost = parsed
		// Display-only: the sub-cost split reflects what litellm actually
		// charged per component; fall back to the price table when the headers
		// are absent so the log UI can still show an upstream price.
		unitPrice = upstreamUnitPriceFromCosts(billing, usage)
		if unitPrice == nil {
			unitPrice = upstreamUnitPriceFromTable(billing.ModelID)
		}
	} else {
		if !relayInfo.IsStream {
			// 非流式响应的权威成本是 x-litellm-response-cost 头；缺失时必须回退倍率
			// 计费并告警，不得用价目表公式替代（设计 §4.5 兜底表 / R13）。
			logUpstreamCostFallback(relayInfo, "non-stream response without cost header")
			return nil
		}
		if usage == nil {
			logUpstreamCostFallback(relayInfo, "missing usage")
			return nil
		}
		price, ok := setting.GetUpstreamDeploymentPrice(billing.ModelID)
		if !ok {
			logUpstreamCostFallback(relayInfo, fmt.Sprintf("deployment %q missing from price table", billing.ModelID))
			return nil
		}
		cached := int64(usage.PromptTokensDetails.CachedTokens)
		prompt := int64(usage.PromptTokens) - cached
		if prompt < 0 {
			prompt = 0
		}
		cost = decimal.NewFromInt(prompt).Mul(price.In).
			Add(decimal.NewFromInt(cached).Mul(price.CacheRead)).
			Add(decimal.NewFromInt(int64(usage.CompletionTokens)).Mul(price.Out))
		// The stream settle is priced from the deployment table, so the row's
		// upstream unit price is that table entry.
		unitPrice = &UpstreamUnitPrice{In: price.In, Out: price.Out, CacheRead: price.CacheRead}
	}

	// Billing safety invariant (AGENTS.md): a charge must never be negative.
	// Cached/completion token counts come from the upstream payload and the
	// price table is operator-supplied, so the composed cost is validated here
	// before it can reach settlement (a negative quota would credit the user).
	if cost.IsNegative() {
		logUpstreamCostFallback(relayInfo, fmt.Sprintf("negative computed cost %s", cost.String()))
		return nil
	}

	fee := cost.Mul(dMarkup)
	quota, clamp := common.QuotaFromDecimalChecked(fee.Mul(dQuotaPerUnit))
	return &UpstreamCostBillingResult{Quota: quota, Clamp: clamp, CostUSD: cost, Markup: markup, UnitPrice: unitPrice}
}

// upstreamUnitPriceFromCosts recovers the litellm unit prices of a non-stream
// response from its sub-cost headers (component cost ÷ matching token count).
// litellm splits the cost as prompt-without-cache / cache-read / completion, so
// each component is divided by that token count; a component without a positive
// cost or without tokens stays zero. Returns nil when nothing could be
// recovered, letting the caller fall back to the deployment price table.
func upstreamUnitPriceFromCosts(billing *relaycommon.UpstreamBillingInfo, usage *dto.Usage) *UpstreamUnitPrice {
	if billing == nil || usage == nil {
		return nil
	}
	cached := int64(usage.PromptTokensDetails.CachedTokens)
	prompt := int64(usage.PromptTokens) - cached
	if prompt < 0 {
		prompt = 0
	}
	unit := &UpstreamUnitPrice{
		In:        upstreamPerTokenPrice(billing.InputCostRaw, prompt),
		Out:       upstreamPerTokenPrice(billing.OutputCostRaw, int64(usage.CompletionTokens)),
		CacheRead: upstreamPerTokenPrice(billing.CacheReadCostRaw, cached),
	}
	if unit.In.IsZero() && unit.Out.IsZero() && unit.CacheRead.IsZero() {
		return nil
	}
	return unit
}

// upstreamPerTokenPrice converts one absolute sub-cost header into a per-token
// price. Missing, malformed, non-positive or token-less components yield zero
// instead of an error: this value is display-only, never billing input.
func upstreamPerTokenPrice(raw string, tokens int64) decimal.Decimal {
	if raw == "" || tokens <= 0 {
		return decimal.Zero
	}
	cost, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil || !cost.IsPositive() {
		return decimal.Zero
	}
	return cost.Div(decimal.NewFromInt(tokens))
}

// upstreamUnitPriceFromTable reads the unit price of a litellm deployment from
// the operator-maintained price table (the same source stream settles use).
func upstreamUnitPriceFromTable(modelID string) *UpstreamUnitPrice {
	price, ok := setting.GetUpstreamDeploymentPrice(modelID)
	if !ok {
		return nil
	}
	return &UpstreamUnitPrice{In: price.In, Out: price.Out, CacheRead: price.CacheRead}
}

// logUpstreamCostFallback emits a request-correlated error so the fallback is
// auditable (R13): request_id joins new-api logs, upstream_model_id joins
// SpendLogs.
func logUpstreamCostFallback(relayInfo *relaycommon.RelayInfo, reason string) {
	modelID := ""
	if relayInfo.UpstreamBilling != nil {
		modelID = relayInfo.UpstreamBilling.ModelID
	}
	common.SysError(fmt.Sprintf(
		"upstream cost billing fallback: reason=%s, request_id=%s, upstream_model_id=%s",
		reason, relayInfo.RequestId, modelID))
}

// AppendUpstreamCostLogInfo stamps the consume log's `other` map with the
// upstream-cost billing audit fields (design §4.2 P5) and returns the
// extraContent fragment for the log content line. Fallback rows are marked
// billing_price_source=ratio_fallback so recon can pick them up.
func AppendUpstreamCostLogInfo(other map[string]interface{}, relayInfo *relaycommon.RelayInfo, summary textQuotaSummary, extraContent []string) []string {
	if relayInfo == nil || relayInfo.ChannelMeta == nil || !relayInfo.ChannelSetting.UpstreamCostBilling {
		return extraContent
	}
	if summary.UpstreamBilling != nil {
		other["billing_price_source"] = "litellm_upstream_cost"
		other["upstream_cost_usd"] = summary.UpstreamBilling.CostUSD.StringFixed(8)
		other["upstream_markup"] = summary.UpstreamBilling.Markup
		if relayInfo.UpstreamBilling != nil {
			other["upstream_model_id"] = relayInfo.UpstreamBilling.ModelID
		}
		// Per-token upstream prices (before markup) let the log UI render the
		// price this row was billed at; markup stays a separate field so the
		// renderer applies it exactly once.
		if unit := summary.UpstreamBilling.UnitPrice; unit != nil {
			if unit.In.IsPositive() {
				other["upstream_input_price_usd"] = unit.In.String()
			}
			if unit.Out.IsPositive() {
				other["upstream_output_price_usd"] = unit.Out.String()
			}
			if unit.CacheRead.IsPositive() {
				other["upstream_cache_read_price_usd"] = unit.CacheRead.String()
			}
		}
		extraContent = append(extraContent, fmt.Sprintf(
			"上游成本口径 cost=$%s × markup %.2f（含工具/音频等上游成本）",
			summary.UpstreamBilling.CostUSD.StringFixed(6),
			summary.UpstreamBilling.Markup,
		))
	} else {
		other["billing_price_source"] = "ratio_fallback"
	}
	return extraContent
}

// TieredSettleAllowed gates tiered (billingexpr) settlement in
// PostTextConsumeQuota. Upstream-cost rows skip tiered settlement: the litellm
// cost already includes the full upstream cost composition, so tiered
// expression semantics (per-token pricing) must not overwrite the settle
// quota (V3-T1).
func TieredSettleAllowed(originUsage *dto.Usage, summary textQuotaSummary) bool {
	return originUsage != nil && summary.UpstreamBilling == nil
}
