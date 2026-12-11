package service

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// UpstreamCostBillingResult holds the 1R-Full settlement outcome for a text
// request on an upstream-cost-billing channel.
type UpstreamCostBillingResult struct {
	Quota               int
	Clamp               *common.QuotaClamp
	CostUSD             decimal.Decimal
	Markup              float64
	ContractVersion     string
	PriceSource         string
	BillingStatus       string // settled | pending_evidence | disconnect_partial | anomaly_blocked
	FinalModelID        string
	AttemptID           string
	HasCost             bool
	AlreadySettled      bool
	NonWhitelistExclude bool
}

// Is1RFullTextBillingWhitelist returns true strictly for Phase 1 text_quota.go
// text protocols (OpenAI Chat/Completions, Responses, Claude Messages, Gemini text,
// including 5m/1h/12h cache_write & cache_read). Image/Audio/Video/WSS/Embedding/
// Rerank/Tools are explicitly excluded from Phase 1 exact billing.
func Is1RFullTextBillingWhitelist(relayInfo *relaycommon.RelayInfo) bool {
	if relayInfo == nil {
		return false
	}
	if relayInfo.IsGeminiBatchEmbedding {
		return false
	}
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeEmbeddings,
		relayconstant.RelayModeImagesGenerations,
		relayconstant.RelayModeImagesEdits,
		relayconstant.RelayModeAudioSpeech,
		relayconstant.RelayModeAudioTranscription,
		relayconstant.RelayModeAudioTranslation,
		relayconstant.RelayModeVideoFetchByID,
		relayconstant.RelayModeVideoSubmit,
		relayconstant.RelayModeRerank,
		relayconstant.RelayModeRealtime,
		relayconstant.RelayModeAlphaSearch,
		relayconstant.RelayModeToolsSearch,
		relayconstant.RelayModeToolsFetch,
		relayconstant.RelayModeModerations:
		return false
	}
	switch relayInfo.RelayFormat {
	case types.RelayFormatOpenAIImage,
		types.RelayFormatOpenAIAudio,
		types.RelayFormatOpenAIRealtime,
		types.RelayFormatEmbedding,
		types.RelayFormatRerank,
		types.RelayFormatOpenAIAlphaSearch:
		return false
	}
	lowerPath := strings.ToLower(relayInfo.RequestURLPath)
	if strings.Contains(lowerPath, "embedcontent") {
		return false
	}
	switch relayInfo.RelayFormat {
	case types.RelayFormatOpenAI,
		types.RelayFormatOpenAIResponses,
		types.RelayFormatOpenAIResponsesCompaction,
		types.RelayFormatClaude,
		types.RelayFormatGemini:
		return true
	}
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeChatCompletions,
		relayconstant.RelayModeCompletions,
		relayconstant.RelayModeResponses,
		relayconstant.RelayModeResponsesCompact,
		relayconstant.RelayModeGemini:
		return true
	}
	return false
}

func isClientDisconnectedForBilling(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) bool {
	if ctx != nil && ctx.Request != nil && ctx.Request.Context().Err() != nil {
		return true
	}
	if relayInfo != nil && relayInfo.StreamStatus != nil &&
		relayInfo.StreamStatus.EndReason == relaycommon.StreamEndReasonClientGone {
		return true
	}
	return false
}

func heldPreConsumedQuota(relayInfo *relaycommon.RelayInfo) int {
	if relayInfo == nil {
		return 0
	}
	if relayInfo.Billing != nil {
		if q := relayInfo.Billing.GetPreConsumedQuota(); q > 0 {
			return q
		}
	}
	if relayInfo.FinalPreConsumedQuota > 0 {
		return relayInfo.FinalPreConsumedQuota
	}
	return 0
}

func blockedOrPendingQuota(relayInfo *relaycommon.RelayInfo, fallbackFloorQuota int, allowZero bool) int {
	if held := heldPreConsumedQuota(relayInfo); held > 0 {
		return held
	}
	if fallbackFloorQuota > 0 {
		return fallbackFloorQuota
	}
	if allowZero {
		return 0
	}
	return 1
}

func buildAnomalyBlockedResult(
	relayInfo *relaycommon.RelayInfo,
	fallbackFloorQuota int,
	markup float64,
	contractVersion string,
	priceSource string,
	finalModelID string,
	attemptID string,
) *UpstreamCostBillingResult {
	if contractVersion == "" {
		contractVersion = BillingEvidenceSchemaVersion
	}
	if priceSource == "" {
		priceSource = "unknown"
	}
	return &UpstreamCostBillingResult{
		Quota:           blockedOrPendingQuota(relayInfo, fallbackFloorQuota, false),
		Markup:          markup,
		ContractVersion: contractVersion,
		PriceSource:     priceSource,
		BillingStatus:   "anomaly_blocked",
		FinalModelID:    finalModelID,
		AttemptID:       attemptID,
	}
}

