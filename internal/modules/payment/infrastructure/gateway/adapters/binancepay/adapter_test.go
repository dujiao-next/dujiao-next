package binancepayadapter

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"

	"github.com/shopspring/decimal"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gateway/binancepay"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

func baseConfig(apiBase string) jsonmap.JSON {
	return jsonmap.JSON{
		"api_key":       "test-key",
		"api_secret":    "test-secret",
		"binance_uid":   "123456789",
		"receive_link":  "https://app.binance.com/qr/dplkabc",
		"currency":      "USDT",
		"exchange_rate": "0.14",
		"api_base":      apiBase,
	}
}

func TestBinancePayAdapter_Type(t *testing.T) {
	if got, want := NewBinancePayAdapter().Type(), constants.PaymentProviderBinancePay+":"; got != want {
		t.Fatalf("Type() = %q, want %q", got, want)
	}
}

func TestBinancePayAdapter_ValidateConfig(t *testing.T) {
	adapter := NewBinancePayAdapter()
	if err := adapter.ValidateConfig(baseConfig(""), constants.PaymentChannelTypeBinancePay); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if err := adapter.ValidateConfig(baseConfig(""), "wechat"); !errors.Is(err, paymentcontract.ErrGatewayUnsupportedChannel) {
		t.Fatalf("expected unsupported channel, got %v", err)
	}
	cfg := baseConfig("")
	delete(cfg, "binance_uid")
	if err := adapter.ValidateConfig(cfg, ""); !errors.Is(err, paymentcontract.ErrGatewayConfigInvalid) {
		t.Fatalf("expected config invalid, got %v", err)
	}
	noLink := baseConfig("")
	delete(noLink, "receive_link")
	if err := adapter.ValidateConfig(noLink, ""); !errors.Is(err, paymentcontract.ErrGatewayConfigInvalid) {
		t.Fatalf("missing receive_link should be rejected, got %v", err)
	}
	if _, err := adapter.CreatePayment(context.Background(), noLink, paymentcontract.GatewayCreateInput{
		Amount: money.FromDecimal(decimal.NewFromInt(1)), Currency: "USDT",
	}); !errors.Is(err, paymentcontract.ErrGatewayConfigInvalid) {
		t.Fatalf("CreatePayment without receive_link should be rejected, got %v", err)
	}
}

func TestBinancePayAdapter_CreatePaymentConvertsAndAllocates(t *testing.T) {
	adapter := NewBinancePayAdapter()
	var inUse []jsonmap.JSON
	for k := 1; k <= 98; k++ {
		inUse = append(inUse, jsonmap.JSON{PayloadPayAmount: fmt.Sprintf("14.%04d", k), PayloadPayCurrency: "USDT"})
	}
	// 其他币种的占用不影响分配。
	inUse = append(inUse, jsonmap.JSON{PayloadPayAmount: "14.0099", PayloadPayCurrency: "USDC"})

	result, err := adapter.CreatePayment(context.Background(), baseConfig(""), paymentcontract.GatewayCreateInput{
		OrderNo:                "DJ1",
		Amount:                 money.FromDecimal(decimal.NewFromInt(100)),
		Currency:               "CNY",
		Extra:                  jsonmap.JSON{"interaction_mode": constants.PaymentInteractionQR},
		ActiveTransferPayloads: inUse,
	})
	if err != nil {
		t.Fatalf("CreatePayment: %v", err)
	}
	if result.AmountSent != "14.00" || result.CurrencySent != "USDT" {
		t.Fatalf("amount/currency sent = %s %s", result.AmountSent, result.CurrencySent)
	}
	if result.QRCodeURL != "https://app.binance.com/qr/dplkabc" || result.RedirectURL != "" {
		t.Fatalf("unexpected qr/redirect %q %q", result.QRCodeURL, result.RedirectURL)
	}
	if got := result.Payload[PayloadPayAmount]; got != "14.0099" {
		t.Fatalf("pay_amount = %v, want the only free sub-cent suffix 14.0099", got)
	}
	if result.Payload[PayloadBinanceUID] != "123456789" || result.Payload[PayloadPayCurrency] != "USDT" || result.Payload[PayloadBaseAmount] != "14.00" {
		t.Fatalf("unexpected payload %+v", result.Payload)
	}
	if result.Payload["exchange_rate"] != "0.14" || result.Payload["original_amount"] != "100" || result.Payload["original_currency"] != "CNY" {
		t.Fatalf("missing exchange snapshot %+v", result.Payload)
	}
}

func TestBinancePayAdapter_CreatePaymentRejectsRedirect(t *testing.T) {
	_, err := NewBinancePayAdapter().CreatePayment(context.Background(), baseConfig(""), paymentcontract.GatewayCreateInput{
		Amount:   money.FromDecimal(decimal.NewFromInt(1)),
		Currency: "USDT",
		Extra:    jsonmap.JSON{"interaction_mode": constants.PaymentInteractionRedirect},
	})
	if !errors.Is(err, paymentcontract.ErrGatewayConfigInvalid) {
		t.Fatalf("expected config invalid, got %v", err)
	}
}

