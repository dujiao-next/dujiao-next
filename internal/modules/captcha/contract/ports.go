package contract

import (
	"context"

	"github.com/dujiao-next/internal/config"
	settingssecurity "github.com/dujiao-next/internal/modules/settings/schema/security"
)

// SettingReader 是验证码运行时读取动态配置所需的最小端口。
type SettingReader interface {
	GetCaptchaSetting(defaultCfg config.CaptchaConfig) (settingssecurity.CaptchaSetting, error)
}

// TurnstileVerifier 是应用层校验 Turnstile 令牌所需的端口。
// expectedHostname 非空时要求 siteverify 返回的 hostname 与之一致（用于分销站自有密钥，防止使用其他域名的密钥绕过校验）。
type TurnstileVerifier interface {
	Verify(cfg settingssecurity.CaptchaTurnstileSetting, token, clientIP, expectedHostname string) error
}

// ResellerCaptchaSetting 是分销站自定义验证码配置。
type ResellerCaptchaSetting struct {
	Mode               string
	TurnstileSiteKey   string
	TurnstileSecretKey string
}

// ResellerCaptchaReader 按分销商读取其自定义验证码配置；未配置时返回 nil。
type ResellerCaptchaReader interface {
	GetResellerCaptcha(ctx context.Context, resellerID uint) (*ResellerCaptchaSetting, error)
}
