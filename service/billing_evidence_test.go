package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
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
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func seedQuotaCacheHashes(t *testing.T, rdb *redis.Client, user *model.User, token *model.Token) (string, string) {
	t.Helper()
	ctx := context.Background()
	userKey := fmt.Sprintf("user:%d", user.Id)
	require.NoError(t, rdb.HSet(ctx, userKey,
		"Id", user.Id,
		"CacheSchema", 2,
		"Quota", user.Quota,
	).Err())
	tokenKey := fmt.Sprintf("token:%s", common.GenerateHMAC(token.Key))
	require.NoError(t, rdb.HSet(ctx, tokenKey,
		"Id", token.Id,
		"RemainQuota", token.RemainQuota,
		"UsedQuota", token.UsedQuota,
	).Err())
	return userKey, tokenKey
}

func TestClampFallbackFloorQuota(t *testing.T) {
	prevQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = prevQuotaPerUnit
	})

	t.Setenv("ZZ_QUALITY_FAILOVER_MAX_ESTIMATED_COST_USD", "")
	for _, tc := range []struct {
		name        string
		fallback    int
		preConsumed int
		envMaxUSD   string
		want        int
	}{
		{
			name:        "zero_fallback_with_preconsume",
			fallback:    0,
			preConsumed: 3000,
			want:        0,
		},
		{
			name:        "negative_fallback_with_zero_preconsume",
			fallback:    -10,
			preConsumed: 0,
			want:        0,
		},
		{
			name:        "preconsume_caps_fallback",
			fallback:    5000,
			preConsumed: 3000,
			want:        3000,
		},
		{
			name:        "zero_preconsume_preserves_fallback",
			fallback:    5000,
			preConsumed: 0,
			want:        5000,
		},
		{
			name:        "zero_preconsume_capped_by_default_max",
			fallback:    99999999,
			preConsumed: 0,
			want:        2500000, // $5.0 * 500000
		},
		{
			name:        "zero_preconsume_capped_by_env_override",
			fallback:    2000000,
			preConsumed: 0,
			envMaxUSD:   "2.5",
			want:        1250000, // $2.5 * 500000
		},
		{
			name:        "invalid_env_falls_back_to_default_cap",
			fallback:    3000000,
			preConsumed: 0,
			envMaxUSD:   "not-a-number",
			want:        2500000,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ZZ_QUALITY_FAILOVER_MAX_ESTIMATED_COST_USD", tc.envMaxUSD)
			assert.Equal(t, tc.want, clampFallbackFloorQuota(tc.fallback, tc.preConsumed))
		})
	}
}

func TestPendingBillingQuotaDeltaTx_RollsBackAtomicallyOnTokenFailureAndRetriesOnce(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	prevBatch := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = true
	t.Cleanup(func() {
		common.BatchUpdateEnabled = prevBatch
	})

	initialQuota := 100000
	preConsumed := 8000
	actualQuota := 11000 // delta = +3000 (additional charge)
	user := &model.User{
		Username:  "u-tx-rollback",
		AffCode:   "aff-tx-rollback",
		Quota:     initialQuota - preConsumed,
		UsedQuota: preConsumed,
		Status:    common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-tx-rollback",
		Name:        "tok-tx-rollback",
		RemainQuota: initialQuota - preConsumed,
		UsedQuota:   preConsumed,
		Status:      common.TokenStatusEnabled,
	}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{
		Name:      "ch-tx-rollback",
		Key:       "k",
		Type:      1,
		Status:    common.ChannelStatusEnabled,
		Group:     "default",
		Models:    "gpt-5",
		UsedQuota: int64(preConsumed),
	}
	require.NoError(t, db.Create(ch).Error)
	userCacheKey, tokenCacheKey := seedQuotaCacheHashes(t, rdb, user, token)

	reqID := "req-tx-rollback-1"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		Markup:           1.1,
	}))
	// 0.02 * 1.1 * 500000 = 11000 (delta = +3000)
	require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-tx-rollback",
		"attempt_id":     "att-1",
		"cost_amount":    "0.02",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	// Inject a token UPDATE failure after users row update executes in the tx.
	require.NoError(t, db.Exec(`
		CREATE TRIGGER fail_token_update
		BEFORE UPDATE ON tokens
		BEGIN
			SELECT RAISE(ABORT, 'injected token update failure');
		END;
	`).Error)

	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(context.Background(), rdb))

	// DB rows must be fully rolled back.
	var reloadedUser model.User
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, initialQuota-preConsumed, reloadedUser.Quota)
	assert.Equal(t, preConsumed, reloadedUser.UsedQuota)

	var reloadedChannel model.Channel
	require.NoError(t, db.First(&reloadedChannel, ch.Id).Error)
	assert.Equal(t, int64(preConsumed), reloadedChannel.UsedQuota)

	// Redis caches must be untouched and idempotency lock must be released.
	ctx := context.Background()
	cachedUserQuota, err := rdb.HGet(ctx, userCacheKey, "Quota").Result()
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(initialQuota-preConsumed), cachedUserQuota)
	cachedTokenRemain, err := rdb.HGet(ctx, tokenCacheKey, "RemainQuota").Result()
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(initialQuota-preConsumed), cachedTokenRemain)
	exists, err := rdb.Exists(ctx, BillingSettledKeyPrefix+reqID).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(0), exists)

	// Remove injected failure and retry: settles exactly once.
	require.NoError(t, db.Exec("DROP TRIGGER fail_token_update").Error)
	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, reloadedUser.Quota)
	assert.Equal(t, actualQuota, reloadedUser.UsedQuota)

	var reloadedToken model.Token
	require.NoError(t, db.First(&reloadedToken, token.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, reloadedToken.RemainQuota)
	assert.Equal(t, actualQuota, reloadedToken.UsedQuota)

	require.NoError(t, db.First(&reloadedChannel, ch.Id).Error)
	assert.Equal(t, int64(actualQuota), reloadedChannel.UsedQuota)

	cachedUserQuota, err = rdb.HGet(ctx, userCacheKey, "Quota").Result()
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(initialQuota-actualQuota), cachedUserQuota)
	cachedTokenRemain, err = rdb.HGet(ctx, tokenCacheKey, "RemainQuota").Result()
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(initialQuota-actualQuota), cachedTokenRemain)
	cachedTokenUsed, err := rdb.HGet(ctx, tokenCacheKey, "UsedQuota").Result()
	require.NoError(t, err)
	assert.Equal(t, strconv.Itoa(actualQuota), cachedTokenUsed)

	// Third pass is idempotently skipped.
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, reloadedUser.Quota)
}

