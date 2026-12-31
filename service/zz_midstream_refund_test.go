package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	roottypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestIsUpstreamStreamFailure_Matrix(t *testing.T) {
	tests := []struct {
		name     string
		snapshot relaycommon.StreamOutcome
		want     bool
	}{
		{
			name:     "explicit response failed with EOF",
			snapshot: relaycommon.StreamOutcome{Response: relaycommon.ResponseOutcomeFailed, EndReason: relaycommon.StreamEndReasonEOF, ExpectsTerminal: true},
			want:     true,
		},
		{
			name:     "explicit response failed with handler_stop (OAI error frame)",
			snapshot: relaycommon.StreamOutcome{Response: relaycommon.ResponseOutcomeFailed, EndReason: relaycommon.StreamEndReasonHandlerStop, ExpectsTerminal: true},
			want:     true,
		},
		{
			name:     "explicit response failed wins even if client closed afterwards",
			snapshot: relaycommon.StreamOutcome{Response: relaycommon.ResponseOutcomeFailed, EndReason: relaycommon.StreamEndReasonClientGone},
			want:     true,
		},
		{
			name:     "explicit response failed wins even with trailing DONE",
			snapshot: relaycommon.StreamOutcome{Response: relaycommon.ResponseOutcomeFailed, EndReason: relaycommon.StreamEndReasonDone},
			want:     true,
		},
		{
			name:     "upstream timeout without disconnect",
			snapshot: relaycommon.StreamOutcome{EndReason: relaycommon.StreamEndReasonTimeout, ExpectsTerminal: true},
			want:     true,
		},
		{
			name:     "upstream scanner error without disconnect",
			snapshot: relaycommon.StreamOutcome{EndReason: relaycommon.StreamEndReasonScannerErr, ExpectsTerminal: true},
			want:     true,
		},
		{
			name:     "stream panic without disconnect",
			snapshot: relaycommon.StreamOutcome{EndReason: relaycommon.StreamEndReasonPanic, ExpectsTerminal: true},
			want:     true,
		},
		{
			name:     "expects terminal unknown EOF (abrupt truncation across 4 protocols)",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeUnknown, EndReason: relaycommon.StreamEndReasonEOF},
			want:     true,
		},
		{
			name:     "client gone is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeUnknown, EndReason: relaycommon.StreamEndReasonClientGone},
			want:     false,
		},
		{
			name:     "ping fail is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeUnknown, EndReason: relaycommon.StreamEndReasonPingFail},
			want:     false,
		},
		{
			name:     "cancelled outcome is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeCancelled, EndReason: relaycommon.StreamEndReasonEOF},
			want:     false,
		},
		{
			name:     "normal DONE is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeCompleted, EndReason: relaycommon.StreamEndReasonDone},
			want:     false,
		},
		{
			name:     "DONE without ResponseOutcome is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeUnknown, EndReason: relaycommon.StreamEndReasonDone},
			want:     false,
		},
		{
			name:     "Completed + EOF + !HasErrors is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeCompleted, EndReason: relaycommon.StreamEndReasonEOF, HasErrors: false},
			want:     false,
		},
		{
			name:     "Incomplete (max_output_tokens) + EOF is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: true, Response: relaycommon.ResponseOutcomeIncomplete, EndReason: relaycommon.StreamEndReasonEOF},
			want:     false,
		},
		{
			name:     "EOF without ExpectsTerminal is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{ExpectsTerminal: false, Response: relaycommon.ResponseOutcomeUnknown, EndReason: relaycommon.StreamEndReasonEOF},
			want:     false,
		},
		{
			name:     "zero-value snapshot is NOT upstream failure",
			snapshot: relaycommon.StreamOutcome{},
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, isUpstreamStreamFailure(tc.snapshot))
		})
	}

	// Nil safety
	assert.False(t, isRelayUpstreamStreamFailure(nil))
	assert.False(t, isRelayUpstreamStreamFailure(&relaycommon.RelayInfo{}))
}

