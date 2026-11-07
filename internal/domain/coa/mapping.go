package coa

import "strings"

// MappingSource 描述一行映射的最终来源，用于前端展示「这个映射是怎么来的」。
type MappingSource string

const (
	SourceAuto      MappingSource = "auto"      // 自动匹配，未确认
	SourceConfirmed MappingSource = "confirmed" // 人工确认
	SourceManual    MappingSource = "manual"    // 人工指定
	SourceRejected  MappingSource = "rejected"  // 人工否决
	SourceUnmapped  MappingSource = "unmapped"  // 自动匹配失败
	SourceSection   MappingSource = "section"   // 段落标题行，本就不该映射
)

// IsSectionLabel 判断是否为段落标题行（如「流动资产：」「非流动资产：」）。
//
// 这类行是报表结构而不是科目，抽取器会保留它们用于分组，
// 但不应该出现在「未匹配」里要求分析师逐条否决。
func IsSectionLabel(label string) bool {
	s := strings.TrimSpace(label)
	return strings.HasSuffix(s, "：") || strings.HasSuffix(s, ":")
}
