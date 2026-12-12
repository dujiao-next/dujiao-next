// Package binancepay 内置 Binance Pay 个人账户收款，无需额外部署网关。
//
// 实现思路参考 https://github.com/qianyubtc/BinancePayTool ：
//   - 使用币安个人账户的只读 API Key，轮询 GET /sapi/v1/pay/transactions 获取 Binance Pay 收款流水；
//     签名为对 URL 查询串做 HMAC-SHA256（小写十六进制），请求头携带 X-MBX-APIKEY；
//   - 每笔支付在站点金额（两位小数）后追加 0.0001 ~ 0.0999 的唯一尾数，付款人按精确金额转账；
//   - 只接受个人收款类型（C2C）的正向流水，退款、红包等其他类型即使金额为正也不参与匹配；
//   - 流水金额与某笔待支付记录的唯一金额完全相等、且只有一笔候选时才自动确认，任何歧义都不确认。
//
// 本包只依赖标准库，金额使用 math/big 精确计算。
package binancepay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultAPIBase 是币安现货 API 根地址。
	DefaultAPIBase      = "https://api.binance.com"
	payTransactionsPath = "/sapi/v1/pay/transactions"
	headerAPIKey        = "X-MBX-APIKEY"

	// PayAmountDecimals 是付款金额（含唯一尾数）的小数位数，与 BinancePayTool 默认 AMOUNT_DECIMALS 一致。
	PayAmountDecimals = 4
	// 站点支付金额按两位小数存储；尾数单位为 0.0001，先在 1-99（不改变分位）里分配，用尽再扩展到 100-999。
	suffixPrimaryMax  = 99
	suffixExtendedMax = 999
	randomAllocTries  = 200

	// ExpiredGrace 是支付过期后仍接受匹配的宽限期，迟到款项交由支付服务按异常流程处理。
	ExpiredGrace = 30 * time.Minute
	// clockSkew 容忍本站与币安服务器的时钟偏差。
	clockSkew = 2 * time.Minute

	recvWindow            = "10000"
	pageLimit             = 100
	maxPages              = 5
	defaultRequestTimeout = 15 * time.Second
	maxResponseBytes      = 4 << 20
	maxCurrencyLength     = 16
)

var (
	ErrConfigInvalid   = errors.New("binancepay config invalid")
	ErrRequestFailed   = errors.New("binancepay request failed")
	ErrResponseInvalid = errors.New("binancepay response invalid")
	// ErrAllocExhausted 表示该基础金额下的唯一尾数已全部被占用。
	ErrAllocExhausted = errors.New("binancepay unique amount exhausted")

	uidPattern      = regexp.MustCompile(`^[0-9]{4,20}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z0-9]+$`)

	// receivableOrderTypes 是可以确认为买家付款的 Binance Pay 流水类型白名单。
	// /sapi/v1/pay/transactions 返回账户全部 Binance Pay 流水：PAY（商户收单/付款）、PAY_REFUND（退款）、
	// CRYPTO_BOX / CRYPTO_BOX_RF（红包及退回）、C2C_HOLDING / C2C_HOLDING_RF（待领取转账及退回）、PAYOUT、
	// REMITTANCE 等。付款人通过 Binance ID / 收款码转给个人账户的款项只会是 C2C，其余类型的正向流水
	// （如退款退回）不是买家付款，绝不能用来确认订单。
	receivableOrderTypes = map[string]struct{}{
		"C2C": {},
	}
)

// IsReceivableOrderType 判断流水类型是否属于可确认到账的个人收款。
func IsReceivableOrderType(orderType string) bool {
	_, ok := receivableOrderTypes[strings.ToUpper(strings.TrimSpace(orderType))]
	return ok
}

