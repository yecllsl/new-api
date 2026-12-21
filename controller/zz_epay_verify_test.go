package controller

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestNA8_EpayCallbackMoneyVerification(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupEpayCallbackTest(t)

	prevLogDB := model.LOG_DB
	prevMainType, prevLogType := common.MainDatabaseType(), common.LogDatabaseType()
	prevQuotaPerUnit := common.QuotaPerUnit
	prevRedisEnabled := common.RedisEnabled
	prevBatchUpdate := common.BatchUpdateEnabled

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}))

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	model.InitCol()
	common.QuotaPerUnit = 500000
	common.RedisEnabled = false
	common.BatchUpdateEnabled = false
	t.Cleanup(func() {
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMainType, prevLogType)
		model.InitCol()
		common.QuotaPerUnit = prevQuotaPerUnit
		common.RedisEnabled = prevRedisEnabled
		common.BatchUpdateEnabled = prevBatchUpdate
		_ = sqlDB.Close()
	})

	paymentSetting := operation_setting.GetPaymentSetting()
	paymentSetting.EpaySignType = operation_setting.EpaySignTypeMD5
	operation_setting.EpayKey = "na8-test-secret"
	require.True(t, isEpayWebhookEnabled())

	epayClient := GetEpayClient()
	require.NotNil(t, epayClient)

	user := &model.User{
		Id:       901,
		Username: "na8_epay_user",
		AffCode:  "aff-na8",
		Quota:    5000,
		Status:   common.UserStatusEnabled,
	}
	require.NoError(t, db.Create(user).Error)

	order100 := &model.TopUp{
		UserId:          user.Id,
		Amount:          10,
		Money:           100.00,
		TradeNo:         "NA8CTRL100",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, db.Create(order100).Error)

	order10 := &model.TopUp{
		UserId:          user.Id,
		Amount:          2,
		Money:           10.00,
		TradeNo:         "NA8CTRL10",
		PaymentMethod:   "alipay",
		PaymentProvider: model.PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, db.Create(order10).Error)

	router := gin.New()
	router.GET("/api/user/epay/notify", EpayNotify)

	sendSignedCallback := func(tradeNo string, money string, includeMoney bool) string {
		fields := map[string]string{
			"type":         "alipay",
			"name":         "TUC10",
			"out_trade_no": tradeNo,
			"trade_status": epay.StatusTradeSuccess,
		}
		if includeMoney {
			fields["money"] = money
		}
		signed, signErr := epayClient.SignParams(fields)
		require.NoError(t, signErr)
		values := url.Values{}
		for k, v := range signed {
			values.Set(k, v)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/user/epay/notify?"+values.Encode(), nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		return rec.Body.String()
	}

	// 1. Validly signed callbacks with tampered / missing / invalid money MUST return "fail" with zero balance change.
	rejectedCases := []struct {
		name         string
		money        string
		includeMoney bool
	}{
		{name: "one_cent_on_100", money: "0.01", includeMoney: true},
		{name: "99_99_on_100", money: "99.99", includeMoney: true},
		{name: "100_01_on_100", money: "100.01", includeMoney: true},
		{name: "empty_money", money: "", includeMoney: true},
		{name: "missing_money_param", money: "", includeMoney: false},
		{name: "non_numeric", money: "abc", includeMoney: true},
		{name: "negative_money", money: "-100.00", includeMoney: true},
		{name: "three_decimals", money: "9.995", includeMoney: true},
	}
	for _, tc := range rejectedCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			body := sendSignedCallback(order100.TradeNo, tc.money, tc.includeMoney)
			assert.Equal(t, "fail", body)

			var gotUser model.User
			require.NoError(t, db.First(&gotUser, user.Id).Error)
			assert.Equal(t, 5000, gotUser.Quota)

			var gotOrder model.TopUp
			require.NoError(t, db.Where("trade_no = ?", order100.TradeNo).First(&gotOrder).Error)
			assert.Equal(t, common.TopUpStatusPending, gotOrder.Status)
		})
	}

	// 2. Exact match ("100.00") returns "success" and credits quota once.
	assert.Equal(t, "success", sendSignedCallback(order100.TradeNo, "100.00", true))
	var gotUser model.User
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, 5000+10*500000, gotUser.Quota)

	var gotOrder model.TopUp
	require.NoError(t, db.Where("trade_no = ?", order100.TradeNo).First(&gotOrder).Error)
	assert.Equal(t, common.TopUpStatusSuccess, gotOrder.Status)

	// 3. Equivalent integer money ("10") on 10.00 order succeeds and credits quota.
	assert.Equal(t, "success", sendSignedCallback(order10.TradeNo, "10", true))
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, 5000+12*500000, gotUser.Quota)
	var gotOrder10 model.TopUp
	require.NoError(t, db.Where("trade_no = ?", order10.TradeNo).First(&gotOrder10).Error)
	assert.Equal(t, common.TopUpStatusSuccess, gotOrder10.Status)

	// 4. Duplicate exact callback is idempotent ("success", no double credit); tampered duplicate is "fail".
	assert.Equal(t, "success", sendSignedCallback(order10.TradeNo, "10.00", true))
	assert.Equal(t, "fail", sendSignedCallback(order10.TradeNo, "0.01", true))
	require.NoError(t, db.First(&gotUser, user.Id).Error)
	assert.Equal(t, 5000+12*500000, gotUser.Quota)
}
