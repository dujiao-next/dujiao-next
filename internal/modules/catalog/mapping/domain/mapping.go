package domain

import (
	"time"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

// 上游商品状态枚举（Mapping.UpstreamStatus）
const (
	UpstreamStatusActive   = "active"   // 正常在售
	UpstreamStatusInactive = "inactive" // 上游已下架，但商品仍存在
	UpstreamStatusDeleted  = "deleted"  // 上游已删除（软删），不再存在
)

// Mapping 表示一个本地商品与上游商品之间的映射。
type Mapping struct {
	ID                      uint       `gorm:"primarykey" json:"id"`
	ConnectionID            uint       `gorm:"index;not null" json:"connection_id"`
	LocalProductID          uint       `gorm:"uniqueIndex;not null" json:"local_product_id"`
	UpstreamProductID       uint       `gorm:"not null" json:"upstream_product_id"`
	UpstreamCategoryID      uint       `gorm:"not null;default:0" json:"upstream_category_id"`                              // 上游分类 ID，用于按分类加价；0 表示未知或上游未分类
	UpstreamFulfillmentType string     `gorm:"type:varchar(20);not null;default:'manual'" json:"upstream_fulfillment_type"` // 上游原始交付类型（auto/manual）
	UpstreamStatus          string     `gorm:"type:varchar(16);not null;default:'active';index" json:"upstream_status"`     // 上游商品状态：active/inactive/deleted
	IsActive                bool       `gorm:"not null;default:true" json:"is_active"`
	LastSyncedAt            *time.Time `json:"last_synced_at,omitempty"`
	CreatedAt               time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt               time.Time  `gorm:"index" json:"updated_at"`
	DeletedAt               *time.Time `gorm:"index" json:"-"`

	Connection *siteconnectiondomain.Connection `gorm:"foreignKey:ConnectionID" json:"connection,omitempty"`
	Product    *productdomain.Product           `gorm:"foreignKey:LocalProductID" json:"product,omitempty"`
}

// TableName 指定表名
func (Mapping) TableName() string {
	return "product_mappings"
}

// SKUMapping SKU 映射表
type SKUMapping struct {
	// These columns belong to the merchant. A sync of an old snapshot must never overwrite them.
	LocalRemaining   *int         `gorm:"->" json:"local_remaining"`
	LowStock         *int         `gorm:"->" json:"low_stock"`
	StockView        *StockView   `gorm:"-" json:"stock_view,omitempty"`
	ID               uint         `gorm:"primarykey" json:"id"`
	ProductMappingID uint         `gorm:"index;not null" json:"product_mapping_id"`
	LocalSKUID       uint         `gorm:"column:local_sku_id;index;not null" json:"local_sku_id"`
	UpstreamSKUID    uint         `gorm:"column:upstream_sku_id;not null" json:"upstream_sku_id"`
	UpstreamPrice    money.Amount `gorm:"type:decimal(20,2);not null;default:0" json:"upstream_price"`
	UpstreamStock    int          `gorm:"not null;default:0" json:"upstream_stock"`
	UpstreamIsActive bool         `gorm:"not null;default:true" json:"upstream_is_active"`
	StockSyncedAt    *time.Time   `json:"stock_synced_at,omitempty"`
	CreatedAt        time.Time    `gorm:"index" json:"created_at"`
	UpdatedAt        time.Time    `gorm:"index" json:"updated_at"`
	DeletedAt        *time.Time   `gorm:"index" json:"-"`
}

// TableName 指定表名
func (SKUMapping) TableName() string {
	return "sku_mappings"
}

const BudgetMaxAge = 15 * time.Minute

type StockView struct {
	Available      int             `json:"available"`
	Locked         int             `json:"locked"`
	BalanceEnabled bool            `json:"balance_enabled"`
	BalanceValid   bool            `json:"balance_valid"`
	Balance        decimal.Decimal `json:"balance"`
	Reserved       decimal.Decimal `json:"reserved"`
	Floor          decimal.Decimal `json:"floor"`
	Currency       string          `json:"currency"`
	CheckedAt      *time.Time      `json:"checked_at"`
	BalanceLow     bool            `json:"balance_low"`
	StockLow       bool            `json:"stock_low"`
}

func (m SKUMapping) AvailableStock() int {
	if m.StockView != nil {
		return m.StockView.Available
	}
	return m.UpstreamStock
}

// Pending orders lock local inventory. Paid orders have already consumed it,
// but may still be waiting for upstream procurement and a new balance observation.
func (v *StockView) Calculate(m SKUMapping, upstreamHeld int, now time.Time) {
	n := m.UpstreamStock
	if !m.UpstreamIsActive || n < -1 {
		n = 0
	}
	if n >= 0 {
		n = max(0, n-upstreamHeld)
	}
	clamp := func(limit int) {
		if n < 0 || n > limit {
			n = max(0, limit)
		}
	}
	if m.LocalRemaining != nil {
		clamp(*m.LocalRemaining - v.Locked)
	}
	if v.BalanceEnabled {
		v.BalanceValid = v.BalanceValid && v.CheckedAt != nil && !now.Before(*v.CheckedAt) && now.Sub(*v.CheckedAt) <= BudgetMaxAge
		free := v.Balance.Sub(v.Reserved)
		cost := m.UpstreamPrice.Decimal
		v.BalanceLow = !v.BalanceValid || !cost.IsPositive() || free.LessThan(cost) || free.LessThanOrEqual(v.Floor)
		if !v.BalanceValid || !cost.IsPositive() || !free.IsPositive() {
			clamp(0)
		} else {
			units, _ := free.QuoRem(cost, 0)
			clamp(int(decimal.Min(units, decimal.NewFromInt(2147483647)).IntPart()))
		}
	}
	v.Available = n
	v.StockLow = m.LowStock != nil && n >= 0 && n <= *m.LowStock
}
