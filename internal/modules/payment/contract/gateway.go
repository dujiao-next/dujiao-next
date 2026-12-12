package contract

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

// GatewayPayloadFiatCurrencySent 标记创建支付时实际提交给网关的法币币种。
// 回调兼容逻辑用它区分具备新版事实快照的支付与升级前创建的在途支付。
const GatewayPayloadFiatCurrencySent = "_dujiao_next_fiat_currency_sent"

// GatewayCreateInput 是统一支付网关创建输入。
type GatewayCreateInput struct {
	PaymentID      uint
	OrderID        uint
	OrderNo        string
	Subject        string
	Amount         money.Amount
	Currency       string
	Email          string
	NotifyURL      string
	ReturnURL      string
	ReturnURLQuery map[string]string
	ClientIP       string
	ChannelType    string
	Extra          jsonmap.JSON
	// ActiveTransferPayloads 仅对 GatewayTransferPoller 填充：同一渠道下仍可能被匹配的支付的 ProviderPayload，
	// 供网关分配不冲突的唯一付款金额。
	ActiveTransferPayloads []jsonmap.JSON
}

// GatewayCreateResult 是统一支付网关创建结果。
type GatewayCreateResult struct {
	ProviderRef        string
	RedirectURL        string
	QRCodeURL          string
	Payload            jsonmap.JSON
	DisplayChannelType string
	AmountSent         string
	CurrencySent       string
}

// GatewayQueryResult 是主动查询网关支付状态的结果。
type GatewayQueryResult struct {
	ProviderRef string
	Status      string
	Amount      money.Amount
	Currency    string
	PaidAt      *time.Time
	Payload     jsonmap.JSON
}

// GatewayCallbackResult 是同步回调或异步 Webhook 的标准结果。
type GatewayCallbackResult struct {
	OrderNo     string
	ProviderRef string
	Status      string
	Amount      money.Amount
	Currency    string
	PaidAt      *time.Time
	Payload     jsonmap.JSON
}

// GatewaySecurityTestResult 是支付网关安全能力的只读诊断结果。
// 结果只包含可公开的校验事实，不包含请求体、私钥或 API 密钥。
type GatewaySecurityTestResult struct {
	VerificationMode         string `json:"verification_mode"`
	ResponseSerial           string `json:"response_serial"`
	RequestSignatureAccepted bool   `json:"request_signature_accepted"`
	ResponseSignatureValid   bool   `json:"response_signature_valid"`
	EchoMessageMatched       bool   `json:"echo_message_matched"`
}

// GatewayProvider 是所有支付网关适配器必须实现的最小能力。
type GatewayProvider interface {
	Type() string
	ValidateConfig(cfg jsonmap.JSON, channelType string) error
	CreatePayment(ctx context.Context, cfg jsonmap.JSON, input GatewayCreateInput) (*GatewayCreateResult, error)
}

type GatewayCapturer interface {
	GatewayProvider
	QueryPayment(ctx context.Context, cfg jsonmap.JSON, providerRef string) (*GatewayQueryResult, error)
}

type GatewayWebhooker interface {
	GatewayProvider
	ParseWebhook(ctx context.Context, cfg jsonmap.JSON, headers map[string]string, body []byte, now time.Time) (*GatewayCallbackResult, error)
}

// GatewaySecurityTester 是支持非交易安全诊断的网关可选能力。
type GatewaySecurityTester interface {
	GatewayProvider
	TestSecurity(ctx context.Context, cfg jsonmap.JSON) (*GatewaySecurityTestResult, error)
}

type GatewayCallbackVerifier interface {
	GatewayProvider
	VerifyCallback(cfg jsonmap.JSON, form map[string][]string, body []byte) (*GatewayCallbackResult, error)
}

// GatewayPayerIPCheckInput 是异步通知后主动查单校验付款人 IP 的输入。
type GatewayPayerIPCheckInput struct {
	OrderNo     string
	ProviderRef string
}

// GatewayPayerIPCheckResult 是主动查单返回的状态与付款人 IP 事实。
type GatewayPayerIPCheckResult struct {
	Paid        bool
	PayerIP     string
	ProviderRef string
	Amount      money.Amount
}

// GatewayPayerIPChecker 是支持主动查单校验付款人 IP 与下单 IP 一致性的可选网关能力。
type GatewayPayerIPChecker interface {
	GatewayProvider
	RequiresPayerIPCheck(cfg jsonmap.JSON) bool
	QueryPayerIP(ctx context.Context, cfg jsonmap.JSON, input GatewayPayerIPCheckInput) (*GatewayPayerIPCheckResult, error)
}

// GatewayTransferCandidate 是一笔等待通过收款流水确认的支付。
type GatewayTransferCandidate struct {
	PaymentID uint
	CreatedAt time.Time
	ExpiresAt *time.Time
	Payload   jsonmap.JSON
}

// GatewayTransferMatch 是一条收款流水与一笔支付的匹配结果。
// TransferRef 是收款方流水的全局唯一编号，同一编号只能确认一笔支付。
type GatewayTransferMatch struct {
	PaymentID   uint
	TransferRef string
	PaidAt      *time.Time
	Payload     jsonmap.JSON
}

// GatewayTransferPoller 是没有异步通知、靠主动拉取收款流水并按唯一金额确认到账的网关能力
// （如 BinancePay 个人账户收款）。支付服务定时调用 MatchTransfers。
type GatewayTransferPoller interface {
	GatewayProvider
	// TransferMatchGrace 返回支付过期后仍接受匹配的宽限期。
	TransferMatchGrace() time.Duration
	// TransferMatchKey 返回 ProviderPayload 在同一渠道候选支付中必须唯一的匹配键（如「币种:唯一金额」），
	// 为空表示该支付不参与唯一性校验。CreatePayment 对此类网关必须是纯本地计算（不发外部请求），
	// 支付服务会在写入冲突时重新调用 CreatePayment 重新分配。
	TransferMatchKey(payload jsonmap.JSON) string
	MatchTransfers(ctx context.Context, cfg jsonmap.JSON, candidates []GatewayTransferCandidate, now time.Time) ([]GatewayTransferMatch, error)
}

// GatewayRegistry 是应用层使用的只读网关注册表端口。
type GatewayRegistry interface {
	Lookup(providerType, channelType string) (GatewayProvider, bool)
}
