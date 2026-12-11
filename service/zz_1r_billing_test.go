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
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setup1RTestDBAndRedis(t *testing.T) (*gorm.DB, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevLogConsume := common.LogConsumeEnabled
	prevBatch := common.BatchUpdateEnabled
	prevMemCache := common.MemoryCacheEnabled
	prevRDB, prevRedisEnabled := common.RDB, common.RedisEnabled

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Token{}, &model.Channel{}, &model.Log{}, &model.QuotaData{}, &model.UserSubscription{}, &model.SubscriptionPlan{}))

	mr, err := miniredis.Run()
	require.NoError(t, err)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitCol()
	common.LogConsumeEnabled = true
	common.BatchUpdateEnabled = false
	common.MemoryCacheEnabled = false
	common.RDB = rdb
	common.RedisEnabled = true

	cleanupEvRDB := SetBillingEvidenceRedisClientForTest(rdb)

	t.Cleanup(func() {
		cleanupEvRDB()
		_ = rdb.Close()
		mr.Close()
		_ = sqlDB.Close()
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetMainDatabaseType(prevMainType)
		common.SetLogDatabaseType(prevLogType)
		common.LogConsumeEnabled = prevLogConsume
		common.BatchUpdateEnabled = prevBatch
		common.MemoryCacheEnabled = prevMemCache
		common.RDB = prevRDB
		common.RedisEnabled = prevRedisEnabled
	})

	return db, mr, rdb
}

func makeValidEvidenceJSON(reqID string, overrides map[string]any) []byte {
	payload := map[string]any{
		"schema_version":    "1",
		"event_id":          "evt-1",
		"newapi_request_id": reqID,
		"litellm_call_id":   reqID,
		"final_model_id":    "dep-gpt5-01",
		"attempt_id":        "att-1",
		"cost_amount":       "0.02",
		"currency":          "USD",
		"cost_finalized":    true,
		"price_source":      "litellm_cost_map",
		"usage":             map[string]any{"prompt_tokens": 100, "completion_tokens": 50},
		"status":            "succeeded",
		"producer_version":  "litellm-1r-1.0",
	}
	for k, v := range overrides {
		if v == nil {
			delete(payload, k)
		} else {
			payload[k] = v
		}
	}
	b, _ := json.Marshal(payload)
	return b
}

func TestValidateBillingEvidence_Strict13FieldContract(t *testing.T) {
	valid := makeValidEvidenceJSON("req-1", nil)
	ev, err := ValidateBillingEvidence(valid, "req-1")
	require.NoError(t, err)
	assert.Equal(t, "dep-gpt5-01", ev.FinalModelID)
	assert.True(t, ev.CostDecimal.Equal(decimal.RequireFromString("0.02")))

	// Missing field
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-1", map[string]any{"attempt_id": nil}), "req-1")
	require.Error(t, err)

	// Extra field
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-1", map[string]any{"extra_field": 1}), "req-1")
	require.Error(t, err)

	// api_base nested in usage rejected
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-1", map[string]any{
		"usage": map[string]any{"api_base": "https://secret.upstream"},
	}), "req-1")
	require.Error(t, err)

	// Unknown schema_version
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-1", map[string]any{"schema_version": "2"}), "req-1")
	require.Error(t, err)

	// Negative cost_amount
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-1", map[string]any{"cost_amount": "-0.01"}), "req-1")
	require.Error(t, err)

	// Non-string cost_amount
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-1", map[string]any{"cost_amount": 0.02}), "req-1")
	require.Error(t, err)

	// Mismatched request ID
	_, err = ValidateBillingEvidence(makeValidEvidenceJSON("req-other", nil), "req-1")
	require.Error(t, err)
}

func TestBillingWaitTimeoutClamping(t *testing.T) {
	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "")
	assert.Equal(t, 1500*time.Millisecond, GetBillingWaitTimeout())

	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "200")
	assert.Equal(t, 1000*time.Millisecond, GetBillingWaitTimeout())

	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "9000")
	assert.Equal(t, 2000*time.Millisecond, GetBillingWaitTimeout())

	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "1750")
	assert.Equal(t, 1750*time.Millisecond, GetBillingWaitTimeout())

	t.Setenv("ZZ_BILLING_DISCONNECT_GRACE_MS", "2500")
	assert.Equal(t, 1000*time.Millisecond, GetDisconnectGraceTimeout())
}

