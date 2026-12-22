package model

import (
	"context"
	"database/sql"
	"net/url"
	"os"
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

func TestPendingBilling_LivePG(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("ZZ_LIVE_PG_DSN"))
	if dsn == "" {
		t.Skip("ZZ_LIVE_PG_DSN not set; skipping live PostgreSQL integration test")
	}

	pgDB, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pgSQLDB, err := pgDB.DB()
	require.NoError(t, err)

	var pgVersion string
	require.NoError(t, pgDB.Raw("SELECT version()").Scan(&pgVersion).Error)
	t.Logf("Connected live PostgreSQL: %s", pgVersion)

	prevDB, prevLogDB := DB, LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevRedis := common.RedisEnabled
	prevBatch := common.BatchUpdateEnabled
	prevQuotaPerUnit := common.QuotaPerUnit

	DB = pgDB
	LOG_DB = pgDB
	common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.QuotaPerUnit = 500000
	initCol()

	pendingSettlementMigrateMu.Lock()
	prevEnsured := ensuredSettlementSQLDB
	ensuredSettlementSQLDB = nil
	pendingSettlementMigrateMu.Unlock()

	t.Cleanup(func() {
		pendingSettlementMigrateMu.Lock()
		ensuredSettlementSQLDB = prevEnsured
		pendingSettlementMigrateMu.Unlock()
		DB = prevDB
		LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMainType, prevLogType)
		common.RedisEnabled = prevRedis
		common.BatchUpdateEnabled = prevBatch
		common.QuotaPerUnit = prevQuotaPerUnit
		initCol()
		_ = pgSQLDB.Close()
	})

	require.NoError(t, pgDB.AutoMigrate(&User{}, &Token{}, &Channel{}, &Log{}, &TopUp{}, &QuotaData{}, &UserSubscription{}))

	// 1. EnsurePendingBillingSettlementTable fresh creation + repeat startup idempotency + PG schema/PK/index check.
	require.NoError(t, EnsurePendingBillingSettlementTable())
	pendingSettlementMigrateMu.Lock()
	ensuredSettlementSQLDB = nil
	pendingSettlementMigrateMu.Unlock()
	require.NoError(t, EnsurePendingBillingSettlementTable())
	// Also verify direct GORM AutoMigrate repeat idempotency on PG.
	require.NoError(t, pgDB.AutoMigrate(&PendingBillingSettlement{}))
	assert.True(t, pgDB.Migrator().HasTable(&PendingBillingSettlement{}))

	var pkColumns []string
	require.NoError(t, pgDB.Raw(`
		SELECT kcu.column_name
		FROM information_schema.table_constraints tc
		JOIN information_schema.key_column_usage kcu
		  ON tc.constraint_name = kcu.constraint_name
		 AND tc.table_schema = kcu.table_schema
		WHERE tc.table_name = 'zz_pending_billing_settlements'
		  AND tc.constraint_type = 'PRIMARY KEY'
	`).Scan(&pkColumns).Error)
	assert.Equal(t, []string{"request_id"}, pkColumns)

	var indexNames []string
	require.NoError(t, pgDB.Raw(`
		SELECT indexname
		FROM pg_indexes
		WHERE tablename = 'zz_pending_billing_settlements'
	`).Scan(&indexNames).Error)
	assert.Contains(t, indexNames, "idx_zz_pbs_created_at")

	var colNames []string
	require.NoError(t, pgDB.Raw(`
		SELECT column_name
		FROM information_schema.columns
		WHERE table_name = 'zz_pending_billing_settlements'
	`).Scan(&colNames).Error)
	for _, wantCol := range []string{"request_id", "claim_token", "event_id", "attempt_id", "user_id", "token_id", "channel_id", "settled_quota", "delta", "created_at_unix"} {
		assert.Contains(t, colNames, wantCol)
	}
	t.Logf("PG schema verified: pk=%v indexes=%v columns=%d", pkColumns, indexNames, len(colNames))

	// Seed user, token, channel on live PG.
	user := User{Username: "pg_live_user", AffCode: "aff_pg_live", Quota: 92000, UsedQuota: 8000, Status: common.UserStatusEnabled}
	require.NoError(t, pgDB.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "sk_pg_live_key", Name: "pg_tok", RemainQuota: 92000, UsedQuota: 8000, Status: common.TokenStatusEnabled}
	require.NoError(t, pgDB.Create(&token).Error)
	ch := Channel{Name: "pg_live_ch", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 8000}
	require.NoError(t, pgDB.Create(&ch).Error)

	// 2. ApplyPendingBillingQuotaDeltaTxWithReceipt: commit + duplicate ON CONFLICT/FOR UPDATE + rollback on error.
	res1, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "pg-req-commit-1",
		EventID:      "pg-evt-1",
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

	var gotUser User
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 89000, gotUser.Quota)
	assert.Equal(t, 11000, gotUser.UsedQuota)
	var gotToken Token
	require.NoError(t, pgDB.First(&gotToken, token.Id).Error)
	assert.Equal(t, 89000, gotToken.RemainQuota)
	assert.Equal(t, 11000, gotToken.UsedQuota)
	var gotCh Channel
	require.NoError(t, pgDB.First(&gotCh, ch.Id).Error)
	assert.Equal(t, int64(11000), gotCh.UsedQuota)

	// Duplicate receipt conflict with different delta MUST short-circuit (AlreadySettled=true, zero mutation).
	resDup, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "pg-req-commit-1",
		EventID:      "pg-evt-1-dup",
		AttemptID:    "att-2",
		SettledQuota: 2000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        -6000,
	})
	require.NoError(t, err)
	assert.True(t, resDup.AlreadySettled)
	assert.Equal(t, 11000, resDup.SettledQuota)
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 89000, gotUser.Quota)

	// Rollback on error: inject a PG BEFORE UPDATE trigger on tokens -> both quota and receipt MUST roll back.
	require.NoError(t, pgDB.Exec(`
		CREATE OR REPLACE FUNCTION zz_fail_token_update() RETURNS trigger AS $$
		BEGIN
			RAISE EXCEPTION 'injected pg token update failure';
		END;
		$$ LANGUAGE plpgsql;
	`).Error)
	require.NoError(t, pgDB.Exec(`CREATE TRIGGER zz_trg_fail_token BEFORE UPDATE ON tokens FOR EACH ROW EXECUTE FUNCTION zz_fail_token_update();`).Error)

	_, err = ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "pg-req-rollback-1",
		EventID:      "pg-evt-rb",
		AttemptID:    "att-1",
		SettledQuota: 13000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        2000,
	})
	require.Error(t, err)
	require.NoError(t, pgDB.Exec(`DROP TRIGGER zz_trg_fail_token ON tokens;`).Error)
	require.NoError(t, pgDB.Exec(`DROP FUNCTION zz_fail_token_update();`).Error)

	_, found, err := GetPendingBillingSettlement("pg-req-rollback-1")
	require.NoError(t, err)
	assert.False(t, found, "rolled-back PG tx must not leave receipt row")
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 89000, gotUser.Quota)

	// Retry after trigger removal succeeds cleanly.
	resRetry, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "pg-req-rollback-1",
		EventID:      "pg-evt-rb",
		AttemptID:    "att-1",
		SettledQuota: 13000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        2000,
	})
	require.NoError(t, err)
	assert.False(t, resRetry.AlreadySettled)
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000, gotUser.Quota)

	// 3. MergeAndUpdatePendingConsumeLogByRequestID initial update + identical-value idempotent retry on PG.
	logReqID := "pg-req-log-merge-1"
	require.NoError(t, pgDB.Create(&Log{
		UserId:    user.Id,
		RequestId: logReqID,
		Type:      LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     8000,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	mergeFields := map[string]any{
		"billing_status":       "settled",
		"billing_price_source": "provider_reported",
		"final_model_id":       "dep-pg-01",
	}
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(logReqID, 11000, mergeFields))
	// Identical-value retry succeeds with 0 errors.
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(logReqID, 11000, mergeFields))
	var gotLog Log
	require.NoError(t, pgDB.Where("request_id = ? AND type = ?", logReqID, LogTypeConsume).First(&gotLog).Error)
	assert.Equal(t, 11000, gotLog.Quota)
	assert.Contains(t, gotLog.Other, `"settled"`)
	assert.ErrorIs(t, MergeAndUpdatePendingConsumeLogByRequestID("pg-req-log-missing", 1000, mergeFields), gorm.ErrRecordNotFound)

	// 4. RechargeEpayWithMoney on live PG: money-mismatch rejection + exact-money commit + idempotent replay.
	epayOrder := TopUp{
		UserId:          user.Id,
		Amount:          5,
		Money:           50.00,
		TradeNo:         "PG-EPAY-LIVE-001",
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, pgDB.Create(&epayOrder).Error)

	for _, badMoney := range []string{"0.01", "49.99", "50.01", "", "abc", "-50.00", "49.995"} {
		alreadyDone, epayErr := RechargeEpayWithMoney(epayOrder.TradeNo, "alipay", badMoney, "127.0.0.1")
		require.ErrorIs(t, epayErr, ErrTopUpAmountMismatch)
		assert.False(t, alreadyDone)
	}
	var gotOrder TopUp
	require.NoError(t, pgDB.Where("trade_no = ?", epayOrder.TradeNo).First(&gotOrder).Error)
	assert.Equal(t, common.TopUpStatusPending, gotOrder.Status)
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000, gotUser.Quota)

	alreadyDone, err := RechargeEpayWithMoney(epayOrder.TradeNo, "alipay", "50.00", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	require.NoError(t, pgDB.Where("trade_no = ?", epayOrder.TradeNo).First(&gotOrder).Error)
	assert.Equal(t, common.TopUpStatusSuccess, gotOrder.Status)
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000+5*500000, gotUser.Quota)

	alreadyDone, err = RechargeEpayWithMoney(epayOrder.TradeNo, "alipay", "50", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	require.NoError(t, pgDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000+5*500000, gotUser.Quota)
}

