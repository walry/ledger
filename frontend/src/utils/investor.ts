/**
 * 投资者分析的展示口径。
 *
 * 后端返回的指标值已经按 Definition.Scale 放大（ROE 0.152 回来就是 15.20），
 * 所以这里只负责「单位 + 小数位」，绝不能再乘一次 100。跨页面的唯一入口，
 * 避免个股页与行业页对同一个数用两种格式。
 */

import type { IndicatorDefinition } from '@/types'
import { EMPTY_TEXT, formatAmountCompact, formatNumber, formatPercent } from './number'

/** 趋势图的一个点：value 为 null 表示该期没有数，text 是已格式化的展示文本 */
export interface TrendPoint {
  label: string
  value: number | null
  text: string
}

/** 指标字典索引：code -> 定义 */
export type IndicatorIndex = Map<string, IndicatorDefinition>

export function indicatorIndex(definitions: IndicatorDefinition[]): IndicatorIndex {
  return new Map(definitions.map((item) => [item.code, item]))
}

/** 指标中文名；字典里没有时退回代码，不能显示空白 */
export function indicatorLabel(index: IndicatorIndex, code: string): string {
  return index.get(code)?.name || code
}

export interface FormattedIndicator {
  /** 数值文本，空值为「—」 */
  text: string
  /** 单位文本，百分比已并入 text，因此为空串 */
  unit: string
}

/**
 * 格式化一个指标值。
 *
 * value 必须是后端返回的展示值；元类金额自动换算成亿/万元，
 * 因为 EBITDA、自由现金流这类指标的原始量级会把列撑爆。
 */
export function formatIndicator(
  index: IndicatorIndex,
  code: string,
  value: number | null | undefined,
): FormattedIndicator {
  const def = index.get(code)
  const decimals = def?.decimals ?? 2
  const unit = def?.unit ?? ''
  if (value == null || !Number.isFinite(value)) return { text: EMPTY_TEXT, unit: '' }
  if (unit === '%') return { text: formatPercent(value, { decimals }), unit: '' }
  if (unit === '元') {
    const compact = formatAmountCompact(value, { decimals: Math.min(decimals, 2) })
    return { text: compact.text, unit: compact.unit }
  }
  return { text: formatNumber(value, { decimals }), unit }
}

/** 结论级别 → 标签文案与 AntD 语义色 */
export function conclusionMeta(level: string): { label: string; color: string } {
  if (level === 'risk') return { label: '风险', color: 'red' }
  if (level === 'warn') return { label: '关注', color: 'orange' }
  return { label: '提示', color: 'blue' }
}

/** 被排除报告的原因文案；未知原因保留原值，便于发现后端新增枚举 */
const EXCLUDE_REASON_TEXT: Record<string, string> = {
  no_report: '未上传报告',
  missing_period: '缺少该期间',
  not_parsed: '报告未解析',
  no_parse_run: '无解析结果',
  scope_missing: '缺少该口径',
  no_period: '未识别报告期',
  empty_period: '该期间无数据',
  currency_mismatch: '币种不一致',
  unhealthy: '勾稽未通过',
  lower_granularity: '粒度更低（被年报取代）',
  superseded: '被新版本取代',
}

export function excludeReasonText(reason: string): string {
  return EXCLUDE_REASON_TEXT[reason] ?? reason
}

/** 序列级提示的标题（正文用后端 message，避免前后端两套说法） */
const WARNING_TITLE: Record<string, string> = {
  restated: '存在重述',
  interim_only: '仅有中报',
  insufficient_history: '历史期间不足',
  insufficient_samples: '样本不足',
}

export function warningTitle(code: string): string {
  return WARNING_TITLE[code] ?? code
}

/** 期间粒度文案 */
export function durationText(duration: string): string {
  if (duration === 'fy') return '年度'
  if (duration === 'cumulative') return '累计'
  if (duration === 'quarter') return '单季'
  if (duration === 'instant') return '时点'
  return duration
}

/** 口径文案：合并报表是默认，母公司口径要显式标出来 */
export function scopeText(scope: string): string {
  return scope === 'parent' ? '母公司口径' : '合并报表口径'
}
