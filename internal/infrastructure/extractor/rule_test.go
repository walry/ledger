package extractor

import (
	"context"
	"testing"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

func TestRuleExtractorFromTablesAndNotes(t *testing.T) {
	balance := report.NewSection(report.NewSectionId("s1"), report.SectionTable, "资产负债表", 1, 0)
	balance.AddTable(report.NewTable("资产负债表",
		[]string{"项目", "期末余额", "期初余额"},
		[][]string{
			{"货币资金", "1,234.56", "1,000.00"},
			{"流动资产合计", "2,000.00", "1,500.00"},
		},
	))
	income := report.NewSection(report.NewSectionId("s2"), report.SectionTable, "利润表", 1, 1)
	income.AddTable(report.NewTable("利润表",
		[]string{"项目", "本期金额", "上期金额"},
		[][]string{{"营业收入", "10,000", "8,000"}},
	))
	cash := report.NewSection(report.NewSectionId("s3"), report.SectionTable, "现金流量表", 1, 2)
	cash.AddTable(report.NewTable("现金流量表",
		[]string{"项目", "本期金额", "上期金额"},
		[][]string{{"经营活动产生的现金流量净额", "(100.00)", "200.00"}},
	))
	notes := report.NewSection(report.NewSectionId("s4"), report.SectionNote, "财务报表附注", 1, 3)
	notes.SetContent("一、公司基本情况\n公司成立于 2000 年。\n二、重要会计政策\n执行企业会计准则。")

	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{
		RawText:  "资产负债表\n利润表\n现金流量表\n财务报表附注",
		Sections: []*report.Section{balance, income, cash, notes},
	})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 3 {
		t.Fatalf("expected 3 statements, got %d: %+v", len(result.Statements), result.Statements)
	}

	bs := result.Statements[0]
	if bs.Kind != report.StatementBalanceSheet || bs.Columns[0] != "期末余额" {
		t.Fatalf("unexpected balance sheet: %+v", bs)
	}
	if len(bs.Items) != 2 || bs.Items[0].Current == nil || *bs.Items[0].Current != 1234.56 {
		t.Fatalf("unexpected balance items: %+v", bs.Items)
	}
	if !bs.Items[1].IsTotal {
		t.Fatalf("expected total row: %+v", bs.Items[1])
	}

	cf := result.Statements[2]
	if cf.Items[0].Current == nil || *cf.Items[0].Current != -100 {
		t.Fatalf("expected parenthesized negative amount, got %+v", cf.Items[0])
	}
	if len(result.Notes) != 2 {
		t.Fatalf("expected 2 notes, got %d: %+v", len(result.Notes), result.Notes)
	}
}

func TestRuleExtractorFromText(t *testing.T) {
	text := "合并利润表\n项目 本期金额 上期金额\n营业收入 10,000.00 8,000.00\n营业成本 6,000.00 5,000.00\n净利润 2,000.00 1,500.00\n"
	result, err := NewRuleExtractor().Extract(context.Background(), reportservice.ExtractionInput{RawText: text})
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %+v", result.Statements)
	}
	stmt := result.Statements[0]
	if stmt.Kind != report.StatementIncome || len(stmt.Items) != 3 {
		t.Fatalf("unexpected statement: %+v", stmt)
	}
	if stmt.Items[0].Current == nil || *stmt.Items[0].Current != 10000 {
		t.Fatalf("unexpected amount: %+v", stmt.Items[0])
	}
}
