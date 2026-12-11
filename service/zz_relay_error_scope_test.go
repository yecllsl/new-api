package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecideRelayRetryAndShouldDisableChannel_SelectionScopeCodes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	prevAutoDisable := common.AutomaticDisableChannelEnabled
	prevDisableCodes := operation_setting.AutomaticDisableStatusCodesToString()
	prevRetryCodes := operation_setting.AutomaticRetryStatusCodesToString()
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = prevAutoDisable
		_ = operation_setting.AutomaticDisableStatusCodesFromString(prevDisableCodes)
		_ = operation_setting.AutomaticRetryStatusCodesFromString(prevRetryCodes)
	})

	common.AutomaticDisableChannelEnabled = true
	// Even if operator configured 422/503 in retry & auto-disable lists,
	// structured selection_scope codes MUST stop retrying and NEVER disable channels.
	_ = operation_setting.AutomaticDisableStatusCodesFromString("422,503")
	_ = operation_setting.AutomaticRetryStatusCodesFromString("422,503")

	scopeCodes := []string{
		"selection_scope_header_missing",
		"selection_scope_rate_filtered",
		"selection_scope_tier_unavailable",
		"selection_scope_unavailable",
		"quality_route_unavailable",
		"clipped_by_quality_gate",
	}

	for _, code := range scopeCodes {
		t.Run("openai_code_"+code, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			apiErr := types.WithOpenAIError(types.OpenAIError{
				Message: "scope rejected",
				Type:    "invalid_request_error",
				Code:    code,
			}, http.StatusUnprocessableEntity)

			decision := DecideRelayRetry(c, apiErr, 3)
			assert.Equal(t, "stop", decision.Action)
			assert.False(t, ShouldDisableChannel(apiErr))
		})

		t.Run("openai_type_with_numeric_422_"+code, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			// Matches LiteLLM activation_middleware.py JSON shape: {"type": code, "code": 422}
			apiErr := types.WithOpenAIError(types.OpenAIError{
				Message: "scope rejected",
				Type:    code,
				Code:    422,
			}, http.StatusUnprocessableEntity)

			decision := DecideRelayRetry(c, apiErr, 3)
			assert.Equal(t, "stop", decision.Action)
			assert.False(t, ShouldDisableChannel(apiErr))
		})

		t.Run("claude_type_"+code, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			apiErr := types.WithClaudeError(types.ClaudeError{
				Type:    code,
				Message: "scope rejected",
			}, http.StatusUnprocessableEntity)

			decision := DecideRelayRetry(c, apiErr, 3)
			assert.Equal(t, "stop", decision.Action)
			assert.False(t, ShouldDisableChannel(apiErr))
		})
	}
}

func TestDecideRelayRetryAndShouldDisableChannel_Generic422KeepsNativeBehavior(t *testing.T) {
	gin.SetMode(gin.TestMode)

	prevAutoDisable := common.AutomaticDisableChannelEnabled
	prevDisableCodes := operation_setting.AutomaticDisableStatusCodesToString()
	prevRetryCodes := operation_setting.AutomaticRetryStatusCodesToString()
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = prevAutoDisable
		_ = operation_setting.AutomaticDisableStatusCodesFromString(prevDisableCodes)
		_ = operation_setting.AutomaticRetryStatusCodesFromString(prevRetryCodes)
	})

	common.AutomaticDisableChannelEnabled = true
	_ = operation_setting.AutomaticDisableStatusCodesFromString("422")
	_ = operation_setting.AutomaticRetryStatusCodesFromString("422")

	// Generic 422 (even if message happens to mention a scope keyword in user prompt!)
	// must NOT match the structured exemption and must keep native retry/disable behavior.
	generic422 := types.WithOpenAIError(types.OpenAIError{
		Message: "unprocessable entity: selection_scope_rate_filtered in prompt text",
		Type:    "invalid_request_error",
		Code:    "unprocessable_entity",
	}, http.StatusUnprocessableEntity)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	decision := DecideRelayRetry(c, generic422, 3)
	assert.Equal(t, "retry", decision.Action)
	assert.True(t, ShouldDisableChannel(generic422))

	// When 422 is NOT in retry/disable lists (default), generic 422 stops and doesn't disable.
	_ = operation_setting.AutomaticDisableStatusCodesFromString("401")
	_ = operation_setting.AutomaticRetryStatusCodesFromString("500")
	decision2 := DecideRelayRetry(c, generic422, 3)
	assert.Equal(t, "stop", decision2.Action)
	assert.Equal(t, "status_not_retryable", decision2.Reason)
	assert.False(t, ShouldDisableChannel(generic422))

	// Non-nil channel error keeps channel_error retry
	chanErr := types.NewError(errors.New("bad key"), types.ErrorCodeChannelInvalidKey)
	assert.Equal(t, "retry", DecideRelayRetry(c, chanErr, 3).Action)
}

