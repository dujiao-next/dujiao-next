package stripe

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
)

func TestParseAndValidateConfig(t *testing.T) {
	cfg, err := ParseConfig(map[string]interface{}{
		"secret_key":           " sk_test_123 ",
		"webhook_secret":       " whsec_123 ",
		"success_url":          "https://example.com/payment?stripe_return=1",
		"cancel_url":           "https://example.com/payment?stripe_cancel=1",
		"payment_method_types": []interface{}{"card"},
	})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}
	if cfg.SecretKey != "sk_test_123" {
		t.Fatalf("unexpected secret key: %s", cfg.SecretKey)
	}
	if cfg.APIBaseURL != defaultAPIBaseURL {
		t.Fatalf("unexpected default api base url: %s", cfg.APIBaseURL)
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("validate config failed: %v", err)
	}
}

func TestCreatePaymentWeChatPayClientOption(t *testing.T) {
	tests := []struct {
		name               string
		paymentMethodTypes []interface{}
		expectClientOption bool
	}{
		{name: "WeChatPayWithCard", paymentMethodTypes: []interface{}{"card", "wechat_pay"}, expectClientOption: true},
		{name: "CardOnly", paymentMethodTypes: []interface{}{"card"}, expectClientOption: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var form url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ = url.ParseQuery(string(body))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"cs_test_123","url":"https://checkout.stripe.com/c/pay/cs_test_123","status":"open"}`))
			}))
			defer server.Close()

			cfg, err := ParseConfig(map[string]interface{}{
				"secret_key":           "sk_test_123",
				"webhook_secret":       "whsec_123",
				"success_url":          "https://example.com/payment?stripe_return=1",
				"cancel_url":           "https://example.com/payment?stripe_cancel=1",
				"api_base_url":         server.URL,
				"payment_method_types": tc.paymentMethodTypes,
			})
			if err != nil {
				t.Fatalf("parse config failed: %v", err)
			}

			result, err := CreatePayment(context.Background(), cfg, CreateInput{
				OrderNo:  "ORDER-1001",
				Amount:   "12.88",
				Currency: "CNY",
			})
			if err != nil {
				t.Fatalf("create payment failed: %v", err)
			}
			if result.SessionID != "cs_test_123" {
				t.Fatalf("unexpected session id: %s", result.SessionID)
			}
			clientOption := form.Get("payment_method_options[wechat_pay][client]")
			if tc.expectClientOption && clientOption != "web" {
				t.Fatalf("expected wechat_pay client option web, got %q, form: %v", clientOption, form)
			}
			if !tc.expectClientOption && clientOption != "" {
				t.Fatalf("unexpected wechat_pay client option: %q", clientOption)
			}
		})
	}
}

func TestCreatePaymentCustomerEmail(t *testing.T) {
	tests := []struct {
		name          string
		email         string
		expectSet     bool
		expectedValue string
	}{
		{name: "WithEmail", email: " user@example.com ", expectSet: true, expectedValue: "user@example.com"},
		{name: "EmptyEmail", email: "", expectSet: false},
		{name: "WhitespaceEmail", email: "   ", expectSet: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var form url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				form, _ = url.ParseQuery(string(body))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"cs_test_123","url":"https://checkout.stripe.com/c/pay/cs_test_123","status":"open"}`))
			}))
			defer server.Close()

			cfg, err := ParseConfig(map[string]interface{}{
				"secret_key":           "sk_test_123",
				"webhook_secret":       "whsec_123",
				"success_url":          "https://example.com/payment?stripe_return=1",
				"cancel_url":           "https://example.com/payment?stripe_cancel=1",
				"api_base_url":         server.URL,
				"payment_method_types": []interface{}{"card"},
			})
			if err != nil {
				t.Fatalf("parse config failed: %v", err)
			}

			_, err = CreatePayment(context.Background(), cfg, CreateInput{
				OrderNo:  "ORDER-1002",
				Amount:   "9.90",
				Currency: "CNY",
				Email:    tc.email,
			})
			if err != nil {
				t.Fatalf("create payment failed: %v", err)
			}
			got := form.Get("customer_email")
			if tc.expectSet && got != tc.expectedValue {
				t.Fatalf("expected customer_email %q, got %q", tc.expectedValue, got)
			}
			if !tc.expectSet && got != "" {
				t.Fatalf("expected no customer_email, got %q", got)
			}
		})
	}
}

