package report

import (
	"errors"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// JobKind 是报告处理任务类型。
type JobKind string

const (
	// JobParse 解析文件并抽取三大报表与附注。
	JobParse JobKind = "parse"
	// JobIndex 将报告切片并写入向量库。
	JobIndex JobKind = "index"
)

// Valid 判断任务类型是否已知。
func (k JobKind) Valid() bool { return k == JobParse || k == JobIndex }

// String 返回字符串形式。
func (k JobKind) String() string { return string(k) }

// JobStatus 是任务状态。
type JobStatus string

const (
	// JobQueued 排队中。
	JobQueued JobStatus = "queued"
	// JobRunning 执行中。
	JobRunning JobStatus = "running"
	// JobSucceeded 成功。
	JobSucceeded JobStatus = "succeeded"
	// JobFailed 失败（达到最大重试次数）。
	JobFailed JobStatus = "failed"
)

// Valid 判断任务状态是否已知。
func (s JobStatus) Valid() bool {
	switch s {
	case JobQueued, JobRunning, JobSucceeded, JobFailed:
		return true
	default:
		return false
	}
}

// String 返回字符串形式。
func (s JobStatus) String() string { return string(s) }

// IsActive 判断任务是否仍在处理中。
func (s JobStatus) IsActive() bool { return s == JobQueued || s == JobRunning }

// ReportJob 是报告处理任务。
type ReportJob struct {
	id          JobId
	ownerID     ddd.OwnerID
	reportID    ReportId
	kind        JobKind
	status      JobStatus
	attempts    int
	maxAttempts int
	lastError   string
	runAfter    time.Time
	lockedAt    *time.Time
	startedAt   *time.Time
	finishedAt  *time.Time
	createdAt   time.Time
	updatedAt   time.Time
}

// NewReportJob 创建一个排队中的任务。
func NewReportJob(id JobId, ownerID ddd.OwnerID, reportID ReportId, kind JobKind, maxAttempts int, now time.Time) (*ReportJob, error) {
	if id.IsZero() {
		return nil, errors.New("report: job id is required")
	}
	if ownerID.IsZero() {
		return nil, errors.New("report: job owner is required")
	}
	if reportID.IsZero() {
		return nil, errors.New("report: job report id is required")
	}
	if !kind.Valid() {
		return nil, errors.New("report: invalid job kind")
	}
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	return &ReportJob{
		id: id, ownerID: ownerID, reportID: reportID, kind: kind,
		status: JobQueued, maxAttempts: maxAttempts,
		runAfter: now, createdAt: now, updatedAt: now,
	}, nil
}

// RehydrateReportJob 从持久化状态重建任务。
func RehydrateReportJob(
	id JobId, ownerID ddd.OwnerID, reportID ReportId, kind JobKind, status JobStatus,
	attempts, maxAttempts int, lastError string, runAfter time.Time,
	lockedAt, startedAt, finishedAt *time.Time, createdAt, updatedAt time.Time,
) *ReportJob {
	return &ReportJob{
		id: id, ownerID: ownerID, reportID: reportID, kind: kind, status: status,
		attempts: attempts, maxAttempts: maxAttempts, lastError: lastError, runAfter: runAfter,
		lockedAt: lockedAt, startedAt: startedAt, finishedAt: finishedAt,
		createdAt: createdAt, updatedAt: updatedAt,
	}
}

// ID 返回任务标识。
func (j *ReportJob) ID() JobId { return j.id }

// OwnerID 返回归属用户。
func (j *ReportJob) OwnerID() ddd.OwnerID { return j.ownerID }

// ReportID 返回关联报告。
func (j *ReportJob) ReportID() ReportId { return j.reportID }

// Kind 返回任务类型。
func (j *ReportJob) Kind() JobKind { return j.kind }

// Status 返回任务状态。
func (j *ReportJob) Status() JobStatus { return j.status }

// Attempts 返回已尝试次数。
func (j *ReportJob) Attempts() int { return j.attempts }

// MaxAttempts 返回最大尝试次数。
func (j *ReportJob) MaxAttempts() int { return j.maxAttempts }

// LastError 返回最近一次错误。
func (j *ReportJob) LastError() string { return j.lastError }

// RunAfter 返回最早可执行时间。
func (j *ReportJob) RunAfter() time.Time { return j.runAfter }

// LockedAt 返回领取时间。
func (j *ReportJob) LockedAt() *time.Time { return j.lockedAt }

// StartedAt 返回开始时间。
func (j *ReportJob) StartedAt() *time.Time { return j.startedAt }

// FinishedAt 返回完成时间。
func (j *ReportJob) FinishedAt() *time.Time { return j.finishedAt }

// CreatedAt 返回创建时间。
func (j *ReportJob) CreatedAt() time.Time { return j.createdAt }

// UpdatedAt 返回更新时间。
func (j *ReportJob) UpdatedAt() time.Time { return j.updatedAt }

// CanRetry 判断失败后是否还能重试。
func (j *ReportJob) CanRetry() bool { return j.attempts < j.maxAttempts }

// Reset 把任务重置为排队状态，用于重新解析。
func (j *ReportJob) Reset(now time.Time) {
	j.status = JobQueued
	j.attempts = 0
	j.lastError = ""
	j.runAfter = now
	j.lockedAt = nil
	j.startedAt = nil
	j.finishedAt = nil
	j.updatedAt = now
}

// MarkRunning 把任务置为执行中并累加尝试次数。
func (j *ReportJob) MarkRunning(now time.Time) {
	j.status = JobRunning
	j.attempts++
	j.startedAt = &now
	j.lockedAt = &now
	j.updatedAt = now
}

// MarkSucceeded 把任务置为成功。
func (j *ReportJob) MarkSucceeded(now time.Time) {
	j.status = JobSucceeded
	j.lastError = ""
	j.finishedAt = &now
	j.lockedAt = nil
	j.updatedAt = now
}

// MarkRetry 记录失败并安排下次执行。
func (j *ReportJob) MarkRetry(reason string, retryAt time.Time, now time.Time) {
	j.status = JobQueued
	j.lastError = reason
	j.runAfter = retryAt
	j.lockedAt = nil
	j.updatedAt = now
}

// MarkFailed 把任务置为最终失败。
func (j *ReportJob) MarkFailed(reason string, now time.Time) {
	j.status = JobFailed
	j.lastError = reason
	j.finishedAt = &now
	j.lockedAt = nil
	j.updatedAt = now
}
