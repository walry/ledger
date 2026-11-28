// Package narrative implements the investor module's narrative port on top of
// the chat model configured under usage=chat.
//
// 它刻意不走 AgentExecutor：Agent 带工具与 ReAct 循环，会让模型有机会自己去取数，
// 而这里的产品约束是「解读里的每个数字都必须来自产物」。一次确定性补全就够了。
package narrative

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	"github.com/walry/ledger/internal/domain/investor"
	investorsvc "github.com/walry/ledger/internal/domain/investor/service"
	"github.com/walry/ledger/internal/domain/modelconfig"
)

// 提示词版本。
//
// 改动提示词必须升版本：产物里记的是这个字符串，几个月后被问「这段解读为什么
// 这么写」时，要能凭它找回当时的规则。
//
// 个股与行业各有一条提示词，因为它们的信息结构不同（期间序列 vs 横截面），
// 硬用一条会让模型在行业产物里找不存在的「## 期间序列」，然后通篇写「数据不足」。
const (
	promptVersionStock    = "narrative-v1"
	promptVersionIndustry = "narrative-v2-industry"
)

// maxNarrativeTokens 给解读的字数上限留余量（中文 1 字约 1 token 起）。
const maxNarrativeTokens = 2000

// Generator 用当前生效的对话模型生成财务解读。
type Generator struct {
	models     modelconfig.ClientFactory
	configs    modelconfig.Repository
	accounts   coadomain.Catalog
	indicators *indicatordomain.Registry
}

// NewGenerator 创建解读生成器。
//
// accounts / indicators 只用于把代码翻译成人类可读的名称与单位——
// 不翻译的话，模型看到的是 IS.REV.OPERATING = 1234.5，只能靠猜决定怎么称呼它。
func NewGenerator(
	models modelconfig.ClientFactory,
	configs modelconfig.Repository,
	accounts coadomain.Catalog,
	indicators *indicatordomain.Registry,
) *Generator {
	return &Generator{models: models, configs: configs, accounts: accounts, indicators: indicators}
}

var _ investorsvc.NarrativeGenerator = (*Generator)(nil)

// Generate 生成一段解读。
//
// 任何一步失败都把错误原样交给调用方：解读失败不是分析失败，产物照常 succeeded，
// 由 run.narrativeErr 记录原因。这里不吞错误、也不降级成「本地拼一句话」——
// 一句不是模型写的模板话冒充解读，比明确告诉用户「没配模型」更糟。
func (g *Generator) Generate(
	ctx context.Context, in investorsvc.NarrativeInput,
) (investorsvc.Narrative, error) {
	if in.Payload.IsEmpty() {
		return investorsvc.Narrative{}, errors.New("narrative: payload has no period points")
	}

	cfg, err := g.configs.FindActive(ctx, modelconfig.UsageChat)
	if err != nil {
		if errors.Is(err, modelconfig.ErrNoActive) {
			return investorsvc.Narrative{}, errors.New("narrative: no active chat model configured")
		}
		return investorsvc.Narrative{}, fmt.Errorf("narrative: resolve chat model: %w", err)
	}
	if !cfg.Enabled() {
		return investorsvc.Narrative{}, fmt.Errorf("narrative: chat model %s is disabled", cfg.ID())
	}
	client, err := g.models.Create(cfg)
	if err != nil {
		return investorsvc.Narrative{}, fmt.Errorf("narrative: create chat client: %w", err)
	}

	system, version := promptFor(in.Payload.Kind)

	resp, err := client.Invoke(ctx, modelconfig.Request{
		Model:  cfg.Model(),
		System: system,
		Messages: []modelconfig.Message{{
			Role:    modelconfig.RoleUser,
			Content: g.renderUserPrompt(in.Payload),
		}},
		Params: modelconfig.ModelParameters{
			// 解读要求「只引用、不发挥」，温度只影响措辞不会让数字变准，
			// 但低温度能减少模型自作主张补一句外部信息的倾向。
			Temperature: 0.2,
			TopP:        1.0,
			MaxTokens:   maxNarrativeTokens,
		},
	})
	if err != nil {
		return investorsvc.Narrative{}, fmt.Errorf("narrative: invoke chat model: %w", err)
	}
	text := strings.TrimSpace(resp.Content)
	if text == "" {
		return investorsvc.Narrative{}, errors.New("narrative: model returned empty content")
	}

	return investorsvc.Narrative{
		Text:          text,
		ModelConfigID: cfg.ID().String(),
		PromptVersion: version,
	}, nil
}

