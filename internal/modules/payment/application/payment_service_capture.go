package application

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/logger"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	orderapp "github.com/dujiao-next/internal/modules/order/application"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
	walletdomain "github.com/dujiao-next/internal/modules/wallet/domain"

	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// CapturePaymentInput 捕获支付输入。
type CapturePaymentInput struct {
	PaymentID uint
	Context   context.Context
}

func (s *PaymentService) CapturePayment(input CapturePaymentInput) (*paymentdomain.Payment, error) {
	if input.PaymentID == 0 {
		return nil, ErrPaymentInvalid
	}
	payment, err := s.paymentRepo.GetByID(input.PaymentID)
	if err != nil {
		return nil, ErrPaymentUpdateFailed
	}
	if payment == nil {
		return nil, ErrPaymentNotFound
	}
	if payment.Status == constants.PaymentStatusSuccess {
		return payment, nil
	}

	channel, err := s.channelRepo.GetByID(payment.ChannelID)
	if err != nil {
		return nil, ErrPaymentUpdateFailed
	}
	if channel == nil {
		return nil, ErrPaymentChannelNotFound
	}

	providerType := strings.ToLower(strings.TrimSpace(channel.ProviderType))
	if providerType != constants.PaymentProviderOfficial {
		return nil, ErrPaymentProviderNotSupported
	}
	if strings.TrimSpace(payment.ProviderRef) == "" {
		return nil, ErrPaymentInvalid
	}

	// 统一通过 Registry 路由。Registry.Lookup 会返回 channel 对应的 adapter,
	// 如果 adapter 不实现 Capturer,type assertion 失败,返回 ErrPaymentProviderNotSupported。
	// 因此无需在此显式检查 channel 是否支持 capture。
	return s.captureViaRegistry(input, payment, channel)
}

// captureViaRegistry 通过 PaymentProviderRegistry 路由调用 QueryPayment。
// stripe + paypal + wechat 实现了 paymentcontract.GatewayCapturer 接口,其它 channel
// (alipay / epay / epusdt / bepusdt / tokenpay / okpay) 仅实现 webhook 回调,
// type assertion 失败时返回 ErrPaymentProviderNotSupported。
func (s *PaymentService) captureViaRegistry(input CapturePaymentInput, payment *paymentdomain.Payment, channel *paymentdomain.PaymentChannel) (*paymentdomain.Payment, error) {
	logger.Infow("payment_capture_via_registry",
		"payment_id", payment.ID,
		"provider_type", channel.ProviderType,
		"channel_type", channel.ChannelType,
	)
	if s.paymentProviderRegistry == nil {
		return nil, ErrPaymentProviderNotSupported
	}
	p, ok := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
	if !ok {
		return nil, ErrPaymentProviderNotSupported
	}
	capturer, ok := p.(paymentcontract.GatewayCapturer)
	if !ok {
		logger.Warnw("payment_provider_capture_not_implemented",
			"provider_type", channel.ProviderType,
			"channel_type", channel.ChannelType,
		)
		return nil, ErrPaymentProviderNotSupported
	}

	// 第二参数是 interactionMode,不是 channelType。stripe/wechat adapter
	// 会拒绝任何非法 mode,传 channelType 会导致  一律 ErrConfigInvalid。
	if err := capturer.ValidateConfig(channel.ConfigJSON, channel.InteractionMode); err != nil {
		return nil, mapProviderErrorToService(err)
	}

	ctx, cancel := detachOutboundRequestContext(input.Context)
	defer cancel()

	queryResult, err := capturer.QueryPayment(ctx, channel.ConfigJSON, payment.ProviderRef)
	if err != nil {
		return nil, mapProviderErrorToService(err)
	}

	payload := jsonmap.JSON{}
	if queryResult.Payload != nil {
		payload = queryResult.Payload
	}
	status := strings.TrimSpace(queryResult.Status)
	if status == "" {
		status = constants.PaymentStatusPending
	}

	callbackInput := PaymentCallbackInput{
		PaymentID:   payment.ID,
		ChannelID:   channel.ID,
		Status:      status,
		ProviderRef: pickFirstNonEmpty(queryResult.ProviderRef, payment.ProviderRef),
		Amount:      queryResult.Amount,
		Currency:    strings.ToUpper(strings.TrimSpace(queryResult.Currency)),
		PaidAt:      queryResult.PaidAt,
		Payload:     payload,
	}
	return s.HandleCallback(callbackInput)
}

