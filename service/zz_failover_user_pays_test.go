package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	roottypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateBillingEvidence_FailoverOptionalFieldsAndRejectsUnknown(t *testing.T) {
	validFailover := makeValidEvidenceJSON("req-fo-schema", map[string]any{
		"status":                "failed",
		"cost_finalized":        true,
		"cost_amount":           "0.015",
		"price_source":          "estimated_partial",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         3,
		"attempt_costs_breakdown": []map[string]any{
			{"attempt_idx": 1, "dep_id": "dep-1", "cost_usd": "0.004", "cost_source": "estimated_partial"},
			{"attempt_idx": 2, "dep_id": "dep-2", "cost_usd": "0.005", "cost_source": "estimated_partial"},
			{"attempt_idx": 3, "dep_id": "dep-3", "cost_usd": "0.006", "cost_source": "estimated_partial"},
		},
	})
	ev, err := ValidateBillingEvidence(validFailover, "req-fo-schema")
	require.NoError(t, err)
	assert.Equal(t, FailoverBillingModeUserPays, ev.FailoverBillingMode)
	assert.Equal(t, 3, ev.AttemptCount)
	assert.Len(t, ev.AttemptCostsBreakdown, 3)
	assert.True(t, ev.CostDecimal.Equal(decimal.RequireFromString("0.015")))

	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-fo-bad-mode", map[string]any{
		"failover_billing_mode": "platform_absorbs",
	}), "req-fo-bad-mode")
	require.Error(t, err)

	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-fo-bad-cnt", map[string]any{
		"attempt_count": 0,
	}), "req-fo-bad-cnt")
	require.Error(t, err)

	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-fo-extra", map[string]any{
		"unknown_extra": 123,
	}), "req-fo-extra")
	require.Error(t, err)

	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-fo-apibase", map[string]any{
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_costs_breakdown": []map[string]any{
			{"dep_id": "dep-1", "api_base": "https://secret.invalid"},
		},
	}), "req-fo-apibase")
	require.Error(t, err)
}

func make1RFailoverRelayInfo(reqID string, user *model.User, token *model.Token, ss *relaycommon.StreamStatus) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RequestId:       reqID,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5.4-quality",
		UsingGroup:      "route-quality",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		StreamStatus:    ss,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 42,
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
}

func TestPostTextConsumeQuota_FailoverSucceededCumulativeUserPays(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	user := &model.User{Username: "u-fo-ok", AffCode: "aff-fo-ok", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-fo-ok", Name: "tok-fo-ok", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-fo-succeeded-1"
	// C1 ($0.002) + C2 ($0.003) = $0.005; * 1.1 * 500000 = 2750 quota
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"status":                "succeeded",
		"cost_finalized":        true,
		"cost_amount":           "0.005",
		"price_source":          "estimated_partial",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         2,
		"attempt_costs_breakdown": []map[string]any{
			{"attempt_idx": 1, "dep_id": "dep-1", "cost_usd": "0.002", "cost_source": "estimated_partial"},
			{"attempt_idx": 2, "dep_id": "dep-2", "cost_usd": "0.003", "cost_source": "litellm_cost_map"},
		},
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ss := relaycommon.NewStreamStatus()
	ss.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	ss.RequireTerminal()

	ri := make1RFailoverRelayInfo(reqID, user, token, ss)
	require.Nil(t, PreConsumeBilling(c, 8000, ri))
	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 200, CompletionTokens: 80}, nil)

	var reloaded model.User
	require.NoError(t, db.First(&reloaded, user.Id).Error)
	assert.Equal(t, 100000-2750, reloaded.Quota)
	assert.Equal(t, 2750, reloaded.UsedQuota)

	var logRow model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
	assert.Equal(t, 2750, logRow.Quota)
	var other map[string]any
	require.NoError(t, json.Unmarshal([]byte(logRow.Other), &other))
	assert.Equal(t, "settled", other["billing_status"])
	assert.Equal(t, FailoverBillingModeUserPays, other["failover_billing_mode"])
	assert.Equal(t, float64(2), other["attempt_count"])
}

