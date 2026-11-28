package narrative

import (
	"context"
	"fmt"
	"strings"
	"testing"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	investor "github.com/walry/ledger/internal/domain/investor"
	investorsvc "github.com/walry/ledger/internal/domain/investor/service"
)

// testCatalog 只提供渲染需要的科目名称，覆盖率相关的清单这里用不到。
type testCatalog struct{}

func (testCatalog) Accounts() []coadomain.Account { return nil }

func (testCatalog) Lookup(code string) (coadomain.Account, bool) {
	if code == "IS.REV.OPERATING" {
		return coadomain.Account{Code: code, Name: "营业收入", Decimals: 2}, true
	}
	return coadomain.Account{}, false
}

func newTestGenerator(t *testing.T) *Generator {
	t.Helper()
	registry, err := indicatordomain.Builtins()
	if err != nil {
		t.Fatalf("Builtins: %v", err)
	}
	return NewGenerator(nil, nil, testCatalog{}, registry)
}

func num(v float64) *float64 { return &v }

func testPayload() investor.Payload {
	return investor.Payload{
		Kind:         investor.KindStock,
		Subject:      "600519.SH",
		SubjectName:  "贵州茅台",
		IndustryCode: "SW.801120",
		IndustryName: "食品饮料",
		Scope:        "consolidated",
		FromYear:     2023,
		ToYear:       2024,
		Points: []investor.Point{
			{
				Label: "2023-12-31", Year: 2023, Duration: investor.DurationFiscalYear, Healthy: true,
				Indicators: map[string]investor.IndicatorValue{
					"ROE": {Value: num(30.5), Status: investor.IndicatorOK},
					"GM":  {Status: investor.IndicatorMissing, Reason: "missing_account"},
				},
				Amounts: map[string]float64{"IS.REV.OPERATING": 123456789},
			},
			{
				Label: "2024-12-31", Year: 2024, Duration: investor.DurationFiscalYear, Healthy: true,
				Indicators: map[string]investor.IndicatorValue{
					"ROE": {Value: num(28.5), Status: investor.IndicatorOK},
				},
				Amounts: map[string]float64{"IS.REV.OPERATING": 150000000},
			},
		},
		Conclusions: []investor.Conclusion{{
			Code: "GM_CHANGE", Level: investor.LevelWarn, Message: "毛利率下降 2.00 个百分点",
			Evidence: []investor.Evidence{{
				Source: investor.EvidenceIndicator, Code: "GM", Period: "2024-12-31", Value: num(30),
			}},
		}},
		Excluded: []investor.ExcludedReport{{ReportID: "rp-old", Reason: investor.ExcludeUnhealthy, Detail: "勾稽校验失败"}},
		Warnings: []investor.Warning{{Code: investor.WarningRestated, Message: "存在重述"}},
	}
}

// 提示词必须把所有可用数字都摆到模型面前，并固定输出结构。
// 这是验收第 4 条（解读里每个数字都能在 payload 找到）的前半段：
// 模型能引用的数字只能来自这里，所以这里不能缺项。
func TestRenderUserPromptCoversPayload(t *testing.T) {
	prompt := newTestGenerator(t).renderUserPrompt(testPayload())

	mustContain := []string{
		"# 分析对象", "600519.SH 贵州茅台", "SW.801120 食品饮料", "合并报表", "2023-2024（2 年）",
		"# 期间序列", "## 2023-12-31（年报）", "## 2024-12-31（年报）",
		"# 派生结论", "GM_CHANGE", "毛利率下降 2.00 个百分点", "indicator GM 2024-12-31 = 30.00",
		"# 被排除的报告", "rp-old", "unhealthy", "勾稽校验失败",
		"# 序列警告", "restated", "存在重述",
		"营业收入（IS.REV.OPERATING）", "123456789.00 元", "150000000.00 元",
		// 缺失的指标必须写原因：模型据此在对应小结说「数据不足」。
		"无法计算（原因：missing_account）",
	}
	for _, want := range mustContain {
		if !strings.Contains(prompt, want) {
			t.Fatalf("提示词缺少 %q\n--- prompt ---\n%s", want, prompt)
		}
	}
}

// 渲染必须确定性：同一份 payload 两次得到同一段文本（map 已排序）。
func TestRenderUserPromptDeterministic(t *testing.T) {
	g := newTestGenerator(t)
	first := g.renderUserPrompt(testPayload())
	for i := 0; i < 5; i++ {
		if again := g.renderUserPrompt(testPayload()); again != first {
			t.Fatalf("第 %d 次渲染结果不同", i+2)
		}
	}
}

// 系统提示词必须包含四节固定标题与「不得运算」规则——这两条是解读可复核的前提。
func TestSystemPromptPinsSectionsAndNoArithmetic(t *testing.T) {
	for _, want := range []string{
		"## 经营质量", "## 成长与盈利", "## 同业位置", "## 风险提示",
		"不得做任何四则运算", "不得引入任何外部事实", "不得给出投资建议",
	} {
		if !strings.Contains(systemPrompt, want) {
			t.Fatalf("systemPrompt 缺少 %q", want)
		}
	}
}

// 空产物不调模型：没有任何期间点的解读只能是编的。
func TestGenerateRejectsEmptyPayload(t *testing.T) {
	_, err := newTestGenerator(t).Generate(context.Background(), investorsvc.NarrativeInput{
		Payload: investor.Payload{Kind: investor.KindStock, Subject: "600519.SH"},
	})
	if err == nil {
		t.Fatalf("空 payload 不应生成解读")
	}
}