func TestPostTextConsumeQuota_UpstreamFailure0msRefundAcrossAll4Protocols(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	// Configure a full 1500ms wait timeout to prove the 0ms short-circuit bypasses Redis waiting.
	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "1500")

	protocols := []struct {
		name        string
		path        string
		relayFormat types.RelayFormat
		relayMode   int
		makeStatus  func() *relaycommon.StreamStatus
	}{
		{
			name:        "openai_chat_completions_error_frame",
			path:        "/v1/chat/completions",
			relayFormat: types.RelayFormatOpenAI,
			relayMode:   relayconstant.RelayModeChatCompletions,
			makeStatus: func() *relaycommon.StreamStatus {
				s := relaycommon.NewStreamStatus()
				s.MarkFailed("500", "api_error", 500)
				s.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
				s.RequireTerminal()
				return s
			},
		},
		{
			name:        "openai_responses_failed_event",
			path:        "/v1/responses",
			relayFormat: types.RelayFormatOpenAIResponses,
			relayMode:   relayconstant.RelayModeResponses,
			makeStatus: func() *relaycommon.StreamStatus {
				s := relaycommon.NewStreamStatus()
				s.MarkFailed("server_error", "api_error", 500)
				s.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
				s.RequireTerminal()
				return s
			},
		},
		{
			name:        "claude_messages_midstream_error",
			path:        "/v1/messages",
			relayFormat: types.RelayFormatClaude,
			relayMode:   relayconstant.RelayModeChatCompletions,
			makeStatus: func() *relaycommon.StreamStatus {
				s := relaycommon.NewStreamStatus()
				s.MarkFailed("overloaded_error", "overloaded_error", 500)
				s.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
				s.RequireTerminal()
				return s
			},
		},
		{
			name:        "gemini_abrupt_eof_truncation",
			path:        "/v1beta/models/gemini-2.5-pro:streamGenerateContent",
			relayFormat: types.RelayFormatGemini,
			relayMode:   relayconstant.RelayModeGemini,
			makeStatus: func() *relaycommon.StreamStatus {
				s := relaycommon.NewStreamStatus()
				s.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
				s.RequireTerminal()
				return s
			},
		},
	}

	for idx, tc := range protocols {
		t.Run(tc.name, func(t *testing.T) {
			user := &model.User{Username: "u-refund-" + tc.name, AffCode: "aff-r-" + tc.name, Quota: 100000, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(user).Error)
			token := &model.Token{UserId: user.Id, Key: "sk-refund-" + tc.name, Name: "tok-" + tc.name, RemainQuota: 100000, Status: common.TokenStatusEnabled}
			require.NoError(t, db.Create(token).Error)

			reqID := "req-upstream-fail-" + tc.name
			// Even if LiteLLM wrote non-finalized status="partial" (Problem 2: 179 tokens), StreamStatus wins in 0ms.
			require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
				"cost_amount":    "0.017",
				"cost_finalized": false,
				"status":         "partial",
			})), 5*time.Minute).Err())

			// Also verify upstream failure beats post-error client disconnect.
			reqCtx, cancel := context.WithCancel(context.Background())
			if idx == 0 {
				cancel()
			} else {
				defer cancel()
			}

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil).WithContext(reqCtx)
			c.Set(common.RequestIdKey, reqID)
			c.Set("token_name", token.Name)
			c.Set("username", user.Username)

			ri := &relaycommon.RelayInfo{
				RequestId:       reqID,
				UserId:          user.Id,
				TokenId:         token.Id,
				TokenKey:        token.Key,
				OriginModelName: "gpt-6.1-sol",
				UsingGroup:      "route-quality",
				RelayFormat:     tc.relayFormat,
				RelayMode:       tc.relayMode,
				IsStream:        true,
				StartTime:       time.Now(),
				StreamStatus:    tc.makeStatus(),
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId: 20 + idx,
					ChannelSetting: dto.ChannelSettings{
						UpstreamCostBilling: true,
						UpstreamCostMarkup:  1.1,
					},
				},
				PriceData: roottypes.PriceData{
					ModelRatio: 2.0, CompletionRatio: 4.0,
					GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
				},
			}

			preConsume := 8000
			require.Nil(t, PreConsumeBilling(c, preConsume, ri))

			start := time.Now()
			// Problem 2 exact token profile: 55467 prompt + 179 completion tokens.
			PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 55467, CompletionTokens: 179}, nil)
			elapsed := time.Since(start)
			assert.Less(t, elapsed, 400*time.Millisecond, "must 0ms short-circuit without waiting 1500ms on Redis")

			// 100% pre-consumed quota refunded to user and token; used_quota & request_count untouched.
			var reloadedUser model.User
			require.NoError(t, db.First(&reloadedUser, user.Id).Error)
			assert.Equal(t, 100000, reloadedUser.Quota)
			assert.Equal(t, 0, reloadedUser.UsedQuota)
			assert.Equal(t, 0, reloadedUser.RequestCount)

			var reloadedToken model.Token
			require.NoError(t, db.First(&reloadedToken, token.Id).Error)
			assert.Equal(t, 100000, reloadedToken.RemainQuota)

			// Must NOT enqueue into zz:billing:pending.
			isPending, err := rdb.SIsMember(context.Background(), BillingPendingSetKey, reqID).Result()
			require.NoError(t, err)
			assert.False(t, isPending)

			// Consume log records Quota=0 and billing_status="upstream_error_refunded".
			var logRow model.Log
			require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
			assert.Equal(t, 0, logRow.Quota)
			var other map[string]any
			require.NoError(t, common.Unmarshal([]byte(logRow.Other), &other))
			assert.Equal(t, "upstream_error_refunded", other["billing_status"])
		})
	}
}