// mapProviderErrorToService 把 provider.ErrXxx 转换为 service 层的 ErrPaymentXxx。
func mapProviderErrorToService(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, paymentcontract.ErrGatewayConfigInvalid):
		return fmt.Errorf("%w: %v", ErrPaymentChannelConfigInvalid, err)
	case errors.Is(err, paymentcontract.ErrGatewayRequestFailed), errors.Is(err, paymentcontract.ErrGatewayAuthFailed):
		return fmt.Errorf("%w: %v", ErrPaymentGatewayRequestFailed, err)
	case errors.Is(err, paymentcontract.ErrGatewayResponseInvalid), errors.Is(err, paymentcontract.ErrGatewaySignatureInvalid):
		return fmt.Errorf("%w: %v", ErrPaymentGatewayResponseInvalid, err)
	case errors.Is(err, paymentcontract.ErrGatewayUnsupportedChannel), errors.Is(err, paymentcontract.ErrGatewayProviderNotFound):
		return ErrPaymentProviderNotSupported
	default:
		return fmt.Errorf("%w: %v", ErrPaymentGatewayRequestFailed, err)
	}
}

// ManualConfirmPaymentInput 后台人工确认支付输入。
type ManualConfirmPaymentInput struct {
	OrderID     uint
	PaymentID   uint // 必填：明确要确认的那一条支付记录
	AdminID     uint
	ProviderRef string // 第三方支付流水号 / 链上交易 Hash（可选）
	Remark      string
}

// ManualConfirmPayment 管理员在支付渠道侧核实到账后，手动把订单恢复为已支付并继续履约。
//
// 它复用支付回调的事务路径（金额/币种校验、库存消耗、分销利润入账），
// 提交后同样触发自动发货、邮件、通知、采购等后续流程，不是简单改订单状态。
// 订单已被超时取消时，会在同一事务内重开订单并重新占用自动发货卡密，库存不足则整体回滚。
func (s *PaymentService) ManualConfirmPayment(input ManualConfirmPaymentInput) (*paymentdomain.Payment, error) {
	if input.OrderID == 0 || input.AdminID == 0 || input.PaymentID == 0 {
		return nil, ErrPaymentInvalid
	}
	order, err := s.orderRepo.GetByID(input.OrderID)
	if err != nil {
		return nil, orderapp.ErrOrderFetchFailed
	}
	if order == nil {
		return nil, orderapp.ErrOrderNotFound
	}
	if order.ParentID != nil || order.PaidAt != nil ||
		(order.Status != constants.OrderStatusPendingPayment && order.Status != constants.OrderStatusCanceled) {
		return nil, orderapp.ErrOrderStatusInvalid
	}

	payment, err := s.loadManualConfirmPayment(order.ID, input.PaymentID)
	if err != nil {
		return nil, err
	}

	ref := strings.TrimSpace(input.ProviderRef)
	callbackRef := ""
	if strings.TrimSpace(payment.ProviderRef) == "" {
		callbackRef = ref
	}
	now := time.Now()
	return s.HandleCallback(PaymentCallbackInput{
		PaymentID:   payment.ID,
		OrderNo:     order.OrderNo,
		ChannelID:   payment.ChannelID,
		Status:      constants.PaymentStatusSuccess,
		ProviderRef: callbackRef,
		Amount:      payment.Amount,
		Currency:    payment.Currency,
		Payload: jsonmap.JSON{
			"manual_confirm": jsonmap.JSON{
				"admin_id":                input.AdminID,
				"remark":                  strings.TrimSpace(input.Remark),
				"provider_ref":            ref,
				"previous_order_status":   order.Status,
				"previous_payment_status": payment.Status,
				"confirmed_at":            now.Format(time.RFC3339),
			},
		},
		manualConfirm: true,
	})
}

