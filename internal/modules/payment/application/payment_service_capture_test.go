package application

import (
	"context"
	"errors"
	"testing"
	"time"

	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"

	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/provider"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"gorm.io/gorm"
)

// recordingCapturer 捕获传入 ValidateConfig 的第二参数,用于回归测试。
type recordingCapturer struct {
	receivedMode string
}

func (r *recordingCapturer) Type() string { return "test_capturer" }

func (r *recordingCapturer) ValidateConfig(_ jsonmap.JSON, mode string) error {
	r.receivedMode = mode
	return errors.New("stop-test")
}

func (r *recordingCapturer) CreatePayment(_ context.Context, _ jsonmap.JSON, _ paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	return nil, errors.New("not-implemented")
}

func (r *recordingCapturer) QueryPayment(_ context.Context, _ jsonmap.JSON, _ string) (*paymentcontract.GatewayQueryResult, error) {
	return nil, errors.New("not-implemented")
}

// 防止重新引入 stripe/wechat capture 全部失败的回归:
// captureViaRegistry 必须把 channel.InteractionMode(而非 channel.ChannelType)
// 传给 Capturer.ValidateConfig,否则 stripe/wechat adapter 会判定 mode 非法。
func TestCaptureViaRegistry_PassesInteractionModeNotChannelType(t *testing.T) {
	cap := &recordingCapturer{}
	reg := provider.NewRegistry()
	reg.Register("test_provider", "test_channel", cap)

	svc := &PaymentService{paymentProviderRegistry: reg}

	channel := &paymentdomain.PaymentChannel{
		ID:              1,
		ProviderType:    "test_provider",
		ChannelType:     "test_channel",
		InteractionMode: constants.PaymentInteractionQR,
	}
	payment := &paymentdomain.Payment{
		ID:          1,
		ChannelID:   1,
		ProviderRef: "ref-123",
	}

	_, _ = svc.captureViaRegistry(CapturePaymentInput{}, payment, channel)

	if cap.receivedMode != channel.InteractionMode {
		t.Fatalf("ValidateConfig received mode=%q, want %q (channel.InteractionMode)",
			cap.receivedMode, channel.InteractionMode)
	}
	if cap.receivedMode == channel.ChannelType {
		t.Fatalf("regression: ValidateConfig received channel.ChannelType=%q", cap.receivedMode)
	}
}

// fakeTransferPoller 模拟按唯一金额匹配到账的网关（BinancePay）。
type fakeTransferPoller struct {
	payAmount     string
	seenActive    *[][]jsonmap.JSON
	matchRef      string
	seenCandidate *[]paymentcontract.GatewayTransferCandidate
}

func (p fakeTransferPoller) Type() string { return constants.PaymentProviderBinancePay + ":" }

func (p fakeTransferPoller) ValidateConfig(jsonmap.JSON, string) error { return nil }

func (p fakeTransferPoller) CreatePayment(_ context.Context, _ jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	if p.seenActive != nil {
		*p.seenActive = append(*p.seenActive, input.ActiveTransferPayloads)
	}
	return &paymentcontract.GatewayCreateResult{
		Payload: jsonmap.JSON{"pay_amount": p.payAmount, "pay_currency": "CNY"},
	}, nil
}

func (p fakeTransferPoller) TransferMatchGrace() time.Duration { return 30 * time.Minute }

func (p fakeTransferPoller) TransferMatchKey(payload jsonmap.JSON) string {
	return fakeTransferMatchKey(payload)
}

func fakeTransferMatchKey(payload jsonmap.JSON) string {
	amount, _ := payload["pay_amount"].(string)
	if amount == "" {
		return ""
	}
	currency, _ := payload["pay_currency"].(string)
	return currency + ":" + amount
}

func (p fakeTransferPoller) MatchTransfers(_ context.Context, _ jsonmap.JSON, candidates []paymentcontract.GatewayTransferCandidate, now time.Time) ([]paymentcontract.GatewayTransferMatch, error) {
	if p.seenCandidate != nil {
		*p.seenCandidate = append(*p.seenCandidate, candidates...)
	}
	var matches []paymentcontract.GatewayTransferMatch
	for _, cand := range candidates {
		if cand.Payload["pay_amount"] == p.payAmount {
			paidAt := now.Add(-time.Minute)
			matches = append(matches, paymentcontract.GatewayTransferMatch{
				PaymentID:   cand.PaymentID,
				TransferRef: p.matchRef,
				PaidAt:      &paidAt,
				Payload:     jsonmap.JSON{"actual_amount": p.payAmount},
			})
		}
	}
	return matches, nil
}

