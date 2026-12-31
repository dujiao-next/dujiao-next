package orderhttp_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/app/httpserver"
	"github.com/dujiao-next/internal/bootstrap/database/migrations"
	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/logger"
	affiliatedomain "github.com/dujiao-next/internal/modules/affiliate/domain"
	carddomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	coupondomain "github.com/dujiao-next/internal/modules/coupon/domain"
	callbackdomain "github.com/dujiao-next/internal/modules/downstreamcallback/domain"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	admindomain "github.com/dujiao-next/internal/modules/identity/admin/domain"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	notificationdomain "github.com/dujiao-next/internal/modules/notification/domain"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentapp "github.com/dujiao-next/internal/modules/payment/application"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	procurementdomain "github.com/dujiao-next/internal/modules/procurement/domain"
	reconciliationdomain "github.com/dujiao-next/internal/modules/reconciliation/domain"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	resellerdomain "github.com/dujiao-next/internal/modules/reseller/domain"
	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/platform/database/gormdb"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func setupOrderDeletion(t *testing.T, driver string) (*gorm.DB, *container.Container, http.Handler) {
	t.Helper()
	dsn := ":memory:"
	pool := gormdb.DBPoolConfig{MaxOpenConns: 1, MaxIdleConns: 1}
	var schema string
	if driver == "postgres" {
		dsn = strings.TrimSpace(os.Getenv("TEST_POSTGRES_DSN"))
		if dsn == "" {
			t.Skip("TEST_POSTGRES_DSN is not set")
		}
		// 通过 DSN 限定每个连接的 schema，以便真实并发测试不碰 public 下的表。
		schema = fmt.Sprintf("order_delete_%d", time.Now().UnixNano())
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			u, err := url.Parse(dsn)
			require.NoError(t, err)
			q := u.Query()
			q.Set("search_path", schema)
			u.RawQuery = q.Encode()
			dsn = u.String()
		} else {
			dsn += " search_path=" + schema
		}
		pool.MaxOpenConns, pool.MaxIdleConns = 3, 3
	}
	originalDB, originalLog := gormdb.DB, logger.L
	t.Cleanup(func() { gormdb.DB, logger.L = originalDB, originalLog })
	logger.L = zap.NewNop()
	require.NoError(t, gormdb.InitDB(driver, dsn, pool, "release"))
	db := gormdb.DB
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	if driver == "postgres" {
		require.NoError(t, db.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() { require.NoError(t, db.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
		var current string
		require.NoError(t, db.Raw("SELECT current_schema()").Scan(&current).Error)
		require.Equal(t, schema, current)
	}
	require.NoError(t, migrations.AutoMigrate())
	if driver == "sqlite" {
		require.NoError(t, db.Exec("PRAGMA foreign_keys = ON").Error)
	}
	cfg := &config.Config{}
	cfg.App.SecretKey = "order-delete-integration-test-secret"
	cfg.JWT.SecretKey = "order-deletion-test-only-session-secret"
	cfg.JWT.ExpireHours = 1
	cfg.Web.AdminPath = "/admin"
	c, err := container.NewContainer(cfg)
	require.NoError(t, err)
	return db, c, httpserver.SetupRouter(cfg, c)
}

func deletionTarget(order *orderdomain.Order) ordercontract.DeleteTarget {
	return ordercontract.DeleteTarget{ID: order.ID, OrderNo: order.OrderNo, Status: order.Status, UpdatedAt: order.UpdatedAt}
}

func TestPermanentOrderDeletionConcurrent(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			db, c, _ := setupOrderDeletion(t, driver)
			user := &userdomain.User{Email: "concurrent@example.test"}
			require.NoError(t, db.Create(user).Error)
			held := money.FromDecimal(decimal.NewFromInt(15))
			order := &orderdomain.Order{
				UserID: user.ID, OrderNo: "CONCURRENT", Status: "pending_payment",
				Currency: "CNY", TotalAmount: held, WalletPaidAmount: held,
			}
			require.NoError(t, db.Create(order).Error)
			require.NoError(t, db.Create(&walletdomain.Account{UserID: user.ID, Balance: held}).Error)
			targets := []ordercontract.DeleteTarget{deletionTarget(order)}
			raw, err := db.DB()
			require.NoError(t, err)
			var blocker *gorm.DB
			if driver == "postgres" {
				blocker = db.Begin()
				require.NoError(t, blocker.Error)
				defer blocker.Rollback()
				require.NoError(t, blocker.Exec("SELECT id FROM orders WHERE id = ? FOR UPDATE", order.ID).Error)
			}
			result := make(chan error, 2)
			for range 2 {
				go func() { result <- c.OrderService.DeleteOrdersPermanently(targets) }()
			}
			if blocker != nil {
				// 两个删除事务都在等待同一个订单锁后再放行。
				require.Eventually(t, func() bool { return raw.Stats().InUse == 3 }, 5*time.Second, 5*time.Millisecond)
				require.NoError(t, blocker.Commit().Error)
			}
			first, second := <-result, <-result
			if first != nil {
				first, second = second, first
			}
			require.NoError(t, first)
			require.ErrorIs(t, second, ordercontract.ErrDeleteChanged)
			var account walletdomain.Account
			require.NoError(t, db.First(&account, "user_id = ?", user.ID).Error)
			require.True(t, account.Balance.Decimal.Equal(decimal.NewFromInt(30)))
			var remaining int64
			require.NoError(t, db.Table("orders").Count(&remaining).Error)
			require.Zero(t, remaining)
		})
	}
}

