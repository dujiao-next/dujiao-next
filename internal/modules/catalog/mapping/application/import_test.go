package application

import (
	"context"
	"testing"

	mappingcontract "github.com/dujiao-next/internal/modules/catalog/mapping/contract"
	mappingdomain "github.com/dujiao-next/internal/modules/catalog/mapping/domain"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"

	"github.com/dujiao-next/internal/shared/money"
	"github.com/dujiao-next/internal/upstream"

	siteconnectiondomain "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/shopspring/decimal"
	"reflect"
	"time"
)

func TestConvertUpstreamWholesalePricesRemapsUpstreamSKUScope(t *testing.T) {
	tiers := convertUpstreamWholesalePrices(productdomain.WholesalePriceTiers{
		{SKUID: 201, MinQuantity: 5, UnitPrice: money.FromDecimal(decimal.NewFromInt(80))},
	}, decimal.NewFromInt(1), decimal.Zero, "none", buildUpstreamWholesaleSKUIndex(
		[]productdomain.ProductSKU{{ID: 11, SKUCode: "SKU-A"}},
		[]upstream.UpstreamSKU{{ID: 201, SKUCode: "SKU-A"}},
		nil,
	))

	if len(tiers) != 1 {
		t.Fatalf("expected 1 tier, got %d", len(tiers))
	}
	if tiers[0].SKUID != 11 || tiers[0].SKUCode != "SKU-A" {
		t.Fatalf("expected upstream SKU scope to be remapped, got %+v", tiers[0])
	}
}

func TestConvertUpstreamWholesalePricesDropsUnmappedUpstreamSKUID(t *testing.T) {
	tiers := convertUpstreamWholesalePrices(productdomain.WholesalePriceTiers{
		{SKUID: 201, MinQuantity: 5, UnitPrice: money.FromDecimal(decimal.NewFromInt(80))},
	}, decimal.NewFromInt(1), decimal.Zero, "none")

	if len(tiers) != 0 {
		t.Fatalf("expected unmapped upstream sku_id tier to be dropped, got %+v", tiers)
	}
}

// pagedProductsAdapter 只实现 ListProducts：前 total 条商品按页返回，ignorePage 模拟上游忽略 page 参数，
// clampPageSize 模拟旧上游把 page_size 压到自己的上限（并在响应里回声）。
type pagedProductsAdapter struct {
	upstream.Adapter
	total         int
	ignorePage    bool
	clampPageSize int
	calls         int
	categoryIDs   []uint
}

func (a *pagedProductsAdapter) ListProducts(_ context.Context, opts upstream.ListProductsOpts) (*upstream.ProductListResult, error) {
	a.calls++
	a.categoryIDs = append(a.categoryIDs, opts.CategoryID)
	page := opts.Page
	if a.ignorePage {
		page = 1
	}
	pageSize := opts.PageSize
	if a.clampPageSize > 0 && pageSize > a.clampPageSize {
		pageSize = a.clampPageSize
	}
	var items []upstream.UpstreamProduct
	for id := (page-1)*pageSize + 1; id <= a.total && len(items) < pageSize; id++ {
		catID := uint(id % 3)
		if opts.CategoryID != 0 {
			catID = opts.CategoryID
		}
		items = append(items, upstream.UpstreamProduct{ID: uint(id), CategoryID: catID})
	}
	if a.ignorePage {
		return &upstream.ProductListResult{Total: 1 << 30, Items: items, CategoryID: opts.CategoryID, Page: page, PageSize: pageSize}, nil
	}
	return &upstream.ProductListResult{Total: a.total, Items: items, CategoryID: opts.CategoryID, Page: page, PageSize: pageSize}, nil
}

func TestListAllUpstreamProductsWalksEveryPage(t *testing.T) {
	adapter := &pagedProductsAdapter{total: 120}
	products, err := listAllUpstreamProducts(context.Background(), adapter)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(products) != 120 || adapter.calls != 1 {
		t.Fatalf("expected 120 products in 1 call, got %d in %d", len(products), adapter.calls)
	}
}

