package application

import (
	"context"
	"errors"
	"fmt"
	"github.com/dujiao-next/internal/cache"
	"time"

	mappingcontract "github.com/dujiao-next/internal/modules/catalog/mapping/contract"
	mappingdomain "github.com/dujiao-next/internal/modules/catalog/mapping/domain"
	siteconnectioncontract "github.com/dujiao-next/internal/modules/siteconnection/contract"

	categoryapp "github.com/dujiao-next/internal/modules/catalog/category/application"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"

	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/upstream"
)

// upstreamBatchScanMinIDs 按 ID 批量导入时，选中商品达到这个数量才考虑整站扫描。
// 是否真的扫描还要看上游规模：见 shouldScanUpstreamProducts。
const upstreamBatchScanMinIDs = 50

// shouldScanUpstreamProducts 判断整站扫描是否比逐个 GetProduct 更省请求。
// 先取第一页拿到 total 和上游实际的 page_size，估算扫描需要的页数：
// 需要的页数不少于选中数量时就不扫：请求数打平时逐个取下载的数据少得多
// （大型上游上选 50 个扫全站反而更慢）。
// 拿不到 total（旧上游）时保持旧行为——选中够多就扫。
func shouldScanUpstreamProducts(adapter upstream.Adapter, selected int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := adapter.ListProducts(ctx, upstream.ListProductsOpts{
		Page:     1,
		PageSize: upstreamProductPageSize,
	})
	if err != nil || result == nil || result.Total <= 0 {
		return true
	}
	pageSize := result.PageSize
	if pageSize <= 0 {
		pageSize = upstreamProductPageSize
	}
	pagesNeeded := (result.Total + pageSize - 1) / pageSize
	return pagesNeeded < selected
}

// acquireBatchImportLock 同一连接同时只允许一个批量导入：大批量导入常超过 HTTP 超时，
// 管理员重试时后台仍在跑上一批，并发导入会产生重复商品。
func acquireBatchImportLock(connectionID uint) (func(), error) {
	ctx := context.Background()
	key := fmt.Sprintf("mapping:batch_import:%d", connectionID)
	locked, err := cache.SetNX(ctx, key, "1", 2*time.Hour)
	if err != nil {
		// Redis 不可用时降级为不加锁
		return func() {}, nil
	}
	if !locked {
		return nil, mappingcontract.ErrBatchImportInProgress
	}
	return func() { _ = cache.Del(ctx, key) }, nil
}

// BatchUpstreamProductImportOutcome 单个商品批量导入结果（供 handler 组装响应）
type BatchUpstreamProductImportOutcome struct {
	UpstreamProductID uint
	Mapping           *mappingdomain.Mapping
	Err               error
}

// BatchImportUpstreamProducts 批量按 ID 导入上游商品。
// 当 autoCreateCategory 为 true 且未指定本地分类时，会一次性预拉取上游分类列表，
// 避免逐个商品都触发一次 ListCategories（N+1）。
func (s *Service) BatchImportUpstreamProducts(
	connectionID uint,
	upstreamProductIDs []uint,
	categoryID uint,
	autoCreateCategory bool,
) ([]BatchUpstreamProductImportOutcome, error) {
	if len(upstreamProductIDs) == 0 {
		return nil, nil
	}
	release, err := acquireBatchImportLock(connectionID)
	if err != nil {
		return nil, err
	}
	defer release()

	conn, err := s.connections.GetByID(connectionID)
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, siteconnectioncontract.ErrNotFound
	}

	// 需要上游分类树的两种情况，都只在整批开始前拉一次：
	//   1. 开自动创建分类（要给每个商品找到/建本地分类）；
	//   2. 连接配了分类加价（要按分类算价，含父分类继承）。
	// 否则每个商品都会各自 ListCategories 一次，200 个商品就是 200 次请求。
	adapter, err := s.connections.GetAdapter(conn)
	if err != nil {
		return nil, err
	}
	needCatMap := (autoCreateCategory && categoryID == 0) || len(conn.CategoryMarkups) > 0
	var catMap map[uint]upstream.UpstreamCategory
	if needCatMap {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		fetched, fetchErr := s.fetchUpstreamCategoryMap(ctx, adapter)
		if fetchErr != nil {
			// 配了分类加价时拿不到分类树就不能算价，整批拒绝比写入错价安全。
			return nil, fmt.Errorf("prefetch upstream categories: %w", fetchErr)
		}
		catMap = fetched
	}

	// 一次选中很多商品时，先比较「整站扫描」和「逐个 GetProduct」谁的请求更少：
	// 扫描需要 ceil(total/page_size) 次，逐个取需要选中数量次。商品多的上游上
	// 选中 50 个就扫全站反而更慢，所以按第一页的 total/page_size 决定。
	// 扫描失败或某个 ID 不在结果里时，回退到逐个 GetProduct，行为与之前一致。
	scanned := map[uint]upstream.UpstreamProduct{}
	if len(upstreamProductIDs) >= upstreamBatchScanMinIDs && shouldScanUpstreamProducts(adapter, len(upstreamProductIDs)) {
		if allProducts, scanErr := listAllUpstreamProducts(context.Background(), adapter); scanErr == nil {
			for _, p := range allProducts {
				scanned[p.ID] = p
			}
		}
	}

	outcomes := make([]BatchUpstreamProductImportOutcome, 0, len(upstreamProductIDs))
	for _, id := range upstreamProductIDs {
		var mapping *mappingdomain.Mapping
		var importErr error
		if p, ok := scanned[id]; ok {
			if importErr = s.ensureNoMapping(connectionID, id); importErr == nil {
				product := p
				mapping, importErr = s.importUpstreamProductData(connectionID, conn, adapter, &product, categoryID, "", autoCreateCategory, catMap)
			}
		} else {
			mapping, importErr = s.importUpstreamProduct(connectionID, id, categoryID, "", autoCreateCategory, catMap)
		}
		outcomes = append(outcomes, BatchUpstreamProductImportOutcome{
			UpstreamProductID: id,
			Mapping:           mapping,
			Err:               importErr,
		})
	}
	return outcomes, nil
}