func TestPendingBillingQuotaDeltaTx_BestEffortRedisRefreshDoesNotReleaseIdempotency(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	initialQuota := 50000
	preConsumed := 8000
	actualQuota := 2750 // 0.005 * 1.1 * 500000 (refund delta = -5250)
	user := &model.User{
		Username:  "u-redis-down",
		AffCode:   "aff-redis-down",
		Quota:     initialQuota - preConsumed,
		UsedQuota: preConsumed,
		Status:    common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-redis-down",
		Name:        "tok-redis-down",
		RemainQuota: initialQuota - preConsumed,
		UsedQuota:   preConsumed,
		Status:      common.TokenStatusEnabled,
	}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{
		Name:      "ch-redis-down",
		Key:       "k",
		Type:      1,
		Status:    common.ChannelStatusEnabled,
		Group:     "default",
		Models:    "gpt-5",
		UsedQuota: int64(preConsumed),
	}
	require.NoError(t, db.Create(ch).Error)

	// Point common.RDB at a closed client so post-commit cache refresh fails while
	// the evidence/meta Redis client stays healthy.
	closedRDB := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	require.NoError(t, closedRDB.Close())
	prevRDB := common.RDB
	common.RDB = closedRDB
	t.Cleanup(func() {
		model.ResetDirtyPendingBillingCachesForTest()
		common.RDB = prevRDB
	})

	reqID := "req-redis-refresh-fail-1"
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		Markup:           1.1,
	}))
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-redis-down",
		"attempt_id":     "att-1",
		"cost_amount":    "0.005",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	// Log row missing on tick 1 so meta stays in Redis and lets us assert QuotaSettled=true.
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	var reloadedUser model.User
	require.NoError(t, db.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, reloadedUser.Quota)
	assert.Equal(t, actualQuota, reloadedUser.UsedQuota)

	metaRaw, err := rdb.Get(ctx, BillingPendingMetaPrefix+reqID).Result()
	require.NoError(t, err)
	var meta PendingBillingMeta
	require.NoError(t, common.Unmarshal([]byte(metaRaw), &meta))
	assert.True(t, meta.QuotaSettled)
	assert.Equal(t, actualQuota, meta.SettledQuota)

	exists, err := rdb.Exists(ctx, BillingSettledKeyPrefix+reqID).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), exists, "idempotency lock must remain held after DB commit even when Redis refresh fails")
}

