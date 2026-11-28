/**
 * 金融数字格式化工具。
 *
 * 全站金额/百分比/涨跌/万·亿换算统一走这里，禁止在组件里各自 `toLocaleString`，
 * 否则同一份数据在不同页面会出现小数位、负号、单位不一致。
 *
 * 约定：
 * - 千分位固定使用 en-US（逗号分隔），保证任何浏览器语言下显示一致；
 * - 空值统一显示 `—`，不显示 0，避免把「未披露」误读为「零」；
 * - 负数用 ASCII `-` 前缀，不用会计括号；
 * - 保留小数的同时避免出现 `-0.00`。
 */

/** 无值占位符，与后端/表格口径保持一致。 */
export const EMPTY_TEXT = '—'

export type Numeric = number | null | undefined

/** 数值方向，用于涨跌文案与配色。 */
export type Direction = 'up' | 'down' | 'flat'

export interface NumberFormatOptions {
  /** 固定小数位，默认 2 */
  decimals?: number
  /** 最少小数位，默认同 decimals */
  minDecimals?: number
  /** 最多小数位，默认同 decimals */
  maxDecimals?: number
  /** 正数是否显示 `+` 号（用于变动/涨跌幅） */
  sign?: boolean
  /** 是否使用千分位，默认 true */
  grouping?: boolean
  /** 空值占位符，默认 `—` */
  placeholder?: string
}

function normalize(value: Numeric): number | null {
  if (typeof value !== 'number' || !Number.isFinite(value)) return null
  // 归一化 -0，避免显示 "-0.00"
  return Object.is(value, -0) ? 0 : value
}

function clampDigits(value: number): number {
  if (!Number.isFinite(value)) return 2
  return Math.max(0, Math.min(6, Math.trunc(value)))
}

/**
 * 格式化普通数字：千分位 + 固定小数位 + 可选正号。
 */
export function formatNumber(value: Numeric, options: NumberFormatOptions = {}): string {
  const n = normalize(value)
  const placeholder = options.placeholder ?? EMPTY_TEXT
  if (n === null) return placeholder

  const decimals = clampDigits(options.decimals ?? 2)
  const min = clampDigits(options.minDecimals ?? decimals)
  const max = clampDigits(options.maxDecimals ?? decimals)

  // 先按最大位数取整，再判断是否为 0，避免 -0.001 显示成 "-0.00"
  const rounded = Math.abs(Number(n.toFixed(max)))
  const text = rounded.toLocaleString('en-US', {
    minimumFractionDigits: Math.min(min, max),
    maximumFractionDigits: max,
    useGrouping: options.grouping ?? true,
  })

  if (n < 0 && rounded !== 0) return `-${text}`
  if (options.sign && n > 0) return `+${text}`
  return text
}

/**
 * 格式化金额，默认 2 位小数。
 */
export function formatAmount(value: Numeric, options: NumberFormatOptions = {}): string {
  return formatNumber(value, { decimals: 2, ...options })
}

/**
 * 格式化百分比。入参是「百分数」（28.4 表示 28.4%），不是 0.284。
 */
export function formatPercent(value: Numeric, options: NumberFormatOptions = {}): string {
  const placeholder = options.placeholder ?? EMPTY_TEXT
  const text = formatNumber(value, options)
  return text === placeholder ? placeholder : `${text}%`
}

/**
 * 格式化涨跌额/涨跌幅（正数强制带 `+`）。
 */
export function formatSigned(value: Numeric, options: NumberFormatOptions = {}): string {
  return formatNumber(value, { sign: true, ...options })
}

/**
 * 判断数值方向，供涨跌配色使用。
 */
export function directionOf(value: Numeric): Direction {
  const n = normalize(value)
  if (n === null || n === 0) return 'flat'
  return n > 0 ? 'up' : 'down'
}

export interface CompactAmount {
  text: string
  unit: string
}

/**
 * 金额自动换算为 亿 / 万，返回文本与单位分离，便于单位用弱化样式展示。
 *
 * 仅用于「元」类金额；倍率、天数等比率指标请直接使用 formatNumber + 指标自带单位。
 */
export function formatAmountCompact(
  value: Numeric,
  options: NumberFormatOptions = {},
): CompactAmount {
  const n = normalize(value)
  const placeholder = options.placeholder ?? EMPTY_TEXT
  if (n === null) return { text: placeholder, unit: '' }

  const decimals = clampDigits(options.decimals ?? 2)
  const abs = Math.abs(n)
  if (abs >= 1e8) return { text: formatNumber(n / 1e8, { decimals }), unit: '亿元' }
  if (abs >= 1e4) return { text: formatNumber(n / 1e4, { decimals }), unit: '万元' }
  return { text: formatNumber(n, { decimals }), unit: '元' }
}

/**
 * 格式化股票代码：去空白，空值显示占位符。
 * 不做补零，因为无法判断 6 位代码是否被抽取器截断。
 */
export function formatStockCode(code?: string | null): string {
  const text = (code ?? '').trim()
  return text || EMPTY_TEXT
}

/**
 * 格式化整数（计数、条数等）。
 */
export function formatInteger(value: Numeric): string {
  return formatNumber(value, { decimals: 0 })
}
