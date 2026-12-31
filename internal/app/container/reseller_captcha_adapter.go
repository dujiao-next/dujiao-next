package container

import (
	"context"

	captchacontract "github.com/dujiao-next/internal/modules/captcha/contract"
	resellerapp "github.com/dujiao-next/internal/modules/reseller/application"
)

// resellerCaptchaReaderAdapter 把分销站点配置里的验证码设置适配给验证码模块。
type resellerCaptchaReaderAdapter struct {
	svc *resellerapp.SiteConfigService
}

func (a resellerCaptchaReaderAdapter) GetResellerCaptcha(ctx context.Context, resellerID uint) (*captchacontract.ResellerCaptchaSetting, error) {
	if a.svc == nil {
		return nil, nil
	}
	runtime, err := a.svc.GetResellerCaptchaRuntime(resellerID)
	if err != nil || runtime == nil {
		return nil, err
	}
	return &captchacontract.ResellerCaptchaSetting{
		Mode:               runtime.Mode,
		TurnstileSiteKey:   runtime.TurnstileSiteKey,
		TurnstileSecretKey: runtime.TurnstileSecretKey,
	}, nil
}
