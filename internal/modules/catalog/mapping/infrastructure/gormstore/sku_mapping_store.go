package gormstore

import (
	"errors"
	"time"

	"github.com/dujiao-next/internal/constants"
	mappingcontract "github.com/dujiao-next/internal/modules/catalog/mapping/contract"
	mappingdomain "github.com/dujiao-next/internal/modules/catalog/mapping/domain"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SKUMappingStore 是 Catalog 上游 SKU 映射端口的 GORM 实现。
type SKUMappingStore struct {
	db *gorm.DB
}

var _ mappingcontract.SKUMappingRepository = (*SKUMappingStore)(nil)

func NewSKUMappingStore(db *gorm.DB) *SKUMappingStore {
	return &SKUMappingStore{db: db}
}

// WithTx 绑定事务
func (r *SKUMappingStore) WithTx(tx *gorm.DB) *SKUMappingStore {
	if tx == nil {
		return r
	}
	return NewSKUMappingStore(tx)
}

// BindTx 将事务内 store 暴露为导入用例所需的窄写入端口。
func (r *SKUMappingStore) BindTx(tx *gorm.DB) mappingcontract.SKUMappingRepository {
	return r.WithTx(tx)
}

func (r *SKUMappingStore) GetByLocalSKUID(skuID uint) (*mappingdomain.SKUMapping, error) {
	var m mappingdomain.SKUMapping
	if err := r.db.Where("deleted_at IS NULL AND local_sku_id = ?", skuID).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	rows := []mappingdomain.SKUMapping{m}
	if err := r.Decorate(rows); err != nil {
		return nil, err
	}
	return &rows[0], nil
}

func (r *SKUMappingStore) ListByProductMapping(productMappingID uint) ([]mappingdomain.SKUMapping, error) {
	var mappings []mappingdomain.SKUMapping
	if err := r.db.Where("deleted_at IS NULL AND product_mapping_id = ?", productMappingID).Find(&mappings).Error; err != nil {
		return nil, err
	}
	return mappings, r.Decorate(mappings)
}

func (r *SKUMappingStore) ListByProductMappingIDs(productMappingIDs []uint) ([]mappingdomain.SKUMapping, error) {
	if len(productMappingIDs) == 0 {
		return nil, nil
	}
	var mappings []mappingdomain.SKUMapping
	if err := r.db.Where("deleted_at IS NULL AND product_mapping_id IN ?", productMappingIDs).Find(&mappings).Error; err != nil {
		return nil, err
	}
	return mappings, r.Decorate(mappings)
}

func (r *SKUMappingStore) Create(mapping *mappingdomain.SKUMapping) error {
	return r.db.Create(mapping).Error
}

func (r *SKUMappingStore) Update(mapping *mappingdomain.SKUMapping) error {
	return r.db.Save(mapping).Error
}

func (r *SKUMappingStore) DeleteByProductMapping(productMappingID uint) error {
	return r.db.Model(&mappingdomain.SKUMapping{}).
		Where("deleted_at IS NULL AND product_mapping_id = ?", productMappingID).
		Update("deleted_at", time.Now()).Error
}

// All SKUs of one upstream connection share the same serialization point.
// Only the order transaction writes reservations; no remote I/O under locks.
type pool struct {
	ID              uint
	BudgetEnabled   bool
	BudgetBalance   decimal.Decimal
	BudgetFloor     decimal.Decimal
	BudgetCurrency  string
	BudgetValid     bool
	BudgetCheckedAt *time.Time
}

func lockPool(db *gorm.DB, id uint) (pool, error) {
	var p pool
	err := db.Table("site_connections").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND deleted_at IS NULL", id).Take(&p).Error
	return p, err
}

func sampleFields(s mappingcontract.BalanceSample) map[string]any {
	return map[string]any{"budget_balance": s.Amount, "budget_currency": s.Currency, "budget_checked_at": s.Started, "budget_valid": s.Valid}
}

func (r *SKUMappingStore) ObserveBalance(id uint, s mappingcontract.BalanceSample) error {
	return r.db.Table("site_connections").Where("id = ? AND deleted_at IS NULL AND budget_enabled = ? AND (budget_checked_at IS NULL OR budget_checked_at < ?)", id, true, s.Started).Updates(sampleFields(s)).Error
}

func equalLimit(a, b *int) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (r *SKUMappingStore) SaveStock(mid, cid uint, in mappingcontract.StockSettings, s mappingcontract.BalanceSample) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		p, err := lockPool(tx, cid)
		if err != nil {
			return err
		}
		var m mappingdomain.SKUMapping
		if err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("product_mapping_id = ? AND local_sku_id = ? AND deleted_at IS NULL", mid, in.SKU).Take(&m).Error; err != nil {
			return err
		}
		if !equalLimit(in.Expected, m.LocalRemaining) {
			return mappingcontract.ErrStockConflict
		}
		if in.Remaining != nil && !equalLimit(in.Remaining, m.LocalRemaining) && (*in.Remaining < 0 || m.UpstreamStock != -1 && *in.Remaining > m.UpstreamStock) {
			return mappingcontract.ErrStockConflict
		}
		if in.Budget != nil {
			if p.BudgetEnabled != in.Budget.ExpectedEnabled || !p.BudgetFloor.Equal(in.Budget.ExpectedFloor) {
				return mappingcontract.ErrStockConflict
			}
			if in.Budget.Enabled && !s.Valid {
				return mappingcontract.ErrStockConflict
			}
			if p.BudgetCheckedAt != nil && !p.BudgetCheckedAt.Before(s.Started) {
				return mappingcontract.ErrStockConflict
			}
			fields := sampleFields(s)
			fields["budget_enabled"] = in.Budget.Enabled
			fields["budget_floor"] = in.Budget.Floor
			if err = tx.Table("site_connections").Where("id = ?", cid).Updates(fields).Error; err != nil {
				return err
			}
		}
		return tx.Table("sku_mappings").Where("id = ?", m.ID).Updates(map[string]any{"local_remaining": in.Remaining, "low_stock": in.LowStock}).Error
	})
}

