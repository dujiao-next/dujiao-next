package epayadapter

import (
	"context"
	"net/url"

	"github.com/dujiao-next/internal/constants"
	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/epay"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

type collectAdapter struct{}

func NewCollectAdapter() paymentcontract.GatewayProvider { return &collectAdapter{} }

func (*collectAdapter) Type() string {
	return constants.PaymentProviderEpay + ":" + constants.PaymentChannelTypeBscUsdt
}

func (*collectAdapter) ValidateConfig(raw jsonmap.JSON, channelType string) error {
	if channelType != constants.PaymentChannelTypeBscUsdt {
		return paymentcontract.ErrGatewayUnsupportedChannel
	}
	_, err := epay.ParseCollectConfig(raw)
	return mapEpayError(err)
}

func (*collectAdapter) CreatePayment(ctx context.Context, raw jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	cfg, err := epay.ParseCollectConfig(raw)
	if err != nil {
		return nil, mapEpayError(err)
	}
	if input.ChannelType != constants.PaymentChannelTypeBscUsdt || input.Currency != "USD" ||
		input.Extra["interaction_mode"] != constants.PaymentInteractionRedirect ||
		!input.Amount.Decimal.IsPositive() || !input.Amount.Decimal.Equal(input.Amount.Decimal.Round(2)) ||
		(input.NotifyURL != "" && input.NotifyURL != cfg.NotifyURL) || (input.ReturnURL != "" && input.ReturnURL != cfg.ReturnURL) {
		return nil, paymentcontract.ErrGatewayConfigInvalid
	}
	result, err := epay.CreateCollect(ctx, cfg, epay.CreateInput{
		OrderNo: input.OrderNo, Amount: input.Amount.String(), ClientIP: input.ClientIP,
	})
	if err != nil {
		return nil, mapEpayError(err)
	}
	return &paymentcontract.GatewayCreateResult{
		ProviderRef: result.TradeNo, RedirectURL: result.PayURL,
		AmountSent: input.Amount.String(), CurrencySent: "USD",
		Payload: jsonmap.JSON{"network": "bsc", "asset": "USDT"},
	}, nil
}

func (*collectAdapter) VerifyCallback(raw jsonmap.JSON, form map[string][]string, _ []byte) (*paymentcontract.GatewayCallbackResult, error) {
	cfg, err := epay.ParseCollectConfig(raw)
	if err != nil {
		return nil, mapEpayError(err)
	}
	if err := epay.VerifyCollect(cfg, form); err != nil {
		return nil, mapEpayError(err)
	}
	fields := url.Values(form)
	amount, err := decimal.NewFromString(fields.Get("money"))
	if err != nil {
		return nil, paymentcontract.ErrGatewayResponseInvalid
	}
	return &paymentcontract.GatewayCallbackResult{
		OrderNo: fields.Get("out_trade_no"), ProviderRef: fields.Get("trade_no"),
		Status: constants.PaymentStatusSuccess, Amount: money.FromDecimal(amount), Currency: "USD",
		Payload: jsonmap.JSON{"network": "bsc", "asset": "USDT"},
	}, nil
}
