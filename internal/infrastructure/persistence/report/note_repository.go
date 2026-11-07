package report

import (
	"context"

	"gorm.io/gorm"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// NoteRepository 是 domain.NoteRepository 的 GORM 实现。
//
// 附注的写路径在 RunRepository.SaveRun（附注随 run 一个事务落库），
// 这里只负责读「最新一版」。
type NoteRepository struct {
	db *gorm.DB
}

// NewNoteRepository constructs the repository.
func NewNoteRepository(db *gorm.DB) *NoteRepository { return &NoteRepository{db: db} }

var _ domain.NoteRepository = (*NoteRepository)(nil)

// ListByReport 返回该报告最新一次成功解析的附注。
//
// 只取最新一版而不是全部版本：调用方（详情页、向量化、数字员工）要的是
// 「这份报告的附注是什么」，历史版本的差异由 run diff 回答，不该混进同一份上下文。
// 还没解析过时返回空切片——那不是错误，详情页要能打开。
func (r *NoteRepository) ListByReport(ctx context.Context, reportID domain.ReportId) ([]*domain.Note, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	latest := r.db.Model(&ParseRunRow{}).
		Select("id").
		Where("report_id = ? AND user_id = ? AND status = ?", reportID.String(), owner.String(), domain.RunSucceeded.String()).
		Order("revision desc").
		Limit(1)
	var rows []NoteRow
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND run_id = (?)", owner.String(), latest).
		Order("sort_order asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*domain.Note, 0, len(rows))
	for i := range rows {
		out = append(out, noteFromRow(&rows[i]))
	}
	return out, nil
}