func TestPostTextConsumeQuota_Non1RUpstreamFailureRefundsBypassingMinQuotaFixedAndTiered(t *testing.T) {
	db, _, _ := setup1RTestDBAndRedis(t)

	for _, tc := range []struct {
		name       string
		usePrice   bool
		modelPrice float64
		tieredExpr string
	}{
		{name: "token_ratio_no_min_1", usePrice: false},
		{name: "fixed_model_price_waived", usePrice: true, modelPrice: 0.05},
		{name: "tiered_expression_waived", usePrice: false, tieredExpr: "2.5"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			user := &model.User{Username: "u-non1r-" + tc.name, AffCode: "aff-n-" + tc.name, Quota: 50000, Status: common.UserStatusEnabled}
			require.NoError(t, db.Create(user).Error)
			token := &model.Token{UserId: user.Id, Key: "sk-non1r-" + tc.name, Name: "tok-" + tc.name, RemainQuota: 50000, Status: common.TokenStatusEnabled}
			require.NoError(t, db.Create(token).Error)

			reqID := "req-non1r-" + tc.name
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			c.Set(common.RequestIdKey, reqID)
			c.Set("token_name", token.Name)
			c.Set("username", user.Username)

			ss := relaycommon.NewStreamStatus()
			ss.MarkFailed("api_error", "api_error", 500)
			ss.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
			ss.RequireTerminal()

			ri := &relaycommon.RelayInfo{
				RequestId:       reqID,
				UserId:          user.Id,
				TokenId:         token.Id,
				TokenKey:        token.Key,
				OriginModelName: "gpt-5",
				UsingGroup:      "default",
				RelayFormat:     types.RelayFormatOpenAI,
				RelayMode:       relayconstant.RelayModeChatCompletions,
				IsStream:        true,
				StartTime:       time.Now(),
				StreamStatus:    ss,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId: 30,
					ChannelSetting: dto.ChannelSettings{
						UpstreamCostBilling: false,
					},
				},
				PriceData: roottypes.PriceData{
					UsePrice: tc.usePrice, ModelPrice: tc.modelPrice,
					ModelRatio: 1.5, CompletionRatio: 3.0,
					GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
				},
			}
			if tc.tieredExpr != "" {
				ri.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
					BillingMode:  "tiered_expr",
					ExprString:   tc.tieredExpr,
					ExprHash:     billingexpr.ExprHashString(tc.tieredExpr),
					GroupRatio:   1.0,
					QuotaPerUnit: common.QuotaPerUnit,
				}
			}

			require.Nil(t, PreConsumeBilling(c, 8000, ri))
			PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 1000, CompletionTokens: 179}, nil)

			var reloadedUser model.User
			require.NoError(t, db.First(&reloadedUser, user.Id).Error)
			assert.Equal(t, 50000, reloadedUser.Quota)
			assert.Equal(t, 0, reloadedUser.UsedQuota)
			assert.Equal(t, 0, reloadedUser.RequestCount)

			var reloadedToken model.Token
			require.NoError(t, db.First(&reloadedToken, token.Id).Error)
			assert.Equal(t, 50000, reloadedToken.RemainQuota)

			var logRow model.Log
			require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
			assert.Equal(t, 0, logRow.Quota)
			var other map[string]any
			require.NoError(t, common.Unmarshal([]byte(logRow.Other), &other))
			assert.Equal(t, "upstream_error_refunded", other["billing_status"])
		})
	}
}

func TestIsClientDisconnectedForBilling_PingFailAndNormalCompletionGuard(t *testing.T) {
	// 1. PingFail is treated as client disconnect even if Request.Context() is not yet canceled.
	cLive, _ := gin.CreateTestContext(httptest.NewRecorder())
	cLive.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ssPingFail := relaycommon.NewStreamStatus()
	ssPingFail.SetEndReason(relaycommon.StreamEndReasonPingFail, errors.New("broken pipe"))
	assert.True(t, isClientDisconnectedForBilling(cLive, &relaycommon.RelayInfo{StreamStatus: ssPingFail}))

	// 2. ClientGone is treated as client disconnect.
	ssClientGone := relaycommon.NewStreamStatus()
	ssClientGone.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)
	assert.True(t, isClientDisconnectedForBilling(cLive, &relaycommon.RelayInfo{StreamStatus: ssClientGone}))

	// 3. Normal Done stream is NOT treated as disconnect even when ctx.Request.Context().Err() != nil.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	cCanceled, _ := gin.CreateTestContext(httptest.NewRecorder())
	cCanceled.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(canceledCtx)

	ssDone := relaycommon.NewStreamStatus()
	ssDone.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	assert.False(t, isClientDisconnectedForBilling(cCanceled, &relaycommon.RelayInfo{StreamStatus: ssDone}))

	// 4. Completed + EOF + !HasErrors is NOT treated as disconnect even with canceled request context.
	ssCompletedEOF := relaycommon.NewStreamStatus()
	ssCompletedEOF.MarkCompleted()
	ssCompletedEOF.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	assert.False(t, isClientDisconnectedForBilling(cCanceled, &relaycommon.RelayInfo{StreamStatus: ssCompletedEOF}))

	// 4b. Incomplete (max_output_tokens) + EOF + !HasErrors is NOT treated as disconnect even with canceled request context.
	ssIncompleteEOF := relaycommon.NewStreamStatus()
	ssIncompleteEOF.MarkIncomplete("max_output_tokens")
	ssIncompleteEOF.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	assert.False(t, isClientDisconnectedForBilling(cCanceled, &relaycommon.RelayInfo{StreamStatus: ssIncompleteEOF}))

	// 5. Completed + EOF + HasErrors falls back to ctx check (canceled -> true).
	ssCompletedWithErr := relaycommon.NewStreamStatus()
	ssCompletedWithErr.MarkCompleted()
	ssCompletedWithErr.RecordError("soft err")
	ssCompletedWithErr.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	assert.True(t, isClientDisconnectedForBilling(cCanceled, &relaycommon.RelayInfo{StreamStatus: ssCompletedWithErr}))
}

