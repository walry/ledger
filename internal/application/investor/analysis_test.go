package investor

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	domain "github.com/walry/ledger/internal/domain/investor"
	investorsvc "github.com/walry/ledger/internal/domain/investor/service"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
)

// ---- 测试替身 ----

// fakeRuns 是内存版产物仓储。owner 作用域与版本唯一约束都按真实仓储的语义实现，
// 否则「跨用户不可见」「同版本号不可重复」这两条就只能靠集成测试兜底。
type fakeRuns struct {
	rows []*domain.AnalysisRun
	// createErrs 按调用顺序消费，用来模拟并发提交时的版本号撞车。
	createErrs []error
}

func (f *fakeRuns) Create(ctx context.Context, run *domain.AnalysisRun) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if run.OwnerID() != owner {
		return errors.New("owner mismatch")
	}
	if len(f.createErrs) > 0 {
		err := f.createErrs[0]
		f.createErrs = f.createErrs[1:]
		if err != nil {
			return err
		}
	}
	for _, row := range f.rows {
		if row.OwnerID() == run.OwnerID() && row.Kind() == run.Kind() &&
			row.Subject() == run.Subject() && row.Revision() == run.Revision() {
			return domain.ErrRevisionConflict
		}
	}
	f.rows = append(f.rows, run)
	return nil
}

func (f *fakeRuns) Update(ctx context.Context, run *domain.AnalysisRun) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	for i, row := range f.rows {
		if row.ID() == run.ID() && row.OwnerID() == owner {
			f.rows[i] = run
			return nil
		}
	}
	return domain.ErrAnalysisNotFound
}

func (f *fakeRuns) FindByID(ctx context.Context, id domain.AnalysisRunId) (*domain.AnalysisRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range f.rows {
		if row.ID() == id && row.OwnerID() == owner {
			return row, nil
		}
	}
	return nil, domain.ErrAnalysisNotFound
}

func (f *fakeRuns) FindSucceededByFingerprint(
	ctx context.Context, kind domain.Kind, subject, fingerprint string,
) (*domain.AnalysisRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var hit *domain.AnalysisRun
	for _, row := range f.rows {
		if row.OwnerID() != owner || row.Kind() != kind || row.Subject() != subject {
			continue
		}
		if row.Status() != domain.RunSucceeded || row.Fingerprint() != fingerprint {
			continue
		}
		if hit == nil || row.Revision() > hit.Revision() {
			hit = row
		}
	}
	if hit == nil {
		return nil, domain.ErrAnalysisNotFound
	}
	return hit, nil
}

func (f *fakeRuns) NextRevision(ctx context.Context, kind domain.Kind, subject string) (int, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return 0, err
	}
	max := 0
	for _, row := range f.rows {
		if row.OwnerID() == owner && row.Kind() == kind && row.Subject() == subject && row.Revision() > max {
			max = row.Revision()
		}
	}
	return max + 1, nil
}

func (f *fakeRuns) List(ctx context.Context, q domain.AnalysisQuery) ([]*domain.AnalysisRun, int64, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, 0, err
	}
	var matched []*domain.AnalysisRun
	for _, row := range f.rows {
		if row.OwnerID() != owner {
			continue
		}
		if q.Kind != "" && row.Kind() != q.Kind {
			continue
		}
		if q.Subject != "" && row.Subject() != q.Subject {
			continue
		}
		matched = append(matched, row)
	}
	if !q.AllRevisions {
		latest := map[string]*domain.AnalysisRun{}
		for _, row := range matched {
			key := string(row.Kind()) + "/" + row.Subject()
			if cur, ok := latest[key]; !ok || row.Revision() > cur.Revision() {
				latest[key] = row
			}
		}
		matched = matched[:0]
		for _, row := range latest {
			matched = append(matched, row)
		}
	}
	total := int64(len(matched))
	limit := q.Limit
	if limit <= 0 {
		limit = len(matched)
	}
	if q.Offset >= len(matched) {
		return nil, total, nil
	}
	end := q.Offset + limit
	if end > len(matched) {
		end = len(matched)
	}
	return matched[q.Offset:end], total, nil
}

func (f *fakeRuns) ClaimNextQueued(ctx context.Context) (*domain.AnalysisRun, error) {
	for _, row := range f.rows {
		if row.Status() == domain.RunQueued {
			row.MarkRunning(time.Now())
			return row, nil
		}
	}
	return nil, domain.ErrAnalysisNotFound
}

