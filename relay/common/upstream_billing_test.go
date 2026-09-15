package common

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseLitellmBillingHeaders(t *testing.T) {
	h := http.Header{}
	h.Set("x-litellm-model-id", "deployment1")
	h.Set("x-litellm-response-cost", "0.0241828")
	b := ParseLitellmBillingHeaders(h)
	require.NotNil(t, b)
	assert.Equal(t, "deployment1", b.ModelID)
	assert.True(t, b.HasCost)
	assert.Equal(t, "0.0241828", b.CostRaw)

	// 流式：只有 model-id，无 cost 头
	h2 := http.Header{}
	h2.Set("x-litellm-model-id", "deployment2")
	b2 := ParseLitellmBillingHeaders(h2)
	require.NotNil(t, b2)
	assert.Equal(t, "deployment2", b2.ModelID)
	assert.False(t, b2.HasCost)
	assert.Empty(t, b2.CostRaw)

	// 非 litellm 上游：无 model-id 头
	assert.Nil(t, ParseLitellmBillingHeaders(http.Header{}))
	assert.Nil(t, ParseLitellmBillingHeaders(nil))
}

// TestParseLitellmBillingHeadersStreamSubCostsOnly pins the streaming shape
// measured on litellm v1.99.1: the aggregate x-litellm-response-cost header is
// absent, while its zero-valued sub-cost headers are present. Only the
// aggregate header may be treated as the authoritative cost (design §4.3).
func TestParseLitellmBillingHeadersStreamSubCostsOnly(t *testing.T) {
	h := http.Header{}
	h.Set("x-litellm-model-id", "ss1-cost")
	h.Set("x-litellm-response-cost-original", "0.0")
	h.Set("x-litellm-response-cost-input", "0.0")
	h.Set("x-litellm-response-cost-output", "0.0")
	h.Set("x-litellm-response-cost-cache-read", "0.0")

	b := ParseLitellmBillingHeaders(h)
	require.NotNil(t, b)
	assert.Equal(t, "ss1-cost", b.ModelID)
	assert.False(t, b.HasCost)
	assert.Empty(t, b.CostRaw)
}

// TestParseLitellmBillingHeadersSubCosts pins the per-component cost split a
// non-stream response carries; the settle branch turns it into the upstream
// unit price shown in the log UI.
func TestParseLitellmBillingHeadersSubCosts(t *testing.T) {
	h := http.Header{}
	h.Set("x-litellm-model-id", "deployment1")
	h.Set("x-litellm-response-cost", "0.230015")
	h.Set("x-litellm-response-cost-input", "0.08")
	h.Set("x-litellm-response-cost-output", "0.15")
	h.Set("x-litellm-response-cost-cache-read", "0.000015")

	b := ParseLitellmBillingHeaders(h)
	require.NotNil(t, b)
	assert.Equal(t, "0.08", b.InputCostRaw)
	assert.Equal(t, "0.15", b.OutputCostRaw)
	assert.Equal(t, "0.000015", b.CacheReadCostRaw)
}