// Config 是 BinancePay 支付渠道配置（payment_channels.config_json）。
type Config struct {
	// APIKey / APISecret 是币安账户的 API Key，只需「读取」权限，建议绑定服务器 IP 白名单。
	APIKey    string `json:"api_key"`
	APISecret string `json:"api_secret"`
	// BinanceUID 收款人的 Binance ID（UID），展示给付款人。
	BinanceUID string `json:"binance_uid"`
	// ReceiveLink 币安 App「收款」二维码解码后的 https 链接；作为渠道配置时由适配器要求必填，支付页据此展示二维码。
	ReceiveLink string `json:"receive_link"`
	// Currency 收款币种，默认 USDT。
	Currency string `json:"currency"`
	// ExchangeRate 1 单位站点币种可兑换的收款币种数量；站点币种与收款币种相同时可留空。
	ExchangeRate string `json:"exchange_rate"`
	// APIBase 币安 API 根地址，默认 https://api.binance.com。
	APIBase string `json:"api_base"`
}

// ParseConfig 把 channel.ConfigJSON 转为 Config 并归一化。
func ParseConfig(raw map[string]interface{}) (*Config, error) {
	if raw == nil {
		return nil, fmt.Errorf("%w: empty config", ErrConfigInvalid)
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: marshal config failed", ErrConfigInvalid)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("%w: unmarshal config failed", ErrConfigInvalid)
	}
	cfg.Normalize()
	return &cfg, nil
}

// Normalize 统一配置字段格式。
func (c *Config) Normalize() {
	if c == nil {
		return
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.APISecret = strings.TrimSpace(c.APISecret)
	c.BinanceUID = strings.TrimSpace(c.BinanceUID)
	c.ReceiveLink = strings.TrimSpace(c.ReceiveLink)
	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
	if c.Currency == "" {
		c.Currency = "USDT"
	}
	c.ExchangeRate = strings.TrimSpace(c.ExchangeRate)
	c.APIBase = strings.TrimRight(strings.TrimSpace(c.APIBase), "/")
	if c.APIBase == "" {
		c.APIBase = DefaultAPIBase
	}
}

// ValidateConfig 校验必填配置与取值范围。
func ValidateConfig(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("%w: config is nil", ErrConfigInvalid)
	}
	cfg.Normalize()
	if cfg.APIKey == "" || cfg.APISecret == "" {
		return fmt.Errorf("%w: api_key and api_secret are required", ErrConfigInvalid)
	}
	if !uidPattern.MatchString(cfg.BinanceUID) {
		return fmt.Errorf("%w: binance_uid must be digits", ErrConfigInvalid)
	}
	if cfg.ReceiveLink != "" && !isHTTPSURL(cfg.ReceiveLink) {
		return fmt.Errorf("%w: receive_link must be an https url", ErrConfigInvalid)
	}
	if len(cfg.Currency) > maxCurrencyLength || !currencyPattern.MatchString(cfg.Currency) {
		return fmt.Errorf("%w: invalid currency", ErrConfigInvalid)
	}
	if cfg.ExchangeRate != "" {
		rate, ok := parseDecimal(cfg.ExchangeRate)
		if !ok || rate.Sign() <= 0 {
			return fmt.Errorf("%w: exchange_rate must be a positive number", ErrConfigInvalid)
		}
	}
	if !isHTTPSURL(cfg.APIBase) {
		return fmt.Errorf("%w: api_base must be an https url", ErrConfigInvalid)
	}
	return nil
}

// ==================== 金额 ====================

// parseDecimal 只接受普通十进制写法（不接受科学计数法与分数）。
func parseDecimal(raw string) (*big.Rat, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "eE/") {
		return nil, false
	}
	return new(big.Rat).SetString(raw)
}

