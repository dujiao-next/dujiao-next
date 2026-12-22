package productwrite

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"

	"github.com/dujiao-next/internal/constants"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

func TestSyncSingleProductSKUMultipleRowsKeepsSingleActive(t *testing.T) {
	service := NewWriteService(Options{})
	repo := newSyncSingleSKURepo(t)
	productID := uint(2001)

	inactiveDefault := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          productdomain.DefaultSKUCode,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(10)),
		ManualStockTotal: 9,
		IsActive:         false,
		SortOrder:        0,
	}
	firstActive := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          "A",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(20)),
		ManualStockTotal: 2,
		IsActive:         true,
		SortOrder:        2,
	}
	secondActive := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          "B",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(30)),
		ManualStockTotal: 4,
		IsActive:         true,
		SortOrder:        1,
	}
	if err := repo.Create(&inactiveDefault); err != nil {
		t.Fatalf("create inactive default sku failed: %v", err)
	}
	inactiveDefault.IsActive = false
	if err := repo.Update(&inactiveDefault); err != nil {
		t.Fatalf("update inactive default sku failed: %v", err)
	}
	if err := repo.Create(&firstActive); err != nil {
		t.Fatalf("create first active sku failed: %v", err)
	}
	if err := repo.Create(&secondActive); err != nil {
		t.Fatalf("create second active sku failed: %v", err)
	}

	targetPrice := decimal.RequireFromString("88.88")
	if err := service.syncSingleProductSKU(repo, nil, productID, "", targetPrice, decimal.Zero, stockPtr(5), false); err != nil {
		t.Fatalf("sync single sku failed: %v", err)
	}

	skus, err := repo.ListByProduct(productID, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	if len(skus) != 1 {
		t.Fatalf("expected exactly one sku row after collapsing to single spec, got %d: %+v", len(skus), skus)
	}
	// 存续的必须是 DEFAULT 行：单规格模式的唯一表示，且承载价格与库存。
	if skus[0].ID != inactiveDefault.ID {
		t.Fatalf("expected surviving row to be the DEFAULT sku id=%d, got id=%d", inactiveDefault.ID, skus[0].ID)
	}
	if !strings.EqualFold(skus[0].SKUCode, productdomain.DefaultSKUCode) {
		t.Fatalf("expected surviving row code DEFAULT, got %q", skus[0].SKUCode)
	}
	if !skus[0].IsActive {
		t.Fatalf("expected surviving DEFAULT row to be active: %+v", skus[0])
	}
	if !skus[0].PriceAmount.Equal(targetPrice) || skus[0].ManualStockTotal != 5 {
		t.Fatalf("unexpected synchronized SKU: %+v", skus[0])
	}
}

func TestSyncSingleProductSKURenamesSurvivorToDefault(t *testing.T) {
	service := NewWriteService(Options{})
	repo := newSyncSingleSKURepo(t)
	productID := uint(2003)

	// 没有任何 DEFAULT 行时，退化挑一行现存规格改名，保证存续行编码为 DEFAULT。
	first := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          "A",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(20)),
		ManualStockTotal: 2,
		IsActive:         true,
		SortOrder:        2,
	}
	second := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          "B",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(30)),
		ManualStockTotal: 4,
		IsActive:         true,
		SortOrder:        1,
	}
	if err := repo.Create(&first); err != nil {
		t.Fatalf("create sku A failed: %v", err)
	}
	if err := repo.Create(&second); err != nil {
		t.Fatalf("create sku B failed: %v", err)
	}

	targetPrice := decimal.RequireFromString("12.34")
	if err := service.syncSingleProductSKU(repo, nil, productID, "", targetPrice, decimal.Zero, stockPtr(7), false); err != nil {
		t.Fatalf("sync single sku failed: %v", err)
	}

	skus, err := repo.ListByProduct(productID, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	if len(skus) != 1 {
		t.Fatalf("expected exactly one sku row, got %d: %+v", len(skus), skus)
	}
	if !strings.EqualFold(skus[0].SKUCode, productdomain.DefaultSKUCode) {
		t.Fatalf("expected survivor renamed to DEFAULT, got %q", skus[0].SKUCode)
	}
	if !skus[0].PriceAmount.Equal(targetPrice) || skus[0].ManualStockTotal != 7 {
		t.Fatalf("unexpected synchronized SKU: %+v", skus[0])
	}
}

