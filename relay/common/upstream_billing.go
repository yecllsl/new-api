package common

import "net/http"

const (
	litellmModelIDHeader = "X-Litellm-Model-Id"
	litellmCostHeader    = "X-Litellm-Response-Cost"
)

// UpstreamBillingInfo carries per-request litellm billing headers captured at
// DoApiRequest time. CostRaw stays a raw string: it is parsed as decimal at
// settle time (never via float64), per the upstream-cost billing design
// (docs/design/billing-reconciliation-sidecar.md §4.3).
type UpstreamBillingInfo struct {
	ModelID string
	CostRaw string
	HasCost bool
}

// ParseLitellmBillingHeaders extracts billing headers from an upstream
// (litellm) response. Returns nil when no model-id header is present (i.e.
// the upstream is not litellm, or headers were stripped).
func ParseLitellmBillingHeaders(header http.Header) *UpstreamBillingInfo {
	if header == nil {
		return nil
	}
	modelID := header.Get(litellmModelIDHeader)
	if modelID == "" {
		return nil
	}
	billing := &UpstreamBillingInfo{ModelID: modelID}
	if cost := header.Get(litellmCostHeader); cost != "" {
		billing.CostRaw = cost
		billing.HasCost = true
	}
	return billing
}
