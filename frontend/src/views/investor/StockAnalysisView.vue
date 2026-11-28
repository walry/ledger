<template>
  <div>
    <PageHeader :title="title" :subtitle="subtitle">
      <a-radio-group v-model:value="scope" size="small" button-style="solid" @change="reload">
        <a-radio-button value="consolidated">合并报表</a-radio-button>
        <a-radio-button value="parent">母公司</a-radio-button>
      </a-radio-group>
      <a-button size="small" :loading="loading" @click="reload">刷新</a-button>
      <router-link to="/investor/stocks">
        <a-button size="small">返回列表</a-button>
      </router-link>
    </PageHeader>

    <AsyncState
      :loading="loading"
      :error="loadError"
      :empty="!points.length"
      variant="block"
      :empty-text="emptyText"
      @retry="reload"
    >
      <template #empty>
        <a-space direction="vertical" align="center">
          <span>{{ emptyText }}</span>
          <router-link to="/investor/stocks">
            <a-button type="primary">回标的列表登记报告</a-button>
          </router-link>
        </a-space>
      </template>

      <a-space direction="vertical" size="middle" class="stack">
        <a-alert
          v-for="warning in overview?.Warnings ?? []"
          :key="warning.Code"
          type="warning"
          show-icon
          :message="warningTitle(warning.Code)"
          :description="warning.Message"
        />
        <a-alert
          v-if="points.length === 1"
          type="warning"
          show-icon
          message="目前只有一期数据，趋势至少要两期"
          description="可以再上传上一年的年报：系统会按报告期自动拼接序列，同一年的数据只保留最可靠的一份。"
        />

        <a-row :gutter="16">
          <a-col :xs="24" :lg="9">
            <a-card size="small" title="结论信号" class="full-height">
              <a-empty
                v-if="!conclusions.length"
                description="数据点不足，暂时给不出趋势/质量结论"
              />
              <div v-for="item in conclusions" :key="item.Code" class="signal">
                <a-tag :color="conclusionMeta(item.Level).color">
                  {{ conclusionMeta(item.Level).label }}
                </a-tag>
                <div class="signal-body">
                  <div>{{ item.Message }}</div>
                  <div v-if="evidenceText(item)" class="muted evidence">
                    {{ evidenceText(item) }}
                  </div>
                </div>
              </div>
            </a-card>
          </a-col>

          <a-col :xs="24" :lg="15">
            <a-card size="small" title="指标趋势" class="full-height">
              <template #extra>
                <a-select
                  v-model:value="trendCode"
                  :options="indicatorOptions"
                  size="small"
                  style="width: 190px"
                  show-search
                  option-filter-prop="label"
                />
              </template>
              <TrendChart
                :series="trendSeries"
                :axis-formatter="axisText"
                :show-values="points.length <= 6"
                empty-text="所选指标在各期都没有可计算的值"
              />
            </a-card>
          </a-col>
        </a-row>

        <a-card size="small" title="指标明细">
          <div class="muted card-hint">
            数值为空时悬停可看原因；同一个指标在不同年份可能因为科目缺失而算不出来。
          </div>
          <DataTable
            :columns="indicatorColumns"
            :data-source="indicatorRows"
            row-key="code"
            size="small"
            :pagination="false"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'name'">
                <div>{{ record.name }}</div>
                <div class="muted mono">{{ record.code }}</div>
              </template>
              <template v-else-if="String(column.key).startsWith('c')">
                <a-tooltip :title="cellOf(record, column.key).reason || undefined">
                  <span
                    :class="cellOf(record, column.key).reason ? 'missing' : 'num'"
                  >
                    {{ cellOf(record, column.key).text }}<span
                      v-if="cellOf(record, column.key).unit"
                      class="unit muted"
                    >{{ cellOf(record, column.key).unit }}</span>
                  </span>
                </a-tooltip>
              </template>
            </template>
          </DataTable>
        </a-card>

        <a-card size="small" title="同业分位">
          <a-empty
            v-if="!overview?.IndustryCode"
            description="这只股票还没有归入行业，无法与同业比较"
          >
            <router-link to="/investor/stocks">
              <a-button size="small">去列表归类</a-button>
            </router-link>
          </a-empty>
          <template v-else>
            <div class="muted card-hint">
              {{ peerPeriodText }}；分位 = (样本数 - 名次) / (样本数 - 1)，越高越靠前。
            </div>
            <a-alert
              v-if="peerError"
              type="warning"
              show-icon
              :message="peerError"
              style="margin-bottom: 12px"
            />
            <a-empty
              v-else-if="!peerRows.length"
              description="该公司没有进入任何指标的同业排名：可能缺少该期间报告，或同行样本不足 5 家"
            />
            <div v-for="row in peerRows" :key="row.code" class="peer-row">
              <div class="peer-name">{{ row.name }}</div>
              <div class="peer-value num">
                {{ row.value.text }}<span v-if="row.value.unit" class="unit muted">{{ row.value.unit }}</span>
              </div>
              <div class="peer-rank muted">
                第 {{ row.rank }} / {{ row.participants }} 名
              </div>
              <a-progress
                class="peer-bar"
                :percent="row.percent"
                :show-info="false"
                size="small"
              />
              <div class="peer-pct muted">{{ row.percentileText }}</div>
            </div>
          </template>
        </a-card>

        <a-card size="small" title="来源报告">
          <div class="muted card-hint">
            每个期间点都来自一份具体的解析结果，点开可回到报告原文核对。
          </div>
          <DataTable
            :columns="sourceColumns"
            :data-source="overview?.Sources ?? []"
            row-key="ReportID"
            size="small"
            :pagination="false"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'ReportID'">
                <router-link :to="`/reports/${record.ReportID}`" class="link">
                  {{ record.Period }} 报告
                </router-link>
              </template>
              <template v-else-if="column.key === 'ParsedAt'">
                {{ formatDateTime(record.ParsedAt) }}
              </template>
            </template>
          </DataTable>

          <template v-if="overview?.Excluded?.length">
            <a-divider orientation="left" plain>
              <span class="muted">未纳入序列的报告（{{ overview.Excluded.length }}）</span>
            </a-divider>
            <DataTable
              :columns="excludedColumns"
              :data-source="overview.Excluded"
              row-key="ReportID"
              size="small"
              :pagination="false"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'Reason'">
                  <a-tag>{{ excludeReasonText(record.Reason) }}</a-tag>
                </template>
                <template v-else-if="column.key === 'ReportName'">
                  <router-link :to="`/reports/${record.ReportID}`" class="link">
                    {{ record.ReportName || '—' }}
                  </router-link>
                </template>
                <template v-else-if="column.key === 'Detail'">
                  <span class="muted">{{ record.Detail || '—' }}</span>
                </template>
              </template>
            </DataTable>
          </template>
        </a-card>

        <NarrativePanel kind="stock" :subject="stockCode" :scope="scope" />
      </a-space>
    </AsyncState>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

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
  ConclusionDTO,
  IndicatorDefinition,
  IndicatorDistributionDTO,
  SeriesPointDTO,
  StockOverviewResult,
} from '@/types'
import { formatDateTime } from '@/utils/format'
import {
  conclusionMeta,
  excludeReasonText,
  formatIndicator,
  indicatorIndex,
  indicatorLabel,
  scopeText,
  warningTitle,
  type FormattedIndicator,
  type IndicatorIndex,
  type TrendPoint,
} from '@/utils/investor'
import { EMPTY_TEXT, formatAmountCompact, formatInteger } from '@/utils/number'

