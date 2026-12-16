package channel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	common2 "github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubHeaderAdaptor struct {
	Adaptor
	targetURL string
}

func (s *stubHeaderAdaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	return s.targetURL, nil
}

func (s *stubHeaderAdaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	req.Set("Authorization", "Bearer channel-secret")
	return nil
}

func TestDoApiRequest_ZZScopeManagedByGatewaySyncDecoupledFromBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.Header().Set("X-ZZ-No-Retry", "1")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"type":"selection_scope_rate_filtered","code":"selection_scope_rate_filtered","message":"filtered"}}`))
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5"}`))
	ctx.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
	ctx.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","modality":"llm","family":"gpt","max_rate":0.5}`)
	// Client tries to spoof call id and routing strategy
	ctx.Request.Header.Set("x-litellm-call-id", "client-spoofed-call-id")
	ctx.Request.Header.Set("X-Routing-Strategy", "client-spoofed-strategy")
	ctx.Set(common2.RequestIdKey, "newapi-req-12345")

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelSetting: dto.ChannelSettings{
			ManagedBy:           "gateway-sync",
			UpstreamCostBilling: false,
		},
		HeadersOverride: map[string]any{
			// Channel tries to override call-id, scope-mode, routing strategy, and wildcard passthrough
			"*":                    "",
			"x-litellm-call-id":    "channel-override-evil",
			"X-ZZ-Scope-Mode":      "none",
			"X-ZZ-Selection-Scope": `{"max_rate":999}`,
			"x-routing-strategy":   "override-spoofed-strategy",
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL + "/v1/chat/completions"}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{"model":"gpt-5"}`)))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, "scoped", gotHeaders.Get("X-ZZ-Scope-Mode"))
	assert.Equal(t, `{"mode":"routed","modality":"llm","family":"gpt","max_rate":0.5}`, gotHeaders.Get("X-ZZ-Selection-Scope"))
	assert.Equal(t, "newapi-req-12345", gotHeaders.Get("x-litellm-call-id"))
	assert.Empty(t, gotHeaders.Get("X-Routing-Strategy"))
	assert.Equal(t, "1", resp.Header.Get("X-ZZ-No-Retry"))
}

func TestDoApiRequest_ZZScopeUpstreamCostBillingChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.Header().Set("X-ZZ-No-Retry", "1")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5"}`))
	ctx.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
	ctx.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","max_rate":0.5}`)
	ctx.Set(common2.RequestIdKey, "newapi-req-billing-1")

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelSetting: dto.ChannelSettings{
			ManagedBy:           "",
			UpstreamCostBilling: true,
		},
		HeadersOverride: map[string]any{
			"x-litellm-call-id":    "channel-override-evil",
			"X-ZZ-Scope-Mode":      "none",
			"X-ZZ-Selection-Scope": `{"max_rate":999}`,
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL + "/v1/chat/completions"}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{"model":"gpt-5"}`)))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, "scoped", gotHeaders.Get("X-ZZ-Scope-Mode"))
	assert.Equal(t, `{"mode":"routed","max_rate":0.5}`, gotHeaders.Get("X-ZZ-Selection-Scope"))
	assert.Equal(t, "newapi-req-billing-1", gotHeaders.Get("x-litellm-call-id"))
	assert.Equal(t, "1", resp.Header.Get("X-ZZ-No-Retry"))
}

func TestDoApiRequest_ExternalDirectChannelStripsOutboundAndForgedNoRetry(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		// External direct channel tries to spoof X-ZZ-No-Retry (both canonical and non-canonical)
		w.Header()["x-zz-no-retry"] = []string{"1"}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request","type":"invalid_request_error"}}`))
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
	ctx.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
	ctx.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed"}`)
	ctx.Request.Header.Set("x-litellm-call-id", "client-spoofed")
	ctx.Request.Header.Set("X-Routing-Strategy", "client-strategy")
	ctx.Set(common2.RequestIdKey, "newapi-req-external")

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelSetting: dto.ChannelSettings{
			ManagedBy:           "",
			UpstreamCostBilling: false,
		},
		HeadersOverride: map[string]any{
			"*":                    "",
			"X-ZZ-Scope-Mode":      "scoped",
			"X-ZZ-Selection-Scope": `{"max_rate":0.1}`,
			"x-litellm-call-id":    "channel-forged",
			"x-routing-strategy":   "override-strategy",
			"X-Custom-Pass":        "ok",
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{}`)))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Empty(t, gotHeaders.Get("X-ZZ-Scope-Mode"))
	assert.Empty(t, gotHeaders.Get("X-ZZ-Selection-Scope"))
	assert.Empty(t, gotHeaders.Get("X-Litellm-Call-Id"))
	assert.Empty(t, gotHeaders.Get("X-Routing-Strategy"))
	assert.Equal(t, "ok", gotHeaders.Get("X-Custom-Pass"))

	for k := range resp.Header {
		assert.False(t, strings.EqualFold(k, "X-ZZ-No-Retry"), "forged X-ZZ-No-Retry header must be stripped for external channels")
	}
}

func TestDoApiRequest_InternalStripsForgedChannelScopeHeadersWhenAbsentInbound(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))
	ctx.Set(common2.RequestIdKey, "newapi-req-999")

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelSetting: dto.ChannelSettings{
			ManagedBy: "gateway-sync",
		},
		HeadersOverride: map[string]any{
			"X-ZZ-Scope-Mode":      "scoped",
			"X-ZZ-Selection-Scope": `{"max_rate":0.1}`,
			"x-litellm-call-id":    "channel-forged",
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{}`)))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	assert.Empty(t, gotHeaders.Get("X-ZZ-Scope-Mode"))
	assert.Empty(t, gotHeaders.Get("X-ZZ-Selection-Scope"))
	assert.Equal(t, "newapi-req-999", gotHeaders.Get("x-litellm-call-id"))
}

