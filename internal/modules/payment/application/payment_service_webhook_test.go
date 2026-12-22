package application

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dujiao-next/internal/constants"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestSupportsBlindWebhookCandidateMatching(t *testing.T) {
	cases := []struct {
		channelType string
		want        bool
	}{
		{constants.PaymentChannelTypeWechat, true},
		{constants.PaymentChannelTypeStripe, true},
		{constants.PaymentChannelTypePaypal, false},
		{constants.PaymentChannelTypeAlipay, false},
		{"", false},
		{"  WECHAT  ", true},
	}
	for _, tc := range cases {
		if got := supportsBlindWebhookCandidateMatching(tc.channelType); got != tc.want {
			t.Fatalf("channelType=%q: got %v, want %v", tc.channelType, got, tc.want)
		}
	}
}

// TestHandleWechatWebhookFallbackNoCandidate 验证 channel_id 为 0 且没有任何 active wechat
// channel 时,wechat webhook 返回 ErrPaymentChannelNotFound(而非 ErrPaymentInvalid);
// 这是相对 67bbc47 重构后回归行为(硬性拒绝 channel_id==0)的关键修复。
func TestHandleWechatWebhookFallbackNoCandidate(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)

	_, _, err := svc.HandleWechatWebhook(WebhookCallbackInput{
		ChannelID: 0,
		Body:      []byte(`{"resource":{}}`),
		Headers:   map[string]string{},
	})
	if !errors.Is(err, ErrPaymentChannelNotFound) {
		t.Fatalf("expected ErrPaymentChannelNotFound for empty wechat candidate list, got: %v", err)
	}
}

// TestHandlePaypalWebhookRequiresChannelID 验证 paypal webhook 必须带 channel_id,
// 不具备盲匹配能力;channel_id==0 直接走 ErrPaymentInvalid。
func TestHandlePaypalWebhookRequiresChannelID(t *testing.T) {
	svc, _ := setupPaymentServiceWalletTest(t)

	_, _, err := svc.HandlePaypalWebhook(WebhookCallbackInput{
		ChannelID: 0,
		Body:      []byte(`{}`),
		Headers:   map[string]string{},
	})
	if !errors.Is(err, ErrPaymentInvalid) {
		t.Fatalf("expected ErrPaymentInvalid for paypal without channel_id, got: %v", err)
	}
}

func buildSignedEpayCallbackForm(params map[string]string, merchantKey string) map[string][]string {
	keys := make([]string, 0, len(params))
	for k, v := range params {
		if v == "" || k == "sign" || k == "sign_type" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, params[k]))
	}
	sum := md5.Sum([]byte(strings.Join(pairs, "&") + merchantKey))
	form := make(map[string][]string, len(params)+2)
	for k, v := range params {
		form[k] = []string{v}
	}
	form["sign_type"] = []string{"MD5"}
	form["sign"] = []string{strings.ToLower(hex.EncodeToString(sum[:]))}
	return form
}

