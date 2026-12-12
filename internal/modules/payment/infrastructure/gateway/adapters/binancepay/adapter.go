package binancepayadapter

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/binancepay"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// ProviderPayload 中由本适配器写入的字段。
const (
	PayloadBinanceUID  = "binance_uid"
	PayloadPayAmount   = "pay_amount"
	PayloadPayCurrency = "pay_currency"
	PayloadBaseAmount  = "base_amount"
)

// binancePayAdapter 内置 Binance Pay 个人账户收款：GatewayProvider + GatewayTransferPoller。
//
// 建单时按渠道汇率把站点金额换算成收款币种（两位小数，写回支付记录），再追加唯一尾数得到付款金额
// （4 位小数，只保存在 ProviderPayload 并展示给付款人）。支付服务定时调用 MatchTransfers，
// 按付款金额匹配币安收款流水后，以支付记录金额确认到账；尾数带来的不足 0.1 的差额归商户。
// 只支持二维码 / 页面内展示（qr），没有跳转收银台；收款二维码链接（receive_link）为必填。
type binancePayAdapter struct {
	client *binancepay.Client
}

// NewBinancePayAdapter 实例化 BinancePay adapter。
func NewBinancePayAdapter() paymentcontract.GatewayProvider {
	return &binancePayAdapter{client: &binancepay.Client{}}
}

var (
	_ paymentcontract.GatewayProvider       = (*binancePayAdapter)(nil)
	_ paymentcontract.GatewayTransferPoller = (*binancePayAdapter)(nil)
)

// Type 返回 provider 标识。BinancePay 只有一种渠道类型，channelType 部分为空。
func (a *binancePayAdapter) Type() string {
	return constants.PaymentProviderBinancePay + ":"
}

func (a *binancePayAdapter) parseConfig(raw jsonmap.JSON) (*binancepay.Config, error) {
	cfg, err := binancepay.ParseConfig(raw)
	if err != nil {
		return nil, mapBinancePayError(err)
	}
	if err := binancepay.ValidateConfig(cfg); err != nil {
		return nil, mapBinancePayError(err)
	}
	return cfg, nil
}

// ValidateConfig 校验渠道配置；channel_type 只能为 binancepay（或留空由后台补齐）。
func (a *binancePayAdapter) ValidateConfig(raw jsonmap.JSON, channelType string) error {
	channelType = strings.ToLower(strings.TrimSpace(channelType))
	if channelType != "" && channelType != constants.PaymentChannelTypeBinancePay {
		return fmt.Errorf("%w: binancepay channel_type %s", paymentcontract.ErrGatewayUnsupportedChannel, channelType)
	}
	cfg, err := a.parseConfig(raw)
	if err != nil {
		return err
	}
	return requireReceiveLink(cfg)
}

// requireReceiveLink 要求配置收款二维码链接：支付页的收款信息（Binance ID、精确金额）跟随二维码展示，
// 且支付记录必须带 qr_code 才能在刷新支付页时复用，否则每次刷新都会分配新的唯一金额。
func requireReceiveLink(cfg *binancepay.Config) error {
	if cfg == nil || strings.TrimSpace(cfg.ReceiveLink) == "" {
		return fmt.Errorf("%w: binancepay receive_link is required", paymentcontract.ErrGatewayConfigInvalid)
	}
	return nil
}

// CreatePayment 换算金额并分配唯一付款金额，不请求币安。
func (a *binancePayAdapter) CreatePayment(_ context.Context, raw jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	cfg, err := a.parseConfig(raw)
	if err != nil {
		return nil, err
	}
	if err := requireReceiveLink(cfg); err != nil {
		return nil, err
	}
	if mode, ok := input.Extra["interaction_mode"].(string); ok {
		if normalized := strings.ToLower(strings.TrimSpace(mode)); normalized != "" && normalized != constants.PaymentInteractionQR {
			return nil, fmt.Errorf("%w: binancepay only supports qr interaction_mode", paymentcontract.ErrGatewayConfigInvalid)
		}
	}

	originalAmount := input.Amount.Decimal.String()
	originalCurrency := strings.ToUpper(strings.TrimSpace(input.Currency))
	baseAmount, err := binancepay.ConvertAmount(cfg, originalAmount, originalCurrency)
	if err != nil {
		return nil, mapBinancePayError(err)
	}

	inUse := make([]string, 0, len(input.ActiveTransferPayloads))
	for _, payload := range input.ActiveTransferPayloads {
		if !strings.EqualFold(readString(payload, PayloadPayCurrency), cfg.Currency) {
			continue
		}
		if amount := readString(payload, PayloadPayAmount); amount != "" {
			inUse = append(inUse, amount)
		}
	}
	payAmount, err := binancepay.AllocatePayAmount(baseAmount, inUse, nil)
	if err != nil {
		return nil, mapBinancePayError(err)
	}

	payload := jsonmap.JSON{
		PayloadBinanceUID:  cfg.BinanceUID,
		PayloadPayAmount:   payAmount,
		PayloadPayCurrency: cfg.Currency,
		PayloadBaseAmount:  baseAmount,
	}
	// 与 Stripe / OKPay 一致：发生换汇（或两位小数规整改变了金额）时写入汇率与原始金额快照，
	// 支付服务据此把收款币种金额换算回订单币种判断是否足额。
	converted := !strings.EqualFold(originalCurrency, cfg.Currency)
	if cmp, ok := binancepay.CompareAmounts(baseAmount, originalAmount); !ok || cmp != 0 {
		converted = true
	}
	if converted {
		rate := "1"
		if !strings.EqualFold(originalCurrency, cfg.Currency) {
			rate = cfg.ExchangeRate
		}
		payload["exchange_rate"] = rate
		payload["original_amount"] = originalAmount
		payload["original_currency"] = originalCurrency
	}

	return &paymentcontract.GatewayCreateResult{
		QRCodeURL:    cfg.ReceiveLink,
		Payload:      payload,
		AmountSent:   baseAmount,
		CurrencySent: cfg.Currency,
	}, nil
}