// Settle1RFullUpstreamCost settles a text-whitelist request via the Redis
// 13-field final evidence bus (zz:billing:ev:{newapi_request_id}), enforcing
// bounded wait, no silent model-ratio fallback, disconnect grace floor,
// anomaly blocking, and idempotency.
func Settle1RFullUpstreamCost(
	ctx *gin.Context,
	relayInfo *relaycommon.RelayInfo,
	billingUsage *dto.Usage,
	fallbackFloorQuota int,
) *UpstreamCostBillingResult {
	if relayInfo == nil || relayInfo.ChannelMeta == nil || !relayInfo.ChannelSetting.UpstreamCostBilling {
		return nil
	}
	markup := relayInfo.ChannelSetting.UpstreamCostMarkup
	if markup <= 0 {
		markup = GetDefaultRetailMarkup()
	}

	reqID := strings.TrimSpace(relayInfo.RequestId)
	if reqID == "" && ctx != nil {
		reqID = strings.TrimSpace(ctx.GetString(common.RequestIdKey))
	}

	disconnected := isClientDisconnectedForBilling(ctx, relayInfo)
	timeout := GetBillingWaitTimeout()
	if disconnected {
		grace := GetDisconnectGraceTimeout()
		if grace < timeout {
			timeout = grace
		}
	}

	rdb := GetBillingEvidenceRedisClient()
	ev, validationErr, timedOut := WaitForBillingEvidence(rdb, reqID, timeout)

	// Case D1: schema / validation error -> anomaly_blocked (never free-pass)
	if validationErr != nil {
		logger.LogError(ctx, fmt.Sprintf("1R-Full billing anomaly_blocked (schema): request_id=%s err=%v", reqID, validationErr))
		return buildAnomalyBlockedResult(relayInfo, fallbackFloorQuota, markup, "", "unknown", "", "")
	}

	// Case A / Case D2: finalized evidence arrived
	if ev != nil && ev.CostFinalized && !timedOut {
		if ev.PriceSource == "unknown" {
			logger.LogError(ctx, fmt.Sprintf("1R-Full billing anomaly_blocked (unknown price_source): request_id=%s final_model_id=%s attempt_id=%s", reqID, ev.FinalModelID, ev.AttemptID))
			return buildAnomalyBlockedResult(relayInfo, fallbackFloorQuota, markup, ev.SchemaVersion, ev.PriceSource, ev.FinalModelID, ev.AttemptID)
		}

		hasUsage := ev.UsageHasPositiveTokens() || (billingUsage != nil && (billingUsage.PromptTokens+billingUsage.CompletionTokens) > 0)
		if ev.CostDecimal.IsZero() && !relayInfo.PriceData.FreeModel && (ev.Status == "succeeded" || hasUsage) {
			logger.LogError(ctx, fmt.Sprintf("1R-Full billing anomaly_blocked (anomalous zero cost): request_id=%s final_model_id=%s attempt_id=%s", reqID, ev.FinalModelID, ev.AttemptID))
			return buildAnomalyBlockedResult(relayInfo, fallbackFloorQuota, markup, ev.SchemaVersion, ev.PriceSource, ev.FinalModelID, ev.AttemptID)
		}

		// Idempotency claim across (reqID, event_id, attempt_id)
		alreadySettled, _ := ClaimBillingSettlementIdempotency(rdb, reqID, ev.EventID, ev.AttemptID)
		if alreadySettled {
			logger.LogInfo(ctx, fmt.Sprintf("1R-Full billing duplicate settlement skipped: request_id=%s event_id=%s attempt_id=%s", reqID, ev.EventID, ev.AttemptID))
		}

		fee := ev.CostDecimal.Mul(decimal.NewFromFloat(markup))
		quota, clamp := common.QuotaFromDecimalChecked(fee.Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
		if ev.CostDecimal.IsPositive() && quota == 0 {
			quota = 1
		}
		return &UpstreamCostBillingResult{
			Quota:           quota,
			Clamp:           clamp,
			CostUSD:         ev.CostDecimal,
			Markup:          markup,
			ContractVersion: ev.SchemaVersion,
			PriceSource:     ev.PriceSource,
			BillingStatus:   "settled",
			FinalModelID:    ev.FinalModelID,
			AttemptID:       ev.AttemptID,
			HasCost:         true,
			AlreadySettled:  alreadySettled,
		}
	}

	// Case C: client disconnected after <= 1s grace without finalized evidence -> disconnect_partial floor
	if disconnected {
		floorQuota := fallbackFloorQuota
		if floorQuota <= 0 {
			if held := heldPreConsumedQuota(relayInfo); held > 0 {
				floorQuota = held
			} else if billingUsage != nil && (billingUsage.PromptTokens+billingUsage.CompletionTokens) > 0 {
				floorQuota = 1
			}
		}
		logger.LogError(ctx, fmt.Sprintf("1R-Full billing disconnect_partial: request_id=%s floor_quota=%d", reqID, floorQuota))
		res := &UpstreamCostBillingResult{
			Quota:           floorQuota,
			Markup:          markup,
			ContractVersion: BillingEvidenceSchemaVersion,
			PriceSource:     "unknown",
			BillingStatus:   "disconnect_partial",
		}
		if ev != nil {
			res.FinalModelID = ev.FinalModelID
			res.AttemptID = ev.AttemptID
		}
		return res
	}

	// Case B: timeout or cost_finalized=false -> pending_evidence (NEVER fall back to model ratio!)
	heldQuota := heldPreConsumedQuota(relayInfo)
	logger.LogError(ctx, fmt.Sprintf("1R-Full billing pending_evidence: request_id=%s held_quota=%d", reqID, heldQuota))
	if err := EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           relayInfo.UserId,
		TokenID:          relayInfo.TokenId,
		TokenKey:         relayInfo.TokenKey,
		ChannelID:        relayInfo.ChannelId,
		ModelName:        relayInfo.GetBillingModelName(),
		PreConsumedQuota: heldQuota,
		Markup:           markup,
		IsPlayground:     relayInfo.IsPlayground,
		BillingSource:    relayInfo.BillingSource,
		SubscriptionID:   relayInfo.SubscriptionId,
	}); err != nil {
		logger.LogError(ctx, fmt.Sprintf("1R-Full enqueue pending_evidence failed: request_id=%s err=%v", reqID, err))
	}
	res := &UpstreamCostBillingResult{
		Quota:           heldQuota,
		Markup:          markup,
		ContractVersion: BillingEvidenceSchemaVersion,
		PriceSource:     "unknown",
		BillingStatus:   "pending_evidence",
	}
	if ev != nil {
		res.FinalModelID = ev.FinalModelID
		res.AttemptID = ev.AttemptID
	}
	return res
}

