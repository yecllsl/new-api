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
	} else {
		if usage == nil {
			logUpstreamCostFallback(relayInfo, "stream request without usage")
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
	}

	fee := cost.Mul(dMarkup)
	quota, clamp := common.QuotaFromDecimalChecked(fee.Mul(dQuotaPerUnit))
	return &UpstreamCostBillingResult{Quota: quota, Clamp: clamp, CostUSD: cost, Markup: markup}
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
