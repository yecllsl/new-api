package service_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	relayhelper "github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBehaviorTestEnv(t *testing.T) (*gorm.DB, *redis.Client) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevLogConsume := common.LogConsumeEnabled
	prevBatch := common.BatchUpdateEnabled
	prevMemCache := common.MemoryCacheEnabled
	prevRDB, prevRedisEnabled := common.RDB, common.RedisEnabled
	prevQuotaPerUnit := common.QuotaPerUnit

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
	common.QuotaPerUnit = 500000

	cleanupEvRDB := service.SetBillingEvidenceRedisClientForTest(rdb)

	t.Cleanup(func() {
		cleanupEvRDB()
		_ = rdb.Close()
		mr.Close()
		_ = sqlDB.Close()
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMainType, prevLogType)
		model.InitCol()
		common.LogConsumeEnabled = prevLogConsume
		common.BatchUpdateEnabled = prevBatch
		common.MemoryCacheEnabled = prevMemCache
		common.RDB = prevRDB
		common.RedisEnabled = prevRedisEnabled
		common.QuotaPerUnit = prevQuotaPerUnit
	})

	return db, rdb
}

func saveAndRestoreRatioMaps(t *testing.T) {
	t.Helper()
	savedModelRatio := ratio_setting.ModelRatio2JSONString()
	savedCompRatio := ratio_setting.CompletionRatio2JSONString()
	savedCacheRatio := ratio_setting.CacheRatio2JSONString()
	savedCreateCache := ratio_setting.CreateCacheRatio2JSONString()
	savedAudioRatio := ratio_setting.AudioRatio2JSONString()
	savedAudioComp := ratio_setting.AudioCompletionRatio2JSONString()
	t.Cleanup(func() {
		_ = ratio_setting.UpdateModelRatioByJSONString(savedModelRatio)
		_ = ratio_setting.UpdateCompletionRatioByJSONString(savedCompRatio)
		_ = ratio_setting.UpdateCacheRatioByJSONString(savedCacheRatio)
		_ = ratio_setting.UpdateCreateCacheRatioByJSONString(savedCreateCache)
		_ = ratio_setting.UpdateAudioRatioByJSONString(savedAudioRatio)
		_ = ratio_setting.UpdateAudioCompletionRatioByJSONString(savedAudioComp)
	})
}

func makeBehaviorEvidenceJSON(t *testing.T, reqID string, costAmount string) string {
	t.Helper()
	b, err := common.Marshal(map[string]any{
		"schema_version":    "1",
		"event_id":          "evt-" + reqID,
		"newapi_request_id": reqID,
		"litellm_call_id":   reqID,
		"final_model_id":    "dep-behavior-01",
		"attempt_id":        "att-1",
		"cost_amount":       costAmount,
		"currency":          "USD",
		"cost_finalized":    true,
		"price_source":      "provider_reported",
		"usage":             map[string]any{"prompt_tokens": 1000, "completion_tokens": 500},
		"status":            "succeeded",
		"producer_version":  "litellm-1r-1.0",
	})
	require.NoError(t, err)
	return string(b)
}