// fakeNarrative 按设置返回文本或错误；calls 用于确认「不需要解读时不调模型」。
type fakeNarrative struct {
	text  string
	err   error
	calls int
}

func (f *fakeNarrative) Generate(
	context.Context, investorsvc.NarrativeInput,
) (investorsvc.Narrative, error) {
	f.calls++
	if f.err != nil {
		return investorsvc.Narrative{}, f.err
	}
	return investorsvc.Narrative{Text: f.text, ModelConfigID: "mc-1", PromptVersion: "narrative-v1"}, nil
}

type seqIDs struct{ n int }

func (s *seqIDs) New() string {
	s.n++
	return fmt.Sprintf("ar-%d", s.n)
}

// ---- 夹具 ----

var analysisNow = time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)

func analysisContext() context.Context {
	return ddd.WithOwner(context.Background(), ddd.OwnerID("owner-1"))
}

// newSubmitter 造一个能产出两个期间点的提交用例（2023 对比列 + 2024 本期列）。
func newSubmitter(t *testing.T, runs domain.AnalysisRepository, revenue float64) *SubmitAnalysisUseCase {
	t.Helper()
	registry, err := indicatordomain.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}
	report := parsedReport(t, "rp-24", "2024.pdf", analysisNow)
	snap := incomeSnapshot(t, revenue, revenue*0.7, fyPeriod(t, 2024, 24), fyPeriod(t, 2023, 23))
	collector := NewSeriesCollector(
		fakeStockReports{reports: []*reportdomain.Report{report}},
		fakeSnapshots{byID: map[reportdomain.ReportId]*reportdomain.ReportSnapshot{"rp-24": snap}},
		emptyCatalog{},
		registry,
	)
	stocks := fakeStocks{stock: newStock(t, "600519.SH", "SW.801120")}
	industries := fakeIndustries{byCode: map[string]domain.Industry{"SW.801120": {Code: "SW.801120", Name: "食品饮料"}}}
	return NewSubmitAnalysisUseCase(
		stocks,
		industries,
		collector,
		NewIndustryCollector(stocks, industries, collector),
		runs,
		&seqIDs{},
		clock.Fixed(analysisNow),
	)
}

func markSucceeded(t *testing.T, runs *fakeRuns, id string) *domain.AnalysisRun {
	t.Helper()
	run, err := runs.FindByID(analysisContext(), domain.NewAnalysisRunId(id))
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	run.MarkRunning(analysisNow)
	run.MarkSucceeded("## 经营质量 营收稳定。", "", "mc-1", "narrative-v1", analysisNow)
	return run
}

// ---- 提交 ----

// 相同指纹重复提交返回已有 succeeded 产物，不新建 revision、不消耗版本号。
func TestSubmitAnalysisReusesSucceededArtifact(t *testing.T) {
	runs := &fakeRuns{}
	uc := newSubmitter(t, runs, 2000)

	first, err := uc.Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	if first.Reused || first.Revision != 1 || first.Status != string(domain.RunQueued) {
		t.Fatalf("first = %+v", first)
	}
	markSucceeded(t, runs, first.AnalysisID)

	second, err := uc.Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if !second.Reused {
		t.Fatalf("second.Reused = false, want true")
	}
	if second.AnalysisID != first.AnalysisID || second.Revision != 1 {
		t.Fatalf("second = %+v, want same id/revision as %+v", second, first)
	}
	if len(runs.rows) != 1 {
		t.Fatalf("rows = %d, want 1（复用不得新建版本）", len(runs.rows))
	}
}

// 数字变了指纹就变 → 新建 revision，旧产物照样能按 id 读回来。
func TestSubmitAnalysisNewRevisionWhenNumbersChange(t *testing.T) {
	runs := &fakeRuns{}
	first, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	markSucceeded(t, runs, first.AnalysisID)

	second, err := newSubmitter(t, runs, 2100).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("second submit: %v", err)
	}
	if second.Reused {
		t.Fatalf("second.Reused = true, want false")
	}
	if second.Revision != 2 {
		t.Fatalf("revision = %d, want 2", second.Revision)
	}
	if second.Fingerprint == first.Fingerprint {
		t.Fatalf("数字变了但指纹没变")
	}
	if len(runs.rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(runs.rows))
	}
	// 旧版本仍然可查：这是「产物永久保留」的直接含义。
	if _, err := runs.FindByID(analysisContext(), domain.NewAnalysisRunId(first.AnalysisID)); err != nil {
		t.Fatalf("旧版本读不回来: %v", err)
	}
}