// 自动发货商品通过单规格路径删规格时，同样不能删掉还压着卡密库存的行。
func TestSyncSingleProductSKURejectsRemovingSKUWithCardSecretStock(t *testing.T) {
	service := NewWriteService(Options{})
	repo := newSyncSingleSKURepo(t)
	productID := uint(2004)

	target := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          productdomain.DefaultSKUCode,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(10)),
		ManualStockTotal: 0,
		IsActive:         true,
		SortOrder:        0,
	}
	withStock := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          "A",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(20)),
		ManualStockTotal: 0,
		IsActive:         true,
		SortOrder:        1,
	}
	if err := repo.Create(&target); err != nil {
		t.Fatalf("create default sku failed: %v", err)
	}
	if err := repo.Create(&withStock); err != nil {
		t.Fatalf("create sku A failed: %v", err)
	}

	cardSecrets := &memoryCardSecretRepo{available: map[uint]int64{withStock.ID: 3}}
	err := service.syncSingleProductSKU(repo, cardSecrets, productID, constants.FulfillmentTypeAuto, decimal.NewFromInt(10), decimal.Zero, stockPtr(0), false)
	if !errors.Is(err, productcontract.ErrProductSKUHasCardSecretStock) {
		t.Fatalf("expected ErrProductSKUHasCardSecretStock, got %v", err)
	}

	// 拒绝时不应留下半删状态。
	skus, listErr := repo.ListByProduct(productID, false)
	if listErr != nil {
		t.Fatalf("list sku failed: %v", listErr)
	}
	if len(skus) != 2 {
		t.Fatalf("expected both rows to survive rejection, got %d: %+v", len(skus), skus)
	}
}

type memoryCardSecretRepo struct {
	available map[uint]int64
}

func (repo *memoryCardSecretRepo) CountByProduct(_ uint, skuID uint) (int64, int64, int64, error) {
	available := repo.available[skuID]
	return available, available, 0, nil
}

func TestSyncSingleProductSKUNoActivePrefersDefaultCode(t *testing.T) {
	service := NewWriteService(Options{})
	repo := newSyncSingleSKURepo(t)
	productID := uint(2002)

	inactiveA := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          "A",
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(10)),
		ManualStockTotal: 3,
		IsActive:         false,
		SortOrder:        1,
	}
	inactiveDefault := productdomain.ProductSKU{
		ProductID:        productID,
		SKUCode:          productdomain.DefaultSKUCode,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(20)),
		ManualStockTotal: 8,
		IsActive:         false,
		SortOrder:        0,
	}
	if err := repo.Create(&inactiveA); err != nil {
		t.Fatalf("create inactive sku A failed: %v", err)
	}
	inactiveA.IsActive = false
	if err := repo.Update(&inactiveA); err != nil {
		t.Fatalf("update inactive sku A failed: %v", err)
	}
	if err := repo.Create(&inactiveDefault); err != nil {
		t.Fatalf("create inactive default sku failed: %v", err)
	}
	inactiveDefault.IsActive = false
	if err := repo.Update(&inactiveDefault); err != nil {
		t.Fatalf("update inactive default sku failed: %v", err)
	}

	targetPrice := decimal.RequireFromString("19.90")
	if err := service.syncSingleProductSKU(repo, nil, productID, "", targetPrice, decimal.Zero, stockPtr(6), false); err != nil {
		t.Fatalf("sync single sku failed: %v", err)
	}

	skus, err := repo.ListByProduct(productID, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	activeCount := 0
	for _, sku := range skus {
		if !sku.IsActive {
			continue
		}
		activeCount++
		if sku.ID != inactiveDefault.ID {
			t.Fatalf("expected default sku id=%d to be active, got id=%d", inactiveDefault.ID, sku.ID)
		}
		if !sku.PriceAmount.Equal(targetPrice) || sku.ManualStockTotal != 6 {
			t.Fatalf("unexpected synchronized DEFAULT SKU: %+v", sku)
		}
	}
	if activeCount != 1 {
		t.Fatalf("expected exactly one active sku, got %d", activeCount)
	}
}

type memorySKURepository struct {
	rows   []productdomain.ProductSKU
	nextID uint
}

