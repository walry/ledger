<template>
  <div>
    <PageHeader title="行业分析" subtitle="同一期间、同一口径下的成分股横截面与排名">
      <a-radio-group v-model:value="scope" size="small" button-style="solid" @change="reload">
        <a-radio-button value="consolidated">合并报表</a-radio-button>
        <a-radio-button value="parent">母公司</a-radio-button>
      </a-radio-group>
      <a-button size="small" :loading="loading" @click="reload">刷新</a-button>
      <router-link to="/investor/stocks">
        <a-button size="small">标的列表</a-button>
      </router-link>
    </PageHeader>

    <a-card>
      <div class="filter">
        <a-space wrap>
          <a-select
            v-model:value="industryCode"
            :options="industryOptions"
            placeholder="选择行业"
            style="width: 240px"
            show-search
            option-filter-prop="label"
            @change="onIndustryChange"
          />
          <a-input
            v-model:value="periodInput"
            placeholder="报告期（留空自动选择）"
            style="width: 220px"
            allow-clear
            @press-enter="reload"
          />
          <a-button type="primary" :disabled="!industryCode" @click="reload">查询</a-button>
          <span class="muted">期间需与报告期标签完全一致，如 FY2024</span>
        </a-space>
      </div>

      <a-empty v-if="!industryCode" description="先选择一个行业：横截面对比只在同一行业、同一期间内成立" />
      <AsyncState v-else :loading="loading" :error="loadError" variant="block" @retry="reload">
        <a-space v-if="section" direction="vertical" size="middle" class="stack">
          <a-alert
            v-for="warning in section.Warnings"
            :key="warning.Code"
            type="warning"
            show-icon
            :message="warningTitle(warning.Code)"
            :description="warning.Message"
          />

          <a-descriptions bordered size="small" :column="4">
            <a-descriptions-item label="行业">{{ overview?.IndustryName || industryCode }}</a-descriptions-item>
            <a-descriptions-item label="期间">{{ section.Period || '—' }}</a-descriptions-item>
            <a-descriptions-item label="口径">{{ scopeText(overview?.Scope || scope) }}</a-descriptions-item>
            <a-descriptions-item label="样本 / 候选">
              {{ formatInteger(section.SampleSize) }} / {{ formatInteger(section.Registered) }}
            </a-descriptions-item>
          </a-descriptions>

          <template v-if="section.SampleSize === 0">
            <a-alert
              type="warning"
              show-icon
              message="该行业下还没有可用的横截面样本"
              description="候选标的都因为下列原因没能进入对比；先把它们的报告补齐或修正归类后重试。"
            />
          </template>

          <template v-else>
            <a-row :gutter="16">
              <a-col :xs="24" :lg="12">
                <a-card size="small" title="行业规模" class="full-height">
                  <div class="scale">
                    <div v-for="item in scaleItems" :key="item.label" class="scale-item">
                      <div class="muted">{{ item.label }}</div>
                      <div class="scale-value">
                        {{ item.text }}<span class="unit muted">{{ item.unit }}</span>
                      </div>
                    </div>
                  </div>
                </a-card>
              </a-col>
              <a-col :xs="24" :lg="12">
                <a-card size="small" title="行业集中度" class="full-height">
                  <div v-if="section.Concentration" class="scale">
                    <div class="scale-item">
                      <div class="muted">CR4（前四名营收占比）</div>
                      <div class="scale-value">{{ formatPercent(section.Concentration.CR4 * 100, { decimals: 2 }) }}</div>
                    </div>
                    <div class="scale-item">
                      <div class="muted">HHI（赫芬达尔指数）</div>
                      <div class="scale-value">{{ formatNumber(section.Concentration.HHI, { decimals: 4 }) }}</div>
                    </div>
                    <div class="scale-item">
                      <div class="muted">参与家数</div>
                      <div class="scale-value">{{ formatInteger(section.Concentration.Members) }}</div>
                    </div>
                  </div>
                  <a-empty
                    v-else
                    description="集中度只在年报口径、且至少 5 家成员有营收时计算"
                  />
                </a-card>
              </a-col>
            </a-row>

            <a-card size="small" title="成分股排名">
              <template #extra>
                <a-select
                  v-model:value="rankCode"
                  :options="indicatorOptions"
                  size="small"
                  style="width: 200px"
                  show-search
                  option-filter-prop="label"
                />
              </template>

              <div class="muted card-hint">
                {{ rankHint }}
              </div>

              <div v-if="rankDistribution" class="dist">
                <div class="dist-track">
                  <div class="dist-whisker" />
                  <div class="dist-box" :style="boxStyle(rankDistribution)" />
                  <div class="dist-median" :style="medianStyle(rankDistribution)" />
                </div>
                <div class="dist-axis muted">
                  <span>最小 {{ distText(rankDistribution.Min) }}</span>
                  <span>中位 {{ distText(rankDistribution.Median) }}</span>
                  <span>最大 {{ distText(rankDistribution.Max) }}</span>
                </div>
              </div>
              <a-alert
                v-else
                type="info"
                show-icon
                message="该指标的有效样本不足，未计算分位数"
                description="个体值仍然可用，见下方排名；分位数需要至少 5 家同时有该指标。"
                style="margin-bottom: 12px"
              />

              <a-empty v-if="!rankRows.length" description="该指标没有可排名的个体值" />
              <DataTable
                v-else
                :columns="rankColumns"
                :data-source="rankRows"
                row-key="StockCode"
                size="small"
                :pagination="false"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'Rank'">
                    <span class="num">{{ record.Rank }}</span>
                  </template>
                  <template v-else-if="column.key === 'StockCode'">
                    <span class="mono">{{ record.StockCode }}</span>
                  </template>
                  <template v-else-if="column.key === 'Value'">
                    <span class="num">
                      {{ formatCellOf(rankCode, record.Value) }}
                    </span>
                  </template>
                  <template v-else-if="column.key === 'Percentile'">
                    <span class="muted">
                      {{ record.Percentile == null ? '—' : `P${Math.round(record.Percentile * 100)}` }}
                    </span>
                  </template>
                </template>
              </DataTable>
            </a-card>

            <a-card size="small" title="指标分布">
              <div class="muted card-hint">
                按中位数排序；点「排名」可切换到对应指标的成分股排名。
              </div>
              <DataTable
                :columns="distributionColumns"
                :data-source="distributionRows"
                row-key="Code"
                size="small"
                :pagination="false"
              >
                <template #bodyCell="{ column, record }">
                  <template v-if="column.key === 'Code'">
                    <div>{{ record.Name }}</div>
                    <div class="muted mono">{{ record.Code }}</div>
                  </template>
                  <template v-else-if="column.key === 'Participants'">
                    <span class="num">{{ record.Participants }}</span>
                  </template>
                  <template v-else-if="column.key === 'actions'">
                    <a-button size="small" type="link" @click="rankCode = record.Code">排名</a-button>
                  </template>
                  <template v-else>
                    <span class="num">{{ formatCellOf(record.Code, record[column.key]) }}</span>
                  </template>
                </template>
              </DataTable>
            </a-card>

            <a-card size="small" title="行业趋势">
              <template #extra>
                <a-select
                  v-model:value="trendCode"
                  :options="indicatorOptions"
                  size="small"
                  style="width: 200px"
                  show-search
                  option-filter-prop="label"
                />
              </template>
              <div class="muted card-hint">{{ trendHint }}</div>
              <a-alert
                v-if="section.Trend.length < 2"
                type="warning"
                show-icon
                message="目前只有一期行业数据，趋势至少要两期"
                description="横截面的中位数按期间切片：多上传一年的年报就能看到行业整体的变化方向。"
                style="margin-bottom: 12px"
              />
              <TrendChart
                :series="trendSeries"
                :axis-formatter="trendAxisText"
                :show-values="section.Trend.length <= 6"
                empty-text="所选指标在各期都没有可计算的中位数"
              />
            </a-card>
          </template>

          <a-card v-if="section.Excluded.length" size="small" title="未进入横截面的标的">
            <div class="muted card-hint">
              每家候选标的都必须有交代：这里列出被排除的对象与原因。
            </div>
            <DataTable
              :columns="excludedColumns"
              :data-source="section.Excluded"
              row-key="StockCode"
              size="small"
              :pagination="false"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'Reason'">
                  <a-tag>{{ excludeReasonText(record.Reason) }}</a-tag>
                </template>
                <template v-else-if="column.key === 'Detail'">
                  <span class="muted">{{ record.Detail || '—' }}</span>
                </template>
              </template>
            </DataTable>
          </a-card>

          <NarrativePanel
            v-if="section.SampleSize > 0"
            kind="industry"
            :subject="industryCode"
            :scope="scope"
            :period="section.Period"
          />
        </a-space>
      </AsyncState>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'

