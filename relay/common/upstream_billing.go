package common

import "net/http"

const (
	litellmModelIDHeader = "X-Litellm-Model-Id"
	litellmCostHeader    = "X-Litellm-Response-Cost"
)

// UpstreamBillingInfo carries passive correlation/diagnostic headers captured
// from an upstream (LiteLLM) response. Streaming responses NEVER use response
// headers as billing truth (1R-Full uses Redis 13-field final evidence).
type UpstreamBillingInfo struct {
	ModelID string
	CostRaw string
	HasCost bool
}

// ParseLitellmBillingHeaders extracts correlation/diagnostic headers from a
// LiteLLM response. For streaming responses, CostRaw is intentionally suppressed
// so response headers can never act as streaming billing truth.
func ParseLitellmBillingHeaders(header http.Header, isStream bool) *UpstreamBillingInfo {
	if header == nil {
		return nil
	}
	modelID := header.Get(litellmModelIDHeader)
	cost := header.Get(litellmCostHeader)
	if modelID == "" && (isStream || cost == "") {
		return nil
	}
	info := &UpstreamBillingInfo{ModelID: modelID}
	if !isStream && cost != "" {
		info.CostRaw = cost
		info.HasCost = true
	}
	return info
}