func (repo *memorySKURepository) ListByProduct(productID uint, onlyActive bool) ([]productdomain.ProductSKU, error) {
	rows := make([]productdomain.ProductSKU, 0, len(repo.rows))
	for _, row := range repo.rows {
		if row.ProductID == productID && (!onlyActive || row.IsActive) {
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].SortOrder != rows[j].SortOrder {
			return rows[i].SortOrder > rows[j].SortOrder
		}
		return rows[i].ID < rows[j].ID
	})
	return rows, nil
}

func (repo *memorySKURepository) Create(item *productdomain.ProductSKU) error {
	if item.ID == 0 {
		repo.nextID++
		item.ID = repo.nextID
	}
	repo.rows = append(repo.rows, *item)
	return nil
}

func (repo *memorySKURepository) Update(item *productdomain.ProductSKU) error {
	for index := range repo.rows {
		if repo.rows[index].ID == item.ID {
			repo.rows[index] = *item
			return nil
		}
	}
	return nil
}

func (repo *memorySKURepository) Delete(id uint) error {
	for index := range repo.rows {
		if repo.rows[index].ID == id {
			repo.rows = append(repo.rows[:index], repo.rows[index+1:]...)
			break
		}
	}
	return nil
}

func (repo *memorySKURepository) PurgeSoftDeletedByProductAndCode(uint, string) error {
	return nil
}

func newSyncSingleSKURepo(t *testing.T) SKURepository {
	t.Helper()
	return &memorySKURepository{}
}

type formProductRepo struct{ product productdomain.Product }

func (r *formProductRepo) GetByID(string) (*productdomain.Product, error) {
	p := r.product
	return &p, nil
}
func (r *formProductRepo) Create(p *productdomain.Product) error            { r.product = *p; return nil }
func (r *formProductRepo) Update(p *productdomain.Product) error            { r.product = *p; return nil }
func (r *formProductRepo) CountBySlug(string, *string) (int64, error)       { return 0, nil }
func (r *formProductRepo) QuickUpdate(string, map[string]interface{}) error { return nil }

type formUnitOfWork struct{ repos TransactionRepositories }

func (u formUnitOfWork) WithinTransaction(fn func(TransactionRepositories) error) error {
	return fn(u.repos)
}

