package contract

import (
	"errors"
	"time"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
)

const MaxDeleteOrders = 500

var (
	ErrDeleteInvalid     = errors.New("invalid order deletion selection")
	ErrDeleteChanged     = errors.New("order selection changed")
	ErrDeleteWithdrawal  = errors.New("order earnings are locked for withdrawal")
	ErrDeleteUndelivered = errors.New("paid order is not fully delivered")
)

// DeleteTarget 是管理员确认时看到的主单快照。禁止按筛选条件直接删除。
type DeleteTarget struct {
	ID                     uint      `json:"id"`
	OrderNo                string    `json:"order_no"`
	Status                 string    `json:"status"`
	UpdatedAt              time.Time `json:"updated_at"`
	SuccessfulPaymentCount int64     `json:"successful_payment_count"`
}

// PaymentCounter 供订单列表和删除事务复用。迟到的收款可能不改变订单状态。
type PaymentCounter interface {
	SuccessfulPaymentCounts(ids []uint) (map[uint]int64, error)
}

// DeletionStore 只在订单事务中提供。锁定主单及子单后，调用方先释放占用再清除记录。
type DeletionStore interface {
	LockOrders(ids []uint) ([]orderdomain.Order, error)
	Purge(orders []orderdomain.Order) ([]resellercontract.LedgerScope, error)
}
