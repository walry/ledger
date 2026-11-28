package investor

import (
	"context"
	"fmt"
	"sort"
	"strings"

	domain "github.com/walry/ledger/internal/domain/investor"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// IndustryCrossSection 是一次行业取数的结果：行业本身 + 横截面。
type IndustryCrossSection struct {
	Industry domain.Industry
	Scope    string
	// Period 是实际采用的横截面期间（请求指定或默认选出）。
	Period string
	// Candidates 是该行业下登记的标的数，等于 SampleSize + len(Excluded)。
	Candidates int
	Section    domain.CrossSection
}

// IndustryCollector 把一个行业的全部标的取成一份横截面。
//
// 它是行业分析的**唯一**取数入口：概览与异步产物都走这里，
// 每一只标的数据仍然由 SeriesCollector 提供——行业层不做任何第二套算法，
// 否则「概览里的 ROE」与「个股页的 ROE」迟早对不上。
//
// 代价是 N 次快照加载（N = 行业标的数）。这是 §11 记录的已知风险：
// 完整行业分析走异步产物，同步概览只适合已登记标的不多的行业。
type IndustryCollector struct {
	stocks     domain.StockRepository
	industries domain.IndustryRepository
	series     *SeriesCollector
}

// NewIndustryCollector 创建行业取数器。
func NewIndustryCollector(
	stocks domain.StockRepository,
	industries domain.IndustryRepository,
	series *SeriesCollector,
) *IndustryCollector {
	return &IndustryCollector{stocks: stocks, industries: industries, series: series}
}

// Collect 计算指定行业的横截面。
//
// period 为空时按「各标的最新 fy 的众数」选择（见 SelectCrossSectionPeriod）；
// 指定时只接受该期间标签的精确匹配，不做就近取整——把 2024 年三季度
// 当作 2024 年报来对齐，会让整个行业的同比口径悄悄变掉。
func (c *IndustryCollector) Collect(
	ctx context.Context,
	industryCode string,
	scope reportdomain.StatementScope,
	period string,
) (IndustryCrossSection, error) {
	code := strings.TrimSpace(industryCode)
	industry, err := c.industries.Find(ctx, code)
	if err != nil {
		return IndustryCrossSection{}, err
	}
	codes, err := c.industryCodes(ctx, industry.Code)
	if err != nil {
		return IndustryCrossSection{}, err
	}
	stocks, _, err := c.stocks.List(ctx, domain.StockQuery{IndustryCodes: codes})
	if err != nil {
		return IndustryCrossSection{}, fmt.Errorf("investor: list stocks of industry %s: %w", code, err)
	}
	sort.Slice(stocks, func(i, j int) bool {
		return stocks[i].Code().String() < stocks[j].Code().String()
	})

	peers := make([]domain.PeerSeries, 0, len(stocks))
	for _, stock := range stocks {
		series, err := c.series.Collect(ctx, stock.Code(), scope)
		if err != nil {
			return IndustryCrossSection{}, fmt.Errorf("investor: collect %s: %w", stock.Code(), err)
		}
		peers = append(peers, domain.PeerSeries{
			StockCode: stock.Code().String(),
			StockName: stock.Name(),
			Points:    series.Points,
			Excluded:  series.Excluded,
		})
	}

	selected := strings.TrimSpace(period)
	if selected == "" {
		selected = domain.SelectCrossSectionPeriod(peers)
	}
	section := domain.BuildCrossSection(peers, selected, c.series.IndicatorCodes())
	return IndustryCrossSection{
		Industry:   industry,
		Scope:      scope.String(),
		Period:     selected,
		Candidates: len(peers),
		Section:    section,
	}, nil
}

// industryCodes 返回「本行业 + 全部后代行业」的代码集合。
//
// 行业字典是树（parent_code），当前种子只填到一级，因此通常只有它自己；
// 这里仍然做递归，是因为用户自建的 custom 行业可以挂在任意节点下，
// 把子行业漏掉会让一个分组的成员数在父行业页面上凭空少一截。
func (c *IndustryCollector) industryCodes(ctx context.Context, root string) ([]string, error) {
	all, err := c.industries.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("investor: list industries: %w", err)
	}
	children := make(map[string][]string, len(all))
	for _, item := range all {
		if item.ParentCode == "" {
			continue
		}
		children[item.ParentCode] = append(children[item.ParentCode], item.Code)
	}
	out := []string{root}
	seen := map[string]struct{}{root: {}}
	for i := 0; i < len(out); i++ {
		for _, child := range children[out[i]] {
			if _, ok := seen[child]; ok {
				continue
			}
			seen[child] = struct{}{}
			out = append(out, child)
		}
	}
	sort.Strings(out)
	return out, nil
}
