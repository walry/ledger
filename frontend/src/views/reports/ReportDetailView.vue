<template>
  <div>
    <PageHeader :title="detail?.Name || '报告详情'" :subtitle="detail?.ReportID">
      <a-button @click="goBack">返回</a-button>
      <a-button type="primary" :disabled="!detail || parseJobActive" @click="parse">
        {{ parseJobActive ? '解析中...' : '重新解析' }}
      </a-button>
    </PageHeader>

    <AsyncState :loading="loading" :error="loadError" variant="block" :rows="6" @retry="load">
      <a-tabs v-model:activeKey="activeTab">
        <a-tab-pane key="overview" tab="概览">
          <a-descriptions v-if="detail" bordered :column="2">
            <a-descriptions-item label="公司名称">{{ detail.CompanyName || '-' }}</a-descriptions-item>
            <a-descriptions-item label="股票代码">{{ detail.StockCode || '-' }}</a-descriptions-item>
            <a-descriptions-item label="报告期">{{ detail.ReportPeriod || '-' }}</a-descriptions-item>
            <a-descriptions-item label="公司信息来源">
              {{ companySourceText(detail.CompanySource) }}
            </a-descriptions-item>
            <a-descriptions-item label="状态">
              <StatusTag :status="detail.Status" />
            </a-descriptions-item>
            <a-descriptions-item label="类型">{{ detail.ContentType || '-' }}</a-descriptions-item>
            <a-descriptions-item label="文件名">{{ detail.Filename || '-' }}</a-descriptions-item>
            <a-descriptions-item label="章节数">{{ detail.SectionCount }}</a-descriptions-item>
            <a-descriptions-item label="存储路径" :span="2">
              <span class="muted">{{ detail.StoragePath || '-' }}</span>
            </a-descriptions-item>
            <a-descriptions-item label="失败原因" :span="2">
              {{ detail.FailureReason || '-' }}
            </a-descriptions-item>
          </a-descriptions>

          <!-- 解析日志挂在「解析与抽取」这一行下面：日志是某个任务的过程，
               摆成并列菜单会让人以为它是一个独立的数据视图，还得自己猜是哪次任务产生的。 -->
          <a-card
            v-if="detail && detail.Jobs?.length"
            title="处理任务"
            size="small"
            style="margin-top: 16px"
          >
            <DataTable
              :columns="jobColumns"
              :data-source="detail.Jobs"
              row-key="JobID"
              :pagination="false"
              size="small"
              :expandable="jobExpandable"
              @expand="onJobExpand"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'Kind'">{{ jobKindText(record.Kind) }}</template>
                <template v-else-if="column.key === 'Status'">
                  <StatusTag :status="record.Status" />
                </template>
                <template v-else-if="column.key === 'Attempts'">
                  {{ record.Attempts }}/{{ record.MaxAttempts }}
                </template>
                <template v-else-if="column.key === 'LastError'">
                  <span class="muted">{{ record.LastError || '-' }}</span>
                </template>
              </template>
              <template #expandedRowRender="{ record }">
                <ReportTracePanel
                  v-if="record.Kind === 'parse'"
                  :report-id="id"
                  :reload-key="reloadKey"
                  :active="anyJobActive"
                />
              </template>
            </DataTable>
          </a-card>
        </a-tab-pane>

        <a-tab-pane key="statements" tab="三大报表">
          <a-empty v-if="!detail?.Statements?.length" description="暂无结构化报表" />
          <a-tabs v-else v-model:activeKey="statementTab">
            <a-tab-pane
              v-for="statement in detail.Statements"
              :key="statement.StatementID"
              :tab="statement.Title"
            >
              <StatementTable
                :statement="statement"
                :report-id="id"
                :locate-sort-order="locateSortOrder(statement.StatementID)"
                :locate-key="locateKey"
                @changed="onStatementChanged"
              />
            </a-tab-pane>
          </a-tabs>
        </a-tab-pane>

        <a-tab-pane key="mapping" tab="科目映射">
          <ReportMappingPanel
            :report-id="id"
            :reload-key="reloadKey"
            @changed="mappingVersion += 1"
          />
        </a-tab-pane>

        <a-tab-pane key="indicators" tab="指标分析">
          <ReportIndicatorPanel
            :report-id="id"
            :reload-key="reloadKey + mappingVersion"
            @locate="onLocate"
          />
        </a-tab-pane>

        <a-tab-pane key="notes" tab="附注">
          <a-empty v-if="!detail?.Notes?.length" description="暂无附注" />
          <a-collapse v-else>
            <a-collapse-panel
              v-for="note in detail.Notes"
              :key="note.NoteID"
              :header="noteTitle(note)"
            >
              <div class="pre-wrap">{{ note.Content || '-' }}</div>
            </a-collapse-panel>
          </a-collapse>
        </a-tab-pane>

        <a-tab-pane key="sections" tab="章节">
          <DataTable
            :columns="columns"
            :data-source="detail?.Sections ?? []"
            row-key="ID"
            :pagination="{ pageSize: 20 }"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'Content'">
                <div class="pre-wrap">{{ record.Content }}</div>
              </template>
            </template>
          </DataTable>
        </a-tab-pane>
      </a-tabs>
    </AsyncState>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { reportsApi } from '@/api/reports'
