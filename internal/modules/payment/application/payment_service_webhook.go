package application

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	orderapp "github.com/dujiao-next/internal/modules/order/application"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"go.uber.org/zap"
)

// WebhookCallbackInput Webhook 回调输入。
type WebhookCallbackInput struct {
	ChannelID uint
	Headers   map[string]string
	Body      []byte
	Context   context.Context
}

// HandleSyncCallback 处理同步 form callback（alipay/epay/epusdt/bepusdt/tokenpay/okpay）。
// 通过 Registry 找到 adapter 的 CallbackVerifier 能力解析并验签 form/body，然后调 HandleCallback。
// channel 必须由 caller 加载好传入（handler 负责找到 payment→channel 并验证类型）。
func (s *PaymentService) HandleSyncCallback(
	channel *paymentdomain.PaymentChannel,
	form map[string][]string,
	body []byte,
) (*paymentdomain.Payment, error) {
	if channel == nil {
		return nil, ErrPaymentChannelNotFound
	}
	if s.paymentProviderRegistry == nil {
		return nil, ErrPaymentProviderNotSupported
	}

	p, ok := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
	if !ok {
		return nil, ErrPaymentProviderNotSupported
	}
	verifier, ok := p.(paymentcontract.GatewayCallbackVerifier)
	if !ok {
		return nil, ErrPaymentProviderNotSupported
	}

	result, err := verifier.VerifyCallback(channel.ConfigJSON, form, body)
	if err != nil {
		return nil, mapProviderErrorToService(err)
	}

	// WebhookResult = CallbackResult（类型别名），findWebhookPayment 直接复用。
	payment, err := s.findWebhookPayment(channel.ID, result)
	if err != nil {
		return nil, err
	}

	payload := jsonmap.JSON{}
	if result.Payload != nil {
		payload = result.Payload
	}

	ipMismatch, queriedRef, err := s.verifySyncCallbackPayerIP(channel, p, payment, result, payload)
	if err != nil {
		return nil, err
	}

	callbackInput := PaymentCallbackInput{
		PaymentID:       payment.ID,
		OrderNo:         result.OrderNo,
		ChannelID:       channel.ID,
		Status:          result.Status,
		ProviderRef:     pickFirstNonEmpty(result.ProviderRef, queriedRef, payment.ProviderRef),
		Amount:          result.Amount,
		Currency:        strings.ToUpper(strings.TrimSpace(result.Currency)),
		PaidAt:          result.PaidAt,
		Payload:         payload,
		payerIPMismatch: ipMismatch,
		verifiedCollect: channel.ProviderType == constants.PaymentProviderEpay && channel.ChannelType == constants.PaymentChannelTypeBscUsdt,
	}
	return s.HandleCallback(callbackInput)
}

// HandlePaypalWebhook 处理 PayPal webhook。
func (s *PaymentService) HandlePaypalWebhook(input WebhookCallbackInput) (*paymentdomain.Payment, string, error) {
	return s.handleWebhookViaRegistry(
		input,
		constants.PaymentProviderOfficial,
		constants.PaymentChannelTypePaypal,
	)
}

