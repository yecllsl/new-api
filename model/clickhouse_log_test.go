package model

import (
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestIsClickHouseDSN(t *testing.T) {
	cases := []struct {
		dsn  string
		want bool
	}{
		{"clickhouse://default:pass@localhost:9000/logs", true},
		{"tcp://localhost:9000/logs", true},
		{"http://localhost:8123/logs", true},
		{"https://localhost:8443/logs", true},
		{"postgres://root:pass@localhost:5432/db", false},
		{"postgresql://root:pass@localhost:5432/db", false},
		{"root:pass@tcp(localhost:3306)/db", false},
		{"local", false},
		{"", false},
	}
	for _, c := range cases {
		assert.Equalf(t, c.want, isClickHouseDSN(c.dsn), "dsn=%q", c.dsn)
	}
}

func TestNormalizeClickHouseDSN(t *testing.T) {
	// https without secure gets secure=true appended
	normalized := normalizeClickHouseDSN("https://default:pass@localhost:8443/logs")
	assert.Contains(t, normalized, "secure=true")
	assert.True(t, strings.HasPrefix(normalized, "https://"))

	// https that already specifies secure is left untouched
	assert.Equal(t,
		"https://localhost:8443/logs?secure=false",
		normalizeClickHouseDSN("https://localhost:8443/logs?secure=false"),
	)

	// non-https schemes are returned verbatim
	assert.Equal(t, "clickhouse://localhost:9000/logs", normalizeClickHouseDSN("clickhouse://localhost:9000/logs"))
	assert.Equal(t, "tcp://localhost:9000/logs", normalizeClickHouseDSN("tcp://localhost:9000/logs"))
}

func TestChooseDBRejectsClickHouseForMainDatabase(t *testing.T) {
	original, had := os.LookupEnv("SQL_DSN")
	t.Cleanup(func() {
		if had {
			require.NoError(t, os.Setenv("SQL_DSN", original))
		} else {
			require.NoError(t, os.Unsetenv("SQL_DSN"))
		}
	})
	require.NoError(t, os.Setenv("SQL_DSN", "clickhouse://default:pass@localhost:9000/logs"))

	db, dbType, err := chooseDB("SQL_DSN", false)
	require.Error(t, err)
	assert.Nil(t, db)
	assert.Equal(t, common.DatabaseType(""), dbType)
	assert.Contains(t, err.Error(), "does not support ClickHouse")
}

func TestClickHouseLogTTLExpression(t *testing.T) {
	assert.Equal(t, "", clickHouseLogTTLExpression(0))
	assert.Equal(t, "", clickHouseLogTTLExpression(-5))
	assert.Equal(t, "toDateTime(created_at) + INTERVAL 30 DAY DELETE", clickHouseLogTTLExpression(30))
}

func TestClickHouseLogTTLClause(t *testing.T) {
	assert.Equal(t, "", clickHouseLogTTLClause(0))
	assert.Equal(t, "\nTTL toDateTime(created_at) + INTERVAL 7 DAY DELETE", clickHouseLogTTLClause(7))
}

func TestClickHouseLogCreateTableSQL(t *testing.T) {
	withoutTTL := clickHouseLogCreateTableSQL(0)
	assert.Contains(t, withoutTTL, "CREATE TABLE IF NOT EXISTS logs")
	assert.Contains(t, withoutTTL, "ENGINE = MergeTree()")
	assert.Contains(t, withoutTTL, "PARTITION BY toYYYYMM(toDateTime(created_at))")
	assert.Contains(t, withoutTTL, "ORDER BY (created_at, request_id)")
	assert.NotContains(t, withoutTTL, "TTL ")

	withTTL := clickHouseLogCreateTableSQL(30)
	assert.Contains(t, withTTL, "ORDER BY (created_at, request_id)")
	assert.Contains(t, withTTL, "TTL toDateTime(created_at) + INTERVAL 30 DAY DELETE")
}

func TestClickHouseCreateTableHasTTL(t *testing.T) {
	assert.True(t, clickHouseCreateTableHasTTL("CREATE TABLE logs (...)\nTTL toDateTime(created_at) + INTERVAL 30 DAY DELETE"))
	assert.True(t, clickHouseCreateTableHasTTL("CREATE TABLE logs (...) TTL toDateTime(created_at)"))
	assert.False(t, clickHouseCreateTableHasTTL("CREATE TABLE logs (...)\nORDER BY (created_at, request_id)"))
}

func TestClickHouseLogOrder(t *testing.T) {
	assert.Equal(t, "created_at desc, request_id desc", clickHouseLogOrder(""))
	assert.Equal(t, "logs.created_at desc, logs.request_id desc", clickHouseLogOrder("logs."))
}

func TestBuildLogLikeConditionUsesStandardEscape(t *testing.T) {
	originalLogDatabaseType := common.LogDatabaseType()
	t.Cleanup(func() {
		common.SetLogDatabaseType(originalLogDatabaseType)
	})
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)

	condition, pattern, err := buildLogLikeCondition("logs.model_name", "gpt_4%")

	require.NoError(t, err)
	assert.Equal(t, "logs.model_name LIKE ? ESCAPE '!'", condition)
	assert.Equal(t, "gpt!_4%", pattern)
}