func TestSettle1RFullUpstreamCost_DisconnectExemptFromCaseD2AndPingFail(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	t.Setenv("ZZ_BILLING_DISCONNECT_GRACE_MS", "50")

	user := &model.User{Username: "u-disc-d2", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-disc-d2", Name: "tok-d2", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	// Case 1: Early disconnect with 0 output, prompt=100 (fallbackFloor=150), finalized cost="0"
	// Must be exempted from Case D2 anomaly_blocked and billed at Case C disconnect_partial (150, NOT 8000!).
	reqID1 := "req-disc-zero-cost-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID1, string(makeValidEvidenceJSON(reqID1, map[string]any{
		"cost_amount":    "0",
		"cost_finalized": true,
		"price_source":   "litellm_cost_map",
		"status":         "succeeded",
		"usage":          map[string]any{"prompt_tokens": 100, "completion_tokens": 0},
	})), 5*time.Minute).Err())

	c1, _ := gin.CreateTestContext(httptest.NewRecorder())
	c1.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c1.Set(common.RequestIdKey, reqID1)
	c1.Set("token_name", token.Name)
	c1.Set("username", user.Username)

	ss1 := relaycommon.NewStreamStatus()
	ss1.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)
	ss1.RequireTerminal()

	ri1 := &relaycommon.RelayInfo{
		RequestId:       reqID1,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ss1,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 41,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.5, CompletionRatio: 5.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c1, 8000, ri1))
	PostTextConsumeQuota(c1, ri1, &dto.Usage{PromptTokens: 100, CompletionTokens: 0}, nil)

	var log1 model.Log
	require.NoError(t, db.Where("request_id = ?", reqID1).First(&log1).Error)
	var other1 map[string]any
	require.NoError(t, common.Unmarshal([]byte(log1.Other), &other1))
	assert.Equal(t, "disconnect_partial", other1["billing_status"])
	assert.Equal(t, 150, log1.Quota)
	assert.NotEqual(t, 8000, log1.Quota, "must NOT confiscate 8k pre-consume")

	// Case 2: Early disconnect with 0 tokens (fallbackFloor=0) and finalized cost="0" -> disconnect_partial Quota=0 (NOT 8k!).
	reqID2 := "req-disc-zero-tokens-2"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID2, string(makeValidEvidenceJSON(reqID2, map[string]any{
		"cost_amount":    "0",
		"cost_finalized": true,
		"price_source":   "litellm_cost_map",
		"status":         "succeeded",
		"usage":          map[string]any{},
	})), 5*time.Minute).Err())

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c2.Set(common.RequestIdKey, reqID2)
	c2.Set("token_name", token.Name)
	c2.Set("username", user.Username)

	ss2 := relaycommon.NewStreamStatus()
	ss2.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)
	ss2.RequireTerminal()

	ri2 := &relaycommon.RelayInfo{
		RequestId:       reqID2,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ss2,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 41,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.5, CompletionRatio: 5.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c2, 8000, ri2))
	PostTextConsumeQuota(c2, ri2, &dto.Usage{PromptTokens: 0, CompletionTokens: 0}, nil)

	var log2 model.Log
	require.NoError(t, db.Where("request_id = ?", reqID2).First(&log2).Error)
	var other2 map[string]any
	require.NoError(t, common.Unmarshal([]byte(log2.Other), &other2))
	assert.Equal(t, "disconnect_partial", other2["billing_status"])
	assert.Equal(t, 0, log2.Quota)

	// Case 3: PingFail with partial output -> disconnect_partial (never upstream_error_refunded).
	reqID3 := "req-disc-pingfail-3"
	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c3.Set(common.RequestIdKey, reqID3)
	c3.Set("token_name", token.Name)
	c3.Set("username", user.Username)

	ss3 := relaycommon.NewStreamStatus()
	ss3.SetEndReason(relaycommon.StreamEndReasonPingFail, errors.New("write ping failed"))
	ss3.RequireTerminal()

	ri3 := &relaycommon.RelayInfo{
		RequestId:       reqID3,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ss3,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 41,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.0, CompletionRatio: 2.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c3, 8000, ri3))
	PostTextConsumeQuota(c3, ri3, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, nil)

	var log3 model.Log
	require.NoError(t, db.Where("request_id = ?", reqID3).First(&log3).Error)
	var other3 map[string]any
	require.NoError(t, common.Unmarshal([]byte(log3.Other), &other3))
	assert.Equal(t, "disconnect_partial", other3["billing_status"])
	assert.Equal(t, 200, log3.Quota) // 100*1 + 50*2 = 200
}