// ConvertAmount 把站点币种金额换算成收款币种金额（两位小数，四舍五入）。
// 两种币种相同时不换算，只按两位小数规整。
func ConvertAmount(cfg *Config, amount, currency string) (string, error) {
	value, ok := parseDecimal(amount)
	if !ok || value.Sign() <= 0 {
		return "", fmt.Errorf("%w: invalid amount %q", ErrConfigInvalid, amount)
	}
	if !strings.EqualFold(strings.TrimSpace(currency), cfg.Currency) {
		if cfg.ExchangeRate == "" {
			return "", fmt.Errorf("%w: exchange_rate is required to convert %s to %s", ErrConfigInvalid, strings.ToUpper(strings.TrimSpace(currency)), cfg.Currency)
		}
		rate, ok := parseDecimal(cfg.ExchangeRate)
		if !ok || rate.Sign() <= 0 {
			return "", fmt.Errorf("%w: exchange_rate must be a positive number", ErrConfigInvalid)
		}
		value.Mul(value, rate)
	}
	converted := roundHalfUp(value, 2)
	if converted.Sign() <= 0 {
		return "", fmt.Errorf("%w: converted amount is zero", ErrConfigInvalid)
	}
	return converted.FloatString(2), nil
}

// roundHalfUp 对非负有理数按 precision 位小数四舍五入。
func roundHalfUp(value *big.Rat, precision int) *big.Rat {
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(precision)), nil)
	scaled := new(big.Rat).Mul(value, new(big.Rat).SetInt(scale))
	scaled.Add(scaled, big.NewRat(1, 2))
	floored := new(big.Int).Quo(scaled.Num(), scaled.Denom())
	return new(big.Rat).SetFrac(floored, scale)
}

// CompareAmounts 比较两个十进制金额字符串，返回 -1/0/1；任一非法时 ok=false。
func CompareAmounts(a, b string) (int, bool) {
	left, okA := parseDecimal(a)
	right, okB := parseDecimal(b)
	if !okA || !okB {
		return 0, false
	}
	return left.Cmp(right), true
}

func amountsEqual(a, b string) bool {
	cmp, ok := CompareAmounts(a, b)
	return ok && cmp == 0
}

// NormalizePayAmount 把付款金额规整为 4 位小数的规范写法；非法或非正数返回空串。
func NormalizePayAmount(raw string) string {
	value, ok := parseDecimal(raw)
	if !ok || value.Sign() <= 0 {
		return ""
	}
	return value.FloatString(PayAmountDecimals)
}

// AllocatePayAmount 在两位小数的基础金额后追加唯一尾数，返回 4 位小数的付款金额。
// inUse 是同一渠道、同一币种下仍可能被匹配的付款金额；randIntN 为 nil 时使用全局随机源。
func AllocatePayAmount(baseAmount string, inUse []string, randIntN func(int) int) (string, error) {
	base, ok := parseDecimal(baseAmount)
	if !ok || base.Sign() <= 0 {
		return "", fmt.Errorf("%w: invalid base amount %q", ErrConfigInvalid, baseAmount)
	}
	if randIntN == nil {
		randIntN = rand.IntN
	}
	used := make(map[string]struct{}, len(inUse))
	for _, raw := range inUse {
		if value, ok := parseDecimal(raw); ok {
			used[value.FloatString(PayAmountDecimals)] = struct{}{}
		}
	}
	unit := big.NewRat(1, 10000)
	candidate := func(k int) string {
		offset := new(big.Rat).Mul(unit, big.NewRat(int64(k), 1))
		return new(big.Rat).Add(base, offset).FloatString(PayAmountDecimals)
	}
	free := func(k int) (string, bool) {
		value := candidate(k)
		_, taken := used[value]
		return value, !taken
	}
	for _, span := range [][2]int{{1, suffixPrimaryMax}, {suffixPrimaryMax + 1, suffixExtendedMax}} {
		lo, hi := span[0], span[1]
		size := hi - lo + 1
		for i := 0; i < randomAllocTries && i < size; i++ {
			if value, ok := free(lo + randIntN(size)); ok {
				return value, nil
			}
		}
		for k := lo; k <= hi; k++ {
			if value, ok := free(k); ok {
				return value, nil
			}
		}
	}
	return "", ErrAllocExhausted
}

// ==================== 币安 API ====================

// Payer 是付款人信息。
type Payer struct {
	Name      string `json:"name"`
	BinanceID int64  `json:"binanceId"`
}

