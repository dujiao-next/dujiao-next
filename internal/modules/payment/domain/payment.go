package domain

import (
	"strings"
	"time"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

// PayerIPCheckSummary 是支付异步回调 IP 一致性校验的非敏感只读摘要，供后台脱敏响应展示。
type PayerIPCheckSummary struct {
	Checked    bool   `json:"checked"`
	Matched    bool   `json:"matched"`
	ReasonCode string `json:"reason_code,omitempty"`
	Reason     string `json:"reason,omitempty"`
	OrderIP    string `json:"order_ip,omitempty"`
	PayerIP    string `json:"payer_ip,omitempty"`
	CheckedAt  string `json:"checked_at,omitempty"`
}

// ExtractPayerIPCheck 从 ProviderPayload 中提取非敏感的付款人 IP 核验摘要。
func ExtractPayerIPCheck(payload jsonmap.JSON) *PayerIPCheckSummary {
	if payload == nil {
		return nil
	}
	var rawMap map[string]interface{}
	switch v := payload["payer_ip_check"].(type) {
	case jsonmap.JSON:
		rawMap = v
	case map[string]interface{}:
		rawMap = v
	default:
		return nil
	}
	checked, _ := rawMap["checked"].(bool)
	if !checked {
		return nil
	}
	matched, _ := rawMap["matched"].(bool)
	reasonCode, _ := rawMap["reason_code"].(string)
	reason, _ := rawMap["reason"].(string)
	orderIP, _ := rawMap["order_ip"].(string)
	payerIP, _ := rawMap["payer_ip"].(string)
	checkedAt, _ := rawMap["checked_at"].(string)
	return &PayerIPCheckSummary{
		Checked:    true,
		Matched:    matched,
		ReasonCode: strings.TrimSpace(reasonCode),
		Reason:     strings.TrimSpace(reason),
		OrderIP:    strings.TrimSpace(orderIP),
		PayerIP:    strings.TrimSpace(payerIP),
		CheckedAt:  strings.TrimSpace(checkedAt),
	}
}

// Payment 支付记录
type Payment struct {
	ID                    uint                 `gorm:"primarykey" json:"id"`                                             // 主键
	OrderID               uint                 `gorm:"index;not null" json:"order_id"`                                   // 订单ID
	ChannelID             uint                 `gorm:"index;not null" json:"channel_id"`                                 // 支付渠道ID
	ProviderType          string               `gorm:"not null" json:"provider_type"`                                    // 提供方类型（official/epay）
	ChannelType           string               `gorm:"not null" json:"channel_type"`                                     // 渠道类型（wechat/alipay/qqpay/paypal）
	InteractionMode       string               `gorm:"not null" json:"interaction_mode"`                                 // 交互方式（qr/redirect）
	Amount                money.Amount         `gorm:"type:decimal(20,2);not null" json:"amount"`                        // 用户实际支付金额（由 FeePolicy 快照确定）
	FeeRate               money.Amount         `gorm:"type:decimal(6,2);not null;default:0" json:"fee_rate"`             // 手续费比例（百分比）
	FixedFee              money.Amount         `gorm:"type:decimal(6,2);not null;default:0" json:"fixed_fee"`            // 固定手续费
	FeeAmount             money.Amount         `gorm:"type:decimal(20,2);not null;default:0" json:"fee_amount"`          // 手续费金额
	FeePolicy             string               `gorm:"type:varchar(32);index;not null;default:'none'" json:"fee_policy"` // 创建时的手续费策略快照
	Currency              string               `gorm:"not null" json:"currency"`                                         // 币种
	Status                string               `gorm:"index;not null" json:"status"`                                     // 支付状态
	ExceptionCode         string               `gorm:"type:varchar(64);index" json:"exception_code,omitempty"`           // 迟到/重复成功等需人工关注的异常
	ProviderRef           string               `gorm:"index" json:"provider_ref"`                                        // 第三方流水号
	GatewayOrderNo        string               `gorm:"index;size:64" json:"gateway_order_no"`                            // 网关侧订单号
	ProviderPayload       jsonmap.JSON         `gorm:"type:json" json:"provider_payload"`                                // 第三方回调数据
	PayURL                string               `gorm:"type:text" json:"pay_url"`                                         // 跳转链接
	QRCode                string               `gorm:"type:text" json:"qr_code"`                                         // 二维码内容/地址
	CreatedAt             time.Time            `gorm:"index" json:"created_at"`                                          // 创建时间
	UpdatedAt             time.Time            `gorm:"index" json:"updated_at"`                                          // 更新时间
	PaidAt                *time.Time           `gorm:"index" json:"paid_at"`                                             // 支付时间
	ExpiredAt             *time.Time           `gorm:"index" json:"expired_at"`                                          // 过期时间
	SupersededAt          *time.Time           `gorm:"index" json:"superseded_at,omitempty"`                             // 被新支付链接替换的时间
	SupersededByPaymentID *uint                `gorm:"index" json:"superseded_by_payment_id,omitempty"`                  // 替换此记录的新支付ID
	CallbackAt            *time.Time           `gorm:"index" json:"callback_at"`                                         // 回调时间
	DeletedAt             *time.Time           `gorm:"index" json:"-"`                                                   // 软删除时间
	ChannelName           string               `gorm:"-" json:"channel_name,omitempty"`                                  // 支付渠道名称（非数据库字段，JOIN 填充）
	DisplayChannelType    string               `gorm:"-" json:"display_channel_type,omitempty"`                          // 展示用渠道类型（非数据库字段）
	PayerIPCheck          *PayerIPCheckSummary `gorm:"-" json:"payer_ip_check,omitempty"`                                // 付款人 IP 一致性校验摘要（非数据库字段）
}

// TableName 指定表名
func (Payment) TableName() string {
	return "payments"
}
