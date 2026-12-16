package channel

import (
	"net/http"
	"strings"

	common2 "github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func isInternalZZProxyChannel(info *common.RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(info.ChannelSetting.ManagedBy), "gateway-sync") ||
		info.ChannelSetting.UpstreamCostBilling
}

func deleteHeaderCaseInsensitive(header http.Header, name string) {
	if header == nil {
		return
	}
	header.Del(name)
	for k := range header {
		if strings.EqualFold(k, name) {
			delete(header, k)
		}
	}
}

func stripZZInternalHeaders(header http.Header) {
	if header == nil {
		return
	}
	deleteHeaderCaseInsensitive(header, "X-ZZ-Scope-Mode")
	deleteHeaderCaseInsensitive(header, "X-ZZ-Selection-Scope")
	deleteHeaderCaseInsensitive(header, "X-Litellm-Call-Id")
	deleteHeaderCaseInsensitive(header, "X-Routing-Strategy")
}

// ApplyZZInternalHeaders strips client/override-forged internal routing headers
// on every channel and, for internal ZZ proxy channels (ManagedBy == "gateway-sync"
// or UpstreamCostBilling == true), injects authoritative X-ZZ-Scope-Mode,
// X-ZZ-Selection-Scope, and server-generated X-Litellm-Call-Id AFTER header overrides.
func ApplyZZInternalHeaders(c *gin.Context, info *common.RelayInfo, header http.Header) {
	if header == nil {
		return
	}
	stripZZInternalHeaders(header)

	if !isInternalZZProxyChannel(info) {
		return
	}

	var scopeMode, selectionScope string
	if info != nil {
		scopeMode, selectionScope = info.EffectiveZZScopeHeaders(c)
	} else if c != nil && c.Request != nil {
		scopeMode = strings.TrimSpace(c.Request.Header.Get("X-ZZ-Scope-Mode"))
		selectionScope = strings.TrimSpace(c.Request.Header.Get("X-ZZ-Selection-Scope"))
	}
	if scopeMode != "" {
		header.Set("X-ZZ-Scope-Mode", scopeMode)
	}
	if selectionScope != "" {
		header.Set("X-ZZ-Selection-Scope", selectionScope)
	}

	var reqID string
	if c != nil {
		reqID = strings.TrimSpace(c.GetString(common2.RequestIdKey))
	}
	if reqID == "" && info != nil {
		reqID = strings.TrimSpace(info.RequestId)
	}
	if reqID == "" {
		reqID = common2.NewRequestId()
	}
	if c != nil && c.GetString(common2.RequestIdKey) == "" {
		c.Set(common2.RequestIdKey, reqID)
	}
	if info != nil && info.RequestId == "" {
		info.RequestId = reqID
	}
	header.Set("X-Litellm-Call-Id", reqID)
}
