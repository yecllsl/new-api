package openai

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOaiStreamHandler_MidStreamErrorFramePreservedAndNoDoneOrChannelError(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	errPayload := `{"error":{"message":"站点出错了，请稍后重试","type":"api_error","code":"500"}}`
	textChunk := `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-6.1-sol","choices":[{"index":0,"delta":{"content":"partial answer"},"finish_reason":null}]}`
	thinkingChunk := `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-6.1-sol","choices":[{"index":0,"delta":{"reasoning_content":"step 1"},"finish_reason":null}]}`

	cases := []struct {
		name           string
		forceFormat    bool
		thinkToContent bool
		includeUsage   bool
		chunks         []string
		wantContains   []string
	}{
		{
			name:         "plain_mode_midstream_error",
			chunks:       []string{textChunk, errPayload},
			wantContains: []string{`"content":"partial answer"`, errPayload},
		},
		{
			name:         "force_format_does_not_wash_error_frame",
			forceFormat:  true,
			chunks:       []string{textChunk, errPayload},
			wantContains: []string{`"content":"partial answer"`, errPayload},
		},
		{
			name:           "think_to_content_does_not_wash_error_frame",
			thinkToContent: true,
			chunks:         []string{thinkingChunk, errPayload},
			wantContains:   []string{`step 1`, errPayload},
		},
		{
			name:         "include_usage_does_not_append_synthetic_usage_or_done",
			includeUsage: true,
			chunks:       []string{textChunk, errPayload},
			wantContains: []string{`"content":"partial answer"`, errPayload},
		},
		{
			name:           "all_flags_on_with_trailing_done_still_suppresses_done",
			forceFormat:    true,
			thinkToContent: true,
			includeUsage:   true,
			chunks:         []string{thinkingChunk, textChunk, errPayload, "[DONE]"},
			wantContains:   []string{`partial answer`, errPayload},
		},
		{
			name:         "error_on_first_chunk_zero_prior_output",
			forceFormat:  true,
			includeUsage: true,
			chunks:       []string{errPayload},
			wantContains: []string{errPayload},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Set(common.RequestIdKey, "oai-err-"+tc.name)

			var body strings.Builder
			for _, ch := range tc.chunks {
				body.WriteString("data: " + ch + "\n\n")
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body.String())),
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			}

			info := &relaycommon.RelayInfo{
				RelayFormat:        types.RelayFormatOpenAI,
				IsStream:           true,
				DisablePing:        true,
				ShouldIncludeUsage: tc.includeUsage,
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "gpt-6.1-sol",
					ChannelSetting: dto.ChannelSettings{
						ForceFormat:       tc.forceFormat,
						ThinkingToContent: tc.thinkToContent,
					},
				},
			}
			if tc.thinkToContent {
				info.ThinkingContentInfo = relaycommon.ThinkingContentInfo{
					IsFirstThinkingContent: true,
				}
			}
			info.SetEstimatePromptTokens(100)

			usage, apiErr := OaiStreamHandler(c, info, resp)
			// Must return (usage, nil) so processChannelError is NOT triggered on the shared LiteLLM channel.
			require.Nil(t, apiErr)
			require.NotNil(t, usage)

			// StreamStatus must record ResponseOutcomeFailed.
			require.NotNil(t, info.StreamStatus)
			assert.True(t, info.StreamStatus.ResponseFailed())
			snap := info.StreamStatus.OutcomeSnapshot()
			assert.Equal(t, relaycommon.ResponseOutcomeFailed, snap.Response)
			assert.Equal(t, "500", snap.ErrorCode)
			assert.Equal(t, "api_error", snap.ErrorType)
			assert.Equal(t, 500, snap.ErrorStatus)

			got := recorder.Body.String()
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
			// Must NOT emit synthetic [DONE] or synthetic usage chunk after the error frame.
			assert.NotContains(t, got, "data: [DONE]")
			assert.NotContains(t, got, `"usage":{`)
			// Must NOT wash the error frame into an empty ChatCompletionsStreamResponse shell.
			assert.NotContains(t, got, `"id":"","object":"","created":0,"model":""`)
		})
	}
}

