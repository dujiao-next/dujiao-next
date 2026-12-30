package contract

// 分销站验证码模式。
const (
	// CaptchaModeInherit 沿用主站全局验证码配置。
	CaptchaModeInherit = "inherit"
	// CaptchaModeTurnstile 使用分销站自己的 Cloudflare Turnstile 凭据。
	CaptchaModeTurnstile = "turnstile"
	// CaptchaModeImage 使用本地图片验证码。
	CaptchaModeImage = "image"
	// CaptchaModeNone 关闭该分销站的验证码。
	CaptchaModeNone = "none"
)
