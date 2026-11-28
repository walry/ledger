package investor_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	investorapp "github.com/walry/ledger/internal/application/investor"
	"github.com/walry/ledger/internal/domain/ddd"
	investordomain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	infraidgen "github.com/walry/ledger/internal/infrastructure/idgen"
	persistenceinvestor "github.com/walry/ledger/internal/infrastructure/persistence/investor"
	persistencereport "github.com/walry/ledger/internal/infrastructure/persistence/report"
	"github.com/walry/ledger/pkg/clock"
)

// 本文件是 M1 的验收测试，仅在设置 INVESTOR_TEST_DSN 时运行。它把
// docs/plan-投资者分析模块.md §10 的四条验收标准写成可重复执行的检查：
//
//  1. 同一用户上传 2023/2024 两份同代码报告 → 标的列表 2 份报告，行业筛选命中；
//
//  2. 另一用户看不到该标的与报告；
//
//  3. 600519 / 600519.SH / sh600519 归一化为同一代码，重复登记不新建；
//
//  4. 无报告公司也能登记，删除登记后报告仍在。
//
//     INVESTOR_TEST_DSN='postgres://ledger:change-me@127.0.0.1:5432/report_verify?sslmode=disable' \
//     go test ./internal/application/investor/ -run TestM1Acceptance -v
const investorDBEnv = "INVESTOR_TEST_DSN"

// 固定的所有者与报告 ID，便于重复运行；每次开跑前先清掉上一次的数据。
const (
	ownerA = ddd.OwnerID("m1-owner-a")
	ownerB = ddd.OwnerID("m1-owner-b")
)

var m1Owners = []string{ownerA.String(), ownerB.String()}

type m1Harness struct {
	db          *gorm.DB
	reports     *persistencereport.Repository
	stocks      investordomain.StockRepository
	industries  investordomain.IndustryRepository
	register    *investorapp.RegisterStockUseCase
	update      *investorapp.UpdateStockUseCase
	del         *investorapp.DeleteStockUseCase
	list        *investorapp.ListStocksUseCase
	unassigned  *investorapp.ListUnassignedUseCase
	industryUse *investorapp.ListIndustriesUseCase
}