// HandleDujiaoPayWebhook 处理 DujiaoPay webhook。
//
// DujiaoPay 的 channel_type 是 token_id（tron-usdt/base-usdc 等），同一个 webhook
// 入口不能预先知道 token_id。channel_id 缺失时按 provider_type 拉取所有启用渠道，
// 用 webhook_secret 逐个验签；只有签名匹配的渠道才会进入落库流程。
func (s *PaymentService) HandleDujiaoPayWebhook(input WebhookCallbackInput) (*paymentdomain.Payment, string, error) {
	log := paymentLogger(
		"provider", constants.PaymentProviderDujiaoPay,
		"channel_id", input.ChannelID,
		"body_size", len(input.Body),
	)

	if input.ChannelID == 0 {
		candidates, _, err := s.channelRepo.List(paymentcontract.ChannelListFilter{
			ProviderType: constants.PaymentProviderDujiaoPay,
			ActiveOnly:   true,
		})
		if err != nil {
			log.Errorw("payment_webhook_candidates_list_failed", "error", err)
			return nil, "", ErrPaymentUpdateFailed
		}
		if len(candidates) == 0 {
			log.Warnw("payment_webhook_no_candidate_channel")
			return nil, "", ErrPaymentChannelNotFound
		}

		var lastErr error
		for i := range candidates {
			channel := candidates[i]
			result, err := s.tryParseWebhookWithChannel(&channel, input)
			if err != nil {
				log.Debugw("payment_webhook_candidate_parse_failed",
					"candidate_channel_id", channel.ID,
					"channel_type", channel.ChannelType,
					"error", err,
				)
				lastErr = err
				continue
			}
			log.Infow("payment_webhook_candidate_matched", "candidate_channel_id", channel.ID, "channel_type", channel.ChannelType)
			return s.commitVerifiedWebhook(&channel, result, log)
		}
		if lastErr == nil {
			lastErr = ErrPaymentProviderNotSupported
		}
		log.Warnw("payment_webhook_all_candidates_failed", "candidate_count", len(candidates), "last_error", lastErr)
		return nil, "", lastErr
	}

	channel, err := s.channelRepo.GetByID(input.ChannelID)
	if err != nil {
		log.Errorw("payment_webhook_channel_fetch_failed", "error", err)
		return nil, "", ErrPaymentUpdateFailed
	}
	if channel == nil {
		log.Warnw("payment_webhook_channel_not_found")
		return nil, "", ErrPaymentChannelNotFound
	}
	if strings.ToLower(strings.TrimSpace(channel.ProviderType)) != constants.PaymentProviderDujiaoPay {
		log.Warnw("payment_webhook_provider_mismatch",
			"provider_type", channel.ProviderType,
			"channel_type", channel.ChannelType,
		)
		return nil, "", ErrPaymentProviderNotSupported
	}

	result, err := s.tryParseWebhookWithChannel(channel, input)
	if err != nil {
		log.Warnw("payment_webhook_parse_failed", "error", err)
		return nil, "", err
	}
	return s.commitVerifiedWebhook(channel, result, log)
}

// handleWebhookViaRegistry 通过 Registry 路由 webhook 解析。
//
// channel_id 在 URL query 缺失时:
//   - 微信不允许 notify_url 携带 query 参数(微信官方 V3 规范),wechat webhook
//     必须支持遍历候选 channel,逐个用 api_v3_key 尝试 AES-GCM 解密验签;
//   - stripe 的 endpoint_secret 也具备同等的"试错验签"能力,顺带支持;
//   - paypal 的 webhook_id 校验缺乏自识别机制,必须强制 channel_id。
func (s *PaymentService) handleWebhookViaRegistry(
	input WebhookCallbackInput,
	expectedProviderType string,
	expectedChannelType string,
) (*paymentdomain.Payment, string, error) {
	log := paymentLogger(
		"provider", expectedChannelType,
		"channel_id", input.ChannelID,
		"body_size", len(input.Body),
	)

	if input.ChannelID == 0 {
		if !supportsBlindWebhookCandidateMatching(expectedChannelType) {
			log.Warnw("payment_webhook_invalid_channel_id")
			return nil, "", ErrPaymentInvalid
		}
		return s.handleWebhookByCandidateIteration(input, expectedProviderType, expectedChannelType, log)
	}

	channel, err := s.channelRepo.GetByID(input.ChannelID)
	if err != nil {
		log.Errorw("payment_webhook_channel_fetch_failed", "error", err)
		return nil, "", ErrPaymentUpdateFailed
	}
	if channel == nil {
		log.Warnw("payment_webhook_channel_not_found")
		return nil, "", ErrPaymentChannelNotFound
	}

	providerType := strings.ToLower(strings.TrimSpace(channel.ProviderType))
	channelType := strings.ToLower(strings.TrimSpace(channel.ChannelType))
	if providerType != expectedProviderType || channelType != expectedChannelType {
		log.Warnw("payment_webhook_provider_mismatch",
			"provider_type", channel.ProviderType,
			"channel_type", channel.ChannelType,
		)
		return nil, "", ErrPaymentProviderNotSupported
	}

	result, err := s.tryParseWebhookWithChannel(channel, input)
	if err != nil {
		log.Warnw("payment_webhook_parse_failed", "error", err)
		return nil, "", err
	}
	return s.commitVerifiedWebhook(channel, result, log)
}

