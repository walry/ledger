package investor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
)

// AnalysisRepository is the GORM-backed implementation of
// investor.AnalysisRepository.
type AnalysisRepository struct {
	db *gorm.DB
}

// NewAnalysisRepository constructs the repository.
func NewAnalysisRepository(db *gorm.DB) *AnalysisRepository {
	return &AnalysisRepository{db: db}
}

var _ domain.AnalysisRepository = (*AnalysisRepository)(nil)

// Create appends one analysis artifact.
//
// 用普通 Create 而不是 upsert：产物一旦落库，payload / fingerprint / revision
// 就不可变。upsert 会把「版本号撞车」变成一次静默覆盖，那正是版本化要防的事。
// 冲突以 ErrRevisionConflict 返回，调用方重算版本号即可。
func (r *AnalysisRepository) Create(ctx context.Context, run *domain.AnalysisRun) error {
	if run == nil {
		return errors.New("investor: nil aggregate")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if run.OwnerID() != owner {
		return errors.New("investor: owner mismatch")
	}
	row, err := analysisRunToRow(run)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Create(row).Error; err != nil {
		if isUniqueViolation(err) {
			return domain.ErrRevisionConflict
		}
		return err
	}
	return nil
}

// Update rewrites the mutable columns of an existing artifact.
//
// 只更新状态与解读相关列。payload / fingerprint / revision 不在列表里——
// 即使聚合对象被谁改过，也到不了这两列。
func (r *AnalysisRepository) Update(ctx context.Context, run *domain.AnalysisRun) error {
	if run == nil {
		return errors.New("investor: nil aggregate")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if run.OwnerID() != owner {
		return errors.New("investor: owner mismatch")
	}
	res := r.db.WithContext(ctx).Model(&AnalysisRunRow{}).
		Where("id = ? AND user_id = ?", run.ID().String(), owner.String()).
		Updates(map[string]any{
			"status":          string(run.Status()),
			"narrative":       run.Narrative(),
			"narrative_err":   run.NarrativeErr(),
			"model_config_id": run.ModelConfigID(),
			"prompt_version":  run.PromptVersion(),
			"started_at":      run.StartedAt(),
			"finished_at":     run.FinishedAt(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrAnalysisNotFound
	}
	return nil
}

// FindByID loads one artifact of the current user.
func (r *AnalysisRepository) FindByID(ctx context.Context, id domain.AnalysisRunId) (*domain.AnalysisRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var row AnalysisRunRow
	err = r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id.String(), owner.String()).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrAnalysisNotFound
	}
	if err != nil {
		return nil, err
	}
	return analysisRunFromRow(&row)
}

// FindSucceededByFingerprint returns an already finished artifact with the same
// numeric content, which is what makes resubmission idempotent.
//
// 只认 succeeded：queued/running 的同指纹产物还在算，复用它等于返回一份空结果；
// failed 的产物没有可信 payload，重试就该真重算。
func (r *AnalysisRepository) FindSucceededByFingerprint(
	ctx context.Context, kind domain.Kind, subject, fingerprint string,
) (*domain.AnalysisRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var row AnalysisRunRow
	err = r.db.WithContext(ctx).
		Where("user_id = ? AND kind = ? AND subject_key = ? AND fingerprint = ? AND status = ?",
			owner.String(), string(kind), subject, fingerprint, string(domain.RunSucceeded)).
		Order("revision desc").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrAnalysisNotFound
	}
	if err != nil {
		return nil, err
	}
	return analysisRunFromRow(&row)
}

// NextRevision returns max(revision)+1 for one subject, or 1 when there is no
// history.
func (r *AnalysisRepository) NextRevision(ctx context.Context, kind domain.Kind, subject string) (int, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return 0, err
	}
	var maxRevision int
	if err := r.db.WithContext(ctx).Model(&AnalysisRunRow{}).
		Where("user_id = ? AND kind = ? AND subject_key = ?", owner.String(), string(kind), subject).
		Select("COALESCE(MAX(revision), 0)").
		Scan(&maxRevision).Error; err != nil {
		return 0, err
	}
	return maxRevision + 1, nil
}

