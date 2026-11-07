<template>
  <div class="mapping-panel">
    <a-spin :spinning="loading">
      <a-empty v-if="!loading && !items.length" description="报告尚未解析出结构化报表，先去「概览」重新解析" />

      <template v-else>
        <!-- 覆盖率：分析师一眼判断这份报告能不能用 -->
        <div class="summary">
          <div class="coverage">
            <span class="coverage-label">强制科目映射</span>
            <a-progress
              :percent="mustPercent"
              :status="mustPercent === 100 ? 'success' : 'active'"
              :stroke-width="8"
              style="width: 220px"
            />
            <span class="coverage-value">{{ summary.mustMapped }} / {{ summary.mustTotal }}</span>
          </div>
          <a-space wrap :size="[4, 8]">
            <a-tag>共 {{ summary.total }} 行</a-tag>
            <a-tag color="blue">已映射 {{ summary.mapped }}</a-tag>
            <a-tag color="orange">未匹配 {{ summary.unmapped }}</a-tag>
            <a-tag color="purple">确认 {{ summary.confirmed }}</a-tag>
            <a-tag color="green">指定 {{ summary.manual }}</a-tag>
            <a-tag>否决 {{ summary.rejected }}</a-tag>
            <a-tag v-if="summary.section">标题行 {{ summary.section }}</a-tag>
          </a-space>
        </div>

        <a-alert
          v-if="summary.mustMapped < summary.mustTotal"
          type="warning"
          show-icon
          :message="`还有 ${summary.mustTotal - summary.mustMapped} 个强制科目未映射`"
          description="这些科目缺失会导致相关指标算不出来。请在下方确认或手工指定。"
          style="margin-bottom: 12px"
        />

        <div class="toolbar">
          <a-input-search
            v-model:value="keyword"
            placeholder="搜索科目名称"
            allow-clear
            style="width: 240px"
          />
          <a-select v-model:value="filter" :options="filterOptions" style="width: 150px" />
          <a-button
            type="primary"
            :disabled="!selected.length || saving"
            :loading="saving"
            @click="confirmSelected"
          >
            批量确认（{{ selected.length }}）
          </a-button>
          <a-popconfirm
            title="清空全部人工决定，恢复纯自动匹配？"
            ok-text="确定"
            cancel-text="取消"
            @confirm="resetAll"
          >
            <a-button danger :disabled="saving">恢复全部自动</a-button>
          </a-popconfirm>
        </div>

        <DataTable
          :columns="columns"
          :data-source="filtered"
          :pagination="pagination"
          :row-selection="rowSelection"
          :row-key="rowKey"
          size="small"
          @change="onTableChange"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'label'">
              <span :style="{ paddingLeft: `${Math.max(0, record.level) * 14}px` }">
                {{ record.label }}
              </span>
              <a-tag
                v-if="record.source !== 'auto'"
                :color="sourceColor(record.source)"
                style="margin-left: 6px"
              >
                {{ sourceText(record.source) }}
              </a-tag>
            </template>

            <!-- 金额列跟着期间走：季报是三列，年报通常两列，不能再写死本期/上期 -->
            <template v-else-if="amountIndex(column.key) >= 0">
              <span class="num">
                {{ amountText(record.cells?.[amountIndex(column.key)] ?? null, record.unit) }}
              </span>
            </template>

            <template v-else-if="column.key === 'suggested'">
              <span v-if="record.suggestedCode">
                {{ accountName(record.suggestedCode) }}
                <a-tag v-if="record.confidence < 1" color="orange" style="margin-left: 4px">别名</a-tag>
              </span>
              <span v-else class="muted">—</span>
            </template>

            <template v-else-if="column.key === 'code'">
              <a-select
                v-if="!isSection(record)"
                :value="record.code || undefined"
                :options="accountOptions"
                :filter-option="filterAccount"
                show-search
                allow-clear
                size="small"
                placeholder="选择标准科目"
                style="width: 240px"
                :loading="saving"
                @change="(value: string) => onSelect(record, value)"
              />
              <span v-else class="muted">—</span>
            </template>

            <template v-else-if="column.key === 'actions'">
              <span v-if="isSection(record)" class="muted">—</span>
              <a-space v-else :size="4">
                <a-button
                  size="small"
                  type="link"
                  :disabled="!record.suggestedCode || saving"
                  @click="onConfirm(record)"
                >
                  确认
                </a-button>
                <a-button size="small" type="link" danger :disabled="saving" @click="onReject(record)">
                  否决
                </a-button>
                <a-button
                  size="small"
                  type="link"
                  :disabled="!isOverridden(record) || saving"
                  @click="onResetRow(record)"
                >
                  恢复自动
                </a-button>
              </a-space>
            </template>
          </template>
        </DataTable>
      </template>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, ref, watch } from 'vue'

