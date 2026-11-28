package investor

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/investor"
)

// Repository is the GORM-backed implementation of investor.StockRepository.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs the repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var _ domain.StockRepository = (*Repository)(nil)

// Save 写入标的，同一用户同一代码只保留一行。
//
// 冲突目标用 (user_id, stock_code) 而不是主键：重复登记必须命中已有行并保留
// 它的 id，否则库里会留下两行指向同一只股票、只有一行查得到的记录。
// 顺带把并发双写也挡掉了——按主键 upsert 时两个请求会各自插入成功。
func (r *Repository) Save(ctx context.Context, s *domain.Stock) error {
	if s == nil {
		return errors.New("investor: nil aggregate")
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	if s.OwnerID() != owner {
		return errors.New("investor: owner mismatch")
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}, {Name: "stock_code"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"company_name", "industry_code", "currency", "tags", "updated_at",
		}),
	}).Create(stockToRow(s)).Error
}

// FindByCode loads one stock of the current user, returning domain.ErrNotFound
// when the user has not registered it.
func (r *Repository) FindByCode(ctx context.Context, code ddd.StockCode) (*domain.Stock, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	if code.IsZero() {
		return nil, domain.ErrNotFound
	}
	var row StockRow
	err = r.db.WithContext(ctx).
		Where("user_id = ? AND stock_code = ?", owner.String(), code.String()).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return stockFromRow(&row)
}

// List returns stocks matching the query plus the total count.
func (r *Repository) List(ctx context.Context, q domain.StockQuery) ([]*domain.Stock, int64, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, 0, err
	}
	scope := r.db.WithContext(ctx).Model(&StockRow{}).Where("user_id = ?", owner.String())
	switch {
	case len(q.IndustryCodes) > 0:
		// 行业横截面按「本行业 + 子行业」一次取出，避免每个行业代码查一次库。
		scope = scope.Where("industry_code IN ?", q.IndustryCodes)
	case q.IndustryCode != "":
		scope = scope.Where("industry_code = ?", q.IndustryCode)
	case q.Unassigned:
		// 未归类是 NULL 而不是空串，见 StockRow.IndustryCode 的注释。
		scope = scope.Where("industry_code IS NULL")
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		like := "%" + escapeLike(kw) + "%"
		scope = scope.Where(
			"stock_code ILIKE ? ESCAPE '\\' OR company_name ILIKE ? ESCAPE '\\'",
			like, like,
		)
	}

	var total int64
	if err := scope.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	tx := scope.Order("updated_at desc, id asc")
	if q.Offset > 0 {
		tx = tx.Offset(q.Offset)
	}
	if q.Limit > 0 {
		tx = tx.Limit(q.Limit)
	}

	var rows []StockRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]*domain.Stock, 0, len(rows))
	for i := range rows {
		s, err := stockFromRow(&rows[i])
		if err != nil {
			return nil, 0, err
		}
		items = append(items, s)
	}
	return items, total, nil
}

// ListCodes returns every registered stock code of the current user.
func (r *Repository) ListCodes(ctx context.Context) ([]ddd.StockCode, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var raw []string
	if err := r.db.WithContext(ctx).Model(&StockRow{}).
		Where("user_id = ?", owner.String()).
		Pluck("stock_code", &raw).Error; err != nil {
		return nil, err
	}
	out := make([]ddd.StockCode, 0, len(raw))
	for _, s := range raw {
		code, err := ddd.ParseStockCode(s)
		if err != nil {
			continue
		}
		out = append(out, code)
	}
	return out, nil
}

// CountByIndustry returns the number of stocks per industry code.
func (r *Repository) CountByIndustry(ctx context.Context) (map[string]int, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		IndustryCode string
		Cnt          int
	}
	if err := r.db.WithContext(ctx).Model(&StockRow{}).
		Select("industry_code, count(*) AS cnt").
		Where("user_id = ? AND industry_code IS NOT NULL", owner.String()).
		Group("industry_code").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, row := range rows {
		out[row.IndustryCode] = row.Cnt
	}
	return out, nil
}

// DeleteByCode removes the registration; reports are untouched.
func (r *Repository) DeleteByCode(ctx context.Context, code ddd.StockCode) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	res := r.db.WithContext(ctx).
		Where("user_id = ? AND stock_code = ?", owner.String(), code.String()).
		Delete(&StockRow{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func stockToRow(s *domain.Stock) *StockRow {
	row := &StockRow{
		ID:          s.ID().String(),
		UserID:      s.OwnerID().String(),
		StockCode:   s.Code().String(),
		CompanyName: s.Name(),
		Currency:    s.Currency(),
		Tags:        MarshalTags(s.Tags()),
		CreatedAt:   s.CreatedAt(),
		UpdatedAt:   s.UpdatedAt(),
	}
	if code := s.IndustryCode(); code != "" {
		row.IndustryCode = &code
	}
	return row
}

func stockFromRow(row *StockRow) (*domain.Stock, error) {
	code, err := ddd.ParseStockCode(row.StockCode)
	if err != nil {
		return nil, fmt.Errorf("investor: stock row %s has invalid code %q: %w", row.ID, row.StockCode, err)
	}
	industry := ""
	if row.IndustryCode != nil {
		industry = *row.IndustryCode
	}
	return domain.RehydrateStock(
		domain.StockId(row.ID), ddd.NewOwnerID(row.UserID), code,
		row.CompanyName, industry, row.Currency, UnmarshalTags(row.Tags),
		row.CreatedAt, row.UpdatedAt,
	), nil
}

// escapeLike 转义 LIKE 通配符，避免用户输入的 % / _ 被当成通配符。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "%", "\\%")
	s = strings.ReplaceAll(s, "_", "\\_")
	return s
}
