package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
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
	"gorm.io/gorm"
)

const (
	BillingEvidenceSchemaVersion = "1"
	BillingEvidenceKeyPrefix     = "zz:billing:ev:"
	BillingNotifyChannelPrefix   = "zz:billing:notify:"
	BillingPendingSetKey         = "zz:billing:pending"
	BillingPendingMetaPrefix     = "zz:billing:pending:meta:"
	BillingSettledKeyPrefix      = "zz:billing:settled:"

	DefaultBillingWaitTimeoutMs    = 1500
	MinBillingWaitTimeoutMs        = 1000
	MaxBillingWaitTimeoutMs        = 2000
	DefaultFailoverFailWaitMs      = 250
	MaxFailoverFailWaitMs          = 350
	DisconnectGraceMaxMs           = 1000
	DefaultRetailMarkup            = 1.1
	DefaultMaxFallbackFloorCostUSD = 5.0
	BillingPendingTTL              = 24 * time.Hour
	BillingPendingMaxAge           = 2 * time.Hour
	BillingCompensateIntervalSec   = 5
	FailoverBillingModeUserPays    = "user_pays_cumulative"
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

	billingEvidenceOptionalFields = map[string]struct{}{
		"failover_billing_mode":   {},
		"attempt_count":           {},
		"attempt_costs_breakdown": {},
	}

	billingPriceSources = map[string]struct{}{
		"provider_reported":       {},
		"litellm_cost_map":        {},
		"custom_deployment_price": {},
		"estimated_partial":       {},
		"unknown":                 {},
	}

	billingEventStatuses = map[string]struct{}{
		"succeeded": {},
		"failed":    {},
		"partial":   {},
	}
)

type inMemorySettledClaim struct {
	claimVal  string
	expiresAt time.Time
}

var (
	billingEvidenceClientMu     sync.Mutex
	billingEvidenceCustomClient *redis.Client
	billingEvidenceCustomURL    string
	billingEvidenceTestOverride bool
	billingEvidenceTestClient   *redis.Client
	inMemorySettledMu           sync.Mutex
	inMemorySettledClaims       = make(map[string]inMemorySettledClaim)
	inMemorySettledLastSweep    time.Time
	compensatorStartOnce        sync.Once
)