func TestListUpstreamProductsByCategoryPassesCategoryIDAcrossPages(t *testing.T) {
	adapter := &pagedProductsAdapter{total: 120, clampPageSize: 50}
	products, err := listUpstreamProductsByCategory(context.Background(), adapter, 9)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(products) != 120 || adapter.calls != 3 {
		t.Fatalf("expected 120 products in 3 calls, got %d in %d", len(products), adapter.calls)
	}
	for i, catID := range adapter.categoryIDs {
		if catID != 9 {
			t.Fatalf("page %d call expected CategoryID=9, got %d", i+1, catID)
		}
	}
}

// 旧上游会把 page_size 压到 50：不能把"返回条数 < 请求条数"当成最后一页，
// 否则商品多的站点只能拉到第一页。
func TestListAllUpstreamProductsHonorsClampedPageSize(t *testing.T) {
	adapter := &pagedProductsAdapter{total: 120, clampPageSize: 50}
	products, err := listAllUpstreamProducts(context.Background(), adapter)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(products) != 120 || adapter.calls != 3 {
		t.Fatalf("expected 120 products in 3 calls, got %d in %d", len(products), adapter.calls)
	}
}

// endlessProductsAdapter 每页都返回全新的商品，total 永远追不上，用于验证翻页上限兜底。
type endlessProductsAdapter struct {
	upstream.Adapter
	calls int
}

func (a *endlessProductsAdapter) ListProducts(_ context.Context, opts upstream.ListProductsOpts) (*upstream.ProductListResult, error) {
	a.calls++
	size := opts.PageSize
	if size <= 0 {
		size = 50
	}
	items := make([]upstream.UpstreamProduct, 0, size)
	for i := 0; i < size; i++ {
		items = append(items, upstream.UpstreamProduct{ID: uint((a.calls-1)*size + i + 1)})
	}
	return &upstream.ProductListResult{Total: 1 << 30, Items: items, Page: opts.Page, PageSize: size}, nil
}

func TestListAllUpstreamProductsStopsAtPageLimit(t *testing.T) {
	adapter := &endlessProductsAdapter{}
	if _, err := listAllUpstreamProducts(context.Background(), adapter); err == nil {
		t.Fatal("expected error when upstream pagination never reaches total")
	}
	if adapter.calls != maxUpstreamProductPages {
		t.Fatalf("expected %d calls, got %d", maxUpstreamProductPages, adapter.calls)
	}
}

// 某一页没有带来任何新商品（上游或其缓存重复返回同一批数据）时应立即结束，
// 不必跑满页数上限。
func TestListAllUpstreamProductsStopsWhenPageAddsNothing(t *testing.T) {
	adapter := &pagedProductsAdapter{total: 1 << 30, ignorePage: true}
	products, err := listAllUpstreamProducts(context.Background(), adapter)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(products) != upstreamProductPageSize || adapter.calls != 2 {
		t.Fatalf("expected %d products in 2 calls, got %d in %d", upstreamProductPageSize, len(products), adapter.calls)
	}
}

// updateRecordingMappings 只实现回填用到的写入方法，用于验证写入了哪些映射。
// 回填走的是单列更新（UpdateUpstreamCategoryID），不是整行 Update。
type updateRecordingMappings struct {
	mappingcontract.MappingRepository
	updated map[uint]uint
}

func (r *updateRecordingMappings) UpdateUpstreamCategoryID(id uint, upstreamCategoryID uint) error {
	r.updated[id] = upstreamCategoryID
	return nil
}

func TestBackfillUpstreamCategoryIDsFillsOnlyMissing(t *testing.T) {
	repo := &updateRecordingMappings{updated: map[uint]uint{}}
	svc := &Service{mappings: repo}
	adapter := &pagedProductsAdapter{total: 5}
	// 商品 ID → 分类 ID = id%3：1→1, 2→2, 3→0, 4→1
	mappings := []mappingdomain.Mapping{
		{ID: 1, UpstreamProductID: 1},
		{ID: 2, UpstreamProductID: 2, UpstreamCategoryID: 99}, // 已有分类，不能被覆盖
		{ID: 3, UpstreamProductID: 3},                         // 上游未分类，保持 0
		{ID: 4, UpstreamProductID: 4},
	}

	svc.backfillUpstreamCategoryIDs(context.Background(), adapter, 1, mappings)

	if mappings[0].UpstreamCategoryID != 1 || mappings[1].UpstreamCategoryID != 99 ||
		mappings[2].UpstreamCategoryID != 0 || mappings[3].UpstreamCategoryID != 1 {
		t.Fatalf("unexpected backfill result: %+v", mappings)
	}
	if len(repo.updated) != 2 || repo.updated[1] != 1 || repo.updated[4] != 1 {
		t.Fatalf("expected only mappings 1 and 4 persisted, got %v", repo.updated)
	}

	// 全部都有分类时不应再请求上游
	adapter.calls = 0
	svc.backfillUpstreamCategoryIDs(context.Background(), adapter, 1, []mappingdomain.Mapping{{ID: 9, UpstreamCategoryID: 5}})
	if adapter.calls != 0 {
		t.Fatalf("expected no upstream request when nothing to backfill, got %d", adapter.calls)
	}
}

