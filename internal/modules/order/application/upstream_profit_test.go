package application

import (
	"testing"

	"github.com/dujiao-next/internal/constants"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	settingsintegration "github.com/dujiao-next/internal/modules/settings/schema/integration"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

type upstreamProfitSettings struct{ config jsonmap.JSON }

func (s upstreamProfitSettings) GetByKey(key string) (jsonmap.JSON, bool, error) {
	if key == constants.SettingKeyUpstreamSyncConfig {
		return s.config, true, nil
	}
	return nil, false, nil
}
func (s upstreamProfitSettings) Upsert(string, jsonmap.JSON) (jsonmap.JSON, error) {
	panic("read only")
}

func TestUpstreamProfitLimits(t *testing.T) {
	for _, tc := range []struct {
		sale, cost       string
		qty, rate, fixed int
		want             bool
	}{
		{"50", "45", 1, 0, 0, true}, {"50", "45.01", 1, 0, 0, false},
		{"200", "95", 2, 0, 0, true}, {"200", "95.01", 2, 0, 0, false},
		{"50", "44", 1, 100, 50, true}, {"50", "44", 1, 101, 50, false},
		{"50", "0", 1, 0, 0, false}, {"0", "5", 1, 0, 0, false}, {"50", "40", 1, -1, 0, false},
	} {
		cfg := settingsintegration.DefaultUpstreamSyncConfig()
		cfg.EstimatedFeeBPS = tc.rate
		cfg.EstimatedFixedFeeCents = tc.fixed
		if allowsUpstreamProfit(cfg, decimal.RequireFromString(tc.sale), decimal.RequireFromString(tc.cost), tc.qty) != tc.want {
			t.Errorf("unexpected eligibility: %+v", tc)
		}
	}
}
func TestUpstreamProfitAfterSyncAndCoupon(t *testing.T) {
	f := setupWholesaleOrderFixture(t, "profit", nil, nil, nil)
	input := orderCreateParams{Items: []CreateOrderItem{{ProductID: f.product.ID, SKUID: f.sku.ID, Quantity: 1}}}
	config := jsonmap.JSON{"profit_guard_enabled": true, "pre_order_stock_check_enabled": false}
	f.svc.settingService = settingsapp.NewService(upstreamProfitSettings{config})
	if _, err := f.svc.buildOrderResult(input); err != nil {
		t.Fatal("local order", err)
	}
	f.product.FulfillmentType = constants.FulfillmentTypeUpstream
	if err := f.db.Save(&f.product).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.buildOrderResult(input); err != ErrProductNotAvailable {
		t.Fatal("missing cost", err)
	}
	config["profit_guard_enabled"] = false
	if _, err := f.svc.buildOrderResult(input); err != nil {
		t.Fatal("disabled", err)
	}
	config["profit_guard_enabled"] = true
	f.svc.SetProductMappingService(syncingStockEnsurer(func() {
		if err := f.db.Model(&f.sku).Update("CostPriceAmount", money.FromDecimal(decimal.NewFromInt(95))).Error; err != nil {
			t.Fatal(err)
		}
	}))
	r, err := f.svc.buildOrderResult(input)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Plans[0].Item.CostPrice.Decimal.Equal(decimal.NewFromInt(95)) {
		t.Fatal("stale cost")
	}
	r.Plans[0].CouponDiscount = decimal.New(1, -2)
	if err = f.svc.checkUpstreamProfit(r.Plans); err != ErrProductNotAvailable {
		t.Fatal("coupon", err)
	}
}