func TestBinancePayAdapter_MatchTransfers(t *testing.T) {
	now := time.Now()
	created := now.Add(-5 * time.Minute)
	expires := now.Add(10 * time.Minute)
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		fmt.Fprintf(w, `{"success":true,"data":[
			{"orderId":"287000000000000001","transactionId":"P_1","orderType":"C2C","transactionTime":%d,
			 "amount":"14.0037","currency":"USDT","counterpartyId":42,"payerInfo":{"name":"Alice","binanceId":42}}]}`,
			created.Add(time.Minute).UnixMilli())
	}))
	defer server.Close()

	adapter := &binancePayAdapter{client: &binancepay.Client{HTTPClient: server.Client()}}
	matches, err := adapter.MatchTransfers(context.Background(), baseConfig(server.URL), []paymentcontract.GatewayTransferCandidate{
		{PaymentID: 7, CreatedAt: created, ExpiresAt: &expires, Payload: jsonmap.JSON{PayloadPayAmount: "14.0037", PayloadPayCurrency: "USDT"}},
		{PaymentID: 8, CreatedAt: created, ExpiresAt: &expires, Payload: jsonmap.JSON{PayloadPayAmount: "14.0038", PayloadPayCurrency: "USDT"}},
	}, now)
	if err != nil {
		t.Fatalf("MatchTransfers: %v", err)
	}
	if calls != 1 || len(matches) != 1 {
		t.Fatalf("calls=%d matches=%+v", calls, matches)
	}
	match := matches[0]
	if match.PaymentID != 7 || match.TransferRef != "287000000000000001" || match.PaidAt == nil {
		t.Fatalf("unexpected match %+v", match)
	}
	if match.Payload["actual_amount"] != "14.0037" || match.Payload["payer_binance_id"] != "42" || match.Payload["binance_txn_id"] != "P_1" {
		t.Fatalf("unexpected match payload %+v", match.Payload)
	}
}

func TestBinancePayAdapter_MatchTransfersIgnoresNonReceivableOrderTypes(t *testing.T) {
	now := time.Now()
	created := now.Add(-5 * time.Minute)
	expires := now.Add(10 * time.Minute)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		at := created.Add(time.Minute).UnixMilli()
		fmt.Fprintf(w, `{"success":true,"data":[
			{"orderId":"R1","orderType":"PAY_REFUND","transactionTime":%d,"amount":"14.0037","currency":"USDT"},
			{"orderId":"B1","orderType":"CRYPTO_BOX","transactionTime":%d,"amount":"14.0037","currency":"USDT"},
			{"orderId":"H1","orderType":"C2C_HOLDING_RF","transactionTime":%d,"amount":"14.0037","currency":"USDT"}]}`, at, at, at)
	}))
	defer server.Close()

	adapter := &binancePayAdapter{client: &binancepay.Client{HTTPClient: server.Client()}}
	matches, err := adapter.MatchTransfers(context.Background(), baseConfig(server.URL), []paymentcontract.GatewayTransferCandidate{
		{PaymentID: 7, CreatedAt: created, ExpiresAt: &expires, Payload: jsonmap.JSON{PayloadPayAmount: "14.0037", PayloadPayCurrency: "USDT"}},
	}, now)
	if err != nil {
		t.Fatalf("MatchTransfers: %v", err)
	}
	if len(matches) != 0 {
		t.Fatalf("non-C2C transactions must not confirm payments, got %+v", matches)
	}
}

func TestBinancePayAdapter_TransferMatchKey(t *testing.T) {
	adapter := &binancePayAdapter{}
	cases := []struct {
		payload jsonmap.JSON
		want    string
	}{
		{jsonmap.JSON{PayloadPayAmount: "14.0037", PayloadPayCurrency: "usdt"}, "USDT:14.0037"},
		{jsonmap.JSON{PayloadPayAmount: "14.00370", PayloadPayCurrency: "USDT"}, "USDT:14.0037"},
		{jsonmap.JSON{PayloadPayAmount: "14.1", PayloadPayCurrency: "USDT"}, "USDT:14.1000"},
		{jsonmap.JSON{PayloadPayCurrency: "USDT"}, ""},
		{jsonmap.JSON{PayloadPayAmount: "abc", PayloadPayCurrency: "USDT"}, ""},
		{nil, ""},
	}
	for _, tc := range cases {
		if got := adapter.TransferMatchKey(tc.payload); got != tc.want {
			t.Fatalf("TransferMatchKey(%v) = %q, want %q", tc.payload, got, tc.want)
		}
	}
}

func TestBinancePayAdapter_MatchTransfersSkipsRequestWithoutCandidates(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("binance should not be called without candidates")
	}))
	defer server.Close()
	adapter := &binancePayAdapter{client: &binancepay.Client{HTTPClient: server.Client()}}
	matches, err := adapter.MatchTransfers(context.Background(), baseConfig(server.URL), []paymentcontract.GatewayTransferCandidate{
		{PaymentID: 1, CreatedAt: time.Now(), Payload: jsonmap.JSON{}},
	}, time.Now())
	if err != nil || len(matches) != 0 {
		t.Fatalf("matches=%+v err=%v", matches, err)
	}
}

func TestBinancePayAdapter_MatchTransfersMapsRequestError(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":-2015,"msg":"Invalid API-key"}`))
	}))
	defer server.Close()
	adapter := &binancePayAdapter{client: &binancepay.Client{HTTPClient: server.Client()}}
	_, err := adapter.MatchTransfers(context.Background(), baseConfig(server.URL), []paymentcontract.GatewayTransferCandidate{
		{PaymentID: 1, CreatedAt: time.Now(), Payload: jsonmap.JSON{PayloadPayAmount: "1.0001"}},
	}, time.Now())
	if !errors.Is(err, paymentcontract.ErrGatewayRequestFailed) {
		t.Fatalf("expected request failed, got %v", err)
	}
}