func TestBuildLogLikeConditionUsesClickHouseEscaping(t *testing.T) {
	originalLogDatabaseType := common.LogDatabaseType()
	t.Cleanup(func() {
		common.SetLogDatabaseType(originalLogDatabaseType)
	})
	common.SetLogDatabaseType(common.DatabaseTypeClickHouse)

	condition, pattern, err := buildLogLikeCondition("logs.model_name", `gpt_4\mini%`)

	require.NoError(t, err)
	assert.Equal(t, "logs.model_name LIKE ?", condition)
	assert.Equal(t, `gpt\_4\\mini%`, pattern)
}

func TestEnsureLogRequestId(t *testing.T) {
	empty := &Log{}
	ensureLogRequestId(empty)
	assert.NotEmpty(t, empty.RequestId, "empty request id should be backfilled")

	existing := &Log{RequestId: "fixed-request-id"}
	ensureLogRequestId(existing)
	assert.Equal(t, "fixed-request-id", existing.RequestId, "existing request id must be preserved")

	assert.NotPanics(t, func() { ensureLogRequestId(nil) })
}

func TestAssignDisplayLogIds(t *testing.T) {
	logs := []*Log{{}, {}, {}}

	assignDisplayLogIds(logs, 0)
	assert.Equal(t, []int{1, 2, 3}, []int{logs[0].Id, logs[1].Id, logs[2].Id})

	assignDisplayLogIds(logs, 20)
	assert.Equal(t, []int{21, 22, 23}, []int{logs[0].Id, logs[1].Id, logs[2].Id})

	assert.NotPanics(t, func() { assignDisplayLogIds(nil, 0) })
}

func TestMergeAndUpdatePendingConsumeLogByRequestID_ReturnsNotFoundWhenMissing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Log{}))

	prevLogDB := LOG_DB
	prevLogType := common.LogDatabaseType()
	LOG_DB = db
	common.SetLogDatabaseType(common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		LOG_DB = prevLogDB
		common.SetLogDatabaseType(prevLogType)
	})

	err = MergeAndUpdatePendingConsumeLogByRequestID("nonexistent-req-id", 123, map[string]any{"billing_status": "settled"})
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