// loadManualConfirmPayment 取出管理员明确指定要确认的支付记录：必须属于该订单。
// 异常码为 underpaid_payment_succeeded 的记录，款项已转入用户余额，不能再拿来履约，否则会重复给付。
func (s *PaymentService) loadManualConfirmPayment(orderID, paymentID uint) (*paymentdomain.Payment, error) {
	payment, err := s.paymentRepo.GetByID(paymentID)
	if err != nil {
		return nil, ErrPaymentUpdateFailed
	}
	if payment == nil {
		return nil, ErrPaymentNotFound
	}
	if payment.OrderID != orderID {
		return nil, ErrPaymentInvalid
	}
	if payment.ExceptionCode == constants.PaymentExceptionUnderpaidSucceeded {
		return nil, ErrPaymentUnderpaidCredited
	}
	return payment, nil
}

// GetWalletRechargeDetail 根据充值单 ID 查询充值单及其关联的支付记录。
// 充值单不存在时返回 ErrRechargeNotFound；关联支付查询失败时保留充值单并返回错误。
func (s *PaymentService) GetWalletRechargeDetail(id uint) (*walletdomain.RechargeOrder, *paymentdomain.Payment, error) {
	recharge, err := s.walletRepo.GetRechargeOrderByID(id)
	if err != nil {
		return nil, nil, ErrPaymentUpdateFailed
	}
	if recharge == nil {
		return nil, nil, walletcontract.ErrRechargeNotFound
	}
	payment, err := s.GetPayment(recharge.PaymentID)
	return recharge, payment, err
}

// ManualConfirmWalletRechargeInput 管理端人工确认充值支付的输入。
type ManualConfirmWalletRechargeInput struct {
	RechargeID  uint
	PaymentID   uint
	AdminID     uint
	ProviderRef string
	Remark      string
}

// ManualConfirmWalletRecharge 在管理员核实渠道到账后，人工确认充值支付并将充值金额计入用户钱包。
func (s *PaymentService) ManualConfirmWalletRecharge(input ManualConfirmWalletRechargeInput) (*paymentdomain.Payment, error) {
	if input.RechargeID == 0 || input.AdminID == 0 || input.PaymentID == 0 {
		return nil, ErrPaymentInvalid
	}
	recharge, payment, err := s.GetWalletRechargeDetail(input.RechargeID)
	if err != nil {
		return nil, err
	}
	if payment == nil || payment.OrderID != 0 || payment.ID != input.PaymentID {
		return nil, ErrPaymentInvalid
	}
	ref := strings.TrimSpace(input.ProviderRef)
	callbackRef := ""
	if strings.TrimSpace(payment.ProviderRef) == "" {
		callbackRef = ref
	}
	return s.HandleCallback(PaymentCallbackInput{
		PaymentID: payment.ID, ChannelID: payment.ChannelID, OrderNo: recharge.RechargeNo,
		ProviderRef: callbackRef, Status: constants.PaymentStatusSuccess, Amount: payment.Amount, Currency: payment.Currency,
		Payload:       jsonmap.JSON{"manual_confirm": jsonmap.JSON{"admin_id": input.AdminID, "remark": strings.TrimSpace(input.Remark), "provider_ref": ref, "confirmed_at": time.Now().Format(time.RFC3339)}},
		manualConfirm: true,
	})
}

