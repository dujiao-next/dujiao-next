package settingsapp

import (
	"errors"
	"reflect"
	"testing"

	"github.com/dujiao-next/internal/config"
	"github.com/dujiao-next/internal/constants"

	settingscontract "github.com/dujiao-next/internal/modules/settings/contract"
)

func TestUpdateOrderSettingNormalized(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyOrderConfig, map[string]interface{}{
		constants.SettingFieldPaymentExpireMinutes: "20000",
		"extra": "keep",
	})
	if err != nil {
		t.Fatalf("update order config failed: %v", err)
	}

	minutes, err := parseSettingInt(result[constants.SettingFieldPaymentExpireMinutes])
	if err != nil {
		t.Fatalf("parse payment_expire_minutes failed: %v", err)
	}
	if minutes != 10080 {
		t.Fatalf("unexpected payment_expire_minutes, expected 10080 got %d", minutes)
	}
	if _, ok := result["extra"]; ok {
		t.Fatalf("unexpected extra field kept in normalized order config: %v", result["extra"])
	}
}

func TestUpdateCallbackRoutesSettingIncludesDujiaoPayWebhook(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyCallbackRoutesConfig, map[string]interface{}{
		constants.SettingFieldPaymentCallback:  " /api/custom/payment ",
		constants.SettingFieldDujiaoPayWebhook: " /api/custom/dujiaopay?ignored=1 ",
		constants.SettingFieldPaypalWebhook:    " /api/custom/paypal/ ",
		constants.SettingFieldStripeWebhook:    " /api/custom/paypal ",
		constants.SettingFieldUpstreamCallback: " /api/v1/upstream/custom ",
		"unexpected_field_should_be_dropped":   "/api/custom/extra",
	})
	if err != nil {
		t.Fatalf("update callback routes failed: %v", err)
	}

	if result[constants.SettingFieldPaymentCallback] != "/api/custom/payment" {
		t.Fatalf("payment_callback = %v", result[constants.SettingFieldPaymentCallback])
	}
	if result[constants.SettingFieldDujiaoPayWebhook] != "/api/custom/dujiaopay" {
		t.Fatalf("dujiaopay_webhook = %v", result[constants.SettingFieldDujiaoPayWebhook])
	}
	if result[constants.SettingFieldPaypalWebhook] != "/api/custom/paypal" {
		t.Fatalf("paypal_webhook = %v", result[constants.SettingFieldPaypalWebhook])
	}
	if result[constants.SettingFieldStripeWebhook] != "" {
		t.Fatalf("duplicate stripe_webhook should be cleared, got %v", result[constants.SettingFieldStripeWebhook])
	}
	if _, ok := result["unexpected_field_should_be_dropped"]; ok {
		t.Fatalf("unexpected field kept in callback route setting")
	}
}

func TestSiteDefaultThemeNormalized(t *testing.T) {
	cases := []struct {
		name  string
		input interface{}
		want  string
	}{
		{"missing", nil, constants.SiteThemeLight},
		{"invalid", "blue", constants.SiteThemeLight},
		{"non-string", 1, constants.SiteThemeLight},
		{"light", "light", constants.SiteThemeLight},
		{"system", "system", constants.SiteThemeSystem},
		{"dark", "dark", constants.SiteThemeDark},
		{"padded", "  light  ", constants.SiteThemeLight},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := normalizeSiteSetting(map[string]interface{}{
				constants.SettingFieldSiteDefaultTheme: tc.input,
			})
			if got := result[constants.SettingFieldSiteDefaultTheme]; got != tc.want {
				t.Fatalf("default_theme = %v, want %s", got, tc.want)
			}
		})
	}
}

