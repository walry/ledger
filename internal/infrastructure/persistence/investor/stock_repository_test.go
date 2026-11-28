package investor

import (
	"context"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
)

// 本文件只在设置 INVESTOR_TEST_DSN 时运行。IN ? 展开、NULL 与空串的差别
// 是内存替身测不出来的：写错时行业页会静默少一批成员，而不会报错。

const stockTestOwner = ddd.OwnerID("stock-repo-owner")

func newStockRepository(t *testing.T) *Repository {
	t.Helper()
	dsn := os.Getenv(testDBEnv)
	if dsn == "" {
		t.Skip("set " + testDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&IndustryRow{}, &StockRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cleanup := func() {
		db.Exec("DELETE FROM investor_stocks WHERE user_id = ?", stockTestOwner.String())
		db.Exec("DELETE FROM investor_industries WHERE code LIKE 'T9%'")
	}
	cleanup()
	t.Cleanup(cleanup)
	return NewRepository(db)
}

func seedStock(t *testing.T, repo *Repository, code, industry string) {
	t.Helper()
	at := time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)
	parsed, err := ddd.ParseStockCode(code)
	if err != nil {
		t.Fatalf("ParseStockCode %s: %v", code, err)
	}
	stock := domain.RehydrateStock(
		domain.NewStockId("st-"+code), stockTestOwner, parsed,
		"公司"+code, industry, "CNY", nil, at, at,
	)
	if err := repo.Save(ddd.WithOwner(context.Background(), stockTestOwner), stock); err != nil {
		t.Fatalf("Save %s: %v", code, err)
	}
}

func seededStockRepository(t *testing.T) *Repository {
	t.Helper()
	repo := newStockRepository(t)
	ctx := ddd.WithOwner(context.Background(), stockTestOwner)
	// 外键要求行业先存在；未归类的标的写失败也比写进去一个假行业好。
	for _, code := range []string{"T9PARENT", "T9CHILD", "T9OTHER"} {
		if err := repo.db.WithContext(ctx).Create(&IndustryRow{
			Code: code, Name: "测试行业" + code, Level: 1, Standard: "custom",
		}).Error; err != nil {
			t.Fatalf("seed industry %s: %v", code, err)
		}
	}
	seedStock(t, repo, "600001.SH", "T9PARENT")
	seedStock(t, repo, "600002.SH", "T9PARENT")
	seedStock(t, repo, "600003.SH", "T9CHILD")
	seedStock(t, repo, "600004.SH", "T9OTHER")
	seedStock(t, repo, "600005.SH", "")
	return repo
}

func listCodes(t *testing.T, repo *Repository, q domain.StockQuery) []string {
	t.Helper()
	stocks, total, err := repo.List(ddd.WithOwner(context.Background(), stockTestOwner), q)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if int(total) != len(stocks) {
		t.Fatalf("total = %d, rows = %d", total, len(stocks))
	}
	out := make([]string, 0, len(stocks))
	for _, stock := range stocks {
		out = append(out, stock.Code().String())
	}
	return out
}

// IndustryCodes 把「父行业 + 子行业」一次查出来：这是行业横截面的成员来源，
// 少一个就是成员数不对，多一个就是把别人家的公司算进分布。
func TestStockRepositoryListByIndustryCodes(t *testing.T) {
	repo := seededStockRepository(t)

	got := listCodes(t, repo, domain.StockQuery{IndustryCodes: []string{"T9PARENT", "T9CHILD"}})
	want := []string{"600001.SH", "600002.SH", "600003.SH"}
	if len(got) != len(want) {
		t.Fatalf("codes = %v, want %v", got, want)
	}
	seen := map[string]bool{}
	for _, code := range got {
		seen[code] = true
	}
	for _, code := range want {
		if !seen[code] {
			t.Fatalf("codes = %v, 缺少 %s", got, code)
		}
	}
}

// IndustryCodes 非空时优先于 IndustryCode：行业页传的是展开后的集合。
func TestStockRepositoryIndustryCodesOverrideSingleCode(t *testing.T) {
	repo := seededStockRepository(t)

	got := listCodes(t, repo, domain.StockQuery{
		IndustryCode:  "T9OTHER",
		IndustryCodes: []string{"T9CHILD"},
	})
	if len(got) != 1 || got[0] != "600003.SH" {
		t.Fatalf("codes = %v, want [600003.SH]", got)
	}
}

// 未归类是 NULL，不是空串：按空串筛应该什么都查不到。
func TestStockRepositoryUnclassifiedIsNull(t *testing.T) {
	repo := seededStockRepository(t)

	if got := listCodes(t, repo, domain.StockQuery{IndustryCode: ""}); len(got) != 5 {
		t.Fatalf("无筛选应返回全部 5 只，got %v", got)
	}
}
