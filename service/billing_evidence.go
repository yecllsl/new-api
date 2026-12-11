package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/bytedance/gopkg/util/gopool"
	"github.com/go-redis/redis/v8"
	"github.com/shopspring/decimal"
)

const (
	BillingEvidenceSchemaVersion = "1"
	BillingEvidenceKeyPrefix     = "zz:billing:ev:"
	BillingNotifyChannelPrefix   = "zz:billing:notify:"
	BillingPendingSetKey         = "zz:billing:pending"
	BillingPendingMetaPrefix     = "zz:billing:pending:meta:"
	BillingSettledKeyPrefix      = "zz:billing:settled:"

	DefaultBillingWaitTimeoutMs  = 1500
	MinBillingWaitTimeoutMs      = 1000
	MaxBillingWaitTimeoutMs      = 2000
	DisconnectGraceMaxMs         = 1000
	DefaultRetailMarkup          = 1.1
	BillingPendingTTL            = 24 * time.Hour
	BillingPendingMaxAge         = 2 * time.Hour
	BillingCompensateIntervalSec = 5
)

var (
	billingEvidenceRequiredFields = []string{
		"schema_version",
		"event_id",
		"newapi_request_id",
		"litellm_call_id",
		"final_model_id",
		"attempt_id",
		"cost_amount",
		"currency",
		"cost_finalized",
		"price_source",
		"usage",
		"status",
		"producer_version",
	}

	billingPriceSources = map[string]struct{}{
		"provider_reported":       {},
		"litellm_cost_map":        {},
		"custom_deployment_price": {},
		"unknown":                 {},
	}

	billingEventStatuses = map[string]struct{}{
		"succeeded": {},
		"failed":    {},
		"partial":   {},
	}
)

var (
	billingEvidenceClientMu     sync.Mutex
	billingEvidenceCustomClient *redis.Client
	billingEvidenceCustomURL    string
	billingEvidenceTestOverride bool
	billingEvidenceTestClient   *redis.Client
	inMemorySettledClaims       sync.Map // map[reqID]string -> "event_id:attempt_id"
	compensatorStartOnce        sync.Once
)

// SetBillingEvidenceRedisClientForTest overrides the Redis client used for 1R-Full
// billing evidence operations and returns a restore callback.
func SetBillingEvidenceRedisClientForTest(client *redis.Client) func() {
	billingEvidenceClientMu.Lock()
	prevOverride := billingEvidenceTestOverride
	prevClient := billingEvidenceTestClient
	billingEvidenceTestOverride = true
	billingEvidenceTestClient = client
	billingEvidenceClientMu.Unlock()

	return func() {
		billingEvidenceClientMu.Lock()
		billingEvidenceTestOverride = prevOverride
		billingEvidenceTestClient = prevClient
		billingEvidenceClientMu.Unlock()
	}
}

// GetBillingEvidenceRedisClient returns the Redis client configured via
// ZZ_BILLING_EVIDENCE_REDIS_URL, falling back to common.RDB (REDIS_CONN_STRING).
func GetBillingEvidenceRedisClient() *redis.Client {
	billingEvidenceClientMu.Lock()
	defer billingEvidenceClientMu.Unlock()

	if billingEvidenceTestOverride {
		return billingEvidenceTestClient
	}

	evURL := strings.TrimSpace(os.Getenv("ZZ_BILLING_EVIDENCE_REDIS_URL"))
	if evURL == "" {
		return common.RDB
	}
	if billingEvidenceCustomClient != nil && billingEvidenceCustomURL == evURL {
		return billingEvidenceCustomClient
	}
	opt, err := redis.ParseURL(evURL)
	if err != nil {
		common.SysError(fmt.Sprintf("invalid ZZ_BILLING_EVIDENCE_REDIS_URL: %s", err.Error()))
		return common.RDB
	}
	if billingEvidenceCustomClient != nil {
		_ = billingEvidenceCustomClient.Close()
	}
	billingEvidenceCustomClient = redis.NewClient(opt)
	billingEvidenceCustomURL = evURL
	return billingEvidenceCustomClient
}