func TestGetSiteBrand(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	repo.store[constants.SettingKeySiteConfig] = map[string]interface{}{
		"brand": map[string]interface{}{
			"site_name": "  Demo Shop  ",
			"site_url":  "  https://example.com/path/  ",
		},
	}
	brand, err := svc.GetSiteBrand()
	if err != nil {
		t.Fatalf("get site brand failed: %v", err)
	}
	if brand.SiteName != "Demo Shop" {
		t.Fatalf("unexpected site name: %q", brand.SiteName)
	}
	if brand.SiteURL != "https://example.com/path" {
		t.Fatalf("unexpected site url: %q", brand.SiteURL)
	}

	repo.store[constants.SettingKeySiteConfig] = map[string]interface{}{
		"brand": map[string]interface{}{},
	}
	brand, err = svc.GetSiteBrand()
	if err != nil {
		t.Fatalf("get site brand with missing field failed: %v", err)
	}
	if brand.SiteName != "" || brand.SiteURL != "" {
		t.Fatalf("expected empty site brand, got %+v", brand)
	}
}

func TestUpdateSiteSettingNormalized(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{
		"brand": map[string]interface{}{
			"site_name": 123,
			"site_url":  "  https://example.com/path/  ",
			"site_icon": "  /uploads/site/icon.png  ",
			"site_logo": "  /uploads/site/logo.png  ",
		},
		"contact": map[string]interface{}{
			"telegram": "  https://t.me/demo  ",
			"whatsapp": 123,
		},
		"seo": map[string]interface{}{
			"title": map[string]interface{}{
				"zh-CN": "  标题  ",
				"en-US": "  Title  ",
			},
		},
		"about": map[string]interface{}{
			"hero": map[string]interface{}{
				"title": map[string]interface{}{
					"zh-CN": "  关于我们  ",
					"en-US": "  About Us  ",
				},
				"subtitle": map[string]interface{}{
					"zh-CN": "  欢迎来到独角工作室  ",
				},
			},
			"introduction": map[string]interface{}{
				"zh-CN": "  我们致力于为用户提供可靠服务  ",
				"zh-TW": 123,
			},
			"services": map[string]interface{}{
				"title": map[string]interface{}{
					"zh-CN": "  我们的服务  ",
				},
				"items": []interface{}{
					map[string]interface{}{
						"zh-CN": "  服务项一  ",
						"en-US": "  Service One  ",
					},
					map[string]interface{}{
						"zh-CN": "",
						"zh-TW": "",
						"en-US": "",
					},
					"invalid",
				},
			},
			"contact": map[string]interface{}{
				"title": map[string]interface{}{
					"zh-CN": "  联系我们  ",
				},
				"text": map[string]interface{}{
					"zh-CN": "  通过以下方式联系我们  ",
					"en-US": "  Contact us via channels below  ",
				},
			},
		},
		"scripts": []interface{}{
			map[string]interface{}{
				"name":     "  Google Analytics  ",
				"enabled":  "true",
				"position": "head",
				"code":     "  window.dataLayer = window.dataLayer || [];  ",
			},
			map[string]interface{}{
				"name":     "Footer Tracker",
				"enabled":  1,
				"position": "body_end",
				"code":     "window.__footerTracker = true;",
			},
			map[string]interface{}{
				"name":     "Fallback Position",
				"enabled":  false,
				"position": "invalid",
				"code":     "console.log('fallback');",
			},
			map[string]interface{}{
				"name":     "Skip Empty",
				"enabled":  true,
				"position": "head",
				"code":     "   ",
			},
			"invalid",
		},
		"languages": []interface{}{" zh-CN ", "en-US", "", "en-US"},
		"currency":  "usdx",
	})
	if err != nil {
		t.Fatalf("update site config failed: %v", err)
	}

	brand, ok := result["brand"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid brand payload type: %T", result["brand"])
	}
	if brand["site_name"] != "" {
		t.Fatalf("unexpected brand.site_name: %v", brand["site_name"])
	}
	if brand["site_url"] != "https://example.com/path" {
		t.Fatalf("unexpected brand.site_url: %v", brand["site_url"])
	}
	if brand["site_icon"] != "/uploads/site/icon.png" {
		t.Fatalf("unexpected brand.site_icon: %v", brand["site_icon"])
	}
	if brand["site_logo"] != "/uploads/site/logo.png" {
		t.Fatalf("unexpected brand.site_logo: %v", brand["site_logo"])
	}

	config, err := svc.GetConfig(map[string]interface{}{})
	if err != nil {
		t.Fatalf("get site config after update failed: %v", err)
	}
	storedBrand, ok := config["brand"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid stored brand payload type: %T", config["brand"])
	}
	if storedBrand["site_logo"] != "/uploads/site/logo.png" {
		t.Fatalf("stored brand.site_logo was lost: %v", storedBrand["site_logo"])
	}

	contact, ok := result["contact"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid contact payload type: %T", result["contact"])
	}
	if contact["telegram"] != "https://t.me/demo" {
		t.Fatalf("unexpected telegram: %v", contact["telegram"])
	}
	if contact["whatsapp"] != "" {
		t.Fatalf("unexpected whatsapp: %v", contact["whatsapp"])
	}

	seo, ok := result["seo"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid seo payload type: %T", result["seo"])
	}
	title, ok := seo["title"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid seo.title payload type: %T", seo["title"])
	}
	if title["zh-CN"] != "标题" {
		t.Fatalf("unexpected seo.title.zh-CN: %v", title["zh-CN"])
	}
	if title["en-US"] != "Title" {
		t.Fatalf("unexpected seo.title.en-US: %v", title["en-US"])
	}
	if title["zh-TW"] != "" {
		t.Fatalf("unexpected seo.title.zh-TW: %v", title["zh-TW"])
	}

	legal, ok := result["legal"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid legal payload type: %T", result["legal"])
	}
	privacy, ok := legal["privacy"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid legal.privacy payload type: %T", legal["privacy"])
	}
	if privacy["zh-CN"] != "" || privacy["zh-TW"] != "" || privacy["en-US"] != "" {
		t.Fatalf("unexpected legal.privacy payload: %+v", privacy)
	}

	about, ok := result["about"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about payload type: %T", result["about"])
	}

	hero, ok := about["hero"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.hero payload type: %T", about["hero"])
	}
	heroTitle, ok := hero["title"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.hero.title payload type: %T", hero["title"])
	}
	if heroTitle["zh-CN"] != "关于我们" || heroTitle["en-US"] != "About Us" || heroTitle["zh-TW"] != "" {
		t.Fatalf("unexpected about.hero.title payload: %+v", heroTitle)
	}

	introduction, ok := about["introduction"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.introduction payload type: %T", about["introduction"])
	}
	if introduction["zh-CN"] != "我们致力于为用户提供可靠服务" || introduction["zh-TW"] != "" {
		t.Fatalf("unexpected about.introduction payload: %+v", introduction)
	}

	services, ok := about["services"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.services payload type: %T", about["services"])
	}
	serviceItems, ok := services["items"].([]interface{})
	if !ok {
		t.Fatalf("invalid about.services.items payload type: %T", services["items"])
	}
	if len(serviceItems) != 1 {
		t.Fatalf("unexpected about.services.items size: %d", len(serviceItems))
	}
	serviceItem, ok := serviceItems[0].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.services.items[0] payload type: %T", serviceItems[0])
	}
	if serviceItem["zh-CN"] != "服务项一" || serviceItem["en-US"] != "Service One" || serviceItem["zh-TW"] != "" {
		t.Fatalf("unexpected about.services.items[0] payload: %+v", serviceItem)
	}

	aboutContact, ok := about["contact"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.contact payload type: %T", about["contact"])
	}
	contactText, ok := aboutContact["text"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.contact.text payload type: %T", aboutContact["text"])
	}
	if contactText["zh-CN"] != "通过以下方式联系我们" || contactText["en-US"] != "Contact us via channels below" {
		t.Fatalf("unexpected about.contact.text payload: %+v", contactText)
	}

	languages, ok := result["languages"].([]string)
	if !ok {
		t.Fatalf("invalid languages payload type: %T", result["languages"])
	}
	if len(languages) != 2 || languages[0] != "zh-CN" || languages[1] != "en-US" {
		t.Fatalf("unexpected languages: %+v", languages)
	}
	currency, ok := result[constants.SettingFieldSiteCurrency].(string)
	if !ok {
		t.Fatalf("invalid currency payload type: %T", result[constants.SettingFieldSiteCurrency])
	}
	if currency != constants.SiteCurrencyDefault {
		t.Fatalf("unexpected currency: %s", currency)
	}

	scripts, ok := result["scripts"].([]interface{})
	if !ok {
		t.Fatalf("invalid scripts payload type: %T", result["scripts"])
	}
	if len(scripts) != 3 {
		t.Fatalf("unexpected scripts size: %d", len(scripts))
	}
	firstScript, ok := scripts[0].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid scripts[0] payload type: %T", scripts[0])
	}
	if firstScript["name"] != "Google Analytics" || firstScript["enabled"] != true || firstScript["position"] != "head" || firstScript["code"] != "window.dataLayer = window.dataLayer || [];" {
		t.Fatalf("unexpected scripts[0]: %+v", firstScript)
	}
	secondScript, ok := scripts[1].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid scripts[1] payload type: %T", scripts[1])
	}
	if secondScript["position"] != "body_end" || secondScript["enabled"] != true {
		t.Fatalf("unexpected scripts[1]: %+v", secondScript)
	}
	thirdScript, ok := scripts[2].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid scripts[2] payload type: %T", scripts[2])
	}
	if thirdScript["position"] != "head" || thirdScript["enabled"] != false {
		t.Fatalf("unexpected scripts[2]: %+v", thirdScript)
	}
}