import { mappingsApi } from '@/api/coa'
import { accountsApi } from '@/api/coa'
import DataTable from '@/components/DataTable.vue'
import type { AccountOption, MappingItem, MappingSummary } from '@/types'
import { formatNumber } from '@/utils/number'

const props = defineProps<{ reportId: string; reloadKey?: number }>()
const emit = defineEmits<{ changed: [] }>()

const loading = ref(false)
const saving = ref(false)
const items = ref<MappingItem[]>([])
const summary = ref<MappingSummary>({
  total: 0,
  mapped: 0,
  confirmed: 0,
  manual: 0,
  rejected: 0,
  unmapped: 0,
  section: 0,
  mustTotal: 0,
  mustMapped: 0,
})
const accounts = ref<AccountOption[]>([])

const keyword = ref('')
const filter = ref<'all' | 'unmapped' | 'auto' | 'decided'>('all')
const page = ref(1)
const pageSize = ref(20)
const selected = ref<string[]>([])

const filterOptions = [
  { value: 'all', label: '全部' },
  { value: 'unmapped', label: '未匹配' },
  { value: 'auto', label: '待确认' },
  { value: 'decided', label: '已处理' },
]

/**
 * 金额列表头取所有行里最宽的那套期间。
 *
 * 映射面板把同一口径的几张报表混在一张表里，季报的列比年报多；
 * 取最宽的一套，窄表的行在多余列上留空，比画两列硬塞更诚实。
 */
const amountPeriods = computed(() => {
  let widest: string[] = []
  for (const item of items.value) {
    const labels = item.periods ?? []
    if (labels.length > widest.length) widest = labels
  }
  return widest
})

/** 金额列 key 形如 amount-<列序>；其它列返回 -1 */
function amountIndex(key: unknown) {
  const raw = String(key ?? '')
  if (!raw.startsWith('amount-')) return -1
  const index = Number(raw.slice(7))
  return Number.isInteger(index) ? index : -1
}

// 来源不再单列（会被右侧固定列压住），改为跟在科目名后面的小标签
const columns = computed(() => {
  const cols: Array<Record<string, unknown>> = [
    { title: '科目', key: 'label', width: 300, fixed: 'left' },
  ]
  amountPeriods.value.forEach((label, index) => {
    cols.push({ title: label, key: 'amount-' + index, width: 140, align: 'right' })
  })
  cols.push(
    { title: '自动建议', key: 'suggested', width: 140 },
    { title: '最终映射', key: 'code', width: 230 },
    { title: '操作', key: 'actions', width: 200, fixed: 'right' },
  )
  return cols
})

const accountNameMap = computed(() => {
  const map = new Map<string, string>()
  for (const a of accounts.value) map.set(a.code, a.name)
  return map
})

const accountOptions = computed(() =>
  accounts.value.map((a) => ({
    value: a.code,
    label: `${a.name}（${a.code}）`,
    aliases: a.aliases ?? [],
  })),
)

const mustPercent = computed(() =>
  summary.value.mustTotal === 0
    ? 0
    : Math.round((summary.value.mustMapped / summary.value.mustTotal) * 100),
)

const filtered = computed(() => {
  const kw = keyword.value.trim()
  return items.value.filter((item) => {
    if (kw) {
      const hit =
        item.label.includes(kw) ||
        (item.code ?? '').includes(kw) ||
        accountName(item.code ?? '').includes(kw)
      if (!hit) return false
    }
    switch (filter.value) {
      case 'unmapped':
        return item.source === 'unmapped'
      case 'auto':
        return item.source === 'auto'
      case 'decided':
        return item.source === 'confirmed' || item.source === 'manual' || item.source === 'rejected'
      default:
        return true
    }
  })
})

const pagination = computed(() => ({
  current: page.value,
  pageSize: pageSize.value,
  total: filtered.value.length,
  showSizeChanger: true,
  pageSizeOptions: ['20', '50', '100'],
  showTotal: (total: number) => `共 ${total} 行`,
}))

// 只有「自动匹配成功但尚未被人工处理」的行可以批量确认
const rowSelection = computed(() => ({
  selectedRowKeys: selected.value,
  onChange: (keys: string[]) => (selected.value = keys),
  getCheckboxProps: (record: MappingItem) => ({
    disabled: record.source !== 'auto' || !record.suggestedCode,
  }),
}))