func TestAdjustQuotaDataDelta_UpdatesCacheAndFlushedDBWithoutIncrementingCount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&QuotaData{}))

	prevDB := DB
	DB = db
	CacheQuotaDataLock.Lock()
	prevCache := CacheQuotaData
	CacheQuotaData = make(map[string]*QuotaData)
	CacheQuotaDataLock.Unlock()
	t.Cleanup(func() {
		DB = prevDB
		CacheQuotaDataLock.Lock()
		CacheQuotaData = prevCache
		CacheQuotaDataLock.Unlock()
	})

	baseParams := QuotaDataLogParams{
		UserID:    7,
		Username:  "alice",
		ModelName: "gpt-5",
		Quota:     8000,
		CreatedAt: 1700000100,
		TokenUsed: 150,
		UseGroup:  "route-cost",
		TokenID:   11,
		ChannelID: 3,
		NodeName:  "node-a",
	}
	// 1. In-memory CacheQuotaData bucket
	LogQuotaData(baseParams)
	AdjustQuotaDataDelta(QuotaDataLogParams{
		UserID:    7,
		Username:  "alice",
		ModelName: "gpt-5",
		Quota:     -2500,
		CreatedAt: 1700000200, // same hour
		UseGroup:  "route-cost",
		TokenID:   11,
		ChannelID: 3,
		NodeName:  "node-a",
	})
	CacheQuotaDataLock.Lock()
	require.Len(t, CacheQuotaData, 1)
	for _, qd := range CacheQuotaData {
		assert.Equal(t, 1, qd.Count)
		assert.Equal(t, 5500, qd.Quota)
	}
	CacheQuotaDataLock.Unlock()

	// 2. Flush to DB and apply another delta -> DB quota updated, count stays 1
	SaveQuotaDataCache()
	AdjustQuotaDataDelta(QuotaDataLogParams{
		UserID:    7,
		Username:  "alice",
		ModelName: "gpt-5",
		Quota:     500,
		CreatedAt: 1700000300,
		UseGroup:  "route-cost",
		TokenID:   11,
		ChannelID: 3,
		NodeName:  "node-a",
	})
	var row QuotaData
	require.NoError(t, db.First(&row).Error)
	assert.Equal(t, 1, row.Count)
	assert.Equal(t, 6000, row.Quota)
}

func TestClickHouseAuditLogNativeJSONSupported_RetriesAfterTransientFailure(t *testing.T) {
	chAuditNativeJSONMu.Lock()
	prevProbed, prevSupported := chAuditNativeJSONProbed, chAuditNativeJSONSupported
	chAuditNativeJSONProbed, chAuditNativeJSONSupported = false, false
	chAuditNativeJSONMu.Unlock()
	t.Cleanup(func() {
		chAuditNativeJSONMu.Lock()
		chAuditNativeJSONProbed, chAuditNativeJSONSupported = prevProbed, prevSupported
		chAuditNativeJSONMu.Unlock()
	})

	// 1. First probe against broken DB fails -> must NOT cache probed=true.
	brokenDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := brokenDB.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	assert.False(t, clickHouseAuditLogNativeJSONSupported(brokenDB))
	chAuditNativeJSONMu.Lock()
	assert.False(t, chAuditNativeJSONProbed)
	chAuditNativeJSONMu.Unlock()

	// 2. Second probe against a working DB (with mock system.settings table) succeeds and caches true.
	okDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, okDB.Exec("CREATE TABLE `system.settings` (name TEXT)").Error)
	// SQLite doesn't have schema `system` unless attached, so attach in-memory DB as `system`.
	require.NoError(t, okDB.Exec("ATTACH DATABASE ':memory:' AS system").Error)
	require.NoError(t, okDB.Exec("CREATE TABLE system.settings (name TEXT)").Error)
	require.NoError(t, okDB.Exec("INSERT INTO system.settings (name) VALUES ('output_format_native_write_json_as_string')").Error)

	assert.True(t, clickHouseAuditLogNativeJSONSupported(okDB))
	chAuditNativeJSONMu.Lock()
	assert.True(t, chAuditNativeJSONProbed)
	assert.True(t, chAuditNativeJSONSupported)
	chAuditNativeJSONMu.Unlock()
}