// 版本号撞车时重算一次即可，用户看不到 ErrRevisionConflict。
func TestSubmitAnalysisRetriesRevisionConflict(t *testing.T) {
	runs := &fakeRuns{createErrs: []error{domain.ErrRevisionConflict}}
	result, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Revision != 1 || len(runs.rows) != 1 {
		t.Fatalf("result = %+v, rows = %d", result, len(runs.rows))
	}
}

// 没有任何期间点的标的不能生成产物：空产物会被读成「这家公司没有风险」。
func TestSubmitAnalysisRejectsEmptySeries(t *testing.T) {
	runs := &fakeRuns{}
	uc := newSubmitter(t, runs, 2000)
	// 换一只没有报告的标的。
	uc.collector = NewSeriesCollector(fakeStockReports{}, fakeSnapshots{}, emptyCatalog{}, uc.collector.registry)
	_, err := uc.Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if !errors.Is(err, ErrAnalysisNoData) {
		t.Fatalf("err = %v, want ErrAnalysisNoData", err)
	}
}

// 行业代码必须走行业分支，不能被当成股票代码：ParseStockCode 会拒绝 801120，
// 而真正的判定是行业字典里有没有这个代码。
func TestSubmitAnalysisRoutesIndustryKind(t *testing.T) {
	_, err := newSubmitter(t, &fakeRuns{}, 2000).
		Execute(analysisContext(), SubmitAnalysisCommand{Kind: "industry", Subject: "SW.999999"})
	if !errors.Is(err, domain.ErrIndustryNotFound) {
		t.Fatalf("err = %v, want ErrIndustryNotFound", err)
	}
}

// ---- 执行 ----