func TestPermanentOrderDeletion(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			db, c, router := setupOrderDeletion(t, driver)
			testOrderDeletion(t, db, c, router)
		})
	}
}

// 已完成、已退款的订单都可以删除，但不能借此抹掉分销商欠款或重置优惠券次数。
func TestPermanentOrderDeletionKeepsDebtAndCouponUsage(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			db, c, _ := setupOrderDeletion(t, driver)
			amount := func(n int64) money.Amount { return money.FromDecimal(decimal.NewFromInt(n)) }
			now := time.Now().UTC().Truncate(time.Second)
			user := &userdomain.User{Email: "deletion-accounting@example.test"}
			require.NoError(t, db.Create(user).Error)
			reseller := &resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive}
			require.NoError(t, db.Create(reseller).Error)
			coupon := &coupondomain.Coupon{Code: "LIMITED", Type: "fixed", Value: amount(1), UsageLimit: 5, PerUserLimit: 5}
			require.NoError(t, db.Create(coupon).Error)
			newOrder := func(no, status string, ledger ...*resellerdomain.LedgerEntry) *orderdomain.Order {
				o := &orderdomain.Order{OrderNo: no, UserID: user.ID, Status: status, Currency: "CNY", TotalAmount: amount(200), UpdatedAt: now}
				if status != "pending_payment" && status != "canceled" {
					o.PaidAt = &now
				}
				require.NoError(t, db.Create(o).Error)
				usage := &coupondomain.CouponUsage{OrderID: o.ID, UserID: user.ID, CouponID: coupon.ID}
				if status == "canceled" {
					usage.DeletedAt = &now
				}
				require.NoError(t, db.Create(usage).Error)
				for i, entry := range ledger {
					entry.OrderID, entry.ResellerID, entry.Currency = &o.ID, reseller.ID, "CNY"
					entry.IdempotencyKey = fmt.Sprintf("%s-%d", no, i)
					require.NoError(t, db.Create(entry).Error)
				}
				return o
			}
			profit := func(status string, n int64) *resellerdomain.LedgerEntry {
				return &resellerdomain.LedgerEntry{Type: resellerdomain.LedgerTypeOrderProfit, Status: status, Amount: amount(n)}
			}
			deduct := func(status string, n int64) *resellerdomain.LedgerEntry {
				return &resellerdomain.LedgerEntry{Type: resellerdomain.LedgerTypeRefundDeduct, Status: status, Amount: amount(-n)}
			}
			deleted := []*orderdomain.Order{
				// 利润 100 已拆分提现 60，全额退款后仍欠 60。
				newOrder("DEBT", "refunded", profit("withdrawn", 60), profit("available", 40), deduct("available", 100)),
				newOrder("SETTLED", "refunded", profit("pending_confirm", 40), deduct("pending_confirm", 40)),
				newOrder("WITHDRAWN", "completed", profit("withdrawn", 30)),
				newOrder("PENDING", "pending_payment"),
				newOrder("CANCELED", "canceled"),
			}
			newOrder("KEEP", "completed", profit("available", 100))
			// 除已取消订单早已退回外，其余 5 笔各占用一次。
			require.NoError(t, db.Model(coupon).Update("used_count", 5).Error)
			targets := make([]ordercontract.DeleteTarget, len(deleted))
			for i, order := range deleted {
				targets[i] = deletionTarget(order)
			}
			require.NoError(t, c.OrderService.DeleteOrdersPermanently(targets))

			var remaining int64
			require.NoError(t, db.Table("orders").Count(&remaining).Error)
			require.EqualValues(t, 1, remaining)
			var adjustments []resellerdomain.LedgerEntry
			require.NoError(t, db.Find(&adjustments, "type = ?", resellerdomain.LedgerTypeManualAdjust).Error)
			require.Len(t, adjustments, 1)
			require.Nil(t, adjustments[0].OrderID)
			require.True(t, adjustments[0].Amount.Decimal.Equal(decimal.NewFromInt(-60)))
			var account resellerdomain.BalanceAccount
			require.NoError(t, db.First(&account, "reseller_id = ?", reseller.ID).Error)
			require.True(t, account.AvailableAmountCache.Decimal.Equal(decimal.NewFromInt(40)))
			withdraw := func(n int64) error {
				_, err := c.ResellerAccountingWithdraw.ApplyWithdraw(reseller.ID, resellercontract.WithdrawApplyInput{
					Amount: decimal.NewFromInt(n), Currency: "CNY", Channel: "test", Account: "test",
				})
				return err
			}
			require.ErrorIs(t, withdraw(41), resellercontract.ErrWithdrawInsufficient)
			require.NoError(t, withdraw(40))

			// 只有待付款订单退回一次。已付款订单的每人限用记录仍然有效。
			require.NoError(t, db.First(coupon, coupon.ID).Error)
			require.Equal(t, 4, coupon.UsedCount)
			var usages, purged int64
			require.NoError(t, db.Table("coupon_usages").Where("coupon_id = ? AND user_id = ? AND deleted_at IS NULL", coupon.ID, user.ID).Count(&usages).Error)
			require.EqualValues(t, 4, usages)
			require.NoError(t, db.Table("coupon_usages").Where("deleted_at IS NOT NULL").Count(&purged).Error)
			require.Zero(t, purged)
		})
	}
}