// 后台编辑对接商品（如仅改价）不得清空上游同步下来的交付表单。
func TestUpdateMappedProductPreservesUpstreamManualForm(t *testing.T) {
	schema := jsonmap.JSON{"fields": []interface{}{map[string]interface{}{
		"key": "x_handle", "type": "text", "required": true,
	}}}
	for _, displayType := range []string{constants.FulfillmentTypeAuto, constants.FulfillmentTypeManual} {
		for _, inputSchema := range []map[string]interface{}{nil, {}, {"fields": []interface{}{}}} {
			repo := &formProductRepo{product: productdomain.Product{
				ID: 101, Slug: "mapped", IsMapped: true,
				FulfillmentType:      constants.FulfillmentTypeUpstream,
				ManualFormSchemaJSON: schema, PriceAmount: money.FromDecimal(decimal.NewFromInt(37)),
			}}
			skus := &memorySKURepository{}
			service := NewWriteService(Options{Products: repo, SKUs: skus, Transactions: formUnitOfWork{
				repos: TransactionRepositories{Products: repo, SKUs: skus},
			}})
			product, err := service.Update("101", CreateProductInput{
				Slug: "mapped", PriceAmount: decimal.NewFromInt(40),
				FulfillmentType: displayType, PurchaseType: constants.ProductPurchaseMember,
				StockDisplayMode: constants.ProductStockDisplayStatus, ManualFormSchemaJSON: inputSchema,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(product.ManualFormSchemaJSON, schema) {
				t.Fatalf("display=%s input=%v: schema erased, got %#v", displayType, inputSchema, product.ManualFormSchemaJSON)
			}
			if product.FulfillmentType != constants.FulfillmentTypeUpstream || !product.PriceAmount.Equal(decimal.NewFromInt(40)) {
				t.Fatalf("unexpected fulfillment type or price: %#v", product)
			}
		}
	}
}

// 多规格带返利比例 → 切单规格：存续行不能残留比例。
// 切回单规格后这行 SKU 在后台编辑框里是隐藏的（只有一行且编码为 DEFAULT），
// 残留比例既看不到也清不掉，却仍会被 ResolveAffiliateRate 优先采用去发佣金。
func TestSyncSingleProductSKUSingleModeClearsSurvivingAffiliateRate(t *testing.T) {
	service := NewWriteService(Options{})
	repo := newSyncSingleSKURepo(t)
	productID := uint(2011)

	rate := money.FromDecimal(decimal.NewFromInt(50))
	withRate := productdomain.ProductSKU{
		ProductID:            productID,
		SKUCode:              "A",
		PriceAmount:          money.FromDecimal(decimal.NewFromInt(20)),
		ManualStockTotal:     2,
		IsActive:             true,
		AffiliateRatePercent: &rate,
	}
	if err := repo.Create(&withRate); err != nil {
		t.Fatalf("create sku with affiliate rate failed: %v", err)
	}

	targetPrice := decimal.NewFromInt(20)
	if err := service.syncSingleProductSKU(repo, nil, productID, "", targetPrice, decimal.Zero, stockPtr(5), false); err != nil {
		t.Fatalf("sync single sku failed: %v", err)
	}

	skus, err := repo.ListByProduct(productID, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	if len(skus) != 1 {
		t.Fatalf("expected exactly one sku after collapsing to single spec, got %d: %+v", len(skus), skus)
	}
	if skus[0].AffiliateRatePercent != nil {
		t.Fatalf("expected surviving sku affiliate rate cleared, got %s", skus[0].AffiliateRatePercent.String())
	}
}

func stockPtr(value int) *int { return &value }

// 后台编辑对接商品时，表单提交的历史成本价不能覆盖上游同步的最新成本价。
func TestUpdateMappedProductPreservesSyncedCostPrice(t *testing.T) {
	repo := &formProductRepo{product: productdomain.Product{
		ID:               101,
		Slug:             "mapped",
		IsMapped:         true,
		FulfillmentType:  constants.FulfillmentTypeUpstream,
		PurchaseType:     constants.ProductPurchaseMember,
		StockDisplayMode: constants.ProductStockDisplayStatus,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(80)),
		CostPriceAmount:  money.FromDecimal(decimal.NewFromInt(50)),
	}}
	skus := &memorySKURepository{}
	existing := productdomain.ProductSKU{
		ProductID:       101,
		SKUCode:         "A",
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(80)),
		CostPriceAmount: money.FromDecimal(decimal.NewFromInt(50)),
		IsActive:        true,
	}
	if err := skus.Create(&existing); err != nil {
		t.Fatalf("create sku failed: %v", err)
	}
	service := NewWriteService(Options{Products: repo, SKUs: skus, Transactions: formUnitOfWork{
		repos: TransactionRepositories{Products: repo, SKUs: skus},
	}})
	active := true
	product, err := service.Update("101", CreateProductInput{
		Slug:             "mapped",
		PriceAmount:      decimal.NewFromInt(80),
		CostPriceAmount:  decimal.NewFromInt(70), // 旧表单里的历史成本价
		PurchaseType:     constants.ProductPurchaseMember,
		FulfillmentType:  constants.FulfillmentTypeUpstream,
		StockDisplayMode: constants.ProductStockDisplayStatus,
		SKUs: []ProductSKUInput{{
			ID:              existing.ID,
			SKUCode:         "A",
			PriceAmount:     decimal.NewFromInt(80),
			CostPriceAmount: decimal.NewFromInt(70),
			IsActive:        &active,
		}},
	})
	if err != nil {
		t.Fatalf("update mapped product failed: %v", err)
	}
	if !product.CostPriceAmount.Equal(decimal.NewFromInt(50)) {
		t.Fatalf("product cost price = %s, want preserved 50", product.CostPriceAmount.String())
	}
	rows, err := skus.ListByProduct(101, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	if len(rows) != 1 || !rows[0].CostPriceAmount.Equal(decimal.NewFromInt(50)) {
		t.Fatalf("sku cost price must stay 50, got %+v", rows)
	}
}

// 按 sku_code（id == 0）匹配已有 SKU 时，商品成本价同样不得被表单的历史成本价覆盖。
func TestUpdateMappedProductPreservesSyncedCostPriceWhenMatchedByCode(t *testing.T) {
	repo := &formProductRepo{product: productdomain.Product{
		ID:               103,
		Slug:             "mapped-code",
		IsMapped:         true,
		FulfillmentType:  constants.FulfillmentTypeUpstream,
		PurchaseType:     constants.ProductPurchaseMember,
		StockDisplayMode: constants.ProductStockDisplayStatus,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(80)),
		CostPriceAmount:  money.FromDecimal(decimal.NewFromInt(50)),
	}}
	skus := &memorySKURepository{}
	existing := productdomain.ProductSKU{
		ProductID:       103,
		SKUCode:         "A",
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(80)),
		CostPriceAmount: money.FromDecimal(decimal.NewFromInt(50)),
		IsActive:        true,
	}
	if err := skus.Create(&existing); err != nil {
		t.Fatalf("create sku failed: %v", err)
	}
	service := NewWriteService(Options{Products: repo, SKUs: skus, Transactions: formUnitOfWork{
		repos: TransactionRepositories{Products: repo, SKUs: skus},
	}})
	active := true
	product, err := service.Update("103", CreateProductInput{
		Slug:             "mapped-code",
		PriceAmount:      decimal.NewFromInt(80),
		CostPriceAmount:  decimal.NewFromInt(70), // 旧表单里的历史成本价
		PurchaseType:     constants.ProductPurchaseMember,
		FulfillmentType:  constants.FulfillmentTypeUpstream,
		StockDisplayMode: constants.ProductStockDisplayStatus,
		SKUs: []ProductSKUInput{{
			ID:              0,
			SKUCode:         "A",
			PriceAmount:     decimal.NewFromInt(80),
			CostPriceAmount: decimal.NewFromInt(70),
			IsActive:        &active,
		}},
	})
	if err != nil {
		t.Fatalf("update mapped product failed: %v", err)
	}
	if !product.CostPriceAmount.Equal(decimal.NewFromInt(50)) {
		t.Fatalf("product cost price = %s, want preserved 50", product.CostPriceAmount.String())
	}
	rows, err := skus.ListByProduct(103, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	if len(rows) != 1 || !rows[0].CostPriceAmount.Equal(decimal.NewFromInt(50)) {
		t.Fatalf("sku cost price must stay 50, got %+v", rows)
	}
}

// 单规格对接商品编辑时不得覆盖 SKU 成本价，且商品成本价以事务内落库后的 SKU 为准。
func TestUpdateMappedProductSingleSpecPreservesSyncedCostPrice(t *testing.T) {
	repo := &formProductRepo{product: productdomain.Product{
		ID:               104,
		Slug:             "mapped-single",
		IsMapped:         true,
		FulfillmentType:  constants.FulfillmentTypeUpstream,
		PurchaseType:     constants.ProductPurchaseMember,
		StockDisplayMode: constants.ProductStockDisplayStatus,
		PriceAmount:      money.FromDecimal(decimal.NewFromInt(80)),
		CostPriceAmount:  money.FromDecimal(decimal.NewFromInt(50)), // 打开表单时的旧商品成本价
	}}
	skus := &memorySKURepository{}
	existing := productdomain.ProductSKU{
		ProductID:       104,
		SKUCode:         productdomain.DefaultSKUCode,
		PriceAmount:     money.FromDecimal(decimal.NewFromInt(80)),
		CostPriceAmount: money.FromDecimal(decimal.NewFromInt(60)), // 同步任务已更新的 SKU 成本价
		IsActive:        true,
	}
	if err := skus.Create(&existing); err != nil {
		t.Fatalf("create sku failed: %v", err)
	}
	service := NewWriteService(Options{Products: repo, SKUs: skus, Transactions: formUnitOfWork{
		repos: TransactionRepositories{Products: repo, SKUs: skus},
	}})
	product, err := service.Update("104", CreateProductInput{
		Slug:             "mapped-single",
		PriceAmount:      decimal.NewFromInt(80),
		CostPriceAmount:  decimal.NewFromInt(70), // 旧表单里的历史成本价
		PurchaseType:     constants.ProductPurchaseMember,
		FulfillmentType:  constants.FulfillmentTypeUpstream,
		StockDisplayMode: constants.ProductStockDisplayStatus,
	})
	if err != nil {
		t.Fatalf("update mapped product failed: %v", err)
	}
	if !product.CostPriceAmount.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("product cost price = %s, want persisted sku cost 60", product.CostPriceAmount.String())
	}
	rows, err := skus.ListByProduct(104, false)
	if err != nil {
		t.Fatalf("list sku failed: %v", err)
	}
	if len(rows) != 1 || !rows[0].CostPriceAmount.Equal(decimal.NewFromInt(60)) {
		t.Fatalf("sku cost price must stay 60, got %+v", rows)
	}
}