func TestHandleSyncCallbackEpayPayerIPCheck(t *testing.T) {
	const merchantKey = "epay-test-key-001"
	const merchantID = "1001"

	newChannel := func(gatewayURL string, checkPayerIP bool) *paymentdomain.PaymentChannel {
		return &paymentdomain.PaymentChannel{
			Name:            "易支付测试",
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			IsActive:        true,
			ConfigJSON: jsonmap.JSON{
				"gateway_url":    gatewayURL,
				"epay_version":   "v1",
				"merchant_id":    merchantID,
				"merchant_key":   merchantKey,
				"notify_url":     "https://api.example.com/api/v1/payments/callback",
				"return_url":     "https://shop.example.com/pay",
				"check_payer_ip": checkPayerIP,
			},
		}
	}

	t.Run("disabled skips query and completes order", func(t *testing.T) {
		svc, db := setupPaymentServiceWalletTest(t)
		sqlDB, _ := db.DB()
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		var queryCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			queryCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		ch := newChannel(srv.URL, false)
		if err := db.Create(ch).Error; err != nil {
			t.Fatal(err)
		}
		order := &orderdomain.Order{
			OrderNo:     "ORD-IP-OFF-1",
			Status:      constants.OrderStatusPendingPayment,
			Currency:    "CNY",
			TotalAmount: money.FromDecimal(decimal.NewFromInt(10)),
			ClientIP:    "203.0.113.10",
		}
		if err := db.Create(order).Error; err != nil {
			t.Fatal(err)
		}
		payment := &paymentdomain.Payment{
			OrderID:         order.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(10)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  order.OrderNo,
		}
		if err := db.Create(payment).Error; err != nil {
			t.Fatal(err)
		}

		form := buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": order.OrderNo,
			"trade_no":     "EPAY-OFF-1",
			"money":        "10.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey)
		updated, err := svc.HandleSyncCallback(ch, form, nil)
		if err != nil {
			t.Fatalf("HandleSyncCallback failed: %v", err)
		}
		if queryCalls.Load() != 0 {
			t.Fatalf("expected 0 query calls when check_payer_ip=false, got %d", queryCalls.Load())
		}
		if updated.Status != constants.PaymentStatusSuccess || updated.ExceptionCode != "" {
			t.Fatalf("unexpected payment state: status=%s exception=%s", updated.Status, updated.ExceptionCode)
		}
		var refreshedOrder orderdomain.Order
		if err := db.First(&refreshedOrder, order.ID).Error; err != nil {
			t.Fatal(err)
		}
		if refreshedOrder.Status != constants.OrderStatusPaid || refreshedOrder.PaidAt == nil {
			t.Fatalf("expected order paid, got status=%s", refreshedOrder.Status)
		}
	})

	t.Run("enabled matched normalized ip completes order and wallet recharge", func(t *testing.T) {
		svc, db := setupPaymentServiceWalletTest(t)
		sqlDB, _ := db.DB()
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tradeNo := r.URL.Query().Get("trade_no")
			outTradeNo := strings.TrimPrefix(tradeNo, "EPAY-OK-")
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":1,"trade_no":"%s","out_trade_no":"%s","status":1,"clientip":"::ffff:203.0.113.10"}`, tradeNo, outTradeNo)))
		}))
		defer srv.Close()

		ch := newChannel(srv.URL, true)
		if err := db.Create(ch).Error; err != nil {
			t.Fatal(err)
		}

		// 1) 商品订单（IPv4 精确归一化匹配 ::ffff:203.0.113.10）
		order := &orderdomain.Order{
			OrderNo:     "ORD-IP-MATCH-1",
			Status:      constants.OrderStatusPendingPayment,
			Currency:    "CNY",
			TotalAmount: money.FromDecimal(decimal.NewFromInt(20)),
			ClientIP:    "203.0.113.10",
		}
		if err := db.Create(order).Error; err != nil {
			t.Fatal(err)
		}
		orderPay := &paymentdomain.Payment{
			OrderID:         order.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(20)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  order.OrderNo,
		}
		if err := db.Create(orderPay).Error; err != nil {
			t.Fatal(err)
		}

		updated, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": order.OrderNo,
			"trade_no":     "EPAY-OK-" + order.OrderNo,
			"money":        "20.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey), nil)
		if err != nil {
			t.Fatalf("order HandleSyncCallback failed: %v", err)
		}
		if updated.ExceptionCode != "" {
			t.Fatalf("unexpected exception code: %s", updated.ExceptionCode)
		}
		checkMap, _ := updated.ProviderPayload["payer_ip_check"].(jsonmap.JSON)
		if checkMap == nil {
			if m, ok := updated.ProviderPayload["payer_ip_check"].(map[string]interface{}); ok {
				checkMap = jsonmap.JSON(m)
			}
		}
		if checkMap == nil || checkMap["matched"] != true {
			t.Fatalf("expected payer_ip_check.matched=true, got %#v", updated.ProviderPayload["payer_ip_check"])
		}
		var refreshedOrder orderdomain.Order
		_ = db.First(&refreshedOrder, order.ID).Error
		if refreshedOrder.Status != constants.OrderStatusPaid {
			t.Fatalf("expected order paid, got %s", refreshedOrder.Status)
		}

		// 2) 钱包充值单
		user := &userdomain.User{Email: "ip-match@example.com", PasswordHash: "hash", Status: constants.UserStatusActive}
		if err := db.Create(user).Error; err != nil {
			t.Fatal(err)
		}
		rechargePay := &paymentdomain.Payment{
			OrderID:         0,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(50)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  "RCH-IP-MATCH-1",
		}
		if err := db.Create(rechargePay).Error; err != nil {
			t.Fatal(err)
		}
		recharge := &walletdomain.RechargeOrder{
			RechargeNo:      "RCH-IP-MATCH-1",
			UserID:          user.ID,
			PaymentID:       rechargePay.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(50)),
			PayableAmount:   money.FromDecimal(decimal.NewFromInt(50)),
			Currency:        "CNY",
			Status:          constants.WalletRechargeStatusPending,
			ClientIP:        "203.0.113.10",
		}
		if err := db.Create(recharge).Error; err != nil {
			t.Fatal(err)
		}

		updatedRechargePay, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": recharge.RechargeNo,
			"trade_no":     "EPAY-OK-" + recharge.RechargeNo,
			"money":        "50.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey), nil)
		if err != nil {
			t.Fatalf("recharge HandleSyncCallback failed: %v", err)
		}
		if updatedRechargePay.ExceptionCode != "" {
			t.Fatalf("unexpected recharge exception: %s", updatedRechargePay.ExceptionCode)
		}
		var acct walletdomain.Account
		if err := db.Where("user_id = ?", user.ID).First(&acct).Error; err != nil {
			t.Fatal(err)
		}
		if !acct.Balance.Decimal.Equal(decimal.NewFromInt(50)) {
			t.Fatalf("wallet balance = %s, want 50", acct.Balance.String())
		}
	})

	t.Run("order mismatch and underpaid blocks fulfillment and wallet credit, supports manual confirm", func(t *testing.T) {
		svc, db := setupPaymentServiceWalletTest(t)
		sqlDB, _ := db.DB()
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		var queryCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			queryCalls.Add(1)
			tradeNo := r.URL.Query().Get("trade_no")
			outTradeNo := strings.TrimPrefix(tradeNo, "EPAY-MISMATCH-")
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":1,"trade_no":"%s","out_trade_no":"%s","status":1,"clientip":"198.51.100.99"}`, tradeNo, outTradeNo)))
		}))
		defer srv.Close()

		ch := newChannel(srv.URL, true)
		if err := db.Create(ch).Error; err != nil {
			t.Fatal(err)
		}
		user := &userdomain.User{Email: "fraud-check@example.com", PasswordHash: "hash", Status: constants.UserStatusActive}
		if err := db.Create(user).Error; err != nil {
			t.Fatal(err)
		}

		// 正常金额订单 IP 不一致
		order := &orderdomain.Order{
			OrderNo:     "ORD-IP-MISMATCH-1",
			UserID:      user.ID,
			Status:      constants.OrderStatusPendingPayment,
			Currency:    "CNY",
			TotalAmount: money.FromDecimal(decimal.NewFromInt(30)),
			ClientIP:    "203.0.113.10",
		}
		if err := db.Create(order).Error; err != nil {
			t.Fatal(err)
		}
		pay := &paymentdomain.Payment{
			OrderID:         order.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(30)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  order.OrderNo,
		}
		if err := db.Create(pay).Error; err != nil {
			t.Fatal(err)
		}

		form := buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": order.OrderNo,
			"trade_no":     "EPAY-MISMATCH-" + order.OrderNo,
			"money":        "30.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey)
		updated, err := svc.HandleSyncCallback(ch, form, nil)
		if err != nil {
			t.Fatalf("HandleSyncCallback failed: %v", err)
		}
		if updated.Status != constants.PaymentStatusSuccess {
			t.Fatalf("payment status = %s, want success", updated.Status)
		}
		if updated.ExceptionCode != constants.PaymentExceptionPayerIPMismatch {
			t.Fatalf("exception_code = %s, want %s", updated.ExceptionCode, constants.PaymentExceptionPayerIPMismatch)
		}
		var refreshedOrder orderdomain.Order
		_ = db.First(&refreshedOrder, order.ID).Error
		if refreshedOrder.Status != constants.OrderStatusPendingPayment || refreshedOrder.PaidAt != nil {
			t.Fatalf("order should stay pending_payment, got status=%s", refreshedOrder.Status)
		}

		// 重复回调：幂等保护，不应再次查单或完成订单
		if _, err := svc.HandleSyncCallback(ch, form, nil); err != nil {
			t.Fatalf("duplicate callback failed: %v", err)
		}
		if queryCalls.Load() != 1 {
			t.Fatalf("expected queryCalls=1 due to idempotency, got %d", queryCalls.Load())
		}
		_ = db.First(&refreshedOrder, order.ID).Error
		if refreshedOrder.Status != constants.OrderStatusPendingPayment {
			t.Fatalf("duplicate callback must not fulfill order, got %s", refreshedOrder.Status)
		}

		// 管理员人工确认放行：应清除 ExceptionCode 并标记订单已支付
		confirmed, err := svc.ManualConfirmPayment(ManualConfirmPaymentInput{
			OrderID:   order.ID,
			PaymentID: pay.ID,
			AdminID:   1,
			Remark:    "核实本人换网付款",
		})
		if err != nil {
			t.Fatalf("ManualConfirmPayment failed: %v", err)
		}
		if confirmed.ExceptionCode != "" {
			t.Fatalf("expected ExceptionCode cleared after manual confirm, got %s", confirmed.ExceptionCode)
		}
		_ = db.First(&refreshedOrder, order.ID).Error
		if refreshedOrder.Status != constants.OrderStatusPaid || refreshedOrder.PaidAt == nil {
			t.Fatalf("expected order paid after manual confirm, got %s", refreshedOrder.Status)
		}

		// 同时欠付 + IP 不一致：绝不能转入用户钱包余额
		underpaidOrder := &orderdomain.Order{
			OrderNo:     "ORD-IP-UNDERPAID-1",
			UserID:      user.ID,
			Status:      constants.OrderStatusPendingPayment,
			Currency:    "CNY",
			TotalAmount: money.FromDecimal(decimal.NewFromInt(100)),
			ClientIP:    "203.0.113.10",
		}
		if err := db.Create(underpaidOrder).Error; err != nil {
			t.Fatal(err)
		}
		underpaidPay := &paymentdomain.Payment{
			OrderID:         underpaidOrder.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(40)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  underpaidOrder.OrderNo,
		}
		if err := db.Create(underpaidPay).Error; err != nil {
			t.Fatal(err)
		}
		updatedUnderpaid, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": underpaidOrder.OrderNo,
			"trade_no":     "EPAY-MISMATCH-" + underpaidOrder.OrderNo,
			"money":        "40.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey), nil)
		if err != nil {
			t.Fatalf("underpaid HandleSyncCallback failed: %v", err)
		}
		if updatedUnderpaid.ExceptionCode != constants.PaymentExceptionPayerIPMismatch {
			t.Fatalf("exception_code = %s, want %s", updatedUnderpaid.ExceptionCode, constants.PaymentExceptionPayerIPMismatch)
		}
		var acctCount int64
		_ = db.Model(&walletdomain.Account{}).Where("user_id = ?", user.ID).Count(&acctCount).Error
		if acctCount != 0 {
			t.Fatalf("underpaid + ip mismatch must not credit wallet, got account count=%d", acctCount)
		}
	})

	t.Run("wallet recharge ip mismatch blocks credit and supports manual confirm", func(t *testing.T) {
		svc, db := setupPaymentServiceWalletTest(t)
		sqlDB, _ := db.DB()
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":1,"trade_no":"EPAY-RCH-1","out_trade_no":"RCH-MISMATCH-1","status":1,"clientip":"198.51.100.88"}`))
		}))
		defer srv.Close()

		ch := newChannel(srv.URL, true)
		if err := db.Create(ch).Error; err != nil {
			t.Fatal(err)
		}
		user := &userdomain.User{Email: "rch-mismatch@example.com", PasswordHash: "hash", Status: constants.UserStatusActive}
		if err := db.Create(user).Error; err != nil {
			t.Fatal(err)
		}

		rchPay := &paymentdomain.Payment{
			OrderID:         0,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(60)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  "RCH-MISMATCH-1",
		}
		if err := db.Create(rchPay).Error; err != nil {
			t.Fatal(err)
		}
		recharge := &walletdomain.RechargeOrder{
			RechargeNo:      "RCH-MISMATCH-1",
			UserID:          user.ID,
			PaymentID:       rchPay.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(60)),
			PayableAmount:   money.FromDecimal(decimal.NewFromInt(60)),
			Currency:        "CNY",
			Status:          constants.WalletRechargeStatusPending,
			ClientIP:        "203.0.113.10",
		}
		if err := db.Create(recharge).Error; err != nil {
			t.Fatal(err)
		}

		updated, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": recharge.RechargeNo,
			"trade_no":     "EPAY-RCH-1",
			"money":        "60.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey), nil)
		if err != nil {
			t.Fatalf("recharge mismatch callback failed: %v", err)
		}
		if updated.Status != constants.PaymentStatusSuccess || updated.ExceptionCode != constants.PaymentExceptionPayerIPMismatch {
			t.Fatalf("unexpected recharge payment: status=%s exception=%s", updated.Status, updated.ExceptionCode)
		}
		var refreshedRecharge walletdomain.RechargeOrder
		_ = db.First(&refreshedRecharge, recharge.ID).Error
		if refreshedRecharge.Status != constants.WalletRechargeStatusPending {
			t.Fatalf("recharge should stay pending, got %s", refreshedRecharge.Status)
		}

		// 管理员人工确认充值放行
		confirmed, err := svc.ManualConfirmWalletRecharge(ManualConfirmWalletRechargeInput{
			RechargeID: recharge.ID,
			PaymentID:  rchPay.ID,
			AdminID:    1,
			Remark:     "核实本人充值",
		})
		if err != nil {
			t.Fatalf("ManualConfirmWalletRecharge failed: %v", err)
		}
		if confirmed.ExceptionCode != "" {
			t.Fatalf("expected ExceptionCode cleared, got %s", confirmed.ExceptionCode)
		}
		_ = db.First(&refreshedRecharge, recharge.ID).Error
		if refreshedRecharge.Status != constants.WalletRechargeStatusSuccess {
			t.Fatalf("expected recharge success after manual confirm, got %s", refreshedRecharge.Status)
		}
		var acct walletdomain.Account
		if err := db.Where("user_id = ?", user.ID).First(&acct).Error; err != nil {
			t.Fatal(err)
		}
		if !acct.Balance.Decimal.Equal(decimal.NewFromInt(60)) {
			t.Fatalf("wallet balance = %s, want 60", acct.Balance.String())
		}
	})

	t.Run("missing clientip or order ip blocks fulfillment with specific reason_code", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			orderIP    string
			upstreamIP string
			wantReason string
		}{
			{name: "missing payer ip", orderIP: "203.0.113.10", upstreamIP: "", wantReason: payerIPCheckReasonPayerIPMissing},
			{name: "missing order ip", orderIP: "", upstreamIP: "203.0.113.10", wantReason: payerIPCheckReasonOrderIPMissing},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc, db := setupPaymentServiceWalletTest(t)
				sqlDB, _ := db.DB()
				sqlDB.SetMaxOpenConns(1)
				t.Cleanup(func() { _ = sqlDB.Close() })

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(fmt.Sprintf(`{"code":1,"trade_no":"EPAY-MISS-1","out_trade_no":"ORD-MISS-1","status":1,"clientip":"%s"}`, tc.upstreamIP)))
				}))
				defer srv.Close()

				ch := newChannel(srv.URL, true)
				_ = db.Create(ch).Error
				order := &orderdomain.Order{
					OrderNo:     "ORD-MISS-1",
					Status:      constants.OrderStatusPendingPayment,
					Currency:    "CNY",
					TotalAmount: money.FromDecimal(decimal.NewFromInt(15)),
					ClientIP:    tc.orderIP,
				}
				_ = db.Create(order).Error
				pay := &paymentdomain.Payment{
					OrderID:         order.ID,
					ChannelID:       ch.ID,
					ProviderType:    constants.PaymentProviderEpay,
					ChannelType:     constants.PaymentChannelTypeAlipay,
					InteractionMode: constants.PaymentInteractionRedirect,
					Amount:          money.FromDecimal(decimal.NewFromInt(15)),
					Currency:        "CNY",
					Status:          constants.PaymentStatusPending,
					GatewayOrderNo:  order.OrderNo,
				}
				_ = db.Create(pay).Error

				updated, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
					"pid":          merchantID,
					"out_trade_no": order.OrderNo,
					"trade_no":     "EPAY-MISS-1",
					"money":        "15.00",
					"trade_status": constants.EpayTradeStatusSuccess,
				}, merchantKey), nil)
				if err != nil {
					t.Fatalf("HandleSyncCallback failed: %v", err)
				}
				if updated.ExceptionCode != constants.PaymentExceptionPayerIPMismatch {
					t.Fatalf("exception_code = %s, want %s", updated.ExceptionCode, constants.PaymentExceptionPayerIPMismatch)
				}
				rawCheck, _ := updated.ProviderPayload["payer_ip_check"].(jsonmap.JSON)
				if rawCheck == nil {
					if m, ok := updated.ProviderPayload["payer_ip_check"].(map[string]interface{}); ok {
						rawCheck = jsonmap.JSON(m)
					}
				}
				if rawCheck == nil || rawCheck["reason_code"] != tc.wantReason {
					t.Fatalf("reason_code = %#v, want %s", rawCheck, tc.wantReason)
				}
			})
		}
	})

	t.Run("query failure or unpaid records payment and blocks fulfillment with query_failed", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			status int
			body   string
		}{
			{name: "http 502", status: http.StatusBadGateway, body: ""},
			{name: "not paid status 0", status: http.StatusOK, body: `{"code":1,"trade_no":"T1","out_trade_no":"ORD-RETRY-1","status":0,"clientip":"203.0.113.10"}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc, db := setupPaymentServiceWalletTest(t)
				sqlDB, _ := db.DB()
				sqlDB.SetMaxOpenConns(1)
				t.Cleanup(func() { _ = sqlDB.Close() })

				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				ch := newChannel(srv.URL, true)
				if err := db.Create(ch).Error; err != nil {
					t.Fatal(err)
				}
				order := &orderdomain.Order{
					OrderNo:     "ORD-RETRY-1",
					Status:      constants.OrderStatusPendingPayment,
					Currency:    "CNY",
					TotalAmount: money.FromDecimal(decimal.NewFromInt(12)),
					ClientIP:    "203.0.113.10",
				}
				if err := db.Create(order).Error; err != nil {
					t.Fatal(err)
				}
				pay := &paymentdomain.Payment{
					OrderID:         order.ID,
					ChannelID:       ch.ID,
					ProviderType:    constants.PaymentProviderEpay,
					ChannelType:     constants.PaymentChannelTypeAlipay,
					InteractionMode: constants.PaymentInteractionRedirect,
					Amount:          money.FromDecimal(decimal.NewFromInt(12)),
					Currency:        "CNY",
					Status:          constants.PaymentStatusPending,
					GatewayOrderNo:  order.OrderNo,
				}
				if err := db.Create(pay).Error; err != nil {
					t.Fatal(err)
				}

				updated, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
					"pid":          merchantID,
					"out_trade_no": order.OrderNo,
					"trade_no":     "T1",
					"money":        "12.00",
					"trade_status": constants.EpayTradeStatusSuccess,
				}, merchantKey), nil)
				if err != nil {
					t.Fatalf("expected payment recorded with query_failed instead of dropping, got err: %v", err)
				}
				if updated.Status != constants.PaymentStatusSuccess || updated.ExceptionCode != constants.PaymentExceptionPayerIPMismatch {
					t.Fatalf("unexpected payment state: status=%s exception=%s", updated.Status, updated.ExceptionCode)
				}
				rawCheck, _ := updated.ProviderPayload["payer_ip_check"].(jsonmap.JSON)
				if rawCheck == nil {
					if m, ok := updated.ProviderPayload["payer_ip_check"].(map[string]interface{}); ok {
						rawCheck = jsonmap.JSON(m)
					}
				}
				if rawCheck == nil || rawCheck["reason_code"] != payerIPCheckReasonQueryFailed || rawCheck["order_ip"] != "203.0.113.10" {
					t.Fatalf("unexpected payer_ip_check: %#v", rawCheck)
				}

				var refreshedOrder orderdomain.Order
				if err := db.First(&refreshedOrder, order.ID).Error; err != nil {
					t.Fatal(err)
				}
				if refreshedOrder.Status != constants.OrderStatusPendingPayment || refreshedOrder.PaidAt != nil {
					t.Fatalf("order status should remain pending_payment, got %s", refreshedOrder.Status)
				}

				confirmed, err := svc.ManualConfirmPayment(ManualConfirmPaymentInput{
					OrderID:   order.ID,
					PaymentID: pay.ID,
					AdminID:   1,
					Remark:    "上游不支持查单接口，人工确认放行",
				})
				if err != nil {
					t.Fatalf("ManualConfirmPayment failed: %v", err)
				}
				if confirmed.ExceptionCode != "" {
					t.Fatalf("expected ExceptionCode cleared, got %s", confirmed.ExceptionCode)
				}
			})
		}
	})

	t.Run("query money mismatch fails and callback amount mismatch skips outbound query", func(t *testing.T) {
		svc, db := setupPaymentServiceWalletTest(t)
		sqlDB, _ := db.DB()
		sqlDB.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = sqlDB.Close() })

		var queryCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			queryCalls.Add(1)
			_, _ = w.Write([]byte(`{"code":1,"trade_no":"T-AMT-1","out_trade_no":"ORD-AMT-1","status":1,"money":"1.00","clientip":"203.0.113.10"}`))
		}))
		defer srv.Close()

		ch := newChannel(srv.URL, true)
		if err := db.Create(ch).Error; err != nil {
			t.Fatal(err)
		}
		order := &orderdomain.Order{
			OrderNo:     "ORD-AMT-1",
			Status:      constants.OrderStatusPendingPayment,
			Currency:    "CNY",
			TotalAmount: money.FromDecimal(decimal.NewFromInt(20)),
			ClientIP:    "203.0.113.10",
		}
		if err := db.Create(order).Error; err != nil {
			t.Fatal(err)
		}
		pay := &paymentdomain.Payment{
			OrderID:         order.ID,
			ChannelID:       ch.ID,
			ProviderType:    constants.PaymentProviderEpay,
			ChannelType:     constants.PaymentChannelTypeAlipay,
			InteractionMode: constants.PaymentInteractionRedirect,
			Amount:          money.FromDecimal(decimal.NewFromInt(20)),
			Currency:        "CNY",
			Status:          constants.PaymentStatusPending,
			GatewayOrderNo:  order.OrderNo,
		}
		if err := db.Create(pay).Error; err != nil {
			t.Fatal(err)
		}

		// 1) 回调金额明显不符时不应发外网查单，直接拒绝
		if _, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": order.OrderNo,
			"trade_no":     "T-AMT-1",
			"money":        "1.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey), nil); !errors.Is(err, ErrPaymentAmountMismatch) {
			t.Fatalf("expected ErrPaymentAmountMismatch on callback mismatch, got %v", err)
		}
		if queryCalls.Load() != 0 {
			t.Fatalf("expected 0 outbound query calls when callback amount mismatches, got %d", queryCalls.Load())
		}

		// 2) 回调金额相符但查单返回金额不符时应拒绝
		if _, err := svc.HandleSyncCallback(ch, buildSignedEpayCallbackForm(map[string]string{
			"pid":          merchantID,
			"out_trade_no": order.OrderNo,
			"trade_no":     "T-AMT-1",
			"money":        "20.00",
			"trade_status": constants.EpayTradeStatusSuccess,
		}, merchantKey), nil); !errors.Is(err, ErrPaymentAmountMismatch) {
			t.Fatalf("expected ErrPaymentAmountMismatch on query money mismatch, got %v", err)
		}
		if queryCalls.Load() != 1 {
			t.Fatalf("expected 1 outbound query call, got %d", queryCalls.Load())
		}
	})
}