func TestPendingBillingQuotaDeltaTx_RefundDeletedAndUnlimitedTokensAndSubscription(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	t.Run("refund_with_soft_deleted_token_succeeds", func(t *testing.T) {
		user := &model.User{Username: "u-del-tok", AffCode: "aff-del-tok", Quota: 92000, UsedQuota: 8000, Status: common.UserStatusEnabled}
		require.NoError(t, db.Create(user).Error)
		token := &model.Token{UserId: user.Id, Key: "sk-del-tok", Name: "tok-del", RemainQuota: 92000, UsedQuota: 8000, Status: common.TokenStatusEnabled}
		require.NoError(t, db.Create(token).Error)
		require.NoError(t, db.Delete(token).Error)
		ch := &model.Channel{Name: "ch-del-tok", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 8000}
		require.NoError(t, db.Create(ch).Error)

		err := applyPendingQuotaDelta(PendingBillingMeta{
			UserID:           user.Id,
			TokenID:          token.Id,
			ChannelID:        ch.Id,
			PreConsumedQuota: 8000,
		}, 2500)
		require.NoError(t, err)

		var gotUser model.User
		require.NoError(t, db.First(&gotUser, user.Id).Error)
		assert.Equal(t, 97500, gotUser.Quota)
		assert.Equal(t, 2500, gotUser.UsedQuota)
		var gotChannel model.Channel
		require.NoError(t, db.First(&gotChannel, ch.Id).Error)
		assert.Equal(t, int64(2500), gotChannel.UsedQuota)
	})

	t.Run("charge_unlimited_token_updates_accounting_and_cache", func(t *testing.T) {
		user := &model.User{Username: "u-unlim-tok", AffCode: "aff-unlim-tok", Quota: 100000, UsedQuota: 0, Status: common.UserStatusEnabled}
		require.NoError(t, db.Create(user).Error)
		token := &model.Token{UserId: user.Id, Key: "sk-unlim-tok", Name: "tok-unlim", RemainQuota: 0, UsedQuota: 0, UnlimitedQuota: true, Status: common.TokenStatusEnabled}
		require.NoError(t, db.Create(token).Error)
		ch := &model.Channel{Name: "ch-unlim-tok", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 0}
		require.NoError(t, db.Create(ch).Error)
		userCacheKey, tokenCacheKey := seedQuotaCacheHashes(t, rdb, user, token)

		err := applyPendingQuotaDelta(PendingBillingMeta{
			UserID:           user.Id,
			TokenID:          token.Id,
			ChannelID:        ch.Id,
			PreConsumedQuota: 0,
		}, 5000)
		require.NoError(t, err)

		var gotUser model.User
		require.NoError(t, db.First(&gotUser, user.Id).Error)
		assert.Equal(t, 95000, gotUser.Quota)
		assert.Equal(t, 5000, gotUser.UsedQuota)
		var gotToken model.Token
		require.NoError(t, db.First(&gotToken, token.Id).Error)
		assert.Equal(t, -5000, gotToken.RemainQuota)
		assert.Equal(t, 5000, gotToken.UsedQuota)

		cachedUserQuota, err := rdb.HGet(ctx, userCacheKey, "Quota").Result()
		require.NoError(t, err)
		assert.Equal(t, "95000", cachedUserQuota)
		cachedTokenUsed, err := rdb.HGet(ctx, tokenCacheKey, "UsedQuota").Result()
		require.NoError(t, err)
		assert.Equal(t, "5000", cachedTokenUsed)
	})

	t.Run("subscription_failure_rolls_back_and_success_skips_wallet_quota", func(t *testing.T) {
		user := &model.User{Username: "u-sub-tx", AffCode: "aff-sub-tx", Quota: 50000, UsedQuota: 1000, Status: common.UserStatusEnabled}
		require.NoError(t, db.Create(user).Error)
		token := &model.Token{UserId: user.Id, Key: "sk-sub-tx", Name: "tok-sub", RemainQuota: 50000, UsedQuota: 1000, Status: common.TokenStatusEnabled}
		require.NoError(t, db.Create(token).Error)
		ch := &model.Channel{Name: "ch-sub-tx", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 1000}
		require.NoError(t, db.Create(ch).Error)
		sub := &model.UserSubscription{UserId: user.Id, AmountTotal: 2000, AmountUsed: 1000}
		require.NoError(t, db.Create(sub).Error)

		meta := PendingBillingMeta{
			UserID:           user.Id,
			TokenID:          token.Id,
			ChannelID:        ch.Id,
			PreConsumedQuota: 1000,
			BillingSource:    BillingSourceSubscription,
			SubscriptionID:   sub.Id,
		}
		// Exceeding AmountTotal (1000 + 2000 > 2000) must fail without touching user/token/channel.
		err := applyPendingQuotaDelta(meta, 3000)
		require.Error(t, err)
		var gotUser model.User
		require.NoError(t, db.First(&gotUser, user.Id).Error)
		assert.Equal(t, 50000, gotUser.Quota)
		assert.Equal(t, 1000, gotUser.UsedQuota)
		var gotChannel model.Channel
		require.NoError(t, db.First(&gotChannel, ch.Id).Error)
		assert.Equal(t, int64(1000), gotChannel.UsedQuota)

		// Within AmountTotal: updates subscription, user.used_quota, token, channel, leaving wallet user.quota unchanged.
		require.NoError(t, applyPendingQuotaDelta(meta, 1800))
		require.NoError(t, db.First(&gotUser, user.Id).Error)
		assert.Equal(t, 50000, gotUser.Quota)
		assert.Equal(t, 1800, gotUser.UsedQuota)
		var gotSub model.UserSubscription
		require.NoError(t, db.First(&gotSub, sub.Id).Error)
		assert.Equal(t, int64(1800), gotSub.AmountUsed)
		require.NoError(t, db.First(&gotChannel, ch.Id).Error)
		assert.Equal(t, int64(1800), gotChannel.UsedQuota)
	})
}

func TestZeroPreConsumeTrustedUser_FallbackFloorPersistedAndChargedOnExpiry(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	initialQuota := 10000000
	user := &model.User{Username: "u-trusted-zero", AffCode: "aff-trusted-zero", Quota: initialQuota, UsedQuota: 0, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-trusted-zero", Name: "tok-trusted", RemainQuota: initialQuota, UsedQuota: 0, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{Name: "ch-trusted-zero", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 0}
	require.NoError(t, db.Create(ch).Error)

	reqID := "req-trusted-zero-expiry"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     0,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)

	c, _ := gin.CreateTestContext(nil)
	ri := &relaycommon.RelayInfo{
		RequestId:             reqID,
		UserId:                user.Id,
		TokenId:               token.Id,
		TokenKey:              token.Key,
		OriginModelName:       "gpt-5",
		UsingGroup:            "default",
		FinalPreConsumedQuota: 0,
		RelayFormat:           types.RelayFormatOpenAI,
		RelayMode:             relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:      ch.Id,
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true},
		},
	}
	// Non-finalized evidence triggers Case B pending_evidence with heldQuota=0.
	t.Setenv("ZZ_BILLING_WAIT_TIMEOUT_MS", "1000")
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"cost_amount":    "0.01",
		"cost_finalized": false,
		"status":         "failed",
	})), 5*time.Minute).Err())

	res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, 5000)
	require.NotNil(t, res)
	require.NotNil(t, res.PendingMeta)
	assert.Equal(t, "pending_evidence", res.BillingStatus)
	assert.Equal(t, 0, res.PendingMeta.PreConsumedQuota)
	assert.Equal(t, 5000, res.PendingMeta.FallbackFloorQuota)

	meta := *res.PendingMeta
	meta.CreatedAtUnix = time.Now().Add(-(BillingPendingMaxAge + time.Minute)).Unix()
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, meta))

	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, rdb))
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-5000, gotUser.Quota)
	assert.Equal(t, 5000, gotUser.UsedQuota)
	var gotToken model.Token
	require.NoError(t, db.First(&gotToken, token.Id).Error)
	assert.Equal(t, initialQuota-5000, gotToken.RemainQuota)
	assert.Equal(t, 5000, gotToken.UsedQuota)
	var gotChannel model.Channel
	require.NoError(t, db.First(&gotChannel, ch.Id).Error)
	assert.Equal(t, int64(5000), gotChannel.UsedQuota)
}