const route = useRoute()
const breadcrumb = useBreadcrumbStore()

const stockCode = computed(() => String(route.params.code ?? ''))
const scope = ref<'consolidated' | 'parent'>('consolidated')
const overview = ref<StockOverviewResult | null>(null)
const loading = ref(false)
const loadError = ref('')

const points = computed<SeriesPointDTO[]>(() => overview.value?.Points ?? [])
const conclusions = computed<ConclusionDTO[]>(() => overview.value?.Conclusions ?? [])

const title = computed(() => overview.value?.CompanyName || stockCode.value || '个股分析')
const subtitle = computed(() => {
  if (!overview.value) return stockCode.value
  const industry = overview.value.IndustryName || '未归类'
  return [overview.value.StockCode, industry, scopeText(overview.value.Scope), overview.value.Currency]
    .filter(Boolean)
    .join(' · ')
})

const emptyText = computed(() =>
  scope.value === 'parent' ? '母公司口径下还没有可用的报告' : '还没有可用于分析的报告',
)

// 指标字典：只用来取名称与单位，值本身已按定义放大过
const definitions = ref<IndicatorDefinition[]>([])
const index = computed<IndicatorIndex>(() => indicatorIndex(definitions.value))
const trendCode = ref('ROE')

/** 指标下拉：按字典顺序，只保留至少有一期算得出的指标 */
const indicatorOptions = computed(() => {
  const available = new Set<string>()
  for (const point of points.value) {
    for (const [code, value] of Object.entries(point.Indicators ?? {})) {
      if (value?.Value != null) available.add(code)
    }
  }
  const ordered = definitions.value.filter((def) => available.has(def.code))
  const known = new Set(ordered.map((def) => def.code))
  const extra = [...available]
    .filter((code) => !known.has(code))
    .sort()
    .map((code) => ({ label: code, value: code }))
  return [
    ...ordered.map((def) => ({ label: def.name, value: def.code })),
    ...extra,
  ]
})

