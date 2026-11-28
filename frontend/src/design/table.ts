/**
 * 表格规范（密度与列宽）。
 *
 * 约定：
 * - 主列表：`size="middle"` + `sticky` + `:scroll="{ x: 'max-content' }"`；
 * - 明细/嵌套表：`size="small"`，同样允许横向滚动；
 * - 所有列都给显式宽度，长文本列加 `ellipsis: true`，避免列被内容撑爆或挤压；
 * - 分页统一 `showSizeChanger` + 「共 N 条」。
 */

/** 常用列宽（px）。 */
export const COL_WIDTH = {
  /** 名称/标题主列 */
  name: 220,
  /** 较宽的名称列（报告、任务标题） */
  nameWide: 260,
  /** 描述/说明，配合 ellipsis 使用 */
  description: 260,
  /** 状态标签列 */
  status: 104,
  /** 时间列 */
  time: 168,
  /** 计数列（章节数、切片数） */
  count: 96,
  /** 编码列（指标准入、股票代码） */
  code: 140,
  /** 公司列 */
  company: 220,
  /** 报告期列 */
  period: 140,
  /** 版本列 */
  version: 80,
  /** 小数值列（小数位、维度） */
  small: 90,
  /** 操作列（1-2 个按钮） */
  actions: 120,
  /** 操作列（多按钮） */
  actionsWide: 240,
} as const

/** 长文本列默认配置：超出省略并显示 title。 */
export const ellipsisColumn = { ellipsis: true } as const

/** 统一分页配置。 */
export function tablePagination(total: number, current: number, pageSize: number) {
  return {
    current,
    pageSize,
    total,
    showSizeChanger: true,
    showTotal: (count: number) => `共 ${count} 条`,
  }
}
