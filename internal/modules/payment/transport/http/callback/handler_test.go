package paymentcallbackhttp

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dujiao-next/internal/constants"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/gin-gonic/gin"
)

func TestPaymentCallbackRejectsUnknownPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback", strings.NewReader(`{"payment_id":1,"status":"success"}`))
	c.Request.Header.Set("Content-Type", "application/json")

	(&Handler{}).PaymentCallback(c)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status %d, got %d", http.StatusNotFound, w.Code)
	}
}

func TestParseCallbackFormNormalizesNonStandardQuery(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, target := range map[string]string{
		"semicolon separator":    "/api/v1/payments/callback?pid=2026;out_trade_no=ORDER-1;trade_status=TRADE_SUCCESS;sign=abc",
		"html escaped ampersand": "/api/v1/payments/callback?pid=2026&amp;out_trade_no=ORDER-1&amp;trade_status=TRADE_SUCCESS&amp;sign=abc",
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, target, nil)
			form, err := parseCallbackForm(c)
			if err != nil {
				t.Fatalf("parse callback form failed: %v", err)
			}
			for key, want := range map[string]string{"out_trade_no": "ORDER-1", "trade_status": "TRADE_SUCCESS", "sign": "abc"} {
				if got := getFirstValue(form, key); got != want {
					t.Fatalf("unexpected %s: %q", key, got)
				}
			}
		})
	}
}