func TestPendingBilling_CrashBeforeDBCommit_LeaseDeferAndRetryOnce(t *testing.T) {
	db, mr, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	initialQuota := 100000
	preConsumed := 8000
	actualQuota := 11000 // 0.02 * 1.1 * 500000 (delta = +3000)
	user := &model.User{Username: "u-crash1", AffCode: "aff-crash1", Quota: initialQuota - preConsumed, UsedQuota: preConsumed, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-crash1", Name: "tok-crash1", RemainQuota: initialQuota - preConsumed, UsedQuota: preConsumed, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{Name: "ch-crash1", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: int64(preConsumed)}
	require.NoError(t, db.Create(ch).Error)

	reqID := "req-crash-before-db-commit"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		Markup:           1.1,
	}))
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-crash1",
		"attempt_id":     "att-1",
		"cost_amount":    "0.02",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	// Simulate worker crash AFTER acquiring in-progress lease, BEFORE DB tx commit.
	require.NoError(t, rdb.Set(ctx, BillingSettledKeyPrefix+reqID, formatPendingLeaseValue("dead-worker", "evt-crash1", "att-1"), BillingPendingLeaseTTL).Err())

	// Tick 1 while lease is active: must defer and MUST NOT delete pending entry!
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))
	isMember, err := rdb.SIsMember(ctx, BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.True(t, isMember, "active in_progress lease must NOT delete pending entry")
	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-preConsumed, gotUser.Quota)

	// Lease expires -> Tick 2 executes DB tx once, marks completed, updates log, removes pending entry.
	mr.FastForward(BillingPendingLeaseTTL + time.Second)
	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotUser.Quota)
	assert.Equal(t, actualQuota, gotUser.UsedQuota)
	var gotToken model.Token
	require.NoError(t, db.First(&gotToken, token.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotToken.RemainQuota)
	var gotChannel model.Channel
	require.NoError(t, db.First(&gotChannel, ch.Id).Error)
	assert.Equal(t, int64(actualQuota), gotChannel.UsedQuota)

	var gotLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&gotLog).Error)
	assert.Equal(t, actualQuota, gotLog.Quota)
	var otherMap map[string]any
	require.NoError(t, common.Unmarshal([]byte(gotLog.Other), &otherMap))
	assert.Equal(t, "settled", otherMap["billing_status"])

	settledVal, err := rdb.Get(ctx, BillingSettledKeyPrefix+reqID).Result()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(settledVal, BillingSettledCompletedPrefix))
	isMember, err = rdb.SIsMember(ctx, BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.False(t, isMember)

	// Tick 3 is a no-op with zero double billing.
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotUser.Quota)
}

func TestPendingBilling_CrashAfterDBCommitBeforeRedisComplete_NoDoubleChargeAndCompletesLog(t *testing.T) {
	db, mr, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	initialQuota := 100000
	preConsumed := 8000
	actualQuota := 11000 // delta = +3000
	user := &model.User{Username: "u-crash2", AffCode: "aff-crash2", Quota: initialQuota - preConsumed, UsedQuota: preConsumed, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-crash2", Name: "tok-crash2", RemainQuota: initialQuota - preConsumed, UsedQuota: preConsumed, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{Name: "ch-crash2", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: int64(preConsumed)}
	require.NoError(t, db.Create(ch).Error)

	reqID := "req-crash-after-db-before-redis"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	meta := PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		Markup:           1.1,
	}
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, meta))
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-crash2",
		"attempt_id":     "att-1",
		"cost_amount":    "0.02",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	// Simulate Crash 2: DB tx committed (quota + durable receipt), then worker
	// crashed BEFORE flipping Redis lease to completed, BEFORE meta.QuotaSettled=true,
	// and BEFORE updating consume log.
	txRes, err := model.ApplyPendingBillingQuotaDeltaTxWithReceipt(model.PendingBillingQuotaDeltaParams{
		RequestID:    reqID,
		EventID:      "evt-crash2",
		AttemptID:    "att-1",
		SettledQuota: actualQuota,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        actualQuota - preConsumed,
	})
	require.NoError(t, err)
	require.False(t, txRes.AlreadySettled)
	require.NoError(t, rdb.Set(ctx, BillingSettledKeyPrefix+reqID, formatPendingLeaseValue("dead-worker-2", "evt-crash2", "att-1"), BillingPendingLeaseTTL).Err())

	// While old lease is active, retry defers safely without deleting pending entry.
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	// Lease expires -> retry hits DB receipt (AlreadySettled=true): ZERO double charge,
	// promotes Redis to completed, updates consume log, and deletes pending entry.
	mr.FastForward(BillingPendingLeaseTTL + time.Second)
	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotUser.Quota, "must NOT double-charge after crash between DB commit and Redis complete")
	assert.Equal(t, actualQuota, gotUser.UsedQuota)
	var gotToken model.Token
	require.NoError(t, db.First(&gotToken, token.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotToken.RemainQuota)
	var gotChannel model.Channel
	require.NoError(t, db.First(&gotChannel, ch.Id).Error)
	assert.Equal(t, int64(actualQuota), gotChannel.UsedQuota)

	var gotLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&gotLog).Error)
	assert.Equal(t, actualQuota, gotLog.Quota)
	var otherMap map[string]any
	require.NoError(t, common.Unmarshal([]byte(gotLog.Other), &otherMap))
	assert.Equal(t, "settled", otherMap["billing_status"])

	settledVal, err := rdb.Get(ctx, BillingSettledKeyPrefix+reqID).Result()
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(settledVal, BillingSettledCompletedPrefix))
	isMember, err := rdb.SIsMember(ctx, BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.False(t, isMember)
}