func setupTransferPollFixture(t *testing.T, poller fakeTransferPoller) (*PaymentService, *gorm.DB, *orderdomain.Order, *paymentdomain.PaymentChannel) {
	t.Helper()
	svc, db := setupPaymentServiceWalletTest(t)
	channel, order := createFeePolicyOrderFixture(t, db, "Binance Pay", "DJ-BINANCE-POLL")
	if err := db.Model(channel).Updates(map[string]interface{}{
		"provider_type": constants.PaymentProviderBinancePay,
		"channel_type":  constants.PaymentChannelTypeBinancePay,
		"fee_rate":      "0",
		"fixed_fee":     "0",
	}).Error; err != nil {
		t.Fatalf("update channel failed: %v", err)
	}
	channel.ProviderType = constants.PaymentProviderBinancePay
	channel.ChannelType = constants.PaymentChannelTypeBinancePay
	registerTestGateway(t, svc, constants.PaymentProviderBinancePay, "", poller)
	return svc, db, order, channel
}

func TestPollTransferPaymentsConfirmsMatchedPayment(t *testing.T) {
	var active [][]jsonmap.JSON
	var candidates []paymentcontract.GatewayTransferCandidate
	svc, db, order, channel := setupTransferPollFixture(t, fakeTransferPoller{
		payAmount: "100.0037", seenActive: &active, matchRef: "287000000000000001", seenCandidate: &candidates,
	})

	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil || result.Payment == nil {
		t.Fatalf("create payment failed: result=%+v err=%v", result, err)
	}
	if len(active) != 1 || len(active[0]) != 0 {
		t.Fatalf("first payment should see no active transfer payloads, got %+v", active)
	}

	if got := svc.PollTransferPayments(context.Background()); got != 1 {
		t.Fatalf("PollTransferPayments confirmed %d, want 1", got)
	}
	if len(candidates) != 1 || candidates[0].PaymentID != result.Payment.ID {
		t.Fatalf("unexpected candidates %+v", candidates)
	}

	var payment paymentdomain.Payment
	if err := db.First(&payment, result.Payment.ID).Error; err != nil {
		t.Fatalf("reload payment failed: %v", err)
	}
	if payment.Status != constants.PaymentStatusSuccess || payment.ProviderRef != "287000000000000001" || payment.PaidAt == nil {
		t.Fatalf("payment not confirmed: status=%s ref=%s paid_at=%v", payment.Status, payment.ProviderRef, payment.PaidAt)
	}
	if _, ok := payment.ProviderPayload["transfer_match"]; !ok {
		t.Fatalf("transfer match payload missing: %+v", payment.ProviderPayload)
	}
	var stored orderdomain.Order
	if err := db.First(&stored, order.ID).Error; err != nil {
		t.Fatalf("reload order failed: %v", err)
	}
	if stored.Status != constants.OrderStatusPaid {
		t.Fatalf("order status = %s, want paid", stored.Status)
	}

	// 已成功的支付不再是候选，再次轮询不会重复确认。
	candidates = nil
	if got := svc.PollTransferPayments(context.Background()); got != 0 || len(candidates) != 0 {
		t.Fatalf("second poll confirmed=%d candidates=%+v", got, candidates)
	}
}

