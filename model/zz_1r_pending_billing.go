package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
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
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		chCtx := clickhouse.Context(context.Background(), clickhouse.WithSettings(clickhouse.Settings{
			"mutations_sync": 1,
		}))
		return LOG_DB.WithContext(chCtx).Exec(
			"ALTER TABLE logs UPDATE quota = ?, other = ? WHERE request_id = ? AND type = ?",
			quota, string(encoded), requestID, LogTypeConsume,
		).Error
	}
	res := LOG_DB.Model(&Log{}).
		Where("request_id = ? AND type = ?", requestID, LogTypeConsume).
		Updates(map[string]any{
			"quota": quota,
			"other": string(encoded),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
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

func resolveTokenKeyById(tokenId int) (string, error) {
	if tokenId <= 0 {
		return "", nil
	}
	var token Token
	err := DB.Select("id", commonKeyCol).Where("id = ?", tokenId).Take(&token).Error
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

// PendingBillingQuotaDeltaParams describes the atomic settlement delta applied
// by the 1R-Full pending_evidence compensator. Positive Delta charges more;
// negative Delta refunds.
type PendingBillingQuotaDeltaParams struct {
	UserID         int
	TokenID        int
	ChannelID      int
	IsPlayground   bool
	IsSubscription bool
	SubscriptionID int
	Delta          int
}

// ApplyPendingBillingQuotaDeltaTx atomically applies user/subscription quota,
// token quota, user used_quota, and channel used_quota inside a single DB
// transaction without touching the in-memory batchUpdate queue. Redis caches
// are refreshed on a best-effort basis only after the transaction commits.
func ApplyPendingBillingQuotaDeltaTx(params PendingBillingQuotaDeltaParams) error {
	if params.Delta == 0 {
		return nil
	}
	if params.Delta < 0 && -params.Delta < 0 {
		return errors.New("quota delta overflow")
	}
	if DB == nil {
		return errors.New("database unavailable")
	}

	isSub := params.IsSubscription && params.SubscriptionID > 0
	if !isSub && params.Delta < 0 {
		if err := common.ValidateWalletQuota(-params.Delta); err != nil {
			return err
		}
	}

	var tokenKey string
	userQuotaUpdated := false
	tokenQuotaUpdated := false

	err := DB.Transaction(func(tx *gorm.DB) error {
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
				result := tx.Model(&User{}).
					Where("id = ? AND quota <= ?", params.UserID, common.MaxWalletQuota-refund).
					Updates(map[string]any{
						"quota":      gorm.Expr("quota + ?", refund),
						"used_quota": gorm.Expr("used_quota + ?", params.Delta),
					})
				if result.Error != nil {
					return result.Error
				}
				if result.RowsAffected != 1 {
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
			tokenErr := tx.Select("id", commonKeyCol).Where("id = ?", params.TokenID).Take(&token).Error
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
		return err
	}

	if common.RedisEnabled && common.RDB != nil {
		if userQuotaUpdated {
			var cacheErr error
			if params.Delta > 0 {
				cacheErr = cacheDecrUserQuota(params.UserID, int64(params.Delta))
			} else {
				cacheErr = cacheIncrUserQuota(params.UserID, int64(-params.Delta))
			}
			if cacheErr != nil {
				common.SysLog(common.LogText("failed to sync pending billing user quota cache: user_id=%d delta=%d error=%s", params.UserID, params.Delta, cacheErr.Error()))
			}
		}
		if tokenQuotaUpdated && tokenKey != "" {
			if _, cacheErr := cacheApplyTokenQuotaDelta(params.TokenID, tokenKey, int64(-params.Delta)); cacheErr != nil {
				common.SysLog(common.LogText("failed to sync pending billing token quota cache: token_id=%d delta=%d error=%s", params.TokenID, params.Delta, cacheErr.Error()))
			}
		}
	}
	return nil
}