func TestOaiResponsesStreamHandler_TopLevelErrorMarksFailed(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-5","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"hello"}`,
		`data: {"error":{"message":"upstream crashed","type":"api_error","code":"502"}}`,
		``,
	}, "\n")

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAIResponses,
		IsStream:    true,
		DisablePing: true,
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5"},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}

	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	require.NotNil(t, info.StreamStatus)
	assert.True(t, info.StreamStatus.ResponseFailed())
	got := recorder.Body.String()
	assert.NotContains(t, got, "data: [DONE]")
	assert.NotContains(t, got, "event: \n")
}

func TestOaiResponsesToChatStreamHandler_MidStreamFailureUsesStreamErrorDataNotJSON(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	body := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
		`data: {"type":"response.output_text.delta","delta":"partial text"}`,
		`data: {"type":"response.failed","response":{"status":"failed","error":{"message":"upstream midstream boom","type":"server_error","code":"500"}}}`,
		``,
	}, "\n")

	for _, tc := range []struct {
		name         string
		format       types.RelayFormat
		wantContains []string
	}{
		{
			name:   "openai_format_emits_sse_error_data",
			format: types.RelayFormatOpenAI,
			wantContains: []string{
				`data: `,
				`"content":"partial text"`,
				`"error":`,
				`upstream midstream boom`,
			},
		},
		{
			name:   "claude_format_emits_sse_error_event",
			format: types.RelayFormatClaude,
			wantContains: []string{
				`event: error`,
				`"type":"error"`,
				`upstream midstream boom`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
			info.RelayFormat = tc.format

			usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, info.StreamStatus)
			assert.True(t, info.StreamStatus.ResponseFailed())

			// Content-Type must remain text/event-stream (c.JSON would overwrite it to application/json).
			assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
			got := recorder.Body.String()
			for _, want := range tc.wantContains {
				assert.Contains(t, got, want)
			}
			assert.NotContains(t, got, "data: [DONE]")
			// Every non-empty line in an SSE stream must follow SSE framing (event:/data:/:),
			// never a raw JSON object starting with "{" from c.JSON.
			for _, line := range strings.Split(got, "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" {
					continue
				}
				assert.False(t, strings.HasPrefix(trimmed, "{"), "raw c.JSON payload leaked into SSE stream: %q", trimmed)
			}
		})
	}
}

func TestOaiStreamHandler_BenignErrorFieldValuesDoNotAbortStream(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	benignErrorPayloads := []string{
		`false`,
		`true`,
		`0`,
		`[]`,
		`{}`,
		`{ }`,
		`null`,
		`""`,
		`{"message":"","type":null}`,
	}

	for _, errJSON := range benignErrorPayloads {
		t.Run("error_"+errJSON, func(t *testing.T) {
			chunk1 := `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-5","error":` + errJSON + `,"choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`
			chunk2 := `{"id":"chatcmpl-1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-5","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
			body := "data: " + chunk1 + "\n\ndata: " + chunk2 + "\n\ndata: [DONE]\n\n"

			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			info := &relaycommon.RelayInfo{
				RelayFormat: types.RelayFormatOpenAI,
				IsStream:    true,
				DisablePing: true,
				ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5"},
			}
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(body)),
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			}

			usage, apiErr := OaiStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, info.StreamStatus)
			assert.False(t, info.StreamStatus.ResponseFailed(), "benign error=%s must not trigger MarkFailed", errJSON)
			assert.Equal(t, relaycommon.ResponseOutcomeCompleted, info.StreamStatus.OutcomeSnapshot().Response)
			assert.Contains(t, recorder.Body.String(), `"content":"hello"`)
			assert.Contains(t, recorder.Body.String(), "data: [DONE]")
		})
	}
}

func TestOaiResponsesToChatStreamHandler_FlatErrorEventAndTopLevelErrorUseStreamErrorData(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	for _, tc := range []struct {
		name      string
		errorLine string
		wantText  string
	}{
		{
			name:      "flat_type_error_event",
			errorLine: `data: {"type":"error","code":"server_error","message":"flat responses error"}`,
			wantText:  "flat responses error",
		},
		{
			name:      "top_level_error_object",
			errorLine: `data: {"error":{"message":"litellm wrapped error","code":"502"}}`,
			wantText:  "litellm wrapped error",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.Join([]string{
				`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-test","created_at":1710000000}}`,
				`data: {"type":"response.output_text.delta","delta":"partial text"}`,
				tc.errorLine,
				``,
			}, "\n")
			c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
			info.RelayFormat = types.RelayFormatOpenAI

			usage, apiErr := OaiResponsesToChatStreamHandler(c, info, resp)
			require.Nil(t, apiErr)
			require.NotNil(t, usage)
			require.NotNil(t, info.StreamStatus)
			assert.True(t, info.StreamStatus.ResponseFailed())
			assert.True(t, info.StreamStatus.OutcomeSnapshot().ExpectsTerminal)
			assert.Equal(t, "text/event-stream", recorder.Header().Get("Content-Type"))
			got := recorder.Body.String()
			assert.Contains(t, got, tc.wantText)
			assert.NotContains(t, got, `"finish_reason":"stop"`)
		})
	}
}