func TestUpdateSiteSettingNormalizedDefaultAbout(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{})
	if err != nil {
		t.Fatalf("update site config failed: %v", err)
	}

	brand, ok := result["brand"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid brand payload type: %T", result["brand"])
	}
	if brand["site_name"] != "" {
		t.Fatalf("unexpected default brand payload: %+v", brand)
	}
	if brand["site_url"] != "" {
		t.Fatalf("unexpected default brand payload: %+v", brand)
	}
	if brand["site_icon"] != "" {
		t.Fatalf("unexpected default brand payload: %+v", brand)
	}
	if brand["site_logo"] != "" {
		t.Fatalf("unexpected default brand payload: %+v", brand)
	}
	scripts, ok := result["scripts"].([]interface{})
	if !ok {
		t.Fatalf("invalid scripts payload type: %T", result["scripts"])
	}
	if len(scripts) != 0 {
		t.Fatalf("unexpected default scripts payload: %+v", scripts)
	}
	if result[constants.SettingFieldSiteCurrency] != constants.SiteCurrencyDefault {
		t.Fatalf("unexpected default currency: %v", result[constants.SettingFieldSiteCurrency])
	}

	about, ok := result["about"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about payload type: %T", result["about"])
	}

	hero, ok := about["hero"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.hero payload type: %T", about["hero"])
	}
	heroTitle, ok := hero["title"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.hero.title payload type: %T", hero["title"])
	}
	if heroTitle["zh-CN"] != "" || heroTitle["zh-TW"] != "" || heroTitle["en-US"] != "" {
		t.Fatalf("unexpected default about.hero.title: %+v", heroTitle)
	}

	services, ok := about["services"].(map[string]interface{})
	if !ok {
		t.Fatalf("invalid about.services payload type: %T", about["services"])
	}
	serviceItems, ok := services["items"].([]interface{})
	if !ok {
		t.Fatalf("invalid about.services.items payload type: %T", services["items"])
	}
	if len(serviceItems) != 0 {
		t.Fatalf("unexpected default about.services.items size: %d", len(serviceItems))
	}
}

