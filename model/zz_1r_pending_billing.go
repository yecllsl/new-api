package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func InitCol() {
	initCol()
}

// UpdatePendingConsumeLogByRequestID updates a single type=2 pending_evidence
// consume log row in-place once late 1R-Full evidence arrives (zero type=3 rows).
func UpdatePendingConsumeLogByRequestID(requestID string, quota int, other *LogOther) error {
	if LOG_DB == nil || requestID == "" {
		return nil
	}
	updates := map[string]any{
		"quota": quota,
	}
	if other != nil {
		updates["other"] = other.JSONString()
	}
	return LOG_DB.Model(&Log{}).
		Where("request_id = ? AND type = ?", requestID, LogTypeConsume).
		Updates(updates).Error
}

// MergeAndUpdatePendingConsumeLogByRequestID preserves existing public/admin
// fields in a pending_evidence type=2 log row while updating settlement fields.
func MergeAndUpdatePendingConsumeLogByRequestID(requestID string, quota int, publicFields map[string]any) error {
	if LOG_DB == nil {
		return errors.New("log database unavailable")
	}
	if requestID == "" {
		return gorm.ErrRecordNotFound
	}
	var existing Log
	if err := LOG_DB.Where("request_id = ? AND type = ?", requestID, LogTypeConsume).Take(&existing).Error; err != nil {
		return err
	}
	rawOther := make(map[string]any)
	if strings.TrimSpace(existing.Other) != "" {
		_ = common.Unmarshal([]byte(existing.Other), &rawOther)
	}
	for k, v := range publicFields {
		if !isReservedLogOtherKey(k) {
			rawOther[k] = v
		}
	}
	delete(rawOther, "api_base")
	encoded, err := common.Marshal(rawOther)
	if err != nil {
		return err
	}
	encodedStr := string(encoded)
	if existing.Quota == quota && existing.Other == encodedStr {
		return nil
	}
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		chCtx := clickhouse.Context(context.Background(), clickhouse.WithSettings(clickhouse.Settings{
			"mutations_sync": 1,
		}))
		return LOG_DB.WithContext(chCtx).Exec(
			"ALTER TABLE logs UPDATE quota = ?, other = ? WHERE request_id = ? AND type = ?",
			quota, encodedStr, requestID, LogTypeConsume,
		).Error
	}
	res := LOG_DB.Model(&Log{}).
		Where("request_id = ? AND type = ?", requestID, LogTypeConsume).
		Updates(map[string]any{
			"quota": quota,
			"other": encodedStr,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		// MySQL without clientFoundRows=true reports RowsAffected=0 when a
		// matched row already holds the target values; verify existence before
		// treating the retry as not found.
		var count int64
		if err := LOG_DB.Model(&Log{}).
			Where("request_id = ? AND type = ?", requestID, LogTypeConsume).
			Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return gorm.ErrRecordNotFound
		}
	}
	return nil
}

// AdjustQuotaDataDelta applies a quota delta to an existing hourly bucket in
// CacheQuotaData (or the persisted quota_data table if already flushed) without
// incrementing request count. Used by 1R-Full late compensation.
func AdjustQuotaDataDelta(params QuotaDataLogParams) {
	if params.Quota == 0 {
		return
	}
	createdAt := params.CreatedAt - (params.CreatedAt % 3600)
	key := fmt.Sprintf("%d\x00%s\x00%s\x00%d\x00%s\x00%d\x00%d\x00%s",
		params.UserID,
		params.Username,
		params.ModelName,
		createdAt,
		params.UseGroup,
		params.TokenID,
		params.ChannelID,
		params.NodeName,
	)

	CacheQuotaDataLock.Lock()
	if cachedQuotaData, ok := CacheQuotaData[key]; ok {
		cachedQuotaData.Quota += params.Quota
		CacheQuotaDataLock.Unlock()
		return
	}
	CacheQuotaDataLock.Unlock()

	if DB == nil {
		return
	}
	err := DB.Table("quota_data").
		Where("user_id = ? and username = ? and model_name = ? and created_at = ? and use_group = ? and token_id = ? and channel_id = ? and node_name = ?",
			params.UserID, params.Username, params.ModelName, createdAt, params.UseGroup, params.TokenID, params.ChannelID, params.NodeName).
		Update("quota", gorm.Expr("quota + ?", params.Quota)).Error
	if err != nil {
		common.SysLog(common.LogText("AdjustQuotaDataDelta error: %s", err))
	}
}

