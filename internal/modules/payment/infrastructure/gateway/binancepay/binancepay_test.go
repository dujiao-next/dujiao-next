package binancepay

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testConfig(apiBase string) *Config {
	return &Config{
		APIKey:       "test-key",
		APISecret:    "test-secret",
		BinanceUID:   "123456789",
		Currency:     "usdt",
		ExchangeRate: "0.14",
		APIBase:      apiBase,
	}
}

func TestSignMatchesBinanceDocExample(t *testing.T) {
	// 币安官方文档 SIGNED 接口示例。
	secret := "NhqPtmdSJYdKjVHjA7PZj4Mge3R5YNiP1e3UZjInClVN65XAbvqqM6A7H5fATj0j"
	query := "symbol=LTCBTC&side=BUY&type=LIMIT&timeInForce=GTC&quantity=1&price=0.1&recvWindow=5000&timestamp=1499827319559"
	want := "c8db56825ae71d6d79447849e617115f4a920fa2acdcab2b053c4b2838bd6b71"
	if got := Sign(secret, query); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}

func TestValidateConfig(t *testing.T) {
	valid := testConfig("")
	if err := ValidateConfig(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	if valid.Currency != "USDT" || valid.APIBase != DefaultAPIBase {
		t.Fatalf("normalize failed: currency=%s api_base=%s", valid.Currency, valid.APIBase)
	}

	cases := map[string]func(*Config){
		"missing key":        func(c *Config) { c.APIKey = "" },
		"missing secret":     func(c *Config) { c.APISecret = " " },
		"uid not digits":     func(c *Config) { c.BinanceUID = "abc123" },
		"http receive link":  func(c *Config) { c.ReceiveLink = "http://app.binance.com/qr/x" },
		"bad currency":       func(c *Config) { c.Currency = "US-DT" },
		"negative rate":      func(c *Config) { c.ExchangeRate = "-1" },
		"scientific rate":    func(c *Config) { c.ExchangeRate = "1e2" },
		"http api base":      func(c *Config) { c.APIBase = "http://api.binance.com" },
		"api base not a url": func(c *Config) { c.APIBase = "binance" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := testConfig("")
			mutate(cfg)
			if err := ValidateConfig(cfg); !errors.Is(err, ErrConfigInvalid) {
				t.Fatalf("expected ErrConfigInvalid, got %v", err)
			}
		})
	}
}

func TestConvertAmount(t *testing.T) {
	cfg := testConfig("")
	cfg.Normalize()
	got, err := ConvertAmount(cfg, "100", "CNY")
	if err != nil || got != "14.00" {
		t.Fatalf("ConvertAmount(100 CNY) = %q, %v; want 14.00", got, err)
	}
	got, err = ConvertAmount(cfg, "12.345", "usdt")
	if err != nil || got != "12.35" {
		t.Fatalf("ConvertAmount same currency = %q, %v; want 12.35", got, err)
	}
	cfg.ExchangeRate = ""
	if _, err := ConvertAmount(cfg, "1", "CNY"); !errors.Is(err, ErrConfigInvalid) {
		t.Fatalf("missing exchange rate should fail, got %v", err)
	}
	if _, err := ConvertAmount(cfg, "0", "USDT"); !errors.Is(err, ErrConfigInvalid) {
		t.Fatalf("zero amount should fail, got %v", err)
	}
}

func TestAllocatePayAmountPrefersSubCentSuffix(t *testing.T) {
	got, err := AllocatePayAmount("10.00", nil, func(int) int { return 36 })
	if err != nil || got != "10.0037" {
		t.Fatalf("AllocatePayAmount = %q, %v; want 10.0037", got, err)
	}
}

func TestAllocatePayAmountSkipsUsed(t *testing.T) {
	inUse := []string{"10.0037", "10.0038"}
	calls := 0
	got, err := AllocatePayAmount("10", inUse, func(int) int {
		calls++
		if calls <= 2 {
			return 36 + calls - 1 // 10.0037, 10.0038 均已占用
		}
		return 0
	})
	if err != nil || got != "10.0001" {
		t.Fatalf("AllocatePayAmount = %q, %v; want 10.0001", got, err)
	}
}

func TestAllocatePayAmountExtendsThenExhausts(t *testing.T) {
	var inUse []string
	for k := 1; k <= 99; k++ {
		inUse = append(inUse, fmt.Sprintf("5.%04d", k))
	}
	got, err := AllocatePayAmount("5", inUse, func(int) int { return 0 })
	if err != nil || got != "5.0100" {
		t.Fatalf("expected extension to 5.0100, got %q, %v", got, err)
	}
	for k := 100; k <= 999; k++ {
		inUse = append(inUse, fmt.Sprintf("5.%04d", k))
	}
	if _, err := AllocatePayAmount("5", inUse, nil); !errors.Is(err, ErrAllocExhausted) {
		t.Fatalf("expected ErrAllocExhausted, got %v", err)
	}
}