// TestNA4_AudioBillingRoutesToAudioQuotaSemantics verifies that audio models
// are excluded from text-only 1R-Full billing and charged by PostAudioConsumeQuota
// using AudioRatio / AudioCompletionRatio (16x-66.67x text rates).
func TestNA4_AudioBillingRoutesToAudioQuotaSemantics(t *testing.T) {
	db, _ := setupBehaviorTestEnv(t)
	saveAndRestoreRatioMaps(t)

	// Configure realistic audio ratios matching New-API defaults (16x for gpt-4o-audio, 66.67x for gpt-4o-mini-audio).
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{
		"gpt-4o-audio-preview": 1.25,
		"gpt-4o-mini-audio-preview": 0.075
	}`))
	require.NoError(t, ratio_setting.UpdateAudioRatioByJSONString(`{
		"gpt-4o-audio-preview": 16,
		"gpt-4o-mini-audio-preview": 66.67
	}`))
	require.NoError(t, ratio_setting.UpdateAudioCompletionRatioByJSONString(`{
		"gpt-4o-audio-preview": 2,
		"gpt-4o-mini-audio-preview": 2
	}`))

	// 1. Audio & Realtime relay formats/modes MUST be excluded from 1R-Full text whitelist.
	assert.False(t, service.Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAIAudio,
		RelayMode:   relayconstant.RelayModeAudioSpeech,
	}))
	assert.False(t, service.Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAIAudio,
		RelayMode:   relayconstant.RelayModeAudioTranscription,
	}))
	assert.False(t, service.Is1RFullTextBillingWhitelist(&relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatOpenAIRealtime,
		RelayMode:   relayconstant.RelayModeRealtime,
	}))

	user := &model.User{Username: "u-na4-audio", AffCode: "aff-na4", Quota: 1_000_000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-na4-audio", Name: "tok-na4", RemainQuota: 1_000_000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	// 2. Compare PostAudioConsumeQuota vs text-only PostTextConsumeQuota for pure audio input tokens.
	cases := []struct {
		name              string
		modelName         string
		modelRatio        float64
		wantAudioRatio    float64
		wantAudioQuota    int
		wantTextOnlyQuota int
		minMultiplier     float64
	}{
		{
			name:              "gpt_4o_audio_16x",
			modelName:         "gpt-4o-audio-preview",
			modelRatio:        1.25,
			wantAudioRatio:    16,
			wantAudioQuota:    20000, // 1000 * 16 * 1.25
			wantTextOnlyQuota: 1250,  // 1000 * 1.25
			minMultiplier:     16.0,
		},
		{
			name:              "gpt_4o_mini_audio_66_67x",
			modelName:         "gpt-4o-mini-audio-preview",
			modelRatio:        0.075,
			wantAudioRatio:    66.67,
			wantAudioQuota:    5000, // floor(1000 * 66.67 * 0.075) = floor(5000.25) = 5000
			wantTextOnlyQuota: 75,   // floor(1000 * 0.075) = 75
			minMultiplier:     66.0,
		},
	}

	for idx, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reqAudio := "req-na4-audio-" + tc.name
			cA, _ := gin.CreateTestContext(httptest.NewRecorder())
			cA.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
			cA.Set(common.RequestIdKey, reqAudio)
			cA.Set("token_name", token.Name)
			cA.Set("username", user.Username)

			riAudio := &relaycommon.RelayInfo{
				RequestId:       reqAudio,
				UserId:          user.Id,
				TokenId:         token.Id,
				TokenKey:        token.Key,
				OriginModelName: tc.modelName,
				UsingGroup:      "default",
				RelayFormat:     types.RelayFormatOpenAIAudio,
				RelayMode:       relayconstant.RelayModeAudioTranscription,
				StartTime:       time.Now(),
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId:      80 + idx,
					ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
				},
				PriceData: hosttypes.PriceData{
					ModelRatio:     tc.modelRatio,
					GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.0},
				},
			}
			require.Nil(t, service.PreConsumeBilling(cA, tc.wantAudioQuota, riAudio))
			audioUsage := &dto.Usage{
				PromptTokens: 1000,
				TotalTokens:  1000,
				PromptTokensDetails: dto.InputTokenDetails{
					AudioTokens: 1000,
				},
			}
			service.PostAudioConsumeQuota(cA, riAudio, audioUsage, nil)

			var logAudio model.Log
			require.NoError(t, db.Where("request_id = ?", reqAudio).First(&logAudio).Error)
			assert.Equal(t, tc.wantAudioQuota, logAudio.Quota)
			var otherAudio map[string]any
			require.NoError(t, common.Unmarshal([]byte(logAudio.Other), &otherAudio))
			assert.InDelta(t, tc.wantAudioRatio, otherAudio["audio_ratio"], 1e-6)
			assert.InDelta(t, 2.0, otherAudio["audio_completion_ratio"], 1e-6)

			// Contrast with text-only settlement on identical 1000 prompt tokens (missing AudioRatio multiplier).
			reqText := "req-na4-text-" + tc.name
			cT, _ := gin.CreateTestContext(httptest.NewRecorder())
			cT.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
			cT.Set(common.RequestIdKey, reqText)
			cT.Set("token_name", token.Name)
			cT.Set("username", user.Username)
			riText := &relaycommon.RelayInfo{
				RequestId:       reqText,
				UserId:          user.Id,
				TokenId:         token.Id,
				TokenKey:        token.Key,
				OriginModelName: tc.modelName,
				UsingGroup:      "default",
				RelayFormat:     types.RelayFormatOpenAIAudio,
				RelayMode:       relayconstant.RelayModeAudioTranscription,
				StartTime:       time.Now(),
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelId:      80 + idx,
					ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
				},
				PriceData: hosttypes.PriceData{
					ModelRatio:      tc.modelRatio,
					CompletionRatio: 4.0,
					GroupRatioInfo:  hosttypes.GroupRatioInfo{GroupRatio: 1.0},
				},
			}
			require.Nil(t, service.PreConsumeBilling(cT, tc.wantTextOnlyQuota, riText))
			service.PostTextConsumeQuota(cT, riText, audioUsage, nil)

			var logText model.Log
			require.NoError(t, db.Where("request_id = ?", reqText).First(&logText).Error)
			assert.Equal(t, tc.wantTextOnlyQuota, logText.Quota)
			var otherText map[string]any
			require.NoError(t, common.Unmarshal([]byte(logText.Other), &otherText))
			assert.Equal(t, "non_whitelist", otherText["billing_status"], "audio relay format must be excluded from 1R-Full text settlement")

			ratio := float64(logAudio.Quota) / float64(logText.Quota)
			assert.GreaterOrEqual(t, ratio, tc.minMultiplier, "audio billing must charge 16x-66.67x text-only rate")
			t.Logf("NA-4 %s: audio_quota=%d vs text_only_quota=%d (multiplier=%.2fx)", tc.modelName, logAudio.Quota, logText.Quota, ratio)
		})
	}

	// 3. Verify AudioCompletionRatio also scales output audio tokens in PostAudioConsumeQuota.
	reqOut := "req-na4-audio-output"
	cOut, _ := gin.CreateTestContext(httptest.NewRecorder())
	cOut.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
	cOut.Set(common.RequestIdKey, reqOut)
	cOut.Set("token_name", token.Name)
	cOut.Set("username", user.Username)
	riOut := &relaycommon.RelayInfo{
		RequestId:       reqOut,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-4o-audio-preview",
		UsingGroup:      "default",
		RelayFormat:     types.RelayFormatOpenAIAudio,
		RelayMode:       relayconstant.RelayModeAudioSpeech,
		StartTime:       time.Now(),
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 82},
		PriceData: hosttypes.PriceData{
			ModelRatio:     1.25,
			GroupRatioInfo: hosttypes.GroupRatioInfo{GroupRatio: 1.0},
		},
	}
	// 100 text in + 50 text out (*4=200) + 200 audio in (*16=3200) + 100 audio out (*16*2=3200) = 6700 * 1.25 = 8375
	require.Nil(t, service.PreConsumeBilling(cOut, 10000, riOut))
	service.PostAudioConsumeQuota(cOut, riOut, &dto.Usage{
		PromptTokens:     300,
		CompletionTokens: 150,
		TotalTokens:      450,
		PromptTokensDetails: dto.InputTokenDetails{
			TextTokens:  100,
			AudioTokens: 200,
		},
		CompletionTokenDetails: dto.OutputTokenDetails{
			TextTokens:  50,
			AudioTokens: 100,
		},
	}, nil)
	var logOut model.Log
	require.NoError(t, db.Where("request_id = ?", reqOut).First(&logOut).Error)
	assert.Equal(t, 8375, logOut.Quota)
}

// TestNA6_CreateCacheRatioFallbackImpactUnder1RFull inspects GetCreateCacheRatio's
// unset fallback (1.25) through ModelPriceHelper and quantifies its impact across:
// (a) pre-consume (0% impact), (b) legacy non-1R settlement (+25% on cache_creation tokens),
// (c) 1R-Full finalized settlement (0% impact — uses LiteLLM USD evidence), and
// (d) 1R-Full disconnect fallback floor (+0.25 * cache_creation_tokens * modelRatio).
func TestNA6_CreateCacheRatioFallbackImpactUnder1RFull(t *testing.T) {
	db, rdb := setupBehaviorTestEnv(t)
	saveAndRestoreRatioMaps(t)

	const modelUnset = "zz-na6-unset-cache-model"
	const modelExplicit = "zz-na6-explicit-1x-cache-model"
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{
		"zz-na6-unset-cache-model": 1.0,
		"zz-na6-explicit-1x-cache-model": 1.0
	}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{
		"zz-na6-unset-cache-model": 2.0,
		"zz-na6-explicit-1x-cache-model": 2.0
	}`))
	require.NoError(t, ratio_setting.UpdateCreateCacheRatioByJSONString(`{
		"zz-na6-explicit-1x-cache-model": 1.0
	}`))

	// 1. Verify GetCreateCacheRatio fallback (1.25, false) when unset vs (1.0, true) when set.
	unsetRatio, unsetOK := ratio_setting.GetCreateCacheRatio(modelUnset)
	assert.False(t, unsetOK)
	assert.InDelta(t, 1.25, unsetRatio, 1e-9)
	assert.InDelta(t, ratio_setting.DefaultCreateCacheRatio, unsetRatio, 1e-9)

	explicitRatio, explicitOK := ratio_setting.GetCreateCacheRatio(modelExplicit)
	assert.True(t, explicitOK)
	assert.InDelta(t, 1.0, explicitRatio, 1e-9)

	// 2. Run real ModelPriceHelper on both models under 1R-Full 8k tiered pre-consume.
	buildPriceData := func(modelName string, upstreamCostBilling bool) hosttypes.PriceData {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
		c.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","max_rate":1.0}`)
		ri := &relaycommon.RelayInfo{
			OriginModelName:  modelName,
			UserGroup:        "default",
			UsingGroup:       "default",
			RelayFormat:      types.RelayFormatOpenAI,
			RelayMode:        relayconstant.RelayModeChatCompletions,
			ZZScopeMode:      "scoped",
			ZZSelectionScope: `{"mode":"routed","max_rate":1.0}`,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:      85,
				ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: upstreamCostBilling, UpstreamCostMarkup: 1.1},
			},
		}
		pd, err := relayhelper.ModelPriceHelper(c, ri, 1000, &types.TokenCountMeta{})
		require.NoError(t, err)
		return pd
	}

	pdUnset1R := buildPriceData(modelUnset, true)
	pdExplicit1R := buildPriceData(modelExplicit, true)
	assert.InDelta(t, 1.25, pdUnset1R.CacheCreationRatio, 1e-9)
	assert.InDelta(t, 1.25*hosttypes.ClaudeCacheCreation1hMultiplier, pdUnset1R.CacheCreation1hRatio, 1e-9)
	assert.InDelta(t, 1.25*hosttypes.OpenAICacheCreation12hMultiplier, pdUnset1R.CacheCreation12hRatio, 1e-9)
	assert.InDelta(t, 1.0, pdExplicit1R.CacheCreationRatio, 1e-9)

	// Pre-consume quota is 100% identical regardless of CacheCreationRatio: (1000 + 8192*2) * 1.0 * 1.0 = 17384.
	assert.Equal(t, 17384, pdUnset1R.QuotaToPreConsume)
	assert.Equal(t, pdUnset1R.QuotaToPreConsume, pdExplicit1R.QuotaToPreConsume, "CacheCreationRatio does not affect 8k tiered pre-consume")

	pdUnsetLegacy := buildPriceData(modelUnset, false)
	pdExplicitLegacy := buildPriceData(modelExplicit, false)
	assert.Equal(t, 1000, pdUnsetLegacy.QuotaToPreConsume)
	assert.Equal(t, pdUnsetLegacy.QuotaToPreConsume, pdExplicitLegacy.QuotaToPreConsume, "CacheCreationRatio does not affect legacy pre-consume")

	user := &model.User{Username: "u-na6-cache", AffCode: "aff-na6", Quota: 1_000_000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-na6-cache", Name: "tok-na6", RemainQuota: 1_000_000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	cacheUsage := &dto.Usage{
		PromptTokens:     10000,
		CompletionTokens: 0,
		TotalTokens:      10000,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedCreationTokens: 8000,
		},
	}

	// 3. Legacy non-1R settlement IS affected: 2000 + 8000*1.25 = 12000 vs 2000 + 8000*1.0 = 10000 (+2000 / +20%).
	runSettlement := func(reqID string, modelName string, pd hosttypes.PriceData, upstream1R bool, evidenceCost string) int {
		if evidenceCost != "" {
			require.NoError(t, rdb.Set(context.Background(), service.BillingEvidenceKeyPrefix+reqID, makeBehaviorEvidenceJSON(t, reqID, evidenceCost), 5*time.Minute).Err())
		}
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
			OriginModelName: modelName,
			UsingGroup:      "default",
			RelayFormat:     types.RelayFormatOpenAI,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			StartTime:       time.Now(),
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:      85,
				ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: upstream1R, UpstreamCostMarkup: 1.1},
			},
			PriceData: pd,
		}
		require.Nil(t, service.PreConsumeBilling(c, pd.QuotaToPreConsume, ri))
		service.PostTextConsumeQuota(c, ri, cacheUsage, nil)
		var logRow model.Log
		require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
		return logRow.Quota
	}

	legacyUnsetQuota := runSettlement("req-na6-legacy-unset", modelUnset, pdUnsetLegacy, false, "")
	legacyExplicitQuota := runSettlement("req-na6-legacy-explicit", modelExplicit, pdExplicitLegacy, false, "")
	assert.Equal(t, 12000, legacyUnsetQuota)
	assert.Equal(t, 10000, legacyExplicitQuota)
	assert.Equal(t, 2000, legacyUnsetQuota-legacyExplicitQuota)

	// 4. 1R-Full finalized settlement is 100% UNAFFECTED by PriceData.CacheCreationRatio:
	// Both settle strictly from LiteLLM billing_evidence ($0.02 * 1.1 * 500000 = 11000).
	settledUnsetQuota := runSettlement("req-na6-1r-unset", modelUnset, pdUnset1R, true, "0.02")
	settledExplicitQuota := runSettlement("req-na6-1r-explicit", modelExplicit, pdExplicit1R, true, "0.02")
	assert.Equal(t, 11000, settledUnsetQuota)
	assert.Equal(t, 11000, settledExplicitQuota)

	// 5. Fallback-only edge case: when a client disconnects before LiteLLM evidence arrives,
	// disconnect_partial uses calculateTextQuotaSummary as fallbackFloorQuota (clamped to heldQuota),
	// so unset CreateCacheRatio=1.25 inflates fallback floor by +2000 (+20%) vs explicit 1.0.
	t.Setenv("ZZ_BILLING_DISCONNECT_GRACE_MS", "20")
	runDisconnectFallback := func(reqID string, modelName string, pd hosttypes.PriceData) int {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.RequestIdKey, reqID)
		c.Set("token_name", token.Name)
		c.Set("username", user.Username)
		ss := relaycommon.NewStreamStatus()
		ss.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)
		ss.RequireTerminal()
		ri := &relaycommon.RelayInfo{
			RequestId:       reqID,
			UserId:          user.Id,
			TokenId:         token.Id,
			TokenKey:        token.Key,
			OriginModelName: modelName,
			UsingGroup:      "default",
			RelayFormat:     types.RelayFormatOpenAI,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			IsStream:        true,
			StreamStatus:    ss,
			StartTime:       time.Now(),
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:      85,
				ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
			},
			PriceData: pd,
		}
		require.Nil(t, service.PreConsumeBilling(c, pd.QuotaToPreConsume, ri))
		service.PostTextConsumeQuota(c, ri, cacheUsage, nil)
		var logRow model.Log
		require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
		return logRow.Quota
	}
	discUnsetQuota := runDisconnectFallback("req-na6-disc-unset", modelUnset, pdUnset1R)
	discExplicitQuota := runDisconnectFallback("req-na6-disc-explicit", modelExplicit, pdExplicit1R)
	assert.Equal(t, 12000, discUnsetQuota)
	assert.Equal(t, 10000, discExplicitQuota)

	t.Logf("NA-6 quantified: unset CreateCacheRatio=%.2f | preconsume_1r=%d vs %d (delta=0) | legacy_settle=%d vs %d (delta=+%d, +20.0%%) | 1r_final_settle=%d vs %d (delta=0) | 1r_disconnect_fallback=%d vs %d (delta=+%d)",
		pdUnset1R.CacheCreationRatio,
		pdUnset1R.QuotaToPreConsume, pdExplicit1R.QuotaToPreConsume,
		legacyUnsetQuota, legacyExplicitQuota, legacyUnsetQuota-legacyExplicitQuota,
		settledUnsetQuota, settledExplicitQuota,
		discUnsetQuota, discExplicitQuota, discUnsetQuota-discExplicitQuota,
	)
}