func newM1Harness(t *testing.T) *m1Harness {
	t.Helper()
	dsn := os.Getenv(investorDBEnv)
	if dsn == "" {
		t.Skip("set " + investorDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(
		&persistencereport.PeriodRow{}, &persistencereport.ReportRow{}, &persistencereport.SectionRow{},
		&persistenceinvestor.IndustryRow{}, &persistenceinvestor.StockRow{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := persistenceinvestor.SeedIndustries(db); err != nil {
		t.Fatalf("seed industries: %v", err)
	}

	cleanup := func() {
		// 报告先删：标的登记与报告库之间没有任何外键，顺序只是为了不留下孤儿数据。
		db.Exec("DELETE FROM report_sections WHERE report_id IN (SELECT id FROM report_reports WHERE user_id IN ?)", m1Owners)
		db.Exec("DELETE FROM report_reports WHERE user_id IN ?", m1Owners)
		db.Exec("DELETE FROM investor_stocks WHERE user_id IN ?", m1Owners)
	}
	cleanup()
	t.Cleanup(cleanup)

	reports := persistencereport.NewRepository(db)
	stocks := persistenceinvestor.NewRepository(db)
	industries := persistenceinvestor.NewIndustryRepository(db)
	reportsPort := reports
	clk := clock.System()

	return &m1Harness{
		db:          db,
		reports:     reports,
		stocks:      stocks,
		industries:  industries,
		register:    investorapp.NewRegisterStockUseCase(stocks, industries, infraidgen.NewUUIDGenerator(), clk),
		update:      investorapp.NewUpdateStockUseCase(stocks, industries, clk),
		del:         investorapp.NewDeleteStockUseCase(stocks),
		list:        investorapp.NewListStocksUseCase(stocks, industries, reportsPort),
		unassigned:  investorapp.NewListUnassignedUseCase(reportsPort, stocks),
		industryUse: investorapp.NewListIndustriesUseCase(industries, stocks),
	}
}

// seedReport 在报告库里写一份报告。代码写法刻意保持原始形态，
// 归一化由仓储负责——这正是验收第 3 条要证明的路径。
func (h *m1Harness) seedReport(t *testing.T, owner ddd.OwnerID, id, name, code, period string) {
	t.Helper()
	now := time.Now().UTC()
	agg, err := reportdomain.NewReport(
		reportdomain.NewReportId(id), owner, name,
		reportdomain.Source{Filename: id + ".pdf", ContentType: "application/pdf"},
		reportdomain.CompanyInfo{StockCode: code, CompanyName: "贵州茅台", Period: period},
		now,
	)
	if err != nil {
		t.Fatalf("new report %s: %v", id, err)
	}
	if err := h.reports.Save(h.ctx(owner), agg); err != nil {
		t.Fatalf("save report %s: %v", id, err)
	}
}

func (h *m1Harness) ctx(owner ddd.OwnerID) context.Context {
	return ddd.WithOwner(context.Background(), owner)
}

func TestM1Acceptance(t *testing.T) {
	h := newM1Harness(t)

	// 同一家公司的两份年报，代码一次写成 600519、一次写成 sh600519。
	h.seedReport(t, ownerA, "rpt-m1-2023", "贵州茅台 2023 年年度报告", "600519", "2023-12-31")
	h.seedReport(t, ownerA, "rpt-m1-2024", "贵州茅台 2024 年年度报告", "sh600519", "2024-12-31")

	maotai, err := ddd.ParseStockCode("600519")
	if err != nil {
		t.Fatalf("parse stock code: %v", err)
	}

	t.Run("验收4a：有报告未登记的公司出现在归类引导里", func(t *testing.T) {
		got, err := h.unassigned.Execute(h.ctx(ownerA))
		if err != nil {
			t.Fatalf("list unassigned: %v", err)
		}
		if got.Total != 1 || len(got.Items) != 1 {
			t.Fatalf("unassigned total = %d, items = %+v", got.Total, got.Items)
		}
		item := got.Items[0]
		if item.StockCode != "600519.SH" {
			t.Errorf("stock code = %q, want 600519.SH (归一化)", item.StockCode)
		}
		if item.ReportCount != 2 {
			t.Errorf("report count = %d, want 2", item.ReportCount)
		}
		if item.LatestPeriod != "2024-12-31" {
			t.Errorf("latest period = %q, want 2024-12-31", item.LatestPeriod)
		}
	})

	t.Run("验收1：标的列表带报告数与最近报告期", func(t *testing.T) {
		res, err := h.register.Execute(h.ctx(ownerA), investorapp.RegisterStockCommand{
			StockCode: "600519", CompanyName: "贵州茅台", IndustryCode: "SW.801120",
		})
		if err != nil {
			t.Fatalf("register: %v", err)
		}
		if !res.Created {
			t.Errorf("created = false, want true for first registration")
		}

		list, err := h.list.Execute(h.ctx(ownerA), investorapp.ListStocksCommand{})
		if err != nil {
			t.Fatalf("list stocks: %v", err)
		}
		if list.Total != 1 || len(list.Stocks) != 1 {
			t.Fatalf("total = %d, stocks = %+v", list.Total, list.Stocks)
		}
		s := list.Stocks[0]
		if s.StockCode != "600519.SH" {
			t.Errorf("stock code = %q, want 600519.SH", s.StockCode)
		}
		if s.ReportCount != 2 {
			t.Errorf("report count = %d, want 2", s.ReportCount)
		}
		if s.LatestPeriod != "2024-12-31" {
			t.Errorf("latest period = %q, want 2024-12-31", s.LatestPeriod)
		}
		if s.IndustryName != "食品饮料" {
			t.Errorf("industry name = %q, want 食品饮料", s.IndustryName)
		}
	})

	t.Run("验收1：行业筛选命中与不命中", func(t *testing.T) {
		hit, err := h.list.Execute(h.ctx(ownerA), investorapp.ListStocksCommand{IndustryCode: "SW.801120"})
		if err != nil {
			t.Fatalf("filter by industry: %v", err)
		}
		if hit.Total != 1 {
			t.Errorf("hit total = %d, want 1", hit.Total)
		}
		miss, err := h.list.Execute(h.ctx(ownerA), investorapp.ListStocksCommand{IndustryCode: "SW.801080"})
		if err != nil {
			t.Fatalf("filter by other industry: %v", err)
		}
		if miss.Total != 0 {
			t.Errorf("miss total = %d, want 0", miss.Total)
		}

		dict, err := h.industryUse.Execute(h.ctx(ownerA))
		if err != nil {
			t.Fatalf("list industries: %v", err)
		}
		var food *investorapp.IndustryDTO
		for i := range dict.Industries {
			if dict.Industries[i].Code == "SW.801120" {
				food = &dict.Industries[i]
			}
		}
		if food == nil {
			t.Fatalf("industry SW.801120 missing from dictionary (%d entries)", len(dict.Industries))
		}
		if food.StockCount != 1 {
			t.Errorf("SW.801120 stock count = %d, want 1", food.StockCount)
		}
	})

	t.Run("验收3：重复登记是更新而不是新建", func(t *testing.T) {
		for _, raw := range []string{"600519.SH", "600519.XSHG", " 600519.sh "} {
			res, err := h.register.Execute(h.ctx(ownerA), investorapp.RegisterStockCommand{StockCode: raw})
			if err != nil {
				t.Fatalf("register %q: %v", raw, err)
			}
			if res.Created {
				t.Errorf("register %q: created = true, want false", raw)
			}
			if res.StockCode != "600519.SH" {
				t.Errorf("register %q: code = %q, want 600519.SH", raw, res.StockCode)
			}
		}
		var rows int64
		if err := h.db.Model(&persistenceinvestor.StockRow{}).
			Where("user_id = ?", ownerA.String()).Count(&rows).Error; err != nil {
			t.Fatalf("count stock rows: %v", err)
		}
		if rows != 1 {
			t.Errorf("stock rows = %d, want 1 (重复登记不应该插入新行)", rows)
		}
		// 登记时没传公司名与行业，这两项必须保持原值而不是被清空。
		stock, err := h.stocks.FindByCode(h.ctx(ownerA), maotai)
		if err != nil {
			t.Fatalf("find stock: %v", err)
		}
		if stock.Name() != "贵州茅台" || stock.IndustryCode() != "SW.801120" {
			t.Errorf("after re-register: name = %q, industry = %q", stock.Name(), stock.IndustryCode())
		}
	})

	t.Run("验收2：另一用户看不到该标的与报告", func(t *testing.T) {
		list, err := h.list.Execute(h.ctx(ownerB), investorapp.ListStocksCommand{})
		if err != nil {
			t.Fatalf("list stocks for owner B: %v", err)
		}
		if list.Total != 0 {
			t.Errorf("owner B total = %d, want 0", list.Total)
		}
		reps, err := h.reports.ListByStock(h.ctx(ownerB), maotai)
		if err != nil {
			t.Fatalf("list reports for owner B: %v", err)
		}
		if len(reps) != 0 {
			t.Errorf("owner B reports = %d, want 0", len(reps))
		}
		unassigned, err := h.unassigned.Execute(h.ctx(ownerB))
		if err != nil {
			t.Fatalf("unassigned for owner B: %v", err)
		}
		if unassigned.Total != 0 {
			t.Errorf("owner B unassigned total = %d, want 0", unassigned.Total)
		}

		// 同一只股票在两个用户名下是两条互不相干的登记。
		res, err := h.register.Execute(h.ctx(ownerB), investorapp.RegisterStockCommand{StockCode: "600519"})
		if err != nil {
			t.Fatalf("register for owner B: %v", err)
		}
		if !res.Created {
			t.Errorf("owner B created = false, want true")
		}
		aList, err := h.list.Execute(h.ctx(ownerA), investorapp.ListStocksCommand{})
		if err != nil {
			t.Fatalf("list stocks for owner A: %v", err)
		}
		if aList.Total != 1 || aList.Stocks[0].CompanyName != "贵州茅台" {
			t.Errorf("owner A list changed by owner B: %+v", aList.Stocks)
		}
	})

	t.Run("验收4：无报告的公司也能登记", func(t *testing.T) {
		res, err := h.register.Execute(h.ctx(ownerA), investorapp.RegisterStockCommand{
			StockCode: "000001", CompanyName: "平安银行", IndustryCode: "SW.801780",
		})
		if err != nil {
			t.Fatalf("register company without reports: %v", err)
		}
		if !res.Created {
			t.Errorf("created = false, want true")
		}
		list, err := h.list.Execute(h.ctx(ownerA), investorapp.ListStocksCommand{Keyword: "平安"})
		if err != nil {
			t.Fatalf("list by keyword: %v", err)
		}
		if list.Total != 1 || list.Stocks[0].ReportCount != 0 {
			t.Errorf("keyword hit = %+v, want one stock with 0 reports", list.Stocks)
		}
	})

	t.Run("验收4：删除登记不删报告", func(t *testing.T) {
		if err := h.del.Execute(h.ctx(ownerA), investorapp.DeleteStockCommand{StockCode: "600519"}); err != nil {
			t.Fatalf("delete stock: %v", err)
		}
		if _, err := h.stocks.FindByCode(h.ctx(ownerA), maotai); !errors.Is(err, investordomain.ErrNotFound) {
			t.Errorf("find after delete: err = %v, want ErrNotFound", err)
		}
		reps, err := h.reports.ListByStock(h.ctx(ownerA), maotai)
		if err != nil {
			t.Fatalf("list reports after delete: %v", err)
		}
		if len(reps) != 2 {
			t.Errorf("reports after delete = %d, want 2 (删除登记不动报告)", len(reps))
		}
		// 只删登记，不删行业等其他标的。
		list, err := h.list.Execute(h.ctx(ownerA), investorapp.ListStocksCommand{})
		if err != nil {
			t.Fatalf("list after delete: %v", err)
		}
		if list.Total != 1 || list.Stocks[0].StockCode != "000001.SZ" {
			t.Errorf("remaining stocks = %+v, want only 000001.SZ", list.Stocks)
		}
		if err := h.del.Execute(h.ctx(ownerA), investorapp.DeleteStockCommand{StockCode: "600519"}); !errors.Is(err, investordomain.ErrNotFound) {
			t.Errorf("second delete: err = %v, want ErrNotFound", err)
		}
	})
}