type commitment struct {
	SKU       uint
	Qty       int
	Cost      decimal.Decimal
	Status    string
	UpdatedAt time.Time
}

// The child order itself is the durable hold. Cancellation/timeout rolls it
// off immediately. Keep paid, unfulfilled purchases covered across retries.
// Completed purchases only roll off after a newer upstream observation.
func commitments(db *gorm.DB, cid, exclude uint, cutoff time.Time) ([]commitment, error) {
	var rows []commitment
	err := db.Table("order_items AS i").
		Select("i.sku_id AS sku, i.quantity AS qty, CASE WHEN i.supply_connection_id=0 THEN sm.upstream_price ELSE i.supply_unit_cost END AS cost, o.status, o.updated_at").
		Joins("JOIN orders AS o ON o.id = i.order_id").
		Joins("LEFT JOIN sku_mappings sm ON i.supply_connection_id=0 AND sm.local_sku_id=i.sku_id AND sm.deleted_at IS NULL").
		Joins("LEFT JOIN product_mappings pm ON pm.id=sm.product_mapping_id AND pm.deleted_at IS NULL").
		Where("(i.supply_connection_id = ? OR (i.supply_connection_id=0 AND pm.connection_id=? AND i.fulfillment_type=?)) AND i.id <> ? AND i.deleted_at IS NULL AND o.deleted_at IS NULL", cid, cid, constants.FulfillmentTypeUpstream, exclude).
		Where("o.status <> ? AND (o.status IN ? OR o.updated_at >= ?)", constants.OrderStatusCanceled, []string{constants.OrderStatusPendingPayment, constants.OrderStatusPaid, constants.OrderStatusFulfilling, constants.OrderStatusPartiallyDelivered}, cutoff).
		Scan(&rows).Error
	return rows, err
}

func outstanding(c commitment, t *time.Time) bool {
	switch c.Status {
	case constants.OrderStatusPendingPayment, constants.OrderStatusPaid, constants.OrderStatusFulfilling, constants.OrderStatusPartiallyDelivered:
		return true
	}
	return t == nil || !c.UpdatedAt.Before(*t)
}

func calculate(m *mappingdomain.SKUMapping, p pool, rows []commitment) {
	v := &mappingdomain.StockView{
		BalanceEnabled: p.BudgetEnabled,
		Balance:        p.BudgetBalance,
		Floor:          p.BudgetFloor,
		Currency:       p.BudgetCurrency,
		CheckedAt:      p.BudgetCheckedAt,
		BalanceValid:   p.BudgetValid,
	}
	held := 0
	for _, c := range rows {
		if c.SKU == m.LocalSKUID {
			if c.Status == constants.OrderStatusPendingPayment {
				v.Locked += c.Qty
			}
			if outstanding(c, m.StockSyncedAt) {
				held += c.Qty
			}
		}
		if p.BudgetEnabled && outstanding(c, p.BudgetCheckedAt) {
			if !c.Cost.IsPositive() {
				v.BalanceValid = false
			}
			v.Reserved = v.Reserved.Add(c.Cost.Mul(decimal.NewFromInt(int64(c.Qty))))
		}
	}
	v.Calculate(*m, held, time.Now())
	m.StockView = v
}

