package gormstore

import (
	"slices"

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
	// 仅对关联的采购单去重，按 ID 升序分批加锁，保留每一条差异明细。
	ids := make([]uint, 0, len(items))
	for i := range items {
		if id := items[i].ProcurementOrderID; id != 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return s.db.Transaction(func(tx *gorm.DB) error {
		// 上游查单期间采购单可能已被删除，全部核对通过后再写入。
		for batch := range slices.Chunk(ids, 400) {
			found, err := gormutil.LockActiveIDs(tx, "procurement_orders", batch)
			if err != nil {
				return err
			}
			if len(found) != len(batch) {
				return gorm.ErrRecordNotFound
			}
		}
		// 每条明细包含多个字段，限制单次 INSERT 的绑定参数数量。
		return tx.CreateInBatches(&items, 50).Error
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
