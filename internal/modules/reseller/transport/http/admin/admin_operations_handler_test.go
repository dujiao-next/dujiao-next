package adminhttp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dujiao-next/internal/i18n"
	reportingdomain "github.com/dujiao-next/internal/modules/reporting/domain"
	resellermodule "github.com/dujiao-next/internal/modules/reseller/application"
	"github.com/dujiao-next/internal/platform/http/response"

	"github.com/gin-gonic/gin"
)

type operationsServiceStub struct {
	overview *resellermodule.OperationsOverviewResponse
	finance  *resellermodule.OperationsFinanceResponse
	err      error
}

func (s operationsServiceStub) GetOverview(ctx context.Context, input reportingdomain.Query) (*resellermodule.OperationsOverviewResponse, error) {
	return s.overview, s.err
}

func (s operationsServiceStub) GetFinance(ctx context.Context, input reportingdomain.Query) (*resellermodule.OperationsFinanceResponse, error) {
	return s.finance, s.err
}

func TestAdminOperationsHandlerOverview(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAdminOperationsHandler(operationsServiceStub{
		overview: &resellermodule.OperationsOverviewResponse{
			Lifecycle: resellermodule.OperationsLifecycleResponse{ProfilesTotal: 2, ProfilesActive: 1},
			Orders:    resellermodule.OperationsOrdersResponse{OrdersTotal: 3, PaidOrders: 2},
		},
	})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/resellers/operations/overview?range=today&tz=Asia/Shanghai", nil)

	h.GetOverview(c)

	if w.Code != http.StatusOK {
		t.Fatalf("http status want 200 got %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		StatusCode int `json:"status_code"`
		Data       struct {
			Lifecycle struct {
				ProfilesTotal int64 `json:"profiles_total"`
			} `json:"lifecycle"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if resp.StatusCode != response.CodeOK || resp.Data.Lifecycle.ProfilesTotal != 2 {
		t.Fatalf("unexpected payload: %+v", resp)
	}
}

func TestAdminOperationsHandlerFinanceMapsInvalidRange(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewAdminOperationsHandler(operationsServiceStub{err: reportingdomain.ErrRangeInvalid})
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/admin/resellers/operations/finance?range=today&tz=Asia/Shanghai", nil)

	h.GetFinance(c)

	if w.Code != http.StatusOK {
		t.Fatalf("http status want 200 got %d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		StatusCode int `json:"status_code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if resp.StatusCode != response.CodeBadRequest {
		t.Fatalf("expected bad request for invalid range, got %+v body=%s", resp, w.Body.String())
	}
}

func TestRespondAdminManagementErrorMapsSiteConfigFieldError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := map[string]string{
		"captcha_mode":       "error.reseller_captcha_mode_invalid",
		"captcha_site_key":   "error.reseller_captcha_site_key_invalid",
		"captcha_secret_key": "error.reseller_captcha_secret_key_invalid",
	}
	for field, wantKey := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPut, "/admin/resellers/site-configs/1", nil)

		respondAdminManagementError(c, &resellermodule.ResellerSiteConfigFieldError{Field: field})

		if w.Code != http.StatusOK {
			t.Fatalf("field %q: http status want 200 got %d body=%s", field, w.Code, w.Body.String())
		}
		var payload struct {
			StatusCode int    `json:"status_code"`
			Msg        string `json:"msg"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("field %q: unmarshal failed: %v", field, err)
		}
		if payload.StatusCode != response.CodeBadRequest {
			t.Fatalf("field %q: status_code want %d got %d body=%s", field, response.CodeBadRequest, payload.StatusCode, w.Body.String())
		}
		wantMsg := i18n.T(i18n.ResolveLocale(c), wantKey)
		if payload.Msg != wantMsg {
			t.Fatalf("field %q: msg got %q want %q", field, payload.Msg, wantMsg)
		}
	}
}
