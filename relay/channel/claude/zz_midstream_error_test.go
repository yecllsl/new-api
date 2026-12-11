package claude

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeStreamHandler_ErrorEventWithoutErrorTypeMarksFailed(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	start := `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-5","usage":{"input_tokens":100,"output_tokens":1}}}`
	delta := `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`

	for _, tc := range []struct {
		name     string
		errFrame string
	}{
		{name: "error_with_message_only", errFrame: `{"type":"error","error":{"message":"upstream failed without type"}}`},
		{name: "bare_type_error", errFrame: `{"type":"error"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatClaude,
				IsStream:    true,
				DisablePing: true,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-sonnet-4-5"},
			}
			body := "data: " + start + "\n\ndata: " + delta + "\n\ndata: " + tc.errFrame + "\n\n"
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			}

			usage, apiErr := ClaudeStreamHandler(c, resp, info)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, info.StreamStatus)
			assert.True(t, info.StreamStatus.ResponseFailed())
			assert.Contains(t, recorder.Body.String(), "event: error\n")
			assert.Contains(t, recorder.Body.String(), `"type":"api_error"`)
		})
	}
}

func TestClaudeResponsesStreamHandler_RequireTerminalAndNoCompletedOnFailureOrEOF(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	start := `{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-5","usage":{"input_tokens":100,"output_tokens":1}}}`
	delta := `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"partial"}}`

	t.Run("error_without_type_emits_response_failed_not_completed", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAIResponses,
			IsStream:    true,
			DisablePing: true,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-sonnet-4-5"},
		}
		body := "data: " + start + "\n\ndata: " + delta + "\n\ndata: {\"type\":\"error\",\"error\":{\"message\":\"upstream boom\"}}\n\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := ClaudeResponsesStreamHandler(c, resp, info)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.True(t, snap.ExpectsTerminal)
		assert.Equal(t, relaycommon.ResponseOutcomeFailed, snap.Response)
		assert.Contains(t, recorder.Body.String(), "event: response.failed\n")
		assert.NotContains(t, recorder.Body.String(), "event: response.completed\n")
	})

	t.Run("abrupt_eof_without_message_stop_sets_expects_terminal_and_skips_completed", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatOpenAIResponses,
			IsStream:    true,
			DisablePing: true,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "claude-sonnet-4-5"},
		}
		body := "data: " + start + "\n\ndata: " + delta + "\n\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := ClaudeResponsesStreamHandler(c, resp, info)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.True(t, snap.ExpectsTerminal)
		assert.Equal(t, relaycommon.ResponseOutcomeUnknown, snap.Response)
		assert.Equal(t, relaycommon.StreamEndReasonEOF, snap.EndReason)
		assert.NotContains(t, recorder.Body.String(), "event: response.completed\n")
	})
}
