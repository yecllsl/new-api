package model

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// ErrTopUpAmountMismatch is returned when an Epay callback reports a missing,
// malformed, non-positive, sub-cent, or mismatched payment amount compared to
// the locked TopUp order record.
var ErrTopUpAmountMismatch = errors.New("topup payment amount mismatch")

// VerifyEpayCallbackMoney verifies callbackMoney against the locked TopUp
// order's Money at exact fen (1/100) precision using shopspring/decimal.
// RequestEpay formats outbound Epay Money via strconv.FormatFloat(payMoney, 'f', 2, 64),
// so orderMoney is normalized identically before exact int64 fen comparison.
func VerifyEpayCallbackMoney(orderMoney float64, callbackMoney string) error {
	if math.IsNaN(orderMoney) || math.IsInf(orderMoney, 0) || orderMoney <= 0 {
		return fmt.Errorf("%w: invalid order money", ErrTopUpAmountMismatch)
	}
	orderDec, err := decimal.NewFromString(strconv.FormatFloat(orderMoney, 'f', 2, 64))
	if err != nil || !orderDec.IsPositive() {
		return fmt.Errorf("%w: non-positive order money", ErrTopUpAmountMismatch)
	}
	orderFenDec := orderDec.Shift(2)
	if !orderFenDec.IsInteger() || !orderFenDec.BigInt().IsInt64() {
		return fmt.Errorf("%w: order money out of range", ErrTopUpAmountMismatch)
	}

	trimmed := strings.TrimSpace(callbackMoney)
	if trimmed == "" {
		return fmt.Errorf("%w: empty callback money", ErrTopUpAmountMismatch)
	}
	if strings.ContainsAny(trimmed, "eE+-") {
		return fmt.Errorf("%w: malformed callback money %q", ErrTopUpAmountMismatch, callbackMoney)
	}
	callbackDec, err := decimal.NewFromString(trimmed)
	if err != nil {
		return fmt.Errorf("%w: invalid callback money %q", ErrTopUpAmountMismatch, callbackMoney)
	}
	if !callbackDec.IsPositive() {
		return fmt.Errorf("%w: non-positive callback money %q", ErrTopUpAmountMismatch, callbackMoney)
	}
	callbackFenDec := callbackDec.Shift(2)
	if !callbackFenDec.IsInteger() || !callbackFenDec.BigInt().IsInt64() {
		return fmt.Errorf("%w: callback money must have at most 2 decimal places: %q", ErrTopUpAmountMismatch, callbackMoney)
	}
	if callbackFenDec.IntPart() != orderFenDec.IntPart() {
		return fmt.Errorf("%w: order=%s callback=%s", ErrTopUpAmountMismatch, orderDec.StringFixed(2), callbackDec.StringFixed(2))
	}
	return nil
}

// RechargeEpayWithMoney atomically completes an Epay top-up order while
// enforcing VerifyEpayCallbackMoney against the locked TopUp row inside the
// same DB transaction.
func RechargeEpayWithMoney(tradeNo string, actualPaymentMethod string, callbackMoney string, callerIp string) (alreadyDone bool, err error) {
	return rechargeEpay(tradeNo, actualPaymentMethod, callbackMoney, true, callerIp)
}