// handleWebhookByCandidateIteration 在 channel_id 缺失时,按 expectedProvider+expectedChannel
// 拉取所有 active channel,挨个尝试解密验签;首个 ParseWebhook 成功的渠道即为目标渠道。
func (s *PaymentService) handleWebhookByCandidateIteration(
	input WebhookCallbackInput,
	expectedProviderType string,
	expectedChannelType string,
	log *zap.SugaredLogger,
) (*paymentdomain.Payment, string, error) {
	candidates, _, err := s.channelRepo.List(paymentcontract.ChannelListFilter{
		ProviderType: expectedProviderType,
		ChannelType:  expectedChannelType,
		ActiveOnly:   true,
	})
	if err != nil {
		log.Errorw("payment_webhook_candidates_list_failed", "error", err)
		return nil, "", ErrPaymentUpdateFailed
	}
	if len(candidates) == 0 {
		log.Warnw("payment_webhook_no_candidate_channel")
		return nil, "", ErrPaymentChannelNotFound
	}

	var lastErr error
	for i := range candidates {
		channel := candidates[i]
		result, err := s.tryParseWebhookWithChannel(&channel, input)
		if err != nil {
			log.Debugw("payment_webhook_candidate_parse_failed",
				"candidate_channel_id", channel.ID,
				"error", err,
			)
			lastErr = err
			continue
		}
		log.Infow("payment_webhook_candidate_matched", "candidate_channel_id", channel.ID)
		return s.commitVerifiedWebhook(&channel, result, log)
	}
	if lastErr == nil {
		lastErr = ErrPaymentProviderNotSupported
	}
	log.Warnw("payment_webhook_all_candidates_failed", "candidate_count", len(candidates), "last_error", lastErr)
	return nil, "", lastErr
}

// tryParseWebhookWithChannel 用指定 channel 的 config 尝试解析 webhook。
// 返回 error 表示该 channel 不匹配(签名/密钥校验失败或 capability 缺失),
// 由 caller 决定 retry 下一个候选还是终止。
func (s *PaymentService) tryParseWebhookWithChannel(
	channel *paymentdomain.PaymentChannel,
	input WebhookCallbackInput,
) (*paymentcontract.GatewayCallbackResult, error) {
	if s.paymentProviderRegistry == nil {
		return nil, ErrPaymentProviderNotSupported
	}
	p, ok := s.paymentProviderRegistry.Lookup(channel.ProviderType, channel.ChannelType)
	if !ok {
		return nil, ErrPaymentProviderNotSupported
	}
	webhooker, ok := p.(paymentcontract.GatewayWebhooker)
	if !ok {
		return nil, ErrPaymentProviderNotSupported
	}

	ctx, cancel := detachOutboundRequestContext(input.Context)
	defer cancel()

	result, err := webhooker.ParseWebhook(ctx, channel.ConfigJSON, input.Headers, input.Body, time.Now())
	if err != nil {
		return nil, mapProviderErrorToService(err)
	}
	return result, nil
}