func cutoff(p pool, ms []*mappingdomain.SKUMapping) time.Time {
	t := time.Now().UTC()
	if p.BudgetEnabled && p.BudgetCheckedAt != nil {
		t = *p.BudgetCheckedAt
	}
	for _, m := range ms {
		if m.UpstreamStock >= 0 {
			if m.StockSyncedAt == nil {
				return time.Time{}
			}
			if m.StockSyncedAt.Before(t) {
				t = m.StockSyncedAt.UTC()
			}
		}
	}
	return t
}

func (r *SKUMappingStore) Decorate(ms []mappingdomain.SKUMapping) error {
	if len(ms) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(ms))
	for i := range ms {
		ids = append(ids, ms[i].ProductMappingID)
	}
	var links []struct {
		MappingID uint
		Pool      pool `gorm:"embedded"`
	}
	if err := r.db.Table("product_mappings AS m").Select("m.id AS mapping_id,c.id,c.budget_enabled,c.budget_balance,c.budget_floor,c.budget_currency,c.budget_checked_at,c.budget_valid").
		Joins("JOIN site_connections AS c ON c.id=m.connection_id AND c.deleted_at IS NULL").Where("m.id IN ? AND m.deleted_at IS NULL", ids).Scan(&links).Error; err != nil {
		return err
	}
	pools := map[uint]pool{}
	for _, l := range links {
		pools[l.MappingID] = l.Pool
	}
	groups := map[uint][]*mappingdomain.SKUMapping{}
	for i := range ms {
		m := &ms[i]
		p := pools[m.ProductMappingID]
		if p.BudgetEnabled || m.LocalRemaining != nil || m.LowStock != nil {
			groups[p.ID] = append(groups[p.ID], m)
		}
	}
	for id, group := range groups {
		p := pools[group[0].ProductMappingID]
		rows, err := commitments(r.db, id, 0, cutoff(p, group))
		if err != nil {
			return err
		}
		for _, m := range group {
			calculate(m, p, rows)
		}
	}
	return nil
}

// Reserve is called after inserting the child item, in the same transaction.
// Exclude only this item so siblings in a multi-SKU cart also spend the pool.
func (r *SKUMappingStore) Reserve(itemID, sku uint, qty int) error {
	if itemID == 0 || qty <= 0 {
		return mappingcontract.ErrUpstreamStockInsufficient
	}
	var link struct {
		ConnectionID uint
		MappingID    uint
	}
	err := r.db.Table("product_mappings AS m").Select("m.connection_id,m.id AS mapping_id").Joins("JOIN sku_mappings AS s ON s.product_mapping_id=m.id").
		Where("s.local_sku_id=? AND s.deleted_at IS NULL AND m.deleted_at IS NULL AND m.is_active=?", sku, true).Take(&link).Error
	if err != nil {
		return err
	}
	p, err := lockPool(r.db, link.ConnectionID)
	if err != nil {
		return err
	}
	var m mappingdomain.SKUMapping
	if err = r.db.Clauses(clause.Locking{Strength: "UPDATE"}).Where("product_mapping_id=? AND local_sku_id=? AND deleted_at IS NULL", link.MappingID, sku).Take(&m).Error; err != nil {
		return err
	}
	if p.BudgetEnabled || m.LocalRemaining != nil || m.LowStock != nil {
		rows, err := commitments(r.db, p.ID, itemID, cutoff(p, []*mappingdomain.SKUMapping{&m}))
		if err != nil {
			return err
		}
		calculate(&m, p, rows)
		if n := m.AvailableStock(); n >= 0 && n < qty {
			return mappingcontract.ErrUpstreamStockInsufficient
		}
	}
	result := r.db.Table("order_items").Where("id=? AND sku_id=?", itemID, sku).Updates(map[string]any{"supply_connection_id": p.ID, "supply_unit_cost": m.UpstreamPrice})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("missing upstream order item")
	}
	return nil
}

// Executed on the guarded pending -> paid transition. Payment is authoritative,
// even when an operator lowered the cap after a customer placed an order.
func (r *SKUMappingStore) Consume(sku uint, qty int) error {
	return r.db.Table("sku_mappings").Where("local_sku_id=? AND deleted_at IS NULL AND local_remaining IS NOT NULL", sku).
		Update("local_remaining", gorm.Expr("CASE WHEN local_remaining >= ? THEN local_remaining - ? ELSE 0 END", qty, qty)).Error
}
