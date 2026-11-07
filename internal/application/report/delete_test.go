package report

import (
	"context"
	"errors"
	"testing"

	reportdomain "github.com/walry/ledger/internal/domain/report"
)

type recordingReportRepo struct {
	fakeReportRepo
	deleted []reportdomain.ReportId
	err     error
}

func (r *recordingReportRepo) Delete(_ context.Context, id reportdomain.ReportId) error {
	if r.err != nil {
		return r.err
	}
	r.deleted = append(r.deleted, id)
	return nil
}

type recordingIndex struct {
	ids    []string
	err    error
	onCall func()
}

func (r *recordingIndex) RemoveReportIndex(_ context.Context, reportID string) error {
	r.ids = append(r.ids, reportID)
	if r.onCall != nil {
		r.onCall()
	}
	return r.err
}

type recordingFileRemover struct{ paths []string }

func (r *recordingFileRemover) Delete(_ context.Context, path string) error {
	r.paths = append(r.paths, path)
	return nil
}

func newDeleteFixture(t *testing.T) (*recordingReportRepo, *recordingIndex, *recordingFileRemover) {
	t.Helper()
	return &recordingReportRepo{fakeReportRepo: fakeReportRepo{r: newParsedReport(t)}},
		&recordingIndex{}, &recordingFileRemover{}
}

// 正常路径：先清索引，再在同一事务里删报告与其全部抽取内容。
func TestDeleteReportPurgesIndexThenReport(t *testing.T) {
	repo, index, files := newDeleteFixture(t)
	var deletedWhenIndexRuns int
	index.onCall = func() { deletedWhenIndexRuns = len(repo.deleted) }

	uc := NewDeleteReportUseCase(repo, index, files, nil)
	if err := uc.Execute(context.Background(), DeleteReportCommand{ReportID: "r1"}); err != nil {
		t.Fatalf("delete report: %v", err)
	}
	if len(index.ids) != 1 || index.ids[0] != "r1" {
		t.Fatalf("expected index removal for r1, got %v", index.ids)
	}
	if deletedWhenIndexRuns != 0 {
		t.Fatal("index must be removed before the report row is deleted")
	}
	if len(repo.deleted) != 1 || repo.deleted[0].String() != "r1" {
		t.Fatalf("expected report row deleted once, got %v", repo.deleted)
	}
	// 测试报告没有存储路径，文件清理按设计跳过（仅记日志）。
	if len(files.paths) != 0 {
		t.Fatalf("unexpected file cleanup without storage path: %v", files.paths)
	}
}

// 索引清理失败时不能再动数据库：报告与三表都要原样保留。
func TestDeleteReportAbortsBeforeDatabaseWhenIndexFails(t *testing.T) {
	repo, index, files := newDeleteFixture(t)
	index.err = errors.New("vector store down")

	uc := NewDeleteReportUseCase(repo, index, files, nil)
	err := uc.Execute(context.Background(), DeleteReportCommand{ReportID: "r1"})
	if err == nil {
		t.Fatal("expected delete to fail when index removal fails")
	}
	if len(repo.deleted) != 0 {
		t.Fatalf("report must not be deleted when index removal fails, got %v", repo.deleted)
	}
	if len(files.paths) != 0 {
		t.Fatalf("file must not be deleted when index removal fails, got %v", files.paths)
	}
}

// 数据库删除失败（事务已回滚）时应返回错误，且不清理原始文件，便于重试。
func TestDeleteReportReportsDatabaseFailure(t *testing.T) {
	repo, index, files := newDeleteFixture(t)
	repo.err = errors.New("transaction rolled back")

	uc := NewDeleteReportUseCase(repo, index, files, nil)
	err := uc.Execute(context.Background(), DeleteReportCommand{ReportID: "r1"})
	if err == nil {
		t.Fatal("expected delete to fail when the database delete fails")
	}
	if len(files.paths) != 0 {
		t.Fatalf("file must not be deleted after a failed database delete, got %v", files.paths)
	}
}

// 报告不存在时直接返回 not found，不做任何清理动作。
func TestDeleteReportNotFound(t *testing.T) {
	repo := &recordingReportRepo{}
	index := &recordingIndex{}
	files := &recordingFileRemover{}

	uc := NewDeleteReportUseCase(repo, index, files, nil)
	err := uc.Execute(context.Background(), DeleteReportCommand{ReportID: "missing"})
	if !errors.Is(err, reportdomain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if len(index.ids) != 0 || len(repo.deleted) != 0 {
		t.Fatalf("nothing should be touched: index=%v deleted=%v", index.ids, repo.deleted)
	}
}
