package application

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/dujiao-next/internal/constants"
	mappingcontract "github.com/dujiao-next/internal/modules/catalog/mapping/contract"
	mappingdomain "github.com/dujiao-next/internal/modules/catalog/mapping/domain"
	"github.com/dujiao-next/internal/upstream"

	"github.com/shopspring/decimal"
)

// 文件组织约定:
//   service.go       — 端口/错误/装配 + 基础查询与 CRUD
//   import.go        — 单品导入 + 上游元数据列表 + 图片下载
//   batch_import.go  — 批量导入与上游分类自动创建
//   sync.go          — 同步流程（单品 / 全量库存 / 下单前兜底）
//   markup.go        — 加价重算
//   pricing.go       — 汇率与加价换算

type Options struct {
	Mappings     mappingcontract.MappingRepository
	SKUMappings  mappingcontract.SKUMappingRepository
	Products     mappingcontract.ProductRepository
	SKUs         mappingcontract.SKURepository
	Categories   mappingcontract.CategoryRepository
	Connections  mappingcontract.ConnectionProvider
	Media        mappingcontract.MediaRecorder
	Transactions mappingcontract.UnitOfWork
}

// Service 承载本地商品与上游站点之间的映射用例。
type Service struct {
	mappings        mappingcontract.MappingRepository
	skuMappings     mappingcontract.SKUMappingRepository
	products        mappingcontract.ProductRepository
	skus            mappingcontract.SKURepository
	categories      mappingcontract.CategoryRepository
	connections     mappingcontract.ConnectionProvider
	media           mappingcontract.MediaRecorder
	transactions    mappingcontract.UnitOfWork
	categoryCreator mappingcontract.CategoryCreator
	settings        mappingcontract.SettingsProvider
}

func NewService(options Options) (*Service, error) {
	if options.Media == nil {
		return nil, mappingcontract.ErrMediaRecorderRequired
	}
	return &Service{
		mappings:     options.Mappings,
		skuMappings:  options.SKUMappings,
		products:     options.Products,
		skus:         options.SKUs,
		categories:   options.Categories,
		connections:  options.Connections,
		media:        options.Media,
		transactions: options.Transactions,
	}, nil
}

// SetCategoryCreator 注入分类创建端口（装配时调用）。
func (s *Service) SetCategoryCreator(creator mappingcontract.CategoryCreator) {
	s.categoryCreator = creator
}

// SetSettings 注入设置端口（用于读取上游同步动态配置）。
func (s *Service) SetSettings(settings mappingcontract.SettingsProvider) {
	s.settings = settings
}

// GetByID 获取映射详情
func (s *Service) GetByID(id uint) (*mappingdomain.Mapping, error) {
	return s.mappings.GetByID(id)
}

// List 列表查询映射
func (s *Service) List(filter mappingcontract.ListFilter) ([]mappingdomain.Mapping, int64, error) {
	return s.mappings.List(filter)
}

// SetActive 启用/禁用映射
func (s *Service) SetActive(id uint, active bool) error {
	mapping, err := s.mappings.GetByID(id)
	if err != nil {
		return err
	}
	if mapping == nil {
		return mappingcontract.ErrMappingNotFound
	}
	mapping.IsActive = active
	return s.mappings.Update(mapping)
}

// Delete 删除映射（不删除本地商品）
func (s *Service) Delete(id uint) error {
	mapping, err := s.mappings.GetByID(id)
	if err != nil {
		return err
	}
	if mapping == nil {
		return mappingcontract.ErrMappingNotFound
	}

	// 删除 SKU 映射
	if err := s.skuMappings.DeleteByProductMapping(id); err != nil {
		return err
	}

	// 还原本地商品状态：取消映射标记、交付类型改回 manual、自动下架
	if mapping.LocalProductID > 0 {
		localProduct, err := s.products.GetByID(strconv.FormatUint(uint64(mapping.LocalProductID), 10))
		if err == nil && localProduct != nil {
			localProduct.IsMapped = false
			if localProduct.FulfillmentType == constants.FulfillmentTypeUpstream {
				localProduct.FulfillmentType = constants.FulfillmentTypeManual
				localProduct.IsActive = false // 下架，防止用户下单后无法交付
			}
			_ = s.products.Update(localProduct)
		}
	}

	return s.mappings.Delete(id)
}

