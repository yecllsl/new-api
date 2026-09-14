package setting

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/shopspring/decimal"

	"github.com/QuantumNous/new-api/common"
)

// UpstreamDeploymentPrice is one litellm deployment's upstream price in USD
// per token, sourced from the LitellmDeploymentPrice option (single-key atomic
// hot update, maintained by the recon sidecar). All arithmetic happens in
// decimal end-to-end (design §4.3, V2-M4).
type UpstreamDeploymentPrice struct {
	In        decimal.Decimal
	Out       decimal.Decimal
	CacheRead decimal.Decimal
}

type upstreamDeploymentPriceRaw struct {
	In        json.Number `json:"in"`
	Out       json.Number `json:"out"`
	CacheRead json.Number `json:"cache_read"`
}

var (
	upstreamPriceMu    sync.RWMutex
	upstreamPriceTable = map[string]UpstreamDeploymentPrice{}
)

// UpdateLitellmDeploymentPriceByJSONString replaces the whole price table
// (PUT /api/option/ is full-replace semantics). On any parse error the
// previous table is kept untouched and the error is returned.
func UpdateLitellmDeploymentPriceByJSONString(value string) error {
	var raw map[string]upstreamDeploymentPriceRaw
	if err := common.UnmarshalJsonStr(value, &raw); err != nil {
		return err
	}
	table := make(map[string]UpstreamDeploymentPrice, len(raw))
	for id, item := range raw {
		in, err := decimal.NewFromString(item.In.String())
		if err != nil {
			return err
		}
		out, err := decimal.NewFromString(item.Out.String())
		if err != nil {
			return err
		}
		cacheRead := decimal.Zero
		if item.CacheRead.String() != "" {
			cacheRead, err = decimal.NewFromString(item.CacheRead.String())
			if err != nil {
				return err
			}
		}
		// Billing safety: a negative unit price would produce a negative charge
		// (a credit) on a stream price-table row, so reject the whole table.
		if in.IsNegative() || out.IsNegative() || cacheRead.IsNegative() {
			return fmt.Errorf("negative price for deployment %s", id)
		}
		table[id] = UpstreamDeploymentPrice{In: in, Out: out, CacheRead: cacheRead}
	}
	upstreamPriceMu.Lock()
	upstreamPriceTable = table
	upstreamPriceMu.Unlock()
	return nil
}

// GetUpstreamDeploymentPrice returns the price row for a litellm deployment id.
func GetUpstreamDeploymentPrice(deploymentID string) (UpstreamDeploymentPrice, bool) {
	upstreamPriceMu.RLock()
	defer upstreamPriceMu.RUnlock()
	price, ok := upstreamPriceTable[deploymentID]
	return price, ok
}
