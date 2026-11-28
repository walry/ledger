package report

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// insertBatchSize 限制单条 INSERT 的行数。
//
// PostgreSQL 扩展协议一条语句最多 65535 个参数，章节/科目行多的大报告若一次性
// 写入会触发 "extended protocol limited to 65535 parameters"，因此统一分批插入。
const insertBatchSize = 500

// Repository is the GORM-backed implementation of report.Repository.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs the repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var _ domain.Repository = (*Repository)(nil)

// Save upserts the aggregate root and replaces its sections inside one tx.
func (r *Repository) Save(ctx context.Context, agg *domain.Report) error {
	if agg == nil {
		return errors.New("report: nil aggregate")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if agg.OwnerID() != owner {
		return errors.New("report: owner mismatch")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		root := reportToRow(agg)
		// 冲突目标只认主键。不指定时 Postgres 会把「任何唯一冲突」都当成上一条，
		// 于是同指纹的第二次上传会就地改写已有报告行——那份报告的名字、状态、
		// 解析产物全都变成新记录的样子，而用户以为自己在传一份新报告。
		err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "id"}},
			UpdateAll: true,
		}).Create(root).Error
		if err != nil {
			// 主键冲突已被上面的 ON CONFLICT 吃掉，剩下的 23505 只可能是指纹重复。
			if isUniqueViolation(err) {
				return domain.ErrDuplicateReport
			}
			return err
		}
		if err := tx.Where("report_id = ?", root.ID).Delete(&SectionRow{}).Error; err != nil {
			return err
		}
		sections := agg.Sections()
		if len(sections) == 0 {
			return nil
		}
		rows := make([]SectionRow, 0, len(sections))
		for _, s := range sections {
			rows = append(rows, *sectionToRow(root.ID, s))
		}
		return tx.CreateInBatches(&rows, insertBatchSize).Error
	})
}

// FindByID loads an aggregate by id, returning domain.ErrNotFound when absent.
func (r *Repository) FindByID(ctx context.Context, id domain.ReportId) (*domain.Report, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var row ReportRow
	err = r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id.String(), owner.String()).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sections, err := r.loadSections(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	return reportFromRow(&row, sections)
}

// FindByChecksum loads the report this user already uploaded with the same
// content fingerprint, returning domain.ErrNotFound when there is none.
func (r *Repository) FindByChecksum(ctx context.Context, checksum string) (*domain.Report, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	if checksum == "" {
		// 旧数据和空文件都没有指纹：没有什么可比的，也不该拿 '' 去撞上别人。
		return nil, domain.ErrNotFound
	}
	var row ReportRow
	err = r.db.WithContext(ctx).
		Where("user_id = ? AND source_checksum = ?", owner.String(), checksum).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sections, err := r.loadSections(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	return reportFromRow(&row, sections)
}

// List returns reports matching the query plus the total count.
func (r *Repository) List(ctx context.Context, q domain.ListQuery) ([]*domain.Report, int64, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, 0, err
	}
	scope := r.db.WithContext(ctx).Model(&ReportRow{}).Where("user_id = ?", owner.String())
	if q.Status != "" {
		scope = scope.Where("status = ?", string(q.Status))
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		// 企业检索：报告名称 / 公司名称 / 股票代码 任一命中即可
		like := "%" + escapeLike(kw) + "%"
		scope = scope.Where(
			// 解释型字符串里 "\\" 生成一个反斜杠，SQL 侧即 ESCAPE '\'
			"name ILIKE ? ESCAPE '\\' OR company_name ILIKE ? ESCAPE '\\' OR stock_code ILIKE ? ESCAPE '\\'",
			like, like, like,
		)
	}

	var total int64
	if err := scope.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	tx := scope.Order("uploaded_at desc, id asc")
	if q.Offset > 0 {
		tx = tx.Offset(q.Offset)
	}
	if q.Limit > 0 {
		tx = tx.Limit(q.Limit)
	}

	var rows []ReportRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]*domain.Report, 0, len(rows))
	for i := range rows {
		sections, err := r.loadSections(ctx, rows[i].ID)
		if err != nil {
			return nil, 0, err
		}
		agg, err := reportFromRow(&rows[i], sections)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, agg)
	}
	return items, total, nil
}

// Delete removes the report together with everything extracted from it.
//
// 删除一个报告 = 删除报告行本身。解析产物（run、表头、行目录、事实、勾稽、附注）、
// 章节、处理任务都挂着 ON DELETE CASCADE 外键，随报告行一起消失；
// report_traces 是唯一没有外键的子表（它要在报告行写成功之前就能记日志），
// 因此显式删一次。
//
// 全部在同一个事务内完成，任一步失败都整体回滚，不会留下
// 「报告还在、解析产物已删」或「解析产物还在、报告已删」的半删除状态。
func (r *Repository) Delete(ctx context.Context, id domain.ReportId) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	rid := id.String()
	uid := owner.String()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("report_id = ? AND user_id = ?", rid, uid).
			Delete(&TraceRow{}).Error; err != nil {
			return err
		}
		return tx.Where("id = ? AND user_id = ?", rid, uid).Delete(&ReportRow{}).Error
	})
}

// isUniqueViolation reports whether the driver rejected the write with
// Postgres' unique_violation error code.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// escapeLike 转义 LIKE 通配符，避免用户输入的 % / _ 被当成通配符。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func (r *Repository) loadSections(ctx context.Context, reportID string) ([]*domain.Section, error) {
	var rows []SectionRow
	if err := r.db.WithContext(ctx).
		Where("report_id = ?", reportID).
		Order("sort_order asc, id asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*domain.Section, 0, len(rows))
	for i := range rows {
		s, err := sectionFromRow(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}
