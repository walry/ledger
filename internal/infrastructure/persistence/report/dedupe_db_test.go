package report

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// 本文件是数据库集成测试，仅在设置 REPORT_TEST_DSN 时运行。它验证的是
// 「同一份文档不能传两次」这条规则真正落脚的地方：(user_id, source_checksum)
// 唯一索引。应用层的查重只是省一次写入，并发下最终裁判在库这边，所以这里要
// 证明索引确实存在、确实带 WHERE 条件、确实只按用户隔离。
//
//	REPORT_TEST_DSN='postgres://ledger:ledger@127.0.0.1:5432/report_verify?sslmode=disable' //	  go test ./internal/infrastructure/persistence/report/ -run TestDedupe -v
const dedupeDBEnv = "REPORT_TEST_DSN"

func openDedupeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv(dedupeDBEnv)
	if dsn == "" {
		t.Skip("set " + dedupeDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&ReportRow{}, &SectionRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

type dedupeReport struct {
	id       string
	owner    string
	checksum string
}

func (d dedupeReport) ctx() context.Context {
	return ddd.WithOwner(context.Background(), ddd.NewOwnerID(d.owner))
}

func (d dedupeReport) save(t *testing.T, repo *Repository) error {
	t.Helper()
	r, err := domain.NewReport(
		domain.NewReportId(d.id), ddd.NewOwnerID(d.owner), "报告 "+d.id,
		domain.Source{Filename: d.id + ".pdf", Checksum: d.checksum},
		domain.CompanyInfo{}, time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("new report: %v", err)
	}
	return repo.Save(d.ctx(), r)
}

func cleanupDedupe(t *testing.T, db *gorm.DB, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if err := db.Where("id = ?", id).Delete(&ReportRow{}).Error; err != nil {
			t.Fatalf("cleanup %s: %v", id, err)
		}
	}
}

// 同一个用户、同样的内容：第二份必须被唯一索引拒绝，而不是悄悄多出一行。
func TestDedupeRejectsSecondUploadOfSameDocument(t *testing.T) {
	db := openDedupeTestDB(t)
	repo := NewRepository(db)
	tag := time.Now().UnixNano()
	first := dedupeReport{id: "rpt-dup-a-" + strconv.FormatInt(tag, 36), owner: "usr-dup-a", checksum: "cs-dup-" + strconv.FormatInt(tag, 36)}
	second := dedupeReport{id: "rpt-dup-b-" + strconv.FormatInt(tag, 36), owner: first.owner, checksum: first.checksum}
	defer cleanupDedupe(t, db, first.id, second.id)

	if err := first.save(t, repo); err != nil {
		t.Fatalf("first save: %v", err)
	}
	err := second.save(t, repo)
	if !errors.Is(err, domain.ErrDuplicateReport) {
		t.Fatalf("second save err = %v, want ErrDuplicateReport", err)
	}

	found, err := repo.FindByChecksum(first.ctx(), first.checksum)
	if err != nil {
		t.Fatalf("find by checksum: %v", err)
	}
	if found.ID().String() != first.id {
		t.Fatalf("found %q, want %q", found.ID().String(), first.id)
	}
	// 被拒绝的那份不能留下任何痕迹（连章节都写不进去，整事务回滚）。
	var count int64
	if err := db.Model(&ReportRow{}).Where("id = ?", second.id).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("rejected upload left %d rows behind", count)
	}
}

// 跨用户同内容是两份互不相干的报告：数据隔离的前提是各人管各人的文件。
func TestDedupeIsPerUser(t *testing.T) {
	db := openDedupeTestDB(t)
	repo := NewRepository(db)
	tag := time.Now().UnixNano()
	mine := dedupeReport{id: "rpt-dup-mine-" + strconv.FormatInt(tag, 36), owner: "usr-dup-mine", checksum: "cs-shared-" + strconv.FormatInt(tag, 36)}
	yours := dedupeReport{id: "rpt-dup-yours-" + strconv.FormatInt(tag, 36), owner: "usr-dup-yours", checksum: mine.checksum}
	defer cleanupDedupe(t, db, mine.id, yours.id)

	if err := mine.save(t, repo); err != nil {
		t.Fatalf("mine save: %v", err)
	}
	if err := yours.save(t, repo); err != nil {
		t.Fatalf("another user's identical file must be accepted: %v", err)
	}
	// 各自的查重只看得到自己的那份。
	if got, err := repo.FindByChecksum(yours.ctx(), yours.checksum); err != nil || got.ID().String() != yours.id {
		t.Fatalf("lookup for second user = %v / %v, want %q", got, err, yours.id)
	}
}

// 旧报告没有指纹（空串）：同一用户可以有任意多份，唯一索引不能把它们算成重复。
func TestDedupeIgnoresReportsWithoutChecksum(t *testing.T) {
	db := openDedupeTestDB(t)
	repo := NewRepository(db)
	tag := time.Now().UnixNano()
	a := dedupeReport{id: "rpt-old-a-" + strconv.FormatInt(tag, 36), owner: "usr-dup-legacy"}
	b := dedupeReport{id: "rpt-old-b-" + strconv.FormatInt(tag, 36), owner: a.owner}
	defer cleanupDedupe(t, db, a.id, b.id)

	if err := a.save(t, repo); err != nil {
		t.Fatalf("legacy a save: %v", err)
	}
	if err := b.save(t, repo); err != nil {
		t.Fatalf("legacy b save: %v", err)
	}
	if _, err := repo.FindByChecksum(a.ctx(), ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty checksum lookup err = %v, want ErrNotFound", err)
	}
}