func TestVerifyAndParseWebhookCheckoutCompleted(t *testing.T) {
	now := time.Unix(1760000000, 0)
	cfg := &Config{
		WebhookSecret:           "whsec_test_abc",
		WebhookToleranceSeconds: 300,
	}
	payload := map[string]interface{}{
		"id":   "evt_test_1",
		"type": "checkout.session.completed",
		"data": map[string]interface{}{
			"object": map[string]interface{}{
				"object":         "checkout.session",
				"id":             "cs_test_123",
				"payment_status": "paid",
				"currency":       "usd",
				"amount_total":   1288,
				"created":        now.Unix(),
				"metadata": map[string]interface{}{
					"order_no": "ORDER-1001",
				},
			},
		},
	}
	body, _ := json.Marshal(payload)
	sig := computeSignature(cfg.WebhookSecret, now.Unix(), body)
	headers := map[string]string{
		"Stripe-Signature": "t=1760000000,v1=" + sig,
	}

	result, err := VerifyAndParseWebhook(cfg, headers, body, now)
	if err != nil {
		t.Fatalf("verify and parse webhook failed: %v", err)
	}
	if result.EventType != "checkout.session.completed" {
		t.Fatalf("unexpected event type: %s", result.EventType)
	}
	if result.ProviderRef != "cs_test_123" {
		t.Fatalf("unexpected provider ref: %s", result.ProviderRef)
	}
	if result.Status != "success" {
		t.Fatalf("unexpected status: %s", result.Status)
	}
	if result.Amount != "12.88" {
		t.Fatalf("unexpected amount: %s", result.Amount)
	}
}

func TestVerifyAndParseWebhookInvalidSignature(t *testing.T) {
	now := time.Unix(1760000000, 0)
	cfg := &Config{
		WebhookSecret:           "whsec_test_abc",
		WebhookToleranceSeconds: 300,
	}
	payload := map[string]interface{}{
		"id":   "evt_test_1",
		"type": "checkout.session.completed",
		"data": map[string]interface{}{
			"object": map[string]interface{}{
				"object": "checkout.session",
				"id":     "cs_test_123",
			},
		},
	}
	body, _ := json.Marshal(payload)
	headers := map[string]string{
		"Stripe-Signature": "t=1760000000,v1=invalid-signature",
	}

	_, err := VerifyAndParseWebhook(cfg, headers, body, now)
	if err == nil {
		t.Fatalf("expected verify error")
	}
}

// TestValidateConfigEmptyPaymentMethodTypes 验证空 payment_method_types（使用 Dashboard 动态支付方式）可以通过校验。
func TestValidateConfigEmptyPaymentMethodTypes(t *testing.T) {
	cfg, err := ParseConfig(map[string]interface{}{
		"secret_key":     "sk_test_123",
		"webhook_secret": "whsec_123",
		"success_url":    "https://example.com/payment?stripe_return=1",
		"cancel_url":     "https://example.com/payment?stripe_cancel=1",
		// 不传 payment_method_types，对应用户在界面留空的场景
	})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}
	if err := ValidateConfig(cfg); err != nil {
		t.Fatalf("empty payment_method_types should be valid (dynamic payment methods): %v", err)
	}
	if len(cfg.PaymentMethodTypes) != 0 {
		t.Fatalf("expected empty PaymentMethodTypes after Normalize, got %v", cfg.PaymentMethodTypes)
	}
}

// TestCreatePaymentNilPaymentMethodTypes 验证 payment_method_types 为空时，CreatePayment 不向 Stripe 发送该参数。
func TestCreatePaymentNilPaymentMethodTypes(t *testing.T) {
	var form url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cs_test_456","url":"https://checkout.stripe.com/c/pay/cs_test_456","status":"open"}`))
	}))
	defer server.Close()

	cfg, err := ParseConfig(map[string]interface{}{
		"secret_key":     "sk_test_123",
		"webhook_secret": "whsec_123",
		"success_url":    "https://example.com/payment?stripe_return=1",
		"cancel_url":     "https://example.com/payment?stripe_cancel=1",
		"api_base_url":   server.URL,
		// 不传 payment_method_types
	})
	if err != nil {
		t.Fatalf("parse config failed: %v", err)
	}

	result, err := CreatePayment(context.Background(), cfg, CreateInput{
		OrderNo:  "ORDER-2001",
		Amount:   "9.90",
		Currency: "USD",
	})
	if err != nil {
		t.Fatalf("create payment failed: %v", err)
	}
	if result.SessionID != "cs_test_456" {
		t.Fatalf("unexpected session id: %s", result.SessionID)
	}
	// 新版 API 不允许携带 payment_method_types，验证请求中确实未发送。
	if form.Has("payment_method_types[]") || form.Has("allowed_payment_method_types[]") {
		t.Fatalf("unexpected payment method filter for dynamic checkout: %v", form)
	}
}

