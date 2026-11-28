<template>
  <div>
    <PageHeader title="企业报告" subtitle="按企业查询报告：支持公司名称与股票代码检索">
      <a-button type="primary" @click="openUpload">
        <template #icon><UploadOutlined /></template>
        上传报告
      </a-button>
    </PageHeader>

    <a-card>
      <div class="filter">
        <a-space wrap>
          <a-input
            v-model:value="keywordInput"
            placeholder="公司名称 / 股票代码"
            style="width: 220px"
            allow-clear
            @press-enter="onSearch"
          />
          <a-button type="primary" @click="onSearch">查询企业</a-button>
          <a-button v-if="query.keyword" @click="onReset">重置</a-button>
          <span v-if="query.keyword" class="muted">正在筛选：{{ query.keyword }}</span>
          <a-button @click="onManualRefresh">
            <template #icon><SyncOutlined :spin="hasActive" /></template>
            刷新
          </a-button>
          <span v-if="hasActive && !sseDown && !autoRefreshStopped" class="muted">
            有报告正在解析，状态实时推送更新
          </span>
          <span v-else-if="hasActive && sseDown && !autoRefreshStopped" class="muted">
            实时推送不可用，列表每 3 秒刷新
          </span>
          <span v-else-if="autoRefreshStopped" class="muted">
            自动刷新已停止，可点击「刷新」继续查看状态
          </span>
        </a-space>
      </div>

      <AsyncState
        :loading="loading"
        :error="loadError"
        :empty="!rows.length"
        variant="table"
        :empty-text="query.keyword ? '没有匹配的企业报告' : '还没有上传报告'"
        @retry="load"
      >
        <DataTable
          :columns="columns"
          :data-source="rows"
          :pagination="pagination"
          row-key="ReportID"
          @change="onTableChange"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'Company'">
              <a class="company-link" @click="filterByCompany(record)">
                {{ record.CompanyName || '-' }}
              </a>
              <div v-if="record.StockCode" class="muted" style="font-size: 12px">
                {{ record.StockCode }}
              </div>
            </template>
            <template v-else-if="column.key === 'Status'">
              <StatusTag :status="record.Status" />
            </template>
            <template v-else-if="column.key === 'actions'">
              <a-space>
                <router-link :to="`/reports/${record.ReportID}`">
                  <a-button size="small">详情</a-button>
                </router-link>
                <a-button
                  v-if="record.Status === 'parsing'"
                  size="small"
                  @click="openProgress(record.ReportID)"
                >
                  进度
                </a-button>
                <a-button
                  v-else
                  size="small"
                  type="primary"
                  :loading="parsingId === record.ReportID"
                  @click="parse(record)"
                >
                  {{ record.Status === 'parsed' ? '重新解析' : '解析' }}
                </a-button>
                <a-popconfirm
                  title="删除该报告？三表、附注、向量内容与文件会一并删除，不可恢复。"
                  ok-text="删除"
                  cancel-text="取消"
                  @confirm="remove(record)"
                >
                  <a-button size="small" danger :loading="deletingId === record.ReportID">
                    删除
                  </a-button>
                </a-popconfirm>
              </a-space>
            </template>
          </template>
        </DataTable>
      </AsyncState>
    </a-card>

    <a-modal
      v-model:open="progressOpen"
      :title="progressReport ? `解析进度 · ${progressReport.Name}` : '解析进度'"
      :footer="null"
      width="760px"
      @cancel="closeProgress"
    >
      <a-spin :spinning="progressLoading && !progressReport">
        <template v-if="progressReport">
          <a-alert
            v-if="progressReport.Status === 'failed'"
            type="error"
            show-icon
            :message="progressReport.FailureReason || '解析失败'"
            style="margin-bottom: 16px"
          />
          <a-alert
            v-else-if="progressCapped"
            type="warning"
            show-icon
            message="解析任务仍在后台执行，已停止自动刷新，可稍后重新打开查看"
            style="margin-bottom: 16px"
          />
          <a-alert
            v-else-if="parseActive"
            type="info"
            show-icon
            message="解析任务进行中，进度会自动刷新"
            style="margin-bottom: 16px"
          />
          <a-alert
            v-else-if="indexActive"
            type="info"
            show-icon
            message="解析已完成，正在后台向量化（索引），可先查看解析结果"
            style="margin-bottom: 16px"
          />
          <a-alert
            v-else-if="progressReport.Status === 'parsed'"
            type="success"
            show-icon
            message="解析完成，可查看解析结果"
            style="margin-bottom: 16px"
          />

          <a-descriptions bordered size="small" :column="2">
            <a-descriptions-item label="状态">
              <StatusTag :status="progressReport.Status" />
            </a-descriptions-item>
            <a-descriptions-item label="章节数">
              {{ progressReport.SectionCount }}
            </a-descriptions-item>
            <a-descriptions-item label="结构化报表">
              {{ progressReport.Statements?.length ?? 0 }} 张
            </a-descriptions-item>
            <a-descriptions-item label="附注">
              {{ progressReport.Notes?.length ?? 0 }} 条
            </a-descriptions-item>
            <a-descriptions-item
              v-if="progressReport.FailureReason"
              label="失败原因"
              :span="2"
            >
              {{ progressReport.FailureReason }}
            </a-descriptions-item>
          </a-descriptions>

          <DataTable
            v-if="progressReport.Jobs?.length"
            :columns="jobColumns"
            :data-source="progressReport.Jobs"
            row-key="JobID"
            :pagination="false"
            size="small"
            style="margin-top: 16px"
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
          </DataTable>

          <a-space style="margin-top: 16px">
            <a-button
              v-if="progressReport.Status === 'parsed'"
              type="primary"
              @click="goDetail('statements')"
            >
              查看解析结果
            </a-button>
            <a-button v-if="progressReport.Status === 'parsed'" @click="goDetail('sections')">
              查看章节
            </a-button>
            <a-button @click="closeProgress">关闭</a-button>
          </a-space>
        </template>
      </a-spin>
    </a-modal>

    <a-modal v-model:open="uploadOpen" title="上传报告" :confirm-loading="uploading" @ok="submitUpload">
      <a-form layout="vertical">
        <a-form-item label="文件">
          <a-upload :before-upload="beforeUpload" :max-count="1">
            <a-button>
              <template #icon><UploadOutlined /></template>
              选择文件
            </a-button>
          </a-upload>
          <div v-if="uploadFile" class="muted" style="margin-top: 8px">{{ uploadFile.name }}</div>
        </a-form-item>
        <a-form-item label="报告名称（可选）">
          <a-input v-model:value="uploadName" placeholder="默认使用文件名" />
        </a-form-item>
        <a-row :gutter="16">
          <a-col :span="12">
            <a-form-item label="股票代码（可选）">
              <a-input v-model:value="uploadStockCode" placeholder="如 600519" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="报告期（可选）">
              <a-input v-model:value="uploadPeriod" placeholder="如 2024-12-31 或 2024年度" />
            </a-form-item>
          </a-col>
        </a-row>
        <a-form-item label="公司名称（可选）">
          <a-input v-model:value="uploadCompanyName" placeholder="如 贵州茅台酒股份有限公司" />
        </a-form-item>
        <div class="muted" style="font-size: 12px">
          未填写的公司信息会在解析完成后从报告中自动识别并补齐。
        </div>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { SyncOutlined, UploadOutlined } from '@ant-design/icons-vue'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'