// TransferMatchKey 返回支付在渠道内必须唯一的匹配键：收款币种 + 规整到 4 位小数的付款金额。
// 支付服务在写入支付记录的事务内用它复检并发建单是否分配出了相同金额。
func (a *binancePayAdapter) TransferMatchKey(payload jsonmap.JSON) string {
	amount := binancepay.NormalizePayAmount(readString(payload, PayloadPayAmount))
	if amount == "" {
		return ""
	}
	return strings.ToUpper(readString(payload, PayloadPayCurrency)) + ":" + amount
}

// TransferMatchGrace 返回过期支付的匹配宽限期。
func (a *binancePayAdapter) TransferMatchGrace() time.Duration {
	return binancepay.ExpiredGrace
}

// MatchTransfers 拉取币安 Binance Pay 收款流水，并按唯一付款金额匹配候选支付。
func (a *binancePayAdapter) MatchTransfers(ctx context.Context, raw jsonmap.JSON, candidates []paymentcontract.GatewayTransferCandidate, now time.Time) ([]paymentcontract.GatewayTransferMatch, error) {
	cfg, err := a.parseConfig(raw)
	if err != nil {
		return nil, err
	}
	pending := make([]binancepay.Candidate, 0, len(candidates))
	for _, cand := range candidates {
		payAmount := readString(cand.Payload, PayloadPayAmount)
		if cand.PaymentID == 0 || payAmount == "" {
			continue
		}
		currency := strings.ToUpper(readString(cand.Payload, PayloadPayCurrency))
		if currency == "" {
			currency = cfg.Currency
		}
		pending = append(pending, binancepay.Candidate{
			PaymentID: cand.PaymentID,
			PayAmount: payAmount,
			Currency:  currency,
			CreatedAt: cand.CreatedAt,
			ExpiresAt: cand.ExpiresAt,
		})
	}
	if len(pending) == 0 {
		return nil, nil
	}
	txns, err := a.client.FetchForCandidates(ctx, cfg, pending)
	if err != nil {
		return nil, mapBinancePayError(err)
	}
	if now.IsZero() {
		now = time.Now()
	}
	matches := binancepay.MatchTransactions(pending, txns, now)
	result := make([]paymentcontract.GatewayTransferMatch, 0, len(matches))
	for _, match := range matches {
		txn := match.Transaction
		paidAt := txn.Time()
		result = append(result, paymentcontract.GatewayTransferMatch{
			PaymentID:   match.PaymentID,
			TransferRef: strings.TrimSpace(txn.OrderID),
			PaidAt:      &paidAt,
			Payload: jsonmap.JSON{
				"matched_by":         "amount",
				"binance_order_id":   strings.TrimSpace(txn.OrderID),
				"binance_txn_id":     strings.TrimSpace(txn.TransactionID),
				"binance_order_type": strings.TrimSpace(txn.OrderType),
				"actual_amount":      strings.TrimSpace(txn.Amount),
				"actual_currency":    strings.ToUpper(strings.TrimSpace(txn.Currency)),
				"payer_name":         strings.TrimSpace(txn.PayerInfo.Name),
				"payer_binance_id":   formatID(txn.PayerInfo.BinanceID),
				"counterparty_id":    formatID(txn.CounterpartyID),
				"transaction_time":   txn.TransactionTime,
			},
		})
	}
	return result, nil
}

func formatID(value int64) string {
	if value <= 0 {
		return ""
	}
	return strconv.FormatInt(value, 10)
}

func readString(payload jsonmap.JSON, key string) string {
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

func mapBinancePayError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, binancepay.ErrConfigInvalid):
		return fmt.Errorf("%w: %v", paymentcontract.ErrGatewayConfigInvalid, err)
	case errors.Is(err, binancepay.ErrRequestFailed), errors.Is(err, binancepay.ErrAllocExhausted):
		return fmt.Errorf("%w: %v", paymentcontract.ErrGatewayRequestFailed, err)
	case errors.Is(err, binancepay.ErrResponseInvalid):
		return fmt.Errorf("%w: %v", paymentcontract.ErrGatewayResponseInvalid, err)
	default:
		return err
	}
}