func TestSettle1RFullUpstreamCost_CompletedStreamNeverRefundedOnStaleAttempt1FailedOrPostDoneCancel(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "1000")

	user := &model.User{Username: "u-done-guard", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-done-guard", Name: "tok-done", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	// Case 1: Completed stream (Done) + canceled request context + finalized evidence -> settled (NOT disconnect_partial!).
	reqID1 := "req-done-post-cancel-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID1, string(makeValidEvidenceJSON(reqID1, map[string]any{
		"cost_amount":    "0.01",
		"cost_finalized": true,
		"price_source":   "provider_reported",
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	c1, _ := gin.CreateTestContext(httptest.NewRecorder())
	c1.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(canceledCtx)
	c1.Set(common.RequestIdKey, reqID1)
	c1.Set("token_name", token.Name)
	c1.Set("username", user.Username)

	ssDone := relaycommon.NewStreamStatus()
	ssDone.MarkCompleted()
	ssDone.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	ssDone.RequireTerminal()

	ri1 := &relaycommon.RelayInfo{
		RequestId:       reqID1,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ssDone,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 51,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.0, CompletionRatio: 1.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c1, 8000, ri1))
	PostTextConsumeQuota(c1, ri1, &dto.Usage{PromptTokens: 200, CompletionTokens: 100}, nil)

	var log1 model.Log
	require.NoError(t, db.Where("request_id = ?", reqID1).First(&log1).Error)
	var other1 map[string]any
	require.NoError(t, common.Unmarshal([]byte(log1.Other), &other1))
	assert.Equal(t, "settled", other1["billing_status"])
	assert.Equal(t, 5500, log1.Quota) // 0.01 * 1.1 * 500000

	// Case 2: Completed + EOF + !HasErrors with stale attempt-1 ev.Status=="failed" (cost_finalized=false).
	// Must NOT refund to 0 / upstream_error_refunded; enters pending_evidence with FallbackFloorQuota > 0.
	reqID2 := "req-done-stale-attempt1-nonfinal"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID2, string(makeValidEvidenceJSON(reqID2, map[string]any{
		"attempt_id":     "att-1",
		"cost_amount":    "0",
		"cost_finalized": false,
		"status":         "failed",
		"usage":          map[string]any{},
	})), 5*time.Minute).Err())

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(canceledCtx)
	c2.Set(common.RequestIdKey, reqID2)
	c2.Set("token_name", token.Name)
	c2.Set("username", user.Username)

	ssCompEOF := relaycommon.NewStreamStatus()
	ssCompEOF.MarkCompleted()
	ssCompEOF.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	ssCompEOF.RequireTerminal()

	ri2 := &relaycommon.RelayInfo{
		RequestId:       reqID2,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ssCompEOF,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 51,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.0, CompletionRatio: 2.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c2, 8000, ri2))
	PostTextConsumeQuota(c2, ri2, &dto.Usage{PromptTokens: 200, CompletionTokens: 100}, nil)

	var log2 model.Log
	require.NoError(t, db.Where("request_id = ?", reqID2).First(&log2).Error)
	var other2 map[string]any
	require.NoError(t, common.Unmarshal([]byte(log2.Other), &other2))
	assert.Equal(t, "pending_evidence", other2["billing_status"])
	assert.Equal(t, 8000, log2.Quota)

	// Verify FallbackFloorQuota was persisted on PendingBillingMeta (200*1 + 100*2 = 400).
	metaRaw, err := rdb.Get(context.Background(), BillingPendingMetaPrefix+reqID2).Result()
	require.NoError(t, err)
	var meta PendingBillingMeta
	require.NoError(t, common.Unmarshal([]byte(metaRaw), &meta))
	assert.Equal(t, 400, meta.FallbackFloorQuota)

	// Case 3: Completed stream + stale attempt-1 finalized cost="0" & status="failed" -> anomaly_blocked (NEVER refunded to 0!).
	reqID3 := "req-done-stale-attempt1-final-zero"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID3, string(makeValidEvidenceJSON(reqID3, map[string]any{
		"attempt_id":     "att-1",
		"cost_amount":    "0",
		"cost_finalized": true,
		"price_source":   "litellm_cost_map",
		"status":         "failed",
		"usage":          map[string]any{},
	})), 5*time.Minute).Err())

	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c3.Set(common.RequestIdKey, reqID3)
	c3.Set("token_name", token.Name)
	c3.Set("username", user.Username)

	ri3 := &relaycommon.RelayInfo{
		RequestId:       reqID3,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ssDone,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 51,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.0, CompletionRatio: 1.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c3, 8000, ri3))
	res3 := Settle1RFullUpstreamCost(c3, ri3, nil, 0)
	require.NotNil(t, res3)
	assert.Equal(t, "anomaly_blocked", res3.BillingStatus)
	assert.Equal(t, 8000, res3.Quota)
}

