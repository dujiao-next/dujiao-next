package consumer

import (
	"context"

	"github.com/dujiao-next/internal/logger"

	"github.com/hibiken/asynq"
)

// handlePaymentPollTransfers 拉取 BinancePay 等渠道的收款流水并确认到账。
// 单轮失败只记录日志，下一轮调度会自动重试，因此始终返回 nil，避免任务进入重试 / 归档。
func (c *Consumer) handlePaymentPollTransfers(ctx context.Context, _ *asynq.Task) error {
	if c == nil || c.Container == nil || c.PaymentService == nil {
		logger.Debugw("worker_payment_poll_transfers_skip_nil")
		return nil
	}
	if confirmed := c.PaymentService.PollTransferPayments(ctx); confirmed > 0 {
		logger.Infow("worker_payment_poll_transfers_confirmed", "count", confirmed)
	}
	return nil
}
