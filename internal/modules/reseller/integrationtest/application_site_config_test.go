package integrationtest

import (
	"context"
	"errors"
	"testing"

	resellergormstore "github.com/dujiao-next/internal/modules/reseller/infrastructure/gormstore"

	resellerdomain "github.com/dujiao-next/internal/modules/reseller/domain"

	resellermodule "github.com/dujiao-next/internal/modules/reseller/application"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func TestResellerSiteConfigServiceUserUpdateRequiresActiveProfile(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-pending@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusPendingReview, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	_, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{SiteName: "Pending Store"})
	if !errors.Is(err, ErrResellerProfileInactive) {
		t.Fatalf("expected inactive profile error, got %v", err)
	}
}

func TestResellerSiteConfigServiceNormalizesAndStoresSafeFields(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-active@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	row, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "  Alice Store  ",
		Logo:     "/uploads/reseller/logo.png",
		Favicon:  "https://cdn.example.test/favicon.png",
		Announcement: ResellerAnnouncementInput{
			Enabled: true,
			Type:    "info",
			Title:   LocalizedTextInput{"zh-CN": "公告", "fr-FR": "drop me"},
			Content: LocalizedTextInput{"zh-CN": "欢迎"},
		},
		Support: ResellerSupportInput{
			Telegram:   "https://t.me/alice",
			Email:      "support@example.test",
			SupportURL: "mailto:support@example.test",
		},
		SEO: ResellerSEOInput{
			Title:       LocalizedTextInput{"zh-CN": "爱丽丝商店", "zh-TW": "愛麗絲商店", "en-US": "Alice Store"},
			Description: LocalizedTextInput{"zh-CN": "精选商品", "en-US": "Curated products"},
		},
	})
	if err != nil {
		t.Fatalf("update site config failed: %v", err)
	}
	if row.SiteName != "Alice Store" || row.Logo != "/uploads/reseller/logo.png" || row.Favicon != "https://cdn.example.test/favicon.png" {
		t.Fatalf("unexpected normalized row: %+v", row)
	}
	if row.SupportJSON["telegram"] != "https://t.me/alice" || row.SupportJSON["email"] != "support@example.test" {
		t.Fatalf("unexpected support json: %+v", row.SupportJSON)
	}
	announcementTitle := row.AnnouncementJSON["title"].(jsonmap.JSON)
	if _, exists := announcementTitle["fr-FR"]; exists {
		t.Fatalf("unexpected unsupported locale retained: %+v", announcementTitle)
	}
	if len(row.ThemeJSON) != 0 {
		t.Fatalf("expected theme config to be ignored, got: %+v", row.ThemeJSON)
	}
}

func TestResellerSiteConfigServiceRejectsUnsafeURLs(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-unsafe@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	_, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Unsafe Store",
		Support:  ResellerSupportInput{SupportURL: "javascript:alert(1)"},
	})
	if !errors.Is(err, ErrResellerSiteConfigInvalid) {
		t.Fatalf("expected invalid site config error, got %v", err)
	}
}

func TestResellerSiteConfigServiceReturnsFieldErrorForInvalidSupport(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-field@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	_, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Field Store",
		Support:  ResellerSupportInput{WhatsApp: "https://w.me/123"},
	})
	if !errors.Is(err, ErrResellerSiteConfigInvalid) {
		t.Fatalf("expected invalid site config error, got %v", err)
	}
	var fieldErr *ResellerSiteConfigFieldError
	if !errors.As(err, &fieldErr) {
		t.Fatalf("expected field error, got %v", err)
	}
	if fieldErr.Field != "support_whatsapp" {
		t.Fatalf("expected support_whatsapp field, got %q", fieldErr.Field)
	}
}

func TestNormalizeResellerSupportAcceptsTelegramMe(t *testing.T) {
	support, err := resellermodule.NormalizeResellerSupport(ResellerSupportInput{Telegram: "https://telegram.me/alice"})
	if err != nil {
		t.Fatalf("expected telegram.me link to be accepted, got %v", err)
	}
	if support["telegram"] != "https://telegram.me/alice" {
		t.Fatalf("unexpected support json: %+v", support)
	}
}