func TestPollTransferPaymentsSkipsTransferAlreadyUsed(t *testing.T) {
	svc, db, order, channel := setupTransferPollFixture(t, fakeTransferPoller{payAmount: "100.0037", matchRef: "287000000000000009"})
	now := time.Now()
	used := &paymentdomain.Payment{
		OrderID: 0, ChannelID: channel.ID, ProviderType: constants.PaymentProviderBinancePay,
		ChannelType: constants.PaymentChannelTypeBinancePay, InteractionMode: constants.PaymentInteractionQR,
		Currency: "CNY", Status: constants.PaymentStatusSuccess, ProviderRef: "287000000000000009",
		CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
	}
	if err := db.Create(used).Error; err != nil {
		t.Fatalf("create used payment failed: %v", err)
	}

	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil || result.Payment == nil {
		t.Fatalf("create payment failed: result=%+v err=%v", result, err)
	}
	if got := svc.PollTransferPayments(context.Background()); got != 0 {
		t.Fatalf("transfer already used must not confirm another payment, confirmed %d", got)
	}
	var payment paymentdomain.Payment
	if err := db.First(&payment, result.Payment.ID).Error; err != nil {
		t.Fatalf("reload payment failed: %v", err)
	}
	if payment.Status != constants.PaymentStatusPending {
		t.Fatalf("payment status = %s, want pending", payment.Status)
	}
}

func TestCreateTransferPaymentPassesActivePayloads(t *testing.T) {
	var active [][]jsonmap.JSON
	svc, db, order, channel := setupTransferPollFixture(t, fakeTransferPoller{payAmount: "100.0037", seenActive: &active})
	now := time.Now()
	expiredLongAgo := now.Add(-2 * time.Hour)
	expiredRecently := now.Add(-5 * time.Minute)
	for _, p := range []*paymentdomain.Payment{
		{Status: constants.PaymentStatusPending, ProviderPayload: jsonmap.JSON{"pay_amount": "100.0001"}},
		{Status: constants.PaymentStatusExpired, ExpiredAt: &expiredRecently, ProviderPayload: jsonmap.JSON{"pay_amount": "100.0002"}},
		{Status: constants.PaymentStatusExpired, ExpiredAt: &expiredLongAgo, ProviderPayload: jsonmap.JSON{"pay_amount": "100.0003"}},
		{Status: constants.PaymentStatusSuccess, ProviderPayload: jsonmap.JSON{"pay_amount": "100.0004"}},
	} {
		p.ChannelID = channel.ID
		p.ProviderType = constants.PaymentProviderBinancePay
		p.ChannelType = constants.PaymentChannelTypeBinancePay
		p.InteractionMode = constants.PaymentInteractionQR
		p.Currency = "CNY"
		p.CreatedAt = now.Add(-3 * time.Hour)
		p.UpdatedAt = p.CreatedAt
		if err := db.Create(p).Error; err != nil {
			t.Fatalf("create payment failed: %v", err)
		}
	}

	if _, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()}); err != nil {
		t.Fatalf("create payment failed: %v", err)
	}
	if len(active) != 1 {
		t.Fatalf("CreatePayment calls = %d", len(active))
	}
	got := map[string]bool{}
	for _, payload := range active[0] {
		got[payload["pay_amount"].(string)] = true
	}
	if len(got) != 2 || !got["100.0001"] || !got["100.0002"] {
		t.Fatalf("active payloads = %+v, want pending + recently expired only", got)
	}
}

// sequenceTransferPoller 依次返回预设的付款金额，onCreate 可在返回前模拟并发请求抢先提交。
type sequenceTransferPoller struct {
	fakeTransferPoller
	amounts  []string
	calls    *int
	actives  *[][]jsonmap.JSON
	onCreate func(call int)
}

func (p sequenceTransferPoller) CreatePayment(_ context.Context, _ jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	*p.calls++
	call := *p.calls
	if p.actives != nil {
		*p.actives = append(*p.actives, input.ActiveTransferPayloads)
	}
	if p.onCreate != nil {
		p.onCreate(call)
	}
	amount := p.amounts[len(p.amounts)-1]
	if call <= len(p.amounts) {
		amount = p.amounts[call-1]
	}
	return &paymentcontract.GatewayCreateResult{
		Payload: jsonmap.JSON{"pay_amount": amount, "pay_currency": "CNY"},
	}, nil
}

func insertPendingTransferPayment(t *testing.T, db *gorm.DB, channelID uint, payAmount string) *paymentdomain.Payment {
	t.Helper()
	now := time.Now()
	expiresAt := now.Add(15 * time.Minute)
	payment := &paymentdomain.Payment{
		ChannelID: channelID, ProviderType: constants.PaymentProviderBinancePay,
		ChannelType: constants.PaymentChannelTypeBinancePay, InteractionMode: constants.PaymentInteractionQR,
		Currency: "CNY", Status: constants.PaymentStatusPending, ExpiredAt: &expiresAt,
		ProviderPayload: jsonmap.JSON{"pay_amount": payAmount, "pay_currency": "CNY"},
		CreatedAt:       now, UpdatedAt: now,
	}
	if err := db.Create(payment).Error; err != nil {
		t.Fatalf("create pending transfer payment failed: %v", err)
	}
	return payment
}

