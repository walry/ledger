<template>
  <div ref="rootEl" class="statement" :class="{ 'is-scrolled': scrolled }" @scroll.capture="onScroll">
    <div class="meta">
      <span>期间：{{ statement.Period || '—' }}</span>
      <span>抽取方式：{{ methodText }}</span>
      <span class="unit">
        金额单位：
        <a-radio-group
          v-if="unitOptions.length"
          v-model:value="scale"
          size="small"
          button-style="solid"
        >
          <a-radio-button v-for="u in unitOptions" :key="u.factor" :value="u.factor">
            {{ u.label }}
          </a-radio-button>
        </a-radio-group>
        <span v-else class="muted">{{ statement.Unit || '—' }}</span>
      </span>
    </div>

    <a-table
      v-if="rows.length"
      :columns="columns"
      :data-source="rows"
      :pagination="false"
      :scroll="{ x: 'max-content' }"
      :row-key="rowKey"
      :row-class-name="rowClassName"
      size="small"
      bordered
      sticky
    >
      <template #headerCell="{ column }">
        <template v-if="columnCellIndex(column.key) >= 0">
          <div class="col-title">{{ column.title }}</div>
          <div v-if="columnRange(column.key)" class="col-range">{{ columnRange(column.key) }}</div>
        </template>
        <template v-else>{{ column.title }}</template>
      </template>
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'label'">
          <span
            class="item-label"
            :class="{ 'is-total': record.IsTotal }"
            :style="{ paddingLeft: indent(record) + 'px' }"
          >
            {{ record.Label || '—' }}
            <a-tag v-if="hasManual(record)" color="orange" style="margin-left: 6px">人工</a-tag>
            <a-popover v-if="record.Source" placement="right" trigger="hover">
              <template #content>
                <div class="source-pop">
                  <div class="source-pop-hint">{{ sourceTitle(record.Source) }}</div>
                  <div class="source-pop-raw">{{ record.Source.Text || '（原文为空）' }}</div>
                </div>
              </template>
              <a class="source-link">来源</a>
            </a-popover>
          </span>
        </template>
        <template v-else-if="columnCellIndex(column.key) >= 0">
          <span class="num">{{ record.isSection ? '' : record.texts[columnCellIndex(column.key)] }}</span>
        </template>
        <template v-else-if="column.key === 'delta'">
          <span class="num" :class="record.deltaClass">{{ record.isSection ? '' : record.delta }}</span>
        </template>
        <template v-else-if="column.key === 'ratio'">
          <span class="num" :class="record.ratioClass">{{ record.isSection ? '' : record.ratio }}</span>
        </template>
        <template v-else-if="column.key === 'actions'">
          <template v-if="record.isSection">
            <span class="muted">—</span>
          </template>
          <template v-else>
            <a-space :size="4">
              <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
              <a-button
                v-if="hasManual(record)"
                type="link"
                size="small"
                danger
                @click="resetRow(record)"
              >
                撤销
              </a-button>
            </a-space>
          </template>
        </template>
      </template>
    </a-table>

    <a-empty v-else description="该报表无可识别科目" />

    <a-modal
      v-model:open="editOpen"
      :title="editing ? '校对：' + editing.Label : '校对'"
      :confirm-loading="saving"
      ok-text="保存并确认"
      cancel-text="取消"
      @ok="saveEdit"
    >
      <template v-if="editing">
        <a-descriptions :column="1" size="small" bordered style="margin-bottom: 16px">
          <a-descriptions-item
            v-for="(p, i) in periods"
            :key="p.Ordinal"
            :label="'机器·' + columnTitle(i)"
          >
            {{ machineText(i) }}
          </a-descriptions-item>
          <a-descriptions-item v-if="editing.Source" label="原始出处">
            {{ sourceTitle(editing.Source) }}
          </a-descriptions-item>
          <a-descriptions-item v-if="editing.Source && editing.Source.Text" label="原文">
            <span class="source-text">{{ editing.Source.Text }}</span>
          </a-descriptions-item>
          <a-descriptions-item v-if="editing.ModifiedBy" label="最近校对">
            {{ editing.ModifiedBy }} · {{ formatTime(editing.ModifiedAt) }}
          </a-descriptions-item>
        </a-descriptions>
        <a-form layout="vertical">
          <a-form-item
            v-for="(cell, i) in form.cells"
            :key="cell.ordinal"
            :label="columnTitle(i) + '（人工）'"
          >
            <a-input-number
              v-model:value="cell.value"
              :controls="false"
              style="width: 100%"
              placeholder="无"
            />
          </a-form-item>
          <a-form-item label="已确认">
            <a-switch v-model:checked="form.confirmed" />
            <span class="muted" style="margin-left: 8px">确认后该行的人工值参与自动分析</span>
          </a-form-item>
        </a-form>
      </template>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, nextTick, reactive, ref, watch } from 'vue'