// commitVerifiedWebhook 在 ParseWebhook 验签通过(已确认 channel 归属)后,
// 反查 payment 并落库。任何错误都是真实的业务/DB 错误,不再 retry 其他 channel。
func (s *PaymentService) commitVerifiedWebhook(
	channel *paymentdomain.PaymentChannel,
	result *paymentcontract.GatewayCallbackResult,
	log *zap.SugaredLogger,
) (*paymentdomain.Payment, string, error) {
	log.Infow("payment_webhook_parsed",
		"channel_id", channel.ID,
		"order_no", result.OrderNo,
		"provider_ref", result.ProviderRef,
		"status", result.Status,
	)

	// status 为空表示 adapter 判断该事件无需处理（不可识别的事件类型），直接忽略。
	if result.Status == "" {
		log.Infow("payment_webhook_status_ignored",
			"channel_id", channel.ID,
			"order_no", result.OrderNo,
			"provider_ref", result.ProviderRef,
		)
		return nil, "", nil
	}

	payment, err := s.findWebhookPayment(channel.ID, result)
	if err != nil {
		if errors.Is(err, ErrPaymentNotFound) {
			log.Infow("payment_webhook_payment_not_found",
				"channel_id", channel.ID,
				"order_no", result.OrderNo,
				"provider_ref", result.ProviderRef,
				"status", result.Status,
			)
			return nil, result.Status, nil
		}
		log.Warnw("payment_webhook_payment_lookup_failed",
			"channel_id", channel.ID,
			"order_no", result.OrderNo,
			"provider_ref", result.ProviderRef,
			"status", result.Status,
			"error", err,
		)
		return nil, result.Status, err
	}

	payload := jsonmap.JSON{}
	if result.Payload != nil {
		payload = result.Payload
	}
	verifiedLegacyCurrency := ""
	if channel.ProviderType == constants.PaymentProviderDujiaoPay &&
		result.Status == constants.PaymentStatusSuccess &&
		payment.Status != constants.PaymentStatusSuccess &&
		!strings.EqualFold(strings.TrimSpace(payment.Currency), strings.TrimSpace(result.Currency)) {
		if _, hasSnapshot := payment.ProviderPayload[paymentcontract.GatewayPayloadFiatCurrencySent]; !hasSnapshot {
			verifiedLegacyCurrency = strings.ToUpper(strings.TrimSpace(result.Currency))
			log.Warnw(
				"payment_webhook_legacy_dujiaopay_currency_adoption",
				"payment_id", payment.ID,
				"stored_currency", payment.Currency,
				"verified_currency", verifiedLegacyCurrency,
			)
		}
	}

	callbackInput := PaymentCallbackInput{
		PaymentID:   payment.ID,
		OrderNo:     result.OrderNo,
		ChannelID:   channel.ID,
		Status:      result.Status,
		ProviderRef: pickFirstNonEmpty(result.ProviderRef, payment.ProviderRef),
		Amount:      result.Amount,
		Currency:    strings.ToUpper(strings.TrimSpace(result.Currency)),
		PaidAt:      result.PaidAt,
		Payload:     payload,

		verifiedLegacyDujiaoPayCurrency: verifiedLegacyCurrency,
	}

	updated, err := s.HandleCallback(callbackInput)
	if err != nil {
		log.Errorw("payment_webhook_callback_apply_failed",
			"channel_id", channel.ID,
			"payment_id", payment.ID,
			"order_no", result.OrderNo,
			"provider_ref", result.ProviderRef,
			"status", result.Status,
			"error", err,
		)
		return nil, result.Status, err
	}
	log.Infow("payment_webhook_processed",
		"channel_id", channel.ID,
		"payment_id", updated.ID,
		"order_no", result.OrderNo,
		"provider_ref", result.ProviderRef,
		"status", updated.Status,
	)
	return updated, result.Status, nil
}

// supportsBlindWebhookCandidateMatching 标识哪些 channel_type 的 webhook 验签
// 具备"用任意 channel 的 config 试错即可确认归属"的能力。
//
// 微信(api_v3_key + AES-GCM auth tag)和 stripe(endpoint_secret + HMAC)
// 都满足:错配的密钥会在解密/验签阶段失败,正确的密钥才能成功;
// paypal 的 webhook 验签依赖 webhook_id 字段语义,无法盲匹配。
func supportsBlindWebhookCandidateMatching(channelType string) bool {
	switch strings.ToLower(strings.TrimSpace(channelType)) {
	case constants.PaymentChannelTypeWechat, constants.PaymentChannelTypeStripe:
		return true
	default:
		return false
	}
}

// findWebhookPayment 通过 webhook result 反查 payment。
// 优先用 OrderNo（= GatewayOrderNo，商户单号），次选 ProviderRef（网关流水号）。
func (s *PaymentService) findWebhookPayment(channelID uint, result *paymentcontract.GatewayCallbackResult) (*paymentdomain.Payment, error) {
	if result == nil {
		return nil, ErrPaymentNotFound
	}
	if orderNo := strings.TrimSpace(result.OrderNo); orderNo != "" {
		payment, err := s.paymentRepo.GetByGatewayOrderNo(orderNo)
		if err == nil && payment != nil && payment.ChannelID == channelID {
			return payment, nil
		}
	}
	if providerRef := strings.TrimSpace(result.ProviderRef); providerRef != "" {
		payment, err := s.paymentRepo.GetLatestByProviderRef(providerRef)
		if err == nil && payment != nil && payment.ChannelID == channelID {
			return payment, nil
		}
	}
	return nil, ErrPaymentNotFound
}

// HandleWechatWebhook 处理微信支付回调。
// P1.2c Task 6: 退化为 thin wrapper，通过 handleWebhookViaRegistry 路由解析。
func (s *PaymentService) HandleWechatWebhook(input WebhookCallbackInput) (*paymentdomain.Payment, string, error) {
	return s.handleWebhookViaRegistry(
		input,
		constants.PaymentProviderOfficial,
		constants.PaymentChannelTypeWechat,
	)
}