func pendingBillingKeyCol() string {
	if commonKeyCol != "" {
		return commonKeyCol
	}
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return `"key"`
	}
	return "`key`"
}

func resolveTokenKeyById(tokenId int) (string, error) {
	if tokenId <= 0 {
		return "", nil
	}
	var token Token
	err := DB.Select("id", pendingBillingKeyCol()).Where("id = ?", tokenId).Take(&token).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return token.Key, nil
}

// IncreaseTokenQuotaById adjusts token quota using tokenId, looking up the token
// key from the primary DB only when Redis cache synchronization is enabled.
func IncreaseTokenQuotaById(tokenId int, quota int) error {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	var key string
	if common.RedisEnabled {
		var err error
		key, err = resolveTokenKeyById(tokenId)
		if err != nil {
			return err
		}
	}
	return IncreaseTokenQuota(tokenId, key, quota)
}

// DecreaseTokenQuotaById adjusts token quota using tokenId, looking up the token
// key from the primary DB only when Redis cache synchronization is enabled.
func DecreaseTokenQuotaById(tokenId int, quota int) error {
	if quota < 0 {
		return errors.New("quota cannot be negative")
	}
	var key string
	if common.RedisEnabled {
		var err error
		key, err = resolveTokenKeyById(tokenId)
		if err != nil {
			return err
		}
	}
	return DecreaseTokenQuota(tokenId, key, quota)
}

// PendingBillingSettlement durably records each 1R-Full pending_evidence
// settlement inside the same DB transaction as its quota delta so crashes
// between DB commit and Redis state updates can never double-charge or
// double-refund on retry.
type PendingBillingSettlement struct {
	RequestID     string `gorm:"column:request_id;type:varchar(128);primaryKey"`
	ClaimToken    string `gorm:"column:claim_token;type:varchar(64);not null"`
	EventID       string `gorm:"column:event_id;type:varchar(128);not null"`
	AttemptID     string `gorm:"column:attempt_id;type:varchar(128);not null"`
	UserID        int    `gorm:"column:user_id;not null"`
	TokenID       int    `gorm:"column:token_id;not null"`
	ChannelID     int    `gorm:"column:channel_id;not null"`
	SettledQuota  int64  `gorm:"column:settled_quota;type:bigint;not null"`
	Delta         int64  `gorm:"column:delta;type:bigint;not null"`
	CreatedAtUnix int64  `gorm:"column:created_at_unix;type:bigint;not null;index:idx_zz_pbs_created_at"`
}

func (PendingBillingSettlement) TableName() string {
	return "zz_pending_billing_settlements"
}

const maxDirtyPendingBillingCacheEntries = 10000

var (
	pendingSettlementMigrateMu sync.Mutex
	ensuredSettlementSQLDB     *sql.DB

	dirtyPendingBillingCacheMu    sync.Mutex
	dirtyPendingBillingCacheGen   uint64
	dirtyPendingBillingUserCaches = make(map[int]uint64)
	dirtyPendingBillingTokenKeys  = make(map[string]uint64)
)

// EnsurePendingBillingSettlementTable idempotently creates the durable
// zz_pending_billing_settlements receipt table on SQLite, MySQL, and PostgreSQL.
func EnsurePendingBillingSettlementTable() error {
	if DB == nil {
		return errors.New("database unavailable")
	}
	return ensurePendingBillingSettlementTable(DB)
}