func TestPendingBilling_CrashAfterRedisCompletedBeforeLogUpdate_CompletesLogWithoutDoubleCharge(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	initialQuota := 100000
	preConsumed := 8000
	actualQuota := 11000
	user := &model.User{Username: "u-crash3", AffCode: "aff-crash3", Quota: initialQuota - actualQuota, UsedQuota: actualQuota, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-crash3", Name: "tok-crash3", RemainQuota: initialQuota - actualQuota, UsedQuota: actualQuota, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{Name: "ch-crash3", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: int64(actualQuota)}
	require.NoError(t, db.Create(ch).Error)

	reqID := "req-crash-after-completed-before-log"
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		QuotaSettled:     false, // crashed before persisting meta.QuotaSettled=true
		Markup:           1.1,
	}))
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-crash3",
		"attempt_id":     "att-1",
		"cost_amount":    "0.02",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())
	require.NoError(t, rdb.Set(ctx, BillingSettledKeyPrefix+reqID, formatCompletedSettlementValue(actualQuota, "evt-crash3", "att-1"), BillingPendingTTL).Err())

	// Tick 1: log row missing -> must NOT delete pending entry and must NOT re-charge.
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))
	isMember, err := rdb.SIsMember(ctx, BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.True(t, isMember)

	// Log row appears -> Tick 2 updates log cleanly with ZERO quota re-application, then removes pending entry.
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotUser.Quota)
	var gotLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&gotLog).Error)
	assert.Equal(t, actualQuota, gotLog.Quota)
	var otherMap map[string]any
	require.NoError(t, common.Unmarshal([]byte(gotLog.Other), &otherMap))
	assert.Equal(t, "settled", otherMap["billing_status"])
	isMember, err = rdb.SIsMember(ctx, BillingPendingSetKey, reqID).Result()
	require.NoError(t, err)
	assert.False(t, isMember)
}

func TestPendingBilling_ConcurrentCompensatorRace_SettlesExactlyOnce(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	initialQuota := 100000
	preConsumed := 8000
	actualQuota := 11000
	user := &model.User{Username: "u-race", AffCode: "aff-race", Quota: initialQuota - preConsumed, UsedQuota: preConsumed, Status: common.UserStatusEnabled, AuthVersion: 1}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-race", Name: "tok-race", RemainQuota: initialQuota - preConsumed, UsedQuota: preConsumed, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{Name: "ch-race", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: int64(preConsumed)}
	require.NoError(t, db.Create(ch).Error)

	reqID := "req-concurrent-race"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		Markup:           1.1,
	}))
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-race",
		"attempt_id":     "att-1",
		"cost_amount":    "0.02",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	start := make(chan struct{})
	results := make([]int, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			<-start
			results[i] = ProcessPendingBillingEvidenceOnce(ctx, rdb)
		})
	}
	close(start)
	wg.Wait()

	assert.Equal(t, 1, results[0]+results[1], "exactly one concurrent compensator should complete the pending entry")
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, rdb))

	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotUser.Quota)
	assert.Equal(t, actualQuota, gotUser.UsedQuota)
	var gotToken model.Token
	require.NoError(t, db.First(&gotToken, token.Id).Error)
	assert.Equal(t, initialQuota-actualQuota, gotToken.RemainQuota)
	var gotChannel model.Channel
	require.NoError(t, db.First(&gotChannel, ch.Id).Error)
	assert.Equal(t, int64(actualQuota), gotChannel.UsedQuota)
	var gotLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&gotLog).Error)
	assert.Equal(t, actualQuota, gotLog.Quota)
}