func TestRelayErrorHandler_Anthropic422AndZZScopeErrorCodeHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	prevAutoDisable := common.AutomaticDisableChannelEnabled
	prevDisableCodes := operation_setting.AutomaticDisableStatusCodesToString()
	prevRetryCodes := operation_setting.AutomaticRetryStatusCodesToString()
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = prevAutoDisable
		_ = operation_setting.AutomaticDisableStatusCodesFromString(prevDisableCodes)
		_ = operation_setting.AutomaticRetryStatusCodesFromString(prevRetryCodes)
	})
	common.AutomaticDisableChannelEnabled = true
	_ = operation_setting.AutomaticDisableStatusCodesFromString("422")
	_ = operation_setting.AutomaticRetryStatusCodesFromString("422")

	// 1. Anthropic /v1/messages 422 without X-ZZ-Scope-Error-Code header
	respAnthropic := &http.Response{
		StatusCode: http.StatusUnprocessableEntity,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"selection_scope_rate_filtered","message":"rate exceeded"}}`)),
	}
	apiErr1 := RelayErrorHandler(context.Background(), respAnthropic, false)
	require.NotNil(t, apiErr1)
	assert.True(t, IsSelectionScopeError(apiErr1))
	assert.Equal(t, "selection_scope_rate_filtered", string(apiErr1.GetErrorCode()))
	assert.Equal(t, "selection_scope_rate_filtered", apiErr1.ToClaudeError().Type)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	assert.Equal(t, "stop", DecideRelayRetry(c, apiErr1, 3).Action)
	assert.False(t, ShouldDisableChannel(apiErr1))

	// 2. X-ZZ-Scope-Error-Code header overrides generic body code/type for Anthropic/OpenAI
	h2 := http.Header{}
	h2.Set("X-ZZ-Scope-Error-Code", "selection_scope_tier_unavailable")
	respHeader := &http.Response{
		StatusCode: http.StatusUnprocessableEntity,
		Header:     h2,
		Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"tier unavailable"}}`)),
	}
	apiErr2 := RelayErrorHandler(context.Background(), respHeader, false)
	require.NotNil(t, apiErr2)
	assert.True(t, IsSelectionScopeError(apiErr2))
	assert.Equal(t, "selection_scope_tier_unavailable", string(apiErr2.GetErrorCode()))
	assert.Equal(t, "selection_scope_tier_unavailable", apiErr2.ToClaudeError().Type)
	assert.Equal(t, "selection_scope_tier_unavailable", apiErr2.ToOpenAIError().Type)
	assert.Equal(t, "stop", DecideRelayRetry(c, apiErr2, 3).Action)
	assert.False(t, ShouldDisableChannel(apiErr2))

	// 3. Unrecognized X-ZZ-Scope-Error-Code header must NOT grant scope exemption
	h3 := http.Header{}
	h3.Set("X-ZZ-Scope-Error-Code", "arbitrary_error")
	respInvalidHeader := &http.Response{
		StatusCode: http.StatusUnprocessableEntity,
		Header:     h3,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","message":"bad entity","code":"unprocessable_entity"}}`)),
	}
	apiErr3 := RelayErrorHandler(context.Background(), respInvalidHeader, false)
	require.NotNil(t, apiErr3)
	assert.False(t, IsSelectionScopeError(apiErr3))
	assert.Equal(t, "retry", DecideRelayRetry(c, apiErr3, 3).Action)
	assert.True(t, ShouldDisableChannel(apiErr3))

	// 4. clipped_by_quality_gate in body and X-ZZ-Scope-Error-Code header must be exempted
	respClippedBody := &http.Response{
		StatusCode: http.StatusUnprocessableEntity,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"clipped_by_quality_gate","message":"all candidates clipped by quality gate","code":"clipped_by_quality_gate"}}`)),
	}
	apiErr4 := RelayErrorHandler(context.Background(), respClippedBody, false)
	require.NotNil(t, apiErr4)
	assert.True(t, IsSelectionScopeError(apiErr4))
	assert.Equal(t, "clipped_by_quality_gate", string(apiErr4.GetErrorCode()))
	assert.Equal(t, "stop", DecideRelayRetry(c, apiErr4, 3).Action)
	assert.False(t, ShouldDisableChannel(apiErr4))

	h5 := http.Header{}
	h5.Set("X-ZZ-Scope-Error-Code", "clipped_by_quality_gate")
	respClippedHeader := &http.Response{
		StatusCode: http.StatusUnprocessableEntity,
		Header:     h5,
		Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"clipped by quality gate"}}`)),
	}
	apiErr5 := RelayErrorHandler(context.Background(), respClippedHeader, false)
	require.NotNil(t, apiErr5)
	assert.True(t, IsSelectionScopeError(apiErr5))
	assert.Equal(t, "clipped_by_quality_gate", string(apiErr5.GetErrorCode()))
	assert.Equal(t, "clipped_by_quality_gate", apiErr5.ToClaudeError().Type)
	assert.Equal(t, "clipped_by_quality_gate", apiErr5.ToOpenAIError().Type)
	assert.Equal(t, "stop", DecideRelayRetry(c, apiErr5, 3).Action)
	assert.False(t, ShouldDisableChannel(apiErr5))
}
