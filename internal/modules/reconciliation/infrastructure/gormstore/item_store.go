package gormstore

import (
	reconciliationcontract "github.com/dujiao-next/internal/modules/reconciliation/contract"
	reconciliationdomain "github.com/dujiao-next/internal/modules/reconciliation/domain"
	"github.com/dujiao-next/internal/persistence/gormutil"

	"gorm.io/gorm"
)

type ItemStore struct {
	db *gorm.DB
}

var _ reconciliationcontract.ItemRepository = (*ItemStore)(nil)

func NewItemStore(db *gorm.DB) *ItemStore { return &ItemStore{db: db} }

func (s *ItemStore) BatchCreate(items []reconciliationdomain.Item) error {
	if len(items) == 0 {
		return nil
	}
	// 上游查单可能耗时很长，写回时若本次对账的采购单已被删除，应当重新对账。
	ids := make([]uint, len(items))
	for i := range items {
		ids[i] = items[i].ProcurementOrderID
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		found, err := gormutil.LockActiveIDs(tx, "procurement_orders", ids)
		if err != nil {
			return err
		}
		if len(found) != len(ids) {
			return gorm.ErrRecordNotFound
		}
		return tx.Create(&items).Error
	})
}

func (s *ItemStore) GetByID(id uint) (*reconciliationdomain.Item, error) {
	var item reconciliationdomain.Item
	if err := s.db.First(&item, id).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *ItemStore) Update(item *reconciliationdomain.Item) error {
	if item == nil || item.ID == 0 {
		return gorm.ErrRecordNotFound
	}
	// 人工处理对账差异期间采购单可能已随订单删除，禁止重新插入历史差异。
	result := s.db.Select("*").Where("id = ?", item.ID).Updates(item)
	if result.Error == nil && result.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return result.Error
}

func (s *ItemStore) ListByJobID(jobID uint, page, pageSize int) ([]reconciliationdomain.Item, int64, error) {
	var items []reconciliationdomain.Item
	var total int64
	query := s.db.Model(&reconciliationdomain.Item{}).Where("job_id = ?", jobID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("id ASC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