import { subscribeReportEvents } from '@/api/sse'
import AsyncState from '@/components/AsyncState.vue'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatementTable from '@/components/StatementTable.vue'
import StatusTag from '@/components/StatusTag.vue'
import ReportIndicatorPanel from '@/components/report/ReportIndicatorPanel.vue'
import ReportMappingPanel from '@/components/report/ReportMappingPanel.vue'
import ReportTracePanel from '@/components/report/ReportTracePanel.vue'
import { COL_WIDTH } from '@/design/table'
import { useBreadcrumbStore } from '@/stores/breadcrumb'
import type { ReportDetail, ReportJob } from '@/types'

const route = useRoute()
const router = useRouter()
const id = route.params.id as string

// Tab 写进 URL：既方便分享「直接打开映射页」，也让刷新后停在原处。
// 解析日志已并入「概览」的任务表，不再是并列 tab；老的 ?tab=trace 链接落到概览并展开日志行。
const TAB_KEYS = ['overview', 'statements', 'mapping', 'indicators', 'notes', 'sections']
const legacyTraceLink = route.query.tab === 'trace'
const initialTab = TAB_KEYS.includes(String(route.query.tab)) ? String(route.query.tab) : 'overview'
const activeTab = ref(initialTab)
watch(activeTab, (tab) => {
  if (route.query.tab === tab) return
  router.replace({ query: { ...route.query, tab } })
})
/** 解析任务结束后 +1，让映射与指标面板重新拉数据 */
const reloadKey = ref(0)
/** 映射被修改后 +1，指标需要按新映射重算 */
const mappingVersion = ref(0)
/** 三大报表内嵌 tabs 的激活项（指标下钻定位时切换到对应报表） */
const statementTab = ref('')
/** 指标下钻定位目标；key 用于重复定位同一行时重新触发高亮 */
const locateTarget = ref<{ statementId: string; sortOrder: number } | null>(null)
const locateKey = ref(0)

const columns = [
  { title: '序号', dataIndex: 'Order', key: 'Order', width: 80, align: 'right', className: 'num' },
  { title: '类型', dataIndex: 'Type', key: 'Type', width: 120 },
  { title: '标题', dataIndex: 'Title', key: 'Title', width: 240, ellipsis: true },
  { title: '内容', dataIndex: 'Content', key: 'Content' },
]

const jobColumns = [
  { title: '任务', dataIndex: 'Kind', key: 'Kind', width: 140 },
  { title: '状态', dataIndex: 'Status', key: 'Status', width: COL_WIDTH.status },
  { title: '尝试', dataIndex: 'Attempts', key: 'Attempts', width: 100, align: 'center', className: 'num' },
  { title: '错误', dataIndex: 'LastError', key: 'LastError' },
]

/** 已展开的任务行：只有「解析与抽取」可展开，展开内容就是它的解析日志 */
const expandedJobKeys = ref<string[]>([])
/** 进入页面时自动展开过一次就不再抢：用户手动收起的行不该被轮询重新弹开 */
const traceAutoExpanded = ref(false)

const jobExpandable = computed(() => ({
  expandedRowKeys: expandedJobKeys.value,
  rowExpandable: (record: ReportJob) => record.Kind === 'parse',
}))

function onJobExpand(expanded: boolean, record: ReportJob) {
  if (!expanded) {
    expandedJobKeys.value = expandedJobKeys.value.filter((key) => key !== record.JobID)
    return
  }
  // 受控展开：事件重复触发时不能把同一个 key 塞两次，否则收起时要删两遍才消失
  if (!expandedJobKeys.value.includes(record.JobID)) {
    expandedJobKeys.value = [...expandedJobKeys.value, record.JobID]
  }
}

/** 展开最近一次「解析与抽取」，让日志直接可见（而不是让人先发现有个可点的加号） */
function expandParseJob() {
  const job = (detail.value?.Jobs ?? []).find((job) => job.Kind === 'parse')
  if (!job) return
  if (!expandedJobKeys.value.includes(job.JobID)) {
    expandedJobKeys.value = [...expandedJobKeys.value, job.JobID]
  }
}