// promptFor 按产物类型选提示词与版本号。
//
// 两者必须成对返回：只升其中一个是产物溯源里最容易犯的错——
// 解读用了新规则，但行里记的还是旧版本号，事后就查不清它按什么写的。
func promptFor(kind investor.Kind) (system, version string) {
	if kind == investor.KindIndustry {
		return industrySystemPrompt, promptVersionIndustry
	}
	return systemPrompt, promptVersionStock
}

// systemPrompt 是解读的全部规则。
//
// 「不得计算」看起来过于严格，但它是可验证性的前提：模型一旦做除法，
// 解读里就会出现 payload 里不存在的数字，而验收标准恰恰是「每个数字都找得到」。
// 需要新数字，应该在数值层（analysis.go / payload）加结论，不是在提示词里放开。
const systemPrompt = `你是一名财务报告解读编辑。你的任务是把给定的数值序列与派生结论写成中文解读。

硬性规则：
1. 只能使用输入中出现的数字。不得做任何四则运算或推算，不得补充输入之外的数字。
2. 不得引入任何外部事实：行情、估值、股价、评级、目标价、新闻、政策、传闻都不要提。
3. 不得给出投资建议或买卖评级，不得预测未来业绩。
4. 引用数字时保持输入中的写法与精度（如 28.50%、1234.56 元、2.10 倍），不要换算单位。
5. 输出固定四节，标题依次为：## 经营质量、## 成长与盈利、## 同业位置、## 风险提示。
   某一节在输入里没有对应信息时，该节正文只写「数据不足」，不得编造或用常识补全。
6. 全文不超过 600 字，不使用表格，不使用代码块。
7. 只输出这四节正文，不要前言、结语、免责声明。`

// industrySystemPrompt 是行业横截面的解读规则。
//
// 与个股版逐条对应，只把「四节标题」换成横截面能回答的问题：
// 个股问「这家公司怎么样」，行业问「这一群人长什么样、谁在两头」。
// 数值口径（中位数而不是均值）也写进提示词，否则模型会拿均值当地位。
const industrySystemPrompt = `你是一名行业财务对比分析编辑。你的任务是把给定的同业横截面写成中文解读。

硬性规则：
1. 只能使用输入中出现的数字。不得做任何四则运算或推算，不得补充输入之外的数字。
2. 不得引入任何外部事实：行情、估值、股价、评级、目标价、新闻、政策、传闻都不要提。
3. 不得给出投资建议或买卖评级，不得预测未来业绩。
4. 引用数字时保持输入中的写法与精度（如 28.50%、1234.56 元），不要换算单位。
5. 描述同业水平时，以「中位数」为主口径，不要把均值当成行业水平；两者都出现时应写明各自含义。
6. 排名按输入给出的名次引用；同值并列时名次相同，不要自行按顺序重排。
7. 输出固定四节，标题依次为：## 行业规模与集中度、## 盈利与质量分布、## 同业位置、## 风险提示。
   某一节在输入里没有对应信息时，该节正文只写「数据不足」，不得编造或用常识补全。
8. 全文不超过 600 字，不使用表格，不使用代码块。
9. 只输出这四节正文，不要前言、结语、免责声明。`

