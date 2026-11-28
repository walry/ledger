package investor

import (
	"context"
	"errors"

	"github.com/walry/ledger/internal/domain/ddd"
)

// ErrNotFound 表示该用户没有登记这只标的。
var ErrNotFound = errors.New("investor: stock not found")

// ErrIndustryNotFound 表示行业字典里没有这个代码。
//
// 它不是 404：行业是请求体里的引用值，写错了一个代码应当按参数错误处理。
var ErrIndustryNotFound = errors.New("investor: industry not found")

// StockQuery 描述标的列表查询。
type StockQuery struct {
	// IndustryCode 精确匹配行业代码。
	IndustryCode string
	// IndustryCodes 是「行业 + 全部子行业」展开后的集合，供行业横截面使用。
	// 非空时优先于 IndustryCode；空切片表示不按行业过滤。
	IndustryCodes []string
	// Keyword 对股票代码与公司名做模糊匹配。
	Keyword string
	// Unassigned 只返回未归类的标的；与 IndustryCode 互斥。
	Unassigned bool
	Offset     int
	Limit      int
}

// StockRepository 是标的聚合的仓储接口。
type StockRepository interface {
	// Save 写入标的。同一用户同一股票代码只会有一行，重复登记是更新而不是新建。
	Save(ctx context.Context, s *Stock) error
	// FindByCode 按代码查找，没有命中返回 ErrNotFound。
	FindByCode(ctx context.Context, code ddd.StockCode) (*Stock, error)
	List(ctx context.Context, q StockQuery) ([]*Stock, int64, error)
	// ListCodes 返回该用户已登记的全部代码，用于把报告库里的公司分成
	// 「已归类」与「未归类」两批。
	ListCodes(ctx context.Context) ([]ddd.StockCode, error)
	// CountByIndustry 返回每个行业下的标的数，未归类的代码不出现在结果里。
	CountByIndustry(ctx context.Context) (map[string]int, error)
	// DeleteByCode 删除登记，返回 ErrNotFound 表示原本就没有。
	DeleteByCode(ctx context.Context, code ddd.StockCode) error
}

// IndustryRepository 是行业字典的只读仓储接口。
type IndustryRepository interface {
	// List 返回全部行业节点，按 sort_order 升序。
	List(ctx context.Context) ([]Industry, error)
	// Find 按代码查找，没有命中返回 ErrIndustryNotFound。
	Find(ctx context.Context, code string) (Industry, error)
}
