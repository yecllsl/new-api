package helper

import (
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
)

const (
	// PreConsumeOutputCapTokens caps output token estimation for 1R-Full tiered
	// pre-consume (8k cap per DIV-03).
	PreConsumeOutputCapTokens = 8192
	defaultPreConsumeP75Rate  = 1.0
	defaultPreConsumeMarkup   = 1.1
)

type zzSelectionScopePreConsume struct {
	Mode    string   `json:"mode"`
	MaxRate *float64 `json:"max_rate"`
}

func parseZZSelectionScopePreConsume(raw string) (maxRate float64, hasMaxRate bool, isDirect bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, false, false
	}
	var parsed zzSelectionScopePreConsume
	if err := common.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return 0, false, false
	}
	if strings.EqualFold(strings.TrimSpace(parsed.Mode), "direct") {
		return 0, false, true
	}
	if parsed.MaxRate != nil && !math.IsNaN(*parsed.MaxRate) && !math.IsInf(*parsed.MaxRate, 0) && *parsed.MaxRate > 0 {
		return *parsed.MaxRate, true, false
	}
	return 0, false, false
}

func isUpstreamCostBillingChannel(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if info != nil && info.ChannelMeta != nil {
		return info.ChannelSetting.UpstreamCostBilling
	}
	if c != nil {
		if setting, ok := common.GetContextKeyType[dto.ChannelSettings](c, constant.ContextKeyChannelSetting); ok {
			return setting.UpstreamCostBilling
		}
	}
	return false
}

func parsePositiveFloatEnv(envKey string, fallback float64) float64 {
	if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) && parsed > 0 {
			return parsed
		}
	}
	return fallback
}

func getPreConsumeP75Baseline() float64 {
	return parsePositiveFloatEnv("ZZ_PRECONSUME_P75_RATE", defaultPreConsumeP75Rate)
}

func getPreConsumeRetailMarkup() float64 {
	for _, key := range []string{"ZZ_RETAIL_MARKUP", "ZZ_DEFAULT_RETAIL_MARKUP", "GATEWAY_SYNC_UPSTREAM_MARKUP"} {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			if parsed, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) && parsed > 0 {
				return parsed
			}
		}
	}
	return defaultPreConsumeMarkup
}

func computeTiered8kPreConsumeQuota(
	c *gin.Context,
	info *relaycommon.RelayInfo,
	preConsumedPromptTokens float64,
	meta *types.TokenCountMeta,
	modelRatio float64,
	completionRatio float64,
	groupRatio float64,
) (int, bool, error) {
	if !isUpstreamCostBillingChannel(c, info) || !relaycommon.Is1RFullTextBillingWhitelist(info) {
		return 0, false, nil
	}
	scopeMode, selectionScope := info.EffectiveZZScopeHeaders(c)
	if scopeMode == "" && !strings.EqualFold(strings.TrimSpace(os.Getenv("ZZ_PRECONSUME_8K_ENABLED")), "true") {
		return 0, false, nil
	}
	maxRate, hasMaxRate, isDirect := parseZZSelectionScopePreConsume(selectionScope)
	if isDirect {
		return 0, false, nil
	}
	outCap := PreConsumeOutputCapTokens
	if meta != nil && meta.MaxTokens > 0 && meta.MaxTokens < outCap {
		outCap = meta.MaxTokens
	}
	effectiveRate := getPreConsumeP75Baseline() * getPreConsumeRetailMarkup()
	if strings.EqualFold(scopeMode, "scoped") && hasMaxRate {
		effectiveRate = maxRate
	} else if groupRatio > 0 && groupRatio != 1.0 {
		effectiveRate = getPreConsumeP75Baseline() * getPreConsumeRetailMarkup() * groupRatio
	}
	totalTokens := preConsumedPromptTokens + float64(outCap)*completionRatio
	quota, err := common.QuotaFromFloatStrict(totalTokens * modelRatio * effectiveRate)
	if err != nil {
		return 0, true, err
	}
	return quota, true, nil
}

func maybeApplyZZTiered8kPreConsume(
	c *gin.Context,
	info *relaycommon.RelayInfo,
	preConsumedTokens float64,
	meta *types.TokenCountMeta,
	modelRatio float64,
	completionRatio float64,
	groupRatio float64,
) (int, error) {
	if tieredQuota, used8k, err := computeTiered8kPreConsumeQuota(c, info, preConsumedTokens, meta, modelRatio, completionRatio, groupRatio); used8k {
		return tieredQuota, err
	}
	return common.QuotaFromFloatStrict(preConsumedTokens * modelRatio * groupRatio)
}