func TestUpdateSiteSettingNormalizedCurrency(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{
		"currency": " usd ",
	})
	if err != nil {
		t.Fatalf("update site config failed: %v", err)
	}
	if result[constants.SettingFieldSiteCurrency] != "USD" {
		t.Fatalf("unexpected normalized currency: %v", result[constants.SettingFieldSiteCurrency])
	}
}

func TestUpdateOrderRefundSettingNormalized(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyOrderConfig, map[string]interface{}{
		OrderConfigFieldMaxRefundDays: "0",
	})
	if err != nil {
		t.Fatalf("update order refund config failed: %v", err)
	}
	maxDays, err := parseSettingInt(result[OrderConfigFieldMaxRefundDays])
	if err != nil {
		t.Fatalf("parse normalized max_refund_days failed: %v", err)
	}
	if maxDays != 0 {
		t.Fatalf("unexpected normalized max_refund_days: %v", result[OrderConfigFieldMaxRefundDays])
	}

	result, err = svc.Update(constants.SettingKeyOrderConfig, map[string]interface{}{
		OrderConfigFieldMaxRefundDays: "-1",
	})
	if err != nil {
		t.Fatalf("update order refund config failed: %v", err)
	}
	maxDays, err = parseSettingInt(result[OrderConfigFieldMaxRefundDays])
	if err != nil {
		t.Fatalf("parse normalized max_refund_days failed: %v", err)
	}
	if maxDays != DefaultOrderRefundConfig().MaxRefundDays {
		t.Fatalf("unexpected normalized max_refund_days for negative value: %v", result[OrderConfigFieldMaxRefundDays])
	}

	result, err = svc.Update(constants.SettingKeyOrderConfig, map[string]interface{}{
		OrderConfigFieldMaxRefundDays: "5000",
	})
	if err != nil {
		t.Fatalf("update order refund config failed: %v", err)
	}
	maxDays, err = parseSettingInt(result[OrderConfigFieldMaxRefundDays])
	if err != nil {
		t.Fatalf("parse normalized max_refund_days failed: %v", err)
	}
	if maxDays != NormalizeOrderRefundConfig(settingscontract.OrderRefundConfig{MaxRefundDays: 5000}).MaxRefundDays {
		t.Fatalf("unexpected clamped max_refund_days: %v", result[OrderConfigFieldMaxRefundDays])
	}
}