import { indicatorsApi } from '@/api/coa'
import { investorApi } from '@/api/investor'
import AsyncState from '@/components/AsyncState.vue'
import DataTable from '@/components/DataTable.vue'
import NarrativePanel from '@/components/investor/NarrativePanel.vue'
import TrendChart from '@/components/investor/TrendChart.vue'
import PageHeader from '@/components/PageHeader.vue'
import { COL_WIDTH } from '@/design/table'
import { useBreadcrumbStore } from '@/stores/breadcrumb'
import type {
  CrossSectionDTO,
  DistributionDTO,
  IndicatorDefinition,
  IndustryDTO,
  IndustryOverviewResult,
  PeerRankDTO,
} from '@/types'
import {
  excludeReasonText,
  formatIndicator,
  indicatorIndex,
  indicatorLabel,
  scopeText,
  warningTitle,
  type IndicatorIndex,
  type TrendPoint,
} from '@/utils/investor'
import {
  formatAmountCompact,
  formatInteger,
  formatNumber,
  formatPercent,
} from '@/utils/number'

const breadcrumb = useBreadcrumbStore()

const scope = ref<'consolidated' | 'parent'>('consolidated')
const industryCode = ref<string | undefined>(undefined)
const periodInput = ref('')

const industries = ref<IndustryDTO[]>([])
const definitions = ref<IndicatorDefinition[]>([])
const index = computed<IndicatorIndex>(() => indicatorIndex(definitions.value))

