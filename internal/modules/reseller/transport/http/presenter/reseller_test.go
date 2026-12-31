package presenter

import (
	"testing"

	resellerdomain "github.com/dujiao-next/internal/modules/reseller/domain"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
)

func TestResellerLedgerRespOmitsSensitiveSnapshotFields(t *testing.T) {
	orderID := uint(10)
	entry := resellerdomain.LedgerEntry{
		ID:             1,
		ResellerID:     99,
		OrderID:        &orderID,
		Type:           resellerdomain.LedgerTypeOrderProfit,
		Amount:         money.FromDecimal(decimal.RequireFromString("12.34")),
		Currency:       "USD",
		IdempotencyKey: "order_profit:10",
		MetadataJSON:   jsonmap.JSON{"pricing_snapshot_json": "hidden"},
		Status:         resellerdomain.LedgerStatusAvailable,
	}

	resp := NewResellerLedgerResp(&entry)
	if resp.ID != 1 || resp.OrderID == nil || *resp.OrderID != 10 || resp.Amount != "12.34" {
		t.Fatalf("unexpected ledger response: %+v", resp)
	}
}

func TestResellerDashboardRespNotOpened(t *testing.T) {
	resp := NewResellerDashboardResp(false, nil, nil, false, "")
	if resp.Opened {
		t.Fatalf("expected unopened dashboard, got %+v", resp)
	}
	if resp.Profile != nil || len(resp.Balances) != 0 {
		t.Fatalf("unopened dashboard should not include profile or balances: %+v", resp)
	}
}

func TestResellerDashboardRespIncludesWithdrawAvailability(t *testing.T) {
	resp := NewResellerDashboardResp(true, &resellerdomain.Profile{
		ID:               9,
		Status:           resellerdomain.ProfileStatusDisabled,
		SettlementStatus: resellerdomain.SettlementStatusFrozen,
	}, nil, false, "settlement_unavailable")

	if !resp.Opened {
		t.Fatalf("expected opened dashboard, got %+v", resp)
	}
	if resp.WithdrawEnabled {
		t.Fatalf("expected withdraw disabled, got %+v", resp)
	}
	if resp.WithdrawDisabledReason != "settlement_unavailable" {
		t.Fatalf("unexpected withdraw disabled reason: %+v", resp)
	}
}

func TestResellerManagementSnapshotRespIncludesProfileAndDomains(t *testing.T) {
	profile := &resellerdomain.Profile{
		ID:               12,
		Status:           resellerdomain.ProfileStatusPendingReview,
		ApplyReason:      "apply",
		SettlementStatus: resellerdomain.SettlementStatusNormal,
	}
	domains := []resellerdomain.Domain{{
		ID:                 33,
		ResellerID:         12,
		Domain:             "r12.shop.example.test",
		Type:               resellerdomain.DomainTypeSubdomain,
		VerificationStatus: resellerdomain.DomainVerificationVerified,
		Status:             resellerdomain.DomainStatusActive,
		IsPrimary:          true,
	}}
	resp := NewResellerManagementSnapshotResp(profile, domains, false)
	if !resp.Opened || resp.Profile == nil || resp.Profile.ApplyReason != "apply" {
		t.Fatalf("unexpected snapshot profile response: %+v", resp)
	}
	if len(resp.Domains) != 1 || resp.Domains[0].Domain != "r12.shop.example.test" || !resp.Domains[0].IsPrimary {
		t.Fatalf("unexpected domains response: %+v", resp.Domains)
	}
}

func TestResellerDomainRespExposesVerificationTokenForOwner(t *testing.T) {
	row := &resellerdomain.Domain{ID: 7, Domain: "shop.example.test", VerificationToken: "reseller-verify-token"}
	resp := NewResellerDomainResp(row)
	if resp.VerificationToken != "reseller-verify-token" {
		t.Fatalf("expected verification token exposed to owner/admin DTO, got %+v", resp)
	}
}

