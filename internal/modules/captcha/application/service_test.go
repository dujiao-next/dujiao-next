package application

import (
	"context"
	"testing"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/captcha/contract"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	settingssecurity "github.com/dujiao-next/internal/modules/settings/schema/security"
)

type settingReaderStub struct {
	setting settingssecurity.CaptchaSetting
}

func (s settingReaderStub) GetCaptchaSetting(config.CaptchaConfig) (settingssecurity.CaptchaSetting, error) {
	return s.setting, nil
}

type turnstileStub struct {
	cfg      settingssecurity.CaptchaTurnstileSetting
	token    string
	clientIP string
}

func (s *turnstileStub) Verify(cfg settingssecurity.CaptchaTurnstileSetting, token, clientIP string) error {
	s.cfg = cfg
	s.token = token
	s.clientIP = clientIP
	return nil
}

func TestVerifyTurnstileDelegatesToVerifier(t *testing.T) {
	setting := settingssecurity.CaptchaSetting{
		Provider: constants.CaptchaProviderTurnstile,
		Scenes: settingssecurity.CaptchaSceneSetting{
			Login: true,
		},
		Turnstile: settingssecurity.CaptchaTurnstileSetting{
			SecretKey: "secret",
			VerifyURL: "https://captcha.example/verify",
			TimeoutMS: 2000,
		},
	}
	verifier := &turnstileStub{}
	service := NewService(settingReaderStub{setting: setting}, config.CaptchaConfig{}, verifier)

	err := service.Verify(context.Background(), constants.CaptchaSceneLogin, contract.VerifyPayload{TurnstileToken: " token-1 "}, " 127.0.0.1 ")
	if err != nil {
		t.Fatalf("verify failed: %v", err)
	}
	if verifier.token != "token-1" || verifier.clientIP != "127.0.0.1" || verifier.cfg.SecretKey != "secret" {
		t.Fatalf("turnstile input mismatch: token=%q ip=%q cfg=%#v", verifier.token, verifier.clientIP, verifier.cfg)
	}
}

func TestVerifyImageRequiresChallengePayload(t *testing.T) {
	setting := settingssecurity.CaptchaSetting{
		Provider: constants.CaptchaProviderImage,
		Scenes: settingssecurity.CaptchaSceneSetting{
			Login: true,
		},
	}
	service := NewService(settingReaderStub{setting: setting}, config.CaptchaConfig{}, &turnstileStub{})
	if err := service.Verify(context.Background(), constants.CaptchaSceneLogin, contract.VerifyPayload{}, ""); err != contract.ErrRequired {
		t.Fatalf("empty image captcha error got %v want ErrRequired", err)
	}
}

func TestVerifySkipsDisabledScene(t *testing.T) {
	setting := settingssecurity.CaptchaSetting{Provider: constants.CaptchaProviderTurnstile}
	service := NewService(settingReaderStub{setting: setting}, config.CaptchaConfig{}, nil)
	if err := service.Verify(context.Background(), constants.CaptchaSceneLogin, contract.VerifyPayload{}, ""); err != nil {
		t.Fatalf("disabled scene must skip captcha, got %v", err)
	}
}

type resellerCaptchaStub struct {
	setting *contract.ResellerCaptchaSetting
	err     error
}

func (s resellerCaptchaStub) GetResellerCaptcha(context.Context, uint) (*contract.ResellerCaptchaSetting, error) {
	return s.setting, s.err
}

func resellerContext(resellerID uint) context.Context {
	tenant := resellercontract.ResellerTenantContext("shop.reseller.test", resellerID, 100+resellerID, "shop.reseller.test")
	return resellercontract.WithTenantContext(context.Background(), tenant)
}

func TestVerifyResellerTurnstileUsesResellerSecret(t *testing.T) {
	global := settingssecurity.CaptchaSetting{
		Provider: constants.CaptchaProviderTurnstile,
		Scenes:   settingssecurity.CaptchaSceneSetting{Login: true},
		Turnstile: settingssecurity.CaptchaTurnstileSetting{
			SiteKey:   "global-site-key",
			SecretKey: "global-secret",
			VerifyURL: "https://captcha.example/verify",
			TimeoutMS: 2000,
		},
	}
	verifier := &turnstileStub{}
	service := NewService(settingReaderStub{setting: global}, config.CaptchaConfig{}, verifier)
	service.SetResellerCaptchaReader(resellerCaptchaStub{setting: &contract.ResellerCaptchaSetting{
		Mode:               resellercontract.CaptchaModeTurnstile,
		TurnstileSiteKey:   "reseller-site-key",
		TurnstileSecretKey: "reseller-secret",
	}})

	if err := service.Verify(resellerContext(7), constants.CaptchaSceneLogin, contract.VerifyPayload{TurnstileToken: "tok"}, "1.2.3.4"); err != nil {
		t.Fatalf("reseller verify failed: %v", err)
	}
	if verifier.cfg.SecretKey != "reseller-secret" || verifier.cfg.SiteKey != "reseller-site-key" {
		t.Fatalf("expected reseller turnstile config, got %#v", verifier.cfg)
	}

	// 主站请求仍然使用全局凭据。
	if err := service.Verify(context.Background(), constants.CaptchaSceneLogin, contract.VerifyPayload{TurnstileToken: "tok"}, "1.2.3.4"); err != nil {
		t.Fatalf("main verify failed: %v", err)
	}
	if verifier.cfg.SecretKey != "global-secret" {
		t.Fatalf("expected global secret for main site, got %#v", verifier.cfg)
	}
}

