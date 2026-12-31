package turnstile

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dujiao-next/internal/modules/captcha/contract"
	settingssecurity "github.com/dujiao-next/internal/modules/settings/schema/security"
)

func TestClientPostsSiteverifyForm(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method got %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		if r.Form.Get("secret") != "secret-1" || r.Form.Get("response") != "token-1" || r.Form.Get("remoteip") != "127.0.0.1" {
			t.Errorf("unexpected form: %v", r.Form)
		}
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	t.Cleanup(server.Close)

	err := New().Verify(settingssecurity.CaptchaTurnstileSetting{
		SecretKey: "secret-1",
		VerifyURL: server.URL,
		TimeoutMS: 2000,
	}, "token-1", "127.0.0.1", "")
	if err != nil {
		t.Fatalf("verify failed: %v", err)
	}
}

func TestClientMapsRejectedToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":false,"error-codes":["invalid-input-response"]}`))
	}))
	t.Cleanup(server.Close)

	err := New().Verify(settingssecurity.CaptchaTurnstileSetting{
		SecretKey: "secret-1",
		VerifyURL: server.URL,
		TimeoutMS: 2000,
	}, "bad-token", "", "")
	if !errors.Is(err, contract.ErrInvalid) {
		t.Fatalf("rejected token error got %v", err)
	}
}

func TestClientChecksHostnameWhenExpected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"hostname":"shop.reseller.test"}`))
	}))
	t.Cleanup(server.Close)

	cfg := settingssecurity.CaptchaTurnstileSetting{
		SecretKey: "secret-1",
		VerifyURL: server.URL,
		TimeoutMS: 2000,
	}

	// 大小写、端口、尾点差异应视为同一域名。
	for _, expected := range []string{"shop.reseller.test", "SHOP.Reseller.Test", "shop.reseller.test:8443", "shop.reseller.test."} {
		if err := New().Verify(cfg, "token-1", "", expected); err != nil {
			t.Fatalf("expected hostname %q to match, got %v", expected, err)
		}
	}

	// 其他域名（含 Always-Passes 测试密钥返回的 example.com）必须拒绝。
	for _, expected := range []string{"example.com", "other.reseller.test"} {
		if err := New().Verify(cfg, "token-1", "", expected); !errors.Is(err, contract.ErrInvalid) {
			t.Fatalf("expected hostname %q to be rejected, got %v", expected, err)
		}
	}

	// 未指定期望域名时不做 hostname 校验（主站沿用全局配置的原有行为）。
	if err := New().Verify(cfg, "token-1", "", ""); err != nil {
		t.Fatalf("empty expected hostname should skip hostname check, got %v", err)
	}
}

func TestClientRejectsMissingHostnameWhenExpected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	t.Cleanup(server.Close)

	err := New().Verify(settingssecurity.CaptchaTurnstileSetting{
		SecretKey: "secret-1",
		VerifyURL: server.URL,
		TimeoutMS: 2000,
	}, "token-1", "", "shop.reseller.test")
	if !errors.Is(err, contract.ErrInvalid) {
		t.Fatalf("missing hostname must be rejected, got %v", err)
	}
}