func TestProcessPendingBillingEvidenceOnce_ExpiredFallbackSettlementAndRefund(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)

	for _, tc := range []struct {
		name               string
		preConsumed        int
		fallbackFloor      int
		legacyMissingField bool
		nonFinalEvidence   bool
		wantFinalQuota     int
		wantRefund         int
	}{
		{
			name:           "fallback_zero_100pct_refund_missing_evidence",
			preConsumed:    8000,
			fallbackFloor:  0,
			wantFinalQuota: 0,
			wantRefund:     8000,
		},
		{
			name:             "partial_fallback_refunds_difference_with_nonfinal_evidence",
			preConsumed:      8000,
			fallbackFloor:    2500,
			nonFinalEvidence: true,
			wantFinalQuota:   2500,
			wantRefund:       5500,
		},
		{
			name:               "legacy_json_without_fallback_field_safely_refunds_full",
			preConsumed:        8000,
			legacyMissingField: true,
			wantFinalQuota:     0,
			wantRefund:         8000,
		},
		{
			name:           "fallback_exceeding_preconsume_clamped_to_preconsume",
			preConsumed:    8000,
			fallbackFloor:  12000,
			wantFinalQuota: 8000,
			wantRefund:     0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initialQuota := 100000
			user := &model.User{
				Username:  "u-exp-" + tc.name,
				AffCode:   "aff-e-" + tc.name,
				Quota:     initialQuota - tc.preConsumed,
				UsedQuota: tc.preConsumed,
				Status:    common.UserStatusEnabled,
			}
			require.NoError(t, db.Create(user).Error)
			token := &model.Token{
				UserId:      user.Id,
				Key:         "sk-exp-" + tc.name,
				Name:        "tok-" + tc.name,
				RemainQuota: initialQuota - tc.preConsumed,
				Status:      common.TokenStatusEnabled,
			}
			require.NoError(t, db.Create(token).Error)
			ch := &model.Channel{
				Name:      "ch-exp-" + tc.name,
				Key:       "k",
				Type:      1,
				Status:    common.ChannelStatusEnabled,
				Group:     "default",
				Models:    "gpt-5",
				UsedQuota: int64(tc.preConsumed),
			}
			require.NoError(t, db.Create(ch).Error)

			reqID := "req-expired-" + tc.name
			logRow := &model.Log{
				UserId:    user.Id,
				RequestId: reqID,
				Type:      model.LogTypeConsume,
				ChannelId: ch.Id,
				ModelName: "gpt-5",
				Quota:     tc.preConsumed,
				Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
			}
			require.NoError(t, db.Create(logRow).Error)

			expiredAt := time.Now().Add(-(BillingPendingMaxAge + 5*time.Minute)).Unix()
			if tc.legacyMissingField {
				legacyMeta := map[string]any{
					"request_id":         reqID,
					"user_id":            user.Id,
					"token_id":           token.Id,
					"channel_id":         ch.Id,
					"model_name":         "gpt-5",
					"pre_consumed_quota": tc.preConsumed,
					"markup":             1.1,
					"created_at_unix":    expiredAt,
				}
				raw, err := common.Marshal(legacyMeta)
				require.NoError(t, err)
				require.NoError(t, rdb.SAdd(context.Background(), BillingPendingSetKey, reqID).Err())
				require.NoError(t, rdb.Set(context.Background(), BillingPendingMetaPrefix+reqID, string(raw), BillingPendingTTL).Err())
			} else {
				require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
					RequestID:          reqID,
					UserID:             user.Id,
					TokenID:            token.Id,
					ChannelID:          ch.Id,
					ModelName:          "gpt-5",
					PreConsumedQuota:   tc.preConsumed,
					FallbackFloorQuota: tc.fallbackFloor,
					Markup:             1.1,
					CreatedAtUnix:      expiredAt,
				}))
			}

			if tc.nonFinalEvidence {
				require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
					"cost_amount":    "0.01",
					"cost_finalized": false,
					"status":         "failed",
				})), 5*time.Minute).Err())
			}

			processed := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
			assert.Equal(t, 1, processed)

			// Idempotent second pass: 0 processed, no double refund!
			processed2 := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
			assert.Equal(t, 0, processed2)

			var reloadedUser model.User
			require.NoError(t, db.First(&reloadedUser, user.Id).Error)
			assert.Equal(t, initialQuota-tc.wantFinalQuota, reloadedUser.Quota)
			assert.Equal(t, tc.wantFinalQuota, reloadedUser.UsedQuota)

			var reloadedToken model.Token
			require.NoError(t, db.First(&reloadedToken, token.Id).Error)
			assert.Equal(t, initialQuota-tc.wantFinalQuota, reloadedToken.RemainQuota)

			var reloadedChannel model.Channel
			require.NoError(t, db.First(&reloadedChannel, ch.Id).Error)
			assert.Equal(t, int64(tc.wantFinalQuota), reloadedChannel.UsedQuota)

			// Pending entry removed from Redis.
			isMember, err := rdb.SIsMember(context.Background(), BillingPendingSetKey, reqID).Result()
			require.NoError(t, err)
			assert.False(t, isMember)

			// Consume log updated in-place.
			var updatedLog model.Log
			require.NoError(t, db.Where("request_id = ?", reqID).First(&updatedLog).Error)
			assert.Equal(t, tc.wantFinalQuota, updatedLog.Quota)
			var other map[string]any
			require.NoError(t, common.Unmarshal([]byte(updatedLog.Other), &other))
			assert.Equal(t, "expired_fallback_settled", other["billing_status"])
			assert.Equal(t, "local_fallback", other["billing_price_source"])
			assert.Equal(t, float64(tc.wantFinalQuota), other["fallback_floor_quota"])
		})
	}
}