func TestResellerSiteConfigServiceApplyPublicConfigOverlay(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-overlay@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	if _, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Overlay Store",
		Favicon:  "/uploads/reseller/favicon.png",
		Support:  ResellerSupportInput{Email: "help@shop.example.test", SupportURL: "https://shop.example.test/support"},
		SEO: ResellerSEOInput{
			Title: LocalizedTextInput{"zh-CN": "覆盖标题", "en-US": "Overlay Title"},
		},
	}); err != nil {
		t.Fatalf("save config failed: %v", err)
	}
	resellerID := profile.ID
	base := map[string]interface{}{
		"brand": map[string]interface{}{
			"site_name": "Main Store",
			"site_icon": "/dj.svg",
			"site_url":  "https://main.example.test",
		},
		"currency": "CNY",
		"contact": map[string]interface{}{
			"telegram": "https://t.me/main",
			"whatsapp": "https://wa.me/1234567890",
		},
		"seo": map[string]interface{}{
			"title": map[string]interface{}{"zh-CN": "主站标题", "en-US": "Main Title"},
		},
		"announcement": map[string]interface{}{"enabled": true},
		"nav_config":   map[string]interface{}{"builtin": map[string]interface{}{"blog": false}},
		"scripts":      []interface{}{map[string]interface{}{"name": "main-analytics"}},
	}
	tenant := ResellerTenantContext("shop.example.test", resellerID, user.ID, "shop.example.test")
	out, err := svc.ApplyPublicConfigOverlay(context.Background(), tenant, base)
	if err != nil {
		t.Fatalf("apply overlay failed: %v", err)
	}
	brand := out["brand"].(map[string]interface{})
	if brand["site_name"] != "Overlay Store" || brand["site_icon"] != "/uploads/reseller/favicon.png" {
		t.Fatalf("unexpected brand overlay: %+v", brand)
	}
	if brand["site_url"] != "https://shop.example.test" {
		t.Fatalf("reseller brand must not inherit the main site URL: %+v", brand)
	}
	if out["currency"] != "CNY" {
		t.Fatalf("global inherited fields should remain, got currency=%v", out["currency"])
	}
	if scripts, _ := out["scripts"].([]interface{}); len(scripts) != 0 {
		t.Fatalf("main-site custom scripts must not run on reseller sites, got %+v", out["scripts"])
	}
	contact := resellerSiteConfigTestMap(out["contact"])
	if contact["email"] != "help@shop.example.test" || contact["support_url"] != "https://shop.example.test/support" {
		t.Fatalf("reseller contact fields should be emitted, got %+v", contact)
	}
	if _, exists := contact["telegram"]; exists {
		t.Fatalf("empty reseller contact must not fall back to main site, got %+v", contact)
	}
	if _, exists := contact["whatsapp"]; exists {
		t.Fatalf("empty reseller contact must not fall back to main site, got %+v", contact)
	}
	seo := resellerSiteConfigTestMap(out["seo"])
	title := resellerSiteConfigTestMap(seo["title"])
	if title["zh-CN"] != "覆盖标题" || title["en-US"] != "Overlay Title" {
		t.Fatalf("unexpected localized seo overlay: %+v", seo)
	}
	if _, exists := out["announcement"]; exists {
		t.Fatalf("disabled reseller announcement should remove the field, got %+v", out["announcement"])
	}
	if nav := resellerSiteConfigTestMap(out["nav_config"]); nav["builtin"] == nil {
		t.Fatalf("saved reseller config should intentionally own nav defaults, got %+v", nav)
	}
	tenantPayload := out["tenant"].(map[string]interface{})
	if tenantPayload["mode"] != "reseller" || tenantPayload["host"] != "shop.example.test" {
		t.Fatalf("unexpected tenant payload: %+v", tenantPayload)
	}
}