func normalizeLiveMySQLDSN(raw string) string {
	base, query, hasQuery := strings.Cut(strings.TrimSpace(raw), "?")
	vals, err := url.ParseQuery(query)
	if err != nil || !hasQuery {
		vals = url.Values{}
	}
	vals.Set("parseTime", "true")
	vals.Set("clientFoundRows", "false")
	if vals.Get("charset") == "" {
		vals.Set("charset", "utf8mb4")
	}
	return base + "?" + vals.Encode()
}

func TestPendingBilling_LiveMySQL(t *testing.T) {
	rawDSN := strings.TrimSpace(os.Getenv("ZZ_LIVE_MYSQL_DSN"))
	if rawDSN == "" {
		t.Skip("ZZ_LIVE_MYSQL_DSN not set; skipping live MySQL integration test")
	}

	dsn := normalizeLiveMySQLDSN(rawDSN)
	mysqlDB, err := gorm.Open(
		mysqlMigrationDialector{mysql.Dialector{Config: &mysql.Config{DSN: dsn}}},
		&gorm.Config{},
	)
	require.NoError(t, err)
	mysqlSQLDB, err := mysqlDB.DB()
	require.NoError(t, err)

	var mysqlVersion string
	require.NoError(t, mysqlDB.Raw("SELECT VERSION()").Scan(&mysqlVersion).Error)
	t.Logf("Connected live MySQL (clientFoundRows=false): %s", mysqlVersion)

	prevDB, prevLogDB := DB, LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevRedis := common.RedisEnabled
	prevBatch := common.BatchUpdateEnabled
	prevQuotaPerUnit := common.QuotaPerUnit

	DB = mysqlDB
	LOG_DB = mysqlDB
	common.SetDatabaseTypes(common.DatabaseTypeMySQL, common.DatabaseTypeMySQL)
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	common.QuotaPerUnit = 500000
	initCol()

	pendingSettlementMigrateMu.Lock()
	prevEnsured := ensuredSettlementSQLDB
	ensuredSettlementSQLDB = nil
	pendingSettlementMigrateMu.Unlock()

	t.Cleanup(func() {
		_ = mysqlDB.Exec("DROP TRIGGER IF EXISTS zz_trg_fail_token").Error
		pendingSettlementMigrateMu.Lock()
		ensuredSettlementSQLDB = prevEnsured
		pendingSettlementMigrateMu.Unlock()
		DB = prevDB
		LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMainType, prevLogType)
		common.RedisEnabled = prevRedis
		common.BatchUpdateEnabled = prevBatch
		common.QuotaPerUnit = prevQuotaPerUnit
		initCol()
		_ = mysqlSQLDB.Close()
	})

	require.NoError(t, mysqlDB.AutoMigrate(&User{}, &Token{}, &Channel{}, &Log{}, &TopUp{}, &QuotaData{}, &UserSubscription{}))
	_ = mysqlDB.Exec("DROP TRIGGER IF EXISTS zz_trg_fail_token").Error

	// 1. EnsurePendingBillingSettlementTable fresh creation + repeat startup idempotency + MySQL schema/PK/index check.
	require.NoError(t, EnsurePendingBillingSettlementTable())
	pendingSettlementMigrateMu.Lock()
	ensuredSettlementSQLDB = nil
	pendingSettlementMigrateMu.Unlock()
	require.NoError(t, EnsurePendingBillingSettlementTable())
	require.NoError(t, mysqlDB.AutoMigrate(&PendingBillingSettlement{}))
	assert.True(t, mysqlDB.Migrator().HasTable(&PendingBillingSettlement{}))

	var pkColumns []string
	require.NoError(t, mysqlDB.Raw(`
		SELECT column_name
		FROM information_schema.statistics
		WHERE table_schema = DATABASE()
		  AND table_name = 'zz_pending_billing_settlements'
		  AND index_name = 'PRIMARY'
		ORDER BY seq_in_index
	`).Scan(&pkColumns).Error)
	assert.Equal(t, []string{"request_id"}, pkColumns)

	var indexNames []string
	require.NoError(t, mysqlDB.Raw(`
		SELECT DISTINCT index_name
		FROM information_schema.statistics
		WHERE table_schema = DATABASE()
		  AND table_name = 'zz_pending_billing_settlements'
	`).Scan(&indexNames).Error)
	assert.Contains(t, indexNames, "idx_zz_pbs_created_at")

	var colNames []string
	require.NoError(t, mysqlDB.Raw(`
		SELECT column_name
		FROM information_schema.columns
		WHERE table_schema = DATABASE()
		  AND table_name = 'zz_pending_billing_settlements'
	`).Scan(&colNames).Error)
	assert.Len(t, colNames, 10)
	for _, wantCol := range []string{"request_id", "claim_token", "event_id", "attempt_id", "user_id", "token_id", "channel_id", "settled_quota", "delta", "created_at_unix"} {
		assert.Contains(t, colNames, wantCol)
	}
	t.Logf("MySQL schema verified: pk=%v indexes=%v columns=%d", pkColumns, indexNames, len(colNames))

	// Clean prior test artifacts if ephemeral DB is reused across runs.
	_ = mysqlDB.Where("request_id LIKE ?", "mysql-req-%").Delete(&PendingBillingSettlement{}).Error
	_ = mysqlDB.Where("request_id LIKE ?", "mysql-req-%").Delete(&Log{}).Error
	_ = mysqlDB.Where("trade_no = ?", "MYSQL-EPAY-LIVE-001").Delete(&TopUp{}).Error
	_ = mysqlDB.Where("`key` = ?", "sk_mysql_live_key").Delete(&Token{}).Error
	_ = mysqlDB.Unscoped().Where("username = ?", "mysql_live_user").Delete(&User{}).Error
	_ = mysqlDB.Where("name = ?", "mysql_live_ch").Delete(&Channel{}).Error

	// Seed user, token, channel on live MySQL.
	user := User{Username: "mysql_live_user", AffCode: "aff_mysql_live", Quota: 92000, UsedQuota: 8000, Status: common.UserStatusEnabled}
	require.NoError(t, mysqlDB.Create(&user).Error)
	token := Token{UserId: user.Id, Key: "sk_mysql_live_key", Name: "mysql_tok", RemainQuota: 92000, UsedQuota: 8000, Status: common.TokenStatusEnabled}
	require.NoError(t, mysqlDB.Create(&token).Error)
	ch := Channel{Name: "mysql_live_ch", Key: "k", Type: 1, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", UsedQuota: 8000}
	require.NoError(t, mysqlDB.Create(&ch).Error)

	// 2. ApplyPendingBillingQuotaDeltaTxWithReceipt: commit + duplicate ON DUPLICATE KEY/FOR UPDATE + rollback on MySQL trigger error.
	res1, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "mysql-req-commit-1",
		EventID:      "mysql-evt-1",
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

	var gotUser User
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 89000, gotUser.Quota)
	assert.Equal(t, 11000, gotUser.UsedQuota)
	var gotToken Token
	require.NoError(t, mysqlDB.First(&gotToken, token.Id).Error)
	assert.Equal(t, 89000, gotToken.RemainQuota)
	assert.Equal(t, 11000, gotToken.UsedQuota)
	var gotCh Channel
	require.NoError(t, mysqlDB.First(&gotCh, ch.Id).Error)
	assert.Equal(t, int64(11000), gotCh.UsedQuota)

	// Duplicate receipt conflict with different delta MUST short-circuit (AlreadySettled=true, zero double charge).
	resDup, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "mysql-req-commit-1",
		EventID:      "mysql-evt-1-dup",
		AttemptID:    "att-2",
		SettledQuota: 2000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        -6000,
	})
	require.NoError(t, err)
	assert.True(t, resDup.AlreadySettled)
	assert.Equal(t, 11000, resDup.SettledQuota)
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 89000, gotUser.Quota)

	// Rollback on error: inject a MySQL BEFORE UPDATE trigger on tokens -> both quota and receipt MUST roll back.
	require.NoError(t, mysqlDB.Exec(`
		CREATE TRIGGER zz_trg_fail_token
		BEFORE UPDATE ON tokens
		FOR EACH ROW
		SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'injected mysql token update failure'
	`).Error)

	_, err = ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "mysql-req-rollback-1",
		EventID:      "mysql-evt-rb",
		AttemptID:    "att-1",
		SettledQuota: 13000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        2000,
	})
	require.Error(t, err)
	require.NoError(t, mysqlDB.Exec("DROP TRIGGER IF EXISTS zz_trg_fail_token").Error)

	_, found, err := GetPendingBillingSettlement("mysql-req-rollback-1")
	require.NoError(t, err)
	assert.False(t, found, "rolled-back MySQL tx must not leave receipt row")
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 89000, gotUser.Quota)

	// Retry after trigger removal commits cleanly once.
	resRetry, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(PendingBillingQuotaDeltaParams{
		RequestID:    "mysql-req-rollback-1",
		EventID:      "mysql-evt-rb",
		AttemptID:    "att-1",
		SettledQuota: 13000,
		UserID:       user.Id,
		TokenID:      token.Id,
		ChannelID:    ch.Id,
		Delta:        2000,
	})
	require.NoError(t, err)
	assert.False(t, resRetry.AlreadySettled)
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000, gotUser.Quota)

	// 3. MergeAndUpdatePendingConsumeLogByRequestID on live MySQL (clientFoundRows=false):
	//    initial update + identical-value retry + live MySQL native RowsAffected==0 path + ErrRecordNotFound.
	logReqID := "mysql-req-log-merge-1"
	require.NoError(t, mysqlDB.Create(&Log{
		UserId:    user.Id,
		RequestId: logReqID,
		Type:      LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     8000,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	mergeFields := map[string]any{
		"billing_status":       "settled",
		"billing_price_source": "provider_reported",
		"final_model_id":       "dep-mysql-01",
	}
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(logReqID, 11000, mergeFields))
	// Exact identical-value retry returns nil cleanly.
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(logReqID, 11000, mergeFields))

	var gotLog Log
	require.NoError(t, mysqlDB.Where("request_id = ? AND type = ?", logReqID, LogTypeConsume).First(&gotLog).Error)
	assert.Equal(t, 11000, gotLog.Quota)
	assert.Contains(t, gotLog.Other, `"settled"`)

	// Verify live MySQL connection truly runs with clientFoundRows=false (unchanged UPDATE => RowsAffected==0).
	directRes := mysqlDB.Model(&Log{}).
		Where("request_id = ? AND type = ?", logReqID, LogTypeConsume).
		Updates(map[string]any{"quota": 11000, "other": gotLog.Other})
	require.NoError(t, directRes.Error)
	assert.Equal(t, int64(0), directRes.RowsAffected, "live MySQL with clientFoundRows=false must report RowsAffected=0 on unchanged UPDATE")

	// Exercise the real live-MySQL RowsAffected==0 existence-recheck branch inside MergeAndUpdatePendingConsumeLogByRequestID
	// by letting a concurrent writer commit the exact same target values immediately before the UPDATE statement runs.
	raceReqID := "mysql-req-log-rows0-race"
	require.NoError(t, mysqlDB.Create(&Log{
		UserId:    user.Id,
		RequestId: raceReqID,
		Type:      LogTypeConsume,
		ChannelId: ch.Id,
		ModelName: "gpt-5",
		Quota:     8000,
		Other:     `{"billing_status":"pending_evidence","billing_contract_version":"1"}`,
	}).Error)
	preWriteCB := "test:mysql_live_rows0_concurrent_writer"
	preWrote := false
	observedZeroRows := false
	require.NoError(t, mysqlDB.Callback().Update().Before("gorm:update").Register(preWriteCB, func(tx *gorm.DB) {
		if preWrote || tx.Statement == nil || tx.Statement.Table != "logs" {
			return
		}
		destMap, ok := tx.Statement.Dest.(map[string]any)
		if !ok {
			return
		}
		targetOther, ok := destMap["other"].(string)
		if !ok {
			return
		}
		preWrote = true
		_ = mysqlDB.Session(&gorm.Session{NewDB: true}).Exec(
			"UPDATE logs SET quota = ?, other = ? WHERE request_id = ? AND type = ?",
			destMap["quota"], targetOther, raceReqID, LogTypeConsume,
		).Error
	}))
	observeCB := "test:mysql_live_rows0_observer"
	require.NoError(t, mysqlDB.Callback().Update().After("gorm:update").Register(observeCB, func(tx *gorm.DB) {
		if preWrote && tx.Statement != nil && tx.Statement.Table == "logs" && tx.RowsAffected == 0 {
			observedZeroRows = true
		}
	}))
	t.Cleanup(func() {
		_ = mysqlDB.Callback().Update().Remove(preWriteCB)
		_ = mysqlDB.Callback().Update().Remove(observeCB)
	})
	require.NoError(t, MergeAndUpdatePendingConsumeLogByRequestID(raceReqID, 11000, mergeFields))
	assert.True(t, observedZeroRows, "expected live MySQL UPDATE to natively return RowsAffected==0")
	_ = mysqlDB.Callback().Update().Remove(preWriteCB)
	_ = mysqlDB.Callback().Update().Remove(observeCB)

	assert.ErrorIs(t, MergeAndUpdatePendingConsumeLogByRequestID("mysql-req-log-missing", 1000, mergeFields), gorm.ErrRecordNotFound)

	// 4. RechargeEpayWithMoney on live MySQL: tampered money rejection + exact-money commit + idempotent replay.
	epayOrder := TopUp{
		UserId:          user.Id,
		Amount:          5,
		Money:           50.00,
		TradeNo:         "MYSQL-EPAY-LIVE-001",
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, mysqlDB.Create(&epayOrder).Error)

	for _, badMoney := range []string{"0.01", "49.99", "50.01", "", "abc", "-50.00", "49.995"} {
		alreadyDone, epayErr := RechargeEpayWithMoney(epayOrder.TradeNo, "alipay", badMoney, "127.0.0.1")
		require.ErrorIs(t, epayErr, ErrTopUpAmountMismatch)
		assert.False(t, alreadyDone)
	}
	var gotOrder TopUp
	require.NoError(t, mysqlDB.Where("trade_no = ?", epayOrder.TradeNo).First(&gotOrder).Error)
	assert.Equal(t, common.TopUpStatusPending, gotOrder.Status)
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000, gotUser.Quota)

	alreadyDone, err := RechargeEpayWithMoney(epayOrder.TradeNo, "alipay", "50.00", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	require.NoError(t, mysqlDB.Where("trade_no = ?", epayOrder.TradeNo).First(&gotOrder).Error)
	assert.Equal(t, common.TopUpStatusSuccess, gotOrder.Status)
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000+5*500000, gotUser.Quota)

	alreadyDone, err = RechargeEpayWithMoney(epayOrder.TradeNo, "alipay", "50", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	require.NoError(t, mysqlDB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 87000+5*500000, gotUser.Quota)
}
