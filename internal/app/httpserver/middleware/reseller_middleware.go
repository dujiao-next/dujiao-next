package middleware

import (
	"context"
	"net/http"

	"github.com/dujiao-next/internal/i18n"
	resellercontract "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

type ResellerTenantResolver interface {
	ResolveRequest(ctx context.Context, req *http.Request) (resellercontract.TenantContext, error)
}

func ResellerTenantMiddleware(resolver ResellerTenantResolver) gin.HandlerFunc {
	return func(c *gin.Context) {
		if resolver == nil {
			c.Next()
			return
		}
		tenant, err := resolver.ResolveRequest(c.Request.Context(), c.Request)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"code": "internal_error", "message": "failed to resolve tenant"})
			return
		}
		if tenant.Unavailable {
			c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"code": "not_found", "message": "site unavailable"})
			return
		}
		ctx := resellercontract.WithTenantContext(c.Request.Context(), tenant)
		c.Request = c.Request.WithContext(ctx)
		c.Set("tenant", tenant)
		c.Next()
	}
}

func RequireMainTenantForResellerConsole() gin.HandlerFunc {
	return RequireMainTenant("error.forbidden")
}

// RequireMainTenant 拒绝分销子站请求，用于仅在主站提供的能力（如推广返利）。
// messageKey 为该场景下返回给用户的提示文案 key。
func RequireMainTenant(messageKey string) gin.HandlerFunc {
	return func(c *gin.Context) {
		tenant, ok := resellercontract.TenantFromContext(c.Request.Context())
		if ok && tenant.IsReseller() {
			msg := i18n.T(i18n.ResolveLocale(c), messageKey)
			response.Forbidden(c, msg)
			c.Abort()
			return
		}
		c.Next()
	}
}