const trendSeries = computed<TrendPoint[]>(() =>
  points.value.map((point) => {
    const raw = point.Indicators?.[trendCode.value]?.Value ?? null
    const formatted = formatIndicator(index.value, trendCode.value, raw)
    return { label: point.Label, value: raw, text: formatted.text }
  }),
)

function axisText(value: number): string {
  const formatted = formatIndicator(index.value, trendCode.value, value)
  return formatted.unit ? `${formatted.text}${formatted.unit}` : formatted.text
}

interface IndicatorCell {
  text: string
  unit: string
  /** 非空表示这一格没算出来，内容是原因 */
  reason: string
}

interface IndicatorRow {
  code: string
  name: string
  cells: Record<string, IndicatorCell>
}

const indicatorColumns = computed(() => [
  { title: '指标', key: 'name', width: COL_WIDTH.name, fixed: 'left' },
  ...points.value.map((point, i) => ({
    title: point.Label,
    key: `c${i}`,
    width: 132,
    align: 'right' as const,
    className: 'num',
  })),
])

const indicatorRows = computed<IndicatorRow[]>(() =>
  indicatorOptions.value.map((option) => {
    const cells: Record<string, IndicatorCell> = {}
    points.value.forEach((point, i) => {
      const value = point.Indicators?.[option.value]
      const formatted = formatIndicator(index.value, option.value, value?.Value ?? null)
      cells[`c${i}`] = {
        text: formatted.text,
        unit: formatted.unit,
        // 只有算不出来时才给原因；有值时不必解释
        reason: value?.Value == null ? value?.Reason || '该期没有可用的科目数据' : '',
      }
    })
    return { code: option.value, name: indicatorLabel(index.value, option.value), cells }
  }),
)

function cellOf(record: IndicatorRow, key: string | number): IndicatorCell {
  return record.cells[String(key)] ?? { text: EMPTY_TEXT, unit: '', reason: '' }
}

function evidenceText(conclusion: ConclusionDTO): string {
  if (!conclusion.Evidence?.length) return ''
  return conclusion.Evidence.map((item) => {
    const period = item.Period ? ` ${item.Period}` : ''
    if (item.Source === 'indicator') {
      const value = item.Value == null ? '' : ` ${formatIndicator(index.value, item.Code, item.Value).text}`
      return `${indicatorLabel(index.value, item.Code)}${period}${value}`
    }
    if (item.Source === 'account') {
      if (item.Value == null) return `${item.Code}${period}`
      const compact = formatAmountCompact(item.Value)
      return `${item.Code}${period} ${compact.text}${compact.unit}`
    }
    return '来源报告'
  }).join(' · ')
}

// 同业分位：复用行业横截面接口，只挑本公司上榜的指标
const peerRows = ref<
  {
    code: string
    name: string
    value: FormattedIndicator
    rank: number
    participants: number
    percent: number
    percentileText: string
  }[]
>([])
const peerError = ref('')
const peerPeriodText = ref('')
const peerLoading = ref(false)

