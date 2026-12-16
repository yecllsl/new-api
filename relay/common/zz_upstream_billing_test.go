package common

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseLitellmBillingHeaders_StreamSuppressesCostTruth(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("X-Litellm-Model-Id", "dep-cost-1")
	hdr.Set("X-Litellm-Response-Cost", "0.12345")

	streamInfo := ParseLitellmBillingHeaders(hdr, true)
	require.NotNil(t, streamInfo)
	assert.Equal(t, "dep-cost-1", streamInfo.ModelID)
	assert.False(t, streamInfo.HasCost)
	assert.Empty(t, streamInfo.CostRaw)

	nonStreamInfo := ParseLitellmBillingHeaders(hdr, false)
	require.NotNil(t, nonStreamInfo)
	assert.Equal(t, "dep-cost-1", nonStreamInfo.ModelID)
	assert.True(t, nonStreamInfo.HasCost)
	assert.Equal(t, "0.12345", nonStreamInfo.CostRaw)
}