import { reportsApi } from '@/api/reports'
import type {
  ReportStatement,
  StatementCell,
  StatementItem,
  StatementPeriod,
  StatementRowSource,
} from '@/types'
import { directionOf, formatAmount, formatPercent } from '@/utils/number'

interface StatementRow extends StatementItem {
  key: number
  isSection: boolean
  /** 与 periods 逐列对齐的展示文本 */
  texts: string[]
  delta: string
  deltaClass: string
  ratio: string
  ratioClass: string
}

/** 弹窗里待提交的一列：列序 + 人工金额 */
interface EditCell {
  ordinal: number
  value: number | null
}

const props = defineProps<{
  statement: ReportStatement
  reportId: string
  /** 指标下钻定位的目标行 sortOrder；非本表时为 null */
  locateSortOrder?: number | null
  /** 每次定位 +1，用于重复定位同一行时重新触发高亮 */
  locateKey?: number
}>()

const emit = defineEmits<{ (e: 'changed'): void }>()

// 人工校对弹窗状态
const editOpen = ref(false)
const saving = ref(false)
const editing = ref<StatementRow | null>(null)
const form = reactive({
  cells: [] as EditCell[],
  confirmed: true,
})

const METHOD_LABELS: Record<string, string> = {
  rule: '规则抽取',
  llm: '模型抽取',
}

const methodText = computed(() => METHOD_LABELS[props.statement.Method] ?? props.statement.Method ?? '—')

/**
 * 金额列完全由后端声明的期间决定。
 *
 * 前端不再假设「本期 + 上期」：季报有本季度 / 年初至今 / 上年同期三列，
 * 按期间展开才能一列不落地画出来。
 */
const periods = computed<StatementPeriod[]>(() => props.statement.Periods ?? [])

const UNITS = [
  { label: '元', factor: 1 },
  { label: '千元', factor: 1e3 },
  { label: '万元', factor: 1e4 },
  { label: '亿元', factor: 1e8 },
]

/** 长单位优先匹配，避免「万元」被「元」抢先命中 */
const UNIT_MATCH_ORDER = [...UNITS].sort((a, b) => b.factor - a.factor)

/** 从报表声明单位（如「万元」「人民币元」）解析出换算基数 */
function unitFactor(unit: string): number | null {
  const text = (unit || '').trim()
  if (!text) return null
  for (const { label, factor } of UNIT_MATCH_ORDER) {
    if (text.includes(label)) return factor
  }
  return null
}

const baseFactor = computed(() => unitFactor(props.statement.Unit))

/** 未识别单位时不做换算，也不展示切换器 */
const unitOptions = computed(() => (baseFactor.value ? UNITS : []))

const scale = ref<number>(baseFactor.value ?? 1)

/** 横向滚动后给冻结列补一道阴影，避免滚入的数字与项目列混在一起 */
const scrolled = ref(false)

function onScroll(event: Event) {
  const el = event.target as HTMLElement | null
  if (!el) return
  if (!el.classList.contains('ant-table-body') && !el.classList.contains('ant-table-content')) return
  scrolled.value = el.scrollLeft > 0
}

const factor = computed(() => (baseFactor.value ? baseFactor.value / scale.value : 1))

/** 增减额/增减率只在恰好两列时给：三列之间两两相减没有意义 */
const showDelta = computed(() => periods.value.length === 2)

/** 表头沿用后端给的列原文；缺失时退回期间标签 */
function columnTitle(index: number): string {
  const raw = props.statement.Columns?.[index]
  if (raw && raw.trim()) return raw
  return periods.value[index]?.Label || '金额'
}

function periodRange(p: StatementPeriod): string {
  if (!p.Start) return ''
  if (!p.End || p.End === p.Start) return p.Start
  return p.Start + ' 至 ' + p.End
}

/** 金额列的 key 形如 col-<列序>；非金额列返回 -1 */
function columnCellIndex(key: unknown): number {
  const raw = String(key ?? '')
  if (!raw.startsWith('col-')) return -1
  const index = Number(raw.slice(4))
  return Number.isInteger(index) ? index : -1
}

function columnRange(key: unknown): string {
  const index = columnCellIndex(key)
  const p = periods.value[index]
  return p ? periodRange(p) : ''
}

const columns = computed(() => {
  const cols: Array<Record<string, unknown>> = [
    { title: '项目', key: 'label', width: 300, fixed: 'left', align: 'left' },
  ]
  periods.value.forEach((p, index) => {
    cols.push({ title: columnTitle(index), key: 'col-' + p.Ordinal, width: 168, align: 'right' })
  })
  if (showDelta.value) {
    cols.push(
      { title: '增减额', key: 'delta', width: 168, align: 'right' },
      { title: '增减率', key: 'ratio', width: 120, align: 'right' },
    )
  }
  cols.push({ title: '操作', key: 'actions', width: 110, align: 'center' })
  return cols
})

