package service

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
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
