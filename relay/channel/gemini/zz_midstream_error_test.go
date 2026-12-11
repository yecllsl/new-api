package gemini

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGeminiStreamHandler_ErrorFrameAndAbruptEOFStreamStatus(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	t.Run("midstream_error_frame_marks_failed", func(t *testing.T) {
		body := strings.Join([]string{
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]}}]}`,
			`data: {"error":{"code":500,"message":"internal error","status":"INTERNAL"}}`,
			``,
		}, "\n")
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:streamGenerateContent", nil)
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatGemini,
			IsStream:    true,
			DisablePing: true,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-pro"},
		}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := GeminiTextGenerationStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.Equal(t, relaycommon.ResponseOutcomeFailed, snap.Response)
		assert.Equal(t, "INTERNAL", snap.ErrorCode)
		assert.Equal(t, 500, snap.ErrorStatus)
	})

	t.Run("abrupt_eof_sets_expects_terminal_unknown_eof", func(t *testing.T) {
		body := "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"partial\"}]}}]}\n\n"
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:streamGenerateContent", nil)
		info := &relaycommon.RelayInfo{
			RelayFormat: types.RelayFormatGemini,
			IsStream:    true,
			DisablePing: true,
			ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-pro"},
		}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool { return true })
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.True(t, snap.ExpectsTerminal)
		assert.Equal(t, relaycommon.ResponseOutcomeUnknown, snap.Response)
		assert.Equal(t, relaycommon.StreamEndReasonEOF, snap.EndReason)
	})

	t.Run("benign_error_values_do_not_mark_failed", func(t *testing.T) {
		for _, errJSON := range []string{`false`, `0`, `[]`, `{}`, `{ }`, `null`, `""`} {
			body := `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"error":` + errJSON + "}\n\n"
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:streamGenerateContent", nil)
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatGemini,
				IsStream:    true,
				DisablePing: true,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-pro"},
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			}

			usage, apiErr := geminiStreamHandler(c, info, resp, func(_ string, _ *dto.GeminiChatResponse) bool { return true })
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			assert.False(t, info.StreamStatus.ResponseFailed(), "benign error=%s must not mark failed", errJSON)
			assert.Equal(t, relaycommon.ResponseOutcomeCompleted, info.StreamStatus.OutcomeSnapshot().Response)
		}
	})

	t.Run("gemini_chat_stream_handler_skips_synthetic_stop_and_done_on_error", func(t *testing.T) {
		errPayload := `{"error":{"code":500,"message":"internal error","status":"INTERNAL"}}`
		body := strings.Join([]string{
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]}}]}`,
			`data: ` + errPayload,
			``,
		}, "\n")
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		info := &relaycommon.RelayInfo{
			RelayFormat:        types.RelayFormatOpenAI,
			IsStream:           true,
			DisablePing:        true,
			ShouldIncludeUsage: true,
			ChannelMeta:        &relaycommon.ChannelMeta{UpstreamModelName: "gemini-2.5-pro"},
		}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := GeminiChatStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		assert.True(t, info.StreamStatus.ResponseFailed())

		got := recorder.Body.String()
		assert.Contains(t, got, `"content":"partial"`)
		assert.Contains(t, got, errPayload)
		assert.NotContains(t, got, `"finish_reason":"stop"`)
		assert.NotContains(t, got, "data: [DONE]")
	})

	t.Run("gemini_responses_stream_handler_midstream_error_with_clean_eof_skips_response_completed", func(t *testing.T) {
		body := strings.Join([]string{
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]}}]}`,
			`data: {"error":{"code":500,"message":"internal error","status":"INTERNAL"}}`,
			``,
		}, "\n")
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := newGeminiResponsesRelayInfo(true)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := GeminiResponsesStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		assert.True(t, info.StreamStatus.ResponseFailed())
		assert.Equal(t, relaycommon.StreamEndReasonEOF, info.StreamStatus.EndReason)

		got := recorder.Body.String()
		assert.Contains(t, got, `"delta":"partial"`)
		assert.Contains(t, got, `event: response.failed`)
		assert.NotContains(t, got, `event: response.completed`)
	})

	t.Run("gemini_responses_stream_handler_abrupt_eof_without_finish_reason_skips_response_completed", func(t *testing.T) {
		body := "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"partial\"}]}}]}\n\n"
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		info := newGeminiResponsesRelayInfo(true)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		}

		usage, apiErr := GeminiResponsesStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.True(t, snap.ExpectsTerminal)
		assert.Equal(t, relaycommon.StreamEndReasonEOF, snap.EndReason)
		assert.Equal(t, relaycommon.ResponseOutcomeUnknown, snap.Response)

		got := recorder.Body.String()
		assert.Contains(t, got, `"delta":"partial"`)
		assert.Contains(t, got, `event: response.failed`)
		assert.NotContains(t, got, `event: response.completed`)
	})
}
