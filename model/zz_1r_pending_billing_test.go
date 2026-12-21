package model

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type dryRunConnPool struct{}

func (dryRunConnPool) PrepareContext(context.Context, string) (*sql.Stmt, error) { return nil, nil }
func (dryRunConnPool) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, nil
}
func (dryRunConnPool) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, nil
}
func (dryRunConnPool) QueryRowContext(context.Context, string, ...any) *sql.Row { return nil }

func TestPendingBillingSettlement_DialectSQLCompatibility(t *testing.T) {
	prevMainType := common.MainDatabaseType()
	prevLogType := common.LogDatabaseType()
	t.Cleanup(func() {
		common.SetDatabaseTypes(prevMainType, prevLogType)
		initCol()
	})

	sqliteDialector := sqlite.Open(":memory:")
	mysqlDialector := mysql.New(mysql.Config{
		Conn:                      dryRunConnPool{},
		SkipInitializeWithVersion: true,
	})
	pgDialector := postgres.New(postgres.Config{
		Conn:                 dryRunConnPool{},
		PreferSimpleProtocol: true,
	})

	for _, tc := range []struct {
		name               string
		dbType             common.DatabaseType
		dialector          gorm.Dialector
		wantInsertContains string
		wantForUpdate      bool
		forbidBackticks    bool
		wantKeySelect      string
	}{
		{
			name:               "sqlite",
			dbType:             common.DatabaseTypeSQLite,
			dialector:          sqliteDialector,
			wantInsertContains: "ON CONFLICT DO NOTHING",
			wantForUpdate:      false,
			forbidBackticks:    false,
			wantKeySelect:      "`key`",
		},
		{
			name:               "mysql",
			dbType:             common.DatabaseTypeMySQL,
			dialector:          mysqlDialector,
			wantInsertContains: "ON DUPLICATE KEY UPDATE",
			wantForUpdate:      true,
			forbidBackticks:    false,
			wantKeySelect:      "`key`",
		},
		{
			name:               "postgresql",
			dbType:             common.DatabaseTypePostgreSQL,
			dialector:          pgDialector,
			wantInsertContains: "ON CONFLICT DO NOTHING",
			wantForUpdate:      true,
			forbidBackticks:    true,
			wantKeySelect:      `"key"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			common.SetDatabaseTypes(tc.dbType, tc.dbType)
			initCol()

			dryDB, err := gorm.Open(tc.dialector, &gorm.Config{
				DryRun:               true,
				DisableAutomaticPing: true,
			})
			require.NoError(t, err)

			receipt := PendingBillingSettlement{
				RequestID:     "req-dialect-1",
				ClaimToken:    "tok-1",
				EventID:       "evt-1",
				AttemptID:     "att-1",
				UserID:        1,
				TokenID:       2,
				ChannelID:     3,
				SettledQuota:  1000,
				Delta:         200,
				CreatedAtUnix: 1700000000,
			}
			insertSQL := dryDB.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt).Statement.SQL.String()
			assert.Contains(t, strings.ToUpper(insertSQL), tc.wantInsertContains)
			assert.Contains(t, insertSQL, "zz_pending_billing_settlements")
			if tc.forbidBackticks {
				assert.NotContains(t, insertSQL, "`")
				assert.Contains(t, insertSQL, "$1")
			}

			var stored PendingBillingSettlement
			lockSQL := lockForUpdate(dryDB).Where("request_id = ?", "req-dialect-1").Take(&stored).Statement.SQL.String()
			if tc.wantForUpdate {
				assert.Contains(t, strings.ToUpper(lockSQL), "FOR UPDATE")
			} else {
				assert.NotContains(t, strings.ToUpper(lockSQL), "FOR UPDATE")
			}
			if tc.forbidBackticks {
				assert.NotContains(t, lockSQL, "`")
				assert.Contains(t, lockSQL, "$1")
			}

			var tok Token
			selectTokSQL := dryDB.Select("id", pendingBillingKeyCol()).Where("id = ?", 2).Take(&tok).Statement.SQL.String()
			assert.Contains(t, selectTokSQL, tc.wantKeySelect)
			if tc.forbidBackticks {
				assert.NotContains(t, selectTokSQL, "`")
				assert.Contains(t, selectTokSQL, "$1")
			}

			updateUserSQL := dryDB.Model(&User{}).Where("id = ?", 1).Updates(map[string]any{
				"quota":      gorm.Expr("quota - ?", 200),
				"used_quota": gorm.Expr("used_quota + ?", 200),
			}).Statement.SQL.String()
			if tc.forbidBackticks {
				assert.NotContains(t, updateUserSQL, "`")
				assert.Contains(t, updateUserSQL, "$1")
			}
		})
	}
}

