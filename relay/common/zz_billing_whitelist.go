package common

import (
	"strings"

	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/types"
)

// Is1RFullTextBillingWhitelist returns true strictly for Phase 1 text_quota.go
// text protocols (OpenAI Chat/Completions, Responses, Claude Messages, Gemini text,
// including 5m/1h/12h cache_write & cache_read). Image/Audio/Video/WSS/Embedding/
// Rerank/Tools are explicitly excluded from Phase 1 exact billing and tiered 8k pre-consume.
func Is1RFullTextBillingWhitelist(info *RelayInfo) bool {
	if info == nil || info.IsGeminiBatchEmbedding {
		return false
	}
	switch info.RelayMode {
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
	switch info.RelayFormat {
	case types.RelayFormatOpenAIImage,
		types.RelayFormatOpenAIAudio,
		types.RelayFormatOpenAIRealtime,
		types.RelayFormatEmbedding,
		types.RelayFormatRerank,
		types.RelayFormatOpenAIAlphaSearch:
		return false
	}
	lowerPath := strings.ToLower(info.RequestURLPath)
	if strings.Contains(lowerPath, "embedcontent") {
		return false
	}
	switch info.RelayFormat {
	case types.RelayFormatOpenAI,
		types.RelayFormatOpenAIResponses,
		types.RelayFormatOpenAIResponsesCompaction,
		types.RelayFormatClaude,
		types.RelayFormatGemini:
		return true
	}
	switch info.RelayMode {
	case relayconstant.RelayModeChatCompletions,
		relayconstant.RelayModeCompletions,
		relayconstant.RelayModeResponses,
		relayconstant.RelayModeResponsesCompact,
		relayconstant.RelayModeGemini:
		return true
	}
	return false
}