// 读取候选金额后、写入前，另一笔并发建单抢先提交了相同金额：写入事务内复检应发现冲突并重新分配。
func TestCreateTransferPaymentReallocatesWhenConcurrentPaymentTakesAmount(t *testing.T) {
	calls := 0
	var actives [][]jsonmap.JSON
	var db *gorm.DB
	var channelID uint
	poller := sequenceTransferPoller{
		amounts: []string{"100.0011", "100.0022"},
		calls:   &calls,
		actives: &actives,
		onCreate: func(call int) {
			if call == 1 {
				insertPendingTransferPayment(t, db, channelID, "100.0011")
			}
		},
	}
	svc, fixtureDB, order, channel := setupTransferPollFixture(t, fakeTransferPoller{})
	db, channelID = fixtureDB, channel.ID
	registerTestGateway(t, svc, constants.PaymentProviderBinancePay, "", poller)

	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil || result.Payment == nil {
		t.Fatalf("create payment failed: result=%+v err=%v", result, err)
	}
	if calls != 2 {
		t.Fatalf("CreatePayment calls = %d, want 2 (reallocate once after conflict)", calls)
	}
	if len(actives) != 2 || len(actives[0]) != 0 || len(actives[1]) != 1 || actives[1][0]["pay_amount"] != "100.0011" {
		t.Fatalf("retry should see the concurrent payment amount, got %+v", actives)
	}
	var stored paymentdomain.Payment
	if err := db.First(&stored, result.Payment.ID).Error; err != nil {
		t.Fatalf("reload payment failed: %v", err)
	}
	if stored.Status != constants.PaymentStatusPending || stored.ProviderPayload["pay_amount"] != "100.0022" {
		t.Fatalf("payment should be pending with reallocated amount, got status=%s payload=%+v", stored.Status, stored.ProviderPayload)
	}
}

// 冲突持续存在时最多重试 transferAllocMaxAttempts 次，然后建单失败，绝不写入重复金额。
func TestCreateTransferPaymentFailsAfterRepeatedConflicts(t *testing.T) {
	calls := 0
	svc, db, order, channel := setupTransferPollFixture(t, fakeTransferPoller{})
	insertPendingTransferPayment(t, db, channel.ID, "100.0011")
	registerTestGateway(t, svc, constants.PaymentProviderBinancePay, "", sequenceTransferPoller{amounts: []string{"100.0011"}, calls: &calls})

	_, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err == nil {
		t.Fatal("expected create payment to fail when the unique amount keeps conflicting")
	}
	if calls != transferAllocMaxAttempts {
		t.Fatalf("CreatePayment calls = %d, want %d", calls, transferAllocMaxAttempts)
	}
	var count int64
	if err := db.Model(&paymentdomain.Payment{}).
		Where("channel_id = ? AND status = ?", channel.ID, constants.PaymentStatusPending).
		Count(&count).Error; err != nil {
		t.Fatalf("count pending payments failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("pending payments = %d, want only the original one", count)
	}
}

// 冲突检测只针对同一渠道：其他渠道的相同金额不影响分配。
func TestCreateTransferPaymentIgnoresSameAmountOnOtherChannels(t *testing.T) {
	svc, db, order, channel := setupTransferPollFixture(t, fakeTransferPoller{payAmount: "100.0011"})
	other, _ := createFeePolicyOrderFixture(t, db, "Binance Pay 2", "DJ-BINANCE-OTHER")
	insertPendingTransferPayment(t, db, other.ID, "100.0011")

	result, err := svc.CreatePayment(CreatePaymentInput{OrderID: order.ID, ChannelID: channel.ID, Context: context.Background()})
	if err != nil || result.Payment == nil {
		t.Fatalf("same amount on another channel must not conflict: result=%+v err=%v", result, err)
	}
}