func TestResellerSiteConfigServiceOverlayEmitsActiveAnnouncement(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-announcement@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	if _, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Announcement Store",
		Announcement: ResellerAnnouncementInput{
			Enabled: true,
			Type:    "success",
			Title:   LocalizedTextInput{"zh-CN": "测试"},
			Content: LocalizedTextInput{"zh-CN": "<p>测试测试</p>"},
		},
	}); err != nil {
		t.Fatalf("save config failed: %v", err)
	}
	tenant := ResellerTenantContext("shop.example.test", profile.ID, user.ID, "shop.example.test")
	out, err := svc.ApplyPublicConfigOverlay(context.Background(), tenant, map[string]interface{}{
		"announcement": map[string]interface{}{"type": "info", "version": "main0000"},
	})
	if err != nil {
		t.Fatalf("apply overlay failed: %v", err)
	}
	announcement := resellerSiteConfigTestMap(out["announcement"])
	if announcement == nil {
		t.Fatalf("enabled reseller announcement should be emitted, got %+v", out["announcement"])
	}
	if announcement["type"] != "success" {
		t.Fatalf("unexpected announcement type: %+v", announcement)
	}
	if _, exists := announcement["enabled"]; exists {
		t.Fatalf("public announcement should not expose enabled flag, got %+v", announcement)
	}
	version, _ := announcement["version"].(string)
	if len(version) != 8 || version == "main0000" {
		t.Fatalf("expected reseller-derived version fingerprint, got %q", version)
	}
	content := resellerSiteConfigTestMap(announcement["content"])
	if content["zh-CN"] != "<p>测试测试</p>" {
		t.Fatalf("unexpected announcement content: %+v", content)
	}
}

func resellerSiteConfigTestMap(value interface{}) map[string]interface{} {
	switch typed := value.(type) {
	case jsonmap.JSON:
		return map[string]interface{}(typed)
	case map[string]interface{}:
		return typed
	default:
		return nil
	}
}

func TestResellerSiteConfigCaptchaTurnstileEncryptsAndDecrypts(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-captcha@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	row, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Captcha Store",
		Captcha: ResellerCaptchaInput{
			Mode:      "turnstile",
			Turnstile: ResellerCaptchaTurnstileInput{SiteKey: "reseller-site-key", SecretKey: "reseller-secret"},
		},
	})
	if err != nil {
		t.Fatalf("update site config failed: %v", err)
	}
	stored, _ := row.CaptchaJSON["turnstile"].(jsonmap.JSON)
	if stored == nil {
		t.Fatalf("expected turnstile config stored, got %#v", row.CaptchaJSON)
	}
	if stored["secret_key"] == "reseller-secret" {
		t.Fatalf("secret key must be encrypted at rest")
	}

	runtime, err := svc.GetResellerCaptchaRuntime(profile.ID)
	if err != nil || runtime == nil {
		t.Fatalf("load runtime failed: %v", err)
	}
	if runtime.Mode != "turnstile" || runtime.TurnstileSiteKey != "reseller-site-key" || runtime.TurnstileSecretKey != "reseller-secret" {
		t.Fatalf("unexpected runtime config: %+v", runtime)
	}

	// SecretKey 留空时应保留已存密文。
	if _, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Captcha Store",
		Captcha: ResellerCaptchaInput{
			Mode:      "turnstile",
			Turnstile: ResellerCaptchaTurnstileInput{SiteKey: "reseller-site-key", SecretKey: ""},
		},
	}); err != nil {
		t.Fatalf("update with blank secret failed: %v", err)
	}
	runtime, err = svc.GetResellerCaptchaRuntime(profile.ID)
	if err != nil || runtime == nil || runtime.TurnstileSecretKey != "reseller-secret" {
		t.Fatalf("blank secret must keep existing secret, got %+v err=%v", runtime, err)
	}
}