func TestParseCallbackFormPrefersSignedPostForm(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback?channel_id=999",
		strings.NewReader("out_trade_no=ORDER-POST&trade_status=TRADE_SUCCESS&sign=abc&notify_id=n1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req

	form, err := parseCallbackForm(c)
	if err != nil {
		t.Fatalf("parse callback form failed: %v", err)
	}
	if got := getFirstValue(form, "out_trade_no"); got != "ORDER-POST" {
		t.Fatalf("unexpected out_trade_no: %s", got)
	}
	if got := getFirstValue(form, "channel_id"); got != "" {
		t.Fatalf("expected query param excluded from signed form, got %s", got)
	}
}

func TestWechatCallbackFeatureGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"id":"EV-1","resource":{"algorithm":"AEAD_AES_256_GCM"}}`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback", strings.NewReader(body))
	for key, value := range map[string]string{
		"Wechatpay-Signature": "mock-sign", "Wechatpay-Timestamp": "1760000000",
		"Wechatpay-Nonce": "mock-nonce", "Wechatpay-Serial": "mock-serial",
	} {
		c.Request.Header.Set(key, value)
	}
	if !isWechatCallbackRequest(c, []byte(body)) {
		t.Fatal("expected wechat callback request")
	}
	c.Request.Header.Del("Wechatpay-Signature")
	if isWechatCallbackRequest(c, []byte(body)) {
		t.Fatal("expected missing header to reject wechat callback")
	}
}

func TestEpusdtFeatureGuardFallsThroughWithoutPID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for name, body := range map[string]string{
		"bepusdt payload": `{"trade_id":"t1","order_id":"o1","status":2,"signature":"x"}`,
		"empty payload":   "",
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback", bytes.NewBufferString(body))
			if handled := (&Handler{}).handleEpusdtCallback(c); handled {
				t.Fatal("expected epusdt feature guard to fall through")
			}
		})
	}
}

type stubCallbackService struct {
	fn func(channel *paymentdomain.PaymentChannel, form map[string][]string, body []byte) (*paymentdomain.Payment, error)
}

func (s stubCallbackService) HandleSyncCallback(channel *paymentdomain.PaymentChannel, form map[string][]string, body []byte) (*paymentdomain.Payment, error) {
	return s.fn(channel, form, body)
}

func (s stubCallbackService) HandleWechatWebhook(WechatWebhookInput) (*paymentdomain.Payment, string, error) {
	return nil, "", nil
}

type stubCallbackPayments map[string]*paymentdomain.Payment

func (s stubCallbackPayments) GetByGatewayOrderNo(gatewayOrderNo string) (*paymentdomain.Payment, error) {
	return s[gatewayOrderNo], nil
}

func (s stubCallbackPayments) GetLatestByProviderRef(string) (*paymentdomain.Payment, error) {
	return nil, nil
}

type stubCallbackChannels map[uint]*paymentdomain.PaymentChannel

func (s stubCallbackChannels) GetByID(id uint) (*paymentdomain.PaymentChannel, error) {
	return s[id], nil
}

type recordedAlert struct {
	method   string
	path     string
	clientIP string
	data     jsonmap.JSON
}

type stubAlertRecorder struct {
	alerts []recordedAlert
}

func (r *stubAlertRecorder) EnqueuePaymentExceptionAlert(method, path, clientIP string, data jsonmap.JSON) error {
	r.alerts = append(r.alerts, recordedAlert{method: method, path: path, clientIP: clientIP, data: data})
	return nil
}

func TestEpayCallbackPayerIPMismatchReturnsSuccessAndAlerts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	alerts := &stubAlertRecorder{}
	h := NewHandler(
		stubCallbackService{
			fn: func(channel *paymentdomain.PaymentChannel, form map[string][]string, body []byte) (*paymentdomain.Payment, error) {
				return &paymentdomain.Payment{
					ID:            11,
					OrderID:       22,
					Status:        constants.PaymentStatusSuccess,
					ExceptionCode: constants.PaymentExceptionPayerIPMismatch,
					ProviderPayload: jsonmap.JSON{
						"payer_ip_check": jsonmap.JSON{
							"checked":  true,
							"order_ip": "203.0.113.10",
							"payer_ip": "198.51.100.99",
							"reason":   "支付 IP 与下单 IP 不一致，已拒绝完成订单",
						},
					},
				}, nil
			},
		},
		stubCallbackPayments{
			"ORD-EPAY-1": {ID: 11, OrderID: 22, ChannelID: 5},
		},
		stubCallbackChannels{
			5: {ID: 5, ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay},
		},
		alerts,
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback",
		strings.NewReader("pid=1001&out_trade_no=ORD-EPAY-1&trade_no=T1&trade_status=TRADE_SUCCESS&money=10.00&sign=abc"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req

	if handled := h.handleEpayCallback(c); !handled {
		t.Fatal("expected epay callback handled")
	}
	if w.Code != http.StatusOK || w.Body.String() != constants.EpayCallbackSuccess {
		t.Fatalf("unexpected response code=%d body=%q", w.Code, w.Body.String())
	}
	if len(alerts.alerts) != 1 {
		t.Fatalf("expected 1 alert, got %d", len(alerts.alerts))
	}
	alert := alerts.alerts[0].data
	if alert["alert_type"] != "epay_payer_ip_mismatch" ||
		alert["order_ip"] != "203.0.113.10" ||
		alert["payer_ip"] != "198.51.100.99" ||
		alert["reason"] == "" {
		t.Fatalf("unexpected alert data: %#v", alert)
	}
}

func TestEpayCallbackQueryFailureReturnsFailAndAlerts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	alerts := &stubAlertRecorder{}
	h := NewHandler(
		stubCallbackService{
			fn: func(channel *paymentdomain.PaymentChannel, form map[string][]string, body []byte) (*paymentdomain.Payment, error) {
				return nil, errors.New("payment gateway request failed")
			},
		},
		stubCallbackPayments{
			"ORD-EPAY-2": {ID: 12, OrderID: 23, ChannelID: 5},
		},
		stubCallbackChannels{
			5: {ID: 5, ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay},
		},
		alerts,
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback",
		strings.NewReader("pid=1001&out_trade_no=ORD-EPAY-2&trade_no=T2&trade_status=TRADE_SUCCESS&money=10.00&sign=abc"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req

	if handled := h.handleEpayCallback(c); !handled {
		t.Fatal("expected epay callback handled")
	}
	if w.Code != http.StatusOK || w.Body.String() != constants.EpayCallbackFail {
		t.Fatalf("unexpected response code=%d body=%q", w.Code, w.Body.String())
	}
	if len(alerts.alerts) != 1 || alerts.alerts[0].data["alert_type"] != "epay_callback_handle_failed" {
		t.Fatalf("unexpected alerts: %#v", alerts.alerts)
	}
}

func TestEpayCallbackDuplicateSuccessDoesNotRequeueIPMismatchAlert(t *testing.T) {
	gin.SetMode(gin.TestMode)
	alerts := &stubAlertRecorder{}
	h := NewHandler(
		stubCallbackService{
			fn: func(channel *paymentdomain.PaymentChannel, form map[string][]string, body []byte) (*paymentdomain.Payment, error) {
				return &paymentdomain.Payment{
					ID:            13,
					OrderID:       24,
					Status:        constants.PaymentStatusSuccess,
					ExceptionCode: constants.PaymentExceptionPayerIPMismatch,
				}, nil
			},
		},
		stubCallbackPayments{
			"ORD-EPAY-DUP": {ID: 13, OrderID: 24, ChannelID: 5, Status: constants.PaymentStatusSuccess, ExceptionCode: constants.PaymentExceptionPayerIPMismatch},
		},
		stubCallbackChannels{
			5: {ID: 5, ProviderType: constants.PaymentProviderEpay, ChannelType: constants.PaymentChannelTypeAlipay},
		},
		alerts,
	)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/callback",
		strings.NewReader("pid=1001&out_trade_no=ORD-EPAY-DUP&trade_no=T3&trade_status=TRADE_SUCCESS&money=10.00&sign=abc"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req

	if handled := h.handleEpayCallback(c); !handled {
		t.Fatal("expected epay callback handled")
	}
	if w.Code != http.StatusOK || w.Body.String() != constants.EpayCallbackSuccess {
		t.Fatalf("unexpected response code=%d body=%q", w.Code, w.Body.String())
	}
	if len(alerts.alerts) != 0 {
		t.Fatalf("expected 0 alerts on duplicate already-success callback, got %d (%#v)", len(alerts.alerts), alerts.alerts)
	}
}