func TestPostTextConsumeQuota_FailoverExhaustedWithOutputUserBilled(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	user := &model.User{Username: "u-fo-exh", AffCode: "aff-fo-exh", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-fo-exh", Name: "tok-fo-exh", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-fo-exhausted-1"
	// C1 ($0.001) + C2 ($0.002) + C3 ($0.003) = $0.006; * 1.1 * 500000 = 3300 quota
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"status":                "failed",
		"cost_finalized":        true,
		"cost_amount":           "0.006",
		"price_source":          "estimated_partial",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         3,
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ss := relaycommon.NewStreamStatus()
	ss.MarkFailed("quality_stream_failover_exhausted", "quality_stream_failover_exhausted", 504)
	ss.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
	ss.RequireTerminal()

	ri := make1RFailoverRelayInfo(reqID, user, token, ss)
	require.Nil(t, PreConsumeBilling(c, 8000, ri))
	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 300, CompletionTokens: 90}, nil)

	var reloaded model.User
	require.NoError(t, db.First(&reloaded, user.Id).Error)
	// Preconsumed 8000, refunded 4700 -> net deducted 3300
	assert.Equal(t, 100000-3300, reloaded.Quota)
	assert.Equal(t, 3300, reloaded.UsedQuota)

	var reloadedTok model.Token
	require.NoError(t, db.First(&reloadedTok, token.Id).Error)
	assert.Equal(t, 100000-3300, reloadedTok.RemainQuota)

	isPending, err := rdb.SIsMember(context.Background(), BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.False(t, isPending)

	var logRow model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
	assert.Equal(t, 3300, logRow.Quota)
	var other map[string]any
	require.NoError(t, json.Unmarshal([]byte(logRow.Other), &other))
	assert.Equal(t, "failover_exhausted_user_billed", other["billing_status"])
	assert.Equal(t, FailoverBillingModeUserPays, other["failover_billing_mode"])
	assert.Equal(t, float64(3), other["attempt_count"])
}