// TestNA6b_HardcodedCompletionRatioPreConsumeVs1RFullSettlement calls real
// ratio_setting.ResolveCompletionRatio and relayhelper.ModelPriceHelper to
// quantify the pre-consume over-hold caused by locked hardcoded completion ratios
// (e.g. gpt-5 locked at 8.0 vs DB configured 4.0), while proving 1R-Full final
// settlement settles strictly from LiteLLM USD evidence unaffected by it.
func TestNA6b_HardcodedCompletionRatioPreConsumeVs1RFullSettlement(t *testing.T) {
	db, rdb := setupBehaviorTestEnv(t)
	saveAndRestoreRatioMaps(t)

	// 1. Verify ResolveCompletionRatio lock behavior directly.
	configured := 4.0
	lockedInfo := ratio_setting.ResolveCompletionRatio("gpt-5", &configured)
	assert.True(t, lockedInfo.Locked, "gpt-5 completion ratio must be hardcoded-locked")
	assert.InDelta(t, 8.0, lockedInfo.Ratio, 1e-9, "gpt-5 locked ratio overrides configured 4.0 -> 8.0")

	claudeLocked := ratio_setting.ResolveCompletionRatio("claude-sonnet-4-5", &configured)
	assert.True(t, claudeLocked.Locked)
	assert.InDelta(t, 5.0, claudeLocked.Ratio, 1e-9)

	unlockedInfo := ratio_setting.ResolveCompletionRatio("gpt-5.5", &configured)
	assert.False(t, unlockedInfo.Locked, "gpt-5.5 must respect configured completion ratio")
	assert.InDelta(t, 4.0, unlockedInfo.Ratio, 1e-9)

	prefixedInfo := ratio_setting.ResolveCompletionRatio("openai/gpt-5", &configured)
	assert.False(t, prefixedInfo.Locked, "slash-prefixed model with configured ratio bypasses lock")
	assert.InDelta(t, 4.0, prefixedInfo.Ratio, 1e-9)

	// 2. Configure identical ModelRatio=1.0 and DB CompletionRatio=4.0 for gpt-5 (locked=8.0) and gpt-5.5 (unlocked=4.0).
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{
		"gpt-5": 1.0,
		"gpt-5.5": 1.0
	}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{
		"gpt-5": 4.0,
		"gpt-5.5": 4.0
	}`))

	runPriceHelper := func(modelName string, upstream1R bool) hosttypes.PriceData {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Request.Header.Set("X-ZZ-Scope-Mode", "scoped")
		c.Request.Header.Set("X-ZZ-Selection-Scope", `{"mode":"routed","max_rate":1.0}`)
		ri := &relaycommon.RelayInfo{
			OriginModelName:  modelName,
			UserGroup:        "default",
			UsingGroup:       "default",
			RelayFormat:      types.RelayFormatOpenAI,
			RelayMode:        relayconstant.RelayModeChatCompletions,
			ZZScopeMode:      "scoped",
			ZZSelectionScope: `{"mode":"routed","max_rate":1.0}`,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:      86,
				ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: upstream1R, UpstreamCostMarkup: 1.1},
			},
		}
		pd, err := relayhelper.ModelPriceHelper(c, ri, 1000, &types.TokenCountMeta{})
		require.NoError(t, err)
		return pd
	}

	pdLocked := runPriceHelper("gpt-5", true)
	pdUnlocked := runPriceHelper("gpt-5.5", true)

	// Locked gpt-5 gets CompletionRatio=8.0 -> 8k pre-consume = (1000 + 8192*8) * 1.0 * 1.0 = 66536
	// Unlocked gpt-5.5 gets CompletionRatio=4.0 -> 8k pre-consume = (1000 + 8192*4) * 1.0 * 1.0 = 33768
	assert.InDelta(t, 8.0, pdLocked.CompletionRatio, 1e-9)
	assert.InDelta(t, 4.0, pdUnlocked.CompletionRatio, 1e-9)
	assert.Equal(t, 66536, pdLocked.QuotaToPreConsume)
	assert.Equal(t, 33768, pdUnlocked.QuotaToPreConsume)
	preConsumeDelta := pdLocked.QuotaToPreConsume - pdUnlocked.QuotaToPreConsume
	assert.Equal(t, 32768, preConsumeDelta)

	// Legacy prompt-only pre-consume (non-1R) is unaffected by CompletionRatio (both 1000).
	assert.Equal(t, 1000, runPriceHelper("gpt-5", false).QuotaToPreConsume)
	assert.Equal(t, 1000, runPriceHelper("gpt-5.5", false).QuotaToPreConsume)

	// 3. Prove 1R-Full final settlement settles strictly from LiteLLM USD evidence ($0.02 * 1.1 * 500000 = 11000),
	// completely unaffected by locked CompletionRatio=8.0, and refunds full over-held pre-consume!
	settle1R := func(username, reqID, modelName string, pd hosttypes.PriceData) (settledQuota int, finalBalance int) {
		const initialBalance = 200_000
		user := &model.User{Username: username, AffCode: "aff-" + username, Quota: initialBalance, Status: common.UserStatusEnabled}
		require.NoError(t, db.Create(user).Error)
		token := &model.Token{UserId: user.Id, Key: "sk-" + username, Name: "tok-" + username, RemainQuota: initialBalance, Status: common.TokenStatusEnabled}
		require.NoError(t, db.Create(token).Error)

		require.NoError(t, rdb.Set(context.Background(), service.BillingEvidenceKeyPrefix+reqID, makeBehaviorEvidenceJSON(t, reqID, "0.02"), 5*time.Minute).Err())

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
			OriginModelName: modelName,
			UsingGroup:      "default",
			RelayFormat:     types.RelayFormatOpenAI,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			StartTime:       time.Now(),
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:      86,
				ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
			},
			PriceData: pd,
		}
		require.Nil(t, service.PreConsumeBilling(c, pd.QuotaToPreConsume, ri))
		service.PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 1000, CompletionTokens: 500, TotalTokens: 1500}, nil)

		var logRow model.Log
		require.NoError(t, db.Where("request_id = ?", reqID).First(&logRow).Error)
		var reloadedUser model.User
		require.NoError(t, db.First(&reloadedUser, user.Id).Error)
		return logRow.Quota, reloadedUser.Quota
	}

	lockedSettled, lockedBal := settle1R("u-na6b-locked", "req-na6b-locked", "gpt-5", pdLocked)
	unlockedSettled, unlockedBal := settle1R("u-na6b-unlocked", "req-na6b-unlocked", "gpt-5.5", pdUnlocked)

	assert.Equal(t, 11000, lockedSettled)
	assert.Equal(t, 11000, unlockedSettled)
	assert.Equal(t, 200_000-11000, lockedBal)
	assert.Equal(t, 200_000-11000, unlockedBal)
	assert.Equal(t, unlockedBal, lockedBal, "final settled balance under 1R-Full must be identical despite hardcoded CompletionRatio")

	t.Logf("NA-6b quantified: gpt-5 locked CompletionRatio=%.1f vs configured %.1f | 8k_preconsume=%d vs %d (over-hold=+%d / +%.2f%%) | 1r_final_settle=%d vs %d (delta=0, final_balance=%d)",
		pdLocked.CompletionRatio, pdUnlocked.CompletionRatio,
		pdLocked.QuotaToPreConsume, pdUnlocked.QuotaToPreConsume,
		preConsumeDelta, float64(preConsumeDelta)*100/float64(pdUnlocked.QuotaToPreConsume),
		lockedSettled, unlockedSettled, lockedBal,
	)
}