// HandleStripeWebhook 处理 Stripe webhook。
// P1.2c Task 6: 退化为 thin wrapper，通过 handleWebhookViaRegistry 路由解析。
func (s *PaymentService) HandleStripeWebhook(input WebhookCallbackInput) (*paymentdomain.Payment, string, error) {
	return s.handleWebhookViaRegistry(
		input,
		constants.PaymentProviderOfficial,
		constants.PaymentChannelTypeStripe,
	)
}

const (
	payerIPCheckReasonMismatch       = "ip_mismatch"
	payerIPCheckReasonOrderIPMissing = "order_ip_missing"
	payerIPCheckReasonPayerIPMissing = "payer_ip_missing"
	payerIPCheckReasonQueryFailed    = "query_failed"
)

type payerIPCheckOutcome struct {
	Matched    bool
	ReasonCode string
	Reason     string
	OrderIP    string
	PayerIP    string
}

// verifySyncCallbackPayerIP 在支付成功回调落库前主动向网关查询付款人 IP，并与下单 IP 做精确一致性校验。
// 所有数据库只读查询与外部 HTTP 请求均在事务外完成，避免 SQLite 单连接池自锁。
func (s *PaymentService) verifySyncCallbackPayerIP(
	channel *paymentdomain.PaymentChannel,
	provider paymentcontract.GatewayProvider,
	payment *paymentdomain.Payment,
	result *paymentcontract.GatewayCallbackResult,
	payload jsonmap.JSON,
) (bool, string, error) {
	if channel == nil || provider == nil || payment == nil || result == nil {
		return false, "", nil
	}
	if normalizePaymentStatus(result.Status) != constants.PaymentStatusSuccess {
		return false, "", nil
	}
	if payment.Status == constants.PaymentStatusSuccess {
		return false, "", nil
	}

	checker, ok := provider.(paymentcontract.GatewayPayerIPChecker)
	if !ok || !checker.RequiresPayerIPCheck(channel.ConfigJSON) {
		return false, "", nil
	}

	// 回调金额或币种明显不符时跳过外网查单，交由后续 HandleCallback 统一拒绝，避免被恶意请求放大外部请求。
	if !result.Amount.Decimal.IsPositive() || result.Amount.Decimal.Cmp(payment.Amount.Decimal) != 0 {
		return false, "", nil
	}
	if currency := strings.TrimSpace(result.Currency); currency != "" && !strings.EqualFold(currency, strings.TrimSpace(payment.Currency)) {
		return false, "", nil
	}

	log := paymentLogger(
		"payment_id", payment.ID,
		"order_id", payment.OrderID,
		"channel_id", channel.ID,
		"provider_type", channel.ProviderType,
	)

	orderIP, err := s.loadExpectedOrderClientIP(payment)
	if err != nil {
		log.Warnw("payment_payer_ip_load_order_failed", "error", err)
		return false, "", err
	}

	ctx, cancel := detachOutboundRequestContext(context.Background())
	defer cancel()

	queryRes, err := checker.QueryPayerIP(ctx, channel.ConfigJSON, paymentcontract.GatewayPayerIPCheckInput{
		OrderNo:     pickFirstNonEmpty(strings.TrimSpace(result.OrderNo), strings.TrimSpace(payment.GatewayOrderNo)),
		ProviderRef: pickFirstNonEmpty(strings.TrimSpace(result.ProviderRef), strings.TrimSpace(payment.ProviderRef)),
	})
	if err != nil || queryRes == nil || !queryRes.Paid {
		if err != nil {
			log.Warnw("payment_payer_ip_query_failed", "error", err)
		} else {
			log.Warnw("payment_payer_ip_query_not_paid")
		}
		displayOrderIP, ok := normalizeClientIP(orderIP)
		if !ok {
			displayOrderIP = strings.TrimSpace(orderIP)
		}
		if payload != nil {
			payload["payer_ip_check"] = jsonmap.JSON{
				"checked":     true,
				"matched":     false,
				"reason_code": payerIPCheckReasonQueryFailed,
				"reason":      "主动查询易支付订单失败或未返回已支付状态，无法确认支付 IP 与下单 IP 一致",
				"order_ip":    displayOrderIP,
				"payer_ip":    "",
				"checked_at":  time.Now().UTC().Format(time.RFC3339),
			}
		}
		return true, "", nil
	}
	if queryRes.Amount.Decimal.IsPositive() && queryRes.Amount.Decimal.Cmp(payment.Amount.Decimal) != 0 {
		log.Warnw("payment_payer_ip_query_amount_mismatch",
			"expected_amount", payment.Amount.String(),
			"query_amount", queryRes.Amount.String(),
		)
		return false, "", ErrPaymentAmountMismatch
	}

	outcome := evaluatePayerIPMatch(orderIP, queryRes.PayerIP)
	if payload != nil {
		payload["payer_ip_check"] = jsonmap.JSON{
			"checked":     true,
			"matched":     outcome.Matched,
			"reason_code": outcome.ReasonCode,
			"reason":      outcome.Reason,
			"order_ip":    outcome.OrderIP,
			"payer_ip":    outcome.PayerIP,
			"checked_at":  time.Now().UTC().Format(time.RFC3339),
		}
	}

	if !outcome.Matched {
		log.Warnw("payment_payer_ip_mismatch_blocked",
			"reason_code", outcome.ReasonCode,
			"order_ip", outcome.OrderIP,
			"payer_ip", outcome.PayerIP,
		)
	} else {
		log.Infow("payment_payer_ip_matched",
			"order_ip", outcome.OrderIP,
			"payer_ip", outcome.PayerIP,
		)
	}

	return !outcome.Matched, strings.TrimSpace(queryRes.ProviderRef), nil
}