// GetBillingWaitTimeout returns the bounded wait duration for 1R-Full evidence
// (ZZ_BILLING_WAIT_TIMEOUT_MS, default 1500ms, clamped to [1000ms, 2000ms]).
func GetBillingWaitTimeout() time.Duration {
	ms := DefaultBillingWaitTimeoutMs
	if raw := strings.TrimSpace(os.Getenv("ZZ_BILLING_WAIT_TIMEOUT_MS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			ms = parsed
		}
	}
	if ms < MinBillingWaitTimeoutMs {
		ms = MinBillingWaitTimeoutMs
	}
	if ms > MaxBillingWaitTimeoutMs {
		ms = MaxBillingWaitTimeoutMs
	}
	return time.Duration(ms) * time.Millisecond
}

// GetDisconnectGraceTimeout returns the bounded grace duration after client
// disconnect (ZZ_BILLING_DISCONNECT_GRACE_MS, default 1000ms, clamped <= 1000ms).
func GetDisconnectGraceTimeout() time.Duration {
	ms := DisconnectGraceMaxMs
	if raw := strings.TrimSpace(os.Getenv("ZZ_BILLING_DISCONNECT_GRACE_MS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			ms = parsed
		}
	}
	if ms < 0 {
		ms = 0
	}
	if ms > DisconnectGraceMaxMs {
		ms = DisconnectGraceMaxMs
	}
	return time.Duration(ms) * time.Millisecond
}

// GetDefaultRetailMarkup returns the default retail markup (1.1 unless overridden
// by positive ZZ_DEFAULT_RETAIL_MARKUP).
func GetDefaultRetailMarkup() float64 {
	if raw := strings.TrimSpace(os.Getenv("ZZ_DEFAULT_RETAIL_MARKUP")); raw != "" {
		if parsed, err := strconv.ParseFloat(raw, 64); err == nil && parsed > 0 {
			return parsed
		}
	}
	return DefaultRetailMarkup
}

// BillingEvidence represents the strict 13-field versioned 1R-Full billing
// evidence contract emitted by LiteLLM into Redis.
type BillingEvidence struct {
	SchemaVersion   string          `json:"schema_version"`
	EventID         string          `json:"event_id"`
	NewAPIRequestID string          `json:"newapi_request_id"`
	LiteLLMCallID   string          `json:"litellm_call_id"`
	FinalModelID    string          `json:"final_model_id"`
	AttemptID       string          `json:"attempt_id"`
	CostAmount      string          `json:"cost_amount"`
	Currency        string          `json:"currency"`
	CostFinalized   bool            `json:"cost_finalized"`
	PriceSource     string          `json:"price_source"`
	Usage           map[string]any  `json:"usage"`
	Status          string          `json:"status"`
	ProducerVersion string          `json:"producer_version"`
	CostDecimal     decimal.Decimal `json:"-"`
}

func (e *BillingEvidence) UsageHasPositiveTokens() bool {
	if e == nil || len(e.Usage) == 0 {
		return false
	}
	for _, k := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "input_tokens", "output_tokens"} {
		if raw, ok := e.Usage[k]; ok {
			switch v := raw.(type) {
			case float64:
				if v > 0 {
					return true
				}
			case int64:
				if v > 0 {
					return true
				}
			case int:
				if v > 0 {
					return true
				}
			}
		}
	}
	return false
}

func containsForbiddenJSONKey(val any, forbiddenLower string) bool {
	switch node := val.(type) {
	case map[string]any:
		for k, v := range node {
			if strings.EqualFold(strings.TrimSpace(k), forbiddenLower) {
				return true
			}
			if containsForbiddenJSONKey(v, forbiddenLower) {
				return true
			}
		}
	case []any:
		for _, item := range node {
			if containsForbiddenJSONKey(item, forbiddenLower) {
				return true
			}
		}
	}
	return false
}

func decodeStrictString(raw json.RawMessage, field string) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("%s must be a string", field)
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", fmt.Errorf("%s must be a non-empty string", field)
	}
	return trimmed, nil
}