func TestPendingBilling_RedisOutageThenRecovery_CompensatorResyncsStaleQuotaCache(t *testing.T) {
	db, _, evRDB := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	// Separate cache Redis (new-api-redis) from evidence Redis (litellm-redis),
	// mirroring the 88.190 dual-Redis topology.
	cacheMR, err := miniredis.Run()
	require.NoError(t, err)
	cacheRDB := redis.NewClient(&redis.Options{Addr: cacheMR.Addr()})
	closedCacheRDB := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	require.NoError(t, closedCacheRDB.Close())

	prevRDB := common.RDB
	common.RDB = cacheRDB
	t.Cleanup(func() {
		model.ResetDirtyPendingBillingCachesForTest()
		common.RDB = prevRDB
		_ = cacheRDB.Close()
		cacheMR.Close()
	})

	initialQuota := 100000
	preConsumed := 8000
	actualQuota := 11000 // delta = +3000 (SQL quota moves 92000 -> 89000)
	user := &model.User{
		Username:    "u-resync-e2e",
		AffCode:     "aff-resync-e2e",
		Quota:       initialQuota - preConsumed,
		UsedQuota:   preConsumed,
		Status:      common.UserStatusEnabled,
		Role:        common.RoleCommonUser,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{
		UserId:      user.Id,
		Key:         "sk-resync-e2e",
		Name:        "tok-resync-e2e",
		RemainQuota: initialQuota - preConsumed,
		UsedQuota:   preConsumed,
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
	}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{Name: "ch-resync-e2e", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: int64(preConsumed)}
	require.NoError(t, db.Create(ch).Error)

	// Populate signed caches in new-api-redis with 92000.
	ucBefore, err := model.GetUserCache(user.Id)
	require.NoError(t, err)
	require.Equal(t, 92000, ucBefore.Quota)
	tcBefore, err := model.GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.Equal(t, 92000, tcBefore.RemainQuota)

	reqID := "req-cache-resync-e2e"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqID,
		Type:      model.LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     preConsumed,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	require.NoError(t, EnqueuePendingBillingEvidence(evRDB, PendingBillingMeta{
		RequestID:        reqID,
		UserID:           user.Id,
		TokenID:          token.Id,
		ChannelID:        ch.Id,
		ModelName:        "gpt-5",
		PreConsumedQuota: preConsumed,
		Markup:           1.1,
	}))
	require.NoError(t, evRDB.Set(ctx, BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
		"event_id":       "evt-resync",
		"attempt_id":     "att-1",
		"cost_amount":    "0.02",
		"cost_finalized": true,
		"status":         "succeeded",
	})), 5*time.Minute).Err())

	// Simulate new-api-redis outage during settlement while litellm-redis + SQL succeed.
	common.RDB = closedCacheRDB
	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, evRDB))

	// Pending set is now empty, SQL is 89000, but new-api-redis still holds stale 92000.
	dirtyUsers, dirtyTokens := model.DirtyPendingBillingCacheCounts()
	assert.Equal(t, 1, dirtyUsers)
	assert.Equal(t, 1, dirtyTokens)

	// new-api-redis recovers. Even though pending set is empty, next compensator
	// tick drains the dirty set and invalidates stale hashes.
	common.RDB = cacheRDB
	assert.Equal(t, 0, ProcessPendingBillingEvidenceOnce(ctx, evRDB))
	dirtyUsers, dirtyTokens = model.DirtyPendingBillingCacheCounts()
	assert.Equal(t, 0, dirtyUsers)
	assert.Equal(t, 0, dirtyTokens)

	// Subsequent cache reads re-hydrate exact SQL truth (89000).
	ucAfter, err := model.GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, initialQuota-actualQuota, ucAfter.Quota)
	tcAfter, err := model.GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	assert.Equal(t, initialQuota-actualQuota, tcAfter.RemainQuota)
}

func TestNA3_ValidateEvidenceRejectsPartialFinalized(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	ctx := context.Background()

	// 1. Direct contract validation: contradictory status="partial" && cost_finalized=true MUST fail closed.
	contradictory := makeValidEvidenceJSON("req-na3-partial-final", map[string]any{
		"status":         "partial",
		"cost_finalized": true,
		"cost_amount":    "0.01",
	})
	ev, err := ValidateBillingEvidence(contradictory, "req-na3-partial-final")
	require.Error(t, err)
	assert.Nil(t, ev)
	assert.Contains(t, err.Error(), "partial")
	assert.Contains(t, err.Error(), "cost_finalized")

	// Valid non-final partial evidence continues to pass validation.
	validPartial := makeValidEvidenceJSON("req-na3-partial-nonfinal", map[string]any{
		"status":         "partial",
		"cost_finalized": false,
		"cost_amount":    "0.01",
	})
	evOK, err := ValidateBillingEvidence(validPartial, "req-na3-partial-nonfinal")
	require.NoError(t, err)
	require.NotNil(t, evOK)
	assert.Equal(t, "partial", evOK.Status)
	assert.False(t, evOK.CostFinalized)

	// 2. Sync settlement (Settle1RFullUpstreamCost) rejects contradictory partial+finalized as anomaly_blocked.
	user := &model.User{Username: "u-na3-contra", AffCode: "aff-na3-contra", Quota: 100000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-na3-contra", Name: "tok-na3", RemainQuota: 100000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	reqSync := "req-na3-sync-contra"
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqSync, string(makeValidEvidenceJSON(reqSync, map[string]any{
		"status":         "partial",
		"cost_finalized": true,
		"cost_amount":    "0.01",
	})), 5*time.Minute).Err())

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqSync)
	ri := &relaycommon.RelayInfo{
		RequestId:       reqSync,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "route-cost",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId:      71,
			ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
		},
	}
	require.Nil(t, PreConsumeBilling(c, 8000, ri))
	res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, 600)
	require.NotNil(t, res)
	assert.Equal(t, "anomaly_blocked", res.BillingStatus)
	assert.Equal(t, 8000, res.Quota)

	// 3. Compensator (ProcessPendingBillingEvidenceOnce) also blocks contradictory partial+finalized.
	reqPend := "req-na3-pend-contra"
	require.NoError(t, db.Create(&model.Log{
		UserId:    user.Id,
		RequestId: reqPend,
		Type:      model.LogTypeConsume,
		ChannelId: 71,
		ModelName: "gpt-5",
		Quota:     8000,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	require.NoError(t, EnqueuePendingBillingEvidence(rdb, PendingBillingMeta{
		RequestID:          reqPend,
		UserID:             user.Id,
		TokenID:            token.Id,
		ChannelID:          71,
		ModelName:          "gpt-5",
		PreConsumedQuota:   8000,
		FallbackFloorQuota: 600,
		Markup:             1.1,
	}))
	require.NoError(t, rdb.Set(ctx, BillingEvidenceKeyPrefix+reqPend, string(makeValidEvidenceJSON(reqPend, map[string]any{
		"status":         "partial",
		"cost_finalized": true,
		"cost_amount":    "0.01",
	})), 5*time.Minute).Err())

	assert.Equal(t, 1, ProcessPendingBillingEvidenceOnce(ctx, rdb))
	var updatedLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqPend).First(&updatedLog).Error)
	assert.Equal(t, 8000, updatedLog.Quota)
	var other map[string]any
	require.NoError(t, common.Unmarshal([]byte(updatedLog.Other), &other))
	assert.Equal(t, "anomaly_blocked", other["billing_status"])
}

