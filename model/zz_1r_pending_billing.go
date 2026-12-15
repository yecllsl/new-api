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