func TestDecideRelayRetry_ForbidsRetryWhenWriterAlreadyWritten(t *testing.T) {
	retryableErrs := []*types.NewAPIError{
		types.NewOpenAIError(errors.New("rate limited"), types.ErrorCodeBadResponseStatusCode, http.StatusTooManyRequests),
		types.NewOpenAIError(errors.New("upstream 500"), types.ErrorCodeBadResponseStatusCode, http.StatusInternalServerError),
		types.NewError(errors.New("no channel key"), types.ErrorCodeChannelNoAvailableKey),
	}

	for _, apiErr := range retryableErrs {
		// Before any response bytes are written: retry is allowed.
		cFresh, _ := gin.CreateTestContext(httptest.NewRecorder())
		cFresh.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		assert.Equal(t, "retry", DecideRelayRetry(cFresh, apiErr, 3).Action)
		assert.True(t, ShouldRetryRelayError(cFresh, apiErr, 3))

		// Once response bytes have been written to the client: retry MUST be blocked.
		cWritten, _ := gin.CreateTestContext(httptest.NewRecorder())
		cWritten.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		_, err := cWritten.Writer.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
		require.NoError(t, err)
		require.True(t, cWritten.Writer.Written())

		decision := DecideRelayRetry(cWritten, apiErr, 3)
		assert.Equal(t, PolicyDecision{Action: "stop", Reason: "response_already_written", Source: "system"}, decision)
		assert.False(t, ShouldRetryRelayError(cWritten, apiErr, 3))
	}
}

