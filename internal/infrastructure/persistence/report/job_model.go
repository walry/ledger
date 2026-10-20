package report

import (
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// JobRow 是 report_jobs 的持久化模型。
type JobRow struct {
	ID          string     `gorm:"column:id;primaryKey;type:text"`
	ReportID    string     `gorm:"column:report_id;type:text;not null;uniqueIndex:ux_report_jobs_report_kind,priority:1;index:idx_report_jobs_report"`
	UserID      string     `gorm:"column:user_id;type:text;not null;index:idx_report_jobs_user"`
	Kind        string     `gorm:"column:kind;type:text;not null;uniqueIndex:ux_report_jobs_report_kind,priority:2"`
	Status      string     `gorm:"column:status;type:text;not null;index:idx_report_jobs_claim,priority:1"`
	Attempts    int        `gorm:"column:attempts;not null;default:0"`
	MaxAttempts int        `gorm:"column:max_attempts;not null;default:3"`
	LastError   string     `gorm:"column:last_error;type:text"`
	RunAfter    time.Time  `gorm:"column:run_after;not null;index:idx_report_jobs_claim,priority:2"`
	LockedAt    *time.Time `gorm:"column:locked_at"`
	StartedAt   *time.Time `gorm:"column:started_at"`
	FinishedAt  *time.Time `gorm:"column:finished_at"`
	CreatedAt   time.Time  `gorm:"column:created_at;index:idx_report_jobs_claim,priority:3"`
	UpdatedAt   time.Time  `gorm:"column:updated_at"`

	Report ReportRow `gorm:"foreignKey:ReportID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (JobRow) TableName() string { return "report_jobs" }

func jobToRow(j *domain.ReportJob) *JobRow {
	return &JobRow{
		ID:          j.ID().String(),
		ReportID:    j.ReportID().String(),
		UserID:      j.OwnerID().String(),
		Kind:        j.Kind().String(),
		Status:      j.Status().String(),
		Attempts:    j.Attempts(),
		MaxAttempts: j.MaxAttempts(),
		LastError:   j.LastError(),
		RunAfter:    j.RunAfter(),
		LockedAt:    j.LockedAt(),
		StartedAt:   j.StartedAt(),
		FinishedAt:  j.FinishedAt(),
		CreatedAt:   j.CreatedAt(),
		UpdatedAt:   j.UpdatedAt(),
	}
}

func jobFromRow(row *JobRow) *domain.ReportJob {
	return domain.RehydrateReportJob(
		domain.JobId(row.ID),
		ddd.OwnerID(row.UserID),
		domain.ReportId(row.ReportID),
		domain.JobKind(row.Kind),
		domain.JobStatus(row.Status),
		row.Attempts, row.MaxAttempts, row.LastError, row.RunAfter,
		row.LockedAt, row.StartedAt, row.FinishedAt,
		row.CreatedAt, row.UpdatedAt,
	)
}
