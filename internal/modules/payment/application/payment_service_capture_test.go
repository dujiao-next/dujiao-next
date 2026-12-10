package application

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"

	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/provider"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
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

func setupTransferPollFixture(t *testing.T, poller paymentcontract.GatewayProvider) (*PaymentService, *gorm.DB, *orderdomain.Order, *paymentdomain.PaymentChannel) {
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

// sequentialFakePoller 模拟按 ActiveTransferPayloads 顺序分配唯一尾数，用于测试并发与冲突重试。
type sequentialFakePoller struct {
	mu    sync.Mutex
	calls int
}

func (p *sequentialFakePoller) Type() string { return constants.PaymentProviderBinancePay + ":" }

func (p *sequentialFakePoller) ValidateConfig(jsonmap.JSON, string) error { return nil }

func (p *sequentialFakePoller) TransferMatchGrace() time.Duration { return 30 * time.Minute }

func (p *sequentialFakePoller) MatchTransfers(context.Context, jsonmap.JSON, []paymentcontract.GatewayTransferCandidate, time.Time) ([]paymentcontract.GatewayTransferMatch, error) {
	return nil, nil
}

func (p *sequentialFakePoller) CreatePayment(_ context.Context, _ jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	used := map[string]bool{}
	for _, item := range input.ActiveTransferPayloads {
		if v, ok := item["pay_amount"].(string); ok {
			used[v] = true
		}
	}
	for k := 1; k <= 99; k++ {
		cand := fmt.Sprintf("100.%04d", k)
		if !used[cand] {
			return &paymentcontract.GatewayCreateResult{
				Payload: jsonmap.JSON{"pay_amount": cand, "pay_currency": "USDT"},
			}, nil
		}
	}
	return nil, paymentcontract.ErrGatewayRequestFailed
}

func TestCreateTransferPaymentConcurrentAllocatesDistinctAmounts(t *testing.T) {
	poller := &sequentialFakePoller{}
	svc, db, firstOrder, channel := setupTransferPollFixture(t, poller)
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}

	const workers = 6
	orders := make([]*orderdomain.Order, workers)
	orders[0] = firstOrder
	for i := 1; i < workers; i++ {
		o := &orderdomain.Order{
			OrderNo:     fmt.Sprintf("DJ-CONC-%d", i),
			UserID:      firstOrder.UserID,
			Status:      constants.OrderStatusPendingPayment,
			Currency:    firstOrder.Currency,
			TotalAmount: firstOrder.TotalAmount,
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
		}
		if err := db.Create(o).Error; err != nil {
			t.Fatalf("create order %d failed: %v", i, err)
		}
		orders[i] = o
	}

	results := make([]*CreatePaymentResult, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = svc.CreatePayment(CreatePaymentInput{
				OrderID:   orders[idx].ID,
				ChannelID: channel.ID,
				Context:   context.Background(),
			})
		}(i)
	}
	close(start)
	wg.Wait()

	seen := map[string]bool{}
	for i := 0; i < workers; i++ {
		if errs[i] != nil || results[i] == nil || results[i].Payment == nil {
			t.Fatalf("worker %d failed: res=%+v err=%v", i, results[i], errs[i])
		}
		amt := results[i].Payment.ProviderPayload["pay_amount"].(string)
		if seen[amt] {
			t.Fatalf("duplicate pay_amount allocated under concurrency: %s", amt)
		}
		seen[amt] = true
	}
}

// raceConflictPoller 第一次调用故意返回已被占用的金额，触发事务内复检冲突并验证重试恢复。
type raceConflictPoller struct {
	db        *gorm.DB
	channelID uint
	calls     int
}

func (p *raceConflictPoller) Type() string { return constants.PaymentProviderBinancePay + ":" }

func (p *raceConflictPoller) ValidateConfig(jsonmap.JSON, string) error { return nil }

func (p *raceConflictPoller) TransferMatchGrace() time.Duration { return 30 * time.Minute }

func (p *raceConflictPoller) MatchTransfers(context.Context, jsonmap.JSON, []paymentcontract.GatewayTransferCandidate, time.Time) ([]paymentcontract.GatewayTransferMatch, error) {
	return nil, nil
}

func (p *raceConflictPoller) CreatePayment(_ context.Context, _ jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	p.calls++
	if p.calls == 1 {
		// 模拟并发实例在读取与提交窗口之间写入了相同金额 100.0001。
		other := &paymentdomain.Payment{
			OrderID: 99999, ChannelID: p.channelID, ProviderType: constants.PaymentProviderBinancePay,
			ChannelType: constants.PaymentChannelTypeBinancePay, InteractionMode: constants.PaymentInteractionQR,
			Currency: "USDT", Amount: money.FromDecimal(decimal.NewFromInt(100)), Status: constants.PaymentStatusPending,
			ProviderPayload: jsonmap.JSON{"pay_amount": "100.0001", "pay_currency": "USDT"},
			CreatedAt:       time.Now(), UpdatedAt: time.Now(),
		}
		if err := p.db.Create(other).Error; err != nil {
			return nil, err
		}
		return &paymentcontract.GatewayCreateResult{
			Payload:      jsonmap.JSON{"pay_amount": "100.0001", "pay_currency": "USDT"},
			AmountSent:   "100.00",
			CurrencySent: "USDT",
		}, nil
	}
	for _, item := range input.ActiveTransferPayloads {
		if item["pay_amount"] == "100.0001" {
			return &paymentcontract.GatewayCreateResult{
				Payload:      jsonmap.JSON{"pay_amount": "100.0002", "pay_currency": "USDT"},
				AmountSent:   "100.00",
				CurrencySent: "USDT",
			}, nil
		}
	}
	return nil, errors.New("expected 100.0001 in active payloads on retry")
}

func TestApplyProviderPaymentRetriesOnTransferAmountConflict(t *testing.T) {
	poller := &raceConflictPoller{}
	svc, db, order, channel := setupTransferPollFixture(t, poller)
	poller.db = db
	poller.channelID = channel.ID

	res, err := svc.CreatePayment(CreatePaymentInput{
		OrderID:   order.ID,
		ChannelID: channel.ID,
		Context:   context.Background(),
	})
	if err != nil || res == nil || res.Payment == nil {
		t.Fatalf("CreatePayment failed: res=%+v err=%v", res, err)
	}
	if poller.calls != 2 {
		t.Fatalf("expected 2 CreatePayment calls after conflict retry, got %d", poller.calls)
	}
	if got := res.Payment.ProviderPayload["pay_amount"]; got != "100.0002" {
		t.Fatalf("pay_amount = %v, want 100.0002", got)
	}
}