func TestPostTextConsumeQuota_FailoverExhaustedZeroOutputRefunds100Percent(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	user := &model.User{Username: "u-fo-zero", AffCode: "aff-fo-zero", Quota: 50000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-fo-zero", Name: "tok-fo-zero", RemainQuota: 50000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-fo-zero-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"status":                "failed",
		"cost_finalized":        false,
		"cost_amount":           "0",
		"price_source":          "unknown",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         3,
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ss := relaycommon.NewStreamStatus()
	ss.MarkFailed("quality_stream_failover_exhausted", "quality_stream_failover_exhausted", 504)
	ss.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
	ss.RequireTerminal()

	ri := make1RFailoverRelayInfo(reqID, user, token, ss)
	require.Nil(t, PreConsumeBilling(c, 8000, ri))
	PostTextConsumeQuota(c, ri, &dto.Usage{}, nil)

	var reloaded model.User
	require.NoError(t, db.First(&reloaded, user.Id).Error)
	assert.Equal(t, 50000, reloaded.Quota)
	assert.Equal(t, 0, reloaded.UsedQuota)

	var logRow model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
	assert.Equal(t, 0, logRow.Quota)
	var other map[string]any
	require.NoError(t, json.Unmarshal([]byte(logRow.Other), &other))
	assert.Equal(t, "upstream_error_refunded", other["billing_status"])
}

func TestPostTextConsumeQuota_OverPreConsumeDeficitAndFollowupBlocked(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	// User has 10000 quota, pre-consumes 8000, cumulative actual cost = $0.025 -> 0.025 * 1.1 * 500000 = 13750 quota
	user := &model.User{Username: "u-fo-over", AffCode: "aff-fo-over", Quota: 10000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-fo-over", Name: "tok-fo-over", RemainQuota: 10000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-fo-over-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"status":                "failed",
		"cost_finalized":        true,
		"cost_amount":           "0.025",
		"price_source":          "estimated_partial",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         3,
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ss := relaycommon.NewStreamStatus()
	ss.MarkFailed("quality_stream_failover_exhausted", "quality_stream_failover_exhausted", 504)
	ss.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
	ss.RequireTerminal()

	ri := make1RFailoverRelayInfo(reqID, user, token, ss)
	require.Nil(t, PreConsumeBilling(c, 8000, ri))
	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 2000, CompletionTokens: 400}, nil)

	var reloaded model.User
	require.NoError(t, db.First(&reloaded, user.Id).Error)
	assert.Equal(t, 10000-13750, reloaded.Quota)
	assert.Equal(t, 13750, reloaded.UsedQuota)

	isPending, err := rdb.SIsMember(context.Background(), BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.False(t, isPending)

	var logRow model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
	assert.Equal(t, 13750, logRow.Quota)
	var other map[string]any
	require.NoError(t, json.Unmarshal([]byte(logRow.Other), &other))
	assert.Equal(t, "failover_exhausted_user_billed", other["billing_status"])
	assert.Equal(t, float64(5750), other["over_preconsume_delta"])

	// Subsequent request while quota <= 0 must be blocked with insufficient user quota.
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ri2 := make1RFailoverRelayInfo("req-fo-next-blocked", user, token, nil)
	ri2.UserSetting.BillingPreference = "wallet_only"
	_, apiErr := NewBillingSession(c2, ri2, 8000)
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
}

func TestRetailMarkupOnePointZero_ExactSettlementForNormalAndFailoverUserPays(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)

	// Verify 1.0 is accepted (not treated as unset/invalid -> no fallback to 1.1)
	t.Setenv("GATEWAY_SYNC_UPSTREAM_MARKUP", "1.75")
	t.Setenv("ZZ_DEFAULT_RETAIL_MARKUP", "1.0")
	t.Setenv("ZZ_RETAIL_MARKUP", "")
	assert.InDelta(t, 1.0, GetDefaultRetailMarkup(), 1e-9)

	t.Setenv("ZZ_RETAIL_MARKUP", "1.0")
	t.Setenv("ZZ_DEFAULT_RETAIL_MARKUP", "1.5")
	assert.InDelta(t, 1.0, GetDefaultRetailMarkup(), 1e-9)

	user := &model.User{Username: "u-markup-1x", AffCode: "aff-m1x", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-markup-1x", Name: "tok-m1x", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	// 1. Normal 1R-Full settlement with channel UpstreamCostMarkup=0 (reads ZZ_RETAIL_MARKUP=1.0)
	// Cost $0.010 * 1.0 * 500000 = 5000 quota (NOT 5500!)
	reqNormal := "req-1x-normal"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqNormal, string(makeValidEvidenceJSON(reqNormal, map[string]any{
		"status":         "succeeded",
		"cost_finalized": true,
		"cost_amount":    "0.010",
		"price_source":   "litellm_cost_map",
	})), 5*time.Minute).Err())

	c1, _ := gin.CreateTestContext(httptest.NewRecorder())
	c1.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c1.Set(common.RequestIdKey, reqNormal)
	c1.Set("token_name", token.Name)
	c1.Set("username", user.Username)

	ssDone := relaycommon.NewStreamStatus()
	ssDone.SetEndReason(relaycommon.StreamEndReasonDone, nil)
	ssDone.RequireTerminal()

	ri1 := make1RFailoverRelayInfo(reqNormal, user, token, ssDone)
	ri1.ChannelSetting.UpstreamCostMarkup = 0
	require.Nil(t, PreConsumeBilling(c1, 8000, ri1))
	PostTextConsumeQuota(c1, ri1, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, nil)

	var log1 model.Log
	require.NoError(t, db.Where("request_id = ?", reqNormal).First(&log1).Error)
	assert.Equal(t, 5000, log1.Quota)
	var other1 map[string]any
	require.NoError(t, json.Unmarshal([]byte(log1.Other), &other1))
	assert.Equal(t, "settled", other1["billing_status"])
	assert.InDelta(t, 1.0, other1["upstream_markup"], 1e-9)

	// 2. REV-01 user_pays_cumulative failover exhausted with ZZ_RETAIL_MARKUP=1.0
	// Cost $0.006 * 1.0 * 500000 = 3000 quota (NOT 3300!)
	reqFailover := "req-1x-failover"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqFailover, string(makeValidEvidenceJSON(reqFailover, map[string]any{
		"status":                "failed",
		"cost_finalized":        true,
		"cost_amount":           "0.006",
		"price_source":          "estimated_partial",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         3,
	})), 5*time.Minute).Err())

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c2.Set(common.RequestIdKey, reqFailover)
	c2.Set("token_name", token.Name)
	c2.Set("username", user.Username)

	ssFail := relaycommon.NewStreamStatus()
	ssFail.MarkFailed("quality_stream_failover_exhausted", "quality_stream_failover_exhausted", 504)
	ssFail.SetEndReason(relaycommon.StreamEndReasonHandlerStop, nil)
	ssFail.RequireTerminal()

	ri2 := make1RFailoverRelayInfo(reqFailover, user, token, ssFail)
	ri2.ChannelSetting.UpstreamCostMarkup = 0
	require.Nil(t, PreConsumeBilling(c2, 8000, ri2))
	PostTextConsumeQuota(c2, ri2, &dto.Usage{PromptTokens: 200, CompletionTokens: 60}, nil)

	var log2 model.Log
	require.NoError(t, db.Where("request_id = ?", reqFailover).First(&log2).Error)
	assert.Equal(t, 3000, log2.Quota)
	var other2 map[string]any
	require.NoError(t, json.Unmarshal([]byte(log2.Other), &other2))
	assert.Equal(t, "failover_exhausted_user_billed", other2["billing_status"])
	assert.InDelta(t, 1.0, other2["upstream_markup"], 1e-9)

	// 3. Pending compensator late failover_exhausted_user_billed settlement with ZZ_RETAIL_MARKUP=1.0
	// Cost $0.012 * 1.0 * 500000 = 6000 quota (NOT 6600!)
	reqPendingFO := "req-1x-pending-fo"
	require.NoError(t, db.Model(user).Update("quota", 100000-8000-8000).Error)
	require.NoError(t, db.Model(token).Update("remain_quota", 100000-8000-8000).Error)
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqPendingFO,
		Type:      model.LogTypeConsume,
		ChannelId: 42,
		ModelName: "gpt-5.4-quality",
		Quota:     8000,
		Other:     `{"billing_status":"pending_evidence"}`,
	}).Error)
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqPendingFO,
		UserID:           user.Id,
		TokenID:          token.Id,
		Username:         user.Username,
		Group:            "route-quality",
		ChannelID:        42,
		ModelName:        "gpt-5.4-quality",
		PreConsumedQuota: 8000,
		Markup:           0, // resolves via GetDefaultRetailMarkup() -> 1.0
		CreatedAtUnix:    time.Now().Unix(),
	}))
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqPendingFO, string(makeValidEvidenceJSON(reqPendingFO, map[string]any{
		"status":                "failed",
		"cost_finalized":        true,
		"cost_amount":           "0.012",
		"price_source":          "estimated_partial",
		"failover_billing_mode": FailoverBillingModeUserPays,
		"attempt_count":         2,
	})), 5*time.Minute).Err())

	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(context.Background(), rdb))
	var log3 model.Log
	require.NoError(t, db.Where("request_id = ?", reqPendingFO).First(&log3).Error)
	assert.Equal(t, 6000, log3.Quota)
	var other3 map[string]any
	require.NoError(t, json.Unmarshal([]byte(log3.Other), &other3))
	assert.Equal(t, "failover_exhausted_user_billed", other3["billing_status"])
	assert.Equal(t, FailoverBillingModeUserPays, other3["failover_billing_mode"])
	assert.Equal(t, float64(2), other3["attempt_count"])
	assert.InDelta(t, 1.0, other3["upstream_markup"], 1e-9)
}
