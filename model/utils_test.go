package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestBatchUpdate_ReenqueuesTransientFailuresAndRecoversOnce(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 10000)
	token := Token{
		UserId:      user.Id,
		Key:         "batch-retry-tok-" + common.GetRandomString(6),
		Name:        "batch-retry-tok",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 10000,
		UsedQuota:   0,
	}
	require.NoError(t, token.Insert())
	ch := Channel{
		Name:      "batch-retry-ch",
		Key:       "k",
		Type:      1,
		Status:    common.ChannelStatusEnabled,
		Group:     "default",
		Models:    "gpt-5",
		UsedQuota: 500,
	}
	require.NoError(t, DB.Create(&ch).Error)

	// Inject transient write errors on all three tables.
	require.NoError(t, DB.Exec(`CREATE TRIGGER fail_batch_users BEFORE UPDATE ON users BEGIN SELECT RAISE(ABORT, 'users write error'); END;`).Error)
	require.NoError(t, DB.Exec(`CREATE TRIGGER fail_batch_tokens BEFORE UPDATE ON tokens BEGIN SELECT RAISE(ABORT, 'tokens write error'); END;`).Error)
	require.NoError(t, DB.Exec(`CREATE TRIGGER fail_batch_channels BEFORE UPDATE ON channels BEGIN SELECT RAISE(ABORT, 'channels write error'); END;`).Error)
	t.Cleanup(func() {
		DB.Exec("DROP TRIGGER IF EXISTS fail_batch_users")
		DB.Exec("DROP TRIGGER IF EXISTS fail_batch_tokens")
		DB.Exec("DROP TRIGGER IF EXISTS fail_batch_channels")
	})

	addNewRecord(BatchUpdateTypeUserQuota, user.Id, -1200)
	addNewRecord(BatchUpdateTypeUsedQuota, user.Id, 1200)
	addNewRecord(BatchUpdateTypeRequestCount, user.Id, 3)
	addNewRecord(BatchUpdateTypeTokenQuota, token.Id, -700)
	addNewRecord(BatchUpdateTypeChannelUsedQuota, ch.Id, 900)

	batchUpdate()

	assert.Equal(t, -1200, batchUpdateStores[BatchUpdateTypeUserQuota][user.Id])
	assert.Equal(t, 1200, batchUpdateStores[BatchUpdateTypeUsedQuota][user.Id])
	assert.Equal(t, 3, batchUpdateStores[BatchUpdateTypeRequestCount][user.Id])
	assert.Equal(t, -700, batchUpdateStores[BatchUpdateTypeTokenQuota][token.Id])
	assert.Equal(t, 900, batchUpdateStores[BatchUpdateTypeChannelUsedQuota][ch.Id])

	// Recover DB and flush again: every delta persists exactly once.
	require.NoError(t, DB.Exec("DROP TRIGGER fail_batch_users").Error)
	require.NoError(t, DB.Exec("DROP TRIGGER fail_batch_tokens").Error)
	require.NoError(t, DB.Exec("DROP TRIGGER fail_batch_channels").Error)

	batchUpdate()

	for i := range BatchUpdateTypeCount {
		assert.Empty(t, batchUpdateStores[i])
	}

	var gotUser User
	require.NoError(t, DB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 8800, gotUser.Quota)
	assert.Equal(t, 1200, gotUser.UsedQuota)
	assert.Equal(t, 3, gotUser.RequestCount)

	var gotToken Token
	require.NoError(t, DB.First(&gotToken, token.Id).Error)
	assert.Equal(t, 9300, gotToken.RemainQuota)
	assert.Equal(t, 700, gotToken.UsedQuota)

	var gotChannel Channel
	require.NoError(t, DB.First(&gotChannel, ch.Id).Error)
	assert.Equal(t, int64(1400), gotChannel.UsedQuota)

	// Re-running batchUpdate is a no-op.
	batchUpdate()
	require.NoError(t, DB.First(&gotUser, user.Id).Error)
	assert.Equal(t, 8800, gotUser.Quota)
}

func TestBatchUpdate_DoesNotReenqueueRecordNotFound(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	callbackName := "test:batch_update_not_found"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		_ = tx.AddError(gorm.ErrRecordNotFound)
	}))
	t.Cleanup(func() {
		_ = DB.Callback().Update().Remove(callbackName)
	})

	addNewRecord(BatchUpdateTypeUserQuota, 999, -500)
	addNewRecord(BatchUpdateTypeUsedQuota, 999, 500)
	addNewRecord(BatchUpdateTypeRequestCount, 999, 1)
	addNewRecord(BatchUpdateTypeTokenQuota, 999, -300)
	addNewRecord(BatchUpdateTypeChannelUsedQuota, 999, 200)

	batchUpdate()

	for i := range BatchUpdateTypeCount {
		assert.Empty(t, batchUpdateStores[i])
	}
}