async function loadPeer(industryCode: string) {
  peerRows.value = []
  peerError.value = ''
  peerPeriodText.value = ''
  if (!industryCode) return
  peerLoading.value = true
  try {
    const res = await investorApi.industryOverview(industryCode, { scope: scope.value })
    const section = res.CrossSection
    peerPeriodText.value = `${res.IndustryName || industryCode} · ${section.Period} · 样本 ${formatInteger(section.SampleSize)} 家`
    peerRows.value = section.Indicators
      .map((item: IndicatorDistributionDTO) => {
        const rank = item.Ranking?.find((peer) => peer.StockCode === stockCode.value)
        if (!rank) return null
        const formatted = formatIndicator(index.value, item.Code, rank.Value)
        const pct = rank.Percentile == null ? null : Math.round(rank.Percentile * 100)
        return {
          code: item.Code,
          name: indicatorLabel(index.value, item.Code),
          value: formatted,
          rank: rank.Rank,
          participants: item.Participants,
          percent: pct ?? 0,
          percentileText: pct == null ? '样本不足，无分位' : `P${pct}`,
        }
      })
      .filter((item): item is NonNullable<typeof item> => item !== null)
  } catch (e) {
    peerError.value = e instanceof Error ? e.message : '同业对比加载失败'
  } finally {
    peerLoading.value = false
  }
}

const sourceColumns = [
  { title: '期间', dataIndex: 'Period', key: 'Period', width: COL_WIDTH.period },
  { title: '报告', key: 'ReportID', width: COL_WIDTH.nameWide },
  { title: '版本', dataIndex: 'Revision', key: 'Revision', width: COL_WIDTH.version },
  { title: '解析时间', dataIndex: 'ParsedAt', key: 'ParsedAt', width: COL_WIDTH.time },
]

const excludedColumns = [
  { title: '报告', key: 'ReportName', width: COL_WIDTH.nameWide, ellipsis: true },
  { title: '期间', dataIndex: 'Period', key: 'Period', width: COL_WIDTH.period },
  { title: '原因', key: 'Reason', width: 160 },
  { title: '说明', key: 'Detail', ellipsis: true },
]

async function load() {
  if (!stockCode.value) return
  loading.value = true
  loadError.value = ''
  try {
    const res = await investorApi.stockOverview(stockCode.value, { scope: scope.value })
    overview.value = res
    breadcrumb.setLeaf(res.CompanyName || res.StockCode)
    // 默认选中的指标可能在新数据里算不出来，退回第一个可用指标
    if (!indicatorOptions.value.some((item) => item.value === trendCode.value)) {
      const prefer = indicatorOptions.value.find((item) => item.value === 'ROE')
      trendCode.value = prefer?.value ?? indicatorOptions.value[0]?.value ?? ''
    }
    await loadPeer(res.IndustryCode)
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    loading.value = false
  }
}

function reload() {
  void load()
}

watch(stockCode, () => void load())

onMounted(async () => {
  try {
    const res = await indicatorsApi.definitions()
    definitions.value = res.indicators ?? []
  } catch {
    // 指标字典只影响名称与单位，取不到时仍然能用代码展示
    definitions.value = []
  }
  await load()
})
</script>

<style scoped>
.stack {
  width: 100%;
}

.full-height {
  height: 100%;
}

.card-hint {
  margin-bottom: var(--space-3);
  font-size: var(--font-size-xs);
}

.signal {
  display: flex;
  gap: var(--space-2);
  align-items: flex-start;
  padding: var(--space-2) 0;
}

.signal + .signal {
  border-top: 1px solid var(--border-color-split);
}

.signal-body {
  flex: 1;
  min-width: 0;
}

.evidence {
  margin-top: 2px;
  font-size: var(--font-size-xs);
}

.mono {
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
}

.missing {
  color: var(--text-tertiary);
  text-decoration: underline dotted;
  cursor: help;
}

.unit {
  margin-left: 2px;
  font-size: var(--font-size-xs);
}

.peer-row {
  display: grid;
  grid-template-columns: 140px 110px 110px 1fr 64px;
  gap: var(--space-3);
  align-items: center;
  padding: var(--space-2) 0;
}

.peer-row + .peer-row {
  border-top: 1px solid var(--border-color-split);
}

.peer-name {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.peer-value,
.peer-rank,
.peer-pct {
  font-size: var(--font-size-sm);
}

.peer-bar {
  margin: 0;
}

.link {
  color: var(--text-primary);
}

.link:hover {
  color: var(--color-primary);
}

@media (max-width: 768px) {
  .peer-row {
    grid-template-columns: 1fr auto;
  }

  .peer-bar,
  .peer-pct {
    display: none;
  }
}
</style>