// ValidateBillingEvidence enforces the strict 13-field versioned evidence contract.
func ValidateBillingEvidence(raw []byte, expectedRequestID string) (*BillingEvidence, error) {
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawFields); err != nil {
		return nil, fmt.Errorf("invalid billing evidence json: %w", err)
	}
	if rawFields == nil {
		return nil, errors.New("billing evidence must be a JSON object")
	}
	if len(rawFields) != len(billingEvidenceRequiredFields) {
		return nil, fmt.Errorf("billing evidence must contain exact %d fields, got %d", len(billingEvidenceRequiredFields), len(rawFields))
	}
	for _, field := range billingEvidenceRequiredFields {
		if _, ok := rawFields[field]; !ok {
			return nil, fmt.Errorf("billing evidence missing required field %q", field)
		}
	}

	var genericTree any
	if err := json.Unmarshal(raw, &genericTree); err != nil {
		return nil, fmt.Errorf("invalid billing evidence structure: %w", err)
	}
	if containsForbiddenJSONKey(genericTree, "api_base") {
		return nil, errors.New("billing evidence must not contain api_base")
	}

	schemaVer, err := decodeStrictString(rawFields["schema_version"], "schema_version")
	if err != nil {
		return nil, err
	}
	if schemaVer != BillingEvidenceSchemaVersion {
		return nil, fmt.Errorf("unsupported billing evidence schema_version %q", schemaVer)
	}

	eventID, err := decodeStrictString(rawFields["event_id"], "event_id")
	if err != nil {
		return nil, err
	}
	reqID, err := decodeStrictString(rawFields["newapi_request_id"], "newapi_request_id")
	if err != nil {
		return nil, err
	}
	if expectedRequestID != "" && reqID != expectedRequestID {
		return nil, fmt.Errorf("billing evidence request_id mismatch: got %q want %q", reqID, expectedRequestID)
	}
	callID, err := decodeStrictString(rawFields["litellm_call_id"], "litellm_call_id")
	if err != nil {
		return nil, err
	}
	finalModelID, err := decodeStrictString(rawFields["final_model_id"], "final_model_id")
	if err != nil {
		return nil, err
	}
	attemptID, err := decodeStrictString(rawFields["attempt_id"], "attempt_id")
	if err != nil {
		return nil, err
	}
	producerVersion, err := decodeStrictString(rawFields["producer_version"], "producer_version")
	if err != nil {
		return nil, err
	}

	costStr, err := decodeStrictString(rawFields["cost_amount"], "cost_amount")
	if err != nil {
		return nil, fmt.Errorf("cost_amount must be a Decimal string: %w", err)
	}
	costDec, err := decimal.NewFromString(costStr)
	if err != nil {
		return nil, fmt.Errorf("invalid Decimal cost_amount %q: %w", costStr, err)
	}
	if costDec.IsNegative() {
		return nil, fmt.Errorf("negative cost_amount %q", costStr)
	}

	currency, err := decodeStrictString(rawFields["currency"], "currency")
	if err != nil {
		return nil, err
	}
	if currency != "USD" {
		return nil, fmt.Errorf("currency must be USD, got %q", currency)
	}

	var costFinalized bool
	if err := json.Unmarshal(rawFields["cost_finalized"], &costFinalized); err != nil {
		return nil, errors.New("cost_finalized must be boolean")
	}

	priceSource, err := decodeStrictString(rawFields["price_source"], "price_source")
	if err != nil {
		return nil, err
	}
	if _, ok := billingPriceSources[priceSource]; !ok {
		return nil, fmt.Errorf("unsupported price_source %q", priceSource)
	}

	status, err := decodeStrictString(rawFields["status"], "status")
	if err != nil {
		return nil, err
	}
	if _, ok := billingEventStatuses[status]; !ok {
		return nil, fmt.Errorf("unsupported status %q", status)
	}

	var usageMap map[string]any
	if err := json.Unmarshal(rawFields["usage"], &usageMap); err != nil || usageMap == nil {
		return nil, errors.New("usage must be a JSON object")
	}

	return &BillingEvidence{
		SchemaVersion:   schemaVer,
		EventID:         eventID,
		NewAPIRequestID: reqID,
		LiteLLMCallID:   callID,
		FinalModelID:    finalModelID,
		AttemptID:       attemptID,
		CostAmount:      costStr,
		Currency:        currency,
		CostFinalized:   costFinalized,
		PriceSource:     priceSource,
		Usage:           usageMap,
		Status:          status,
		ProducerVersion: producerVersion,
		CostDecimal:     costDec,
	}, nil
}