// GetSKUMappings 获取映射的 SKU 映射列表
func (s *Service) GetSKUMappings(mappingID uint) ([]mappingdomain.SKUMapping, error) {
	return s.skuMappings.ListByProductMapping(mappingID)
}

// GetMappedUpstreamIDs 获取指定连接下所有已映射的上游商品 ID
func (s *Service) GetMappedUpstreamIDs(connectionID uint) ([]uint, error) {
	return s.mappings.ListUpstreamIDsByConnection(connectionID)
}

func validBudgetAmount(n decimal.Decimal) bool {
	return n.Exponent() >= -18 && n.Exponent() <= 18 && !n.IsNegative() && n.LessThan(decimal.New(1, 18)) && n.Equal(n.Truncate(2))
}

func observe(adapter upstream.Adapter, currency string) mappingcontract.BalanceSample {
	sample := mappingcontract.BalanceSample{Started: time.Now().UTC(), Currency: currency}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	info, err := adapter.Ping(ctx)
	if err != nil || info == nil {
		return sample
	}
	unit := strings.ToUpper(strings.TrimSpace(info.Currency))
	amount, err := decimal.NewFromString(strings.TrimSpace(info.Balance))
	if len(unit) != 3 || strings.Trim(unit, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" || (currency != "" && currency != unit) || err != nil || !validBudgetAmount(amount) {
		return sample
	}
	sample.Valid = true
	sample.Currency = unit
	sample.Amount = amount
	return sample
}

func (s *Service) SaveStock(id uint, in mappingcontract.StockSettings) error {
	m, err := s.mappings.GetByID(id)
	if err != nil {
		return err
	}
	if m == nil {
		return mappingcontract.ErrMappingNotFound
	}
	sample := mappingcontract.BalanceSample{Started: time.Now().UTC()}
	if b := in.Budget; b != nil {
		if !validBudgetAmount(b.Floor) || !validBudgetAmount(b.ExpectedFloor) {
			return mappingcontract.ErrStockConflict
		}
		if b.Enabled {
			conn, err := s.connections.GetByID(m.ConnectionID)
			if err != nil || conn == nil {
				return mappingcontract.ErrStockConflict
			}
			adapter, err := s.connections.GetAdapter(conn)
			if err != nil {
				return mappingcontract.ErrStockConflict
			}
			sample = observe(adapter, conn.BudgetCurrency)
			if !sample.Valid {
				if conn.BudgetEnabled {
					if err := s.skuMappings.ObserveBalance(conn.ID, sample); err != nil {
						return err
					}
				}
				return mappingcontract.ErrStockConflict
			}
		}
	}
	return s.skuMappings.SaveStock(id, m.ConnectionID, in, sample)
}

// Refresh outside the order transaction. A failed observation cannot authorize
// a sale. The order transaction rechecks the shared pool under a row lock.
func (s *Service) checkSupply(m *mappingdomain.SKUMapping, qty int) error {
	if m == nil || m.StockView == nil {
		return nil
	}
	if m.StockView.BalanceEnabled {

		link, err := s.mappings.GetByID(m.ProductMappingID)
		if err != nil || link == nil {
			return mappingcontract.ErrUpstreamStockInsufficient
		}
		conn, err := s.connections.GetByID(link.ConnectionID)
		if err != nil || conn == nil {
			return mappingcontract.ErrUpstreamStockInsufficient
		}
		adapter, err := s.connections.GetAdapter(conn)
		if err != nil {
			return mappingcontract.ErrUpstreamStockInsufficient
		}
		sample := observe(adapter, conn.BudgetCurrency)
		if err = s.skuMappings.ObserveBalance(conn.ID, sample); err != nil || !sample.Valid {
			return mappingcontract.ErrUpstreamStockInsufficient
		}
		m, err = s.skuMappings.GetByLocalSKUID(m.LocalSKUID)
		if err != nil || m == nil {
			return mappingcontract.ErrUpstreamStockInsufficient
		}
	}
	if n := m.AvailableStock(); n >= 0 && n < qty {
		return mappingcontract.ErrUpstreamStockInsufficient
	}
	return nil
}
