package report

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// JobRepository is the GORM-backed implementation of domain.JobRepository.
type JobRepository struct {
	db *gorm.DB
}

// NewJobRepository constructs the repository.
func NewJobRepository(db *gorm.DB) *JobRepository { return &JobRepository{db: db} }

var _ domain.JobRepository = (*JobRepository)(nil)

// Enqueue inserts a job, or resets a terminal job back to queued. Jobs that are
// already queued/running are returned unchanged so repeated calls are safe.
func (r *JobRepository) Enqueue(ctx context.Context, job *domain.ReportJob) (*domain.ReportJob, error) {
	if job == nil {
		return nil, errors.New("report: nil job")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	if job.OwnerID() != owner {
		return nil, errors.New("report: job owner mismatch")
	}
	now := job.RunAfter()
	if now.IsZero() {
		now = time.Now()
	}

	var out *domain.ReportJob
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row JobRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("report_id = ? AND kind = ?", job.ReportID().String(), job.Kind().String()).
			First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			newRow := jobToRow(job)
			newRow.RunAfter = now
			newRow.CreatedAt = now
			newRow.UpdatedAt = now
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(newRow).Error; err != nil {
				return err
			}
			var saved JobRow
			if err := tx.Where("report_id = ? AND kind = ?", job.ReportID().String(), job.Kind().String()).First(&saved).Error; err != nil {
				return err
			}
			out = jobFromRow(&saved)
			return nil
		}
		if err != nil {
			return err
		}

		if domain.JobStatus(row.Status).IsActive() {
			out = jobFromRow(&row)
			return nil
		}

		if err := tx.Model(&JobRow{}).Where("id = ?", row.ID).Updates(map[string]any{
			"status":       string(domain.JobQueued),
			"attempts":     0,
			"last_error":   "",
			"run_after":    now,
			"locked_at":    nil,
			"started_at":   nil,
			"finished_at":  nil,
			"updated_at":   now,
			"max_attempts": job.MaxAttempts(),
		}).Error; err != nil {
			return err
		}
		row.Status = string(domain.JobQueued)
		row.Attempts = 0
		row.LastError = ""
		row.RunAfter = now
		row.LockedAt = nil
		row.StartedAt = nil
		row.FinishedAt = nil
		row.UpdatedAt = now
		out = jobFromRow(&row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ClaimNext atomically claims the oldest queued job whose run_after has passed.
func (r *JobRepository) ClaimNext(ctx context.Context, now time.Time) (*domain.ReportJob, error) {
	var out *domain.ReportJob
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row JobRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("status = ? AND run_after <= ?", string(domain.JobQueued), now).
			Order("run_after asc, created_at asc, id asc").
			First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrJobNotFound
		}
		if err != nil {
			return err
		}
		if err := tx.Model(&JobRow{}).Where("id = ?", row.ID).Updates(map[string]any{
			"status":     string(domain.JobRunning),
			"attempts":   row.Attempts + 1,
			"locked_at":  now,
			"started_at": now,
			"updated_at": now,
		}).Error; err != nil {
			return err
		}
		row.Status = string(domain.JobRunning)
		row.Attempts++
		row.LockedAt = &now
		row.StartedAt = &now
		row.UpdatedAt = now
		out = jobFromRow(&row)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MarkSucceeded marks a job as successfully completed.
func (r *JobRepository) MarkSucceeded(ctx context.Context, id domain.JobId, now time.Time) error {
	return r.db.WithContext(ctx).Model(&JobRow{}).Where("id = ?", id.String()).Updates(map[string]any{
		"status":      string(domain.JobSucceeded),
		"last_error":  "",
		"finished_at": now,
		"locked_at":   nil,
		"updated_at":  now,
	}).Error
}

// MarkRetry puts a job back in the queue for a later attempt.
func (r *JobRepository) MarkRetry(ctx context.Context, id domain.JobId, reason string, retryAt, now time.Time) error {
	return r.db.WithContext(ctx).Model(&JobRow{}).Where("id = ?", id.String()).Updates(map[string]any{
		"status":     string(domain.JobQueued),
		"last_error": reason,
		"run_after":  retryAt,
		"locked_at":  nil,
		"updated_at": now,
	}).Error
}

// MarkFailed marks a job as terminally failed.
func (r *JobRepository) MarkFailed(ctx context.Context, id domain.JobId, reason string, now time.Time) error {
	return r.db.WithContext(ctx).Model(&JobRow{}).Where("id = ?", id.String()).Updates(map[string]any{
		"status":      string(domain.JobFailed),
		"last_error":  reason,
		"finished_at": now,
		"locked_at":   nil,
		"updated_at":  now,
	}).Error
}

// RequeueExpired recovers jobs whose worker lease expired.
func (r *JobRepository) RequeueExpired(ctx context.Context, before, now time.Time) error {
	return r.db.WithContext(ctx).Model(&JobRow{}).
		Where("status = ? AND locked_at IS NOT NULL AND locked_at < ?", string(domain.JobRunning), before).
		Updates(map[string]any{
			"status":     string(domain.JobQueued),
			"locked_at":  nil,
			"run_after":  now,
			"updated_at": now,
		}).Error
}

// ListByReport returns the processing jobs of a report.
func (r *JobRepository) ListByReport(ctx context.Context, reportID domain.ReportId) ([]*domain.ReportJob, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []JobRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner.String()).
		Order("created_at asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*domain.ReportJob, 0, len(rows))
	for i := range rows {
		out = append(out, jobFromRow(&rows[i]))
	}
	return out, nil
}