func testOrderDeletion(t *testing.T, db *gorm.DB, c *container.Container, router http.Handler) {
	save := func(rows ...any) {
		t.Helper()
		for _, row := range rows {
			require.NoError(t, db.Create(row).Error, "insert %T", row)
		}
	}
	amount := func(n int64) money.Amount { return money.FromDecimal(decimal.NewFromInt(n)) }
	now := time.Now().UTC().Truncate(time.Second)
	user := &userdomain.User{Email: "cleanup@example.test", TotalSpent: amount(115)}
	admin := &admindomain.Admin{Username: "order-cleanup"}
	save(admin, user)
	token, _, err := c.AuthService.GenerateJWT(admin)
	require.NoError(t, err)
	send := func(method, path string, body any, want int) json.RawMessage {
		t.Helper()
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(method, "/api/v1/admin/orders"+path, bytes.NewReader(data))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		var result struct {
			StatusCode int             `json:"status_code"`
			Data       json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &result), resp.Body.String())
		require.Equal(t, want, result.StatusCode, resp.Body.String())
		return result.Data
	}
	post := func(orders []ordercontract.DeleteTarget, confirmation string, want int) json.RawMessage {
		t.Helper()
		return send("POST", "/batch-delete", map[string]any{"orders": orders, "confirmation": confirmation}, want)
	}
	newOrder := func(no, status string, parent *uint) *orderdomain.Order {
		o := &orderdomain.Order{OrderNo: no, Status: status, ParentID: parent, Currency: "CNY", TotalAmount: amount(100), UpdatedAt: now}
		if status == "paid" || status == "completed" {
			o.PaidAt = &now
		}
		return o
	}
	paid := newOrder("DELETE-0001", "completed", nil)
	paid.UserID, paid.RefundedAmount, paid.WalletPaidAmount = user.ID, amount(20), amount(30)
	pending := newOrder("DELETE-0002", "pending_payment", nil)
	pending.UserID, pending.WalletPaidAmount = user.ID, amount(15)
	canceled := newOrder("DELETE-0003", "canceled", nil)
	canceled.GuestEmail = "cleanup-delete@example.test"
	keep := newOrder("KEEP-0001", "completed", nil)
	keep.UserID, keep.TotalAmount = user.ID, amount(35)
	save(paid, pending, canceled, keep)
	paidChild := newOrder("DELETE-0001-1", "completed", &paid.ID)
	pendingChild := newOrder("DELETE-0002-1", "pending_payment", &pending.ID)
	hidden := newOrder("DELETE-0003-1", "canceled", &canceled.ID)
	hidden.DeletedAt = &now
	save(paidChild, pendingChild, hidden)
	selection := []ordercontract.DeleteTarget{deletionTarget(paid), deletionTarget(pending), deletionTarget(canceled)}
	require.NoError(t, c.AuthzService.SetAdminRoles(admin.ID, []string{"finance", "support"}))
	post(selection, "DELETE 3", 403)
	require.NoError(t, c.AuthzService.SetAdminRoles(admin.ID, []string{"order_cleanup"}))
	post(nil, "DELETE 0", 400)
	post(selection, "DELETE 2", 400)
	post([]ordercontract.DeleteTarget{selection[0], selection[0]}, "DELETE 2", 400)
	post([]ordercontract.DeleteTarget{deletionTarget(paidChild)}, "DELETE 1", 400)
	post(make([]ordercontract.DeleteTarget, ordercontract.MaxDeleteOrders+1), "DELETE 501", 400)
	for _, bad := range []ordercontract.DeleteTarget{
		{ID: pending.ID, OrderNo: pending.OrderNo, Status: "paid", UpdatedAt: now},
		{ID: pending.ID, OrderNo: pending.OrderNo, Status: pending.Status, UpdatedAt: now.Add(time.Second)},
		{ID: pending.ID, OrderNo: "wrong", Status: pending.Status, UpdatedAt: now},
		{ID: 99999, OrderNo: "missing", Status: pending.Status, UpdatedAt: now},
	} {
		post([]ordercontract.DeleteTarget{selection[0], bad}, "DELETE 2", 400)
	}
	var filtered []ordercontract.DeleteTarget
	require.NoError(t, json.Unmarshal(send("GET", "?order_no=DELETE-0003&guest_email=cleanup-delete%40example.test", nil, 0), &filtered))
	require.Len(t, filtered, 1)
	require.Equal(t, canceled.ID, filtered[0].ID)
	require.True(t, now.Equal(filtered[0].UpdatedAt))
	selection[2] = filtered[0]

	// 真实库存、混合支付、历史软删行、退款和分销记录。保留另一笔同用户、同券订单。
	category := &categorydomain.Category{Slug: "cleanup", NameJSON: jsonmap.JSON{"en-US": "Cleanup"}}
	save(category)
	product := &productdomain.Product{CategoryID: category.ID, Slug: "test", TitleJSON: category.NameJSON}
	save(product)
	sku := &productdomain.ProductSKU{ProductID: product.ID, SKUCode: "test", ManualStockTotal: 5, ManualStockLocked: 3, ManualStockSold: 6}
	coupon := &coupondomain.Coupon{Code: "CLEAN", Type: "fixed", Value: amount(1), UsedCount: 2}
	reseller := &resellerdomain.Profile{UserID: user.ID}
	affiliate := &affiliatedomain.Profile{UserID: user.ID, AffiliateCode: "DEL"}
	connection := &siteconnectiondomain.Connection{Name: "test"}
	save(sku, coupon, reseller, affiliate, connection)
	po := &procurementdomain.Order{LocalOrderID: paidChild.ID, LocalOrderNo: paidChild.OrderNo, ConnectionID: connection.ID, Currency: "CNY"}
	require.NoError(t, c.ProcurementOrderRepo.Create(po))
	payment := &paymentdomain.Payment{OrderID: paid.ID, ProviderType: "epay", Amount: amount(100), Status: "success"}
	ref := &callbackdomain.OrderRef{OrderID: paid.ID}
	mismatch := &reconciliationdomain.Item{ProcurementOrderID: po.ID, LocalOrderNo: paidChild.OrderNo}
	commission := &affiliatedomain.Commission{OrderID: paid.ID, AffiliateProfileID: affiliate.ID, CommissionType: "order", Status: "available"}
	require.NoError(t, c.DownstreamOrderRefRepo.Create(ref))
	require.NoError(t, c.AffiliateRepo.CreateCommission(commission))
	require.NoError(t, c.ReconciliationItemRepo.BatchCreate([]reconciliationdomain.Item{*mismatch}))
	require.NoError(t, db.First(mismatch, "procurement_order_id = ?", po.ID).Error)
	saveNotification := func(bizType string, id uint, exists bool) {
		t.Helper()
		found, err := c.NotificationLogRepo.SourceExists(bizType, id)
		require.NoError(t, err)
		require.Equal(t, exists, found)
		log := &notificationdomain.NotificationLog{BizType: bizType, BizID: id}
		require.NoError(t, c.NotificationLogRepo.Create(log))
		require.Equal(t, exists, log.ID > 0)
	}
	saveNotification("order", paid.ID, true)
	saveNotification("procurement", po.ID, true)
	saveNotification("wallet_recharge", paid.ID, true)
	sold := &resellerdomain.LedgerEntry{OrderID: &paid.ID, ResellerID: reseller.ID, IdempotencyKey: "sold", Status: "locked", Amount: amount(8), Currency: "CNY"}
	save(sold)
	save(
		&orderdomain.OrderItem{OrderID: pendingChild.ID, ProductID: product.ID, SKUID: sku.ID, Quantity: 2, FulfillmentType: "manual", TitleJSON: category.NameJSON},
		&orderdomain.OrderItem{OrderID: hidden.ID, ProductID: product.ID, Quantity: 1, TitleJSON: category.NameJSON, DeletedAt: &now},
		&orderdomain.OrderRefundRecord{OrderID: paid.ID, Amount: amount(20), Type: "manual"},
		&fulfillmentdomain.Fulfillment{OrderID: paidChild.ID, Type: "auto", Status: "delivered", Payload: "test"},
		payment,
		&paymentdomain.Payment{OrderID: keep.ID, ProviderType: "epay", Amount: amount(35), Status: "success"},
		&paymentdomain.Payment{OrderID: pending.ID, Status: "pending"},
		&walletdomain.Account{UserID: user.ID, Balance: amount(10)},
		&walletdomain.Transaction{UserID: user.ID, OrderID: &paid.ID, Reference: "order-pay", Amount: amount(30)},
		&walletdomain.Transaction{UserID: user.ID, RechargeOrderID: &paid.ID, Reference: "wallet-recharge", Amount: amount(10)},
		&coupondomain.CouponUsage{OrderID: pending.ID, CouponID: coupon.ID},
		&coupondomain.CouponUsage{OrderID: canceled.ID, CouponID: coupon.ID, DeletedAt: &now},
		&coupondomain.CouponUsage{OrderID: keep.ID, CouponID: coupon.ID},
		&carddomain.Secret{ProductID: product.ID, OrderID: &pendingChild.ID, Secret: "held", Status: "reserved", ReservedAt: &now},
		&carddomain.Secret{ProductID: product.ID, OrderID: &paidChild.ID, Secret: "sold", Status: "used", UsedAt: &now},
		&resellerdomain.OrderSnapshot{OrderID: paid.ID, ResellerID: reseller.ID, Currency: "CNY"},
		&resellerdomain.LedgerEntry{OrderID: &keep.ID, ResellerID: reseller.ID, IdempotencyKey: "keep", Status: "available", Amount: amount(3), Currency: "CNY"},
		&resellerdomain.BalanceAccount{ResellerID: reseller.ID, Currency: "CNY", AvailableAmountCache: amount(11), LastLedgerEntryID: sold.ID},
	)
	selection[0].SuccessfulPaymentCount = 1
	count := func(table, condition string, want int64, args ...any) {
		t.Helper()
		var n int64
		require.NoError(t, db.Table(table).Where(condition, args...).Count(&n).Error)
		require.Equal(t, want, n, table+" "+condition)
	}
	checkRollback := func() {
		t.Helper()
		count("orders", "1=1", 7)
		count("wallet_accounts", "balance=10", 1)
		count("wallet_transactions", "1=1", 2)
		count("users", "total_spent=115", 1)
		count("product_skus", "manual_stock_total=5 AND manual_stock_locked=3", 1)
		count("coupons", "used_count=2", 1)
		count("card_secrets", "order_id IS NOT NULL", 2)
		count("payments", "1=1", 3)
		count("authz_audit_logs", "action='order_batch_delete'", 0)
	}
	overview, err := c.DashboardRepo.GetOverview(now.Add(-time.Hour), now.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, float64(135), overview.GMVPaid)
	post(selection, "DELETE 3", 400)
	checkRollback()
	require.NoError(t, db.Exec("UPDATE reseller_ledger_entries SET status='available' WHERE order_id=?", paid.ID).Error)
	// 用外键模拟未知依赖在最后一步阻止删除，验证之前的清理与余额回退全部回滚。
	require.NoError(t, db.Exec("CREATE TABLE delete_guard (order_id bigint REFERENCES orders(id))").Error)
	require.NoError(t, db.Exec("INSERT INTO delete_guard VALUES (?)", canceled.ID).Error)
	post(selection, "DELETE 3", 500)
	checkRollback()
	require.NoError(t, db.Exec("DROP TABLE delete_guard").Error)
	require.JSONEq(t, `{"deleted_count":3}`, string(post(selection, "DELETE 3", 0)))
	post(selection, "DELETE 3", 400)
	// 模拟回调在删除前已读取旧快照、删除后才写回，以及支付渠道在删除后再次回调。
	require.Error(t, c.PaymentStore.Update(payment))
	require.Error(t, c.DownstreamOrderRefRepo.Update(ref))
	require.Error(t, c.ReconciliationItemRepo.Update(mismatch))
	require.ErrorIs(t, c.AffiliateRepo.CreateCommission(commission), gorm.ErrRecordNotFound)
	require.ErrorIs(t, c.ProcurementOrderRepo.Create(po), gorm.ErrRecordNotFound)
	require.ErrorIs(t, c.DownstreamOrderRefRepo.Create(ref), gorm.ErrRecordNotFound)
	require.ErrorIs(t, c.ReconciliationItemRepo.BatchCreate([]reconciliationdomain.Item{*mismatch}), gorm.ErrRecordNotFound)
	saveNotification("order", paid.ID, false)
	saveNotification("procurement", po.ID, false)
	_, err = c.PaymentService.HandleCallback(paymentapp.PaymentCallbackInput{
		PaymentID: payment.ID, OrderNo: paid.OrderNo, Amount: payment.Amount, Status: "success",
	})
	require.ErrorIs(t, err, paymentapp.ErrPaymentNotFound)
	count("orders", "1=1", 1)
	count("orders", "id=?", 1, keep.ID)
	for _, table := range []string{"order_items", "order_refund_records", "fulfillments", "affiliate_commissions", "reseller_order_snapshots", "procurement_orders", "downstream_order_refs", "reconciliation_items"} {
		count(table, "1=1", 0)
	}
	for _, table := range []string{"payments", "coupon_usages", "reseller_ledger_entries"} {
		count(table, "order_id<>?", 0, keep.ID)
		count(table, "order_id=?", 1, keep.ID)
	}
	count("users", "total_spent=35", 1)
	count("wallet_accounts", "balance=25", 1)
	count("wallet_transactions", "order_id IS NOT NULL", 0)
	count("wallet_transactions", "reference='wallet-recharge'", 1)
	count("coupons", "used_count=1", 1)
	count("product_skus", "manual_stock_total=7 AND manual_stock_locked=1 AND manual_stock_sold=6", 1)
	count("card_secrets", "status='available' AND order_id IS NULL AND reserved_at IS NULL", 1)
	count("card_secrets", "status='used' AND order_id IS NULL AND used_at IS NOT NULL", 1)
	count("reseller_balance_accounts", "available_amount_cache=3 AND last_ledger_entry_id=0", 1)
	count("notification_logs", "biz_type<>'wallet_recharge'", 0)
	count("notification_logs", "biz_type='wallet_recharge'", 1)
	count("authz_audit_logs", "action='order_batch_delete' AND operator_admin_id=?", 1, admin.ID)
	overview, err = c.DashboardRepo.GetOverview(now.Add(-time.Hour), now.Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, float64(35), overview.GMVPaid)
	require.Equal(t, int64(1), overview.OrdersTotal)
	require.Equal(t, int64(1), overview.PaymentsTotal)
	for _, deleted := range selection {
		require.JSONEq(t, "[]", string(send("GET", "?order_no="+url.QueryEscape(deleted.OrderNo), nil, 0)))
	}
	require.NoError(t, json.Unmarshal(send("GET", "?order_no=KEEP-0001", nil, 0), &filtered))
	require.Len(t, filtered, 1)
	require.EqualValues(t, 1, filtered[0].SuccessfulPaymentCount)
	require.JSONEq(t, `{"deleted_count":1}`, string(post(filtered, "DELETE 1", 0)))
	count("orders", "1=1", 0)
	count("users", "total_spent=0", 1)

	{
		// 一个子单已退款，兄弟子单的交付进度不会再改变主单的部分退款状态。
		other := newOrder("OTHER", "canceled", nil)
		parent := newOrder("SPLIT", "paid", nil)
		save(other, parent)
		refunded := newOrder("SPLIT-1", "refunded", &parent.ID)
		sibling := newOrder("SPLIT-2", "paid", &parent.ID)
		hidden := newOrder("SPLIT-3", "paid", &parent.ID)
		hidden.DeletedAt = &now
		save(refunded, sibling, hidden)
		var listed []orderdomain.Order
		require.NoError(t, json.Unmarshal(send("GET", "?order_no=SPLIT", nil, 0), &listed))
		require.Len(t, listed, 1)
		require.Equal(t, "partially_refunded", listed[0].Status)
		require.Len(t, listed[0].Children, 2)
		targets := []ordercontract.DeleteTarget{deletionTarget(other), deletionTarget(&listed[0])}
		for _, status := range []string{"paid", "fulfilling", "partially_delivered"} {
			require.NoError(t, db.Model(sibling).Update("status", status).Error)
			require.ErrorIs(t, c.OrderService.DeleteOrdersPermanently(targets), ordercontract.ErrDeleteUndelivered)
			post(targets, "DELETE 2", 400)
			count("orders", "1=1", 5)
		}
		// 仍在履约的历史软删子单不应阻止清理。
		require.NoError(t, db.Model(sibling).Update("status", "delivered").Error)
		require.JSONEq(t, `{"deleted_count":2}`, string(post(targets, "DELETE 2", 0)))
		count("orders", "1=1", 0)
	}

	{
		// 通过真实路由处理 500 笔主单和 500 笔子单，跨越清理 SQL 的分块边界。
		const size = ordercontract.MaxDeleteOrders
		roots, children := make([]orderdomain.Order, size), make([]orderdomain.Order, size)
		for i := range roots {
			status := []string{"canceled", "pending_payment"}[i%2]
			roots[i] = *newOrder(fmt.Sprintf("BATCH-%04d", i), status, nil)
		}
		require.NoError(t, db.CreateInBatches(&roots, 50).Error)
		targets := make([]ordercontract.DeleteTarget, size)
		for i := range roots {
			children[i] = *newOrder(roots[i].OrderNo+"-1", roots[i].Status, &roots[i].ID)
			targets[i] = deletionTarget(&roots[i])
		}
		require.NoError(t, db.CreateInBatches(&children, 50).Error)
		confirmation := fmt.Sprintf("DELETE %d", size)
		// 勾选后最后一笔发生付款，整批必须保留。
		last := &roots[size-1]
		require.NoError(t, db.Model(last).Updates(map[string]any{"status": "paid", "paid_at": now}).Error)
		post(targets, confirmation, 400)
		count("orders", "1=1", 2*size)
		require.NoError(t, db.First(last, last.ID).Error)
		// 已付款但未交付完时，即使重新确认也不能删除，整批保留。
		for _, status := range []string{"paid", "fulfilling", "partially_delivered"} {
			require.NoError(t, db.Model(last).Update("status", status).Error)
			require.NoError(t, db.First(last, last.ID).Error)
			targets[size-1] = deletionTarget(last)
			require.ErrorIs(t, c.OrderService.DeleteOrdersPermanently(targets), ordercontract.ErrDeleteUndelivered)
			post(targets, confirmation, 400)
			count("orders", "1=1", 2*size)
		}
		require.NoError(t, db.Model(last).Update("status", "partially_refunded").Error)
		require.NoError(t, db.First(last, last.ID).Error)
		targets[size-1] = deletionTarget(last)

		// 已取消主单可能收到迟到的成功回调，主单状态和时间都不会改变。
		save(&paymentdomain.Payment{OrderID: roots[0].ID, Amount: amount(100), Status: "success", PaidAt: &now})
		post(targets, confirmation, 400)
		count("orders", "1=1", 2*size)
		require.NoError(t, json.Unmarshal(send("GET", "?order_no=BATCH-0000", nil, 0), &filtered))
		require.Len(t, filtered, 1)
		require.EqualValues(t, 1, filtered[0].SuccessfulPaymentCount)
		require.Equal(t, "canceled", filtered[0].Status)
		targets[0] = filtered[0]

		// 同一采购单可对应多条差异。跨批次校验采购单，写入时不能合并明细。
		procurements := make([]procurementdomain.Order, size)
		for i := range procurements {
			procurements[i] = procurementdomain.Order{LocalOrderID: children[i].ID, ConnectionID: connection.ID, Currency: "CNY"}
		}
		require.NoError(t, db.CreateInBatches(&procurements, 40).Error)
		items := make([]reconciliationdomain.Item, size*10)
		for i := range items {
			items[i].ProcurementOrderID = procurements[i%size].ID
		}
		lastPO := &procurements[size-1]
		require.NoError(t, db.Model(lastPO).Update("deleted_at", now).Error)
		require.ErrorIs(t, c.ReconciliationItemRepo.BatchCreate(items), gorm.ErrRecordNotFound)
		count("reconciliation_items", "1=1", 0)
		require.NoError(t, db.Model(lastPO).Update("deleted_at", nil).Error)

		// 未关联采购单的明细无需加锁。用其主键在第二批制造冲突，验证第一批也回滚。
		unlinked := []reconciliationdomain.Item{{Remark: "unlinked"}}
		require.NoError(t, c.ReconciliationItemRepo.BatchCreate(unlinked))
		conflict := make([]reconciliationdomain.Item, 51)
		copy(conflict, items)
		conflict[50] = unlinked[0]
		require.Error(t, c.ReconciliationItemRepo.BatchCreate(conflict))
		count("reconciliation_items", "1=1", 1)

		require.NoError(t, c.ReconciliationItemRepo.BatchCreate(items))
		count("reconciliation_items", "procurement_order_id<>0", int64(len(items)))
		count("reconciliation_items", "procurement_order_id=?", 10, lastPO.ID)
		require.JSONEq(t, fmt.Sprintf(`{"deleted_count":%d}`, size), string(post(targets, confirmation, 0)))
		count("orders", "1=1", 0)
		count("payments", "1=1", 0)
		count("reconciliation_items", "1=1", 1)
		count("reconciliation_items", "procurement_order_id=0", 1)
	}
}