// AppendUpstreamCostLogInfo stamps the consume log's `other` map with the
// 1R-Full audit fields (billing_contract_version, billing_price_source,
// billing_status, final_model_id, attempt_id — NEVER api_base).
func AppendUpstreamCostLogInfo(
	other *model.LogOther,
	relayInfo *relaycommon.RelayInfo,
	summary textQuotaSummary,
	extraContent []*common.Message,
) []*common.Message {
	if other == nil || relayInfo == nil || relayInfo.ChannelMeta == nil || !relayInfo.ChannelSetting.UpstreamCostBilling {
		return extraContent
	}
	if summary.NonWhitelistExcluded {
		other.SetPublic("billing_contract_version", BillingEvidenceSchemaVersion)
		other.SetPublic("billing_price_source", "unknown")
		other.SetPublic("billing_status", "non_whitelist")
		other.SetPublic("final_model_id", "")
		other.SetPublic("attempt_id", "")
		return extraContent
	}
	if summary.UpstreamBilling == nil {
		return extraContent
	}
	ub := summary.UpstreamBilling
	other.SetPublic("billing_contract_version", ub.ContractVersion)
	other.SetPublic("billing_price_source", ub.PriceSource)
	other.SetPublic("billing_status", ub.BillingStatus)
	other.SetPublic("final_model_id", ub.FinalModelID)
	other.SetPublic("attempt_id", ub.AttemptID)
	if ub.HasCost {
		other.SetPublic("upstream_cost_usd", ub.CostUSD.StringFixed(8))
		other.SetPublic("upstream_markup", ub.Markup)
		extraContent = append(extraContent, common.NewMessage("1R-Full billing cost=${{cost}} x markup {{markup}}", map[string]any{
			"cost":   ub.CostUSD.StringFixed(6),
			"markup": fmt.Sprintf("%.2f", ub.Markup),
		}))
	}
	return extraContent
}

// TieredSettleAllowed gates tiered (billingexpr) settlement in
// PostTextConsumeQuota so 1R-Full upstream-cost settlements are never overwritten.
func TieredSettleAllowed(originUsage *dto.Usage, summary textQuotaSummary) bool {
	return originUsage != nil && summary.UpstreamBilling == nil
}