watch(filter, () => (page.value = 1))
watch(keyword, () => (page.value = 1))
watch(
  () => props.reloadKey,
  () => load(),
)

function rowKey(record: MappingItem) {
  return `${record.statementId}#${record.sortOrder}`
}

function onTableChange(p: { current?: number; pageSize?: number }) {
  page.value = p.current ?? 1
  pageSize.value = p.pageSize ?? 20
}

function accountName(code: string) {
  return accountNameMap.value.get(code) ?? code
}

function amountText(value: number | null | undefined, unit: string | undefined) {
  if (value == null) return '—'
  const text = formatNumber(value, { decimals: 2 })
  return unit ? `${text} ${unit}` : text
}

function sourceText(source: MappingItem['source']) {
  switch (source) {
    case 'auto':
      return '自动'
    case 'confirmed':
      return '已确认'
    case 'manual':
      return '人工指定'
    case 'rejected':
      return '已否决'
    case 'section':
      return '标题行'
    default:
      return '未匹配'
  }
}

function sourceColor(source: MappingItem['source']) {
  switch (source) {
    case 'confirmed':
      return 'purple'
    case 'manual':
      return 'green'
    case 'rejected':
      return 'red'
    case 'unmapped':
      return 'orange'
    case 'section':
      return 'default'
    default:
      return 'default'
  }
}

function isOverridden(record: MappingItem) {
  return record.source === 'confirmed' || record.source === 'manual' || record.source === 'rejected'
}

/** 段落标题行是报表结构，不允许映射 */
function isSection(record: MappingItem) {
  return record.source === 'section'
}

function filterAccount(input: string, option?: { label?: string; aliases?: string[] }) {
  if (!option) return false
  const kw = input.trim()
  if (!kw) return true
  if ((option.label ?? '').includes(kw)) return true
  return (option.aliases ?? []).some((a) => a.includes(kw))
}

async function load() {
  loading.value = true
  try {
    const [list, catalog] = await Promise.all([
      mappingsApi.list(props.reportId),
      accounts.value.length ? Promise.resolve(null) : accountsApi.list(),
    ])
    items.value = list.items
    summary.value = list.summary
    if (catalog) accounts.value = catalog.accounts
  } finally {
    loading.value = false
  }
}

async function save(rows: Array<{ item: MappingItem; code: string; status: 'confirmed' | 'manual' | 'rejected' }>) {
  if (!rows.length) return
  saving.value = true
  try {
    await mappingsApi.update(
      props.reportId,
      rows.map((r) => ({
        statementId: r.item.statementId,
        sortOrder: r.item.sortOrder,
        code: r.code,
        status: r.status,
      })),
    )
    selected.value = []
    await load()
    emit('changed')
  } finally {
    saving.value = false
  }
}

function onSelect(record: MappingItem, value: string | undefined) {
  if (!value) {
    // 清空选择等价于恢复自动匹配
    onResetRow(record)
    return
  }
  save([{ item: record, code: value, status: 'manual' }])
}

function onConfirm(record: MappingItem) {
  if (!record.suggestedCode) return
  save([{ item: record, code: record.suggestedCode, status: 'confirmed' }])
}

function onReject(record: MappingItem) {
  save([{ item: record, code: '', status: 'rejected' }])
}

async function onResetRow(record: MappingItem) {
  saving.value = true
  try {
    await mappingsApi.resetRow(props.reportId, record.statementId, record.sortOrder)
    await load()
    emit('changed')
  } finally {
    saving.value = false
  }
}

async function confirmSelected() {
  const rows = items.value
    .filter((item) => selected.value.includes(rowKey(item)) && item.suggestedCode)
    .map((item) => ({ item, code: item.suggestedCode as string, status: 'confirmed' as const }))
  if (!rows.length) return
  await save(rows)
  message.success(`已确认 ${rows.length} 行`)
}

async function resetAll() {
  saving.value = true
  try {
    await mappingsApi.reset(props.reportId)
    selected.value = []
    await load()
    emit('changed')
    message.success('已恢复自动匹配')
  } finally {
    saving.value = false
  }
}

load()
</script>

<style scoped>
.summary {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
}

.coverage {
  display: flex;
  gap: 10px;
  align-items: center;
}

.coverage-label,
.coverage-value {
  color: rgba(0, 0, 0, 0.65);
  font-size: 13px;
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}

.num {
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
</style>
