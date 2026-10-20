package report

import (
	"testing"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

func TestReportJobLifecycle(t *testing.T) {
	now := time.Date(2026, 2, 1, 9, 0, 0, 0, time.UTC)
	job, err := NewReportJob(NewJobId("job-1"), ddd.OwnerID("user-1"), NewReportId("report-1"), JobParse, 2, now)
	if err != nil {
		t.Fatalf("new job: %v", err)
	}
	if job.Status() != JobQueued || !job.Status().IsActive() {
		t.Fatalf("expected queued, got %s", job.Status())
	}

	job.MarkRunning(now)
	if job.Attempts() != 1 || job.Status() != JobRunning {
		t.Fatalf("unexpected running state: attempts=%d status=%s", job.Attempts(), job.Status())
	}
	job.MarkRetry("temporary", now.Add(time.Minute), now)
	if job.Status() != JobQueued || !job.CanRetry() {
		t.Fatalf("expected retryable queued job, got status=%s attempts=%d", job.Status(), job.Attempts())
	}

	job.MarkRunning(now)
	if job.CanRetry() {
		t.Fatalf("expected attempts to reach max")
	}
	job.MarkFailed("boom", now)
	if job.Status() != JobFailed || job.LastError() != "boom" {
		t.Fatalf("unexpected failed state: %+v", job)
	}
}