// 未配置模型：产物仍然 succeeded，narrativeErr 记录原因，payload 完整。
func TestRunAnalysisNarrativeFailureStillSucceeded(t *testing.T) {
	runs := &fakeRuns{}
	submitted, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{
		Subject: "600519.SH", IncludeNarrative: true,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	narrative := &fakeNarrative{err: errors.New("narrative: no active chat model configured")}
	uc := NewRunAnalysisUseCase(runs, narrative, clock.Fixed(analysisNow))

	if _, err := runs.ClaimNextQueued(analysisContext()); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := uc.Execute(analysisContext(), RunAnalysisCommand{AnalysisID: submitted.AnalysisID}); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	run, err := runs.FindByID(analysisContext(), domain.NewAnalysisRunId(submitted.AnalysisID))
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if run.Status() != domain.RunSucceeded {
		t.Fatalf("status = %s, want succeeded", run.Status())
	}
	if run.NarrativeErr() == "" {
		t.Fatalf("narrativeErr 应当记录模型失败")
	}
	if run.Narrative() != "" {
		t.Fatalf("narrative = %q, want empty", run.Narrative())
	}
	if len(run.Payload().Points) == 0 {
		t.Fatalf("payload 丢了：解读失败不该影响数字")
	}
}

// 提交时不要解读 → worker 不调模型，直接成功。
func TestRunAnalysisSkipsNarrativeWhenNotRequested(t *testing.T) {
	runs := &fakeRuns{}
	submitted, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{
		Subject: "600519.SH", IncludeNarrative: false,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	narrative := &fakeNarrative{text: "不该出现"}
	uc := NewRunAnalysisUseCase(runs, narrative, clock.Fixed(analysisNow))
	if _, err := runs.ClaimNextQueued(analysisContext()); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := uc.Execute(analysisContext(), RunAnalysisCommand{AnalysisID: submitted.AnalysisID}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if narrative.calls != 0 {
		t.Fatalf("calls = %d, want 0", narrative.calls)
	}
	run, _ := runs.FindByID(analysisContext(), domain.NewAnalysisRunId(submitted.AnalysisID))
	if run.Status() != domain.RunSucceeded || run.Narrative() != "" {
		t.Fatalf("status/narrative = %s/%q", run.Status(), run.Narrative())
	}
}

// 解读成功时模型配置与提示词版本必须落库，否则几个月后翻出产物不知道是谁写的。
func TestRunAnalysisRecordsModelProvenance(t *testing.T) {
	runs := &fakeRuns{}
	submitted, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{
		Subject: "600519.SH", IncludeNarrative: true,
	})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	uc := NewRunAnalysisUseCase(runs, &fakeNarrative{text: "## 经营质量 稳定。"}, clock.Fixed(analysisNow))
	if _, err := runs.ClaimNextQueued(analysisContext()); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if err := uc.Execute(analysisContext(), RunAnalysisCommand{AnalysisID: submitted.AnalysisID}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	run, _ := runs.FindByID(analysisContext(), domain.NewAnalysisRunId(submitted.AnalysisID))
	if run.ModelConfigID() != "mc-1" || run.PromptVersion() != "narrative-v1" {
		t.Fatalf("modelConfigID/promptVersion = %s/%s", run.ModelConfigID(), run.PromptVersion())
	}
}

// 没被 claim 的产物不能直接执行：重跑可能覆盖一份已经成功的结果。
func TestRunAnalysisRequiresRunningStatus(t *testing.T) {
	runs := &fakeRuns{}
	submitted, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	uc := NewRunAnalysisUseCase(runs, &fakeNarrative{}, clock.Fixed(analysisNow))
	if err := uc.Execute(analysisContext(), RunAnalysisCommand{AnalysisID: submitted.AnalysisID}); err == nil {
		t.Fatalf("queued 状态的产物不应被执行")
	}
}

// ---- 查询 ----

// 产物查询返回完整 payload，且跨用户不可见（404）。
func TestGetAnalysisCrossUserIsolation(t *testing.T) {
	runs := &fakeRuns{}
	submitted, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	uc := NewGetAnalysisUseCase(runs)

	got, err := uc.Execute(analysisContext(), GetAnalysisCommand{AnalysisID: submitted.AnalysisID})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got.Payload.Subject != "600519.SH" || len(got.Payload.Points) != 2 {
		t.Fatalf("payload = %+v", got.Payload)
	}
	if got.Payload.SubjectName != "贵州茅台" || got.Payload.IndustryName != "食品饮料" {
		t.Fatalf("subject/industry = %s/%s", got.Payload.SubjectName, got.Payload.IndustryName)
	}
	if len(got.Payload.Conclusions) == 0 {
		t.Fatalf("产物必须带结论")
	}

	other := ddd.WithOwner(context.Background(), ddd.OwnerID("owner-2"))
	if _, err := uc.Execute(other, GetAnalysisCommand{AnalysisID: submitted.AnalysisID}); !errors.Is(err, domain.ErrAnalysisNotFound) {
		t.Fatalf("err = %v, want ErrAnalysisNotFound", err)
	}
}

// 列表默认每个标的只回最新一版；all 才能看到历史。
func TestListAnalysesLatestRevisionOnly(t *testing.T) {
	runs := &fakeRuns{}
	first, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("first submit: %v", err)
	}
	markSucceeded(t, runs, first.AnalysisID)
	if _, err := newSubmitter(t, runs, 2100).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"}); err != nil {
		t.Fatalf("second submit: %v", err)
	}

	uc := NewListAnalysesUseCase(runs)
	latest, err := uc.Execute(analysisContext(), ListAnalysesCommand{})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if latest.Total != 1 || len(latest.Analyses) != 1 {
		t.Fatalf("total/len = %d/%d, want 1/1", latest.Total, len(latest.Analyses))
	}
	if latest.Analyses[0].Revision != 2 {
		t.Fatalf("revision = %d, want 2", latest.Analyses[0].Revision)
	}
	// 列表项不带 payload：这里用字段集合本身说明，年份区间足够展示。
	if latest.Analyses[0].FromYear != 2023 || latest.Analyses[0].ToYear != 2024 {
		t.Fatalf("years = %d-%d", latest.Analyses[0].FromYear, latest.Analyses[0].ToYear)
	}

	all, err := uc.Execute(analysisContext(), ListAnalysesCommand{AllRevisions: true})
	if err != nil {
		t.Fatalf("Execute all: %v", err)
	}
	if all.Total != 2 || len(all.Analyses) != 2 {
		t.Fatalf("all total/len = %d/%d, want 2/2", all.Total, len(all.Analyses))
	}
}

// 列表的 subject 入参按股票代码归一化，用户输 600519 也能命中。
func TestListAnalysesNormalizesSubject(t *testing.T) {
	runs := &fakeRuns{}
	if _, err := newSubmitter(t, runs, 2000).Execute(analysisContext(), SubmitAnalysisCommand{Subject: "600519.SH"}); err != nil {
		t.Fatalf("submit: %v", err)
	}
	result, err := NewListAnalysesUseCase(runs).Execute(analysisContext(), ListAnalysesCommand{Subject: "600519"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if result.Total != 1 {
		t.Fatalf("total = %d, want 1", result.Total)
	}
}