// GetWalletRechargeRefundFeeSnapshot 查询充值退款可冲回的商家承担渠道手续费快照。
// 仅返回与充值单币种一致、无支付异常的成功在线支付；客户承担的手续费不属于商家成本。
func (s *PaymentService) GetWalletRechargeRefundFeeSnapshot(id uint) (walletcontract.RechargeRefundFeeSnapshot, error) {
	recharge, payment, err := s.GetWalletRechargeDetail(id)
	if err != nil {
		return walletcontract.RechargeRefundFeeSnapshot{}, err
	}
	if payment != nil && payment.Status == constants.PaymentStatusSuccess &&
		payment.ProviderType != constants.PaymentProviderWallet && payment.FeePolicy == constants.PaymentFeePolicyMerchantAbsorbed &&
		strings.TrimSpace(payment.ExceptionCode) == "" && strings.EqualFold(payment.Currency, recharge.Currency) {
		return walletcontract.RechargeRefundFeeSnapshot{PaymentAmount: payment.Amount, PaymentFee: payment.FeeAmount}, nil
	}
	return walletcontract.RechargeRefundFeeSnapshot{}, nil
}

// transferPollLookback 限定候选支付的创建时间范围；超过该时长仍未到账的支付不再自动匹配。
const transferPollLookback = 48 * time.Hour

// transferPollProviders 是通过主动拉取收款流水确认到账的 provider_type。
var transferPollProviders = []string{constants.PaymentProviderBinancePay}

const maxTransferAllocAttempts = 5

var errTransferAmountConflict = errors.New("transfer pay amount conflict")

func (s *PaymentService) lockTransferAlloc(channelID uint) func() {
	if s == nil || channelID == 0 {
		return func() {}
	}
	val, _ := s.transferAllocMu.LoadOrStore(channelID, &sync.Mutex{})
	mu := val.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// applyTransferProviderPayment 为 GatewayTransferPoller 串行分配唯一付款金额，并在事务内复检冲突后重试。
func (s *PaymentService) applyTransferProviderPayment(
	gatewayCtx context.Context,
	poller paymentcontract.GatewayTransferPoller,
	channel *paymentdomain.PaymentChannel,
	payment *paymentdomain.Payment,
	providerOrderNo string,
	baseInput paymentcontract.GatewayCreateInput,
	log *zap.SugaredLogger,
) error {
	unlock := s.lockTransferAlloc(channel.ID)
	defer unlock()

	basePayment := *payment
	basePayload := maps.Clone(payment.ProviderPayload)

	for attemptIdx := 0; attemptIdx < maxTransferAllocAttempts; attemptIdx++ {
		attempt := basePayment
		if basePayload != nil {
			attempt.ProviderPayload = maps.Clone(basePayload)
		}

		payloads, listErr := s.activeTransferPayloads(channel, poller, attempt.ID)
		if listErr != nil {
			return ErrPaymentUpdateFailed
		}
		createInput := baseInput
		createInput.ActiveTransferPayloads = payloads

		result, callErr := poller.CreatePayment(gatewayCtx, channel.ConfigJSON, createInput)
		if callErr != nil {
			return mapProviderErrorToService(callErr)
		}

		attempt.PayURL = strings.TrimSpace(result.RedirectURL)
		attempt.QRCode = strings.TrimSpace(result.QRCodeURL)
		if result.ProviderRef != "" {
			attempt.ProviderRef = result.ProviderRef
		}
		if attempt.ProviderRef == "" {
			attempt.ProviderRef = providerOrderNo
		}
		if result.Payload != nil {
			attempt.ProviderPayload = result.Payload
		}
		if displayChannelType := strings.TrimSpace(result.DisplayChannelType); displayChannelType != "" {
			if attempt.ProviderPayload == nil {
				attempt.ProviderPayload = jsonmap.JSON{}
			}
			attempt.ProviderPayload["display_channel_type"] = displayChannelType
		}
		if strings.TrimSpace(result.CurrencySent) != "" {
			attempt.Currency = result.CurrencySent
		}
		if strings.TrimSpace(result.AmountSent) != "" {
			if d, parseErr := decimal.NewFromString(result.AmountSent); parseErr == nil {
				attempt.Amount = money.Amount{Decimal: d}
			}
		}
		attempt.Status = constants.PaymentStatusPending
		attempt.UpdatedAt = time.Now()

		txErr := s.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
			if _, lockErr := tx.PaymentChannels().GetByIDForUpdate(channel.ID); lockErr != nil {
				return ErrPaymentUpdateFailed
			}
			current, getErr := tx.Payments().GetByIDForUpdate(attempt.ID)
			if getErr != nil {
				return ErrPaymentUpdateFailed
			}
			if current == nil || current.Status != constants.PaymentStatusInitiated {
				return ErrPaymentStatusInvalid
			}
			candidates, candErr := listTransferCandidatesFromStore(tx.Payments(), channel.ID, poller.TransferMatchGrace(), time.Now())
			if candErr != nil {
				return ErrPaymentUpdateFailed
			}
			if hasTransferAmountConflict(candidates, attempt.ID, attempt.ProviderPayload) {
				return errTransferAmountConflict
			}
			if updateErr := tx.Payments().Update(&attempt); updateErr != nil {
				return ErrPaymentUpdateFailed
			}
			return nil
		})
		if errors.Is(txErr, errTransferAmountConflict) {
			log.Warnw("payment_transfer_amount_conflict_retry", "attempt", attemptIdx+1)
			continue
		}
		if txErr != nil {
			return txErr
		}
		*payment = attempt
		return nil
	}
	return ErrPaymentGatewayRequestFailed
}