import { reportsApi } from '@/api/reports'
import { subscribeReportEvents } from '@/api/sse'
import AsyncState from '@/components/AsyncState.vue'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatusTag from '@/components/StatusTag.vue'
import { COL_WIDTH, tablePagination } from '@/design/table'
import type { ReportDetail, ReportSummary } from '@/types'

const router = useRouter()

const columns = [
  { title: '名称', dataIndex: 'Name', key: 'Name', width: COL_WIDTH.nameWide, ellipsis: true },
  { title: '公司', key: 'Company', width: COL_WIDTH.company },
  { title: '报告期', dataIndex: 'ReportPeriod', key: 'ReportPeriod', width: COL_WIDTH.period },
  { title: '状态', dataIndex: 'Status', key: 'Status', width: COL_WIDTH.status },
  {
    title: '章节数',
    dataIndex: 'SectionCount',
    key: 'SectionCount',
    width: COL_WIDTH.count,
    align: 'right',
    className: 'num',
  },
  { title: '操作', key: 'actions', width: COL_WIDTH.actionsWide },
]

const jobColumns = [
  { title: '任务', dataIndex: 'Kind', key: 'Kind', width: 140 },
  { title: '状态', dataIndex: 'Status', key: 'Status', width: 110 },
  { title: '尝试', dataIndex: 'Attempts', key: 'Attempts', width: 90 },
  { title: '错误', dataIndex: 'LastError', key: 'LastError' },
]