func TestMatchTransactions(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	created := now.Add(-10 * time.Minute)
	expires := now.Add(5 * time.Minute)
	candidates := []Candidate{
		{PaymentID: 1, PayAmount: "10.0037", Currency: "USDT", CreatedAt: created, ExpiresAt: &expires},
		{PaymentID: 2, PayAmount: "20.0001", Currency: "USDT", CreatedAt: created, ExpiresAt: &expires},
		// 3 与 4 金额相同：歧义，不应匹配。
		{PaymentID: 3, PayAmount: "30.0005", Currency: "USDT", CreatedAt: created, ExpiresAt: &expires},
		{PaymentID: 4, PayAmount: "30.0005", Currency: "USDT", CreatedAt: created, ExpiresAt: &expires},
	}
	at := func(d time.Duration) int64 { return created.Add(d).UnixMilli() }
	txns := []Transaction{
		{OrderType: "C2C", OrderID: "A1", Amount: "10.0037", Currency: "USDT", TransactionTime: at(time.Minute)},
		{OrderType: "C2C", OrderID: "A2", Amount: "10.0037", Currency: "USDT", TransactionTime: at(2 * time.Minute)}, // 重复付款，不再匹配
		{OrderType: "C2C", OrderID: "B1", Amount: "20.0001", Currency: "USDC", TransactionTime: at(time.Minute)},     // 币种不符
		{OrderType: "C2C", OrderID: "B2", Amount: "-20.0001", Currency: "USDT", TransactionTime: at(time.Minute)},    // 转出
		{OrderType: "C2C", OrderID: "B3", Amount: "20.0001", Currency: "USDT", TransactionTime: at(-time.Hour)},      // 早于建单
		{OrderType: "C2C", OrderID: "", Amount: "20.0001", Currency: "USDT", TransactionTime: at(time.Minute)},       // 无 orderId
		{OrderType: "C2C", OrderID: "C1", Amount: "30.0005", Currency: "USDT", TransactionTime: at(time.Minute)},
		{OrderType: "C2C", OrderID: "B4", Amount: "20.00010", Currency: "usdt", TransactionTime: at(3 * time.Minute)},
	}
	matches := MatchTransactions(candidates, txns, now)
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches, got %+v", matches)
	}
	if matches[0].PaymentID != 1 || matches[0].Transaction.OrderID != "A1" {
		t.Fatalf("unexpected first match %+v", matches[0])
	}
	if matches[1].PaymentID != 2 || matches[1].Transaction.OrderID != "B4" {
		t.Fatalf("unexpected second match %+v", matches[1])
	}
}

func TestMatchTransactionsRespectsExpiryGrace(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	created := now.Add(-3 * time.Hour)
	expires := created.Add(15 * time.Minute)
	candidates := []Candidate{{PaymentID: 9, PayAmount: "1.0001", Currency: "USDT", CreatedAt: created, ExpiresAt: &expires}}

	late := []Transaction{{OrderType: "C2C", OrderID: "L", Amount: "1.0001", Currency: "USDT", TransactionTime: expires.Add(ExpiredGrace + time.Hour).UnixMilli()}}
	if got := MatchTransactions(candidates, late, now); len(got) != 0 {
		t.Fatalf("payment after grace should not match: %+v", got)
	}
	inGrace := []Transaction{{OrderType: "C2C", OrderID: "G", Amount: "1.0001", Currency: "USDT", TransactionTime: expires.Add(10 * time.Minute).UnixMilli()}}
	if got := MatchTransactions(candidates, inGrace, now); len(got) != 1 {
		t.Fatalf("payment within grace should match: %+v", got)
	}
}

func TestMatchTransactionsOnlyAcceptsReceivableOrderTypes(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	created := now.Add(-10 * time.Minute)
	expires := now.Add(5 * time.Minute)
	candidates := []Candidate{{PaymentID: 7, PayAmount: "12.0042", Currency: "USDT", CreatedAt: created, ExpiresAt: &expires}}
	txTime := created.Add(time.Minute).UnixMilli()

	// 这些类型的正向流水不是买家付款（退款退回、红包、待领取转账退回、商户收单等），金额命中也不能确认。
	for _, orderType := range []string{"PAY", "PAY_REFUND", "CRYPTO_BOX", "CRYPTO_BOX_RF", "C2C_HOLDING", "C2C_HOLDING_RF", "PAYOUT", "REMITTANCE", "", "UNKNOWN"} {
		txns := []Transaction{{OrderID: "X-" + orderType, OrderType: orderType, Amount: "12.0042", Currency: "USDT", TransactionTime: txTime}}
		if got := MatchTransactions(candidates, txns, now); len(got) != 0 {
			t.Fatalf("orderType %q must not confirm a payment, got %+v", orderType, got)
		}
	}

	// 非收款类型的流水不占用支付：同一金额随后的 C2C 收款仍然能匹配。
	txns := []Transaction{
		{OrderID: "R1", OrderType: "PAY_REFUND", Amount: "12.0042", Currency: "USDT", TransactionTime: txTime},
		{OrderID: "C1", OrderType: " c2c ", Amount: "12.0042", Currency: "USDT", TransactionTime: txTime + 1000},
	}
	got := MatchTransactions(candidates, txns, now)
	if len(got) != 1 || got[0].PaymentID != 7 || got[0].Transaction.OrderID != "C1" {
		t.Fatalf("C2C receipt should match after ignoring refund, got %+v", got)
	}
}