// Transaction 是 /sapi/v1/pay/transactions 返回的一条 Binance Pay 流水。
type Transaction struct {
	OrderID         string `json:"orderId"`
	OrderType       string `json:"orderType"`
	TransactionID   string `json:"transactionId"`
	TransactionTime int64  `json:"transactionTime"`
	Amount          string `json:"amount"`
	Currency        string `json:"currency"`
	Note            string `json:"note"`
	CounterpartyID  int64  `json:"counterpartyId"`
	PayerInfo       Payer  `json:"payerInfo"`
}

// Time 返回流水时间。
func (t Transaction) Time() time.Time {
	return time.UnixMilli(t.TransactionTime)
}

// Client 是币安 API 客户端；HTTPClient / Now 可在测试中替换。
type Client struct {
	HTTPClient *http.Client
	Now        func() time.Time
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: defaultRequestTimeout}
}

func (c *Client) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Sign 计算币安 SIGNED 接口签名：HMAC-SHA256(secret, query)，小写十六进制。
func Sign(secret, query string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(query))
	return hex.EncodeToString(mac.Sum(nil))
}

// ListTransactions 拉取一页 Binance Pay 流水；startTime / endTime 为 0 时不传。
func (c *Client) ListTransactions(ctx context.Context, cfg *Config, startTime, endTime time.Time, limit int) ([]Transaction, error) {
	if err := ValidateConfig(cfg); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultRequestTimeout)
		defer cancel()
	}
	query := url.Values{}
	query.Set("timestamp", strconv.FormatInt(c.now().UnixMilli(), 10))
	query.Set("recvWindow", recvWindow)
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if !startTime.IsZero() {
		query.Set("startTime", strconv.FormatInt(startTime.UnixMilli(), 10))
	}
	if !endTime.IsZero() {
		query.Set("endTime", strconv.FormatInt(endTime.UnixMilli(), 10))
	}
	encoded := query.Encode()
	endpoint := cfg.APIBase + payTransactionsPath + "?" + encoded + "&signature=" + Sign(cfg.APISecret, encoded)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request failed", ErrRequestFailed)
	}
	req.Header.Set(headerAPIKey, cfg.APIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRequestFailed, redactError(err, cfg))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: read response failed", ErrRequestFailed)
	}
	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		_ = json.Unmarshal(body, &apiErr)
		return nil, fmt.Errorf("%w: status=%d code=%d msg=%s", ErrRequestFailed, resp.StatusCode, apiErr.Code, truncate(apiErr.Msg, 200))
	}
	var envelope struct {
		Code    string        `json:"code"`
		Message string        `json:"message"`
		Success bool          `json:"success"`
		Data    []Transaction `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode response failed", ErrResponseInvalid)
	}
	if !envelope.Success {
		return nil, fmt.Errorf("%w: code=%s message=%s", ErrResponseInvalid, envelope.Code, truncate(envelope.Message, 200))
	}
	return envelope.Data, nil
}

// FetchSince 拉取 since 之后的全部流水（最多 maxPages 页），按 orderId 去重并按时间升序返回。
func (c *Client) FetchSince(ctx context.Context, cfg *Config, since time.Time) ([]Transaction, error) {
	seen := make(map[string]struct{})
	var all []Transaction
	var endTime time.Time
	for page := 0; page < maxPages; page++ {
		batch, err := c.ListTransactions(ctx, cfg, since, endTime, pageLimit)
		if err != nil {
			return nil, err
		}
		var earliest int64
		for _, txn := range batch {
			if earliest == 0 || txn.TransactionTime < earliest {
				earliest = txn.TransactionTime
			}
			key := strings.TrimSpace(txn.OrderID)
			if key == "" {
				all = append(all, txn)
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			all = append(all, txn)
		}
		if len(batch) < pageLimit || earliest == 0 || earliest <= since.UnixMilli() {
			break
		}
		endTime = time.UnixMilli(earliest - 1)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].TransactionTime < all[j].TransactionTime })
	return all, nil
}

// FetchForCandidates 拉取覆盖全部候选支付时间范围的流水；没有候选时不请求币安。
func (c *Client) FetchForCandidates(ctx context.Context, cfg *Config, candidates []Candidate) ([]Transaction, error) {
	var earliest time.Time
	for _, cand := range candidates {
		if earliest.IsZero() || cand.CreatedAt.Before(earliest) {
			earliest = cand.CreatedAt
		}
	}
	if earliest.IsZero() {
		return nil, nil
	}
	return c.FetchSince(ctx, cfg, earliest.Add(-clockSkew))
}

// ==================== 匹配 ====================

// Candidate 是一笔可能被匹配的本站支付。
type Candidate struct {
	PaymentID uint
	PayAmount string
	Currency  string
	CreatedAt time.Time
	// ExpiresAt 为空时只按 CreatedAt 判断下界。
	ExpiresAt *time.Time
}

// Match 是一条流水与一笔支付的匹配结果。
type Match struct {
	PaymentID   uint
	Transaction Transaction
}

// MatchTransactions 把收款流水按唯一金额匹配到候选支付。
//
// 规则（在 BinancePayTool 的 amount 规则基础上收紧）：
//   - 只看流水类型在白名单内（C2C 个人收款）、金额为正、币种一致且带 orderId 的收款；
//   - 流水时间须在支付创建之后、过期 + 宽限期之前（两端各容忍 clockSkew）；
//   - 恰好一笔候选的付款金额与流水金额完全相等才匹配，多于一笔视为歧义不匹配；
//   - 每笔支付、每条流水最多匹配一次。
func MatchTransactions(candidates []Candidate, txns []Transaction, now time.Time) []Match {
	matched := make(map[uint]struct{})
	usedOrders := make(map[string]struct{})
	var result []Match
	for _, txn := range txns {
		orderID := strings.TrimSpace(txn.OrderID)
		if orderID == "" {
			continue
		}
		if _, dup := usedOrders[orderID]; dup {
			continue
		}
		if !IsReceivableOrderType(txn.OrderType) {
			continue
		}
		amount, ok := parseDecimal(txn.Amount)
		if !ok || amount.Sign() <= 0 {
			continue
		}
		txTime := txn.Time()
		if txTime.After(now.Add(clockSkew)) {
			continue
		}
		var hit *Candidate
		hits := 0
		for i := range candidates {
			cand := &candidates[i]
			if !strings.EqualFold(strings.TrimSpace(txn.Currency), cand.Currency) {
				continue
			}
			payAmount, ok := parseDecimal(cand.PayAmount)
			if !ok || payAmount.Cmp(amount) != 0 {
				continue
			}
			if txTime.Before(cand.CreatedAt.Add(-clockSkew)) {
				continue
			}
			if cand.ExpiresAt != nil && txTime.After(cand.ExpiresAt.Add(ExpiredGrace+clockSkew)) {
				continue
			}
			hits++
			hit = cand
		}
		if hits != 1 {
			continue
		}
		if _, done := matched[hit.PaymentID]; done {
			continue
		}
		matched[hit.PaymentID] = struct{}{}
		usedOrders[orderID] = struct{}{}
		result = append(result, Match{PaymentID: hit.PaymentID, Transaction: txn})
	}
	return result
}

// ==================== 工具 ====================

func isHTTPSURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "https"
}

// redactError 去掉错误信息中可能包含的签名查询串，避免把签名写进日志。
func redactError(err error, cfg *Config) string {
	text := err.Error()
	if idx := strings.Index(text, "?"); idx >= 0 {
		end := strings.IndexAny(text[idx:], "\": ")
		if end < 0 {
			text = text[:idx]
		} else {
			text = text[:idx] + text[idx+end:]
		}
	}
	if cfg != nil && cfg.APIKey != "" {
		text = strings.ReplaceAll(text, cfg.APIKey, "***")
	}
	return text
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit]
}