func readPayloadText(payload jsonmap.JSON, key string) string {
	if payload == nil {
		return ""
	}
	switch v := payload[key].(type) {
	case string:
		return strings.TrimSpace(v)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func hasTransferAmountConflict(candidates []paymentdomain.Payment, excludeID uint, payload jsonmap.JSON) bool {
	targetAmountRaw := readPayloadText(payload, "pay_amount")
	if targetAmountRaw == "" {
		return false
	}
	targetAmount, err := decimal.NewFromString(targetAmountRaw)
	if err != nil {
		return false
	}
	targetCurrency := readPayloadText(payload, "pay_currency")
	for _, cand := range candidates {
		if cand.ID == excludeID || cand.ProviderPayload == nil {
			continue
		}
		candCurrency := readPayloadText(cand.ProviderPayload, "pay_currency")
		if targetCurrency != "" && candCurrency != "" && !strings.EqualFold(targetCurrency, candCurrency) {
			continue
		}
		candAmountRaw := readPayloadText(cand.ProviderPayload, "pay_amount")
		if candAmountRaw == "" {
			continue
		}
		candAmount, candErr := decimal.NewFromString(candAmountRaw)
		if candErr == nil && candAmount.Equal(targetAmount) {
			return true
		}
	}
	return false
}

// lookupTransferPoller 返回渠道对应的 GatewayTransferPoller；渠道不支持时 ok=false。
func (s *PaymentService) lookupTransferPoller(channel *paymentdomain.PaymentChannel) (paymentcontract.GatewayTransferPoller, bool) {
	if s.paymentProviderRegistry == nil || channel == nil {
		return nil, false
	}
	provider, ok := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
	if !ok {
		return nil, false
	}
	poller, ok := provider.(paymentcontract.GatewayTransferPoller)
	return poller, ok
}

// listTransferCandidatesFromStore 通过 SQL 直接查询渠道下仍可能被收款流水匹配的支付：待支付，或过期不超过宽限期。
func listTransferCandidatesFromStore(repo paymentcontract.Store, channelID uint, grace time.Duration, now time.Time) ([]paymentdomain.Payment, error) {
	if repo == nil || channelID == 0 {
		return nil, nil
	}
	from := now.Add(-transferPollLookback)
	graceCutoff := now.Add(-grace)
	return repo.ListTransferCandidates(channelID, from, graceCutoff)
}

// activeTransferPayloads 返回创建支付时需要避开的唯一金额（同渠道候选支付的 ProviderPayload）。
func (s *PaymentService) activeTransferPayloads(channel *paymentdomain.PaymentChannel, poller paymentcontract.GatewayTransferPoller, excludePaymentID uint) ([]jsonmap.JSON, error) {
	candidates, err := listTransferCandidatesFromStore(s.paymentRepo, channel.ID, poller.TransferMatchGrace(), time.Now())
	if err != nil {
		return nil, err
	}
	payloads := make([]jsonmap.JSON, 0, len(candidates))
	for _, payment := range candidates {
		if payment.ID == excludePaymentID || payment.ProviderPayload == nil {
			continue
		}
		payloads = append(payloads, payment.ProviderPayload)
	}
	return payloads, nil
}

// PollTransferPayments 对所有「拉取收款流水」类渠道执行一次匹配，确认已到账的支付。
// 单个渠道失败只记日志，不影响其他渠道；返回本轮确认的支付数。
func (s *PaymentService) PollTransferPayments(ctx context.Context) int {
	if ctx == nil {
		ctx = context.Background()
	}
	confirmed := 0
	for _, providerType := range transferPollProviders {
		channels, _, err := s.channelRepo.List(paymentcontract.ChannelListFilter{ProviderType: providerType})
		if err != nil {
			paymentLogger("provider_type", providerType).Warnw("payment_transfer_poll_list_channels_failed", "error", err)
			continue
		}
		for i := range channels {
			if ctx.Err() != nil {
				return confirmed
			}
			confirmed += s.pollTransferChannel(ctx, &channels[i])
		}
	}
	return confirmed
}

func (s *PaymentService) pollTransferChannel(ctx context.Context, channel *paymentdomain.PaymentChannel) int {
	log := paymentLogger(
		"channel_id", channel.ID,
		"provider_type", channel.ProviderType,
		"channel_type", channel.ChannelType,
	)
	poller, ok := s.lookupTransferPoller(channel)
	if !ok {
		return 0
	}
	now := time.Now()
	payments, err := listTransferCandidatesFromStore(s.paymentRepo, channel.ID, poller.TransferMatchGrace(), now)
	if err != nil {
		log.Warnw("payment_transfer_poll_list_candidates_failed", "error", err)
		return 0
	}
	if len(payments) == 0 {
		return 0
	}
	byID := make(map[uint]*paymentdomain.Payment, len(payments))
	candidates := make([]paymentcontract.GatewayTransferCandidate, 0, len(payments))
	for i := range payments {
		payment := &payments[i]
		byID[payment.ID] = payment
		candidates = append(candidates, paymentcontract.GatewayTransferCandidate{
			PaymentID: payment.ID,
			CreatedAt: payment.CreatedAt,
			ExpiresAt: payment.ExpiredAt,
			Payload:   payment.ProviderPayload,
		})
	}

	matches, err := poller.MatchTransfers(ctx, channel.ConfigJSON, candidates, now)
	if err != nil {
		log.Warnw("payment_transfer_poll_match_failed", "candidates", len(candidates), "error", err)
		return 0
	}

	confirmed := 0
	for _, match := range matches {
		payment, ok := byID[match.PaymentID]
		ref := strings.TrimSpace(match.TransferRef)
		if !ok || ref == "" {
			continue
		}
		matchLog := log.With("payment_id", payment.ID, "transfer_ref", ref)
		// 同一笔收款流水只能确认一笔支付。
		existing, err := s.paymentRepo.GetLatestByProviderRef(ref)
		if err != nil {
			matchLog.Warnw("payment_transfer_poll_ref_lookup_failed", "error", err)
			continue
		}
		if existing != nil && existing.ID != payment.ID && strings.EqualFold(existing.ProviderType, payment.ProviderType) {
			matchLog.Warnw("payment_transfer_poll_ref_already_used", "used_by_payment_id", existing.ID)
			continue
		}
		if _, err := s.HandleCallback(PaymentCallbackInput{
			PaymentID:   payment.ID,
			ChannelID:   channel.ID,
			Status:      constants.PaymentStatusSuccess,
			ProviderRef: ref,
			Amount:      payment.Amount,
			Currency:    payment.Currency,
			PaidAt:      match.PaidAt,
			Payload:     jsonmap.JSON{"transfer_match": match.Payload},
		}); err != nil {
			matchLog.Errorw("payment_transfer_poll_confirm_failed", "error", err)
			continue
		}
		matchLog.Infow("payment_transfer_poll_confirmed")
		confirmed++
	}
	return confirmed
}