// renderUserPrompt 把产物渲染成提示词里的「输入」。
//
// 渲染必须是确定性的（同一份 payload 得到同一段文本）：同一版本提示词下的
// 解读差异应当只来自模型，而不是来自我们每次把指标排成不同顺序。
// 因此这里所有 map 都按 key 排序后再输出。
func (g *Generator) renderUserPrompt(p investor.Payload) string {
	if p.Kind == investor.KindIndustry {
		return g.renderIndustryPrompt(p)
	}

	var b strings.Builder

	writeLine(&b, "# 分析对象")
	writeLine(&b, "对象："+strings.TrimSpace(p.Subject+" "+p.SubjectName))
	if p.IndustryCode != "" || p.IndustryName != "" {
		writeLine(&b, "行业："+strings.TrimSpace(p.IndustryCode+" "+p.IndustryName))
	}
	writeLine(&b, "口径："+scopeLabel(p.Scope))
	writeLine(&b, fmt.Sprintf("区间：%d-%d（%d 年）", p.FromYear, p.ToYear, p.Years()))

	writeLine(&b, "")
	writeLine(&b, "# 期间序列")
	for _, pt := range p.Points {
		writeLine(&b, "")
		writeLine(&b, "## "+pt.Label+"（"+durationLabel(pt.Duration)+"）")
		if pt.Healthy {
			writeLine(&b, "勾稽校验：通过")
		} else {
			writeLine(&b, "勾稽校验：未通过（该期数字仅供参考）")
		}
		if ratio, ok := pt.Coverage.Ratio(); ok {
			writeLine(&b, fmt.Sprintf("科目覆盖率：%d/%d（%.0f%%）",
				pt.Coverage.MustMapped, pt.Coverage.MustTotal, ratio*100))
		}
		writeLine(&b, "指标：")
		for _, code := range sortedKeys(pt.Indicators) {
			writeLine(&b, "- "+g.renderIndicator(code, pt.Indicators[code]))
		}
		if len(pt.Amounts) > 0 {
			writeLine(&b, "科目金额：")
			for _, code := range sortedKeys(pt.Amounts) {
				writeLine(&b, "- "+g.renderAmount(code, pt.Amounts[code]))
			}
		}
	}

	writeLine(&b, "")
	writeLine(&b, "# 派生结论")
	if len(p.Conclusions) == 0 {
		writeLine(&b, "（无）")
	}
	for _, c := range p.Conclusions {
		writeLine(&b, fmt.Sprintf("- [%s] %s：%s", c.Level, c.Code, c.Message))
		for _, e := range c.Evidence {
			writeLine(&b, "  证据："+renderEvidence(e))
		}
	}

	if len(p.Excluded) > 0 {
		writeLine(&b, "")
		writeLine(&b, "# 被排除的报告")
		for _, e := range p.Excluded {
			line := fmt.Sprintf("- %s：%s", e.ReportID, e.Reason)
			if e.Detail != "" {
				line += "（" + e.Detail + "）"
			}
			writeLine(&b, line)
		}
	}

	if len(p.Warnings) > 0 {
		writeLine(&b, "")
		writeLine(&b, "# 序列警告")
		for _, w := range p.Warnings {
			line := "- " + w.Code
			if w.Message != "" {
				line += "：" + w.Message
			}
			writeLine(&b, line)
		}
	}

	return b.String()
}

