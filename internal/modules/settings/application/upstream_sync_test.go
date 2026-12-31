package settingsapp

import (
	"testing"

	"github.com/dujiao-next/internal/constants"
	settingsintegration "github.com/dujiao-next/internal/modules/settings/schema/integration"
)

func TestGetUpstreamSyncConfigFallbackToYaml(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	cfg, err := svc.GetUpstreamSyncConfig("30m")
	if err != nil {
		t.Fatalf("GetUpstreamSyncConfig failed: %v", err)
	}
	if cfg.IntervalMinutes != 30 {
		t.Fatalf("expected interval=30 (from yaml fallback), got %d", cfg.IntervalMinutes)
	}
	if !cfg.PreOrderStockCheckEnabled {
		t.Fatalf("expected pre-order check enabled by default")
	}
}

func TestGetUpstreamSyncConfigReadsFromDB(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	_, err := svc.Update(constants.SettingKeyUpstreamSyncConfig, map[string]interface{}{
		"interval_minutes":              360,
		"pre_order_stock_check_enabled": false,
	})
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}

	cfg, err := svc.GetUpstreamSyncConfig("5m")
	if err != nil {
		t.Fatalf("GetUpstreamSyncConfig failed: %v", err)
	}
	if cfg.IntervalMinutes != 360 {
		t.Fatalf("expected interval=360 (from DB), got %d", cfg.IntervalMinutes)
	}
	if cfg.PreOrderStockCheckEnabled {
		t.Fatalf("expected pre-order check disabled per DB setting")
	}
}

func TestUpdateUpstreamSyncConfigNormalizesBelowMinimum(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyUpstreamSyncConfig, map[string]interface{}{
		"interval_minutes": 1, // < 5
	})
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	assertSettingIntValue(t, result, "interval_minutes", settingsintegration.DefaultUpstreamSyncConfig().IntervalMinutes)
}

func TestUpdateUpstreamSyncConfigClampsAboveMaximum(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyUpstreamSyncConfig, map[string]interface{}{
		"interval_minutes": 99999,
	})
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	maximum := settingsintegration.NormalizeUpstreamSyncConfig(settingsintegration.UpstreamSyncConfig{IntervalMinutes: 99999}).IntervalMinutes
	assertSettingIntValue(t, result, "interval_minutes", maximum)
}
func TestProfitGuardConfig(t *testing.T) {
	svc := NewService(newMockSettingRepo())
	key := constants.SettingKeyUpstreamSyncConfig
	cfg, err := svc.GetUpstreamSyncConfig("")
	if err != nil || cfg.ProfitGuardEnabled {
		t.Fatal("default", err)
	}
	if _, err := svc.Update(key, map[string]any{"min_profit_cents": float64(100000000)}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []any{-1, 1.1, "bad", 9500} {
		if _, err := svc.Update(key, map[string]any{"estimated_fee_bps": bad}); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if _, err := svc.Update(key, map[string]any{"profit_guard_enabled": true, "min_profit_cents": 0, "min_margin_bps": 520, "estimated_fee_bps": 210, "estimated_fixed_fee_cents": 30}); err != nil {
		t.Fatal(err)
	}
	cfg, err = svc.GetUpstreamSyncConfig("")
	if err != nil || !cfg.ProfitGuardEnabled || cfg.MinMarginBPS != 520 || cfg.MinProfitCents != 0 || cfg.EstimatedFeeBPS != 210 || cfg.EstimatedFixedFeeCents != 30 {
		t.Fatalf("config %+v %v", cfg, err)
	}
}