// industryPeers 造 n 家同行业的同期年报样本，收入递增、ROE 递增。
// 用真实的 BuildCrossSection 产出 section，渲染测试才覆盖得到横截面的真实形状。
func industryPeers(n int) []investor.PeerSeries {
	peers := make([]investor.PeerSeries, 0, n)
	for i := 0; i < n; i++ {
		peers = append(peers, investor.PeerSeries{
			StockCode: fmt.Sprintf("60000%d.SH", i+1),
			StockName: fmt.Sprintf("公司%d", i+1),
			Points: []investor.Point{{
				Label: "2024-12-31", Year: 2024, Duration: investor.DurationFiscalYear, Healthy: true,
				Coverage: investor.Coverage{MustMapped: 18, MustTotal: 20},
				Indicators: map[string]investor.IndicatorValue{
					"ROE": {Value: num(0.10 + 0.05*float64(i)), Status: investor.IndicatorOK},
				},
				Amounts: map[string]float64{
					investor.AccountRevenue:     float64(1000 * (i + 1)),
					investor.AccountNetProfit:   float64(100 * (i + 1)),
					investor.AccountTotalAssets: float64(5000 * (i + 1)),
				},
			}},
		})
	}
	return peers
}

func testIndustryPayload() investor.Payload {
	section := investor.BuildCrossSection(industryPeers(6), "2024-12-31", []string{"ROE"})
	return investor.NewIndustryPayload(section, "SW.801120", "食品饮料", "consolidated")
}

// 行业提示词必须把横截面的每个数字都摆出来：分位、排名、规模、集中度、趋势。
// 缺任何一块，模型都只能写「数据不足」——那正是行业解读最常见的退化方式。
func TestRenderIndustryPromptCoversCrossSection(t *testing.T) {
	prompt := newTestGenerator(t).renderUserPrompt(testIndustryPayload())

	mustContain := []string{
		"# 分析对象", "行业：SW.801120 食品饮料", "合并报表", "2024-2024（1 年）",
		"横截面期间：2024-12-31（年报）", "样本：有效 6 家，登记 6 家",
		"# 样本清单", "## 600006.SH 公司6", "科目覆盖率：18/20（90%）",
		// 分位：6 个 ROE 从 10% 到 35%，中位数取中间两个的均值。
		"# 指标分布", "净资产收益率（ROE）", "参与样本：6 家", "样本数：6",
		"- 最小：10.00%", "- 中位数：22.50%", "- 最大：35.00%",
		// 排名：降序，第一名是 ROE 最高的那家。
		"排名（降序，同值并列）", "1. 600006.SH 公司6 = 35.00%（百分位 1.00）",
		"6. 600001.SH 公司1 = 10.00%（百分位 0.00）",
		// 规模与集中度：6 家收入 1000..6000，合计 21000，前四名 18000。
		"# 行业规模", "营业收入（IS.REV.OPERATING）= 21000.00 元",
		"# 行业集中度", "CR4（前 4 名营收占比）= 85.71%", "HHI（份额平方和，0-1）= 0.2063",
		"成员：6 家",
		// 趋势取中位数，不是求和。
		"# 行业趋势（各指标中位数）", "## 2024-12-31（6 家）",
	}
	for _, want := range mustContain {
		if !strings.Contains(prompt, want) {
			t.Fatalf("提示词缺少 %q\n--- prompt ---\n%s", want, prompt)
		}
	}
}

// 样本不足时提示词必须写明「未输出分位」，否则模型会把第一名当成行业最好水平。
func TestRenderIndustryPromptMarksMissingQuantiles(t *testing.T) {
	section := investor.BuildCrossSection(industryPeers(3), "2024-12-31", []string{"ROE"})
	payload := investor.NewIndustryPayload(section, "SW.801120", "食品饮料", "consolidated")
	prompt := newTestGenerator(t).renderUserPrompt(payload)

	for _, want := range []string{"样本：有效 3 家，登记 3 家", "分位：样本不足，未输出",
		"（仅年报且成员不少于 5 家时计算，未输出）", "insufficient_samples"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("提示词缺少 %q\n--- prompt ---\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "排名（降序，同值并列）") {
		t.Fatalf("样本不足时不应输出排名\n--- prompt ---\n%s", prompt)
	}
}

// 行业渲染同样必须确定性。
func TestRenderIndustryPromptDeterministic(t *testing.T) {
	g := newTestGenerator(t)
	first := g.renderUserPrompt(testIndustryPayload())
	for i := 0; i < 5; i++ {
		if again := g.renderUserPrompt(testIndustryPayload()); again != first {
			t.Fatalf("第 %d 次渲染结果不同", i+2)
		}
	}
}

// 两条提示词各自固定四节；行业版还要求「以中位数为口径」。
func TestIndustrySystemPromptPinsSections(t *testing.T) {
	for _, want := range []string{
		"## 行业规模与集中度", "## 盈利与质量分布", "## 同业位置", "## 风险提示",
		"不得做任何四则运算", "以「中位数」为主口径", "同值并列时名次相同",
	} {
		if !strings.Contains(industrySystemPrompt, want) {
			t.Fatalf("industrySystemPrompt 缺少 %q", want)
		}
	}
}

// 版本号必须跟着提示词走：两者不配对，产物的溯源信息就是错的。
func TestPromptForSelectsVersionByKind(t *testing.T) {
	system, version := promptFor(investor.KindStock)
	if system != systemPrompt || version != promptVersionStock {
		t.Fatalf("stock = %q", version)
	}
	system, version = promptFor(investor.KindIndustry)
	if system != industrySystemPrompt || version != promptVersionIndustry {
		t.Fatalf("industry = %q", version)
	}
}