func ensurePendingBillingSettlementTable(db *gorm.DB) error {
	if db == nil {
		return errors.New("database unavailable")
	}
	pendingSettlementMigrateMu.Lock()
	defer pendingSettlementMigrateMu.Unlock()

	sqlDB, sqlErr := db.DB()
	if sqlErr == nil && sqlDB != nil && sqlDB == ensuredSettlementSQLDB {
		return nil
	}
	if !db.Migrator().HasTable(&PendingBillingSettlement{}) {
		if err := db.AutoMigrate(&PendingBillingSettlement{}); err != nil {
			// Handle concurrent multi-node CREATE TABLE races (e.g. PG 23505).
			if !db.Migrator().HasTable(&PendingBillingSettlement{}) {
				return err
			}
		}
	}
	if sqlErr == nil && sqlDB != nil {
		ensuredSettlementSQLDB = sqlDB
	}
	return nil
}

// GetPendingBillingSettlement fetches the durable DB settlement receipt for a
// pending_evidence request, if one has already committed.
func GetPendingBillingSettlement(requestID string) (*PendingBillingSettlement, bool, error) {
	requestID = strings.TrimSpace(requestID)
	if DB == nil || requestID == "" {
		return nil, false, nil
	}
	if err := ensurePendingBillingSettlementTable(DB); err != nil {
		return nil, false, err
	}
	var receipt PendingBillingSettlement
	err := DB.Where("request_id = ?", requestID).Take(&receipt).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &receipt, true, nil
}

func markDirtyPendingBillingUserCache(userID int) {
	if userID <= 0 {
		return
	}
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	if _, exists := dirtyPendingBillingUserCaches[userID]; !exists && len(dirtyPendingBillingUserCaches) >= maxDirtyPendingBillingCacheEntries {
		common.SysError(common.LogText("dirty pending billing user cache set reached capacity (%d); dropping user_id=%d", maxDirtyPendingBillingCacheEntries, userID))
		return
	}
	dirtyPendingBillingCacheGen++
	dirtyPendingBillingUserCaches[userID] = dirtyPendingBillingCacheGen
}

func markDirtyPendingBillingTokenCacheKey(cacheKey string) {
	if cacheKey == "" {
		return
	}
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	if _, exists := dirtyPendingBillingTokenKeys[cacheKey]; !exists && len(dirtyPendingBillingTokenKeys) >= maxDirtyPendingBillingCacheEntries {
		common.SysError(common.LogText("dirty pending billing token cache set reached capacity (%d)", maxDirtyPendingBillingCacheEntries))
		return
	}
	dirtyPendingBillingCacheGen++
	dirtyPendingBillingTokenKeys[cacheKey] = dirtyPendingBillingCacheGen
}

func getDirtyPendingBillingUserGen(userID int) (uint64, bool) {
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	gen, ok := dirtyPendingBillingUserCaches[userID]
	return gen, ok
}

func clearDirtyPendingBillingUserCache(userID int, gen uint64) {
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	if cur, ok := dirtyPendingBillingUserCaches[userID]; ok && cur == gen {
		delete(dirtyPendingBillingUserCaches, userID)
	}
}

func getDirtyPendingBillingTokenGen(cacheKey string) (uint64, bool) {
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	gen, ok := dirtyPendingBillingTokenKeys[cacheKey]
	return gen, ok
}

func clearDirtyPendingBillingTokenCacheKey(cacheKey string, gen uint64) {
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	if cur, ok := dirtyPendingBillingTokenKeys[cacheKey]; ok && cur == gen {
		delete(dirtyPendingBillingTokenKeys, cacheKey)
	}
}