func TestIsReceivableOrderType(t *testing.T) {
	cases := map[string]bool{"C2C": true, "c2c": true, " C2C ": true, "PAY": false, "PAY_REFUND": false, "C2C_HOLDING_RF": false, "": false}
	for input, want := range cases {
		if got := IsReceivableOrderType(input); got != want {
			t.Fatalf("IsReceivableOrderType(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestListTransactionsSignsRequest(t *testing.T) {
	now := time.UnixMilli(1_750_000_000_000)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != payTransactionsPath {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if got := r.Header.Get(headerAPIKey); got != "test-key" {
			t.Errorf("api key header = %q", got)
		}
		raw := r.URL.RawQuery
		idx := strings.LastIndex(raw, "&signature=")
		if idx < 0 {
			t.Fatalf("missing signature in %s", raw)
		}
		if got, want := raw[idx+len("&signature="):], Sign("test-secret", raw[:idx]); got != want {
			t.Errorf("signature = %s, want %s", got, want)
		}
		q, _ := url.ParseQuery(raw[:idx])
		if q.Get("timestamp") != strconv.FormatInt(now.UnixMilli(), 10) || q.Get("limit") != "100" || q.Get("recvWindow") != recvWindow {
			t.Errorf("unexpected query %v", q)
		}
		_, _ = w.Write([]byte(`{"code":"000000","message":"success","success":true,"data":[
			{"orderId":"287000000000000001","orderType":"C2C","transactionId":"P_1","transactionTime":1750000000000,
			 "amount":"10.0037","currency":"USDT","note":"","counterpartyId":42,"payerInfo":{"name":"Alice","binanceId":42}}]}`))
	}))
	defer server.Close()

	client := &Client{HTTPClient: server.Client(), Now: func() time.Time { return now }}
	txns, err := client.ListTransactions(context.Background(), testConfig(server.URL), now.Add(-time.Hour), time.Time{}, pageLimit)
	if err != nil {
		t.Fatalf("ListTransactions: %v", err)
	}
	if len(txns) != 1 || txns[0].OrderID != "287000000000000001" || txns[0].PayerInfo.BinanceID != 42 || txns[0].Amount != "10.0037" {
		t.Fatalf("unexpected transactions %+v", txns)
	}
}

func TestListTransactionsErrors(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
		want   error
	}{
		"http error":  {status: http.StatusUnauthorized, body: `{"code":-2015,"msg":"Invalid API-key"}`, want: ErrRequestFailed},
		"not success": {status: http.StatusOK, body: `{"code":"1","message":"nope","success":false}`, want: ErrResponseInvalid},
		"bad json":    {status: http.StatusOK, body: `not json`, want: ErrResponseInvalid},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client := &Client{HTTPClient: server.Client()}
			if _, err := client.ListTransactions(context.Background(), testConfig(server.URL), time.Time{}, time.Time{}, 1); !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestFetchSincePagesAndDedupes(t *testing.T) {
	since := time.UnixMilli(1_000_000)
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var b strings.Builder
		b.WriteString(`{"success":true,"data":[`)
		if r.URL.Query().Get("endTime") == "" {
			// 第一页：满 100 条，时间 2_000_100 .. 2_000_001
			for i := 0; i < pageLimit; i++ {
				if i > 0 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"orderId":"o%d","amount":"1","currency":"USDT","transactionTime":%d}`, i, 2_000_100-i)
			}
		} else {
			if got := r.URL.Query().Get("endTime"); got != "2000000" {
				t.Errorf("endTime = %s, want 2000000", got)
			}
			// 第二页：一条重复 + 一条新数据
			b.WriteString(`{"orderId":"o0","amount":"1","currency":"USDT","transactionTime":2000100},`)
			b.WriteString(`{"orderId":"old","amount":"1","currency":"USDT","transactionTime":1500000}`)
		}
		b.WriteString(`]}`)
		_, _ = w.Write([]byte(b.String()))
	}))
	defer server.Close()

	client := &Client{HTTPClient: server.Client()}
	txns, err := client.FetchSince(context.Background(), testConfig(server.URL), since)
	if err != nil {
		t.Fatalf("FetchSince: %v", err)
	}
	if calls != 2 || len(txns) != pageLimit+1 {
		t.Fatalf("calls=%d len=%d", calls, len(txns))
	}
	if txns[0].OrderID != "old" {
		t.Fatalf("results should be sorted ascending, first=%s", txns[0].OrderID)
	}
}