func TestResellerSiteConfigCaptchaValidation(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-captcha-invalid@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)

	cases := []struct {
		name  string
		input ResellerCaptchaInput
		field string
	}{
		{name: "invalid mode", input: ResellerCaptchaInput{Mode: "recaptcha"}, field: "captcha_mode"},
		{name: "reseller cannot disable captcha", input: ResellerCaptchaInput{Mode: "none"}, field: "captcha_mode"},
		{name: "missing site key", input: ResellerCaptchaInput{Mode: "turnstile", Turnstile: ResellerCaptchaTurnstileInput{SecretKey: "secret"}}, field: "captcha_site_key"},
		{name: "missing secret", input: ResellerCaptchaInput{Mode: "turnstile", Turnstile: ResellerCaptchaTurnstileInput{SiteKey: "key"}}, field: "captcha_secret_key"},
	}
	for _, tc := range cases {
		_, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{SiteName: "Store", Captcha: tc.input})
		var fieldErr *ResellerSiteConfigFieldError
		if !errors.As(err, &fieldErr) || fieldErr.Field != tc.field {
			t.Fatalf("%s: expected field error %q, got %v", tc.name, tc.field, err)
		}
	}

	// 未配置时默认 inherit，运行时应返回 nil 表示沿用全局。
	runtime, err := svc.GetResellerCaptchaRuntime(profile.ID)
	if err != nil || runtime != nil {
		t.Fatalf("expected inherit runtime nil, got %+v err=%v", runtime, err)
	}
}

func TestResellerSiteConfigCaptchaSiteKeyIsNotRestoredWhenCleared(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-captcha-cleared@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)
	if _, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Captcha Store",
		Captcha: ResellerCaptchaInput{
			Mode:      "turnstile",
			Turnstile: ResellerCaptchaTurnstileInput{SiteKey: "reseller-site-key", SecretKey: "reseller-secret"},
		},
	}); err != nil {
		t.Fatalf("update site config failed: %v", err)
	}

	// 清空 site_key 并以 turnstile 模式保存必须报字段错误，而不是静默恢复旧值。
	_, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Captcha Store",
		Captcha: ResellerCaptchaInput{
			Mode:      "turnstile",
			Turnstile: ResellerCaptchaTurnstileInput{SiteKey: "", SecretKey: "reseller-secret"},
		},
	})
	var fieldErr *ResellerSiteConfigFieldError
	if !errors.As(err, &fieldErr) || fieldErr.Field != "captcha_site_key" {
		t.Fatalf("cleared site key: expected captcha_site_key field error, got %v", err)
	}

	// 切换到 image 且未提交 site_key 时，明文 site_key 应被清空，密文 Secret 仍保留。
	row, err := svc.UpdateUserSiteConfig(context.Background(), user.ID, ResellerSiteConfigInput{
		SiteName: "Captcha Store",
		Captcha:  ResellerCaptchaInput{Mode: "image"},
	})
	if err != nil {
		t.Fatalf("switch to image failed: %v", err)
	}
	stored, _ := row.CaptchaJSON["turnstile"].(jsonmap.JSON)
	if stored == nil {
		t.Fatalf("expected stored turnstile block, got %#v", row.CaptchaJSON)
	}
	if stored["site_key"] != "" {
		t.Fatalf("cleared site key must not fall back to old value, got %#v", stored["site_key"])
	}
	if stored["secret_key"] == "" || stored["secret_key"] == "reseller-secret" {
		t.Fatalf("existing encrypted secret must be kept, got %#v", stored["secret_key"])
	}
}

func TestResellerSiteConfigCaptchaAdminCanDisableCaptcha(t *testing.T) {
	db := openResellerManagementServiceTestDB(t)
	repo := resellergormstore.New(db)
	user := seedResellerManagementUser(t, db, "site-config-captcha-admin@example.test")
	profile := resellerdomain.Profile{UserID: user.ID, Status: resellerdomain.ProfileStatusActive, SettlementStatus: resellerdomain.SettlementStatusNormal}
	if err := db.Create(&profile).Error; err != nil {
		t.Fatalf("create profile failed: %v", err)
	}
	svc := NewResellerSiteConfigService(repo)

	row, err := svc.UpdateAdminSiteConfig(context.Background(), profile.ID, ResellerSiteConfigInput{
		SiteName: "Admin Managed Store",
		Captcha:  ResellerCaptchaInput{Mode: "none"},
	})
	if err != nil {
		t.Fatalf("admin disable captcha failed: %v", err)
	}
	if row.CaptchaJSON["mode"] != "none" {
		t.Fatalf("expected mode none, got %#v", row.CaptchaJSON)
	}
	runtime, err := svc.GetResellerCaptchaRuntime(profile.ID)
	if err != nil || runtime == nil || runtime.Mode != "none" {
		t.Fatalf("expected none runtime, got %+v err=%v", runtime, err)
	}
}