func syncOrMarkDirtyPendingUserQuotaCache(userID int, delta int) {
	if userID <= 0 {
		return
	}
	if !common.RedisEnabled {
		return
	}
	if common.RDB == nil {
		markDirtyPendingBillingUserCache(userID)
		return
	}
	if gen, dirty := getDirtyPendingBillingUserGen(userID); dirty {
		if err := invalidateUserCache(userID); err != nil {
			markDirtyPendingBillingUserCache(userID)
			common.SysLog(common.LogText("failed to invalidate dirty pending billing user quota cache: user_id=%d error=%s", userID, err.Error()))
			return
		}
		clearDirtyPendingBillingUserCache(userID, gen)
		return
	}
	var cacheErr error
	if delta > 0 {
		cacheErr = cacheDecrUserQuota(userID, int64(delta))
	} else {
		cacheErr = cacheIncrUserQuota(userID, int64(-delta))
	}
	if cacheErr != nil {
		markDirtyPendingBillingUserCache(userID)
		common.SysLog(common.LogText("failed to sync pending billing user quota cache: user_id=%d delta=%d error=%s", userID, delta, cacheErr.Error()))
	}
}

func syncOrMarkDirtyPendingTokenQuotaCache(tokenID int, tokenKey string, delta int) {
	if tokenID <= 0 || tokenKey == "" || !common.RedisEnabled {
		return
	}
	cacheKey := getTokenCacheKey(tokenKey)
	if common.RDB == nil {
		markDirtyPendingBillingTokenCacheKey(cacheKey)
		return
	}
	if gen, dirty := getDirtyPendingBillingTokenGen(cacheKey); dirty {
		if err := common.RDB.Del(context.Background(), cacheKey).Err(); err != nil {
			markDirtyPendingBillingTokenCacheKey(cacheKey)
			common.SysLog(common.LogText("failed to invalidate dirty pending billing token quota cache: token_id=%d error=%s", tokenID, err.Error()))
			return
		}
		clearDirtyPendingBillingTokenCacheKey(cacheKey, gen)
		return
	}
	if _, cacheErr := cacheApplyTokenQuotaDelta(tokenID, tokenKey, int64(-delta)); cacheErr != nil {
		markDirtyPendingBillingTokenCacheKey(cacheKey)
		common.SysLog(common.LogText("failed to sync pending billing token quota cache: token_id=%d delta=%d error=%s", tokenID, delta, cacheErr.Error()))
	}
}

// ResyncDirtyPendingBillingCaches invalidates any user/token Redis quota hashes
// whose post-commit sync failed earlier so the next read re-hydrates directly
// from authoritative SQL state once Redis recovers. Invalidating instead of
// replaying deltas is idempotent and avoids double-decrementing if the hash
// already expired and re-hydrated from SQL during the outage.
func ResyncDirtyPendingBillingCaches(ctx context.Context) int {
	if !common.RedisEnabled || common.RDB == nil {
		return 0
	}
	if ctx == nil {
		ctx = context.Background()
	}

	dirtyPendingBillingCacheMu.Lock()
	if len(dirtyPendingBillingUserCaches) == 0 && len(dirtyPendingBillingTokenKeys) == 0 {
		dirtyPendingBillingCacheMu.Unlock()
		return 0
	}
	userSnap := maps.Clone(dirtyPendingBillingUserCaches)
	tokenSnap := maps.Clone(dirtyPendingBillingTokenKeys)
	dirtyPendingBillingCacheMu.Unlock()

	resynced := 0
	for userID, gen := range userSnap {
		if err := common.RDB.Del(ctx, getUserCacheKey(userID)).Err(); err != nil {
			common.SysLog(common.LogText("pending billing dirty user cache resync failed: user_id=%d error=%s", userID, err.Error()))
			continue
		}
		clearDirtyPendingBillingUserCache(userID, gen)
		resynced++
	}
	for cacheKey, gen := range tokenSnap {
		if err := common.RDB.Del(ctx, cacheKey).Err(); err != nil {
			common.SysLog(common.LogText("pending billing dirty token cache resync failed: error=%s", err.Error()))
			continue
		}
		clearDirtyPendingBillingTokenCacheKey(cacheKey, gen)
		resynced++
	}
	return resynced
}

