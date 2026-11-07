<template>
  <div class="indicator-panel">
    <a-spin :spinning="loading">
      <div class="toolbar">
        <a-radio-group v-model:value="scope" size="small" button-style="solid">
          <a-radio-button value="consolidated">合并报表</a-radio-button>
          <a-radio-button value="parent">母公司报表</a-radio-button>
        </a-radio-group>
        <a-checkbox v-model:checked="onlyWithValue">只看算得出来的</a-checkbox>
        <span v-if="result?.period" class="muted">报告期间：{{ result.period }}</span>
        <a-tooltip title="导出指标、勾稽校验与科目映射三张表">
          <a-button size="small" :loading="exporting" @click="exportExcel">导出 Excel</a-button>
        </a-tooltip>
      </div>

      <a-alert
        v-if="result?.warnings?.length"
        type="info"
        show-icon
        :message="result.warnings.join('；')"
        style="margin-bottom: 12px"
      />

      <!-- 勾稽校验：不通过时先说清楚，再谈指标 -->
      <div v-if="checks.length" class="checks">
        <a-alert
          :type="alertType"
          show-icon
          :message="alertMessage"
          style="margin-bottom: 8px"
        />
        <div class="check-list">
          <a-tag v-for="check in checks" :key="check.code" :color="checkColor(check.status)">
            {{ check.code }} {{ check.name }}
            <template v-if="check.status === 'fail' && check.diff != null">
              （差 {{ formatNumber(check.diff, { decimals: 2 }) }}）
            </template>
          </a-tag>
        </div>
        <div v-if="skippedChecks.length" class="muted hint">
          {{ skippedChecks.map((c) => `${c.code}：${c.detail}`).join('；') }}
        </div>
      </div>

      <div class="coverage">
        <span class="muted">强制科目映射 {{ result?.coverage.mustMapped ?? 0 }} / {{ result?.coverage.mustTotal ?? 0 }}</span>
        <a-progress
          :percent="coveragePercent"
          :status="coveragePercent === 100 ? 'success' : 'active'"
          :stroke-width="6"
          style="width: 200px"
        />
        <span v-if="result?.coverage.missingMust?.length" class="muted">
          缺：{{ result.coverage.missingMust.map(accountName).join('、') }}
        </span>
      </div>

      <a-empty v-if="!loading && !visibleGroups.length" description="暂无可展示的指标" />

      <div v-for="group in visibleGroups" :key="group.category" class="group">
        <div class="group-title">{{ group.category }}</div>
        <div class="cards">
          <div
            v-for="item in group.items"
            :key="item.code"
            class="card"
            :class="{ empty: item.status !== 'ok' }"
            role="button"
            tabindex="0"
            @click="openDetail(item)"
            @keydown.enter="openDetail(item)"
          >
            <div class="card-name">{{ item.name }}</div>
            <div class="card-value">
              <template v-if="item.status === 'ok' && item.value != null">
                {{ display(item).text }}<span class="unit">{{ display(item).unit }}</span>
              </template>
              <template v-else>—</template>
            </div>
            <div class="card-reason">
              {{ item.status === 'ok' ? (item.basis === 'ending' ? '按期末值计算' : '') : reasonText(item) }}
            </div>
          </div>
        </div>
      </div>
    </a-spin>

    <a-modal v-model:open="detailOpen" :title="active?.name" :footer="null" width="620px">
      <template v-if="active">
        <a-descriptions :column="1" size="small" bordered>
          <a-descriptions-item label="编码">{{ active.code }}</a-descriptions-item>
          <a-descriptions-item label="结果">
            <template v-if="active.status === 'ok' && active.value != null">
              {{ formatValue(active) }} {{ active.unit }}
            </template>
            <template v-else>—（{{ reasonText(active) }}）</template>
          </a-descriptions-item>
          <a-descriptions-item label="表达式">
            <code class="expr">{{ active.expression }}</code>
          </a-descriptions-item>
          <a-descriptions-item v-if="active.note" label="口径说明">{{ active.note }}</a-descriptions-item>
          <a-descriptions-item v-if="active.missing?.length" label="缺失科目">
            {{ active.missing.map(accountName).join('、') }}
          </a-descriptions-item>
        </a-descriptions>

        <div v-if="active.operands?.length" class="operands">
          <div class="operands-title">计算过程（引用科目）</div>
          <div
            v-for="op in active.operands"
            :key="`${op.code}-${op.phase}`"
            class="operand"
          >
            <span class="op-name">{{ op.name || op.code }}</span>
            <span class="op-code muted">{{ op.code }}</span>
            <span class="op-phase">{{ phaseText(op.phase) }}</span>
            <span class="op-value">{{ formatOperand(op) }}</span>
            <a-button
              v-if="op.statementId && op.sortOrder != null"
              type="link"
              size="small"
              @click="locate(op)"
            >
              定位
            </a-button>
          </div>
        </div>
      </template>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'

