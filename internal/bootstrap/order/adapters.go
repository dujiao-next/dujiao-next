package orderwiring

import (
	"errors"
	"fmt"

	paymentapp "github.com/dujiao-next/internal/modules/payment/application"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"

	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"

	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderrefund "github.com/dujiao-next/internal/modules/order/application/refund"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"

	coupondomain "github.com/dujiao-next/internal/modules/coupon/domain"

	promotiondomain "github.com/dujiao-next/internal/modules/promotion/domain"

	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	auditlogapp "github.com/dujiao-next/internal/modules/auditlog/application"
	captchaapp "github.com/dujiao-next/internal/modules/captcha/application"
	captchahttp "github.com/dujiao-next/internal/modules/captcha/transport/http"
	couponcontract "github.com/dujiao-next/internal/modules/coupon/contract"
	ordertransport "github.com/dujiao-next/internal/modules/order/transport/http"
	orderriskcontract "github.com/dujiao-next/internal/modules/orderrisk/contract"
	promotioncontract "github.com/dujiao-next/internal/modules/promotion/contract"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	settingsstorefront "github.com/dujiao-next/internal/modules/settings/schema/storefront"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

type orderAdminQueryAdapter struct {
	ordercontract.PaymentCounter
	orders *orderapp.OrderService
	audit  *auditlogapp.AuthzService
}

func (a orderAdminQueryAdapter) DeleteOrdersPermanently(input ordertransport.AdminOrderDeletion) error {
	if err := a.orders.DeleteOrdersPermanently(input.Orders); err != nil {
		return err
	}
	// 仅记录操作者和数量，避免审计日志留存已删除订单的内容。
	if err := a.audit.Record(auditlogapp.AuthzRecord{
		OperatorAdminID: input.AdminID, OperatorUsername: input.Username, RequestID: input.RequestID,
		Action: "order_batch_delete", Method: "POST", Object: "/admin/orders/batch-delete",
		Detail: jsonmap.JSON{"deleted_count": len(input.Orders)},
	}); err != nil {
		logger.Warnw("order_batch_delete_audit_failed", "admin_id", input.AdminID, "deleted_count", len(input.Orders), "error", err)
	}
	return nil
}

func (a orderAdminQueryAdapter) ListOrdersForAdmin(filter ordertransport.OrderListFilter) ([]orderdomain.Order, int64, error) {
	return a.orders.ListOrdersForAdmin(ordercontract.ListFilter{
		Page:           filter.Page,
		PageSize:       filter.PageSize,
		UserID:         filter.UserID,
		UserKeyword:    filter.UserKeyword,
		Status:         filter.Status,
		OrderNo:        filter.OrderNo,
		GuestEmail:     filter.GuestEmail,
		ProductKeyword: filter.ProductKeyword,
		CreatedFrom:    filter.CreatedFrom,
		CreatedTo:      filter.CreatedTo,
		SortBy:         filter.SortBy,
		SortOrder:      filter.SortOrder,
	})
}

func (a orderAdminQueryAdapter) GetOrderForAdmin(orderID uint) (*orderdomain.Order, error) {
	order, err := a.orders.GetOrderForAdmin(orderID)
	return order, mapOrderTransportError(err)
}

func (a orderAdminQueryAdapter) UpdateOrderStatus(orderID uint, status string) (*orderdomain.Order, error) {
	order, err := a.orders.UpdateOrderStatus(orderID, status)
	return order, mapOrderTransportError(err)
}

type orderAdminUserAdapter struct {
	users usercontract.Store
}

func (a orderAdminUserAdapter) ListByIDs(ids []uint) ([]userdomain.User, error) {
	return a.users.ListByIDs(ids)
}

func (a orderAdminUserAdapter) GetByID(id uint) (*userdomain.User, error) {
	return a.users.GetByID(id)
}

type orderAdminCouponAdapter struct {
	coupons couponcontract.Repository
}

func (a orderAdminCouponAdapter) GetByID(id uint) (*coupondomain.Coupon, error) {
	return a.coupons.GetByID(id)
}

type orderAdminPromotionAdapter struct {
	promotions promotioncontract.Repository
}

func (a orderAdminPromotionAdapter) GetByID(id uint) (*promotiondomain.Promotion, error) {
	return a.promotions.GetByID(id)
}

type orderAdminPaymentAdapter struct {
	payments paymentcontract.Store
}

func (a orderAdminPaymentAdapter) ListByOrderID(orderID uint) ([]paymentdomain.Payment, error) {
	return a.payments.ListByOrderID(orderID)
}

type orderAdminPaymentChannelAdapter struct {
	channels paymentcontract.ChannelStore
}

func (a orderAdminPaymentChannelAdapter) ListByIDs(ids []uint) ([]paymentdomain.PaymentChannel, error) {
	return a.channels.ListByIDs(ids)
}

// orderAdminDashboardSettingReader 是订单适配器读取仪表盘统计口径所需的最小设置接口。
type orderAdminDashboardSettingReader interface {
	GetDashboardSetting() (settingsstorefront.DashboardSetting, error)
}

type orderAdminAccountingAdapter struct {
	settings orderAdminDashboardSettingReader
}

// RefundReversesCost 读取仪表盘“退款冲回成本”开关；读取失败时按默认（关闭）处理，不影响订单详情。
func (a orderAdminAccountingAdapter) RefundReversesCost() bool {
	setting, err := a.settings.GetDashboardSetting()
	if err != nil {
		logger.Warnw("order_admin_load_dashboard_setting_failed", "error", err)
		return false
	}
	return setting.Accounting.RefundReversesCost
}

type orderUserQueryAdapter struct {
	orders *orderapp.OrderService
}

func (a orderUserQueryAdapter) ListOrdersByUserForTenant(tenant reseller.TenantContext, filter ordertransport.UserOrderListFilter) ([]orderdomain.Order, int64, error) {
	return a.orders.ListOrdersByUserForTenant(tenant, ordercontract.ListFilter{
		Page:     filter.Page,
		PageSize: filter.PageSize,
		UserID:   filter.UserID,
		Status:   filter.Status,
		OrderNo:  filter.OrderNo,
	})
}

func (a orderUserQueryAdapter) StatsOrdersByUserForTenant(tenant reseller.TenantContext, filter ordertransport.UserOrderListFilter) (map[string]int64, error) {
	return a.orders.StatsOrdersByUserForTenant(tenant, ordercontract.ListFilter{
		UserID:  filter.UserID,
		OrderNo: filter.OrderNo,
	})
}

func (a orderUserQueryAdapter) GetOrderByUserOrderNoForTenant(tenant reseller.TenantContext, orderNo string, userID uint) (*orderdomain.Order, error) {
	order, err := a.orders.GetOrderByUserOrderNoForTenant(tenant, orderNo, userID)
	return order, mapOrderTransportError(err)
}

func (a orderUserQueryAdapter) GetAnyOrderByUserOrderNoForTenant(tenant reseller.TenantContext, orderNo string, userID uint) (*orderdomain.Order, error) {
	order, err := a.orders.GetAnyOrderByUserOrderNoForTenant(tenant, orderNo, userID)
	return order, mapOrderTransportError(err)
}

func (a orderUserQueryAdapter) CancelOrder(orderID uint, userID uint) (*orderdomain.Order, error) {
	order, err := a.orders.CancelOrder(orderID, userID)
	return order, mapOrderTransportError(err)
}

type orderUserPaymentChannelAdapter struct {
	payments *paymentapp.PaymentService
}

func (a orderUserPaymentChannelAdapter) GetAllowedChannelIDsForOrder(items []orderdomain.OrderItem) []uint {
	if a.payments == nil {
		return nil
	}
	return a.payments.GetAllowedChannelIDsForOrder(items)
}

func (a orderUserPaymentChannelAdapter) GetAvailableChannels(filter ordertransport.AvailablePaymentChannelFilter) ([]map[string]interface{}, error) {
	if a.payments == nil {
		return nil, nil
	}
	return a.payments.GetAvailableChannels(paymentapp.AvailablePaymentChannelFilter{
		TargetAmount: filter.TargetAmount,
		User:         filter.User,
		PaymentType:  filter.PaymentType,
	})
}

type orderUserLookupAdapter struct {
	users usercontract.Store
}

func (a orderUserLookupAdapter) GetByID(id uint) (*userdomain.User, error) {
	return a.users.GetByID(id)
}

type orderUserRefundRecordAdapter struct {
	records ordercontract.Store
}

func (a orderUserRefundRecordAdapter) ListByOrderIDs(orderIDs []uint) ([]orderdomain.OrderRefundRecord, error) {
	return a.records.ListRefundRecordsByOrderIDs(orderIDs)
}

type orderGuestQueryAdapter struct {
	orders *orderapp.OrderService
}

func (a orderGuestQueryAdapter) ListOrdersByGuestForTenant(tenant reseller.TenantContext, email, password string, page, pageSize int) ([]orderdomain.Order, int64, error) {
	return a.orders.ListOrdersByGuestForTenant(tenant, email, password, page, pageSize)
}

func (a orderGuestQueryAdapter) GetOrderByGuestOrderNoForTenant(tenant reseller.TenantContext, orderNo, email, password string) (*orderdomain.Order, error) {
	order, err := a.orders.GetOrderByGuestOrderNoForTenant(tenant, orderNo, email, password)
	return order, mapOrderTransportError(err)
}

func (a orderGuestQueryAdapter) GetAnyOrderByGuestOrderNoForTenant(tenant reseller.TenantContext, orderNo, email, password string) (*orderdomain.Order, error) {
	order, err := a.orders.GetAnyOrderByGuestOrderNoForTenant(tenant, orderNo, email, password)
	return order, mapOrderTransportError(err)
}

type orderAdminRefundAdapter struct {
	refunds *orderrefund.Service
}

func (a orderAdminRefundAdapter) ListAdminRefundItems(query ordertransport.AdminRefundListQuery) ([]ordertransport.AdminRefundItem, int64, error) {
	items, total, err := a.refunds.ListAdminRefundItems(orderrefund.AdminOrderRefundListQuery{
		Page:           query.Page,
		PageSize:       query.PageSize,
		UserID:         query.UserID,
		UserKeyword:    query.UserKeyword,
		OrderNo:        query.OrderNo,
		GuestEmail:     query.GuestEmail,
		ProductKeyword: query.ProductKeyword,
		ProductName:    query.ProductName,
		CreatedFrom:    query.CreatedFrom,
		CreatedTo:      query.CreatedTo,
	})
	if err != nil {
		return nil, 0, mapOrderTransportError(err)
	}
	return mapAdminRefundItems(items), total, nil
}

func (a orderAdminRefundAdapter) GetAdminRefundItem(id uint) (*ordertransport.AdminRefundItem, error) {
	item, err := a.refunds.GetAdminRefundItem(id)
	if err != nil {
		return nil, mapOrderTransportError(err)
	}
	mapped := mapAdminRefundItem(*item)
	return &mapped, nil
}

func (a orderAdminRefundAdapter) ParseRefundAmount(raw string) (money.Amount, error) {
	amount, err := a.refunds.ParseRefundAmount(raw)
	return amount, mapOrderTransportError(err)
}

func (a orderAdminRefundAdapter) AdminManualRefund(input ordertransport.AdminManualRefundInput) (*orderdomain.Order, *orderdomain.OrderRefundRecord, error) {
	order, record, err := a.refunds.AdminManualRefund(orderrefund.AdminManualRefundInput{
		OrderID:            input.OrderID,
		Amount:             input.Amount,
		Remark:             input.Remark,
		PaymentFeeRefunded: input.PaymentFeeRefunded,
	})
	return order, record, mapOrderTransportError(err)
}

func (a orderAdminRefundAdapter) UpdatePaymentFeeRefunded(input ordertransport.AdminUpdateRefundPaymentFeeInput) (*orderdomain.OrderRefundRecord, error) {
	record, err := a.refunds.UpdatePaymentFeeRefunded(orderrefund.UpdatePaymentFeeRefundedInput{
		RefundRecordID:     input.RefundRecordID,
		PaymentFeeRefunded: input.PaymentFeeRefunded,
	})
	return record, mapOrderTransportError(err)
}

type orderAdminWalletRefundAdapter struct {
	refunds *orderrefund.Service
}

func (a orderAdminWalletRefundAdapter) AdminRefundToWallet(input ordertransport.AdminRefundToWalletInput) (*orderdomain.Order, *walletdomain.Transaction, *orderdomain.OrderRefundRecord, error) {
	order, txn, record, err := a.refunds.AdminRefundToWallet(orderrefund.AdminRefundToWalletInput{
		OrderID: input.OrderID,
		Amount:  input.Amount,
		Remark:  input.Remark,
	})
	return order, txn, record, mapOrderTransportError(err)
}

type orderAdminOrderLookupAdapter struct {
	orders ordercontract.Store
}

func (a orderAdminOrderLookupAdapter) GetByID(id uint) (*orderdomain.Order, error) {
	return a.orders.GetByID(id)
}

type orderAdminStatusEmailAdapter struct {
	queue *queue.Client
}

func (a orderAdminStatusEmailAdapter) EnqueueOrderStatusEmail(orderID uint, status string, refundRecordID uint) error {
	if a.queue == nil {
		return nil
	}
	return a.queue.EnqueueOrderStatusEmail(queue.OrderStatusEmailPayload{
		OrderID:        orderID,
		Status:         status,
		RefundRecordID: refundRecordID,
	})
}

func mapAdminRefundItems(items []orderrefund.AdminOrderRefundItem) []ordertransport.AdminRefundItem {
	out := make([]ordertransport.AdminRefundItem, 0, len(items))
	for _, item := range items {
		out = append(out, mapAdminRefundItem(item))
	}
	return out
}

func mapAdminRefundItem(item orderrefund.AdminOrderRefundItem) ordertransport.AdminRefundItem {
	return ordertransport.AdminRefundItem{
		OrderRefundRecord: item.OrderRefundRecord,
		OrderNo:           item.OrderNo,
		GuestLocale:       item.GuestLocale,
		Items:             item.Items,
		UserEmail:         item.UserEmail,
		UserDisplayName:   item.UserDisplayName,
		RefundTypeLabel:   item.RefundTypeLabel,
	}
}

type orderPreviewAdapter struct {
	orders *orderapp.OrderService
}

type orderCreateAdapter struct {
	orders *orderapp.OrderService
}

func (a orderCreateAdapter) CreateOrder(input ordertransport.CreateOrderInput) (*orderdomain.Order, error) {
	order, err := a.orders.CreateOrder(orderapp.CreateOrderInput{
		UserID:              input.UserID,
		Tenant:              input.Tenant,
		Items:               mapServiceOrderItems(input.Items),
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		ManualFormData:      input.ManualFormData,
	})
	return order, mapOrderTransportError(err)
}

func (a orderCreateAdapter) CreateGuestOrder(input ordertransport.CreateGuestOrderInput) (*orderdomain.Order, error) {
	order, err := a.orders.CreateGuestOrder(orderapp.CreateGuestOrderInput{
		Email:               input.Email,
		OrderPassword:       input.OrderPassword,
		Locale:              input.Locale,
		Tenant:              input.Tenant,
		Items:               mapServiceOrderItems(input.Items),
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		ManualFormData:      input.ManualFormData,
	})
	return order, mapOrderTransportError(err)
}

type orderGuestCreateCaptchaAdapter struct {
	captcha *captchaapp.Service
}

func (a orderGuestCreateCaptchaAdapter) VerifyGuestCreateOrder(payload captchahttp.CaptchaPayloadRequest, clientIP string) error {
	if a.captcha == nil {
		return nil
	}
	return mapOrderTransportError(a.captcha.Verify(constants.CaptchaSceneGuestCreateOrder, payload.ToCaptchaPayload(), clientIP))
}

type orderPaymentCreatorAdapter struct {
	payments *paymentapp.PaymentService
}

func (a orderPaymentCreatorAdapter) CreatePayment(input ordertransport.CreatePaymentInput) (*ordertransport.CreatePaymentResult, error) {
	if a.payments == nil {
		return nil, paymentapp.ErrPaymentInvalid
	}
	result, err := a.payments.CreatePayment(paymentapp.CreatePaymentInput{
		OrderID:       input.OrderID,
		ChannelID:     input.ChannelID,
		UseBalance:    input.UseBalance,
		ClientIP:      input.ClientIP,
		Context:       input.Context,
		RequestScheme: input.RequestScheme,
	})
	if err != nil {
		// create-and-pay returns payment_error as plain string; keep original error text.
		return nil, err
	}
	if result == nil {
		return nil, nil
	}
	return &ordertransport.CreatePaymentResult{
		Payment:          result.Payment,
		OrderPaid:        result.OrderPaid,
		WalletPaidAmount: result.WalletPaidAmount,
		OnlinePayAmount:  result.OnlinePayAmount,
	}, nil
}

func (a orderPreviewAdapter) PreviewOrder(input ordertransport.CreateOrderInput) (*ordertransport.OrderPreview, error) {
	preview, err := a.orders.PreviewOrder(orderapp.CreateOrderInput{
		UserID:              input.UserID,
		Tenant:              input.Tenant,
		Items:               mapServiceOrderItems(input.Items),
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		ManualFormData:      input.ManualFormData,
	})
	if err != nil {
		return nil, mapOrderTransportError(err)
	}
	return mapOrderPreview(preview), nil
}

func (a orderPreviewAdapter) PreviewGuestOrder(input ordertransport.CreateGuestOrderInput) (*ordertransport.OrderPreview, error) {
	preview, err := a.orders.PreviewGuestOrder(orderapp.CreateGuestOrderInput{
		Email:               input.Email,
		OrderPassword:       input.OrderPassword,
		Locale:              input.Locale,
		Tenant:              input.Tenant,
		Items:               mapServiceOrderItems(input.Items),
		CouponCode:          input.CouponCode,
		AffiliateCode:       input.AffiliateCode,
		AffiliateVisitorKey: input.AffiliateVisitorKey,
		ClientIP:            input.ClientIP,
		ManualFormData:      input.ManualFormData,
	})
	if err != nil {
		return nil, mapOrderTransportError(err)
	}
	return mapOrderPreview(preview), nil
}

func mapServiceOrderItems(items []ordertransport.CreateOrderItem) []orderapp.CreateOrderItem {
	out := make([]orderapp.CreateOrderItem, 0, len(items))
	for _, item := range items {
		out = append(out, orderapp.CreateOrderItem{
			ProductID:       item.ProductID,
			SKUID:           item.SKUID,
			Quantity:        item.Quantity,
			FulfillmentType: item.FulfillmentType,
		})
	}
	return out
}

func mapOrderPreview(preview *orderapp.OrderPreview) *ordertransport.OrderPreview {
	if preview == nil {
		return nil
	}
	items := make([]ordertransport.OrderPreviewItem, 0, len(preview.Items))
	for _, item := range preview.Items {
		items = append(items, ordertransport.OrderPreviewItem{
			ProductID:          item.ProductID,
			SKUID:              item.SKUID,
			TitleJSON:          item.TitleJSON,
			SKUSnapshotJSON:    item.SKUSnapshotJSON,
			Tags:               item.Tags,
			OriginalUnitPrice:  item.OriginalUnitPrice,
			UnitPrice:          item.UnitPrice,
			Quantity:           item.Quantity,
			OriginalTotalPrice: item.OriginalTotalPrice,
			TotalPrice:         item.TotalPrice,
			MemberDiscount:     item.MemberDiscount,
			CouponDiscount:     item.CouponDiscount,
			PromotionDiscount:  item.PromotionDiscount,
			WholesaleDiscount:  item.WholesaleDiscount,
			FulfillmentType:    item.FulfillmentType,
		})
	}
	return &ordertransport.OrderPreview{
		Currency:                preview.Currency,
		OriginalAmount:          preview.OriginalAmount,
		MemberDiscountAmount:    preview.MemberDiscountAmount,
		DiscountAmount:          preview.DiscountAmount,
		PromotionDiscountAmount: preview.PromotionDiscountAmount,
		WholesaleDiscountAmount: preview.WholesaleDiscountAmount,
		TotalAmount:             preview.TotalAmount,
		Items:                   items,
	}
}

func mapOrderTransportError(err error) error {
	if err == nil {
		return nil
	}
	if retryAfter := orderriskcontract.GetRetryAfter(err); retryAfter > 0 {
		return ordertransport.WrapRiskRateLimited(retryAfter, err)
	}
	for _, mapping := range []struct {
		source error
		target error
	}{
		{orderapp.ErrOrderNotFound, ordertransport.ErrOrderNotFound},
		{orderapp.ErrOrderStatusInvalid, ordertransport.ErrOrderStatusInvalid},
		{orderapp.ErrOrderFetchFailed, ordertransport.ErrOrderFetchFailed},
		{orderapp.ErrGuestOrderNotFound, ordertransport.ErrGuestOrderNotFound},
		{orderapp.ErrOrderCancelNotAllowed, ordertransport.ErrOrderCancelNotAllowed},
		{orderapp.ErrOrderRefundExpired, ordertransport.ErrOrderRefundExpired},
		{walletcontract.ErrInvalidAmount, ordertransport.ErrWalletInvalidAmount},
		{walletcontract.ErrRefundExceeded, ordertransport.ErrWalletRefundExceeded},
		{walletcontract.ErrNotSupportedForGuest, ordertransport.ErrWalletNotSupportedForGuest},
		{orderapp.ErrProductSKURequired, ordertransport.ErrProductSKURequired},
		{orderapp.ErrInvalidOrderAmount, ordertransport.ErrInvalidOrderAmount},
		{orderapp.ErrGuestEmailRequired, ordertransport.ErrGuestEmailRequired},
		{orderapp.ErrGuestPasswordRequired, ordertransport.ErrGuestPasswordRequired},
		{orderapp.ErrGuestPasswordTooShort, ordertransport.ErrGuestPasswordTooShort},
		{orderapp.ErrInvalidEmail, ordertransport.ErrInvalidEmail},
		{orderapp.ErrProductPurchaseNotAllowed, ordertransport.ErrProductPurchaseNotAllowed},
		{orderapp.ErrManualStockInsufficient, ordertransport.ErrManualStockInsufficient},
		{orderapp.ErrOrderCurrencyMismatch, ordertransport.ErrOrderCurrencyMismatch},
		{orderapp.ErrProductNotAvailable, ordertransport.ErrProductNotAvailable},
		{orderapp.ErrResellerCouponNotAllowed, ordertransport.ErrResellerCouponNotAllowed},
		{orderapp.ErrQueueUnavailable, ordertransport.ErrQueueUnavailable},
		{orderriskcontract.ErrIPBlacklisted, ordertransport.ErrRiskIPBlacklisted},
		{orderriskcontract.ErrClientIPUnavailable, ordertransport.ErrRiskClientIPUnavailable},
		{orderriskcontract.ErrTooManyPendingOrders, ordertransport.ErrRiskTooManyPendingOrders},
		{orderriskcontract.ErrProductQuantityLimit, ordertransport.ErrRiskProductQuantityLimit},
		{orderriskcontract.ErrPendingProductQuantityLimit, ordertransport.ErrRiskPendingProductLimit},
		{orderriskcontract.ErrOrderRateLimited, ordertransport.ErrRiskOrderRateLimited},
	} {
		if errors.Is(err, mapping.source) {
			return fmt.Errorf("%w: %v", mapping.target, err)
		}
	}
	return err
}