func TestProcessPendingBillingEvidenceOnce_ReleasesIdempotencyLockOnTransientDBFailureAndRetries(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)

	initialQuota := 100000
	preConsumed := 8000
	fallbackFloor := 2500
	user := &model.User{
		Username:  "u-transient-db",
		AffCode:   "aff-transient-db",
		Quota:     initialQuota - preConsumed,
		UsedQuota: preConsumed,
		Status:    common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-transient-db",
		Name:        "tok-transient-db",
		RemainQuota: initialQuota - preConsumed,
		Status:      common.TokenStatusEnabled,
	}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{
		Name:      "ch-transient-db",
		Key:       "k",
		Type:      1,
		Status:    common.ChannelStatusEnabled,
		Group:     "default",
		Models:    "gpt-5",
		UsedQuota: int64(preConsumed),
	}
	require.NoError(t, db.Create(ch).Error)

	reqID := "req-expired-transient-db-1"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)

	expiredAt := time.Now().Add(-(BillingPendingMaxAge + 5*time.Minute)).Unix()
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:          reqID,
		UserID:             user.Id,
		TokenID:            token.Id,
		ChannelID:          ch.Id,
		ModelName:          "gpt-5",
		PreConsumedQuota:   preConsumed,
		FallbackFloorQuota: fallbackFloor,
		Markup:             1.1,
		CreatedAtUnix:      expiredAt,
	}))

	// 1. Simulate a transient DB failure on the first tick using a broken DB handle.
	brokenDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	brokenSQLDB, err := brokenDB.DB()
	require.NoError(t, err)
	require.NoError(t, brokenSQLDB.Close())

	savedDB := model.DB
	model.DB = brokenDB
	processedFail := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
	model.DB = savedDB

	assert.Equal(t, 0, processedFail, "failed DB delta must not mark entry as processed")

	// Pending entry MUST still be present and idempotency key MUST have been released.
	isMember, err := rdb.SIsMember(context.Background(), BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.True(t, isMember, "pending entry must remain queued for retry")
	exists, err := rdb.Exists(context.Background(), BillingSettledKeyPrefix+reqID).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(0), exists, "idempotency key must be released on transient DB error")

	// 2. Second tick with healthy DB succeeds and refunds PreConsumedQuota - FallbackFloorQuota (5500).
	processedOK := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
	assert.Equal(t, 1, processedOK)

	var reloadedUser model.User
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, initialQuota-fallbackFloor, reloadedUser.Quota)
	assert.Equal(t, fallbackFloor, reloadedUser.UsedQuota)

	var reloadedToken model.Token
	require.NoError(t, db.First(&reloadedToken, token.Id).Error)
	assert.Equal(t, initialQuota-fallbackFloor, reloadedToken.RemainQuota)

	// 3. Third tick is strictly idempotent (no double refund).
	processedAgain := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
	assert.Equal(t, 0, processedAgain)
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, initialQuota-fallbackFloor, reloadedUser.Quota)
}

func TestProcessPendingBillingEvidenceOnce_BlocksStaleLateZeroCostFailedEvidence(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)

	preConsumed := 8000
	user := &model.User{Username: "u-late-fail", AffCode: "aff-late-fail", Quota: 92000, UsedQuota: preConsumed, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-late-fail", Name: "tok-late-fail", RemainQuota: 92000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-late-zero-failed-1"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: 7,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)

	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:          reqID,
		UserID:             user.Id,
		TokenID:            token.Id,
		ChannelID:          7,
		ModelName:          "gpt-5",
		PreConsumedQuota:   preConsumed,
		FallbackFloorQuota: 500,
		Markup:             1.1,
	}))
	// Stale attempt-1 finalized zero-cost "failed" evidence arrives late.
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"attempt_id":     "att-1",
		"cost_amount":    "0",
		"cost_finalized": true,
		"price_source":   "litellm_cost_map",
		"status":         "failed",
		"usage":          map[string]any{},
	})), 5*time.Minute).Err())

	processed := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
	assert.Equal(t, 1, processed)

	// Must mark anomaly_blocked and keep PreConsumedQuota (never free-pass refund to 0).
	var updatedLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&updatedLog).Error)
	assert.Equal(t, preConsumed, updatedLog.Quota)
	var other map[string]any
	require.NoError(t, common.Unmarshal([]byte(updatedLog.Other), &other))
	assert.Equal(t, "anomaly_blocked", other["billing_status"])
}

func TestPostAudioConsumeQuota_UpstreamStreamFailureReleasesPreConsume(t *testing.T) {
	db, _, _ := setup1RTestDBAndRedis(t)
	user := &model.User{Username: "u-audio-fail", AffCode: "aff-audio-fail", Quota: 50000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-audio-fail", Name: "tok-audio-fail", RemainQuota: 50000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-audio-stream-fail-1"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ss := relaycommon.NewStreamStatus()
	ss.MarkFailed("server_error", "api_error", 500)
	ss.SetEndReason(relaycommon.StreamEndReasonEOF, nil)
	ss.RequireTerminal()

	ri := &relaycommon.RelayInfo{
		RequestId:       reqID,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-4o-audio-preview",
		UsingGroup:      "default",
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RelayMode:       relayconstant.RelayModeResponses,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ss,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 31},
		PriceData: roottypes.PriceData{
			ModelRatio: 1.5, CompletionRatio: 3.0,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c, 5000, ri))
	PostAudioConsumeQuota(c, ri, &dto.Usage{PromptTokens: 200, CompletionTokens: 100, TotalTokens: 300}, nil)

	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, 50000, gotUser.Quota)
	assert.Equal(t, 0, gotUser.UsedQuota)
	var gotToken model.Token
	require.NoError(t, db.First(&gotToken, token.Id).Error)
	assert.Equal(t, 50000, gotToken.RemainQuota)
	var gotLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&gotLog).Error)
	assert.Equal(t, 0, gotLog.Quota)
	var other map[string]any
	require.NoError(t, common.Unmarshal([]byte(gotLog.Other), &other))
	assert.Equal(t, "upstream_error_refunded", other["billing_status"])
}