// BatchImportByCategoryResult 按分类批量导入结果
type BatchImportByCategoryResult struct {
	Total        int    `json:"total"`
	SuccessCount int    `json:"success_count"`
	CategoryID   uint   `json:"category_id"`
	CategoryName string `json:"category_name,omitempty"`
	Errors       []struct {
		UpstreamProductID uint   `json:"upstream_product_id"`
		Error             string `json:"error"`
	} `json:"errors,omitempty"`
}

// BatchImportByCategory 按上游分类批量导入商品
func (s *Service) BatchImportByCategory(
	connectionID uint,
	upstreamCategoryID uint,
	autoCreateCategory bool,
	localCategoryID uint,
) (*BatchImportByCategoryResult, error) {
	release, err := acquireBatchImportLock(connectionID)
	if err != nil {
		return nil, err
	}
	defer release()
	conn, err := s.connections.GetByID(connectionID)
	if err != nil {
		return nil, err
	}
	if conn == nil {
		return nil, siteconnectioncontract.ErrNotFound
	}

	adapter, err := s.connections.GetAdapter(conn)
	if err != nil {
		return nil, err
	}

	// 上游「未分类」商品没有分类可供自动创建，必须由管理员指定本地分类
	if autoCreateCategory && localCategoryID == 0 && upstreamCategoryID == 0 {
		return nil, mappingcontract.ErrUpstreamProductNoCategory
	}

	// 确定本地分类 ID
	categoryID := localCategoryID
	categoryName := ""

	// 分类树既用于判断是否支持服务端按分类过滤，也用于自动建分类与分类加价算价；
	// 当 upstreamCategoryID > 0 时先拉一次并复用结果，避免后续重复请求。
	needCatMap := (autoCreateCategory && categoryID == 0) || len(conn.CategoryMarkups) > 0
	var (
		catResult *upstream.CategoryListResult
		catErr    error
		catMap    map[uint]upstream.UpstreamCategory
	)
	if upstreamCategoryID > 0 {
		catCtx, catCancel := context.WithTimeout(context.Background(), 15*time.Second)
		catResult, catErr = adapter.ListCategories(catCtx)
		catCancel()
		if needCatMap {
			if catErr != nil {
				return nil, fmt.Errorf("fetch upstream categories: %w", catErr)
			}
			if catResult == nil || !catResult.Supported {
				return nil, fmt.Errorf("fetch upstream categories: %w", errors.New("upstream does not support categories"))
			}
		}
	}

	var products []upstream.UpstreamProduct
	if upstreamCategoryID > 0 && catErr == nil && catResult != nil && catResult.ProductCategoryFilter {
		products, err = listUpstreamProductsByCategory(context.Background(), adapter, upstreamCategoryID)
	} else {
		products, err = listAllUpstreamProducts(context.Background(), adapter)
	}
	if err != nil {
		return nil, err
	}
	var targetProducts []upstream.UpstreamProduct
	for _, p := range products {
		if p.CategoryID == upstreamCategoryID {
			targetProducts = append(targetProducts, p)
		}
	}

	if len(targetProducts) == 0 {
		return &BatchImportByCategoryResult{Total: 0, SuccessCount: 0}, nil
	}

	if needCatMap {
		if upstreamCategoryID == 0 {
			catCtx, catCancel := context.WithTimeout(context.Background(), 15*time.Second)
			catResult, catErr = adapter.ListCategories(catCtx)
			catCancel()
			if catErr != nil {
				return nil, fmt.Errorf("fetch upstream categories: %w", catErr)
			}
			if catResult == nil || !catResult.Supported {
				return nil, fmt.Errorf("fetch upstream categories: %w", errors.New("upstream does not support categories"))
			}
		}
		catMap = make(map[uint]upstream.UpstreamCategory, len(catResult.Categories))
		for _, c := range catResult.Categories {
			catMap[c.ID] = c
		}
	}

	if autoCreateCategory && categoryID == 0 {
		cat, createErr := s.findOrCreateCategoryFromUpstream(upstreamCategoryID, catMap)
		if createErr != nil {
			return nil, fmt.Errorf("auto create category: %w", createErr)
		}
		categoryID = cat.ID
		if nameMap, ok := cat.NameJSON["zh-CN"]; ok {
			if n, ok := nameMap.(string); ok {
				categoryName = n
			}
		}
	}

	// 逐个导入。这里的商品来自上面的列表拉取，已经带齐 SKU/内容/图片，
	// 直接复用，避免每个商品再发一次 GetProduct 触发上游限流。
	result := &BatchImportByCategoryResult{
		Total:        len(targetProducts),
		CategoryID:   categoryID,
		CategoryName: categoryName,
	}
	for i := range targetProducts {
		p := &targetProducts[i]
		importErr := s.ensureNoMapping(connectionID, p.ID)
		if importErr == nil {
			_, importErr = s.importUpstreamProductData(connectionID, conn, adapter, p, categoryID, "", autoCreateCategory, catMap)
		}
		if importErr == nil {
			result.SuccessCount++
			continue
		}
		if errors.Is(importErr, mappingcontract.ErrMappingAlreadyExists) {
			result.SuccessCount++ // 已映射的算成功
			continue
		}
		result.Errors = append(result.Errors, struct {
			UpstreamProductID uint   `json:"upstream_product_id"`
			Error             string `json:"error"`
		}{
			UpstreamProductID: p.ID,
			Error:             importErr.Error(),
		})
	}

	return result, nil
}