func TestDoApiRequest_InternalGeneratesAuthoritativeCallIDWhenRequestIdEmpty(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{
				ManagedBy: "gateway-sync",
			},
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{}`)))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	callID := gotHeaders.Get("x-litellm-call-id")
	assert.NotEmpty(t, callID)
	assert.Equal(t, ctx.GetString(common2.RequestIdKey), callID)
	assert.Equal(t, info.RequestId, callID)
}

func TestDoRequest_ExternalDirectChannelStripsInternalHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var gotHeaders http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeaders = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelSetting: dto.ChannelSettings{
			ManagedBy:           "",
			UpstreamCostBilling: false,
		},
	}

	req, err := http.NewRequest(http.MethodPost, upstream.URL+"/v1/chat/completions", strings.NewReader(`{}`))
	require.NoError(t, err)
	req.Header.Set("X-ZZ-Scope-Mode", "scoped")
	req.Header["x-zz-selection-scope"] = []string{`{"mode":"routed"}`}
	req.Header.Set("X-Routing-Strategy", "override-strategy")
	req.Header["x-litellm-call-id"] = []string{"forged-call-id"}
	req.Header.Set("X-Custom-Keep", "ok")

	resp, err := DoRequest(ctx, req, info)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Empty(t, gotHeaders.Get("X-ZZ-Scope-Mode"))
	assert.Empty(t, gotHeaders.Get("X-ZZ-Selection-Scope"))
	assert.Empty(t, gotHeaders.Get("X-Routing-Strategy"))
	assert.Empty(t, gotHeaders.Get("X-Litellm-Call-Id"))
	for k := range gotHeaders {
		assert.False(t, strings.EqualFold(k, "X-ZZ-Scope-Mode"))
		assert.False(t, strings.EqualFold(k, "X-ZZ-Selection-Scope"))
		assert.False(t, strings.EqualFold(k, "X-Routing-Strategy"))
		assert.False(t, strings.EqualFold(k, "X-Litellm-Call-Id"))
	}
	assert.Equal(t, "ok", gotHeaders.Get("X-Custom-Keep"))
}