func TestResellerSiteConfigRespUsesSafeFields(t *testing.T) {
	row := &resellerdomain.SiteConfig{
		ID:         10,
		ResellerID: 3,
		SiteName:   "Alice Store",
		Logo:       "/uploads/logo.png",
		Favicon:    "/uploads/favicon.png",
		SupportJSON: jsonmap.JSON{
			"telegram": "https://t.me/alice",
		},
		SEOJSON: jsonmap.JSON{
			"title": map[string]interface{}{"zh-CN": "标题"},
		},
		FooterLinksJSON: jsonmap.JSON{
			"items": []interface{}{map[string]interface{}{"url": "https://example.test"}},
		},
	}
	resp := NewResellerSiteConfigResp(row)
	if resp.ID != 10 || resp.SiteName != "Alice Store" || resp.Support["telegram"] != "https://t.me/alice" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(resp.FooterLinks) != 1 {
		t.Fatalf("expected footer links unwrapped, got %+v", resp.FooterLinks)
	}
}

func TestResellerWithdrawRespKeepsActualAmountTwoDecimals(t *testing.T) {
	row := resellerdomain.WithdrawRequest{
		ID:        1,
		Amount:    money.FromDecimal(decimal.RequireFromString("10")),
		FeeAmount: money.FromDecimal(decimal.RequireFromString("1.5")),
		Currency:  "USD",
		Status:    resellerdomain.WithdrawStatusPaid,
	}

	resp := NewResellerWithdrawResp(&row)
	// actual_amount must use the same fixed two-decimal format as the sibling
	// fields; the bare decimal would render "8.5" next to "10.00".
	if resp.Amount != "10.00" || resp.FeeAmount != "1.50" || resp.ActualAmount != "8.50" {
		t.Fatalf("unexpected withdraw response: %+v", resp)
	}
}

func TestResellerSiteConfigRespMasksCaptchaSecret(t *testing.T) {
	row := &resellerdomain.SiteConfig{
		ID:       12,
		SiteName: "Captcha Store",
		CaptchaJSON: jsonmap.JSON{
			"mode": "turnstile",
			"turnstile": jsonmap.JSON{
				"site_key":   "site-key-1",
				"secret_key": "encrypted-secret",
			},
		},
	}
	resp := NewResellerSiteConfigResp(row)
	if resp == nil || resp.Captcha == nil {
		t.Fatalf("expected captcha in response")
	}
	if resp.Captcha["mode"] != "turnstile" {
		t.Fatalf("unexpected mode: %#v", resp.Captcha["mode"])
	}
	turnstile, _ := resp.Captcha["turnstile"].(jsonmap.JSON)
	if turnstile == nil {
		t.Fatalf("expected turnstile block, got %#v", resp.Captcha)
	}
	if turnstile["site_key"] != "site-key-1" || turnstile["secret_key"] != "" || turnstile["has_secret"] != true {
		t.Fatalf("secret must be masked, got %#v", turnstile)
	}

	defaultResp := NewAdminResellerSiteConfigResp(&resellerdomain.SiteConfig{ID: 13, ResellerID: 3})
	if defaultResp.Captcha["mode"] != "inherit" {
		t.Fatalf("expected default inherit mode, got %#v", defaultResp.Captcha)
	}
}

func TestResellerSiteConfigFieldErrorKeyMapsCaptchaFields(t *testing.T) {
	cases := map[string]string{
		"captcha_mode":       "error.reseller_captcha_mode_invalid",
		"captcha_site_key":   "error.reseller_captcha_site_key_invalid",
		"captcha_secret_key": "error.reseller_captcha_secret_key_invalid",
		"support_url":        "error.reseller_support_url_invalid",
		"unknown_field":      "error.bad_request",
	}
	for field, want := range cases {
		if got := ResellerSiteConfigFieldErrorKey(field); got != want {
			t.Fatalf("field %q: got key %q want %q", field, got, want)
		}
	}
}
