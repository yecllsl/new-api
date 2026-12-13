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
	BillingStatus       string // settled | pending_evidence | disconnect_partial | anomaly_blocked | upstream_error_refunded | failover_exhausted_user_billed
	FinalModelID        string
	AttemptID           string
	HasCost             bool
	AlreadySettled      bool
	NonWhitelistExclude bool
	PendingMeta         *PendingBillingMeta
	FailoverBillingMode string
	AttemptCount        int
	OverPreConsumeDelta int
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

// isNormalStreamTermination reports whether StreamStatus recorded an explicit
// clean protocol completion so post-completion client context cancellation or
// stale attempt-1 failure evidence never misclassifies the request.
func isNormalStreamTermination(snapshot relaycommon.StreamOutcome) bool {
	if snapshot.Response == relaycommon.ResponseOutcomeFailed {
		return false
	}
	if snapshot.EndReason == relaycommon.StreamEndReasonDone {
		return true
	}
	return (snapshot.Response == relaycommon.ResponseOutcomeCompleted ||
		snapshot.Response == relaycommon.ResponseOutcomeIncomplete) &&
		snapshot.EndReason == relaycommon.StreamEndReasonEOF &&
		!snapshot.HasErrors
}

// isUpstreamStreamFailure reports whether a streaming request ended in an
// upstream protocol/transport failure rather than normal completion or
// downstream caller disconnect.
func isUpstreamStreamFailure(snapshot relaycommon.StreamOutcome) bool {
	if snapshot.Response == relaycommon.ResponseOutcomeFailed {
		return true
	}
	if snapshot.EndReason == relaycommon.StreamEndReasonClientGone ||
		snapshot.EndReason == relaycommon.StreamEndReasonPingFail ||
		snapshot.Response == relaycommon.ResponseOutcomeCancelled {
		return false
	}
	switch snapshot.EndReason {
	case relaycommon.StreamEndReasonTimeout,
		relaycommon.StreamEndReasonScannerErr,
		relaycommon.StreamEndReasonPanic:
		return true
	case relaycommon.StreamEndReasonEOF:
		return snapshot.ExpectsTerminal && snapshot.Response == relaycommon.ResponseOutcomeUnknown
	default:
		return false
	}
}

func isRelayUpstreamStreamFailure(relayInfo *relaycommon.RelayInfo) bool {
	if relayInfo == nil || relayInfo.StreamStatus == nil {
		return false
	}
	return isUpstreamStreamFailure(relayInfo.StreamStatus.OutcomeSnapshot())
}

