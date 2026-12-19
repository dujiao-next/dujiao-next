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

type collectAdapter struct{ channelType string }

func NewCollectAdapter() paymentcontract.GatewayProvider {
	return &collectAdapter{channelType: constants.PaymentChannelTypeBscUsdt}
}

func NewCollectTestAdapter() paymentcontract.GatewayProvider {
	return &collectAdapter{channelType: constants.PaymentChannelTypeSpUsdsp}
}

func (a *collectAdapter) Type() string {
	return constants.PaymentProviderEpay + ":" + a.channelType
}

func (a *collectAdapter) ValidateConfig(raw jsonmap.JSON, channelType string) error {
	if channelType != a.channelType {
		return paymentcontract.ErrGatewayUnsupportedChannel
	}
	_, err := epay.ParseCollectConfig(raw)
	return mapEpayError(err)
}

func (a *collectAdapter) CreatePayment(ctx context.Context, raw jsonmap.JSON, input paymentcontract.GatewayCreateInput) (*paymentcontract.GatewayCreateResult, error) {
	cfg, err := epay.ParseCollectConfig(raw)
	if err != nil {
		return nil, mapEpayError(err)
	}
	if input.ChannelType != a.channelType || (input.Currency != "USD" && input.Currency != "EUR") ||
		input.Extra["interaction_mode"] != constants.PaymentInteractionRedirect ||
		!input.Amount.Decimal.IsPositive() || !input.Amount.Decimal.Equal(input.Amount.Decimal.Round(2)) ||
		(input.NotifyURL != "" && input.NotifyURL != cfg.NotifyURL) || (input.ReturnURL != "" && input.ReturnURL != cfg.ReturnURL) {
		return nil, paymentcontract.ErrGatewayConfigInvalid
	}
	amount := input.Amount.String()
	payload := jsonmap.JSON{"network": "bsc", "asset": "USDT"}
	if a.channelType == constants.PaymentChannelTypeSpUsdsp {
		payload["network"], payload["asset"] = "sp-testnet", "USDSP"
	}
	if input.Currency == "EUR" {
		rate, day, err := epay.CollectEURRate(ctx, cfg)
		if err != nil {
			return nil, mapEpayError(err)
		}
		payload["exchange_rate"], payload["exchange_rate_date"] = rate.String(), day
		payload["original_amount"], payload["original_currency"] = amount, input.Currency
		amount = input.Amount.Decimal.Mul(rate).RoundCeil(2).StringFixed(2)
	}
	result, err := epay.CreateCollect(ctx, cfg, epay.CreateInput{
		OrderNo: input.OrderNo, Amount: amount, ClientIP: input.ClientIP, ChannelType: a.channelType,
	})
	if err != nil {
		return nil, mapEpayError(err)
	}
	return &paymentcontract.GatewayCreateResult{
		ProviderRef: result.TradeNo, RedirectURL: result.PayURL,
		AmountSent: amount, CurrencySent: "USD",
		Payload: payload,
	}, nil
}

func (a *collectAdapter) VerifyCallback(raw jsonmap.JSON, form map[string][]string, _ []byte) (*paymentcontract.GatewayCallbackResult, error) {
	if a.channelType != constants.PaymentChannelTypeBscUsdt {
		return nil, mapEpayError(epay.ErrSignatureInvalid)
	}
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