func TestGetOrderRefundConfig(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	cfg, err := svc.GetOrderRefundConfig()
	if err != nil {
		t.Fatalf("get order refund config failed: %v", err)
	}
	if cfg.MaxRefundDays != DefaultOrderRefundConfig().MaxRefundDays {
		t.Fatalf("unexpected default max refund days: %d", cfg.MaxRefundDays)
	}

	repo.store[constants.SettingKeyOrderConfig] = map[string]interface{}{
		OrderConfigFieldMaxRefundDays: 45,
	}
	cfg, err = svc.GetOrderRefundConfig()
	if err != nil {
		t.Fatalf("get order refund config failed: %v", err)
	}
	if cfg.MaxRefundDays != 45 {
		t.Fatalf("unexpected max refund days: %d", cfg.MaxRefundDays)
	}
}

func TestGetOrderRefundConfigFallsBackToConfigOrder(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo, config.OrderConfig{
		MaxRefundDays: 7,
	})

	cfg, err := svc.GetOrderRefundConfig()
	if err != nil {
		t.Fatalf("get order refund config failed: %v", err)
	}
	if cfg.MaxRefundDays != 7 {
		t.Fatalf("unexpected max refund days fallback from config order: %d", cfg.MaxRefundDays)
	}
}

func TestGetOrderRefundConfigFallsBackToConfigOrderUnlimited(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo, config.OrderConfig{
		MaxRefundDays: 0,
	})

	cfg, err := svc.GetOrderRefundConfig()
	if err != nil {
		t.Fatalf("get order refund config failed: %v", err)
	}
	if cfg.MaxRefundDays != 0 {
		t.Fatalf("unexpected unlimited max refund days fallback from config order: %d", cfg.MaxRefundDays)
	}
}