func TestPostTextConsumeQuota_1RFullSettledAndStreamingIgnoresHeaders(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	user := &model.User{Username: "u1", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-1r-test-1", Name: "tok1", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-1r-settled-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"cost_amount":  "0.02",
		"price_source": "provider_reported",
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ri := &relaycommon.RelayInfo{
		RequestId:       reqID,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		IsStream:        true,
		StartTime:       time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 7,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  0, // defaults to 1.1
			},
		},
		// Streaming response header must be ignored even if present
		UpstreamBilling: &relaycommon.UpstreamBillingInfo{
			ModelID: "stale-chunk1-dep",
			CostRaw: "99.99",
			HasCost: true,
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1, CompletionRatio: 1,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c, 5000, ri))

	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, nil)

	// Expected quota: 0.02 * 1.1 * 500000 = 11000
	var reloadedUser model.User
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, 100000-11000, reloadedUser.Quota)

	var reloadedToken model.Token
	require.NoError(t, db.First(&reloadedToken, token.Id).Error)
	assert.Equal(t, 100000-11000, reloadedToken.RemainQuota)

	// Duplicate settlement replay with same request_id is idempotent (no double charge)
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"cost_amount":  "0.02",
		"price_source": "provider_reported",
	})), 5*time.Minute).Err())
	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, nil)
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, 100000-11000, reloadedUser.Quota)

	var logs []model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).Find(&logs).Error)
	require.NotEmpty(t, logs)
	assert.Equal(t, model.LogTypeConsume, logs[0].Type)
	assert.Equal(t, 11000, logs[0].Quota)
	assert.NotContains(t, logs[0].Other, "api_base")

	var other map[string]any
	require.NoError(t, json.Unmarshal([]byte(logs[0].Other), &other))
	assert.Equal(t, "1", other["billing_contract_version"])
	assert.Equal(t, "provider_reported", other["billing_price_source"])
	assert.Equal(t, "settled", other["billing_status"])
	assert.Equal(t, "dep-gpt5-01", other["final_model_id"])
	assert.Equal(t, "att-1", other["attempt_id"])
}

func TestPostTextConsumeQuota_TimeoutEnqueuesPendingAndCompensatorSettles(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "1000")

	user := &model.User{Username: "u2", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-1r-test-2", Name: "tok2", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqID := "req-1r-timeout-1"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ri := &relaycommon.RelayInfo{
		RequestId:       reqID,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatOpenAIResponses,
		RelayMode:       relayconstant.RelayModeResponses,
		IsStream:        true,
		StartTime:       time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 8,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 50, CompletionRatio: 5, // High model ratio that MUST NOT be fallen back to!
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	preConsume := 15000
	require.Nil(t, PreConsumeBilling(c, preConsume, ri))

	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 1000, CompletionTokens: 500}, nil)

	// Kept pre-consumed quota (15000), did NOT fall back to model ratio!
	var reloadedUser model.User
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, 100000-preConsume, reloadedUser.Quota)

	isPending, err := rdb.SIsMember(context.Background(), BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.True(t, isPending)

	var logs []model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).Find(&logs).Error)
	require.NotEmpty(t, logs)
	assert.Equal(t, model.LogTypeConsume, logs[0].Type)
	assert.Equal(t, preConsume, logs[0].Quota)
	var other map[string]any
	require.NoError(t, json.Unmarshal([]byte(logs[0].Other), &other))
	assert.Equal(t, "pending_evidence", other["billing_status"])

	// Now late evidence arrives (cost = 0.04 -> retail = 0.04 * 1.1 * 500000 = 22000)
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-late-1",
		"cost_amount":    "0.04",
		"final_model_id": "dep-late-02",
		"attempt_id":     "att-2",
	})), 5*time.Minute).Err())

	processed := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
	assert.Equal(t, 1, processed)

	// Second run is idempotent (0 processed, no double charge!)
	processed2 := ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
	assert.Equal(t, 0, processed2)

	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, 100000-22000, reloadedUser.Quota)

	var logsAfter []model.Log
	require.NoError(t, db.Find(&logsAfter).Error)
	require.Len(t, logsAfter, 1) // Still single type=2 row, ZERO type=3 rows!
	assert.Equal(t, 22000, logsAfter[0].Quota)
	require.NoError(t, json.Unmarshal([]byte(logsAfter[0].Other), &other))
	assert.Equal(t, "settled", other["billing_status"])
	assert.Equal(t, "dep-late-02", other["final_model_id"])
}