func TestCreatePaymentCheckoutMethodCompatibility(t *testing.T) {
	const removed = `{"error":{"type":"invalid_request_error","param":"payment_method_types","message":"Use allowed_payment_method_types instead."}}`
	for _, tc := range []struct {
		name        string
		methods     []string
		status      int
		response    string
		wantCalls   int32
		wantSuccess bool
	}{
		{"CardOnly", []string{"card"}, 400, removed, 2, true},
		{"Multiple", []string{"card", "wechat_pay"}, 400, removed, 2, true},
		{"Dynamic", nil, 400, removed, 1, false},
		{"InvalidMethod", []string{"card"}, 400, `{"error":{"type":"invalid_request_error","param":"payment_method_types","message":"Invalid payment method"}}`, 1, false},
		{"OtherParameter", []string{"card"}, 400, `{"error":{"type":"invalid_request_error","param":"currency","message":"allowed_payment_method_types"}}`, 1, false},
		{"ServerError", []string{"card"}, 500, removed, 1, false},
		{"RejectedAgain", []string{"card"}, 400, removed, 2, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if err := r.ParseForm(); err != nil {
					t.Error(err)
					w.WriteHeader(400)
					return
				}
				key, other := "payment_method_types[]", "allowed_payment_method_types[]"
				if n > 1 {
					key, other = other, key
				}
				if !slices.Equal(r.PostForm[key], tc.methods) || r.PostForm.Has(other) {
					t.Errorf("request %d: unexpected method filters: %v", n, r.PostForm)
				}
				if r.PostForm.Get("metadata[order_no]") != "ORDER-40" || r.PostForm.Get("line_items[0][price_data][unit_amount]") != "4000" {
					t.Error("order fields changed")
				}
				if slices.Contains(tc.methods, "wechat_pay") && r.PostForm.Get("payment_method_options[wechat_pay][client]") != "web" {
					t.Error("missing WeChat Pay client")
				}
				if n == 1 || !tc.wantSuccess {
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.response)
					return
				}
				_, _ = io.WriteString(w, `{"id":"cs_test_retry","url":"https://example.com/pay","status":"open"}`)
			}))
			defer server.Close()
			cfg := &Config{SecretKey: "sk_test_fixture", WebhookSecret: "whsec_fixture", APIBaseURL: server.URL, SuccessURL: "https://example.com/success", CancelURL: "https://example.com/cancel", PaymentMethodTypes: tc.methods}
			result, err := CreatePayment(context.Background(), cfg, CreateInput{OrderNo: "ORDER-40", Amount: "40.00", Currency: "CNY"})
			if calls.Load() != tc.wantCalls || (err == nil) != tc.wantSuccess {
				t.Fatalf("calls=%d err=%v", calls.Load(), err)
			}
			if tc.wantSuccess && result.SessionID != "cs_test_retry" {
				t.Fatalf("unexpected session ID: %s", result.SessionID)
			}
		})
	}
}

func TestMapPaymentIntentStatus(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{name: "Succeeded", input: stripePIStatusSucceeded, expect: constants.PaymentStatusSuccess},
		{name: "Processing", input: stripePIStatusProcessing, expect: constants.PaymentStatusPending},
		{name: "Canceled", input: stripePIStatusCanceled, expect: constants.PaymentStatusFailed},
		{name: "RequiresPaymentMethod", input: stripePIStatusReqPayMeth, expect: constants.PaymentStatusFailed},
		{name: "UnknownDefaultsPending", input: "unknown", expect: constants.PaymentStatusPending},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapPaymentIntentStatus(tc.input); got != tc.expect {
				t.Fatalf("unexpected status: got %s, want %s", got, tc.expect)
			}
		})
	}
}

func TestMapEventTypeStatus(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		expect    string
		ok        bool
	}{
		{name: "CheckoutCompleted", eventType: stripeEventCheckoutSessionCompleted, expect: constants.PaymentStatusSuccess, ok: true},
		{name: "CheckoutExpired", eventType: stripeEventCheckoutSessionExpired, expect: constants.PaymentStatusExpired, ok: true},
		{name: "CheckoutAsyncFailed", eventType: stripeEventCheckoutSessionAsyncPaymentFailed, expect: constants.PaymentStatusFailed, ok: true},
		{name: "PIProcessing", eventType: stripeEventPaymentIntentProcessing, expect: constants.PaymentStatusPending, ok: true},
		{name: "Unknown", eventType: "unknown.event", expect: "", ok: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := mapEventTypeStatus(tc.eventType)
			if ok != tc.ok {
				t.Fatalf("unexpected ok: got %v, want %v", ok, tc.ok)
			}
			if got != tc.expect {
				t.Fatalf("unexpected status: got %s, want %s", got, tc.expect)
			}
		})
	}
}

func TestMapCheckoutSessionStatus(t *testing.T) {
	tests := []struct {
		name          string
		paymentStatus string
		sessionStatus string
		expect        string
	}{
		{name: "PaidWins", paymentStatus: stripePaymentStatusPaid, sessionStatus: stripeSessionComplete, expect: constants.PaymentStatusSuccess},
		{name: "SessionExpired", paymentStatus: "", sessionStatus: stripeSessionExpired, expect: constants.PaymentStatusExpired},
		{name: "NoPaymentRequiredComplete", paymentStatus: stripePaymentNoRequired, sessionStatus: stripeSessionComplete, expect: constants.PaymentStatusSuccess},
		{name: "UnknownDefaultsPending", paymentStatus: "unpaid", sessionStatus: "open", expect: constants.PaymentStatusPending},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := mapCheckoutSessionStatus(tc.paymentStatus, tc.sessionStatus); got != tc.expect {
				t.Fatalf("unexpected status: got %s, want %s", got, tc.expect)
			}
		})
	}
}
