package service

import (
	"context"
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

func TestRelayErrorHandler_ZZNoRetryHeader_OpenAIAndAnthropic422(t *testing.T) {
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
	// Even when 422 is configured in auto-retry and auto-disable lists,
	// X-ZZ-No-Retry: 1 must stop retry and never disable the channel.
	_ = operation_setting.AutomaticDisableStatusCodesFromString("422")
	_ = operation_setting.AutomaticRetryStatusCodesFromString("422")

	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	t.Run("openai_422_with_no_retry_header", func(t *testing.T) {
		h := http.Header{}
		h.Set("X-ZZ-No-Retry", "1")
		resp := &http.Response{
			StatusCode: http.StatusUnprocessableEntity,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"selection_scope_rate_filtered","code":"selection_scope_rate_filtered","message":"rate exceeded"}}`)),
		}
		apiErr := RelayErrorHandler(context.Background(), resp, false)
		require.NotNil(t, apiErr)
		assert.True(t, types.IsSkipRetryError(apiErr))
		assert.Equal(t, "selection_scope_rate_filtered", string(apiErr.GetErrorCode()))
		assert.Equal(t, "selection_scope_rate_filtered", apiErr.ToClaudeError().Type)
		assert.NotEqual(t, "<nil>", apiErr.ToClaudeError().Type)

		decision := DecideRelayRetry(c, apiErr, 3)
		assert.Equal(t, "stop", decision.Action)
		assert.Equal(t, "non_retryable_error", decision.Reason)
		assert.False(t, ShouldDisableChannel(apiErr))
	})

	t.Run("anthropic_422_with_no_retry_header", func(t *testing.T) {
		h := http.Header{
			"x-zz-no-retry": []string{" 1 "},
		}
		resp := &http.Response{
			StatusCode: http.StatusUnprocessableEntity,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"selection_scope_rate_filtered","code":"selection_scope_rate_filtered","message":"rate exceeded"}}`)),
		}
		apiErr := RelayErrorHandler(context.Background(), resp, false)
		require.NotNil(t, apiErr)
		assert.True(t, types.IsSkipRetryError(apiErr))
		assert.Equal(t, "selection_scope_rate_filtered", string(apiErr.GetErrorCode()))
		claudeErr := apiErr.ToClaudeError()
		assert.Equal(t, "selection_scope_rate_filtered", claudeErr.Type)
		assert.NotEqual(t, "<nil>", claudeErr.Type)
		assert.Equal(t, "rate exceeded", claudeErr.Message)

		decision := DecideRelayRetry(c, apiErr, 3)
		assert.Equal(t, "stop", decision.Action)
		assert.Equal(t, "non_retryable_error", decision.Reason)
		assert.False(t, ShouldDisableChannel(apiErr))
	})

	t.Run("non_json_body_with_no_retry_header", func(t *testing.T) {
		h := http.Header{}
		h.Set("X-ZZ-No-Retry", "1")
		resp := &http.Response{
			StatusCode: http.StatusUnprocessableEntity,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader(`plain text rejection`)),
		}
		apiErr := RelayErrorHandler(context.Background(), resp, false)
		require.NotNil(t, apiErr)
		assert.True(t, types.IsSkipRetryError(apiErr))
		decision := DecideRelayRetry(c, apiErr, 3)
		assert.Equal(t, "stop", decision.Action)
		assert.Equal(t, "non_retryable_error", decision.Reason)
		assert.False(t, ShouldDisableChannel(apiErr))
	})

	t.Run("without_no_retry_header_keeps_native_retry_and_disable", func(t *testing.T) {
		resp := &http.Response{
			StatusCode: http.StatusUnprocessableEntity,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","code":"unprocessable_entity","message":"bad entity"}}`)),
		}
		apiErr := RelayErrorHandler(context.Background(), resp, false)
		require.NotNil(t, apiErr)
		assert.False(t, types.IsSkipRetryError(apiErr))

		decision := DecideRelayRetry(c, apiErr, 3)
		assert.Equal(t, "retry", decision.Action)
		assert.True(t, ShouldDisableChannel(apiErr))
	})

	t.Run("no_retry_header_not_equal_1_keeps_native_retry", func(t *testing.T) {
		h := http.Header{}
		h.Set("X-ZZ-No-Retry", "0")
		resp := &http.Response{
			StatusCode: http.StatusUnprocessableEntity,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","code":"unprocessable_entity","message":"bad entity"}}`)),
		}
		apiErr := RelayErrorHandler(context.Background(), resp, false)
		require.NotNil(t, apiErr)
		assert.False(t, types.IsSkipRetryError(apiErr))
		assert.Equal(t, "retry", DecideRelayRetry(c, apiErr, 3).Action)
	})
}