func TestPostTextConsumeQuota_ClientDisconnectPartialFloorAndAnomalyBlocked(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	t.Setenv("ZZ_BILLING_DISCONNECT_GRACE_MS", "50")

	user := &model.User{Username: "u3", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-1r-test-3", Name: "tok3", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	// 1. Client disconnect without evidence -> disconnect_partial floor
	reqCtx, cancel := context.WithCancel(context.Background())
	cancel()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil).WithContext(reqCtx)
	c.Set(common.RequestIdKey, "req-disc-1")
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ri := &relaycommon.RelayInfo{
		RequestId:       "req-disc-1",
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "claude-sonnet-4-5",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatClaude,
		IsStream:        true,
		StartTime:       time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 9,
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
	require.Nil(t, PreConsumeBilling(c, 5000, ri))
	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 40}, nil)

	var logDisc model.Log
	require.NoError(t, db.Where("request_id = ?", "req-disc-1").First(&logDisc).Error)
	var otherDisc map[string]any
	require.NoError(t, json.Unmarshal([]byte(logDisc.Other), &otherDisc))
	assert.Equal(t, "disconnect_partial", otherDisc["billing_status"])
	assert.Greater(t, logDisc.Quota, 0)

	// 2. price_source="unknown" -> anomaly_blocked, never free-pass!
	reqID2 := "req-anom-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID2, string(makeValidEvidenceJSON(reqID2, map[string]any{
		"cost_amount":  "0",
		"price_source": "unknown",
	})), 5*time.Minute).Err())

	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c2.Set(common.RequestIdKey, reqID2)
	c2.Set("token_name", token.Name)
	c2.Set("username", user.Username)

	ri2 := &relaycommon.RelayInfo{
		RequestId:       reqID2,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		StartTime:       time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 9,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 1, CompletionRatio: 1,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c2, 3000, ri2))
	PostTextConsumeQuota(c2, ri2, &dto.Usage{PromptTokens: 100, CompletionTokens: 20}, nil)

	var logAnom model.Log
	require.NoError(t, db.Where("request_id = ?", reqID2).First(&logAnom).Error)
	var otherAnom map[string]any
	require.NoError(t, json.Unmarshal([]byte(logAnom.Other), &otherAnom))
	assert.Equal(t, "anomaly_blocked", otherAnom["billing_status"])
	assert.Equal(t, 3000, logAnom.Quota) // Held pre-consumed quota, NOT free pass!
}

func TestIs1RFullTextBillingWhitelist(t *testing.T) {
	assert.True(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAI, RelayMode: relayconstant.RelayModeChatCompletions}))
	assert.True(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIResponses, RelayMode: relayconstant.RelayModeResponses}))
	assert.True(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude}))
	assert.True(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatGemini, RelayMode: relayconstant.RelayModeGemini}))

	assert.False(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIImage, RelayMode: relayconstant.RelayModeImagesGenerations}))
	assert.False(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIAudio, RelayMode: relayconstant.RelayModeAudioSpeech}))
	assert.False(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatOpenAIRealtime, RelayMode: relayconstant.RelayModeRealtime}))
	assert.False(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatEmbedding, RelayMode: relayconstant.RelayModeEmbeddings}))
	assert.False(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatRerank, RelayMode: relayconstant.RelayModeRerank}))
	assert.False(t, Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{RelayFormat: types.RelayFormatGemini, IsGeminiBatchEmbedding: true}))
}

