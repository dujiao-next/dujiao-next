package gormstore

import (
	"slices"
	"testing"
	"time"

	ordercontract "github.com/dujiao-next/internal/modules/order/contract"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"

	usercontract "github.com/dujiao-next/internal/modules/identity/user/contract"
	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"

	externalidentitydomain "github.com/dujiao-next/internal/modules/identity/externalidentity/domain"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupAdminSearchRepositoryTest(t *testing.T) (*userstore.Store, *Store, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite failed: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&userdomain.User{}, &externalidentitydomain.Identity{}, &orderdomain.Order{}, &orderdomain.OrderItem{}, &fulfillmentdomain.Fulfillment{}); err != nil {
		t.Fatalf("auto migrate failed: %v", err)
	}
	return userstore.New(db), New(db, "test-guest-credential-secret-with-32-bytes"), db
}

func TestUserRepositoryListSupportsOAuthKeyword(t *testing.T) {
	userRepo, _, db := setupAdminSearchRepositoryTest(t)

	user1 := userdomain.User{Email: "telegram_6059928735@login.local", PasswordHash: "hash", DisplayName: "TG Buyer", Status: "active"}
	user2 := userdomain.User{Email: "normal@example.com", PasswordHash: "hash", DisplayName: "Normal User", Status: "active"}
	if err := db.Create(&user1).Error; err != nil {
		t.Fatalf("create user1 failed: %v", err)
	}
	if err := db.Create(&user2).Error; err != nil {
		t.Fatalf("create user2 failed: %v", err)
	}
	if err := db.Create(&externalidentitydomain.Identity{
		UserID:         user1.ID,
		Provider:       "telegram",
		ProviderUserID: "6059928735",
		Username:       "tg_demo_user",
	}).Error; err != nil {
		t.Fatalf("create oauth identity failed: %v", err)
	}

	users, total, err := userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, Keyword: "tg_demo_user"})
	if err != nil {
		t.Fatalf("list by username failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user1.ID {
		t.Fatalf("unexpected result by username: total=%d users=%+v", total, users)
	}

	users, total, err = userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, Keyword: "6059928735"})
	if err != nil {
		t.Fatalf("list by provider user id failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user1.ID {
		t.Fatalf("unexpected result by provider user id: total=%d users=%+v", total, users)
	}

	users, total, err = userRepo.List(usercontract.ListFilter{Page: 1, PageSize: 20, UserID: user2.ID})
	if err != nil {
		t.Fatalf("list by user id failed: %v", err)
	}
	if total != 1 || len(users) != 1 || users[0].ID != user2.ID {
		t.Fatalf("unexpected result by user id: total=%d users=%+v", total, users)
	}
}

func TestOrderRepositoryListAdminSupportsUserKeyword(t *testing.T) {
	_, orderRepo, db := setupAdminSearchRepositoryTest(t)

	user := userdomain.User{Email: "telegram_6059928735@login.local", PasswordHash: "hash", DisplayName: "TG Buyer", Status: "active"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user failed: %v", err)
	}
	if err := db.Create(&externalidentitydomain.Identity{
		UserID:         user.ID,
		Provider:       "telegram",
		ProviderUserID: "6059928735",
		Username:       "tg_demo_user",
	}).Error; err != nil {
		t.Fatalf("create oauth identity failed: %v", err)
	}

	order := orderdomain.Order{
		OrderNo:   "DJ-ORDER-TG-001",
		UserID:    user.ID,
		Status:    "paid",
		Currency:  "USD",
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order failed: %v", err)
	}

	rows, total, err := orderRepo.ListAdmin(ordercontract.ListFilter{Page: 1, PageSize: 20, UserKeyword: "tg_demo_user"})
	if err != nil {
		t.Fatalf("list orders by oauth username failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != order.ID {
		t.Fatalf("unexpected result by oauth username: total=%d rows=%+v", total, rows)
	}

	rows, total, err = orderRepo.ListAdmin(ordercontract.ListFilter{Page: 1, PageSize: 20, UserKeyword: "6059928735"})
	if err != nil {
		t.Fatalf("list orders by provider user id failed: %v", err)
	}
	if total != 1 || len(rows) != 1 || rows[0].ID != order.ID {
		t.Fatalf("unexpected result by provider user id: total=%d rows=%+v", total, rows)
	}
}

func TestOrderRepositoryListAdminPartialFilters(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		_, repo, db := setupAdminSearchRepositoryTest(t)
		checkAdminOrderPartialFilters(t, repo, db)
	})
	t.Run("postgres", func(t *testing.T) {
		db := openGuestCredentialPostgresDB(t)
		checkAdminOrderPartialFilters(t, New(db, "test-guest-credential-secret-with-32-bytes"), db)
	})
}

func checkAdminOrderPartialFilters(t *testing.T, repo *Store, db *gorm.DB) {
	t.Helper()
	first := seedScopedOrder(t, db, "DJ2026122300125678", 0, "buyer_01@example.com", "", "paid", nil, nil)
	second := seedScopedOrder(t, db, "DJ2026122300129876", 0, "buyerA01@example.com", "", "canceled", nil, nil)
	special := seedScopedOrder(t, db, "DJ2026111100001111", 0, "sale!50%@shop.test", "", "paid", nil, nil)
	seedScopedOrder(t, db, first.OrderNo+"-01", 0, first.GuestEmail, "", "paid", nil, &first.ID)

	for _, tc := range []struct {
		name      string
		filter    ordercontract.ListFilter
		wantTotal int64
		wantIDs   []uint
	}{
		{"full order number", ordercontract.ListFilter{OrderNo: first.OrderNo}, 1, []uint{first.ID}},
		{"order suffix", ordercontract.ListFilter{OrderNo: "5678"}, 1, []uint{first.ID}},
		{"middle of order number", ordercontract.ListFilter{OrderNo: " 1298 "}, 1, []uint{second.ID}},
		{"full guest email", ordercontract.ListFilter{GuestEmail: first.GuestEmail}, 1, []uint{first.ID}},
		{"email domain and pagination", ordercontract.ListFilter{GuestEmail: "EXAMPLE.COM", Page: 2, PageSize: 1}, 2, []uint{first.ID}},
		{"literal underscore", ordercontract.ListFilter{GuestEmail: " buyer_0 "}, 1, []uint{first.ID}},
		{"literal percent", ordercontract.ListFilter{GuestEmail: "%"}, 1, []uint{special.ID}},
		{"literal escape character", ordercontract.ListFilter{GuestEmail: "!"}, 1, []uint{special.ID}},
		{"literal wildcard in order number", ordercontract.ListFilter{OrderNo: "_"}, 0, nil},
		{"combined filters", ordercontract.ListFilter{OrderNo: "dj202612", GuestEmail: "buyer", Status: "paid"}, 1, []uint{first.ID}},
		{"conflicting filters", ordercontract.ListFilter{OrderNo: "5678", GuestEmail: "buyerA"}, 0, nil},
		{"blank filters", ordercontract.ListFilter{OrderNo: "  ", GuestEmail: " "}, 3, []uint{special.ID, second.ID, first.ID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, err := repo.ListAdmin(tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]uint, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
			}
			if total != tc.wantTotal || !slices.Equal(ids, tc.wantIDs) {
				t.Fatalf("got total=%d ids=%v, want total=%d ids=%v", total, ids, tc.wantTotal, tc.wantIDs)
			}
		})
	}
}
