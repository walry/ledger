package report

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
)

// dedupeReportRepo 只服务上传路径：按指纹查重 + 保存。
//
// race 用来模拟两次上传同时进到「查重」之后：第一次查空，等 Save 被唯一索引
// 拒绝时再查才看得到那份刚被别人写进去的报告。
type dedupeReportRepo struct {
	byChecksum map[string]*reportdomain.Report
	race       *reportdomain.Report
	lookups    int
	saved      []*reportdomain.Report
	saveErr    error
}

func (f *dedupeReportRepo) Save(_ context.Context, r *reportdomain.Report) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, r)
	if f.byChecksum == nil {
		f.byChecksum = map[string]*reportdomain.Report{}
	}
	if cs := r.Source().Checksum; cs != "" {
		f.byChecksum[cs] = r
	}
	return nil
}

func (f *dedupeReportRepo) FindByID(context.Context, reportdomain.ReportId) (*reportdomain.Report, error) {
	return nil, reportdomain.ErrNotFound
}

func (f *dedupeReportRepo) FindByChecksum(_ context.Context, checksum string) (*reportdomain.Report, error) {
	f.lookups++
	if f.race != nil && f.lookups > 1 {
		return f.race, nil
	}
	if r, ok := f.byChecksum[checksum]; ok {
		return r, nil
	}
	return nil, reportdomain.ErrNotFound
}

func (f *dedupeReportRepo) List(context.Context, reportdomain.ListQuery) ([]*reportdomain.Report, int64, error) {
	return nil, 0, nil
}

func (f *dedupeReportRepo) Delete(context.Context, reportdomain.ReportId) error { return nil }

func newUploadUseCase(repo reportdomain.Repository) *UploadReportUseCase {
	return NewUploadReportUseCase(
		repo,
		reportdomain.NewFactory(&seqIDs{}, clock.Fixed(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))),
		nil,
		nil, // 不测任务入队：去重发生时根本不该走到那一步
	)
}

func uploadContext() context.Context {
	return ddd.WithOwner(context.Background(), ddd.NewOwnerID("u1"))
}

// 同一份内容第二次上传：不新建报告，把已有的那份交回去。
func TestUploadReturnsExistingReportForSameDocument(t *testing.T) {
	existing := newParsedReport(t)
	data := []byte("%PDF-1.7 同一份年报")
	repo := &dedupeReportRepo{byChecksum: map[string]*reportdomain.Report{
		reportdomain.Checksum(data): existing,
	}}

	res, err := newUploadUseCase(repo).Execute(uploadContext(), UploadReportCommand{
		Name:     "2024年报",
		Filename: "年报 副本.pdf", // 文件名不同也要认出来是同一份
		Data:     data,
	})
	if !errors.Is(err, reportdomain.ErrDuplicateReport) {
		t.Fatalf("err = %v, want ErrDuplicateReport", err)
	}
	if res.ReportID != existing.ID().String() {
		t.Fatalf("report id = %q, want existing %q", res.ReportID, existing.ID().String())
	}
	if len(repo.saved) != 0 {
		t.Fatalf("duplicate upload must not create a report, saved %d", len(repo.saved))
	}
}

// 首次上传：把指纹写进来源信息，下次才能认得出来。
func TestUploadRecordsDocumentChecksum(t *testing.T) {
	data := []byte("%PDF-1.7 新的年报")
	repo := &dedupeReportRepo{}

	res, err := newUploadUseCase(repo).Execute(uploadContext(), UploadReportCommand{
		Name:     "2024年报",
		Filename: "年报.pdf",
		Data:     data,
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if res.ReportID == "" {
		t.Fatal("expected a new report id")
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d reports, want 1", len(repo.saved))
	}
	if got, want := repo.saved[0].Source().Checksum, reportdomain.Checksum(data); got != want {
		t.Fatalf("checksum = %q, want %q", got, want)
	}
}

// 并发上传同一份文件：查重时都扑空，唯一索引拦下后仍要给出已有报告，而不是数据库错误。
func TestUploadResolvesRaceThroughUniqueIndex(t *testing.T) {
	data := []byte("%PDF-1.7 同时被传两次")
	winner := newParsedReport(t)
	repo := &dedupeReportRepo{race: winner, saveErr: reportdomain.ErrDuplicateReport}

	res, err := newUploadUseCase(repo).Execute(uploadContext(), UploadReportCommand{
		Name:     "2024年报",
		Filename: "年报.pdf",
		Data:     data,
	})
	if !errors.Is(err, reportdomain.ErrDuplicateReport) {
		t.Fatalf("err = %v, want ErrDuplicateReport", err)
	}
	if res.ReportID != winner.ID().String() {
		t.Fatalf("report id = %q, want %q", res.ReportID, winner.ID().String())
	}
}

// 空内容没有指纹可算，也就无从查重：照常建报告，只是以后认不出它是同一份。
func TestUploadWithoutContentSkipsChecksumLookup(t *testing.T) {
	repo := &dedupeReportRepo{}
	if _, err := newUploadUseCase(repo).Execute(uploadContext(), UploadReportCommand{
		Name:     "空文件",
		Filename: "empty.pdf",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if repo.lookups != 0 {
		t.Fatalf("expected no checksum lookup, got %d", repo.lookups)
	}
	if len(repo.saved) != 1 || repo.saved[0].Source().Checksum != "" {
		t.Fatalf("unexpected saved report: %+v", repo.saved)
	}
}