func TestEnsurePendingBillingSettlementTable_IdempotentTwice(t *testing.T) {
	truncateTables(t)
	pendingSettlementMigrateMu.Lock()
	ensuredSettlementSQLDB = nil
	pendingSettlementMigrateMu.Unlock()

	require.NoError(t, EnsurePendingBillingSettlementTable())
	// Reset cached pointer to exercise second startup HasTable/idempotency path.
	pendingSettlementMigrateMu.Lock()
	ensuredSettlementSQLDB = nil
	pendingSettlementMigrateMu.Unlock()
	require.NoError(t, EnsurePendingBillingSettlementTable())
	assert.True(t, DB.Migrator().HasTable(&PendingBillingSettlement{}))
}

func TestMergeAndUpdatePendingConsumeLogByRequestID_IdempotentAndMySQLZeroRowsAffected(t *testing.T) {
	truncateTables(t)
	prevLogDB := LOG_DB
	LOG_DB = DB
	t.Cleanup(func() {
		LOG_DB = prevLogDB
	})

	reqID := "req-log-mysql-rows0"
	require.NoError(t, DB.Create(&Log{
		UserId:    1,
		RequestId: reqID,
		Type:      LogTypeConsume,
		ChannelId: 1,
		ModelName: "gpt-5",
		Quota:     8000,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)

	fields := map[string]any{
		"billing_status":           "settled",
		"billing_contract_version": "1",
		"billing_price_source":     "litellm_cost_map",
	}
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(reqID, 11000, fields))
	// Exact retry with identical values short-circuits cleanly.
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(reqID, 11000, fields))

	// Simulate MySQL (without clientFoundRows=true) reporting RowsAffected=0
	// on an UPDATE whose target row exists with unchanged values.
	cbName := "test:mysql_zero_rows_affected"
	require.NoError(t, DB.Callback().Update().After("gorm:update").Register(cbName, func(tx *gorm.DB) {
		tx.RowsAffected = 0
	}))
	t.Cleanup(func() {
		_ = DB.Callback().Update().Remove(cbName)
	})
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(reqID, 12000, fields))

	// Missing row still returns gorm.ErrRecordNotFound.
	err := MergeAndUpdatePendingConsumeLogByRequestID("req-log-does-not-exist", 1000, fields)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestApplyPendingBillingQuotaDeltaTxWithReceipt_IdempotentAndRollback(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		_ = DB.Exec("DELETE FROM zz_pending_billing_settlements").Error
		common.RedisEnabled = prevRedis
		ResetDirtyPendingBillingCachesForTest()
	})

	user := createReserveTestUser(t, 92000)
	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("used_quota", 8000).Error)
	token := createReserveTestToken(t, 92000)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Updates(map[string]any{"user_id": user.Id, "used_quota": 8000}).Error)
	ch := Channel{Name: "ch-receipt", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 8000}
	require.NoError(t, DB.Create(&ch).Error)

	// 1. Failed tx rolls back both quota delta and receipt row.
	require.NoError(t, DB.Exec(`CREATE TRIGGER fail_tok_receipt BEFORE UPDATE ON tokens BEGIN SELECT RAISE(ABORT, 'tok fail'); END;`).Error)
	_, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-receipt-1",
		EventID:      "evt-1",
		AttemptID:    "att-1",
		SettledQuota: 11000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        3000,
	})
	require.Error(t, err)
	require.NoError(t, DB.Exec("DROP TRIGGER fail_tok_receipt").Error)

	_, found, err := GetPendingBillingSettlement("req-receipt-1")
	require.NoError(t, err)
	assert.False(t, found, "rolled-back tx must not leave a settlement receipt")
	assert.Equal(t, 92000, getUserQuotaFromDB(t, user.Id))

	// 2. Retry succeeds once and persists receipt atomically with quota delta.
	res1, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-receipt-1",
		EventID:      "evt-1",
		AttemptID:    "att-1",
		SettledQuota: 11000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        3000,
	})
	require.NoError(t, err)
	assert.False(t, res1.AlreadySettled)
	assert.Equal(t, 11000, res1.SettledQuota)
	assert.Equal(t, 89000, getUserQuotaFromDB(t, user.Id))

	// 3. Duplicate call (even with a different target delta) observes receipt and makes zero mutations.
	res2, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-receipt-1",
		EventID:      "evt-1",
		AttemptID:    "att-2",
		SettledQuota: 5000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        -3000,
	})
	require.NoError(t, err)
	assert.True(t, res2.AlreadySettled)
	assert.Equal(t, 11000, res2.SettledQuota)
	assert.Equal(t, 89000, getUserQuotaFromDB(t, user.Id))

	// 4. Zero-delta settlement still writes receipt so later expiry fallback cannot refund.
	resZero, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-receipt-zero",
		EventID:      "evt-zero",
		AttemptID:    "att-1",
		SettledQuota: 8000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        0,
	})
	require.NoError(t, err)
	assert.False(t, resZero.AlreadySettled)
	resZeroRetry, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-receipt-zero",
		EventID:      "expired_fallback",
		AttemptID:    "expiry",
		SettledQuota: 2000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        -6000,
	})
	require.NoError(t, err)
	assert.True(t, resZeroRetry.AlreadySettled)
	assert.Equal(t, 8000, resZeroRetry.SettledQuota)
	assert.Equal(t, 89000, getUserQuotaFromDB(t, user.Id))
}