func TestResellerCaptchaModeNoneSkipsVerify(t *testing.T) {
	global := settingssecurity.CaptchaSetting{
		Provider:  constants.CaptchaProviderTurnstile,
		Scenes:    settingssecurity.CaptchaSceneSetting{Login: true},
		Turnstile: settingssecurity.CaptchaTurnstileSetting{SiteKey: "k", SecretKey: "s", TimeoutMS: 2000},
	}
	service := NewService(settingReaderStub{setting: global}, config.CaptchaConfig{}, &turnstileStub{})
	service.SetResellerCaptchaReader(resellerCaptchaStub{setting: &contract.ResellerCaptchaSetting{Mode: resellercontract.CaptchaModeNone}})

	ctx := resellerContext(9)
	if err := service.Verify(ctx, constants.CaptchaSceneLogin, contract.VerifyPayload{}, "1.2.3.4"); err != nil {
		t.Fatalf("disabled reseller captcha must skip verify, got %v", err)
	}
	public, err := service.GetPublicSetting(ctx)
	if err != nil {
		t.Fatalf("public setting failed: %v", err)
	}
	if public["provider"] != constants.CaptchaProviderNone {
		t.Fatalf("expected provider none for reseller, got %v", public["provider"])
	}
	mainPublic, err := service.GetPublicSetting(context.Background())
	if err != nil {
		t.Fatalf("main public setting failed: %v", err)
	}
	if mainPublic["provider"] != constants.CaptchaProviderTurnstile {
		t.Fatalf("main site provider must remain turnstile, got %v", mainPublic["provider"])
	}
}

func TestResellerCaptchaModeImageOverridesGlobalTurnstile(t *testing.T) {
	global := settingssecurity.CaptchaSetting{
		Provider:  constants.CaptchaProviderTurnstile,
		Scenes:    settingssecurity.CaptchaSceneSetting{Login: true},
		Turnstile: settingssecurity.CaptchaTurnstileSetting{SiteKey: "k", SecretKey: "s", TimeoutMS: 2000},
	}
	service := NewService(settingReaderStub{setting: global}, config.CaptchaConfig{}, &turnstileStub{})
	service.SetResellerCaptchaReader(resellerCaptchaStub{setting: &contract.ResellerCaptchaSetting{Mode: resellercontract.CaptchaModeImage}})

	ctx := resellerContext(11)
	public, err := service.GetPublicSetting(ctx)
	if err != nil {
		t.Fatalf("public setting failed: %v", err)
	}
	if public["provider"] != constants.CaptchaProviderImage {
		t.Fatalf("expected provider image for reseller, got %v", public["provider"])
	}
	if _, err := service.GenerateImageChallenge(ctx); err != nil {
		t.Fatalf("reseller image challenge should be available: %v", err)
	}
	if _, err := service.GenerateImageChallenge(context.Background()); err == nil {
		t.Fatalf("main site should still reject image challenge while provider is turnstile")
	}
}

func TestResellerCaptchaModeTurnstilePublishesSiteKeyOnly(t *testing.T) {
	global := settingssecurity.CaptchaSetting{
		Provider:  constants.CaptchaProviderTurnstile,
		Scenes:    settingssecurity.CaptchaSceneSetting{Login: true},
		Turnstile: settingssecurity.CaptchaTurnstileSetting{SiteKey: "global-site-key", SecretKey: "global-secret", TimeoutMS: 2000},
	}
	service := NewService(settingReaderStub{setting: global}, config.CaptchaConfig{}, &turnstileStub{})
	service.SetResellerCaptchaReader(resellerCaptchaStub{setting: &contract.ResellerCaptchaSetting{
		Mode:               resellercontract.CaptchaModeTurnstile,
		TurnstileSiteKey:   "reseller-site-key",
		TurnstileSecretKey: "reseller-secret",
	}})

	public, err := service.GetPublicSetting(resellerContext(12))
	if err != nil {
		t.Fatalf("public setting failed: %v", err)
	}
	turnstile, _ := public["turnstile"].(map[string]interface{})
	if turnstile == nil || turnstile["site_key"] != "reseller-site-key" {
		t.Fatalf("expected reseller site key in public config, got %#v", public)
	}
	if _, exists := turnstile["secret_key"]; exists {
		t.Fatalf("secret key must never be published: %#v", turnstile)
	}
}