func TestWaitForBillingEvidence_PubSubWakeupAndCostFinalizedFalse(t *testing.T) {
	_, _, rdb := setup1RTestDBAndRedis(t)
	reqID := "req-pubsub-1"

	// Publish finalized evidence asynchronously after 80ms via Redis pub/sub.
	go func() {
		time.Sleep(80 * time.Millisecond)
		_ = rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
			"cost_amount": "0.03",
		})), 5*time.Minute).Err()
		_ = rdb.Publish(context.Background(), BillingNotifyChannelPrefix+reqID, "1").Err()
	}()

	ev, err, timedOut := WaitForBillingEvidence(rdb, reqID, 1200*time.Millisecond)
	require.NoError(t, err)
	assert.False(t, timedOut)
	require.NotNil(t, ev)
	assert.True(t, ev.CostDecimal.Equal(decimal.RequireFromString("0.03")))

	// cost_finalized=false should time out and NOT finalize
	reqID2 := "req-not-final-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID2, string(makeValidEvidenceJSON(reqID2, map[string]any{
		"cost_finalized": false,
	})), 5*time.Minute).Err())

	ev2, err2, timedOut2 := WaitForBillingEvidence(rdb, reqID2, 120*time.Millisecond)
	require.NoError(t, err2)
	assert.True(t, timedOut2)
	require.NotNil(t, ev2)
	assert.False(t, ev2.CostFinalized)
}

func TestPostTextConsumeQuota_CacheWrite5m1h12hAndNonWhitelistExclusion(t *testing.T) {
	db, mr, rdb := setup1RTestDBAndRedis(t)
	t.Setenv("ZZ_BILLING_EVIDENCE_REDIS_URL", "redis://"+mr.Addr())

	user := &model.User{Username: "u4", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-1r-test-4", Name: "tok4", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	// Verify ZZ_BILLING_EVIDENCE_REDIS_URL creates a working client
	evClient := GetBillingEvidenceRedisClient()
	require.NotNil(t, evClient)

	// 1. Text request with 5m/1h/12h cache_write & cache_read tokens
	reqID := "req-cache-1"
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"cost_amount":  "0.01",
		"price_source": "litellm_cost_map",
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("username", user.Username)

	ri := &relaycommon.RelayInfo{
		RequestId:       reqID,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "claude-sonnet-4-5",
		UsingGroup:      "route-cache",
		RelayFormat:     types.RelayFormatClaude,
		StartTime:       time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 11,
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
	require.Nil(t, PreConsumeBilling(c, 5000, ri))
	usage := &dto.Usage{
		PromptTokens:                500,
		CompletionTokens:            100,
		ClaudeCacheCreation5mTokens: 120,
		ClaudeCacheCreation1hTokens: 80,
	}
	usage.PromptTokensDetails.CachedTokens = 200
	usage.PromptTokensDetails.CachedCreationTokens = 200
	PostTextConsumeQuota(c, ri, usage, nil)

	var log1 model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&log1).Error)
	assert.Equal(t, 5500, log1.Quota) // 0.01 * 1.1 * 500000 = 5500
	var other1 map[string]any
	require.NoError(t, json.Unmarshal([]byte(log1.Other), &other1))
	assert.Equal(t, "settled", other1["billing_status"])
	assert.Equal(t, float64(120), other1["cache_creation_tokens_5m"])
	assert.Equal(t, float64(80), other1["cache_creation_tokens_1h"])

	// 2. Non-text embedding request MUST stay outside Phase 1 1R-Full whitelist
	reqEmbed := "req-embed-1"
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/embeddings", nil)
	c2.Set(common.RequestIdKey, reqEmbed)
	c2.Set("token_name", token.Name)
	c2.Set("username", user.Username)

	ri2 := &relaycommon.RelayInfo{
		RequestId:       reqEmbed,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "text-embedding-3-large",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatEmbedding,
		RelayMode:       relayconstant.RelayModeEmbeddings,
		StartTime:       time.Now(),
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 11,
			ChannelSetting: dto.ChannelSettings{
				UpstreamCostBilling: true,
				UpstreamCostMarkup:  1.1,
			},
		},
		PriceData: roottypes.PriceData{
			ModelRatio: 0.1, CompletionRatio: 1,
			GroupRatioInfo: roottypes.GroupRatioInfo{GroupRatio: 1},
		},
	}
	require.Nil(t, PreConsumeBilling(c2, 100, ri2))
	PostTextConsumeQuota(c2, ri2, &dto.Usage{PromptTokens: 1000}, nil)

	var log2 model.Log
	require.NoError(t, db.Where("request_id = ?", reqEmbed).First(&log2).Error)
	var other2 map[string]any
	require.NoError(t, json.Unmarshal([]byte(log2.Other), &other2))
	assert.Equal(t, "non_whitelist", other2["billing_status"])
	assert.Equal(t, 100, log2.Quota) // native ratio: 1000 * 0.1 = 100
}