func (s *PaymentService) loadExpectedOrderClientIP(payment *paymentdomain.Payment) (string, error) {
	if payment == nil {
		return "", ErrPaymentNotFound
	}
	if payment.OrderID > 0 {
		if s.orderRepo == nil {
			return "", orderapp.ErrOrderFetchFailed
		}
		order, err := s.orderRepo.GetByID(payment.OrderID)
		if err != nil {
			return "", orderapp.ErrOrderFetchFailed
		}
		if order == nil {
			return "", orderapp.ErrOrderNotFound
		}
		return strings.TrimSpace(order.ClientIP), nil
	}
	if s.walletRepo == nil {
		return "", ErrPaymentUpdateFailed
	}
	recharge, err := s.walletRepo.GetRechargeOrderByPaymentID(payment.ID)
	if err != nil {
		return "", ErrPaymentUpdateFailed
	}
	if recharge == nil {
		return "", walletcontract.ErrRechargeNotFound
	}
	return strings.TrimSpace(recharge.ClientIP), nil
}

func evaluatePayerIPMatch(rawOrderIP, rawPayerIP string) payerIPCheckOutcome {
	normOrderIP, orderOK := normalizeClientIP(rawOrderIP)
	normPayerIP, payerOK := normalizeClientIP(rawPayerIP)

	displayOrderIP := normOrderIP
	if displayOrderIP == "" {
		displayOrderIP = strings.TrimSpace(rawOrderIP)
	}
	displayPayerIP := normPayerIP
	if displayPayerIP == "" {
		displayPayerIP = strings.TrimSpace(rawPayerIP)
	}

	if !orderOK {
		return payerIPCheckOutcome{
			Matched:    false,
			ReasonCode: payerIPCheckReasonOrderIPMissing,
			Reason:     "下单 IP 缺失或无效，无法确认与支付 IP 一致",
			OrderIP:    displayOrderIP,
			PayerIP:    displayPayerIP,
		}
	}
	if !payerOK {
		return payerIPCheckOutcome{
			Matched:    false,
			ReasonCode: payerIPCheckReasonPayerIPMissing,
			Reason:     "易支付未返回有效支付 IP（clientip），无法确认与下单 IP 一致",
			OrderIP:    normOrderIP,
			PayerIP:    displayPayerIP,
		}
	}
	if normOrderIP != normPayerIP {
		return payerIPCheckOutcome{
			Matched:    false,
			ReasonCode: payerIPCheckReasonMismatch,
			Reason:     "支付 IP 与下单 IP 不一致，已拒绝完成订单",
			OrderIP:    normOrderIP,
			PayerIP:    normPayerIP,
		}
	}
	return payerIPCheckOutcome{
		Matched: true,
		OrderIP: normOrderIP,
		PayerIP: normPayerIP,
	}
}

func normalizeClientIP(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	if idx := strings.IndexByte(trimmed, ','); idx >= 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	if trimmed == "" {
		return "", false
	}
	if addr, err := netip.ParseAddr(trimmed); err == nil {
		return addr.Unmap().String(), true
	}
	if addrPort, err := netip.ParseAddrPort(trimmed); err == nil {
		return addrPort.Addr().Unmap().String(), true
	}
	return "", false
}