const overview = ref<IndustryOverviewResult | null>(null)
const section = ref<CrossSectionDTO | null>(null)
const loading = ref(false)
const loadError = ref('')

const rankCode = ref('')
const trendCode = ref('ROE')

const industryOptions = computed(() =>
  industries.value.map((item) => ({
    label: `${item.Name}（${item.StockCount}）`,
    value: item.Code,
  })),
)

const indicatorOptions = computed(() =>
  (section.value?.Indicators ?? []).map((item) => ({
    label: indicatorLabel(index.value, item.Code),
    value: item.Code,
  })),
)

const scaleItems = computed(() => {
  const scale = section.value?.Scale
  if (!scale) return []
  return [
    { label: '营业收入合计', ...compact(scale.Revenue) },
    { label: '净利润合计', ...compact(scale.NetProfit) },
    { label: '总资产合计', ...compact(scale.TotalAssets) },
  ]
})

function compact(value: number): { text: string; unit: string } {
  const formatted = formatAmountCompact(value, { decimals: 2 })
  return { text: formatted.text, unit: formatted.unit }
}

const rankIndicator = computed(() =>
  section.value?.Indicators.find((item) => item.Code === rankCode.value),
)

const rankDistribution = computed<DistributionDTO | null>(() => rankIndicator.value?.Distribution ?? null)

const rankRows = computed<PeerRankDTO[]>(() => {
  const ranking = rankIndicator.value?.Ranking
  if (!ranking?.length) return []
  // 后端按值排序生成，但仍以名次为准：展示顺序应与「第 N 名」一致
  return [...ranking].sort((a, b) => a.Rank - b.Rank)
})