func TestGetOrderConfigFallsBackToConfigWhenMissing(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	cfg, err := svc.GetOrderConfig(config.OrderConfig{
		PaymentExpireMinutes: 19,
	})
	if err != nil {
		t.Fatalf("get order config failed: %v", err)
	}
	if cfg.PaymentExpireMinutes != 19 {
		t.Fatalf("unexpected fallback payment_expire_minutes: %d", cfg.PaymentExpireMinutes)
	}
	if cfg.MaxRefundDays != DefaultOrderConfig().MaxRefundDays {
		t.Fatalf("unexpected default max_refund_days: %d", cfg.MaxRefundDays)
	}
}

func TestRegistrationSettingNormalizesEmailDomainAllowlist(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyRegistrationConfig, map[string]interface{}{
		constants.SettingFieldRegistrationEnabled:         true,
		constants.SettingFieldEmailVerificationEnabled:    false,
		constants.SettingFieldEmailDomainAllowlistEnabled: "true",
		constants.SettingFieldAllowedEmailDomains:         []interface{}{" @QQ.COM ", "gmail.com", "qq.com", "bad-domain", "mail.163.com"},
	})
	if err != nil {
		t.Fatalf("update registration config failed: %v", err)
	}
	if result[constants.SettingFieldRegistrationEnabled] != true {
		t.Fatalf("registration_enabled should remain true")
	}
	if result[constants.SettingFieldEmailVerificationEnabled] != false {
		t.Fatalf("email_verification_enabled should remain false")
	}
	if result[constants.SettingFieldEmailDomainAllowlistEnabled] != true {
		t.Fatalf("email_domain_allowlist_enabled should be true")
	}
	domains, ok := result[constants.SettingFieldAllowedEmailDomains].([]string)
	if !ok {
		t.Fatalf("allowed_email_domains type = %T", result[constants.SettingFieldAllowedEmailDomains])
	}
	want := []string{"qq.com", "gmail.com", "mail.163.com"}
	if !reflect.DeepEqual(domains, want) {
		t.Fatalf("allowed domains = %#v, want %#v", domains, want)
	}
}