const releaseBillingIdempotencyLua = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`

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

// GetFailoverFailureWaitTimeout returns the bounded wait duration used on
// failed streams only when the Redis billing key is missing (default 250ms,
// clamped to [0ms, 350ms]).
func GetFailoverFailureWaitTimeout() time.Duration {
	ms := DefaultFailoverFailWaitMs
	if raw := strings.TrimSpace(os.Getenv("ZZ_FAILOVER_FAIL_BILLING_WAIT_MS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			ms = parsed
		}
	}
	if ms < 0 {
		ms = 0
	}
	if ms > MaxFailoverFailWaitMs {
		ms = MaxFailoverFailWaitMs
	}
	return time.Duration(ms) * time.Millisecond
}

// GetMaxFallbackFloorQuota returns the upper bound for FallbackFloorQuota when
// preConsumedQuota is 0 (trusted zero-preconsume users). It reads
// ZZ_QUALITY_FAILOVER_MAX_ESTIMATED_COST_USD and defaults to $5.0 USD.
func GetMaxFallbackFloorQuota() int {
	maxCost := decimal.NewFromFloat(DefaultMaxFallbackFloorCostUSD)
	if raw := strings.TrimSpace(os.Getenv("ZZ_QUALITY_FAILOVER_MAX_ESTIMATED_COST_USD")); raw != "" {
		if parsed, err := decimal.NewFromString(raw); err == nil && parsed.IsPositive() {
			maxCost = parsed
		}
	}
	quota := common.QuotaFromDecimal(maxCost.Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
	if quota <= 0 {
		return common.MaxQuota
	}
	return quota
}

// GetDefaultRetailMarkup returns the default retail markup (reading
// ZZ_RETAIL_MARKUP first, then ZZ_DEFAULT_RETAIL_MARKUP, then
// GATEWAY_SYNC_UPSTREAM_MARKUP, falling back to 1.1).
func GetDefaultRetailMarkup() float64 {
	for _, key := range []string{"ZZ_RETAIL_MARKUP", "ZZ_DEFAULT_RETAIL_MARKUP", "GATEWAY_SYNC_UPSTREAM_MARKUP"} {
		if raw := strings.TrimSpace(os.Getenv(key)); raw != "" {
			if parsed, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) && parsed > 0 {
				return parsed
			}
		}
	}
	return DefaultRetailMarkup
}

// BillingEvidence represents the strict 13-field versioned 1R-Full billing
// evidence contract emitted by LiteLLM into Redis.
type BillingEvidence struct {
	SchemaVersion         string           `json:"schema_version"`
	EventID               string           `json:"event_id"`
	NewAPIRequestID       string           `json:"newapi_request_id"`
	LiteLLMCallID         string           `json:"litellm_call_id"`
	FinalModelID          string           `json:"final_model_id"`
	AttemptID             string           `json:"attempt_id"`
	CostAmount            string           `json:"cost_amount"`
	Currency              string           `json:"currency"`
	CostFinalized         bool             `json:"cost_finalized"`
	PriceSource           string           `json:"price_source"`
	Usage                 map[string]any   `json:"usage"`
	Status                string           `json:"status"`
	ProducerVersion       string           `json:"producer_version"`
	FailoverBillingMode   string           `json:"failover_billing_mode,omitempty"`
	AttemptCount          int              `json:"attempt_count,omitempty"`
	AttemptCostsBreakdown []map[string]any `json:"attempt_costs_breakdown,omitempty"`
	CostDecimal           decimal.Decimal  `json:"-"`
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
	if err := common.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("%s must be a string", field)
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", fmt.Errorf("%s must be a non-empty string", field)
	}
	return trimmed, nil
}

// ValidateBillingEvidence enforces the strict 13-field versioned evidence contract
// plus allowlisted optional failover billing fields.
func ValidateBillingEvidence(raw []byte, expectedRequestID string) (*BillingEvidence, error) {
	var rawFields map[string]json.RawMessage
	if err := common.Unmarshal(raw, &rawFields); err != nil {
		return nil, fmt.Errorf("invalid billing evidence json: %w", err)
	}
	if rawFields == nil {
		return nil, errors.New("billing evidence must be a JSON object")
	}
	if len(rawFields) < len(billingEvidenceRequiredFields) {
		return nil, fmt.Errorf("billing evidence must contain at least %d fields, got %d", len(billingEvidenceRequiredFields), len(rawFields))
	}
	requiredSet := make(map[string]struct{}, len(billingEvidenceRequiredFields))
	for _, field := range billingEvidenceRequiredFields {
		requiredSet[field] = struct{}{}
		if _, ok := rawFields[field]; !ok {
			return nil, fmt.Errorf("billing evidence missing required field %q", field)
		}
	}
	for field := range rawFields {
		if _, ok := requiredSet[field]; ok {
			continue
		}
		if _, ok := billingEvidenceOptionalFields[field]; !ok {
			return nil, fmt.Errorf("billing evidence contains unsupported field %q", field)
		}
	}

	var genericTree any
	if err := common.Unmarshal(raw, &genericTree); err != nil {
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
	if err := common.Unmarshal(rawFields["cost_finalized"], &costFinalized); err != nil {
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
	if err := common.Unmarshal(rawFields["usage"], &usageMap); err != nil || usageMap == nil {
		return nil, errors.New("usage must be a JSON object")
	}

	var failoverMode string
	if rawMode, ok := rawFields["failover_billing_mode"]; ok {
		modeStr, mErr := decodeStrictString(rawMode, "failover_billing_mode")
		if mErr != nil {
			return nil, mErr
		}
		if modeStr != FailoverBillingModeUserPays {
			return nil, fmt.Errorf("unsupported failover_billing_mode %q", modeStr)
		}
		failoverMode = modeStr
	}

	var attemptCount int
	if rawCount, ok := rawFields["attempt_count"]; ok {
		var countFloat float64
		if err := common.Unmarshal(rawCount, &countFloat); err != nil || countFloat < 1 || countFloat != float64(int(countFloat)) {
			return nil, errors.New("attempt_count must be an integer >= 1")
		}
		attemptCount = int(countFloat)
	}

	var breakdown []map[string]any
	if rawBD, ok := rawFields["attempt_costs_breakdown"]; ok {
		if err := common.Unmarshal(rawBD, &breakdown); err != nil || breakdown == nil {
			return nil, errors.New("attempt_costs_breakdown must be a JSON array")
		}
	}

	return &BillingEvidence{
		SchemaVersion:         schemaVer,
		EventID:               eventID,
		NewAPIRequestID:       reqID,
		LiteLLMCallID:         callID,
		FinalModelID:          finalModelID,
		AttemptID:             attemptID,
		CostAmount:            costStr,
		Currency:              currency,
		CostFinalized:         costFinalized,
		PriceSource:           priceSource,
		Usage:                 usageMap,
		Status:                status,
		ProducerVersion:       producerVersion,
		FailoverBillingMode:   failoverMode,
		AttemptCount:          attemptCount,
		AttemptCostsBreakdown: breakdown,
		CostDecimal:           costDec,
	}, nil
}

func waitForBillingEvidenceInternal(
	rdb *redis.Client,
	reqID string,
	timeout time.Duration,
	receiveTimeout time.Duration,
	failoverModeOnly bool,
) (*BillingEvidence, error, bool) {
	if rdb == nil || strings.TrimSpace(reqID) == "" {
		return nil, nil, true
	}

	evKey := BillingEvidenceKeyPrefix + reqID
	notifyCh := BillingNotifyChannelPrefix + reqID

	var lastNonFinal *BillingEvidence
	tryGet := func(ctx context.Context) (*BillingEvidence, error, bool) {
		val, err := rdb.Get(ctx, evKey).Result()
		if err != nil {
			if errors.Is(err, redis.Nil) {
				return nil, nil, false
			}
			return nil, nil, failoverModeOnly
		}
		ev, vErr := ValidateBillingEvidence([]byte(val), reqID)
		if vErr != nil {
			return nil, vErr, true
		}
		if failoverModeOnly || ev.CostFinalized || ev.Status == "partial" {
			return ev, nil, true
		}
		lastNonFinal = ev
		return nil, nil, false
	}

	// Initial check uses Background so timeout <= 0 still performs a 0ms Redis GET.
	if ev, err, done := tryGet(context.Background()); done {
		return ev, err, false
	}
	if timeout <= 0 {
		return lastNonFinal, nil, true
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	pubsub := rdb.Subscribe(ctx, notifyCh)
	defer func() { _ = pubsub.Close() }()
	// Wait briefly for subscription confirmation so we don't miss notifications.
	_, _ = pubsub.ReceiveTimeout(ctx, receiveTimeout)

	// Re-check after subscribing to close any GET -> SUBSCRIBE race window.
	if ev, err, done := tryGet(ctx); done {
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
			if ev, err, done := tryGet(ctx); done {
				return ev, err, false
			}
		}
	}
}

// WaitForFailoverUserPaysEvidence checks zz:billing:ev:{reqID} immediately (0ms
// short-circuit when the key already exists) and only subscribes up to timeout
// when Redis returns redis.Nil.
func WaitForFailoverUserPaysEvidence(rdb *redis.Client, reqID string, timeout time.Duration) (*BillingEvidence, error) {
	ev, err, _ := waitForBillingEvidenceInternal(rdb, reqID, timeout, 50*time.Millisecond, true)
	return ev, err
}

// WaitForBillingEvidence fetches zz:billing:ev:{reqID} and, if not finalized yet,
// subscribes to zz:billing:notify:{reqID} for a bounded wait duration.
func WaitForBillingEvidence(rdb *redis.Client, reqID string, timeout time.Duration) (*BillingEvidence, error, bool) {
	return waitForBillingEvidenceInternal(rdb, reqID, timeout, 100*time.Millisecond, false)
}

func cleanupExpiredInMemoryClaimsLocked(now time.Time) {
	if now.Sub(inMemorySettledLastSweep) < time.Minute && len(inMemorySettledClaims) < 64 {
		return
	}
	for k, v := range inMemorySettledClaims {
		if !v.expiresAt.After(now) {
			delete(inMemorySettledClaims, k)
		}
	}
	inMemorySettledLastSweep = now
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
	now := time.Now()
	inMemorySettledMu.Lock()
	defer inMemorySettledMu.Unlock()
	cleanupExpiredInMemoryClaimsLocked(now)
	if existing, ok := inMemorySettledClaims[reqID]; ok {
		if existing.expiresAt.After(now) {
			return true, nil
		}
		delete(inMemorySettledClaims, reqID)
	}
	inMemorySettledClaims[reqID] = inMemorySettledClaim{
		claimVal:  claimVal,
		expiresAt: now.Add(BillingPendingTTL),
	}
	return false, nil
}

// ReleaseBillingSettlementIdempotency releases a claimed idempotency lock only
// when its stored value matches eventID:attemptID (CAS), so transient DB errors
// allow the compensator to retry without leaving an orphaned permanent lock.
func ReleaseBillingSettlementIdempotency(rdb *redis.Client, reqID, eventID, attemptID string) {
	if strings.TrimSpace(reqID) == "" {
		return
	}
	claimVal := eventID + ":" + attemptID
	if rdb != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err := rdb.Eval(ctx, releaseBillingIdempotencyLua, []string{BillingSettledKeyPrefix + reqID}, claimVal).Err()
		if err != nil && !errors.Is(err, redis.Nil) {
			common.SysError(fmt.Sprintf("release billing idempotency key failed for request_id=%s: %v", reqID, err))
		}
	}
	inMemorySettledMu.Lock()
	if existing, ok := inMemorySettledClaims[reqID]; ok && existing.claimVal == claimVal {
		delete(inMemorySettledClaims, reqID)
	}
	inMemorySettledMu.Unlock()
}

// PendingBillingMeta stores minimal non-secret request-level context in Redis
// for the narrow pending_evidence compensator (never stores plaintext TokenKey
// and never scans SQL/CH tables).
// FallbackFloorQuota persists the conservative locally computed delivery cost:
// clamped to [0, PreConsumedQuota] when PreConsumedQuota > 0, or to
// [0, GetMaxFallbackFloorQuota()] for trusted zero-preconsume users
// (PreConsumedQuota <= 0). Legacy Redis entries lacking this field unmarshal
// as 0, safely refunding PreConsumedQuota on expiry.
type PendingBillingMeta struct {
	RequestID          string  `json:"request_id"`
	UserID             int     `json:"user_id"`
	TokenID            int     `json:"token_id"`
	Username           string  `json:"username,omitempty"`
	Group              string  `json:"group,omitempty"`
	ChannelID          int     `json:"channel_id"`
	ModelName          string  `json:"model_name"`
	PreConsumedQuota   int     `json:"pre_consumed_quota"`
	FallbackFloorQuota int     `json:"fallback_floor_quota,omitempty"`
	QuotaSettled       bool    `json:"quota_settled,omitempty"`
	SettledQuota       int     `json:"settled_quota,omitempty"`
	Markup             float64 `json:"markup"`
	IsPlayground       bool    `json:"is_playground"`
	BillingSource      string  `json:"billing_source"`
	SubscriptionID     int     `json:"subscription_id"`
	CreatedAtUnix      int64   `json:"created_at_unix"`
}

func clampFallbackFloorQuota(fallbackFloorQuota, preConsumedQuota int) int {
	if fallbackFloorQuota <= 0 {
		return 0
	}
	if preConsumedQuota > 0 {
		return min(fallbackFloorQuota, preConsumedQuota)
	}
	return min(fallbackFloorQuota, GetMaxFallbackFloorQuota())
}

func EnqueuePendingBillingEvidence(rdb *redis.Client, meta PendingBillingMeta) error {
	if rdb == nil || strings.TrimSpace(meta.RequestID) == "" {
		return nil
	}
	if meta.CreatedAtUnix == 0 {
		meta.CreatedAtUnix = time.Now().Unix()
	}
	encoded, err := common.Marshal(meta)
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

func updatePendingBillingMeta(ctx context.Context, rdb *redis.Client, meta PendingBillingMeta) error {
	if rdb == nil || strings.TrimSpace(meta.RequestID) == "" {
		return nil
	}
	encoded, err := common.Marshal(meta)
	if err != nil {
		return err
	}
	return rdb.Set(ctx, BillingPendingMetaPrefix+meta.RequestID, string(encoded), BillingPendingTTL).Err()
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
	if delta == 0 {
		return nil
	}
	if err := model.ApplyPendingBillingQuotaDeltaTx(model.PendingBillingQuotaDeltaParams{
		UserID:         meta.UserID,
		TokenID:        meta.TokenID,
		ChannelID:      meta.ChannelID,
		IsPlayground:   meta.IsPlayground,
		IsSubscription: meta.BillingSource == BillingSourceSubscription && meta.SubscriptionID > 0,
		SubscriptionID: meta.SubscriptionID,
		Delta:          delta,
	}); err != nil {
		return err
	}
	if common.DataExportEnabled {
		username := meta.Username
		if username == "" && meta.UserID > 0 {
			username, _ = model.GetUsernameById(meta.UserID, false)
		}
		createdAt := meta.CreatedAtUnix
		if createdAt <= 0 {
			createdAt = common.GetTimestamp()
		}
		model.AdjustQuotaDataDelta(model.QuotaDataLogParams{
			UserID:    meta.UserID,
			Username:  username,
			ModelName: meta.ModelName,
			Quota:     delta,
			CreatedAt: createdAt,
			UseGroup:  meta.Group,
			TokenID:   meta.TokenID,
			ChannelID: meta.ChannelID,
			NodeName:  common.NodeName,
		})
	}
	return nil
}

func updatePendingConsumeLog(reqID string, quota int, fields map[string]any) error {
	err := model.MergeAndUpdatePendingConsumeLogByRequestID(reqID, quota, fields)
	if err != nil && !common.LogConsumeEnabled && errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

func settlePendingEntry(
	ctx context.Context,
	rdb *redis.Client,
	reqID string,
	meta PendingBillingMeta,
	eventID string,
	attemptID string,
	targetQuota int,
	fields map[string]any,
	logPrefix string,
) bool {
	quotaToRecord := targetQuota
	if !meta.QuotaSettled {
		alreadySettled, idempErr := ClaimBillingSettlementIdempotency(rdb, reqID, eventID, attemptID)
		if idempErr != nil {
			common.SysError(fmt.Sprintf("%s idempotency check failed for request_id=%s: %v", logPrefix, reqID, idempErr))
			return false
		}
		if alreadySettled {
			removePendingBillingEntry(ctx, rdb, reqID)
			return false
		}
		if err := applyPendingQuotaDelta(meta, targetQuota); err != nil {
			ReleaseBillingSettlementIdempotency(rdb, reqID, eventID, attemptID)
			common.SysError(fmt.Sprintf("%s quota delta failed for request_id=%s: %v", logPrefix, reqID, err))
			return false
		}
		meta.QuotaSettled = true
		meta.SettledQuota = targetQuota
		if err := updatePendingBillingMeta(ctx, rdb, meta); err != nil {
			common.SysError(fmt.Sprintf("%s failed to persist quota_settled state for request_id=%s: %v", logPrefix, reqID, err))
		}
	} else {
		quotaToRecord = meta.SettledQuota
	}

	if err := updatePendingConsumeLog(reqID, quotaToRecord, fields); err != nil {
		common.SysError(fmt.Sprintf("%s log update failed for request_id=%s: %v", logPrefix, reqID, err))
		return false
	}
	removePendingBillingEntry(ctx, rdb, reqID)
	return true
}

func settleExpiredPendingBilling(ctx context.Context, rdb *redis.Client, reqID string, meta PendingBillingMeta, ev *BillingEvidence) bool {
	// Legacy Redis records created before FallbackFloorQuota existed unmarshal as 0,
	// safely refunding PreConsumedQuota on expiry rather than permanently confiscating it.
	fallbackQuota := clampFallbackFloorQuota(meta.FallbackFloorQuota, meta.PreConsumedQuota)
	fields := map[string]any{
		"billing_contract_version": BillingEvidenceSchemaVersion,
		"billing_price_source":     "local_fallback",
		"billing_status":           "expired_fallback_settled",
		"fallback_floor_quota":     fallbackQuota,
	}
	if ev != nil {
		fields["final_model_id"] = ev.FinalModelID
		fields["attempt_id"] = ev.AttemptID
	}
	ok := settlePendingEntry(ctx, rdb, reqID, meta, "expired_fallback", "expiry", fallbackQuota, fields, "pending_evidence expiry")
	if ok {
		if fallbackQuota > meta.PreConsumedQuota {
			common.SysError(fmt.Sprintf("pending_evidence exceeded max age for request_id=%s: settled at fallback_floor_quota=%d (charged=%d)", reqID, fallbackQuota, fallbackQuota-meta.PreConsumedQuota))
		} else {
			common.SysError(fmt.Sprintf("pending_evidence exceeded max age for request_id=%s: settled at fallback_floor_quota=%d (refunded=%d)", reqID, fallbackQuota, meta.PreConsumedQuota-fallbackQuota))
		}
	}
	return ok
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
		if err := common.Unmarshal([]byte(metaRaw), &meta); err != nil {
			common.SysError(fmt.Sprintf("corrupt pending_evidence meta for request_id=%s: %v", reqID, err))
			removePendingBillingEntry(ctx, rdb, reqID)
			continue
		}

		isExpired := meta.CreatedAtUnix > 0 && time.Since(time.Unix(meta.CreatedAtUnix, 0)) > BillingPendingMaxAge

		evRaw, evErr := rdb.Get(ctx, BillingEvidenceKeyPrefix+reqID).Result()
		if evErr != nil {
			if errors.Is(evErr, redis.Nil) && (isExpired || meta.QuotaSettled) {
				if settleExpiredPendingBilling(ctx, rdb, reqID, meta, nil) {
					processed++
				}
			}
			continue
		}

		ev, valErr := ValidateBillingEvidence([]byte(evRaw), reqID)
		if valErr != nil {
			common.SysError(fmt.Sprintf("pending_evidence anomaly schema for request_id=%s: %v", reqID, valErr))
			if err := updatePendingConsumeLog(reqID, meta.PreConsumedQuota, map[string]any{
				"billing_contract_version": BillingEvidenceSchemaVersion,
				"billing_price_source":     "unknown",
				"billing_status":           "anomaly_blocked",
			}); err != nil {
				common.SysError(fmt.Sprintf("pending_evidence anomaly schema log update failed for request_id=%s: %v", reqID, err))
				continue
			}
			removePendingBillingEntry(ctx, rdb, reqID)
			processed++
			continue
		}
		if ev.Status == "partial" {
			partialQuota := clampFallbackFloorQuota(meta.FallbackFloorQuota, meta.PreConsumedQuota)
			fields := map[string]any{
				"billing_contract_version": BillingEvidenceSchemaVersion,
				"billing_price_source":     "local_fallback",
				"billing_status":           "disconnect_partial",
				"final_model_id":           ev.FinalModelID,
				"attempt_id":               ev.AttemptID,
				"fallback_floor_quota":     partialQuota,
			}
			if settlePendingEntry(ctx, rdb, reqID, meta, ev.EventID, ev.AttemptID, partialQuota, fields, "pending_evidence partial") {
				processed++
			}
			continue
		}
		if !ev.CostFinalized {
			if isExpired {
				if settleExpiredPendingBilling(ctx, rdb, reqID, meta, ev) {
					processed++
				}
			}
			continue
		}
		isFailoverUserPays := ev.Status == "failed" &&
			ev.FailoverBillingMode == FailoverBillingModeUserPays &&
			ev.CostFinalized &&
			ev.CostDecimal.IsPositive() &&
			ev.PriceSource != "unknown"
		if (!isFailoverUserPays && ev.Status != "succeeded") || ev.PriceSource == "unknown" || (ev.CostDecimal.IsZero() && (ev.Status == "succeeded" || ev.UsageHasPositiveTokens() || meta.FallbackFloorQuota > 0)) {
			common.SysError(fmt.Sprintf("pending_evidence anomaly cost/source/status for request_id=%s price_source=%s cost=%s status=%s", reqID, ev.PriceSource, ev.CostAmount, ev.Status))
			if err := updatePendingConsumeLog(reqID, meta.PreConsumedQuota, map[string]any{
				"billing_contract_version": BillingEvidenceSchemaVersion,
				"billing_price_source":     ev.PriceSource,
				"billing_status":           "anomaly_blocked",
				"final_model_id":           ev.FinalModelID,
				"attempt_id":               ev.AttemptID,
			}); err != nil {
				common.SysError(fmt.Sprintf("pending_evidence anomaly cost log update failed for request_id=%s: %v", reqID, err))
				continue
			}
			removePendingBillingEntry(ctx, rdb, reqID)
			processed++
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

		logStatus := "settled"
		if isFailoverUserPays {
			logStatus = "failover_exhausted_user_billed"
		}
		fields := map[string]any{
			"billing_contract_version": BillingEvidenceSchemaVersion,
			"billing_price_source":     ev.PriceSource,
			"billing_status":           logStatus,
			"final_model_id":           ev.FinalModelID,
			"attempt_id":               ev.AttemptID,
			"upstream_cost_usd":        ev.CostDecimal.StringFixed(8),
			"upstream_markup":          markup,
		}
		if ev.FailoverBillingMode != "" {
			fields["failover_billing_mode"] = ev.FailoverBillingMode
		}
		if ev.AttemptCount > 0 {
			fields["attempt_count"] = ev.AttemptCount
		}
		if actualQuota > meta.PreConsumedQuota {
			fields["over_preconsume_delta"] = actualQuota - meta.PreConsumedQuota
		}
		if settlePendingEntry(ctx, rdb, reqID, meta, ev.EventID, ev.AttemptID, actualQuota, fields, "pending_evidence") {
			processed++
		}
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