import { accountsApi, indicatorsApi } from '@/api/coa'
import type {
  AccountOption,
  CheckResult,
  IndicatorComputeResult,
  IndicatorOperand,
  IndicatorResult,
} from '@/types'
import { formatAmountCompact, formatNumber } from '@/utils/number'

const props = defineProps<{ reportId: string; reloadKey?: number }>()

const emit = defineEmits<{
  (e: 'locate', target: { statementId: string; sortOrder: number; label: string }): void
}>()

const loading = ref(false)
const result = ref<IndicatorComputeResult | null>(null)
const accounts = ref<AccountOption[]>([])
const scope = ref<'consolidated' | 'parent'>('consolidated')
const onlyWithValue = ref(false)
const exporting = ref(false)
const detailOpen = ref(false)
const active = ref<IndicatorResult | null>(null)

const CATEGORY_ORDER = ['成长性', '盈利能力', '营运效率', '偿债能力', '现金流质量', '结构', '每股']

const checks = computed<CheckResult[]>(() => result.value?.checks ?? [])
const failedChecks = computed(() => checks.value.filter((c) => c.status === 'fail'))
const skippedChecks = computed(() => checks.value.filter((c) => c.status === 'skipped'))

const alertType = computed(() => (failedChecks.value.length ? 'error' : 'success'))
const alertMessage = computed(() => {
  if (failedChecks.value.length) {
    return `勾稽校验未通过（${failedChecks.value.map((c) => c.code).join('、')}），该报告的指标暂不可信`
  }
  return '勾稽校验通过'
})

const coveragePercent = computed(() => {
  const c = result.value?.coverage
  if (!c || c.mustTotal === 0) return 0
  return Math.round((c.mustMapped / c.mustTotal) * 100)
})

const accountNameMap = computed(() => {
  const map = new Map<string, string>()
  for (const a of accounts.value) map.set(a.code, a.name)
  return map
})

const visibleGroups = computed(() => {
  const indicators = result.value?.indicators ?? []
  const filtered = onlyWithValue.value ? indicators.filter((i) => i.status === 'ok') : indicators
  const groups = new Map<string, IndicatorResult[]>()
  for (const item of filtered) {
    const list = groups.get(item.category) ?? []
    list.push(item)
    groups.set(item.category, list)
  }
  return [...groups.entries()]
    .sort((a, b) => order(a[0]) - order(b[0]))
    .map(([category, items]) => ({ category, items }))
})

function order(category: string) {
  const index = CATEGORY_ORDER.indexOf(category)
  return index === -1 ? CATEGORY_ORDER.length : index
}

function accountName(code: string) {
  return accountNameMap.value.get(code) ?? code
}

function checkColor(status: CheckResult['status']) {
  return status === 'pass' ? 'green' : status === 'fail' ? 'red' : 'default'
}

function formatValue(item: IndicatorResult) {
  return formatNumber(item.value, { decimals: item.decimals })
}

/**
 * 金额类指标按量级自动换单位。
 *
 * EBITDA 动辄上百亿，写全「7,270,000,000.00 元」既占地方又难读，
 * 分析师习惯的读法是「72.70 亿元」。比率类指标不缩放。
 */
function display(item: IndicatorResult): { text: string; unit: string } {
  if (item.value == null) return { text: '—', unit: '' }
  if (item.unit !== '元') {
    return { text: formatValue(item), unit: item.unit }
  }
  return formatAmountCompact(item.value, { decimals: 2 })
}

