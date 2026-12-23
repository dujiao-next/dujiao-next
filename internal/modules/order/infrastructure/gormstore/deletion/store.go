// Package deletion 清理订单及其跨模块依赖。所有操作必须使用调用方已开启的订单事务。
package deletion

import (
	"cmp"
	"slices"
	"time"

	"github.com/dujiao-next/internal/constants"
	couponcontract "github.com/dujiao-next/internal/modules/coupon/contract"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type store struct {
	db      *gorm.DB
	coupons couponcontract.Repository
}

func New(tx *gorm.DB, coupons couponcontract.Repository) ordercontract.DeletionStore {
	return &store{db: tx, coupons: coupons}
}

// LockOrders 按主单 ID 固定锁顺序，与支付、退款事务串行。包含历史软删子单，以免遗留关联。
// 只读取库存释放需要的字段，不载入交付内容、卡密和游客凭据。
func (s *store) LockOrders(ids []uint) ([]orderdomain.Order, error) {
	if len(ids) == 0 || len(ids) > ordercontract.MaxDeleteOrders {
		return nil, ordercontract.ErrDeleteInvalid
	}
	var orders []orderdomain.Order
	loadItems := func(q *gorm.DB) *gorm.DB {
		return q.Select("order_id, product_id, sku_id, quantity, fulfillment_type").
			Where("deleted_at IS NULL AND fulfillment_type = ?", constants.FulfillmentTypeManual)
	}
	err := s.db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id, order_no, parent_id, user_id, status, updated_at, paid_at, total_amount, refunded_amount, currency, wallet_paid_amount").
		Where("id IN ? AND parent_id IS NULL AND deleted_at IS NULL", ids).
		Order("id").
		Preload("Items", loadItems).
		Preload("Children", func(q *gorm.DB) *gorm.DB {
			return q.Select("id, parent_id, status, deleted_at").Clauses(clause.Locking{Strength: "UPDATE"}).Order("id")
		}).
		Preload("Children.Items", loadItems).
		Find(&orders).Error
	return orders, err
}

func (s *store) Purge(orders []orderdomain.Order) ([]resellercontract.LedgerScope, error) {
	if len(orders) == 0 || len(orders) > ordercontract.MaxDeleteOrders {
		return nil, ordercontract.ErrDeleteInvalid
	}
	roots := make([]uint, 0, len(orders))
	ids := make([]uint, 0, len(orders))
	for _, order := range orders {
		if order.ID == 0 || order.ParentID != nil {
			return nil, ordercontract.ErrDeleteInvalid
		}
		roots = append(roots, order.ID)
		ids = append(ids, order.ID)
		for _, child := range order.Children {
			ids = append(ids, child.ID)
		}
	}

	accounts := make(map[resellercontract.LedgerScope]struct{})
	// 拆单后 ID 数可能大于批次上限，分块限制每条 SQL 的绑定参数数量。
	for batch := range slices.Chunk(ids, 400) {
		if err := s.lockEarnings(batch, accounts); err != nil {
			return nil, err
		}
		if err := s.restoreCouponCounts(batch); err != nil {
			return nil, err
		}
		if err := s.removeDependencies(batch); err != nil {
			return nil, err
		}
	}

	// SQLite / PostgreSQL 均先清子单再清主单，受影响行数必须等于锁定的数量。
	children := s.db.Exec("DELETE FROM orders WHERE parent_id IN ?", roots)
	if children.Error != nil {
		return nil, children.Error
	}
	if children.RowsAffected != int64(len(ids)-len(roots)) {
		return nil, ordercontract.ErrDeleteChanged
	}
	result := s.db.Exec("DELETE FROM orders WHERE id IN ? AND parent_id IS NULL", roots)
	if result.Error != nil {
		return nil, result.Error
	}
	if result.RowsAffected != int64(len(roots)) {
		return nil, ordercontract.ErrDeleteChanged
	}
	scopes := make([]resellercontract.LedgerScope, 0, len(accounts))
	for scope := range accounts {
		scopes = append(scopes, scope)
	}
	slices.SortFunc(scopes, func(a, b resellercontract.LedgerScope) int {
		if a.ResellerID != b.ResellerID {
			return cmp.Compare(a.ResellerID, b.ResellerID)
		}
		return cmp.Compare(a.Currency, b.Currency)
	})
	return scopes, nil
}

// 锁定佣金与分销流水再判断是否有在途提现，避免拆分提现时删掉仍在审核的金额。
// 提现申请可能同时覆盖其他订单，不删除申请本身。
func (s *store) lockEarnings(ids []uint, accounts map[resellercontract.LedgerScope]struct{}) error {
	type earning struct {
		ResellerID        uint
		Currency          string
		Status            string
		WithdrawRequestID *uint
	}
	var commissions, entries []earning
	if err := s.db.Table("affiliate_commissions").Select("status, withdraw_request_id").
		Where("order_id IN ? AND deleted_at IS NULL", ids).Order("id").
		Clauses(clause.Locking{Strength: "UPDATE"}).Find(&commissions).Error; err != nil {
		return err
	}
	for _, row := range commissions {
		if row.WithdrawRequestID != nil && row.Status != constants.AffiliateCommissionStatusWithdrawn {
			return ordercontract.ErrDeleteWithdrawal
		}
	}
	if err := s.db.Table("reseller_ledger_entries").Select("reseller_id, currency, status, withdraw_request_id").
		Where("order_id IN ? AND deleted_at IS NULL", ids).Order("id").
		Clauses(clause.Locking{Strength: "UPDATE"}).Find(&entries).Error; err != nil {
		return err
	}
	for _, row := range entries {
		if row.Status == "locked" {
			return ordercontract.ErrDeleteWithdrawal
		}
		accounts[resellercontract.LedgerScope{ResellerID: row.ResellerID, Currency: row.Currency}] = struct{}{}
	}
	return nil
}

// 取消时已回退的使用记录有 deleted_at，只清行，不再重复扣减。
func (s *store) restoreCouponCounts(ids []uint) error {
	var rows []struct {
		CouponID uint
		Uses     int
	}
	if err := s.db.Table("coupon_usages").Select("coupon_id, COUNT(*) AS uses").
		Where("order_id IN ? AND deleted_at IS NULL", ids).Group("coupon_id").Order("coupon_id").Find(&rows).Error; err != nil {
		return err
	}
	for _, row := range rows {
		if err := s.coupons.DecrementUsedCount(row.CouponID, row.Uses); err != nil {
			return err
		}
	}
	return nil
}

func (s *store) removeDependencies(ids []uint) error {
	// 卡密属于库存。仅释放尚未使用的预占，已交付卡密保持已使用，防止重复出售。
	if err := s.db.Exec(`UPDATE card_secrets SET order_id = NULL, reserved_at = NULL,
		status = CASE WHEN status = 'reserved' AND used_at IS NULL THEN 'available' ELSE status END,
		updated_at = ? WHERE order_id IN ?`, time.Now(), ids).Error; err != nil {
		return err
	}
	// 对账和通知可能在异步写入，先锁定采购记录，再按采购表主键清除依赖。
	var procurementIDs []uint
	if err := s.db.Table("procurement_orders").Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("local_order_id IN ?", ids).Order("id").Pluck("id", &procurementIDs).Error; err != nil {
		return err
	}
	for batch := range slices.Chunk(procurementIDs, 400) {
		if err := s.db.Exec("DELETE FROM notification_logs WHERE biz_type = ? AND biz_id IN ?", constants.NotificationBizTypeProcurement, batch).Error; err != nil {
			return err
		}
		if err := s.db.Exec("DELETE FROM reconciliation_items WHERE procurement_order_id IN ?", batch).Error; err != nil {
			return err
		}
	}
	if err := s.db.Exec("DELETE FROM notification_logs WHERE biz_type = ? AND biz_id IN ?", constants.NotificationBizTypeOrder, ids).Error; err != nil {
		return err
	}
	// 仅删除本地订单所属的业务记录，包含已软删除行。钱包充值使用独立的 recharge_order_id。
	for _, statement := range []string{
		"DELETE FROM procurement_orders WHERE local_order_id IN ?",
		"DELETE FROM downstream_order_refs WHERE order_id IN ?",
		"UPDATE reseller_balance_accounts SET last_ledger_entry_id = 0 WHERE last_ledger_entry_id IN (SELECT id FROM reseller_ledger_entries WHERE order_id IN ?)",
		"DELETE FROM reseller_ledger_entries WHERE order_id IN ?",
		"DELETE FROM reseller_order_snapshots WHERE order_id IN ?",
		"DELETE FROM affiliate_commissions WHERE order_id IN ?",
		"DELETE FROM order_refund_records WHERE order_id IN ?",
		"DELETE FROM wallet_transactions WHERE order_id IN ?",
		"DELETE FROM payments WHERE order_id IN ?",
		"DELETE FROM fulfillments WHERE order_id IN ?",
		"DELETE FROM coupon_usages WHERE order_id IN ?",
		"DELETE FROM order_items WHERE order_id IN ?",
	} {
		if err := s.db.Exec(statement, ids).Error; err != nil {
			return err
		}
	}
	return nil
}