const rankColumns = [
  { title: '名次', dataIndex: 'Rank', key: 'Rank', width: 80, align: 'center' as const },
  { title: '代码', dataIndex: 'StockCode', key: 'StockCode', width: COL_WIDTH.code },
  { title: '公司', dataIndex: 'StockName', key: 'StockName', width: COL_WIDTH.company, ellipsis: true },
  { title: '数值', dataIndex: 'Value', key: 'Value', width: 140, align: 'right' as const, className: 'num' },
  { title: '分位', dataIndex: 'Percentile', key: 'Percentile', width: 90, align: 'right' as const },
]

const rankHint = computed(() => {
  const item = rankIndicator.value
  if (!item) return '选择一个指标查看排名与分布'
  const name = indicatorLabel(index.value, item.Code)
  if (item.Participants < 5) {
    return `${name}：${item.Participants} 家有效样本，不足 5 家，不计算分位数。`
  }
  return `${name}：${item.Participants} 家有效样本；名次为竞赛排名（并列同名次，下一名跳号）。`
})

const distributionColumns = [
  { title: '指标', key: 'Code', width: COL_WIDTH.name },
  { title: '有效样本', key: 'Participants', width: COL_WIDTH.count, align: 'right' as const },
  { title: '中位数', key: 'Median', width: 120, align: 'right' as const },
  { title: '均值', key: 'Mean', width: 120, align: 'right' as const },
  { title: 'P25', key: 'P25', width: 110, align: 'right' as const },
  { title: 'P75', key: 'P75', width: 110, align: 'right' as const },
  { title: '最小', key: 'Min', width: 110, align: 'right' as const },
  { title: '最大', key: 'Max', width: 110, align: 'right' as const },
  { title: '操作', key: 'actions', width: COL_WIDTH.small },
]

interface DistributionRow {
  Code: string
  Name: string
  Participants: number
  Median: number | null
  Mean: number | null
  P25: number | null
  P75: number | null
  Min: number | null
  Max: number | null
}

const distributionRows = computed<DistributionRow[]>(() => {
  const items = section.value?.Indicators ?? []
  return items
    .map((item) => ({
      Code: item.Code,
      Name: indicatorLabel(index.value, item.Code),
      Participants: item.Participants,
      Median: item.Distribution?.Median ?? null,
      Mean: item.Distribution?.Mean ?? null,
      P25: item.Distribution?.P25 ?? null,
      P75: item.Distribution?.P75 ?? null,
      Min: item.Distribution?.Min ?? null,
      Max: item.Distribution?.Max ?? null,
    }))
    .sort((a, b) => {
      // 没有分位数的指标排到最后，避免把 null 当 0 参与排序
      if (a.Median == null) return b.Median == null ? 0 : 1
      if (b.Median == null) return -1
      return b.Median - a.Median
    })
})

const excludedColumns = [
  { title: '代码', dataIndex: 'StockCode', key: 'StockCode', width: COL_WIDTH.code },
  { title: '公司', dataIndex: 'StockName', key: 'StockName', width: COL_WIDTH.company, ellipsis: true },
  { title: '原因', key: 'Reason', width: 180 },
  { title: '说明', key: 'Detail', ellipsis: true },
]

const trendSeries = computed<TrendPoint[]>(() =>
  (section.value?.Trend ?? []).map((point) => {
    const raw = point.Medians?.[trendCode.value] ?? null
    const formatted = formatIndicator(index.value, trendCode.value, raw)
    return { label: point.Label, value: raw, text: formatted.text }
  }),
)

const trendHint = computed(() => {
  const trend = section.value?.Trend ?? []
  if (!trend.length) return '暂无历史期间数据'
  const members = trend.map((point) => `${point.Label}（${point.Members} 家）`).join(' · ')
  return `各期间中位数；参与家数：${members}`
})

function trendAxisText(value: number): string {
  const formatted = formatIndicator(index.value, trendCode.value, value)
  return formatted.unit ? `${formatted.text}${formatted.unit}` : formatted.text
}