const rows = ref<ReportSummary[]>([])
const loading = ref(false)
const loadError = ref('')
const total = ref(0)
/** keyword 是企业检索关键字：公司名称或股票代码 */
const query = reactive({ offset: 0, limit: 10, keyword: '' })
const keywordInput = ref('')

const pagination = computed(() =>
  tablePagination(total.value, Math.floor(query.offset / query.limit) + 1, query.limit),
)

/**
 * 加载报告列表。
 *
 * silent = true 用于后台自动刷新：不进入 loading 态，
 * 避免解析中的表格被骨架屏反复替换。
 */
async function load(silent = false) {
  if (!silent) loading.value = true
  loadError.value = ''
  try {
    const res = await reportsApi.list({
      offset: query.offset,
      limit: query.limit,
      keyword: query.keyword || undefined,
    })
    rows.value = res.Reports ?? []
    total.value = res.Total ?? 0
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    if (!silent) loading.value = false
  }
}

/** 处于中间态（待解析 / 解析中）的报告需要持续跟进状态 */
const hasActive = computed(() =>
  rows.value.some((r) => r.Status === 'uploaded' || r.Status === 'parsing'),
)

// 解析中的报告自动刷新状态，避免用户手动刷新整个页面
const AUTO_REFRESH_MS = 3000
// 与详情页一致的兜底：约 20 分钟后停止自动刷新，避免异常任务无限轮询
const MAX_AUTO_REFRESH = 400
let refreshTimer: number | undefined
let refreshCount = 0
const autoRefreshStopped = ref(false)

function scheduleAutoRefresh() {
  if (refreshTimer || autoRefreshStopped.value || !hasActive.value) return
  refreshTimer = window.setTimeout(async () => {
    refreshTimer = undefined
    if (!hasActive.value) return
    if (refreshCount >= MAX_AUTO_REFRESH) {
      autoRefreshStopped.value = true
      return
    }
    refreshCount += 1
    await load(true)
    scheduleAutoRefresh()
  }, AUTO_REFRESH_MS)
}

function stopAutoRefresh() {
  if (refreshTimer) {
    window.clearTimeout(refreshTimer)
    refreshTimer = undefined
  }
}

// SSE 事件流：服务端推送任务状态变更，优先于轮询
const sseDown = ref(false)
let eventSub: { close: () => void } | null = null

function startEventStream() {
  eventSub = subscribeReportEvents({
    onOpen: () => {
      sseDown.value = false
      stopAutoRefresh()
    },
    onEvent: () => {
      // 任何任务状态变化都静默刷新列表
      void load(true)
    },
    onError: () => {
      // 事件流不可用：退回轮询，保证解析状态仍能跟进
      sseDown.value = true
      if (hasActive.value) scheduleAutoRefresh()
    },
  })
}

watch(hasActive, (active) => {
  if (active) {
    // 新一轮解析开始，重置计数与停止标记
    refreshCount = 0
    autoRefreshStopped.value = false
    // SSE 正常时无需轮询，仅在事件流不可用时兜底
    if (sseDown.value) scheduleAutoRefresh()
  } else {
    stopAutoRefresh()
  }
})

function onManualRefresh() {
  refreshCount = 0
  autoRefreshStopped.value = false
  void load()
  scheduleAutoRefresh()
}

function onSearch() {
  query.keyword = keywordInput.value.trim()
  query.offset = 0
  void load()
}

function onReset() {
  keywordInput.value = ''
  query.keyword = ''
  query.offset = 0
  void load()
}

/** 点击公司名称直接按该企业筛选，股票代码唯一性更好，优先使用 */
function filterByCompany(record: ReportSummary) {
  const kw = record.StockCode || record.CompanyName
  if (!kw) return
  keywordInput.value = kw
  query.keyword = kw
  query.offset = 0
  void load()
}

function onTableChange(pagination: { current?: number; pageSize?: number }) {
  const pageSize = pagination.pageSize ?? query.limit
  const current = pagination.current ?? 1
  query.limit = pageSize
  query.offset = (current - 1) * pageSize
  void load()
}

// 解析进度
const parsingId = ref('')
const progressOpen = ref(false)
const progressLoading = ref(false)
const progressId = ref('')
const progressReport = ref<ReportDetail | null>(null)
const progressCapped = ref(false)
let progressTimer: number | undefined
let progressPolls = 0
// 2s 一次，最多轮询约 10 分钟；任务卡住时不至于让页面无限请求。
const maxProgressPolls = 300