func TestRegistrationEmailDomainPolicyAndChecker(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)
	if _, err := svc.Update(constants.SettingKeyRegistrationConfig, map[string]interface{}{
		constants.SettingFieldEmailDomainAllowlistEnabled: true,
		constants.SettingFieldAllowedEmailDomains:         "QQ.COM\ngmail.com, 163.com",
	}); err != nil {
		t.Fatalf("update registration config failed: %v", err)
	}

	policy, err := svc.GetRegistrationEmailDomainPolicy()
	if err != nil {
		t.Fatalf("get policy failed: %v", err)
	}
	if !policy.Enabled {
		t.Fatalf("policy should be enabled")
	}
	if !reflect.DeepEqual(policy.AllowedDomains, []string{"qq.com", "gmail.com", "163.com"}) {
		t.Fatalf("domains = %#v", policy.AllowedDomains)
	}
	if err := CheckRegistrationEmailDomainAllowed("buyer@qq.com", policy); err != nil {
		t.Fatalf("qq.com should be allowed: %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("buyer@mail.qq.com", policy); !errors.Is(err, ErrEmailDomainNotAllowed) {
		t.Fatalf("mail.qq.com should be rejected, got %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("buyer@evilqq.com", policy); !errors.Is(err, ErrEmailDomainNotAllowed) {
		t.Fatalf("evilqq.com should be rejected, got %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("not-an-email", policy); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("invalid email should be rejected, got %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("Buyer <buyer@qq.com>", policy); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("display-name email should be rejected as invalid, got %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("buyer@qq.com", RegistrationEmailDomainPolicy{Enabled: false}); err != nil {
		t.Fatalf("disabled policy should allow valid email: %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("not-an-email", RegistrationEmailDomainPolicy{Enabled: false}); !errors.Is(err, ErrInvalidEmail) {
		t.Fatalf("disabled policy should reject invalid email, got %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("buyer@qq.com", RegistrationEmailDomainPolicy{Enabled: true}); !errors.Is(err, ErrEmailDomainNotAllowed) {
		t.Fatalf("enabled policy with empty allowlist should reject valid email, got %v", err)
	}
	if err := CheckRegistrationEmailDomainAllowed("buyer@qq.com", RegistrationEmailDomainPolicy{
		Enabled:        true,
		AllowedDomains: []string{"QQ.COM"},
	}); err != nil {
		t.Fatalf("checker should normalize policy allowed domains defensively: %v", err)
	}
}

func TestUpdateSiteSettingNormalizedScriptsLimit(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	scripts := make([]interface{}, 0, 25)
	for i := 0; i < 25; i++ {
		scripts = append(scripts, map[string]interface{}{
			"name":     "script",
			"enabled":  true,
			"position": "head",
			"code":     "console.log('ok');",
		})
	}

	result, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{
		"scripts": scripts,
	})
	if err != nil {
		t.Fatalf("update site config failed: %v", err)
	}

	normalizedScripts, ok := result["scripts"].([]interface{})
	if !ok {
		t.Fatalf("invalid scripts payload type: %T", result["scripts"])
	}
	if len(normalizedScripts) != settingSiteScriptsMaxCount {
		t.Fatalf("unexpected scripts size: %d", len(normalizedScripts))
	}
}

func TestUpdateTelegramAuthSettingNormalized(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	result, err := svc.Update(constants.SettingKeyTelegramAuthConfig, map[string]interface{}{
		"enabled":              true,
		"bot_username":         " @demo_bot ",
		"bot_token":            " token-abc ",
		"mini_app_url":         " https://example.com/mini-app ",
		"login_expire_seconds": -10,
		"replay_ttl_seconds":   1,
	})
	if err != nil {
		t.Fatalf("update telegram auth config failed: %v", err)
	}

	if result["bot_username"] != "demo_bot" {
		t.Fatalf("unexpected bot_username: %v", result["bot_username"])
	}
	if result["bot_token"] != "token-abc" {
		t.Fatalf("unexpected bot_token: %v", result["bot_token"])
	}
	if result["mini_app_url"] != "https://example.com/mini-app" {
		t.Fatalf("unexpected mini_app_url: %v", result["mini_app_url"])
	}
	if result["login_expire_seconds"] != 300 {
		t.Fatalf("unexpected login_expire_seconds: %v", result["login_expire_seconds"])
	}
	if result["replay_ttl_seconds"] != 60 {
		t.Fatalf("unexpected replay_ttl_seconds: %v", result["replay_ttl_seconds"])
	}
}

func TestUpdateSiteSettingValidatesContactLinks(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)

	cases := []struct {
		contact map[string]interface{}
		field   string
	}{
		{map[string]interface{}{"whatsapp": "https://example.com/logo.png"}, "contact_whatsapp"},
		{map[string]interface{}{"telegram": "javascript:alert(1)"}, "contact_telegram"},
	}
	for _, tc := range cases {
		_, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{"contact": tc.contact})
		var fieldErr *SettingFieldError
		if !errors.As(err, &fieldErr) || fieldErr.Field != tc.field {
			t.Fatalf("contact %v: expected field error %s, got %v", tc.contact, tc.field, err)
		}
	}
	if _, ok := repo.store[constants.SettingKeySiteConfig]; ok {
		t.Fatalf("invalid site config must not be persisted")
	}

	if _, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{
		"contact": map[string]interface{}{"telegram": "https://t.me/shop", "whatsapp": "https://wa.me/1234567890"},
	}); err != nil {
		t.Fatalf("valid contact links rejected: %v", err)
	}
	if _, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{"contact": map[string]interface{}{}}); err != nil {
		t.Fatalf("empty contact links rejected: %v", err)
	}
}