// List returns artifacts plus the total count.
//
// AllRevisions=false 时每个标的只留最新一版：列表页的默认认知是「这只股票
// 分析到第几版了」，把 20 条历史混排会让用户找不到最新那份。要看历史显式传参。
func (r *AnalysisRepository) List(ctx context.Context, q domain.AnalysisQuery) ([]*domain.AnalysisRun, int64, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, 0, err
	}
	scope := r.db.WithContext(ctx).Model(&AnalysisRunRow{}).Where("user_id = ?", owner.String())
	if q.Kind != "" {
		scope = scope.Where("kind = ?", string(q.Kind))
	}
	if q.Subject != "" {
		scope = scope.Where("subject_key = ?", q.Subject)
	}
	if !q.AllRevisions {
		scope = scope.Where(
			"revision = (SELECT MAX(r2.revision) FROM investor_analysis_runs r2" +
				" WHERE r2.user_id = investor_analysis_runs.user_id" +
				" AND r2.kind = investor_analysis_runs.kind" +
				" AND r2.subject_key = investor_analysis_runs.subject_key)",
		)
	}

	var total int64
	if err := scope.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	tx := scope.Order("created_at desc, id asc")
	if q.Offset > 0 {
		tx = tx.Offset(q.Offset)
	}
	if q.Limit > 0 {
		tx = tx.Limit(q.Limit)
	}

	var rows []AnalysisRunRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]*domain.AnalysisRun, 0, len(rows))
	for i := range rows {
		run, err := analysisRunFromRow(&rows[i])
		if err != nil {
			return nil, 0, err
		}
		items = append(items, run)
	}
	return items, total, nil
}

// ClaimNextQueued atomically claims the oldest queued artifact and marks it
// running.
//
// 与 analysis 的 claim 同一套语义：SELECT ... FOR UPDATE SKIP LOCKED +
// status='queued' 才可认领。user_id <> ” 排除系统行（本表没有系统产物，
// 但这个条件与 analysis 保持一致，防止将来写入的空 owner 被 worker 捞走）。
func (r *AnalysisRepository) ClaimNextQueued(ctx context.Context) (*domain.AnalysisRun, error) {
	var claimed *domain.AnalysisRun
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row AnalysisRunRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? AND user_id <> ''", string(domain.RunQueued)).
			Order("created_at asc, id asc").
			First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrAnalysisNotFound
		}
		if err != nil {
			return err
		}

		now := time.Now()
		if err := tx.Model(&AnalysisRunRow{}).
			Where("id = ?", row.ID).
			Updates(map[string]any{
				"status":     string(domain.RunRunning),
				"started_at": now,
			}).Error; err != nil {
			return err
		}

		run, err := analysisRunFromRow(&row)
		if err != nil {
			return err
		}
		run.MarkRunning(now)
		claimed = run
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func analysisRunToRow(run *domain.AnalysisRun) (*AnalysisRunRow, error) {
	payload, err := json.Marshal(run.Payload())
	if err != nil {
		return nil, fmt.Errorf("investor: encode payload: %w", err)
	}
	return &AnalysisRunRow{
		ID:               run.ID().String(),
		UserID:           run.OwnerID().String(),
		Kind:             string(run.Kind()),
		SubjectKey:       run.Subject(),
		Revision:         run.Revision(),
		Status:           string(run.Status()),
		Fingerprint:      run.Fingerprint(),
		Payload:          payload,
		Narrative:        run.Narrative(),
		NarrativeErr:     run.NarrativeErr(),
		ModelConfigID:    run.ModelConfigID(),
		PromptVersion:    run.PromptVersion(),
		IncludeNarrative: run.IncludeNarrative(),
		CreatedAt:        run.CreatedAt(),
		StartedAt:        run.StartedAt(),
		FinishedAt:       run.FinishedAt(),
	}, nil
}

func analysisRunFromRow(row *AnalysisRunRow) (*domain.AnalysisRun, error) {
	var payload domain.Payload
	if len(row.Payload) > 0 {
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			// 解不开的 payload 不能当成空产物返回：那会让「这条分析没有数据」
			// 看起来像一份正常的结论。宁可报错。
			return nil, fmt.Errorf("investor: decode payload of run %s: %w", row.ID, err)
		}
	}
	return domain.RehydrateAnalysisRun(
		domain.NewAnalysisRunId(row.ID),
		ddd.NewOwnerID(row.UserID),
		domain.Kind(row.Kind),
		row.SubjectKey,
		row.Revision,
		row.Fingerprint,
		domain.RunStatus(row.Status),
		payload,
		row.Narrative,
		row.NarrativeErr,
		row.ModelConfigID,
		row.PromptVersion,
		row.IncludeNarrative,
		row.CreatedAt,
		row.StartedAt,
		row.FinishedAt,
	), nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