const detail = ref<ReportDetail | null>(null)
const loading = ref(false)
const loadError = ref('')
// 面包屑末级显示报告真实名称，而不是「报告详情」
const breadcrumb = useBreadcrumbStore()
watch(
  detail,
  (d) => breadcrumb.setLeaf(d?.Name ?? ''),
  { immediate: true },
)
onUnmounted(() => breadcrumb.clear())
let pollTimer: number | undefined
let hadActiveJob = false
let pollCount = 0
// 3s 一次，最多约 20 分钟；任务卡住时避免页面无限轮询。
const maxPolls = 400

const parseJobActive = computed(() =>
  (detail.value?.Jobs ?? []).some(
    (job) => job.Kind === 'parse' && (job.Status === 'queued' || job.Status === 'running'),
  ),
)

const anyJobActive = computed(() =>
  (detail.value?.Jobs ?? []).some((job) => job.Status === 'queued' || job.Status === 'running'),
)

/**
 * 加载报告详情。
 *
 * silent = true 用于后台轮询：不进入 loading 态，
 * 否则解析过程中页面会被骨架屏每 3 秒替换一次。
 */
async function load(silent = false) {
  if (!silent) loading.value = true
  loadError.value = ''
  try {
    detail.value = await reportsApi.get(id)
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    if (!silent) loading.value = false
  }
  // 解析/索引任务从「进行中」变为「已结束」时，下游面板需要重新取数
  if (hadActiveJob && !anyJobActive.value) {
    reloadKey.value += 1
  }
  hadActiveJob = anyJobActive.value
  // 首次进页面：任务在跑，或从老的「解析日志」链接过来，都要把日志行摊开
  if (!traceAutoExpanded.value && (anyJobActive.value || legacyTraceLink)) {
    traceAutoExpanded.value = true
    expandParseJob()
  }
  schedulePoll()
}

function schedulePoll() {
  if (pollTimer) {
    window.clearTimeout(pollTimer)
    pollTimer = undefined
  }
  if (!anyJobActive.value) {
    pollCount = 0
    return
  }
  // SSE 可用时无需轮询，仅在事件流不可用时兜底
  if (!sseDown.value) return
  if (pollCount >= maxPolls) return
  pollCount += 1
  pollTimer = window.setTimeout(() => void load(true), 3000)
}

async function parse() {
  await reportsApi.parse(id)
  message.success('已提交解析任务，完成后会自动刷新')
  // 停在概览并展开任务行，处理过程就在下面实时滚动
  activeTab.value = 'overview'
  await load()
  expandParseJob()
}

/** 人工校对某报表行后：刷新详情并触发指标按新值重算 */
function onStatementChanged() {
  mappingVersion.value += 1
  load()
}

/** 指标下钻定位：跳到三大报表对应行并高亮 */
function onLocate(target: { statementId: string; sortOrder: number; label: string }) {
  locateTarget.value = { statementId: target.statementId, sortOrder: target.sortOrder }
  locateKey.value += 1
  statementTab.value = target.statementId
  activeTab.value = 'statements'
}

function locateSortOrder(statementId: string): number | null {
  if (!locateTarget.value || locateTarget.value.statementId !== statementId) return null
  return locateTarget.value.sortOrder
}

function goBack() {
  router.push('/reports')
}

function companySourceText(source: string) {
  switch (source) {
    case 'user':
      return '用户填写'
    case 'extracted':
      return '报告提取'
    case 'user+extracted':
      return '用户填写 + 报告提取'
    default:
      return '-'
  }
}

function noteTitle(note: { NoteNo: string; Title: string }) {
  return [note.NoteNo, note.Title].filter(Boolean).join(' ') || '附注'
}

function jobKindText(kind: string) {
  return kind === 'parse' ? '解析与抽取' : kind === 'index' ? '向量化' : kind
}

// SSE 事件流：服务端推送本报告的解析/向量化状态，优先于轮询
const sseDown = ref(false)
let eventSub: { close: () => void } | null = null

function startEventStream() {
  eventSub = subscribeReportEvents({
    onOpen: () => {
      sseDown.value = false
    },
    onEvent: (e) => {
      if (e.reportId && e.reportId !== id) return
      void load(true)
    },
    onError: () => {
      // 事件流不可用：退回轮询
      sseDown.value = true
      schedulePoll()
    },
  })
}

onMounted(() => {
  void load()
  startEventStream()
})
onUnmounted(() => {
  if (pollTimer) window.clearTimeout(pollTimer)
  eventSub?.close()
})
</script>