// renderIndustryPrompt 渲染行业横截面的输入。
//
// 顺序是「对象 → 样本 → 分布 → 规模/集中度 → 趋势 → 排除 → 警告」：
// 模型按这个顺序读下来，正好能把四节写完，不需要回头找数字。
// 与个股版一样，所有 map 都排序后输出，保证同一份 payload 得到同一段文本。
func (g *Generator) renderIndustryPrompt(p investor.Payload) string {
	var b strings.Builder

	writeLine(&b, "# 分析对象")
	writeLine(&b, "行业："+strings.TrimSpace(p.IndustryCode+" "+p.IndustryName))
	writeLine(&b, "口径："+scopeLabel(p.Scope))
	if p.FromYear > 0 {
		writeLine(&b, fmt.Sprintf("区间：%d-%d（%d 年）", p.FromYear, p.ToYear, p.Years()))
	}

	section := p.CrossSection
	if section == nil {
		writeLine(&b, "")
		writeLine(&b, "# 横截面")
		writeLine(&b, "（无横截面数据）")
		return b.String()
	}

	writeLine(&b, "横截面期间："+section.Period+"（"+durationLabel(section.Duration)+"）")
	writeLine(&b, fmt.Sprintf("样本：有效 %d 家，登记 %d 家", section.SampleSize, section.Registered()))

	writeLine(&b, "")
	writeLine(&b, "# 样本清单")
	if len(section.Samples) == 0 {
		writeLine(&b, "（无）")
	}
	for _, s := range section.Samples {
		writeLine(&b, "")
		writeLine(&b, "## "+strings.TrimSpace(s.StockCode+" "+s.StockName))
		if ratio, ok := s.Coverage.Ratio(); ok {
			writeLine(&b, fmt.Sprintf("科目覆盖率：%d/%d（%.0f%%）",
				s.Coverage.MustMapped, s.Coverage.MustTotal, ratio*100))
		}
		writeLine(&b, "指标：")
		for _, code := range sortedKeys(s.Indicators) {
			writeLine(&b, "- "+g.renderIndicatorValue(code, s.Indicators[code]))
		}
		if len(s.Amounts) > 0 {
			writeLine(&b, "科目金额：")
			for _, code := range sortedKeys(s.Amounts) {
				writeLine(&b, "- "+g.renderAmount(code, s.Amounts[code]))
			}
		}
	}

	writeLine(&b, "")
	writeLine(&b, "# 指标分布")
	if len(section.Indicators) == 0 {
		writeLine(&b, "（无）")
	}
	for _, item := range section.Indicators {
		writeLine(&b, "")
		writeLine(&b, "## "+g.indicatorLabel(item.Code))
		writeLine(&b, fmt.Sprintf("参与样本：%d 家", item.Participants))
		if item.Distribution == nil {
			// 样本不足时不输出分位：这里必须显式写「不足」，
			// 否则模型会拿排名第一当成行业最好水平。
			writeLine(&b, "分位：样本不足，未输出")
			continue
		}
		d := item.Distribution
		writeLine(&b, "样本数："+strconv.Itoa(d.Count))
		writeLine(&b, "- 最小："+g.formatIndicatorValue(item.Code, d.Min))
		writeLine(&b, "- P25："+g.formatIndicatorValue(item.Code, d.P25))
		writeLine(&b, "- 中位数："+g.formatIndicatorValue(item.Code, d.Median))
		writeLine(&b, "- P75："+g.formatIndicatorValue(item.Code, d.P75))
		writeLine(&b, "- 最大："+g.formatIndicatorValue(item.Code, d.Max))
		writeLine(&b, "- 均值："+g.formatIndicatorValue(item.Code, d.Mean))
		if len(item.Ranking) > 0 {
			writeLine(&b, "排名（降序，同值并列）：")
			for _, r := range item.Ranking {
				line := fmt.Sprintf("%d. %s %s = %s",
					r.Rank, r.StockCode, r.StockName, g.formatIndicatorValue(item.Code, r.Value))
				if r.Percentile != nil {
					line += fmt.Sprintf("（百分位 %.2f）", *r.Percentile)
				}
				writeLine(&b, "   "+line)
			}
		}
	}

	writeLine(&b, "")
	writeLine(&b, "# 行业规模")
	if section.Scale == nil {
		writeLine(&b, "（仅年报计算，未输出）")
	} else {
		writeLine(&b, "- "+g.renderAmount(investor.AccountRevenue, section.Scale.Revenue))
		writeLine(&b, "- "+g.renderAmount(investor.AccountNetProfit, section.Scale.NetProfit))
		writeLine(&b, "- "+g.renderAmount(investor.AccountTotalAssets, section.Scale.TotalAssets))
	}

	writeLine(&b, "")
	writeLine(&b, "# 行业集中度")
	if section.Concentration == nil {
		writeLine(&b, "（仅年报且成员不少于 5 家时计算，未输出）")
	} else {
		c := section.Concentration
		writeLine(&b, fmt.Sprintf("- CR4（前 4 名营收占比）= %.2f%%", c.CR4*100))
		writeLine(&b, fmt.Sprintf("- HHI（份额平方和，0-1）= %.4f", c.HHI))
		writeLine(&b, fmt.Sprintf("- 成员：%d 家", c.Members))
	}

	writeLine(&b, "")
	writeLine(&b, "# 行业趋势（各指标中位数）")
	if len(section.Trend) == 0 {
		writeLine(&b, "（无）")
	}
	for _, pt := range section.Trend {
		writeLine(&b, "")
		writeLine(&b, fmt.Sprintf("## %s（%d 家）", pt.Label, pt.Members))
		for _, code := range sortedKeys(pt.Medians) {
			writeLine(&b, "- "+g.renderIndicatorValue(code, pt.Medians[code]))
		}
	}

	if len(section.Excluded) > 0 {
		writeLine(&b, "")
		writeLine(&b, "# 被排除的标的")
		for _, e := range section.Excluded {
			line := fmt.Sprintf("- %s %s：%s", e.StockCode, e.StockName, e.Reason)
			if e.Detail != "" {
				line += "（" + e.Detail + "）"
			}
			writeLine(&b, line)
		}
	}

	if len(section.Warnings) > 0 {
		writeLine(&b, "")
		writeLine(&b, "# 行业警告")
		for _, w := range section.Warnings {
			line := "- " + w.Code
			if w.Message != "" {
				line += "：" + w.Message
			}
			writeLine(&b, line)
		}
	}

	return b.String()
}

