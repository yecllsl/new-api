package service

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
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