func isClientDisconnectedForBilling(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) bool {
	if relayInfo != nil && relayInfo.StreamStatus != nil {
		snapshot := relayInfo.StreamStatus.OutcomeSnapshot()
		if isNormalStreamTermination(snapshot) {
			return false
		}
		if snapshot.EndReason == relaycommon.StreamEndReasonClientGone ||
			snapshot.EndReason == relaycommon.StreamEndReasonPingFail {
			return true
		}
	}
	if ctx != nil && ctx.Request != nil && ctx.Request.Context().Err() != nil {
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

	rdb := GetBillingEvidenceRedisClient()

	// Priority 1: StreamStatus upstream failure — check for cumulative user-pays
	// failover billing evidence first (0ms short-circuit when key already exists);
	// otherwise preserve 0006 100% refund.
	if isRelayUpstreamStreamFailure(relayInfo) {
		if ev, valErr := WaitForFailoverUserPaysEvidence(rdb, reqID, GetFailoverFailureWaitTimeout()); valErr == nil &&
			ev != nil &&
			ev.FailoverBillingMode == FailoverBillingModeUserPays &&
			ev.CostFinalized &&
			ev.CostDecimal.IsPositive() &&
			ev.PriceSource != "unknown" {
			alreadySettled, _ := ClaimBillingSettlementIdempotency(rdb, reqID, ev.EventID, ev.AttemptID)
			if alreadySettled {
				logger.LogInfo(ctx, fmt.Sprintf("1R-Full failover billing duplicate settlement skipped: request_id=%s event_id=%s attempt_id=%s", reqID, ev.EventID, ev.AttemptID))
			}
			fee := ev.CostDecimal.Mul(decimal.NewFromFloat(markup))
			quota, clamp := common.QuotaFromDecimalChecked(fee.Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
			if ev.CostDecimal.IsPositive() && quota == 0 {
				quota = 1
			}
			overDelta := 0
			if held := heldPreConsumedQuota(relayInfo); quota > held {
				overDelta = quota - held
			}
			logger.LogInfo(ctx, fmt.Sprintf("1R-Full billing failover_exhausted_user_billed: request_id=%s cost=%s quota=%d over_delta=%d", reqID, ev.CostAmount, quota, overDelta))
			return &UpstreamCostBillingResult{
				Quota:               quota,
				Clamp:               clamp,
				CostUSD:             ev.CostDecimal,
				Markup:              markup,
				ContractVersion:     ev.SchemaVersion,
				PriceSource:         ev.PriceSource,
				BillingStatus:       "failover_exhausted_user_billed",
				FinalModelID:        ev.FinalModelID,
				AttemptID:           ev.AttemptID,
				HasCost:             true,
				AlreadySettled:      alreadySettled,
				FailoverBillingMode: ev.FailoverBillingMode,
				AttemptCount:        ev.AttemptCount,
				OverPreConsumeDelta: overDelta,
			}
		}
		logger.LogInfo(ctx, fmt.Sprintf("1R-Full billing upstream_error_refunded (0ms short-circuit): request_id=%s stream=%s", reqID, relayInfo.StreamStatus.Summary()))
		return &UpstreamCostBillingResult{
			Quota:           0,
			Markup:          markup,
			ContractVersion: BillingEvidenceSchemaVersion,
			PriceSource:     "unknown",
			BillingStatus:   "upstream_error_refunded",
		}
	}

	streamNormal := relayInfo.StreamStatus != nil && isNormalStreamTermination(relayInfo.StreamStatus.OutcomeSnapshot())

	disconnected := isClientDisconnectedForBilling(ctx, relayInfo)
	timeout := GetBillingWaitTimeout()
	if disconnected {
		grace := GetDisconnectGraceTimeout()
		if grace < timeout {
			timeout = grace
		}
	}

	ev, validationErr, timedOut := WaitForBillingEvidence(rdb, reqID, timeout)

	// Case D1: schema / validation error -> anomaly_blocked (never free-pass)
	if validationErr != nil {
		logger.LogError(ctx, fmt.Sprintf("1R-Full billing anomaly_blocked (schema): request_id=%s err=%v", reqID, validationErr))
		return buildAnomalyBlockedResult(relayInfo, fallbackFloorQuota, markup, "", "unknown", "", "")
	}

	// P1-4: partial evidence is terminal non-final; settle at disconnect_partial
	// without spinning or blocking 2h in pending_evidence.
	if ev != nil && ev.Status == "partial" && !disconnected {
		heldQuota := heldPreConsumedQuota(relayInfo)
		partialQuota := clampFallbackFloorQuota(fallbackFloorQuota, heldQuota)
		logger.LogError(ctx, fmt.Sprintf("1R-Full billing partial evidence settled at disconnect_partial: request_id=%s partial_quota=%d", reqID, partialQuota))
		return &UpstreamCostBillingResult{
			Quota:           partialQuota,
			Markup:          markup,
			ContractVersion: BillingEvidenceSchemaVersion,
			PriceSource:     "local_fallback",
			BillingStatus:   "disconnect_partial",
			FinalModelID:    ev.FinalModelID,
			AttemptID:       ev.AttemptID,
		}
	}

	// Case A / Case D2: finalized evidence arrived.
	// Exempt genuine caller early-disconnect with zero cost from Case D2 anomaly_blocked
	// so it falls through to Case C (disconnect_partial) instead of confiscating held pre-consume.
	if ev != nil && ev.CostFinalized && !timedOut && !(disconnected && ev.CostDecimal.IsZero() && !relayInfo.PriceData.FreeModel) {
		if ev.Status != "succeeded" {
			logger.LogError(ctx, fmt.Sprintf("1R-Full billing anomaly_blocked (status=%s): request_id=%s final_model_id=%s attempt_id=%s", ev.Status, reqID, ev.FinalModelID, ev.AttemptID))
			return buildAnomalyBlockedResult(relayInfo, fallbackFloorQuota, markup, ev.SchemaVersion, ev.PriceSource, ev.FinalModelID, ev.AttemptID)
		}
		if ev.PriceSource == "unknown" {
			logger.LogError(ctx, fmt.Sprintf("1R-Full billing anomaly_blocked (unknown price_source): request_id=%s final_model_id=%s attempt_id=%s", reqID, ev.FinalModelID, ev.AttemptID))
			return buildAnomalyBlockedResult(relayInfo, fallbackFloorQuota, markup, ev.SchemaVersion, ev.PriceSource, ev.FinalModelID, ev.AttemptID)
		}

		hasUsage := ev.UsageHasPositiveTokens() || (billingUsage != nil && (billingUsage.PromptTokens+billingUsage.CompletionTokens) > 0)
		if ev.CostDecimal.IsZero() && !relayInfo.PriceData.FreeModel && (ev.Status == "succeeded" || hasUsage || streamNormal) {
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
		overDelta := 0
		if held := heldPreConsumedQuota(relayInfo); quota > held {
			overDelta = quota - held
		}
		return &UpstreamCostBillingResult{
			Quota:               quota,
			Clamp:               clamp,
			CostUSD:             ev.CostDecimal,
			Markup:              markup,
			ContractVersion:     ev.SchemaVersion,
			PriceSource:         ev.PriceSource,
			BillingStatus:       "settled",
			FinalModelID:        ev.FinalModelID,
			AttemptID:           ev.AttemptID,
			HasCost:             true,
			AlreadySettled:      alreadySettled,
			FailoverBillingMode: ev.FailoverBillingMode,
			AttemptCount:        ev.AttemptCount,
			OverPreConsumeDelta: overDelta,
		}
	}

	// Case C: client disconnected after <= 1s grace without finalized positive-cost evidence -> disconnect_partial floor
	if disconnected {
		floorQuota := fallbackFloorQuota
		if floorQuota <= 0 {
			if ev != nil && ev.CostFinalized && ev.CostDecimal.IsZero() {
				floorQuota = 0
			} else if billingUsage != nil && (billingUsage.PromptTokens+billingUsage.CompletionTokens) > 0 {
				if held := heldPreConsumedQuota(relayInfo); held > 0 {
					floorQuota = held
				} else {
					floorQuota = 1
				}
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
	// PendingMeta is returned so PostTextConsumeQuota enqueues it AFTER RecordConsumeLog writes the row.
	heldQuota := heldPreConsumedQuota(relayInfo)
	clampedFallback := clampFallbackFloorQuota(fallbackFloorQuota, heldQuota)
	logger.LogError(ctx, fmt.Sprintf("1R-Full billing pending_evidence: request_id=%s held_quota=%d fallback_floor_quota=%d", reqID, heldQuota, clampedFallback))
	var username string
	if ctx != nil {
		username = ctx.GetString("username")
	}
	res := &UpstreamCostBillingResult{
		Quota:           heldQuota,
		Markup:          markup,
		ContractVersion: BillingEvidenceSchemaVersion,
		PriceSource:     "unknown",
		BillingStatus:   "pending_evidence",
		PendingMeta: &PendingBillingMeta{
			RequestID:          reqID,
			UserID:             relayInfo.UserId,
			TokenID:            relayInfo.TokenId,
			Username:           username,
			Group:              relayInfo.UsingGroup,
			ChannelID:          relayInfo.ChannelId,
			ModelName:          relayInfo.GetBillingModelName(),
			PreConsumedQuota:   heldQuota,
			FallbackFloorQuota: clampedFallback,
			Markup:             markup,
			IsPlayground:       relayInfo.IsPlayground,
			BillingSource:      relayInfo.BillingSource,
			SubscriptionID:     relayInfo.SubscriptionId,
			CreatedAtUnix:      common.GetTimestamp(),
		},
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
	if ub.FailoverBillingMode != "" {
		other.SetPublic("failover_billing_mode", ub.FailoverBillingMode)
	}
	if ub.AttemptCount > 0 {
		other.SetPublic("attempt_count", ub.AttemptCount)
	}
	if ub.OverPreConsumeDelta > 0 {
		other.SetPublic("over_preconsume_delta", ub.OverPreConsumeDelta)
	}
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