func TestPendingBillingDirtyCacheResync_ConvergesAfterRedisRecovery(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	ResetDirtyPendingBillingCachesForTest()

	mr, err := miniredis.Run()
	require.NoError(t, err)
	healthyRDB := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	closedRDB := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0"})
	require.NoError(t, closedRDB.Close())

	prevRDB := common.RDB
	prevRedis := common.RedisEnabled
	common.RDB = healthyRDB
	common.RedisEnabled = true
	t.Cleanup(func() {
		_ = DB.Exec("DELETE FROM zz_pending_billing_settlements").Error
		ResetDirtyPendingBillingCachesForTest()
		common.RDB = prevRDB
		common.RedisEnabled = prevRedis
		_ = healthyRDB.Close()
		mr.Close()
	})

	user := createReserveTestUser(t, 100000)
	token := createReserveTestToken(t, 100000)
	require.NoError(t, DB.Model(&Token{}).Where("id = ?", token.Id).Update("user_id", user.Id).Error)

	// Hydrate valid signed user & token caches in Redis (both show 100000).
	uc, err := GetUserCache(user.Id)
	require.NoError(t, err)
	require.Equal(t, 100000, uc.Quota)
	tc, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.Equal(t, 100000, tc.RemainQuota)

	// Simulate Redis outage during post-commit cache sync for a +3000 charge.
	common.RDB = closedRDB
	_, err = ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-dirty-cache-1",
		EventID:      "evt-1",
		AttemptID:    "att-1",
		SettledQuota: 3000,
		UserID:       user.Id,
		TokenID:      token.Id,
		Delta:        3000,
	})
	require.NoError(t, err)

	dirtyUsers, dirtyTokens := DirtyPendingBillingCacheCounts()
	assert.Equal(t, 1, dirtyUsers)
	assert.Equal(t, 1, dirtyTokens)

	// Resync while Redis is still down keeps dirty targets queued.
	assert.Equal(t, 0, ResyncDirtyPendingBillingCaches(context.Background()))
	dirtyUsers, dirtyTokens = DirtyPendingBillingCacheCounts()
	assert.Equal(t, 1, dirtyUsers)
	assert.Equal(t, 1, dirtyTokens)

	// Redis recovers (still holding stale 100000 hashes!).
	common.RDB = healthyRDB
	staleUser, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 100000, staleUser.Quota, "sanity check: Redis is stale before resync")
	staleToken, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100000, staleToken.RemainQuota, "sanity check: token cache is stale before resync")

	// Resync invalidates both stale hashes cleanly.
	assert.Equal(t, 2, ResyncDirtyPendingBillingCaches(context.Background()))
	dirtyUsers, dirtyTokens = DirtyPendingBillingCacheCounts()
	assert.Equal(t, 0, dirtyUsers)
	assert.Equal(t, 0, dirtyTokens)

	// Next read re-hydrates authoritative SQL truth (97000) into Redis.
	ucAfter, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 97000, ucAfter.Quota)
	tcAfter, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	assert.Equal(t, 97000, tcAfter.RemainQuota)

	// Verify already-dirty target invalidates immediately when a follow-up tx
	// commits after Redis recovers instead of applying delta #2 to a stale hash.
	common.RDB = closedRDB
	_, err = ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-dirty-cache-2",
		EventID:      "evt-2",
		AttemptID:    "att-1",
		SettledQuota: 1000,
		UserID:       user.Id,
		TokenID:      token.Id,
		Delta:        1000,
	})
	require.NoError(t, err)
	common.RDB = healthyRDB
	_, err = ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "req-dirty-cache-3",
		EventID:      "evt-3",
		AttemptID:    "att-1",
		SettledQuota: 2000,
		UserID:       user.Id,
		TokenID:      token.Id,
		Delta:        2000,
	})
	require.NoError(t, err)
	dirtyUsers, dirtyTokens = DirtyPendingBillingCacheCounts()
	assert.Equal(t, 0, dirtyUsers)
	assert.Equal(t, 0, dirtyTokens)

	ucFinal, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 94000, ucFinal.Quota)
	tcFinal, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	assert.Equal(t, 94000, tcFinal.RemainQuota)
}