func TestNA3_DisconnectCaseCClampsFallbackFloor(t *testing.T) {
	db, _, rdb := setup1RTestDBAndRedis(t)
	prevQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() {
		common.QuotaPerUnit = prevQuotaPerUnit
	})
	t.Setenv("ZZ_BILLING_DISCONNECT_GRACE_MS", "20")

	user := &model.User{Username: "u-na3-clamp", AffCode: "aff-na3-clamp", Quota: 5000000, Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{UserId: user.Id, Key: "sk-na3-clamp", Name: "tok-na3-clamp", RemainQuota: 5000000, Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(token).Error)

	newDisconnectedCtxAndRelay := func(reqID string, preConsume int) (*gin.Context, *relaycommon.RelayInfo) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Set(common.RequestIdKey, reqID)
		ss := relaycommon.NewStreamStatus()
		ss.SetEndReason(relaycommon.StreamEndReasonClientGone, context.Canceled)
		ss.RequireTerminal()
		ri := &relaycommon.RelayInfo{
			RequestId:       reqID,
			UserId:          user.Id,
			TokenId:         token.Id,
			TokenKey:        token.Key,
			OriginModelName: "gpt-5",
			UsingGroup:      "route-quality",
			RelayFormat:     types.RelayFormatOpenAI,
			RelayMode:       relayconstant.RelayModeChatCompletions,
			IsStream:        true,
			StreamStatus:    ss,
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelId:      72,
				ChannelSetting: dto.ChannelSettings{UpstreamCostBilling: true, UpstreamCostMarkup: 1.1},
			},
		}
		if preConsume > 0 {
			require.Nil(t, PreConsumeBilling(c, preConsume, ri))
		}
		return c, ri
	}

	t.Run("preconsume_positive_clamps_oversized_fallback_to_held_quota", func(t *testing.T) {
		c, ri := newDisconnectedCtxAndRelay("req-na3-disc-clamp-held", 8000)
		res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 20000, CompletionTokens: 5000}, 25000)
		require.NotNil(t, res)
		assert.Equal(t, "disconnect_partial", res.BillingStatus)
		assert.Equal(t, 8000, res.Quota, "Case C must clamp fallbackFloorQuota to heldQuota when preConsumedQuota > 0")
	})

	t.Run("preconsume_positive_preserves_smaller_fallback_floor", func(t *testing.T) {
		c, ri := newDisconnectedCtxAndRelay("req-na3-disc-under-held", 8000)
		res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 100, CompletionTokens: 50}, 1500)
		require.NotNil(t, res)
		assert.Equal(t, "disconnect_partial", res.BillingStatus)
		assert.Equal(t, 1500, res.Quota)
	})

	t.Run("zero_preconsume_clamps_oversized_fallback_to_max_cap", func(t *testing.T) {
		t.Setenv("ZZ_QUALITY_FAILOVER_MAX_ESTIMATED_COST_USD", "2.5") // $2.5 * 500000 = 1,250,000
		c, ri := newDisconnectedCtxAndRelay("req-na3-disc-zero-preconsume-cap", 0)
		res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 100000, CompletionTokens: 50000}, 9_000_000)
		require.NotNil(t, res)
		assert.Equal(t, "disconnect_partial", res.BillingStatus)
		assert.Equal(t, 1_250_000, res.Quota, "Case C must clamp fallbackFloorQuota to GetMaxFallbackFloorQuota() when preConsumedQuota == 0")
	})

	t.Run("zero_preconsume_preserves_fallback_within_max_cap", func(t *testing.T) {
		t.Setenv("ZZ_QUALITY_FAILOVER_MAX_ESTIMATED_COST_USD", "2.5")
		c, ri := newDisconnectedCtxAndRelay("req-na3-disc-zero-preconsume-ok", 0)
		res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 1000, CompletionTokens: 500}, 5000)
		require.NotNil(t, res)
		assert.Equal(t, "disconnect_partial", res.BillingStatus)
		assert.Equal(t, 5000, res.Quota)
	})

	t.Run("disconnected_with_nonfinal_partial_evidence_also_clamps_to_held_quota", func(t *testing.T) {
		reqID := "req-na3-disc-partial-ev"
		require.NoError(t, rdb.Set(context.Background(), BillingEvidenceKeyPrefix+reqID, string(makeValidEvidenceJSON(reqID, map[string]any{
			"status":         "partial",
			"cost_finalized": false,
			"cost_amount":    "0.05",
		})), 5*time.Minute).Err())
		c, ri := newDisconnectedCtxAndRelay(reqID, 6000)
		res := Settle1RFullUpstreamCost(c, ri, &dto.Usage{PromptTokens: 10000, CompletionTokens: 2000}, 19000)
		require.NotNil(t, res)
		assert.Equal(t, "disconnect_partial", res.BillingStatus)
		assert.Equal(t, 6000, res.Quota)
		assert.Equal(t, "dep-gpt5-01", res.FinalModelID)
	})

	t.Run("negative_fallback_with_positive_usage_uses_held_or_min_one", func(t *testing.T) {
		c1, ri1 := newDisconnectedCtxAndRelay("req-na3-disc-neg-held", 4000)
		res1 := Settle1RFullUpstreamCost(c1, ri1, &dto.Usage{PromptTokens: 50, CompletionTokens: 10}, -100)
		require.NotNil(t, res1)
		assert.Equal(t, "disconnect_partial", res1.BillingStatus)
		assert.Equal(t, 4000, res1.Quota)

		c2, ri2 := newDisconnectedCtxAndRelay("req-na3-disc-neg-zero-held", 0)
		res2 := Settle1RFullUpstreamCost(c2, ri2, &dto.Usage{PromptTokens: 50, CompletionTokens: 10}, -100)
		require.NotNil(t, res2)
		assert.Equal(t, "disconnect_partial", res2.BillingStatus)
		assert.Equal(t, 1, res2.Quota)
	})
}

