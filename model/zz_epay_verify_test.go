package model

import (
	"math"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVerifyEpayCallbackMoney(t *testing.T) {
	tests := []struct {
		name          string
		orderMoney    float64
		callbackMoney string
		wantErr       bool
	}{
		{name: "exact_two_decimals", orderMoney: 10.00, callbackMoney: "10.00"},
		{name: "exact_integer_string", orderMoney: 10.00, callbackMoney: "10"},
		{name: "exact_one_decimal", orderMoney: 10.50, callbackMoney: "10.5"},
		{name: "exact_cents", orderMoney: 99.95, callbackMoney: "99.95"},
		{name: "exact_min_cent", orderMoney: 0.01, callbackMoney: "0.01"},
		{name: "matches_request_epay_format_float", orderMoney: 1.005, callbackMoney: "1.00"},
		{name: "reject_underpayment_one_cent_on_100", orderMoney: 100.00, callbackMoney: "0.01", wantErr: true},
		{name: "reject_underpayment_99_99_on_100", orderMoney: 100.00, callbackMoney: "99.99", wantErr: true},
		{name: "reject_overpayment_100_01_on_100", orderMoney: 100.00, callbackMoney: "100.01", wantErr: true},
		{name: "reject_empty", orderMoney: 10.00, callbackMoney: "", wantErr: true},
		{name: "reject_whitespace", orderMoney: 10.00, callbackMoney: "   ", wantErr: true},
		{name: "reject_non_numeric", orderMoney: 10.00, callbackMoney: "abc", wantErr: true},
		{name: "reject_nan_string", orderMoney: 10.00, callbackMoney: "NaN", wantErr: true},
		{name: "reject_zero", orderMoney: 10.00, callbackMoney: "0", wantErr: true},
		{name: "reject_zero_two_decimals", orderMoney: 10.00, callbackMoney: "0.00", wantErr: true},
		{name: "reject_negative", orderMoney: 10.00, callbackMoney: "-10.00", wantErr: true},
		{name: "reject_leading_plus", orderMoney: 10.00, callbackMoney: "+10.00", wantErr: true},
		{name: "reject_scientific_notation", orderMoney: 100.00, callbackMoney: "1e2", wantErr: true},
		{name: "reject_more_than_two_decimals", orderMoney: 9.99, callbackMoney: "9.995", wantErr: true},
		{name: "reject_int64_overflow", orderMoney: 10.00, callbackMoney: "99999999999999999999999999", wantErr: true},
		{name: "reject_zero_order_money", orderMoney: 0, callbackMoney: "0.01", wantErr: true},
		{name: "reject_negative_order_money", orderMoney: -10.00, callbackMoney: "10.00", wantErr: true},
		{name: "reject_nan_order_money", orderMoney: math.NaN(), callbackMoney: "10.00", wantErr: true},
		{name: "reject_inf_order_money", orderMoney: math.Inf(1), callbackMoney: "10.00", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyEpayCallbackMoney(tc.orderMoney, tc.callbackMoney)
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, ErrTopUpAmountMismatch)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestNA8_EpayCallbackMoneyVerification(t *testing.T) {
	truncateTables(t)

	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	user := insertUserForPaymentGuardTest(t, 801, 1000)
	order := TopUp{
		UserId:          user.Id,
		Amount:          10,
		Money:           100.00,
		TradeNo:         "EPAYNA8ORDER100",
		PaymentMethod:   "alipay",
		PaymentProvider: PaymentProviderEpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	require.NoError(t, DB.Create(&order).Error)

	// 1. All tampered / malformed callback amounts MUST fail closed without crediting or mutating order status.
	for _, badMoney := range []string{"0.01", "99.99", "100.01", "", "abc", "-100.00", "9.995", "100.005"} {
		alreadyDone, err := RechargeEpayWithMoney(order.TradeNo, "alipay", badMoney, "127.0.0.1")
		require.ErrorIs(t, err, ErrTopUpAmountMismatch, "callback money %q must be rejected", badMoney)
		assert.False(t, alreadyDone)
		assert.Equal(t, 1000, getUserQuotaForPaymentGuardTest(t, user.Id))
		assert.Equal(t, common.TopUpStatusPending, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))
	}

	// 2. Exact match ("100.00") commits and credits quota once.
	alreadyDone, err := RechargeEpayWithMoney(order.TradeNo, "alipay", "100.00", "127.0.0.1")
	require.NoError(t, err)
	assert.False(t, alreadyDone)
	assert.Equal(t, 1000+10*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
	assert.Equal(t, common.TopUpStatusSuccess, getTopUpStatusForPaymentGuardTest(t, order.TradeNo))

	// 3. Idempotent replay with equivalent integer string ("100") succeeds with alreadyDone=true and zero double credit.
	alreadyDone, err = RechargeEpayWithMoney(order.TradeNo, "alipay", "100", "127.0.0.1")
	require.NoError(t, err)
	assert.True(t, alreadyDone)
	assert.Equal(t, 1000+10*500000, getUserQuotaForPaymentGuardTest(t, user.Id))

	// 4. Tampered replay ("0.01") on already-succeeded order is still rejected.
	alreadyDone, err = RechargeEpayWithMoney(order.TradeNo, "alipay", "0.01", "127.0.0.1")
	require.ErrorIs(t, err, ErrTopUpAmountMismatch)
	assert.False(t, alreadyDone)
	assert.Equal(t, 1000+10*500000, getUserQuotaForPaymentGuardTest(t, user.Id))
}
