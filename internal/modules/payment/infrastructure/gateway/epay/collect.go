package epay

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
)

var (
	collectOrigin = regexp.MustCompile("^https://[a-z0-9.-]+[.][a-z]{2,}$")
	collectPID    = regexp.MustCompile("^[1-9][0-9]{0,11}$")
	collectKey    = regexp.MustCompile("^[!-~]{32,128}$")
	collectOrder  = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,64}$")
	collectID     = regexp.MustCompile("^[a-f0-9]{32}$")
	collectAmount = regexp.MustCompile("^(0|[1-9][0-9]{0,11})[.][0-9]{2}$")
)

func validCollectEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.User == nil && collectOrigin.MatchString(u.Scheme+"://"+u.Host) &&
		u.Path != "" && !strings.ContainsAny(raw, "?#&") && u.String() == raw
}

func ParseCollectConfig(raw map[string]interface{}) (*Config, error) {
	cfg, err := ParseConfig(raw)
	if err != nil || ValidateConfig(cfg) != nil || cfg.EpayVersion != VersionV1 || cfg.SignType != epaySignTypeMD5 ||
		!collectPID.MatchString(cfg.MerchantID) || !collectKey.MatchString(cfg.MerchantKey) ||
		!collectOrigin.MatchString(cfg.GatewayURL) || !validCollectEndpoint(cfg.NotifyURL) ||
		!validCollectEndpoint(cfg.ReturnURL) || cfg.NotifyURL == cfg.ReturnURL ||
		cfg.TargetCurrency != "" || cfg.ExchangeRate != "" || cfg.CheckPayerIP {
		return nil, ErrConfigInvalid
	}
	return cfg, nil
}

type collectResponse struct {
	Code          int    `json:"code"`
	PayURL        string `json:"payurl"`
	PID           int64  `json:"pid"`
	TradeNo       string `json:"trade_no"`
	OutTradeNo    string `json:"out_trade_no"`
	Status        int    `json:"status"`
	CollectStatus string `json:"collect_status"`
	Network       string `json:"network"`
	Currency      string `json:"currency"`
	Type          string `json:"type"`
	Money         string `json:"money"`
	Name          string `json:"name"`
	Param         string `json:"param"`
}

func postCollect(ctx context.Context, cfg *Config, path string, params map[string]string) (*collectResponse, error) {
	params["pid"] = cfg.MerchantID
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	values.Set("sign_type", epaySignTypeMD5)
	values.Set("sign", signMD5(buildSignContent(params)+cfg.MerchantKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.GatewayURL+path, strings.NewReader(values.Encode()))
	if err != nil {
		return nil, ErrConfigInvalid
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	var result collectResponse
	if err := doCollectRequest(req, &result); err != nil {
		return nil, err
	}
	if result.Code != 1 {
		return nil, ErrResponseInvalid
	}
	return &result, nil
}

func doCollectRequest(req *http.Request, result any) error {
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return ErrRequestFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ErrRequestFailed
	}
	const limit = 16384
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit || json.Unmarshal(body, result) != nil {
		return ErrResponseInvalid
	}
	return nil
}

func CreateCollect(ctx context.Context, cfg *Config, input CreateInput) (*CreateResult, error) {
	if !collectOrder.MatchString(input.OrderNo) || !collectAmount.MatchString(input.Amount) ||
		input.Amount == "0.00" || net.ParseIP(input.ClientIP) == nil {
		return nil, ErrConfigInvalid
	}
	var token string
	switch input.ChannelType {
	case constants.PaymentChannelTypeSpUsdsp:
		token = "usdsp"
	case constants.PaymentChannelTypeBscUsdt:
		token = "usdt"
	default:
		return nil, ErrConfigInvalid
	}
	r, err := postCollect(ctx, cfg, "/mapi.php", map[string]string{
		"type": token, "money": input.Amount, "clientip": input.ClientIP,
		"name": input.OrderNo, "out_trade_no": input.OrderNo, "param": "USD",
		"notify_url": cfg.NotifyURL, "return_url": cfg.ReturnURL,
	})
	if err != nil {
		return nil, err
	}
	page, ok := strings.CutPrefix(r.PayURL, cfg.GatewayURL+"/pay/")
	if !ok || !collectID.MatchString(page) || !collectID.MatchString(r.TradeNo) {
		return nil, ErrResponseInvalid
	}
	return &CreateResult{TradeNo: r.TradeNo, PayURL: r.PayURL}, nil
}

func VerifyCollect(cfg *Config, form url.Values) error {
	if len(form) != 10 {
		return ErrSignatureInvalid
	}
	for _, v := range form {
		if len(v) != 1 {
			return ErrSignatureInvalid
		}
	}
	order, trade, amount := form.Get("out_trade_no"), form.Get("trade_no"), form.Get("money")
	if form.Get("sign_type") != epaySignTypeMD5 || form.Get("trade_status") != "TRADE_SUCCESS" ||
		form.Get("type") != "usdt" || form.Get("param") != "USD" || form.Get("name") != order ||
		!collectOrder.MatchString(order) || !collectID.MatchString(trade) ||
		!collectAmount.MatchString(amount) || amount == "0.00" ||
		VerifyCallbackOwnership(cfg, form) != nil || VerifyCallback(cfg, form) != nil {
		return ErrSignatureInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	r, err := postCollect(ctx, cfg, "/api.php", map[string]string{"act": "order", "trade_no": trade, "out_trade_no": order})
	if err != nil {
		return err
	}
	if strconv.FormatInt(r.PID, 10) != cfg.MerchantID || r.Status != 1 || r.CollectStatus != "paid" ||
		r.Network != "bsc" || r.Currency != "USDT" || r.Type != "usdt" || r.Param != "USD" ||
		r.TradeNo != trade || r.OutTradeNo != order || r.Name != order || r.Money != amount {
		return ErrResponseInvalid
	}
	return nil
}
