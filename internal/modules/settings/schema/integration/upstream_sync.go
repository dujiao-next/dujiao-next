package settingsintegration

import (
	"fmt"
	"strconv"
	"time"

	"github.com/dujiao-next/internal/constants"
	settingsvalue "github.com/dujiao-next/internal/modules/settings/schema/value"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

const (
	upstreamSyncIntervalMinDefault = 5
	upstreamSyncIntervalMinMin     = 5
	upstreamSyncIntervalMinMax     = 1440

	upstreamSyncPageSizeDefault    = 50
	upstreamSyncPageSizeMin        = 10
	upstreamSyncPageSizeMax        = 200
	upstreamSyncMaxPagesDefault    = 200
	upstreamSyncMaxPagesMin        = 10
	upstreamSyncMaxPagesMax        = 500
	upstreamSyncConnConcurrencyDef = 3
	upstreamSyncConnConcurrencyMin = 1
	upstreamSyncConnConcurrencyMax = 10
)

// UpstreamSyncConfig 是上游同步设置的 typed representation。
type UpstreamSyncConfig struct {
	ProfitGuardEnabled        bool `json:"profit_guard_enabled"`
	MinProfitCents            int  `json:"min_profit_cents"`
	MinMarginBPS              int  `json:"min_margin_bps"`
	EstimatedFeeBPS           int  `json:"estimated_fee_bps"`
	EstimatedFixedFeeCents    int  `json:"estimated_fixed_fee_cents"`
	IntervalMinutes           int  `json:"interval_minutes"`
	PreOrderStockCheckEnabled bool `json:"pre_order_stock_check_enabled"`
	SyncPageSize              int  `json:"sync_page_size"`
	SyncMaxPages              int  `json:"sync_max_pages"`
	SyncConnConcurrency       int  `json:"sync_conn_concurrency"`
}

// DefaultUpstreamSyncConfig 返回稳定的上游同步默认设置。
func DefaultUpstreamSyncConfig() UpstreamSyncConfig {
	return UpstreamSyncConfig{
		MinProfitCents: 500, MinMarginBPS: 500,
		IntervalMinutes:           upstreamSyncIntervalMinDefault,
		PreOrderStockCheckEnabled: true,
		SyncPageSize:              upstreamSyncPageSizeDefault,
		SyncMaxPages:              upstreamSyncMaxPagesDefault,
		SyncConnConcurrency:       upstreamSyncConnConcurrencyDef,
	}
}

// NormalizeUpstreamSyncConfig 归一化上游同步范围。
func NormalizeUpstreamSyncConfig(config UpstreamSyncConfig) UpstreamSyncConfig {
	if config.IntervalMinutes < upstreamSyncIntervalMinMin {
		config.IntervalMinutes = upstreamSyncIntervalMinDefault
	}
	if config.IntervalMinutes > upstreamSyncIntervalMinMax {
		config.IntervalMinutes = upstreamSyncIntervalMinMax
	}
	if config.SyncPageSize < upstreamSyncPageSizeMin {
		config.SyncPageSize = upstreamSyncPageSizeDefault
	}
	if config.SyncPageSize > upstreamSyncPageSizeMax {
		config.SyncPageSize = upstreamSyncPageSizeMax
	}
	if config.SyncMaxPages < upstreamSyncMaxPagesMin {
		config.SyncMaxPages = upstreamSyncMaxPagesDefault
	}
	if config.SyncMaxPages > upstreamSyncMaxPagesMax {
		config.SyncMaxPages = upstreamSyncMaxPagesMax
	}
	if config.SyncConnConcurrency < upstreamSyncConnConcurrencyMin {
		config.SyncConnConcurrency = upstreamSyncConnConcurrencyDef
	}
	if config.SyncConnConcurrency > upstreamSyncConnConcurrencyMax {
		config.SyncConnConcurrency = upstreamSyncConnConcurrencyMax
	}
	return config
}

// DecodeUpstreamSyncConfig 从持久化 JSON 解码，并对缺失字段使用 fallback。
func DecodeUpstreamSyncConfig(raw jsonmap.JSON, fallback UpstreamSyncConfig) UpstreamSyncConfig {
	result := NormalizeUpstreamSyncConfig(fallback)
	if v, ok := raw["profit_guard_enabled"]; ok {
		result.ProfitGuardEnabled = settingsvalue.ParseBool(v)
	}
	for key, dst := range map[string]*int{
		"min_profit_cents":          &result.MinProfitCents,
		"min_margin_bps":            &result.MinMarginBPS,
		"estimated_fee_bps":         &result.EstimatedFeeBPS,
		"estimated_fixed_fee_cents": &result.EstimatedFixedFeeCents,
	} {
		if v, ok := raw[key]; ok {
			text := fmt.Sprint(v)
			if f, ok := v.(float64); ok {
				text = strconv.FormatFloat(f, 'f', -1, 64)
			}
			n, err := strconv.ParseInt(text, 10, 32)
			if err != nil {
				*dst = -1
			} else {
				*dst = int(n)
			}
		}
	}
	if parsed, err := settingsvalue.ParseInt(raw[constants.SettingFieldUpstreamSyncIntervalMin]); err == nil {
		result.IntervalMinutes = parsed
	}
	if value, exists := raw[constants.SettingFieldUpstreamPreOrderCheck]; exists {
		result.PreOrderStockCheckEnabled = settingsvalue.ParseBool(value)
	}
	if parsed, err := settingsvalue.ParseInt(raw[constants.SettingFieldUpstreamSyncPageSize]); err == nil {
		result.SyncPageSize = parsed
	}
	if parsed, err := settingsvalue.ParseInt(raw[constants.SettingFieldUpstreamSyncMaxPages]); err == nil {
		result.SyncMaxPages = parsed
	}
	if parsed, err := settingsvalue.ParseInt(raw[constants.SettingFieldUpstreamSyncConcurrency]); err == nil {
		result.SyncConnConcurrency = parsed
	}
	return NormalizeUpstreamSyncConfig(result)
}

// EncodeUpstreamSyncConfig 把 typed setting 编码为稳定的持久化 JSON。
func EncodeUpstreamSyncConfig(config UpstreamSyncConfig) jsonmap.JSON {
	normalized := NormalizeUpstreamSyncConfig(config)
	return jsonmap.JSON{
		"profit_guard_enabled":                        normalized.ProfitGuardEnabled,
		"min_profit_cents":                            normalized.MinProfitCents,
		"min_margin_bps":                              normalized.MinMarginBPS,
		"estimated_fee_bps":                           normalized.EstimatedFeeBPS,
		"estimated_fixed_fee_cents":                   normalized.EstimatedFixedFeeCents,
		constants.SettingFieldUpstreamSyncIntervalMin: normalized.IntervalMinutes,
		constants.SettingFieldUpstreamPreOrderCheck:   normalized.PreOrderStockCheckEnabled,
		constants.SettingFieldUpstreamSyncPageSize:    normalized.SyncPageSize,
		constants.SettingFieldUpstreamSyncMaxPages:    normalized.SyncMaxPages,
		constants.SettingFieldUpstreamSyncConcurrency: normalized.SyncConnConcurrency,
	}
}

// NormalizeUpstreamSyncConfigJSON 是 Registry 使用的原始 JSON 写入策略。
func NormalizeUpstreamSyncConfigJSON(raw jsonmap.JSON) jsonmap.JSON {
	return EncodeUpstreamSyncConfig(DecodeUpstreamSyncConfig(raw, DefaultUpstreamSyncConfig()))
}

// UpstreamSyncFallback 将 config.yml 的 duration fallback 转为 typed setting。
func UpstreamSyncFallback(fallbackInterval string) UpstreamSyncConfig {
	fallback := DefaultUpstreamSyncConfig()
	if minutes := parseDurationToMinutes(fallbackInterval); minutes > 0 {
		fallback.IntervalMinutes = minutes
	}
	return NormalizeUpstreamSyncConfig(fallback)
}

// FormatUpstreamSyncIntervalForScheduler 返回 asynq scheduler 支持的 @every 间隔。
func FormatUpstreamSyncIntervalForScheduler(duration time.Duration) string {
	if duration < time.Duration(upstreamSyncIntervalMinMin)*time.Minute {
		duration = time.Duration(upstreamSyncIntervalMinDefault) * time.Minute
	}
	return fmt.Sprintf("%dm", int(duration/time.Minute))
}

func parseDurationToMinutes(value string) int {
	if value == "" {
		return 0
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0
	}
	minutes := int(duration / time.Minute)
	if minutes <= 0 {
		return 0
	}
	return minutes
}

// ValidProfitGuard 校验以分、基点为单位的整数。费率与最低利润率之和必须小于 100%。
func (c UpstreamSyncConfig) ValidProfitGuard() bool {
	return c.MinProfitCents >= 0 && c.MinProfitCents <= 100000000 &&
		c.EstimatedFixedFeeCents >= 0 && c.EstimatedFixedFeeCents <= 100000000 &&
		c.MinMarginBPS >= 0 && c.MinMarginBPS < 10000 && c.EstimatedFeeBPS >= 0 && c.EstimatedFeeBPS < 10000-c.MinMarginBPS
}
func ValidateUpstreamSyncConfigJSON(raw jsonmap.JSON) error {
	if !DecodeUpstreamSyncConfig(raw, DefaultUpstreamSyncConfig()).ValidProfitGuard() {
		return fmt.Errorf("invalid upstream profit guard")
	}
	return nil
}