const parseActive = computed(() => {
  const report = progressReport.value
  if (!report) return false
  if (report.Status === 'parsing') return true
  return (report.Jobs ?? []).some(
    (job) => job.Kind === 'parse' && (job.Status === 'queued' || job.Status === 'running'),
  )
})

// 解析完成后的向量化是独立任务，不阻塞「解析进度」的轮询。
const indexActive = computed(() =>
  (progressReport.value?.Jobs ?? []).some(
    (job) => job.Kind === 'index' && (job.Status === 'queued' || job.Status === 'running'),
  ),
)

async function parse(record: ReportSummary) {
  parsingId.value = record.ReportID
  try {
    await reportsApi.parse(record.ReportID)
    message.success('已提交解析任务')
    await openProgress(record.ReportID)
    await load()
  } finally {
    parsingId.value = ''
  }
}

// 删除报告（三表、附注、向量与文件一并删除）
const deletingId = ref('')

async function remove(record: ReportSummary) {
  deletingId.value = record.ReportID
  try {
    await reportsApi.del(record.ReportID)
    message.success('已删除报告')
    if (progressId.value === record.ReportID) {
      closeProgress()
      return
    }
    await load()
  } finally {
    deletingId.value = ''
  }
}

async function openProgress(id: string) {
  progressId.value = id
  progressOpen.value = true
  progressReport.value = null
  progressPolls = 0
  progressCapped.value = false
  await fetchProgress(id)
}

async function fetchProgress(id: string) {
  clearProgressTimer()
  progressLoading.value = true
  try {
    progressReport.value = await reportsApi.get(id)
  } finally {
    progressLoading.value = false
  }
  if (!progressOpen.value || progressId.value !== id) return
  if (!parseActive.value) {
    // 解析结束，同步列表里的状态与章节数，不再轮询。
    void load()
    return
  }
  if (progressPolls >= maxProgressPolls) {
    progressCapped.value = true
    return
  }
  progressPolls += 1
  progressTimer = window.setTimeout(() => void fetchProgress(id), 2000)
}

function clearProgressTimer() {
  if (progressTimer) {
    window.clearTimeout(progressTimer)
    progressTimer = undefined
  }
}

function closeProgress() {
  clearProgressTimer()
  progressOpen.value = false
  void load()
}

function goDetail(tab: string) {
  const id = progressId.value
  progressOpen.value = false
  clearProgressTimer()
  void router.push({ name: 'report-detail', params: { id }, query: { tab } })
}

function jobKindText(kind: string) {
  return kind === 'parse' ? '解析与抽取' : kind === 'index' ? '向量化' : kind
}

// 上传相关
const uploadOpen = ref(false)
const uploadName = ref('')
const uploadStockCode = ref('')
const uploadCompanyName = ref('')
const uploadPeriod = ref('')
const uploadFile = ref<File | null>(null)
const uploading = ref(false)

function openUpload() {
  uploadOpen.value = true
}

function beforeUpload(file: unknown) {
  uploadFile.value = file as File
  return false
}

async function submitUpload() {
  if (!uploadFile.value) {
    message.warning('请先选择文件')
    return
  }
  uploading.value = true
  try {
    const res = await reportsApi.upload(uploadFile.value, uploadName.value || undefined, {
      stockCode: uploadStockCode.value.trim() || undefined,
      companyName: uploadCompanyName.value.trim() || undefined,
      reportPeriod: uploadPeriod.value.trim() || undefined,
    })
    closeUpload()
    await load()
    if (res.duplicate) {
      // 后端按内容指纹认出了同一份文档：不再新建报告，直接打开已有的那份。
      // 这里不弹「失败」——用户想要的结果（这份报告在这儿）已经成立。
      message.info('该文档之前已上传过，已为你打开原有报告')
    } else {
      message.success('上传成功，已提交解析任务')
    }
    await openProgress(res.reportId)
  } finally {
    uploading.value = false
  }
}

/** 收起并清空上传表单：成功、重复都走这一条，避免两次上传的字段串在一起 */
function closeUpload() {
  uploadOpen.value = false
  uploadFile.value = null
  uploadName.value = ''
  uploadStockCode.value = ''
  uploadCompanyName.value = ''
  uploadPeriod.value = ''
}

onMounted(() => {
  void load()
  startEventStream()
})
onUnmounted(() => {
  clearProgressTimer()
  stopAutoRefresh()
  eventSub?.close()
})
</script>

<style scoped>
.filter {
  margin-bottom: var(--space-4);
}

.company-link {
  color: var(--text-primary);
  cursor: pointer;
}

.company-link:hover {
  color: var(--color-primary);
}
</style>