func TestUpdateSiteSettingCustomContactLinks(t *testing.T) {
	repo := newMockSettingRepo()
	svc := NewService(repo)
	result, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{
		"contact": map[string]interface{}{"custom_links": []interface{}{
			map[string]interface{}{"name": " QQ客服 ", "url": " https://wpa.qq.com/msgrd?v=3&uin=123456 "},
			map[string]interface{}{"name": " ", "url": ""},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	contact := result["contact"].(map[string]interface{})
	links, ok := contact["custom_links"].([]interface{})
	if !ok || len(links) != 1 {
		t.Fatalf("unexpected custom links: %#v", contact)
	}
	link := links[0].(map[string]interface{})
	if link["name"] != "QQ客服" || link["url"] != "https://wpa.qq.com/msgrd?v=3&uin=123456" {
		t.Fatalf("unexpected link: %#v", link)
	}
	public, err := svc.GetConfig(map[string]interface{}{})
	if err != nil {
		t.Fatal(err)
	}
	if len(public["contact"].(map[string]interface{})["custom_links"].([]interface{})) != 1 {
		t.Fatal("custom links missing from public config")
	}
	stored, err := svc.GetByKey(constants.SettingKeySiteConfig)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored["contact"].(map[string]interface{})["custom_links"].([]interface{})) != 1 {
		t.Fatal("custom links not persisted")
	}
	result, err = svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{"contact": map[string]interface{}{"custom_links": []interface{}{}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result["contact"].(map[string]interface{})["custom_links"].([]interface{})) != 0 {
		t.Fatal("custom links not removed")
	}
}

func TestUpdateSiteSettingRejectsUnsafeCustomContactLinks(t *testing.T) {
	for _, target := range []string{"javascript:alert(1)", "data:text/html,test", "//example.com", "https://", "https://user:pass@example.com", ""} {
		t.Run(target, func(t *testing.T) {
			repo := newMockSettingRepo()
			svc := NewService(repo)
			_, err := svc.Update(constants.SettingKeySiteConfig, map[string]interface{}{
				"contact": map[string]interface{}{"custom_links": []interface{}{map[string]interface{}{"name": "QQ", "url": target}}},
			})
			var fieldErr *SettingFieldError
			if !errors.As(err, &fieldErr) || fieldErr.Field != "contact_custom_links" {
				t.Fatalf("expected custom contact field error, got %v", err)
			}
			if _, ok := repo.store[constants.SettingKeySiteConfig]; ok {
				t.Fatal("invalid custom link persisted")
			}
		})
	}
}

func TestNormalizeStorefrontTemplate(t *testing.T) {
	cases := []struct {
		raw  interface{}
		want string
	}{
		{raw: nil, want: constants.StorefrontTemplateClassic},
		{raw: "", want: constants.StorefrontTemplateClassic},
		{raw: "classic", want: constants.StorefrontTemplateClassic},
		{raw: "vault", want: constants.StorefrontTemplateVault},
		{raw: "  vault  ", want: constants.StorefrontTemplateVault},
		{raw: "atelier", want: constants.StorefrontTemplateAtelier},
		{raw: "  atelier  ", want: constants.StorefrontTemplateAtelier},
		{raw: "unknown", want: constants.StorefrontTemplateClassic},
	}
	for _, tc := range cases {
		if got := normalizeStorefrontTemplate(tc.raw); got != tc.want {
			t.Fatalf("normalizeStorefrontTemplate(%v) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
