package report

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// StatementRepository is the GORM-backed implementation of
// domain.StatementRepository.
type StatementRepository struct {
	db *gorm.DB
}

// NewStatementRepository constructs the repository.
func NewStatementRepository(db *gorm.DB) *StatementRepository {
	return &StatementRepository{db: db}
}

var _ domain.StatementRepository = (*StatementRepository)(nil)

// Replace deletes and re-inserts the report's statements and notes in one
// transaction. Empty slices leave the corresponding existing data untouched,
// so a partial extraction never wipes previously good results.
func (r *StatementRepository) Replace(ctx context.Context, reportID domain.ReportId, statements []*domain.Statement, notes []*domain.Note) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if reportID.IsZero() {
		return errors.New("report: statement report id is required")
	}
	if len(statements) == 0 && len(notes) == 0 {
		return nil
	}
	for _, s := range statements {
		if s == nil {
			continue
		}
		if s.OwnerID() != owner {
			return errors.New("report: statement owner mismatch")
		}
		if s.ReportID() != reportID {
			return errors.New("report: statement report mismatch")
		}
	}
	for _, n := range notes {
		if n == nil {
			continue
		}
		if n.OwnerID() != owner {
			return errors.New("report: note owner mismatch")
		}
		if n.ReportID() != reportID {
			return errors.New("report: note report mismatch")
		}
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var root ReportRow
		err := tx.Where("id = ? AND user_id = ?", reportID.String(), owner.String()).First(&root).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrNotFound
		}
		if err != nil {
			return err
		}

		if len(statements) > 0 {
			if err := tx.Where("report_id = ?", reportID.String()).Delete(&StatementItemRow{}).Error; err != nil {
				return err
			}
			if err := tx.Where("report_id = ?", reportID.String()).Delete(&StatementRow{}).Error; err != nil {
				return err
			}
			statementRows := make([]StatementRow, 0, len(statements))
			itemRows := make([]StatementItemRow, 0)
			for _, s := range statements {
				if s == nil {
					continue
				}
				statementRows = append(statementRows, *statementToRow(s))
				itemRows = append(itemRows, statementItemRows(s)...)
			}
			if len(statementRows) > 0 {
				if err := tx.Create(&statementRows).Error; err != nil {
					return err
				}
			}
			if len(itemRows) > 0 {
				if err := tx.Create(&itemRows).Error; err != nil {
					return err
				}
			}
		}

		if len(notes) > 0 {
			if err := tx.Where("report_id = ?", reportID.String()).Delete(&NoteRow{}).Error; err != nil {
				return err
			}
			noteRows := make([]NoteRow, 0, len(notes))
			for _, n := range notes {
				if n == nil {
					continue
				}
				noteRows = append(noteRows, *noteToRow(n))
			}
			if len(noteRows) > 0 {
				if err := tx.Create(&noteRows).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ListByReport returns all statements of a report, ordered by kind and scope.
func (r *StatementRepository) ListByReport(ctx context.Context, reportID domain.ReportId) ([]*domain.Statement, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []StatementRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner.String()).
		Order("kind asc, scope asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return make([]*domain.Statement, 0), nil
	}

	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	var itemRows []StatementItemRow
	if err := r.db.WithContext(ctx).
		Where("statement_id IN ?", ids).
		Order("statement_id asc, sort_order asc, id asc").
		Find(&itemRows).Error; err != nil {
		return nil, err
	}
	grouped := make(map[string][]StatementItemRow, len(ids))
	for _, item := range itemRows {
		grouped[item.StatementID] = append(grouped[item.StatementID], item)
	}

	out := make([]*domain.Statement, 0, len(rows))
	for i := range rows {
		out = append(out, statementFromRows(&rows[i], grouped[rows[i].ID]))
	}
	return out, nil
}

// ListNotes returns all notes of a report.
func (r *StatementRepository) ListNotes(ctx context.Context, reportID domain.ReportId) ([]*domain.Note, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []NoteRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ? AND user_id = ?", reportID.String(), owner.String()).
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