// findOrCreateCategoryFromUpstream 根据上游分类信息查找或创建本地分类
func (s *Service) findOrCreateCategoryFromUpstream(
	upstreamCategoryID uint, catMap map[uint]upstream.UpstreamCategory,
) (*categorydomain.Category, error) {
	target, ok := catMap[upstreamCategoryID]
	if !ok {
		return nil, fmt.Errorf("upstream category %d not found", upstreamCategoryID)
	}

	// 如果上游分类有父分类，先确保父分类存在
	var localParentID uint
	if target.ParentID > 0 {
		if parent, parentOK := catMap[target.ParentID]; parentOK {
			parentCat, parentErr := s.findOrCreateLocalCategory(parent.Slug, parent.Name, 0)
			if parentErr != nil {
				return nil, fmt.Errorf("create parent category: %w", parentErr)
			}
			localParentID = parentCat.ID
		}
	}

	return s.findOrCreateLocalCategory(target.Slug, target.Name, localParentID)
}

// findOrCreateLocalCategory 按 slug 查找或创建本地分类
func (s *Service) findOrCreateLocalCategory(slug string, nameJSON jsonmap.JSON, parentID uint) (*categorydomain.Category, error) {
	// 先查找是否已存在同 slug 分类
	existing, err := s.categories.GetBySlug(slug)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	deleted, err := s.categories.GetBySlugUnscoped(slug)
	if err != nil {
		return nil, err
	}
	if deleted != nil {
		deleted.ParentID = parentID
		deleted.NameJSON = nameJSON
		deleted.IsActive = true
		if err := s.categories.Restore(deleted); err != nil {
			return nil, err
		}
		return deleted, nil
	}

	// 不存在，创建新分类
	if s.categoryCreator == nil {
		return nil, fmt.Errorf("category service not available")
	}

	cat, err := s.categoryCreator.Create(categoryapp.UpsertInput{
		ParentID: parentID,
		Slug:     slug,
		NameJSON: map[string]interface{}(nameJSON),
	})
	if err != nil {
		// slug 冲突，追加后缀重试
		if errors.Is(err, categoryapp.ErrSlugExists) {
			for i := 2; i <= 10; i++ {
				suffixedSlug := fmt.Sprintf("%s-%d", slug, i)
				cat, err = s.categoryCreator.Create(categoryapp.UpsertInput{
					ParentID: parentID,
					Slug:     suffixedSlug,
					NameJSON: map[string]interface{}(nameJSON),
				})
				if err == nil {
					return cat, nil
				}
				if !errors.Is(err, categoryapp.ErrSlugExists) {
					return nil, err
				}
			}
			return nil, fmt.Errorf("slug conflict after retries: %s", slug)
		}
		return nil, err
	}
	return cat, nil
}