func TestOaiChatToResponsesStreamHandler_ErrorFrameAndRequireTerminal(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	t.Run("midstream_error_without_type_emits_response_failed_and_no_completed", func(t *testing.T) {
		body := strings.Join([]string{
			`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1710000000,"model":"gpt-test","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`,
			`data: {"error":{"message":"upstream died","code":"500"}}`,
			``,
		}, "\n")
		c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

		usage, apiErr := OaiChatToResponsesStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.True(t, snap.ExpectsTerminal)
		assert.Equal(t, relaycommon.ResponseOutcomeFailed, snap.Response)
		got := recorder.Body.String()
		assert.Contains(t, got, "event: response.failed")
		assert.NotContains(t, got, "event: response.completed")
	})

	t.Run("abrupt_eof_sets_expects_terminal_unknown_eof", func(t *testing.T) {
		body := "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"created\":1710000000,\"model\":\"gpt-test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"partial\"},\"finish_reason\":null}]}\n\n"
		c, recorder, resp, info := newResponsesChatTestContext(t, body, true)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)

		usage, apiErr := OaiChatToResponsesStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.True(t, snap.ExpectsTerminal)
		assert.Equal(t, relaycommon.ResponseOutcomeUnknown, snap.Response)
		assert.Equal(t, relaycommon.StreamEndReasonEOF, snap.EndReason)
		assert.NotContains(t, recorder.Body.String(), "event: response.completed")
	})
}

type errAfterFirstReadCloser struct {
	data []byte
	sent bool
	err  error
}

func (r *errAfterFirstReadCloser) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, r.data)
		if n < len(r.data) {
			r.data = r.data[n:]
			r.sent = false
		}
		return n, nil
	}
	return 0, r.err
}

func (r *errAfterFirstReadCloser) Close() error { return nil }

func TestOaiStreamHandler_FlushesLastChunkWithoutDoneOnAbnormalTermination(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	chunk := "data: {\"id\":\"chatcmpl_1\",\"object\":\"chat.completion.chunk\",\"created\":1710000000,\"model\":\"gpt-test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"one\"},\"finish_reason\":null}]}\n\n"

	t.Run("scanner_error_after_single_chunk", func(t *testing.T) {
		c, recorder, resp, info := newResponsesChatTestContext(t, "", true)
		info.RelayFormat = types.RelayFormatOpenAI
		resp.Body = &errAfterFirstReadCloser{data: []byte(chunk), err: errors.New("boom")}

		usage, apiErr := OaiStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		assert.Equal(t, relaycommon.StreamEndReasonScannerErr, info.StreamStatus.OutcomeSnapshot().EndReason)
		got := recorder.Body.String()
		assert.Contains(t, got, `"content":"one"`)
		assert.NotContains(t, got, "data: [DONE]")
	})

	t.Run("abrupt_eof_after_single_chunk", func(t *testing.T) {
		c, recorder, resp, info := newResponsesChatTestContext(t, chunk, true)
		info.RelayFormat = types.RelayFormatOpenAI

		usage, apiErr := OaiStreamHandler(c, info, resp)
		require.Nil(t, apiErr)
		require.NotNil(t, usage)
		require.NotNil(t, info.StreamStatus)
		snap := info.StreamStatus.OutcomeSnapshot()
		assert.Equal(t, relaycommon.StreamEndReasonEOF, snap.EndReason)
		assert.Equal(t, relaycommon.ResponseOutcomeUnknown, snap.Response)
		got := recorder.Body.String()
		assert.Contains(t, got, `"content":"one"`)
		assert.NotContains(t, got, "data: [DONE]")
	})
}