// renderIndicator 输出「名称（代码）= 展示值」；算不出来时输出原因，
// 因为「缺失」本身也是模型该写进「数据不足」的信息。
func (g *Generator) renderIndicator(code string, v investor.IndicatorValue) string {
	label := g.indicatorLabel(code)
	if v.Value == nil {
		if v.Reason != "" {
			return label + " = 无法计算（原因：" + v.Reason + "）"
		}
		return label + " = 无法计算"
	}
	return label + " = " + g.formatIndicatorValue(code, *v.Value)
}

// renderIndicatorValue 输出横截面里的「名称（代码）= 展示值」。
//
// 横截面的值（分位、排名、趋势中位数）都是已算好的裸数值，
// 没有 IndicatorValue 那种「算不出来」的状态，所以只要展示格式。
func (g *Generator) renderIndicatorValue(code string, value float64) string {
	return g.indicatorLabel(code) + " = " + g.formatIndicatorValue(code, value)
}

// indicatorLabel 输出「名称（代码）」；注册表里没有这个指标时只输出代码。
func (g *Generator) indicatorLabel(code string) string {
	name, _, _, _ := g.indicatorMeta(code)
	return fmt.Sprintf("%s（%s）", name, code)
}

// formatIndicatorValue 按指标定义换算展示单位（如 0.285 → 28.50%）。
//
// 横截面的分位与排名用的是同一套换算：模型看到的是百分数，
// 引用的也是百分数，不存在「输入 0.285、输出 28.5%」这类换算错误。
func (g *Generator) formatIndicatorValue(code string, value float64) string {
	_, unit, scale, decimals := g.indicatorMeta(code)
	return formatValue(value*scale, decimals) + unit
}

func (g *Generator) indicatorMeta(code string) (name, unit string, scale float64, decimals int) {
	name, unit, scale, decimals = code, "", 1.0, 2
	if g.indicators != nil {
		if def, ok := g.indicators.Get(code); ok {
			name, unit, scale, decimals = def.Name, def.Unit, def.Scale, def.Decimals
		}
	}
	return name, unit, scale, decimals
}

// renderAmount 输出「科目名（代码）= 金额 元」。
func (g *Generator) renderAmount(code string, value float64) string {
	name := code
	decimals := 2
	if g.accounts != nil {
		if acc, ok := g.accounts.Lookup(code); ok {
			name = acc.Name
			if acc.Decimals > 0 {
				decimals = acc.Decimals
			}
		}
	}
	return fmt.Sprintf("%s（%s）= %s 元", name, code, formatValue(value, decimals))
}

// renderEvidence 输出一条证据；report 级证据没有数值，用「报告」而不是 0。
func renderEvidence(e investor.Evidence) string {
	line := e.Source + " " + e.Code
	if e.Period != "" {
		line += " " + e.Period
	}
	if e.Value != nil {
		line += " = " + formatValue(*e.Value, 2)
	}
	return line
}

func scopeLabel(scope string) string {
	switch scope {
	case "parent":
		return "母公司报表"
	case "consolidated", "":
		return "合并报表"
	default:
		return scope
	}
}

func durationLabel(duration string) string {
	switch duration {
	case investor.DurationFiscalYear:
		return "年报"
	case investor.DurationYTD:
		return "累计"
	case investor.DurationQuarter:
		return "单季"
	case investor.DurationInstant:
		return "时点"
	default:
		return duration
	}
}

// writeLine 追加一行并换行。
//
// 集中在 writeLine 一处写换行符，其余地方只拼内容：行多的时候，散在各处的
// 转义很容易漏一个，导致 prompt 里两行粘在一起。
func writeLine(b *strings.Builder, s string) {
	b.WriteString(s)
	b.WriteString("\n")
}

// formatValue 定点格式化，去掉浮点尾差带来的长尾。
func formatValue(v float64, decimals int) string {
	if decimals < 0 || decimals > 6 {
		decimals = 2
	}
	return strconv.FormatFloat(v, 'f', decimals, 64)
}

// sortedKeys 返回 map 的确定性 key 顺序（声明顺序不可控，排序后每次渲染一致）。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
