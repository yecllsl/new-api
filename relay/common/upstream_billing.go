package common

import "net/http"

const (
	litellmModelIDHeader       = "X-Litellm-Model-Id"
	litellmCostHeader          = "X-Litellm-Response-Cost"
	litellmInputCostHeader     = "X-Litellm-Response-Cost-Input"
	litellmOutputCostHeader    = "X-Litellm-Response-Cost-Output"
	litellmCacheReadCostHeader = "X-Litellm-Response-Cost-Cache-Read"
)

// UpstreamBillingInfo carries per-request litellm billing headers captured at
// DoApiRequest time. CostRaw stays a raw string: it is parsed as decimal at
// settle time (never via float64), per the upstream-cost billing design
// (docs/design/billing-reconciliation-sidecar.md §4.3).
type UpstreamBillingInfo struct {
	ModelID string
	CostRaw string
	HasCost bool
	// Sub-cost split reported by litellm, also kept as raw strings. Only
	// non-stream responses carry real values: a streaming response sends these
	// headers before usage is known, so they arrive as zero and the settle
	// branch falls back to the deployment price table.
	InputCostRaw     string
	OutputCostRaw    string
	CacheReadCostRaw string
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
	billing.InputCostRaw = header.Get(litellmInputCostHeader)
	billing.OutputCostRaw = header.Get(litellmOutputCostHeader)
	billing.CacheReadCostRaw = header.Get(litellmCacheReadCostHeader)
	return billing
}