func TestSubscriptionPostConsumeRejectedByAmountTotalKeepsThreeLedgersConsistent(t *testing.T) {
	db, _, _ := setup1RTestDBAndRedis(t)
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPreConsumeRecord{}))

	user := &model.User{
		Username: "u-b2-sub-df12",
		AffCode:  "aff-b2-df12",
		Quota:    100000,
		Status:   common.UserStatusEnabled,
		Setting:  `{"billing_preference":"subscription_only"}`,
	}
	require.NoError(t, db.Create(user).Error)
	token := &model.Token{
		UserId:         user.Id,
		Key:            "sk-b2-sub-df12",
		Name:           "tok-b2-df12",
		RemainQuota:    100000,
		UsedQuota:      0,
		UnlimitedQuota: false,
		Status:         common.TokenStatusEnabled,
	}
	require.NoError(t, db.Create(token).Error)
	ch := &model.Channel{
		Name:   "ch-b2-df12",
		Key:    "k",
		Type:   1,
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "gpt-5",
	}
	require.NoError(t, db.Create(ch).Error)
	now := model.GetDBTimestamp()
	plan := &model.SubscriptionPlan{
		Title:               "b2-df12-plan",
		DurationUnit:        model.SubscriptionDurationDay,
		DurationValue:       1,
		TotalAmount:         1000,
		AllowWalletOverflow: common.GetPointer(false),
	}
	require.NoError(t, db.Create(plan).Error)
	sub := &model.UserSubscription{
		UserId:              user.Id,
		PlanId:              plan.Id,
		AmountTotal:         1000,
		AmountUsed:          600,
		StartTime:           now - 60,
		EndTime:             now + 86400,
		Status:              "active",
		AllowWalletOverflow: false,
	}
	require.NoError(t, db.Create(sub).Error)

	reqID := "req-b2-df12-1"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Set(common.RequestIdKey, reqID)
	c.Set("token_name", token.Name)
	c.Set("token_quota", token.RemainQuota)
	c.Set("username", user.Username)

	ri := &relaycommon.RelayInfo{
		RequestId:       reqID,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "default",
		RelayFormat:     types.RelayFormatOpenAI,
		RelayMode:       relayconstant.RelayModeChatCompletions,
		StartTime:       time.Now(),
		UserSetting:     dto.UserSetting{BillingPreference: "subscription_only"},
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: ch.Id},
		PriceData: roottypes.PriceData{
			ModelRatio:      1.0,
			CompletionRatio: 1.0,
			GroupRatioInfo:  roottypes.GroupRatioInfo{GroupRatio: 1.0},
		},
	}

	require.Nil(t, PreConsumeBilling(c, 300, ri))
	// Pre-consume holds 300: sub.AmountUsed = 900, remain = 100.
	// Actual usage is 500 (delta = +200), which exceeds AmountTotal=1000.
	PostTextConsumeQuota(c, ri, &dto.Usage{PromptTokens: 200, CompletionTokens: 300, TotalTokens: 500}, nil)

	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	var gotToken model.Token
	require.NoError(t, db.First(&gotToken, token.Id).Error)
	var gotSub model.UserSubscription
	require.NoError(t, db.First(&gotSub, sub.Id).Error)
	var gotLog model.Log
	require.NoError(t, db.Where("request_id = ?", reqID).First(&gotLog).Error)

	subDelta := gotSub.AmountUsed - 600
	assert.Equal(t, int64(300), subDelta, "rejected delta must leave subscription at pre-consumed level")
	assert.Equal(t, 100000, gotUser.Quota, "wallet quota must remain untouched for subscription_only")
	assert.Equal(t, int(subDelta), gotUser.UsedQuota, "user.used_quota must match subscription delta")
	assert.Equal(t, int(subDelta), gotToken.UsedQuota, "token.used_quota must match subscription delta")
	assert.Equal(t, 100000-int(subDelta), gotToken.RemainQuota, "token.remain_quota must match subscription delta")
	assert.Equal(t, int(subDelta), gotLog.Quota, "consume log quota must match settled three-ledger delta")

	// Also verify synchronous Refund restores pre-consume immediately before returning.
	reqID2 := "req-b2-sync-refund"
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c2.Set(common.RequestIdKey, reqID2)
	c2.Set("token_name", token.Name)
	c2.Set("token_quota", gotToken.RemainQuota)
	ri2 := &relaycommon.RelayInfo{
		RequestId:       reqID2,
		UserId:          user.Id,
		TokenId:         token.Id,
		TokenKey:        token.Key,
		OriginModelName: "gpt-5",
		UsingGroup:      "default",
		UserSetting:     dto.UserSetting{BillingPreference: "subscription_only"},
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: ch.Id},
	}
	require.Nil(t, PreConsumeBilling(c2, 50, ri2))
	ri2.Billing.Refund(c2)
	var afterSub model.UserSubscription
	require.NoError(t, db.First(&afterSub, sub.Id).Error)
	var afterTok model.Token
	require.NoError(t, db.First(&afterTok, token.Id).Error)
	assert.Equal(t, gotSub.AmountUsed, afterSub.AmountUsed, "sync Refund must restore subscription immediately")
	assert.Equal(t, gotToken.RemainQuota, afterTok.RemainQuota, "sync Refund must restore token remain_quota immediately")
}
