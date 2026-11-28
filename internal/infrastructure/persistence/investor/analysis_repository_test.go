package investor

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
)

// 本文件只在设置 INVESTOR_TEST_DSN 时运行。它验证的是 SQL 语义，
// 内存替身替代不了的部分：唯一索引、SKIP LOCKED、Update 的列白名单。
const testDBEnv = "INVESTOR_TEST_DSN"

const repoTestOwner = ddd.OwnerID("run-repo-owner")

func newTestRepository(t *testing.T) *AnalysisRepository {
	t.Helper()
	dsn := os.Getenv(testDBEnv)
	if dsn == "" {
		t.Skip("set " + testDBEnv + " to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&AnalysisRunRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cleanup := func() {
		db.Exec("DELETE FROM investor_analysis_runs WHERE user_id = ?", repoTestOwner.String())
	}
	cleanup()
	t.Cleanup(cleanup)
	return NewAnalysisRepository(db)
}

func repoCtx() context.Context {
	return ddd.WithOwner(context.Background(), repoTestOwner)
}

func repoRun(t *testing.T, id string, revision int, fingerprint string) *domain.AnalysisRun {
	t.Helper()
	payload := domain.Payload{
		Kind:     domain.KindStock,
		Subject:  "600519.SH",
		FromYear: 2023,
		ToYear:   2024,
		Points:   []domain.Point{{Label: "2023-12-31", Year: 2023}, {Label: "2024-12-31", Year: 2024}},
		Warnings: []domain.Warning{{Code: domain.WarningRestated, Message: "重述"}},
		Excluded: []domain.ExcludedReport{{ReportID: "rp-x", Reason: domain.ExcludeUnhealthy}},
		Conclusions: []domain.Conclusion{{
			Code: "GM_CHANGE", Level: domain.LevelWarn, Message: "毛利率下降",
			Evidence: []domain.Evidence{{Source: domain.EvidenceIndicator, Code: "GM", Period: "2024-12-31"}},
		}},
	}
	run, err := domain.NewAnalysisRun(
		domain.NewAnalysisRunId(id), repoTestOwner, domain.KindStock, "600519.SH",
		revision, fingerprint, payload, true, time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("NewAnalysisRun: %v", err)
	}
	return run
}

// 同一 (owner, kind, subject, revision) 只能有一行：这是版本化不可覆盖的硬约束。
func TestAnalysisRepositoryRejectsDuplicateRevision(t *testing.T) {
	repo := newTestRepository(t)
	if err := repo.Create(repoCtx(), repoRun(t, "run-1", 1, "fp-1")); err != nil {
		t.Fatalf("first create: %v", err)
	}
	err := repo.Create(repoCtx(), repoRun(t, "run-2", 1, "fp-2"))
	if !errors.Is(err, domain.ErrRevisionConflict) {
		t.Fatalf("err = %v, want ErrRevisionConflict", err)
	}
}

// 读回来必须与原样一致：payload 里每个切片都要能重建，否则「旧产物可查」是空话。
func TestAnalysisRepositoryRoundTrip(t *testing.T) {
	repo := newTestRepository(t)
	original := repoRun(t, "run-rt", 2, "fp-rt")
	if err := repo.Create(repoCtx(), original); err != nil {
		t.Fatalf("Create: %v", err)
	}
	loaded, err := repo.FindByID(repoCtx(), domain.NewAnalysisRunId("run-rt"))
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	payload := loaded.Payload()
	if loaded.Revision() != 2 || loaded.Fingerprint() != "fp-rt" || loaded.Status() != domain.RunQueued {
		t.Fatalf("loaded = %d/%s/%s", loaded.Revision(), loaded.Fingerprint(), loaded.Status())
	}
	if len(payload.Points) != 2 || payload.Points[1].Year != 2024 {
		t.Fatalf("points = %+v", payload.Points)
	}
	if len(payload.Conclusions) != 1 || payload.Conclusions[0].Code != "GM_CHANGE" {
		t.Fatalf("conclusions = %+v", payload.Conclusions)
	}
	if len(payload.Warnings) != 1 || len(payload.Excluded) != 1 {
		t.Fatalf("warnings/excluded = %d/%d", len(payload.Warnings), len(payload.Excluded))
	}
	if !loaded.IncludeNarrative() {
		t.Fatalf("includeNarrative 丢了")
	}
}

// Update 只写状态相关列：Go 侧改了 payload 也不会落到库里。
func TestAnalysisRepositoryUpdateDoesNotRewritePayload(t *testing.T) {
	repo := newTestRepository(t)
	run := repoRun(t, "run-upd", 1, "fp-upd")
	if err := repo.Create(repoCtx(), run); err != nil {
		t.Fatalf("Create: %v", err)
	}
	now := time.Now().UTC()
	run.MarkRunning(now)
	run.MarkSucceeded("解读", "", "mc-1", "narrative-v1", now)
	if err := repo.Update(repoCtx(), run); err != nil {
		t.Fatalf("Update: %v", err)
	}
	loaded, err := repo.FindByID(repoCtx(), domain.NewAnalysisRunId("run-upd"))
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if loaded.Status() != domain.RunSucceeded || loaded.Narrative() != "解读" {
		t.Fatalf("status/narrative = %s/%q", loaded.Status(), loaded.Narrative())
	}
	if loaded.StartedAt() == nil || loaded.FinishedAt() == nil {
		t.Fatalf("startedAt/finishedAt 未落库")
	}
	if len(loaded.Payload().Points) != 2 {
		t.Fatalf("payload 被 Update 改动了")
	}
}

// 只有 succeeded 才算可复用：queued / running / failed 都还在变化中。
func TestAnalysisRepositoryFingerprintOnlyMatchesSucceeded(t *testing.T) {
	repo := newTestRepository(t)
	if err := repo.Create(repoCtx(), repoRun(t, "run-q", 1, "fp-shared")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	_, err := repo.FindSucceededByFingerprint(repoCtx(), domain.KindStock, "600519.SH", "fp-shared")
	if !errors.Is(err, domain.ErrAnalysisNotFound) {
		t.Fatalf("queued 不该被复用, err = %v", err)
	}

	run, _ := repo.FindByID(repoCtx(), domain.NewAnalysisRunId("run-q"))
	now := time.Now().UTC()
	run.MarkRunning(now)
	run.MarkSucceeded("", "", "", "", now)
	if err := repo.Update(repoCtx(), run); err != nil {
		t.Fatalf("Update: %v", err)
	}
	hit, err := repo.FindSucceededByFingerprint(repoCtx(), domain.KindStock, "600519.SH", "fp-shared")
	if err != nil {
		t.Fatalf("succeeded 应该命中: %v", err)
	}
	if hit.ID().String() != "run-q" {
		t.Fatalf("hit = %s", hit.ID())
	}
}

// claim 是原子的：同一行只会被一个 worker 拿到。
func TestAnalysisRepositoryClaimNextQueued(t *testing.T) {
	repo := newTestRepository(t)
	if err := repo.Create(repoCtx(), repoRun(t, "run-claim", 1, "fp-claim")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	claimed, err := repo.ClaimNextQueued(repoCtx())
	if err != nil {
		t.Fatalf("ClaimNextQueued: %v", err)
	}
	if claimed.ID().String() != "run-claim" || claimed.Status() != domain.RunRunning {
		t.Fatalf("claimed = %s/%s", claimed.ID(), claimed.Status())
	}
	if _, err := repo.ClaimNextQueued(repoCtx()); !errors.Is(err, domain.ErrAnalysisNotFound) {
		t.Fatalf("第二次 claim 应当空, err = %v", err)
	}
}

// 列表默认每个标的只回最新一版；NextRevision 用 max+1。
func TestAnalysisRepositoryListAndNextRevision(t *testing.T) {
	repo := newTestRepository(t)
	for i, id := range []string{"run-r1", "run-r2", "run-r3"} {
		if err := repo.Create(repoCtx(), repoRun(t, id, i+1, "fp-"+id)); err != nil {
			t.Fatalf("Create %s: %v", id, err)
		}
	}
	next, err := repo.NextRevision(repoCtx(), domain.KindStock, "600519.SH")
	if err != nil {
		t.Fatalf("NextRevision: %v", err)
	}
	if next != 4 {
		t.Fatalf("next = %d, want 4", next)
	}

	latest, total, err := repo.List(repoCtx(), domain.AnalysisQuery{Kind: domain.KindStock, Subject: "600519.SH"})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if total != 1 || len(latest) != 1 || latest[0].Revision() != 3 {
		t.Fatalf("latest total/len/revision = %d/%d/%d", total, len(latest), latest[0].Revision())
	}

	all, total, err := repo.List(repoCtx(), domain.AnalysisQuery{AllRevisions: true, Limit: 10})
	if err != nil {
		t.Fatalf("List all: %v", err)
	}
	if total != 3 || len(all) != 3 {
		t.Fatalf("all total/len = %d/%d, want 3/3", total, len(all))
	}
}