// DirtyPendingBillingCacheCounts reports pending dirty user/token cache entries
// awaiting Redis invalidation resync.
func DirtyPendingBillingCacheCounts() (users int, tokens int) {
	dirtyPendingBillingCacheMu.Lock()
	defer dirtyPendingBillingCacheMu.Unlock()
	return len(dirtyPendingBillingUserCaches), len(dirtyPendingBillingTokenKeys)
}

// ResetDirtyPendingBillingCachesForTest clears in-memory dirty cache tracking
// between unit tests.
func ResetDirtyPendingBillingCachesForTest() {
	dirtyPendingBillingCacheMu.Lock()
	clear(dirtyPendingBillingUserCaches)
	clear(dirtyPendingBillingTokenKeys)
	dirtyPendingBillingCacheMu.Unlock()
}

// PendingBillingQuotaDeltaParams describes the atomic settlement delta applied
// by the 1R-Full pending_evidence compensator. Positive Delta charges more;
// negative Delta refunds.
type PendingBillingQuotaDeltaParams struct {
	RequestID      string
	EventID        string
	AttemptID      string
	SettledQuota   int
	UserID         int
	TokenID        int
	ChannelID      int
	IsPlayground   bool
	IsSubscription bool
	SubscriptionID int
	Delta          int
}

// PendingBillingQuotaDeltaResult reports whether the DB transaction actually
// applied the delta or observed an existing durable settlement receipt.
type PendingBillingQuotaDeltaResult struct {
	AlreadySettled bool
	SettledQuota   int
}

// ApplyPendingBillingQuotaDeltaTx atomically applies user/subscription quota,
// token quota, user used_quota, and channel used_quota inside a single DB
// transaction without touching the in-memory batchUpdate queue. Redis caches
// are refreshed on a best-effort basis only after the transaction commits, with
// failed targets queued for automatic invalidation resync on Redis recovery.
func ApplyPendingBillingQuotaDeltaTx(params PendingBillingQuotaDeltaParams) error {
	_, err := ApplyPendingBillingQuotaDeltaTxWithReceipt(params)
	return err
}

