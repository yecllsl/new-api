package helper

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type unwrappedTestWriter struct {
	gin.ResponseWriter
}

func (w *unwrappedTestWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func TestDecideRelayRetry_AllowsRetryAfterKeepAlivePingOnlyAndBlocksAfterBusinessWrite(t *testing.T) {
	oldMode := gin.Mode()
	gin.SetMode(gin.TestMode)
	t.Cleanup(func() { gin.SetMode(oldMode) })

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

	stop := StartStreamKeepAlive(c, 5*time.Millisecond)
	defer stop()

	// Wrap the keepalive writer like requestplugin.Reply does, verifying Unwrap traversal.
	c.Writer = &unwrappedTestWriter{ResponseWriter: c.Writer}

	// Wait until at least one SSE keepalive comment ping has been flushed to the underlying writer.
	require.Eventually(t, func() bool {
		return strings.Contains(recorder.Body.String(), ": PING\n\n")
	}, time.Second, 5*time.Millisecond, "keepalive ping should be written")

	// Underlying writer reports Written() == true because of ": PING\n\n",
	// yet BusinessWritten() is still false so upstream retries remain permitted.
	require.True(t, c.Writer.Written())

	retryableErr := types.NewOpenAIError(errors.New("rate limited"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests)
	decision := service.DecideRelayRetry(c, retryableErr, 3)
	assert.Equal(t, "retry", decision.Action, "keepalive-only ping must not suppress retry")

	// Once real business SSE data is written, retry MUST be suppressed.
	require.NoError(t, StringData(c, `{"type":"message_start"}`))
	decisionAfterWrite := service.DecideRelayRetry(c, retryableErr, 3)
	assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "response_already_written", Source: "system"}, decisionAfterWrite)
	assert.False(t, service.ShouldRetryRelayError(c, retryableErr, 3))
}
