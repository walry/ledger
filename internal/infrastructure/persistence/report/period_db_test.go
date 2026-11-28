package report

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	domain "github.com/walry/ledger/internal/domain/report"
)

// 本文件是 dim_period 的数据库集成测试，仅在设置 REPORT_TEST_DSN 时运行。
// 它验证 Ensure 的幂等性：同一段日历期间被并发解析到时只落一行。
//
//	REPORT_TEST_DSN='postgres://ledger:ledger@127.0.0.1:5432/report_verify?sslmode=disable' \
//	  go test ./internal/infrastructure/persistence/report/ -run TestEnsurePeriod -v
const periodDBEnv = "REPORT_TEST_DSN"

func openPeriodTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv(periodDBEnv)
	if dsn == "" {
		t.Skip("set " + periodDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&PeriodRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func testPeriod(t *testing.T, year, quarter int, start, end time.Time, d domain.Duration) domain.Period {
	t.Helper()
	p, err := domain.NewPeriod(year, quarter, start, end, d)
	if err != nil {
		t.Fatalf("build period: %v", err)
	}
	return p
}

func day(year int, month time.Month, d int) time.Time {
	return time.Date(year, month, d, 0, 0, 0, 0, time.UTC)
}

// countPeriodRows 统计唯一键对应的行数，用来证明没有重复落库。
func countPeriodRows(t *testing.T, db *gorm.DB, p domain.Period) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&PeriodRow{}).
		Where("period_start = ? AND period_end = ? AND duration = ?", p.Start(), p.End(), p.Duration().String()).
		Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// TestEnsurePeriodIdempotent 证明同一期间重复 Ensure 只产生一行，且回读的主键一致。
func TestEnsurePeriodIdempotent(t *testing.T) {
	db := openPeriodTestDB(t)
	repo := NewPeriodRepository(db)
	ctx := context.Background()
	fy := testPeriod(t, 2024, 0, day(2024, 1, 1), day(2024, 12, 31), domain.DurationFiscalYear)

	first, err := repo.Ensure(ctx, fy)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if first.ID() == 0 {
		t.Fatal("expected persisted period to carry an id")
	}
	second, err := repo.Ensure(ctx, fy)
	if err != nil {
		t.Fatalf("ensure again: %v", err)
	}
	if second.ID() != first.ID() {
		t.Fatalf("expected same id, got %d and %d", first.ID(), second.ID())
	}
	if second.Label() != "FY2024" {
		t.Fatalf("expected rehydrated label FY2024, got %q", second.Label())
	}
	if n := countPeriodRows(t, db, fy); n != 1 {
		t.Fatalf("expected exactly 1 row, got %d", n)
	}
	// 见文件末尾关于期间行归属的说明：不删除共享维度行。
}

// TestEnsurePeriodConcurrent 证明并发解析同一期间时只落一行、主键一致。
func TestEnsurePeriodConcurrent(t *testing.T) {
	db := openPeriodTestDB(t)
	repo := NewPeriodRepository(db)
	ctx := context.Background()
	q3 := testPeriod(t, 2024, 3, day(2024, 7, 1), day(2024, 9, 30), domain.DurationQuarter)

	const workers = 8
	type outcome struct {
		id  int64
		err error
	}
	results := make([]outcome, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			p, err := repo.Ensure(ctx, q3)
			results[i] = outcome{id: p.ID(), err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	var want int64
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("worker %d: %v", i, res.err)
		}
		if res.id == 0 {
			t.Fatalf("worker %d: expected an id", i)
		}
		if want == 0 {
			want = res.id
			continue
		}
		if res.id != want {
			t.Fatalf("worker %d: expected id %d, got %d", i, want, res.id)
		}
	}
	if n := countPeriodRows(t, db, q3); n != 1 {
		t.Fatalf("expected exactly 1 row after concurrent ensures, got %d", n)
	}
}

// TestEnsurePeriodDistinguishesDuration 证明同一段日历的不同长度类型是不同期间行。
//
// 2024 全年既是财年也是 1-12 月的累计值，但两者的分析口径不同，不能合并。
func TestEnsurePeriodDistinguishesDuration(t *testing.T) {
	db := openPeriodTestDB(t)
	repo := NewPeriodRepository(db)
	ctx := context.Background()

	fy := testPeriod(t, 2024, 0, day(2024, 1, 1), day(2024, 12, 31), domain.DurationFiscalYear)
	instant := testPeriod(t, 2024, 0, day(2024, 12, 31), day(2024, 12, 31), domain.DurationInstant)

	fyRow, err := repo.Ensure(ctx, fy)
	if err != nil {
		t.Fatalf("ensure fy: %v", err)
	}
	instantRow, err := repo.Ensure(ctx, instant)
	if err != nil {
		t.Fatalf("ensure instant: %v", err)
	}
	if fyRow.ID() == instantRow.ID() {
		t.Fatalf("fiscal year and year-end instant must not share a row (id %d)", fyRow.ID())
	}
	if !instantRow.IsPoint() {
		t.Fatal("expected instant period to be a point in time")
	}
	if fyRow.IsPoint() {
		t.Fatal("expected fiscal year period to be a span, not a point")
	}
}

// 这里不删期间行。dim_period 是共享维度：同一期间可能已被别的用例建好，
// 而 go test 会并行跑不同包——删掉自己「看起来拥有」的那一行，
// 另一个包的 run 就会指向不存在的期间（period N ... is missing）。