// ApplyPendingBillingQuotaDeltaTxWithReceipt executes the atomic pending
// billing quota delta together with a durable zz_pending_billing_settlements
// receipt (when RequestID is non-empty) inside a single DB transaction.
func ApplyPendingBillingQuotaDeltaTxWithReceipt(params PendingBillingQuotaDeltaParams) (PendingBillingQuotaDeltaResult, error) {
	result := PendingBillingQuotaDeltaResult{
		SettledQuota: params.SettledQuota,
	}
	requestID := strings.TrimSpace(params.RequestID)
	if requestID == "" && params.Delta == 0 {
		return result, nil
	}
	if params.Delta < 0 && -params.Delta < 0 {
		return result, errors.New("quota delta overflow")
	}
	if DB == nil {
		return result, errors.New("database unavailable")
	}

	isSub := params.IsSubscription && params.SubscriptionID > 0
	if !isSub && params.Delta < 0 {
		if err := common.ValidateWalletQuota(-params.Delta); err != nil {
			return result, err
		}
	}

	if requestID != "" {
		if err := ensurePendingBillingSettlementTable(DB); err != nil {
			return result, err
		}
	}

	var tokenKey string
	userQuotaUpdated := false
	tokenQuotaUpdated := false
	claimToken := common.GetUUID()

	err := DB.Transaction(func(tx *gorm.DB) error {
		if requestID != "" {
			receipt := PendingBillingSettlement{
				RequestID:     requestID,
				ClaimToken:    claimToken,
				EventID:       strings.TrimSpace(params.EventID),
				AttemptID:     strings.TrimSpace(params.AttemptID),
				UserID:        params.UserID,
				TokenID:       params.TokenID,
				ChannelID:     params.ChannelID,
				SettledQuota:  int64(params.SettledQuota),
				Delta:         int64(params.Delta),
				CreatedAtUnix: common.GetTimestamp(),
			}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt).Error; err != nil {
				return err
			}
			var stored PendingBillingSettlement
			if err := lockForUpdate(tx).Where("request_id = ?", requestID).Take(&stored).Error; err != nil {
				return err
			}
			if stored.ClaimToken != claimToken {
				result.AlreadySettled = true
				result.SettledQuota = int(stored.SettledQuota)
				return nil
			}
		}

		if params.Delta == 0 {
			return nil
		}

		if isSub {
			if err := postConsumeUserSubscriptionDeltaTx(tx, params.SubscriptionID, int64(params.Delta)); err != nil {
				return err
			}
			if params.UserID > 0 {
				if err := tx.Model(&User{}).Where("id = ?", params.UserID).
					Update("used_quota", gorm.Expr("used_quota + ?", params.Delta)).Error; err != nil {
					return err
				}
			}
		} else if params.UserID > 0 {
			if params.Delta > 0 {
				if err := tx.Model(&User{}).Where("id = ?", params.UserID).Updates(map[string]any{
					"quota":      gorm.Expr("quota - ?", params.Delta),
					"used_quota": gorm.Expr("used_quota + ?", params.Delta),
				}).Error; err != nil {
					return err
				}
			} else {
				refund := -params.Delta
				updateRes := tx.Model(&User{}).
					Where("id = ? AND quota <= ?", params.UserID, common.MaxWalletQuota-refund).
					Updates(map[string]any{
						"quota":      gorm.Expr("quota + ?", refund),
						"used_quota": gorm.Expr("used_quota + ?", params.Delta),
					})
				if updateRes.Error != nil {
					return updateRes.Error
				}
				if updateRes.RowsAffected != 1 {
					var count int64
					if err := tx.Model(&User{}).Where("id = ?", params.UserID).Count(&count).Error; err != nil {
						return err
					}
					if count == 0 {
						return gorm.ErrRecordNotFound
					}
					return ErrWalletQuotaLimitExceeded
				}
			}
			userQuotaUpdated = true
		}

		if !params.IsPlayground && params.TokenID > 0 {
			var token Token
			tokenErr := tx.Select("id", pendingBillingKeyCol()).Where("id = ?", params.TokenID).Take(&token).Error
			if tokenErr != nil && !errors.Is(tokenErr, gorm.ErrRecordNotFound) {
				return tokenErr
			}
			if tokenErr == nil {
				tokenUpdates := map[string]any{
					"accessed_time": common.GetTimestamp(),
				}
				if params.Delta > 0 {
					tokenUpdates["remain_quota"] = gorm.Expr("remain_quota - ?", params.Delta)
					tokenUpdates["used_quota"] = gorm.Expr("used_quota + ?", params.Delta)
				} else {
					refund := -params.Delta
					tokenUpdates["remain_quota"] = gorm.Expr("remain_quota + ?", refund)
					tokenUpdates["used_quota"] = gorm.Expr("used_quota - ?", refund)
				}
				if err := tx.Model(&Token{}).Where("id = ?", params.TokenID).Updates(tokenUpdates).Error; err != nil {
					return err
				}
				tokenKey = token.Key
				tokenQuotaUpdated = true
			}
		}

		if params.ChannelID > 0 {
			if err := tx.Model(&Channel{}).Where("id = ?", params.ChannelID).
				Update("used_quota", gorm.Expr("used_quota + ?", params.Delta)).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return result, err
	}

	if !result.AlreadySettled && params.Delta != 0 && common.RedisEnabled {
		if userQuotaUpdated {
			syncOrMarkDirtyPendingUserQuotaCache(params.UserID, params.Delta)
		}
		if tokenQuotaUpdated && tokenKey != "" {
			syncOrMarkDirtyPendingTokenQuotaCache(params.TokenID, tokenKey, params.Delta)
		}
	}
	return result, nil
}
