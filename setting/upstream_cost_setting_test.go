package setting

import (
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateLitellmDeploymentPrice(t *testing.T) {
	require.NoError(t, UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment1":{"in":0.0001,"out":0.0003,"cache_read":0.000000075}}`))

	price, ok := GetUpstreamDeploymentPrice("deployment1")
	require.True(t, ok)
	assert.True(t, price.In.Equal(decimal.NewFromFloat(0.0001)))
	assert.True(t, price.Out.Equal(decimal.NewFromFloat(0.0003)))
	cacheRead, err := decimal.NewFromString("0.000000075")
	require.NoError(t, err)
	assert.True(t, price.CacheRead.Equal(cacheRead))

	// cache_read 缺省 → 0
	require.NoError(t, UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment2":{"in":0.01,"out":0.03}}`))
	p2, ok := GetUpstreamDeploymentPrice("deployment2")
	require.True(t, ok)
	assert.True(t, p2.CacheRead.IsZero())

	_, ok = GetUpstreamDeploymentPrice("missing")
	assert.False(t, ok)

	// 非法 JSON：整体替换语义下保持旧表不变
	require.Error(t, UpdateLitellmDeploymentPriceByJSONString(`{bad`))
	_, ok = GetUpstreamDeploymentPrice("deployment2")
	assert.True(t, ok)

	// 负单价（会产生负费用=给用户返 credit）→ 整表拒绝，旧表保留
	require.Error(t, UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment3":{"in":-0.0001,"out":0.0003}}`))
	require.Error(t, UpdateLitellmDeploymentPriceByJSONString(
		`{"deployment3":{"in":0.0001,"out":0.0003,"cache_read":-1}}`))
	_, ok = GetUpstreamDeploymentPrice("deployment3")
	assert.False(t, ok)
	_, ok = GetUpstreamDeploymentPrice("deployment2")
	assert.True(t, ok)
}