type metadataMappingRepo struct {
	mappingcontract.SKUMappingRepository
	rows    []mappingdomain.SKUMapping
	created []mappingdomain.SKUMapping
	updated []mappingdomain.SKUMapping
}

func (r *metadataMappingRepo) ListByProductMapping(_ uint) ([]mappingdomain.SKUMapping, error) {
	return r.rows, nil
}
func (r *metadataMappingRepo) Create(item *mappingdomain.SKUMapping) error {
	r.created = append(r.created, *item)
	return nil
}
func (r *metadataMappingRepo) Update(item *mappingdomain.SKUMapping) error {
	r.updated = append(r.updated, *item)
	return nil
}

func TestCreateSKUMappingsPreservesMetadata(t *testing.T) {
	repo := &metadataMappingRepo{}
	metadata := jsonmap.JSON{"code": "product-code", "race": "race-a", "sku": "sku-a"}
	err := createSKUMappings(repo, 1, []productdomain.ProductSKU{{ID: 10, SKUCode: "A"}}, []upstream.UpstreamSKU{{ID: 20, SKUCode: "A", PriceAmount: "1", Metadata: metadata}})
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.created) != 1 || !reflect.DeepEqual(repo.created[0].UpstreamMetadata, metadata) {
		t.Fatalf("metadata lost on import: %#v", repo.created)
	}
}

func TestSyncSKUMappingsPreservesMetadata(t *testing.T) {
	for _, periodic := range []bool{false, true} {
		t.Run(map[bool]string{false: "manual", true: "periodic"}[periodic], func(t *testing.T) {
			metadata := jsonmap.JSON{"code": "product-code", "race": "race-a", "sku": "sku-a"}
			product := &upstream.UpstreamProduct{ID: 20, IsActive: true, SKUs: []upstream.UpstreamSKU{
				{ID: 21, SKUCode: "A", PriceAmount: "1", IsActive: true, Metadata: metadata},
				{ID: 22, SKUCode: "B", PriceAmount: "2", IsActive: true, Metadata: metadata},
			}}
			mapping := &mappingdomain.Mapping{ID: 1, ConnectionID: 1, LocalProductID: 10, UpstreamProductID: 20}
			conn := &siteconnectiondomain.Connection{ID: 1, ExchangeRate: decimal.NewFromInt(1)}
			repo := &metadataMappingRepo{rows: []mappingdomain.SKUMapping{{LocalSKUID: 11, UpstreamSKUID: 21}}}
			svc := &Service{mappings: staticMappingRepo{mapping: mapping}, products: staticProductRepo{}, skus: &creatingSKURepo{}, skuMappings: repo, connections: staticConnectionProvider{conn: conn, adapter: &parentCategoryAdapter{product: product}}}
			if periodic {
				now := time.Now()
				svc.syncProductFromData(mapping, conn, product, &now, nil, true)
			} else if err := svc.SyncProduct(1); err != nil {
				t.Fatal(err)
			}
			if len(repo.updated) != 1 || !reflect.DeepEqual(repo.updated[0].UpstreamMetadata, metadata) {
				t.Fatalf("metadata lost updating mapping: %#v", repo.updated)
			}
			if len(repo.created) != 1 || !reflect.DeepEqual(repo.created[0].UpstreamMetadata, metadata) {
				t.Fatalf("metadata lost creating mapping: %#v", repo.created)
			}
		})
	}
}