function cellText(value: number | null, raw: string, f: number): string {
  if (typeof value === 'number' && Number.isFinite(value)) return formatAmount(value * f)
  const text = (raw || '').trim()
  return text || '—'
}

/** 取某行在指定列序上的格子；列不存在时返回 null */
function cellAt(item: StatementItem, ordinal: number): StatementCell | null {
  return (item.Cells ?? []).find((c) => c.Ordinal === ordinal) ?? null
}

const rows = computed<StatementRow[]>(() => {
  const f = factor.value
  const cols = periods.value
  return [...(props.statement.Items ?? [])]
    .sort((a, b) => (a.SortOrder ?? 0) - (b.SortOrder ?? 0))
    .map((item, index) => {
      const cells = cols.map((p) => cellAt(item, p.Ordinal))
      const texts = cells.map((c) => (c ? cellText(c.Value, c.Text, f) : '—'))
      // 段落标题行（如「流动资产：」）没有任何金额，单元格留白而不是显示占位符
      const isSection = cells.every((c) => !c || (c.Value == null && !(c.Text ?? '').trim()))
      let delta = '—'
      let deltaClass = ''
      let ratio = '—'
      let ratioClass = ''
      const cur = cells[0]?.Value
      const pri = cells[1]?.Value
      if (showDelta.value && !isSection && typeof cur === 'number' && typeof pri === 'number') {
        const diff = (cur - pri) * f
        delta = formatAmount(diff)
        const deltaDir = directionOf(diff)
        deltaClass = deltaDir === 'flat' ? '' : deltaDir
        // 分母取绝对值，保证下降时符号方向正确
        if (pri !== 0) {
          const pct = ((cur - pri) / Math.abs(pri)) * 100
          ratio = formatPercent(pct, { sign: true })
          const ratioDir = directionOf(pct)
          ratioClass = ratioDir === 'flat' ? '' : ratioDir
        }
      }
      return {
        ...item,
        key: item.SortOrder ?? index,
        isSection,
        texts,
        delta,
        deltaClass,
        ratio,
        ratioClass,
      }
    })
})

/**
 * 来源的一句话描述：第几页 · 哪张表 · 第几行。
 *
 * 各段可能缺失（Excel 没有页码、纯文本没有行号），缺了就不写，
 * 而不是留个空槽让人猜「这里的 0 是什么意思」。
 */
function sourceTitle(src: StatementRowSource): string {
  const parts: string[] = []
  if (src.Page > 0) parts.push('第 ' + src.Page + ' 页')
  if (src.Table) parts.push(src.Table)
  if (src.Row > 0) parts.push('第 ' + src.Row + ' 行')
  return parts.join(' · ') || '来源未知'
}

function indent(row: StatementItem): number {
  // 后端 Level 从 0 开始计数（按缩进/编号递增）
  return Math.max(0, row.Level ?? 0) * 14
}

function rowKey(row: StatementRow): number {
  return row.key
}

function rowClassName(row: StatementRow): string {
  const classes: string[] = []
  if (row.IsTotal) classes.push('row-total')
  if (row.SortOrder === locatedSortOrder.value) classes.push('row-located')
  return classes.join(' ')
}

/** 当前被指标下钻定位高亮的行 */
const locatedSortOrder = ref<number | null>(null)
const rootEl = ref<HTMLElement | null>(null)

/** 定位后滚动到目标行并闪一下背景，让分析师一眼看到数字从哪一行来 */
async function scrollToLocated() {
  const sortOrder = props.locateSortOrder
  if (sortOrder == null) return
  locatedSortOrder.value = sortOrder
  await nextTick()
  window.setTimeout(() => {
    const el = rootEl.value?.querySelector(
      `.ant-table-tbody tr[data-row-key="${sortOrder}"]`,
    )
    el?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }, 60)
}

watch(() => [props.locateKey, props.locateSortOrder], scrollToLocated, { immediate: true })

/** 该行是否存在人工校对（含仅确认「这里没有数」的情况） */
function hasManual(row: StatementItem): boolean {
  return (row.Cells ?? []).some(
    (c) => c.Confirmed || c.Manual != null || Boolean((c.TextManual ?? '').trim()),
  )
}

function openEdit(row: StatementRow) {
  editing.value = row
  // 每一列都从自己的机器值 / 人工值起算，弹窗列数跟着期间走
  form.cells = periods.value.map((p) => {
    const cell = cellAt(row, p.Ordinal)
    return { ordinal: p.Ordinal, value: cell?.Manual ?? cell?.Machine ?? null }
  })
  form.confirmed = row.Confirmed
  editOpen.value = true
}