// WaitForBillingEvidence fetches zz:billing:ev:{reqID} and, if not finalized yet,
// subscribes to zz:billing:notify:{reqID} for a bounded wait duration.
func WaitForBillingEvidence(rdb *redis.Client, reqID string, timeout time.Duration) (*BillingEvidence, error, bool) {
	if rdb == nil || strings.TrimSpace(reqID) == "" {
		return nil, nil, true
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	evKey := BillingEvidenceKeyPrefix + reqID
	notifyCh := BillingNotifyChannelPrefix + reqID

	var lastNonFinal *BillingEvidence
	tryGet := func() (*BillingEvidence, error, bool) {
		val, err := rdb.Get(ctx, evKey).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				return nil, nil, false
			}
			return nil, nil, false
		}
		ev, vErr := ValidateBillingEvidence([]byte(val), reqID)
		if vErr != nil {
			return nil, vErr, true
		}
		if ev.CostFinalized {
			return ev, nil, true
		}
		lastNonFinal = ev
		return nil, nil, false
	}

	if ev, err, done := tryGet(); done {
		return ev, err, false
	}
	if timeout <= 0 {
		return lastNonFinal, nil, true
	}

	pubsub := rdb.Subscribe(ctx, notifyCh)
	defer func() { _ = pubsub.Close() }()
	// Wait briefly for subscription confirmation so we don't miss notifications.
	_, _ = pubsub.ReceiveTimeout(ctx, 100*time.Millisecond)

	// Re-check after subscribing to close any GET -> SUBSCRIBE race window.
	if ev, err, done := tryGet(); done {
		return ev, err, false
	}

	msgCh := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return lastNonFinal, nil, true
		case _, ok := <-msgCh:
			if !ok {
				return lastNonFinal, nil, true
			}
			if ev, err, done := tryGet(); done {
				return ev, err, false
			}
		}
	}
}

// ClaimBillingSettlementIdempotency enforces idempotency per (reqID, eventID, attemptID)
// so duplicate callbacks or compensator ticks never double-charge.
func ClaimBillingSettlementIdempotency(rdb *redis.Client, reqID, eventID, attemptID string) (bool, error) {
	if strings.TrimSpace(reqID) == "" {
		return false, nil
	}
	claimVal := eventID + ":" + attemptID
	if rdb != nil {
		key := BillingSettledKeyPrefix + reqID
		ok, err := rdb.SetNX(context.Background(), key, claimVal, BillingPendingTTL).Result()
		if err == nil {
			return !ok, nil
		}
	}
	if _, loaded := inMemorySettledClaims.LoadOrStore(reqID, claimVal); loaded {
		return true, nil
	}
	return false, nil
}

// PendingBillingMeta stores minimal request-level context in Redis for the
// narrow pending_evidence compensator (never scans SQL/CH tables).
type PendingBillingMeta struct {
	RequestID        string  `json:"request_id"`
	UserID           int     `json:"user_id"`
	TokenID          int     `json:"token_id"`
	TokenKey         string  `json:"token_key"`
	ChannelID        int     `json:"channel_id"`
	ModelName        string  `json:"model_name"`
	PreConsumedQuota int     `json:"pre_consumed_quota"`
	Markup           float64 `json:"markup"`
	IsPlayground     bool    `json:"is_playground"`
	BillingSource    string  `json:"billing_source"`
	SubscriptionID   int     `json:"subscription_id"`
	CreatedAtUnix    int64   `json:"created_at_unix"`
}

