package channel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	common2 "github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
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

func TestDoApiRequest_ZZScopePassthroughAndForcedCallID(t *testing.T) {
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
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5"}`))
	ctx.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
	ctx.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","modality":"llm","family":"gpt","max_rate":0.5}`)
	// Client tries to spoof call id
	ctx.Request.Header.Set("x-litellm-call-id", "client-spoofed-call-id")
	ctx.Set(common2.RequestIdKey, "newapi-req-12345")

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		HeadersOverride: map[string]any{
			// Channel tries to override call-id, scope-mode, and wildcard passthrough
			"*":                    "",
			"x-litellm-call-id":    "channel-override-evil",
			"X-ZZ-Scope-Mode":      "none",
			"X-ZZ-Selection-Scope": `{"max_rate":999}`,
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL + "/v1/chat/completions"}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{"model":"gpt-5"}`)))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	assert.Equal(t, "scoped", gotHeaders.Get("X-ZZ-Scope-Mode"))
	assert.Equal(t, `{"mode":"routed","modality":"llm","family":"gpt","max_rate":0.5}`, gotHeaders.Get("X-ZZ-Selection-Scope"))
	assert.Equal(t, "newapi-req-12345", gotHeaders.Get("x-litellm-call-id"))
}

func TestDoApiRequest_StripsForgedChannelScopeHeadersWhenAbsentInbound(t *testing.T) {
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

func TestDoApiRequest_GeneratesAuthoritativeCallIDWhenRequestIdEmpty(t *testing.T) {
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
		ChannelMeta: &relaycommon.ChannelMeta{},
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

func TestApplyZZInternalHeaders_StripsXRoutingStrategyFromPassthroughAndOverrides(t *testing.T) {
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
	ctx.Request.Header.Set("X-Routing-Strategy", "client-spoofed-strategy")
	ctx.Set(common2.RequestIdKey, "req-strip-routing-strategy")

	info := relaycommon.GenRelayInfoOpenAI(ctx, nil)
	info.ChannelMeta = &relaycommon.ChannelMeta{
		HeadersOverride: map[string]any{
			"*":                  "",
			"x-routing-strategy": "override-spoofed-strategy",
		},
	}

	adaptor := &stubHeaderAdaptor{targetURL: upstream.URL}
	resp, err := DoApiRequest(adaptor, ctx, info, io.NopCloser(strings.NewReader(`{}`)))
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	assert.Empty(t, gotHeaders.Get("X-Routing-Strategy"))
	assert.Equal(t, "req-strip-routing-strategy", gotHeaders.Get("x-litellm-call-id"))
}