function machineText(index: number): string {
  const row = editing.value
  const p = periods.value[index]
  if (!row || !p) return '—'
  const cell = cellAt(row, p.Ordinal)
  if (!cell) return '—'
  if (typeof cell.Machine === 'number' && Number.isFinite(cell.Machine)) {
    return formatAmount(cell.Machine * factor.value)
  }
  const text = (cell.Text || '').trim()
  return text || '—'
}

function formatTime(v: string | null): string {
  if (!v) return '—'
  return new Date(v).toLocaleString('zh-CN', { hour12: false })
}

async function saveEdit() {
  if (!editing.value) return
  saving.value = true
  try {
    await reportsApi.updateStatement(props.reportId, {
      statementId: editing.value.StatementID,
      sortOrder: editing.value.SortOrder,
      cells: form.cells.map((c) => ({ ordinal: c.ordinal, value: c.value })),
      confirmed: form.confirmed,
    })
    message.success('已保存校对')
    editOpen.value = false
    emit('changed')
  } finally {
    saving.value = false
  }
}

async function resetRow(row: StatementRow) {
  saving.value = true
  try {
    await reportsApi.resetStatement(props.reportId, row.StatementID, row.SortOrder)
    message.success('已撤销人工值')
    emit('changed')
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.statement .meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 16px;
  margin-bottom: 12px;
  color: rgba(0, 0, 0, 0.45);
  font-size: 13px;
}

.statement .meta .unit {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.col-title {
  line-height: 1.3;
}

/* 表头第二行写明期间区间：列原文（如「年末余额」）本身看不出是哪一年 */
.col-range {
  margin-top: 2px;
  font-size: 11px;
  font-weight: 400;
  color: rgba(0, 0, 0, 0.45);
}

.item-label {
  display: inline-block;
}

.item-label.is-total {
  font-weight: 600;
}

/* 「来源」入口是辅助信息，默认低调，悬浮到该行时才明显 */
.source-link {
  margin-left: 6px;
  font-size: 12px;
  color: var(--ant-color-text-quaternary, rgba(0, 0, 0, 0.25));
  cursor: help;
  white-space: nowrap;
}

.statement :deep(.ant-table-tbody > tr:hover) .source-link {
  color: var(--ant-color-primary, #1677ff);
}

.source-pop {
  max-width: 420px;
}

.source-pop-hint {
  font-weight: 600;
  margin-bottom: 4px;
}

/* 原文按等宽显示：列与列之间的「 | 」对齐了才看得出有没有错位 */
.source-pop-raw,
.source-text {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
  white-space: pre-wrap;
  word-break: break-all;
  color: rgba(0, 0, 0, 0.65);
}

.num {
  font-variant-numeric: tabular-nums;
  font-feature-settings: 'tnum';
  white-space: nowrap;
}

/* 红涨绿跌，符合 A 股阅读习惯；配色由 design/tokens.css 的 --fin-up/--fin-down 统一控制 */
.up {
  color: var(--fin-up);
}

.down {
  color: var(--fin-down);
}

.statement :deep(.row-total > td) {
  font-weight: 600;
  background: #fafafa;
}

.statement :deep(.ant-table-tbody > tr:hover > td) {
  background: #f0f7ff;
}

/* 冻结列必须有实底，否则横向滚动时数字会透到项目列上；同时去掉背景过渡，避免首帧透明 */
.statement :deep(.ant-table-tbody > tr > .ant-table-cell-fix-left) {
  background: #fff;
  transition: none;
}

.statement :deep(.ant-table-tbody > tr.row-total > .ant-table-cell-fix-left) {
  background: #fafafa;
}

.statement :deep(.ant-table-tbody > tr:hover > .ant-table-cell-fix-left) {
  background: #f0f7ff;
}

.statement :deep(.ant-table-thead > tr > .ant-table-cell-fix-left) {
  background: #fafafa;
  transition: none;
}

.statement :deep(.ant-table-tbody > tr.row-located > td) {
  animation: row-flash 2.2s ease-out;
}

@keyframes row-flash {
  0% {
    background-color: #ffe58f;
  }
  100% {
    background-color: transparent;
  }
}

.statement.is-scrolled :deep(.ant-table-cell-fix-left-last)::after {
  content: '';
  position: absolute;
  top: 0;
  bottom: -1px;
  right: 0;
  width: 30px;
  transform: translateX(100%);
  background: linear-gradient(to right, rgba(0, 0, 0, 0.12), rgba(0, 0, 0, 0));
  pointer-events: none;
}
</style>
