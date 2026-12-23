package gormstore

import (
	"errors"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/notification/contract"
	"github.com/dujiao-next/internal/modules/notification/domain"
	"github.com/dujiao-next/internal/persistence/gormutil"

	"gorm.io/gorm"
)

// LogStore 是通知日志的 GORM 存储实现。
type LogStore struct {
	db *gorm.DB
}

func NewLogStore(db *gorm.DB) *LogStore {
	return &LogStore{db: db}
}

func notificationSource(bizType string) string {
	switch bizType {
	case constants.NotificationBizTypeOrder:
		return "orders"
	case constants.NotificationBizTypeProcurement:
		return "procurement_orders"
	default:
		return ""
	}
}

// SourceExists 让排队的订单和采购通知在业务记录删除后直接结束。
func (r *LogStore) SourceExists(bizType string, bizID uint) (bool, error) {
	table := notificationSource(bizType)
	if table == "" || bizID == 0 {
		return true, nil
	}
	var count int64
	err := r.db.Table(table).Where("id = ? AND deleted_at IS NULL", bizID).Count(&count).Error
	return count > 0, err
}

// Create 创建通知日志
func (r *LogStore) Create(log *domain.NotificationLog) error {
	if log == nil {
		return nil
	}
	// 发送期间也可能删除订单，写入时再次检查。不能在网络调用期间持有数据库锁。
	if table := notificationSource(log.BizType); table != "" && log.BizID != 0 && !log.IsTest {
		err := gormutil.CreateWithParent(r.db, table, log.BizID, log)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	return r.db.Create(log).Error
}

// ListAdmin 管理端查询通知日志
func (r *LogStore) ListAdmin(filter contract.LogListFilter) ([]domain.NotificationLog, int64, error) {
	query := r.db.Model(&domain.NotificationLog{})
	if filter.Channel != "" {
		query = query.Where("channel = ?", filter.Channel)
	}
	if filter.Status != "" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.EventType != "" {
		query = query.Where("event_type = ?", filter.EventType)
	}
	if filter.IsTest != nil {
		query = query.Where("is_test = ?", *filter.IsTest)
	}
	if filter.CreatedFrom != nil {
		query = query.Where("created_at >= ?", *filter.CreatedFrom)
	}
	if filter.CreatedTo != nil {
		query = query.Where("created_at <= ?", *filter.CreatedTo)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	query = gormutil.ApplyPagination(query, filter.Page, filter.PageSize)

	logs := make([]domain.NotificationLog, 0)
	if err := query.Order("id DESC").Find(&logs).Error; err != nil {
		return nil, 0, err
	}
	return logs, total, nil
}

var _ contract.LogRepository = (*LogStore)(nil)