/** 指标不同单位也不同，格式化必须按各自的 code 走 */
function formatCellOf(code: string, value: number | null): string {
  if (value == null) return '—'
  const formatted = formatIndicator(index.value, code, value)
  return formatted.unit ? `${formatted.text}${formatted.unit}` : formatted.text
}

function distText(value: number): string {
  return formatCellOf(rankCode.value, value)
}

function pctOf(value: number, min: number, max: number): number {
  if (!Number.isFinite(value) || max <= min) return 50
  return Math.max(0, Math.min(100, ((value - min) / (max - min)) * 100))
}

function boxStyle(dist: DistributionDTO): Record<string, string> {
  const left = pctOf(dist.P25, dist.Min, dist.Max)
  const right = pctOf(dist.P75, dist.Min, dist.Max)
  return { left: `${left}%`, width: `${Math.max(right - left, 1)}%` }
}

function medianStyle(dist: DistributionDTO): Record<string, string> {
  return { left: `${pctOf(dist.Median, dist.Min, dist.Max)}%` }
}

/** 指标切换后保持一个有效值：新数据里可能没有原来选中的指标 */
function ensureSelections() {
  const codes = (section.value?.Indicators ?? []).map((item) => item.Code)
  if (!codes.includes(rankCode.value)) rankCode.value = codes[0] ?? ''
  if (!codes.includes(trendCode.value)) {
    trendCode.value = codes.includes('ROE') ? 'ROE' : codes[0] ?? ''
  }
}

async function load() {
  if (!industryCode.value) return
  loading.value = true
  loadError.value = ''
  try {
    const res = await investorApi.industryOverview(industryCode.value, {
      scope: scope.value,
      period: periodInput.value.trim() || undefined,
    })
    overview.value = res
    section.value = res.CrossSection
    breadcrumb.setLeaf(res.IndustryName || industryCode.value)
    ensureSelections()
  } catch (e) {
    overview.value = null
    section.value = null
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    loading.value = false
  }
}

function reload() {
  void load()
}

function onIndustryChange() {
  overview.value = null
  section.value = null
  periodInput.value = ''
  void load()
}

async function loadIndustries() {
  try {
    const res = await investorApi.listIndustries()
    industries.value = res.Industries ?? []
    // 优先落在有标的的行业上：空行业进去只会看到「没有样本」
    if (!industryCode.value) {
      const preferred = industries.value.find((item) => item.StockCount > 0) ?? industries.value[0]
      if (preferred) {
        industryCode.value = preferred.Code
        await load()
      }
    }
  } catch {
    industries.value = []
  }
}

onMounted(async () => {
  try {
    const res = await indicatorsApi.definitions()
    definitions.value = res.indicators ?? []
  } catch {
    definitions.value = []
  }
  await loadIndustries()
})
</script>

<style scoped>
.stack {
  width: 100%;
}

.filter {
  margin-bottom: var(--space-4);
}

.full-height {
  height: 100%;
}

.card-hint {
  margin-bottom: var(--space-3);
  font-size: var(--font-size-xs);
}

.scale {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-6);
}

.scale-item {
  min-width: 120px;
}

.scale-value {
  font-size: var(--font-size-xl);
  font-variant-numeric: tabular-nums;
}

.unit {
  margin-left: 2px;
  font-size: var(--font-size-xs);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
}

.dist {
  margin-bottom: var(--space-4);
}

.dist-track {
  position: relative;
  height: 28px;
  margin: var(--space-3) 0 var(--space-1);
}

.dist-whisker {
  position: absolute;
  top: 50%;
  left: 0;
  width: 100%;
  height: 1px;
  background: var(--border-color-strong);
}

.dist-box {
  position: absolute;
  top: 6px;
  height: 16px;
  background: var(--color-primary-bg);
  border: 1px solid var(--color-primary-border);
  border-radius: var(--radius-sm);
}

.dist-median {
  position: absolute;
  top: 3px;
  width: 2px;
  height: 22px;
  background: var(--color-primary);
}

.dist-axis {
  display: flex;
  justify-content: space-between;
  font-size: var(--font-size-xs);
}
</style>