function reasonText(item: IndicatorResult) {
  switch (item.reason) {
    case 'missing_account':
      return '缺少科目'
    case 'div_zero':
      return '分母为 0'
    case 'no_prior':
      return '缺少上期数'
    case 'negative_base':
      return '基期为负'
    case 'opening_missing':
      return '期初缺失'
    case 'insufficient_history':
      return '历史期数不足'
    default:
      return '无法计算'
  }
}

function openDetail(item: IndicatorResult) {
  active.value = item
  detailOpen.value = true
}

function phaseText(phase?: string) {
  return phase === 'opening' ? '期初' : '本期'
}

function formatOperand(op: IndicatorOperand) {
  return formatNumber(op.value, { decimals: 2 })
}

function locate(op: IndicatorOperand) {
  if (!op.statementId || op.sortOrder == null) return
  emit('locate', {
    statementId: op.statementId,
    sortOrder: op.sortOrder,
    label: op.label || op.name || op.code,
  })
  detailOpen.value = false
}

async function exportExcel() {
  exporting.value = true
  try {
    const blob = await indicatorsApi.exportExcel(props.reportId, scope.value)
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = url
    link.download = `指标分析-${result.value?.period || 'report'}.xlsx`
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(url)
  } finally {
    exporting.value = false
  }
}

async function load() {
  loading.value = true
  try {
    const [compute, catalog] = await Promise.all([
      indicatorsApi.compute(props.reportId, { scope: scope.value }),
      accounts.value.length ? Promise.resolve(null) : accountsApi.list(),
    ])
    result.value = compute
    if (catalog) accounts.value = catalog.accounts
  } finally {
    loading.value = false
  }
}

watch(scope, load)
watch(
  () => props.reloadKey,
  () => load(),
)

load()
</script>

<style scoped>
.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin-bottom: 12px;
}

.checks {
  margin-bottom: 16px;
  padding: 12px;
  background: #fafafa;
  border-radius: 8px;
}

.check-list {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.hint {
  margin-top: 8px;
  font-size: 12px;
}

.coverage {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin-bottom: 16px;
  font-size: 13px;
}

.group {
  margin-bottom: 20px;
}

.group-title {
  margin-bottom: 8px;
  color: rgba(0, 0, 0, 0.65);
  font-weight: 600;
}

.cards {
  display: grid;
  gap: 12px;
  grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
}

.card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 12px 14px;
  border: 1px solid #f0f0f0;
  border-radius: 10px;
  cursor: pointer;
  transition: border-color 0.2s, box-shadow 0.2s;
}

.card:hover {
  border-color: #91caff;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.06);
}

.card.empty {
  background: #fafafa;
}

.card-name {
  color: rgba(0, 0, 0, 0.55);
  font-size: 13px;
}

.card-value {
  color: rgba(0, 0, 0, 0.88);
  font-size: 22px;
  font-variant-numeric: tabular-nums;
  font-weight: 600;
}

.card-value .unit {
  margin-left: 4px;
  color: rgba(0, 0, 0, 0.45);
  font-size: 12px;
  font-weight: 400;
}

.card-reason {
  min-height: 16px;
  color: rgba(0, 0, 0, 0.35);
  font-size: 12px;
}

.expr {
  padding: 2px 6px;
  background: #f5f5f5;
  border-radius: 4px;
  font-size: 12px;
  word-break: break-all;
}

.operands {
  margin-top: 16px;
}

.operands-title {
  margin-bottom: 8px;
  color: rgba(0, 0, 0, 0.65);
  font-size: 13px;
  font-weight: 600;
}

.operand {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 0;
  border-bottom: 1px dashed #f0f0f0;
  font-size: 13px;
}

.operand:last-child {
  border-bottom: none;
}

.op-name {
  color: rgba(0, 0, 0, 0.85);
}

.op-code {
  font-size: 12px;
}

.op-phase {
  padding: 0 6px;
  color: rgba(0, 0, 0, 0.55);
  background: #fafafa;
  border-radius: 4px;
  font-size: 12px;
}

.op-value {
  margin-left: auto;
  font-variant-numeric: tabular-nums;
  font-weight: 500;
}
</style>