func EnqueuePendingBillingEvidence(rdb *redis.Client, meta PendingBillingMeta) error {
	if rdb == nil || strings.TrimSpace(meta.RequestID) == "" {
		return nil
	}
	if meta.CreatedAtUnix == 0 {
		meta.CreatedAtUnix = time.Now().Unix()
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pipe := rdb.TxPipeline()
	pipe.SAdd(ctx, BillingPendingSetKey, meta.RequestID)
	pipe.Set(ctx, BillingPendingMetaPrefix+meta.RequestID, string(encoded), BillingPendingTTL)
	_, err = pipe.Exec(ctx)
	return err
}

func removePendingBillingEntry(ctx context.Context, rdb *redis.Client, reqID string) {
	if rdb == nil || reqID == "" {
		return
	}
	pipe := rdb.TxPipeline()
	pipe.SRem(ctx, BillingPendingSetKey, reqID)
	pipe.Del(ctx, BillingPendingMetaPrefix+reqID)
	_, _ = pipe.Exec(ctx)
}

func applyPendingQuotaDelta(meta PendingBillingMeta, actualQuota int) error {
	delta := actualQuota - meta.PreConsumedQuota
	if delta != 0 {
		if meta.BillingSource == BillingSourceSubscription && meta.SubscriptionID > 0 {
			if err := model.PostConsumeUserSubscriptionDelta(meta.SubscriptionID, int64(delta)); err != nil {
				return err
			}
		} else {
			if delta > 0 {
				if err := model.DecreaseUserQuota(meta.UserID, delta, false); err != nil {
					return err
				}
			} else {
				if err := model.IncreaseUserQuota(meta.UserID, -delta, false); err != nil {
					return err
				}
			}
		}
		if !meta.IsPlayground && meta.TokenID > 0 {
			if delta > 0 {
				if err := model.DecreaseTokenQuota(meta.TokenID, meta.TokenKey, delta); err != nil {
					return err
				}
			} else {
				if err := model.IncreaseTokenQuota(meta.TokenID, meta.TokenKey, -delta); err != nil {
					return err
				}
			}
		}
		if meta.UserID > 0 {
			model.UpdateUserUsedQuota(meta.UserID, delta)
		}
		if meta.ChannelID > 0 {
			model.UpdateChannelUsedQuota(meta.ChannelID, delta)
		}
	}
	return nil
}

// ProcessPendingBillingEvidenceOnce drains only the narrow Redis pending set
// zz:billing:pending, settling finalized late evidence in-place on the single
// type=2 log row with zero type=3 rows and zero full-table scans.
func ProcessPendingBillingEvidenceOnce(ctx context.Context, rdb *redis.Client) int {
	if rdb == nil {
		return 0
	}
	reqIDs, err := rdb.SMembers(ctx, BillingPendingSetKey).Result()
	if err != nil || len(reqIDs) == 0 {
		return 0
	}

	processed := 0
	for _, reqID := range reqIDs {
		reqID = strings.TrimSpace(reqID)
		if reqID == "" {
			continue
		}

		metaRaw, metaErr := rdb.Get(ctx, BillingPendingMetaPrefix+reqID).Result()
		if metaErr != nil {
			if errors.Is(metaErr, redis.Nil) {
				common.SysError(fmt.Sprintf("pending_evidence meta expired/missing for request_id=%s", reqID))
				removePendingBillingEntry(ctx, rdb, reqID)
			}
			continue
		}
		var meta PendingBillingMeta
		if err := json.Unmarshal([]byte(metaRaw), &meta); err != nil {
			common.SysError(fmt.Sprintf("corrupt pending_evidence meta for request_id=%s: %v", reqID, err))
			removePendingBillingEntry(ctx, rdb, reqID)
			continue
		}

		evRaw, evErr := rdb.Get(ctx, BillingEvidenceKeyPrefix+reqID).Result()
		if evErr != nil {
			if errors.Is(evErr, redis.Nil) && meta.CreatedAtUnix > 0 &&
				time.Since(time.Unix(meta.CreatedAtUnix, 0)) > BillingPendingMaxAge {
				common.SysError(fmt.Sprintf("pending_evidence exceeded max age for request_id=%s", reqID))
				removePendingBillingEntry(ctx, rdb, reqID)
			}
			continue
		}

		ev, valErr := ValidateBillingEvidence([]byte(evRaw), reqID)
		if valErr != nil {
			common.SysError(fmt.Sprintf("pending_evidence anomaly schema for request_id=%s: %v", reqID, valErr))
			_ = model.MergeAndUpdatePendingConsumeLogByRequestID(reqID, meta.PreConsumedQuota, map[string]any{
				"billing_contract_version": BillingEvidenceSchemaVersion,
				"billing_price_source":     "unknown",
				"billing_status":           "anomaly_blocked",
			})
			removePendingBillingEntry(ctx, rdb, reqID)
			processed++
			continue
		}
		if !ev.CostFinalized {
			continue
		}
		if ev.PriceSource == "unknown" || (ev.CostDecimal.IsZero() && (ev.Status == "succeeded" || ev.UsageHasPositiveTokens())) {
			common.SysError(fmt.Sprintf("pending_evidence anomaly cost/source for request_id=%s price_source=%s cost=%s", reqID, ev.PriceSource, ev.CostAmount))
			_ = model.MergeAndUpdatePendingConsumeLogByRequestID(reqID, meta.PreConsumedQuota, map[string]any{
				"billing_contract_version": BillingEvidenceSchemaVersion,
				"billing_price_source":     ev.PriceSource,
				"billing_status":           "anomaly_blocked",
				"final_model_id":           ev.FinalModelID,
				"attempt_id":               ev.AttemptID,
			})
			removePendingBillingEntry(ctx, rdb, reqID)
			processed++
			continue
		}

		alreadySettled, idempErr := ClaimBillingSettlementIdempotency(rdb, reqID, ev.EventID, ev.AttemptID)
		if idempErr != nil {
			common.SysError(fmt.Sprintf("pending_evidence idempotency check failed for request_id=%s: %v", reqID, idempErr))
			continue
		}
		if alreadySettled {
			removePendingBillingEntry(ctx, rdb, reqID)
			continue
		}

		markup := meta.Markup
		if markup <= 0 {
			markup = GetDefaultRetailMarkup()
		}
		fee := ev.CostDecimal.Mul(decimal.NewFromFloat(markup))
		actualQuota, _ := common.QuotaFromDecimalChecked(fee.Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
		if ev.CostDecimal.IsPositive() && actualQuota == 0 {
			actualQuota = 1
		}

		if err := applyPendingQuotaDelta(meta, actualQuota); err != nil {
			common.SysError(fmt.Sprintf("pending_evidence quota delta failed for request_id=%s: %v", reqID, err))
			continue
		}

		_ = model.MergeAndUpdatePendingConsumeLogByRequestID(reqID, actualQuota, map[string]any{
			"billing_contract_version": BillingEvidenceSchemaVersion,
			"billing_price_source":     ev.PriceSource,
			"billing_status":           "settled",
			"final_model_id":           ev.FinalModelID,
			"attempt_id":               ev.AttemptID,
			"upstream_cost_usd":        ev.CostDecimal.StringFixed(8),
			"upstream_markup":          markup,
		})
		removePendingBillingEntry(ctx, rdb, reqID)
		processed++
	}
	return processed
}

// StartPendingBillingCompensator launches the lightweight narrow Redis-set
// compensator goroutine for pending_evidence rows.
func StartPendingBillingCompensator() {
	compensatorStartOnce.Do(func() {
		intervalSec := BillingCompensateIntervalSec
		if raw := strings.TrimSpace(os.Getenv("ZZ_BILLING_COMPENSATE_INTERVAL_SEC")); raw != "" {
			if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
				intervalSec = parsed
			}
		}
		gopool.Go(func() {
			ticker := time.NewTicker(time.Duration(intervalSec) * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				rdb := GetBillingEvidenceRedisClient()
				if rdb == nil {
					continue
				}
				ProcessPendingBillingEvidenceOnce(context.Background(), rdb)
			}
		})
	})
}
