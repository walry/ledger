<template>
  <div>
    <PageHeader :title="detail?.Name || '报告详情'" :subtitle="detail?.ReportID">
      <a-button @click="goBack">返回</a-button>
      <a-button type="primary" :disabled="!detail || parseJobActive" @click="parse">
        {{ parseJobActive ? '解析中...' : '重新解析' }}
      </a-button>
    </PageHeader>

    <a-spin :spinning="loading">
      <a-descriptions v-if="detail" bordered :column="2">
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

      <a-card v-if="detail && detail.Jobs?.length" title="处理任务" style="margin-top: 16px">
        <a-table
          :columns="jobColumns"
          :data-source="detail.Jobs"
          row-key="JobID"
          :pagination="false"
          size="small"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'Kind'">{{ jobKindText(record.Kind) }}</template>
            <template v-else-if="column.key === 'Status'">
              <a-tag :color="jobColor(record.Status)">{{ jobStatusText(record.Status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'Attempts'">
              {{ record.Attempts }}/{{ record.MaxAttempts }}
            </template>
            <template v-else-if="column.key === 'LastError'">
              <span class="muted">{{ record.LastError || '-' }}</span>
            </template>
          </template>
        </a-table>
      </a-card>

      <a-card title="三大报表" style="margin-top: 16px">
        <a-empty v-if="!detail?.Statements?.length" description="暂无结构化报表" />
        <a-tabs v-else>
          <a-tab-pane
            v-for="statement in detail.Statements"
            :key="statement.StatementID"
            :tab="statement.Title"
          >
            <div class="muted" style="margin-bottom: 8px">
              期间：{{ statement.Period || '-' }}　单位：{{ statement.Unit || '-' }}　抽取方式：{{ statement.Method || '-' }}
            </div>
            <a-table
              :columns="statementColumns(statement)"
              :data-source="statement.Items"
              :pagination="false"
              size="small"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'current'">
                  {{ amountText(record.CurrentText, record.Current) }}
                </template>
                <template v-else-if="column.key === 'prior'">
                  {{ amountText(record.PriorText, record.Prior) }}
                </template>
              </template>
            </a-table>
          </a-tab-pane>
        </a-tabs>
      </a-card>

      <a-card v-if="detail?.Notes?.length" title="财务报表附注" style="margin-top: 16px">
        <a-collapse>
          <a-collapse-panel
            v-for="note in detail.Notes"
            :key="note.NoteID"
            :header="noteTitle(note)"
          >
            <div class="pre-wrap">{{ note.Content || '-' }}</div>
          </a-collapse-panel>
        </a-collapse>
      </a-card>

      <a-card title="章节" style="margin-top: 16px">
        <a-table
          :columns="columns"
          :data-source="detail?.Sections ?? []"
          row-key="ID"
          :pagination="{ pageSize: 20 }"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'Content'">
              <div class="pre-wrap">{{ record.Content }}</div>
            </template>
          </template>
        </a-table>
      </a-card>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { reportsApi } from '@/api/reports'
import PageHeader from '@/components/PageHeader.vue'
import StatusTag from '@/components/StatusTag.vue'
import type { ReportDetail, ReportStatement } from '@/types'

const route = useRoute()
const router = useRouter()
const id = route.params.id as string

const columns = [
  { title: '序号', dataIndex: 'Order', key: 'Order', width: 80 },
  { title: '类型', dataIndex: 'Type', key: 'Type', width: 120 },
  { title: '标题', dataIndex: 'Title', key: 'Title', width: 240 },
  { title: '内容', dataIndex: 'Content', key: 'Content' },
]

const jobColumns = [
  { title: '任务', dataIndex: 'Kind', key: 'Kind', width: 140 },
  { title: '状态', dataIndex: 'Status', key: 'Status', width: 120 },
  { title: '尝试', dataIndex: 'Attempts', key: 'Attempts', width: 100 },
  { title: '错误', dataIndex: 'LastError', key: 'LastError' },
]

const detail = ref<ReportDetail | null>(null)
const loading = ref(false)
let pollTimer: number | undefined

const parseJobActive = computed(() =>
  (detail.value?.Jobs ?? []).some(
    (job) => job.Kind === 'parse' && (job.Status === 'queued' || job.Status === 'running'),
  ),
)

const anyJobActive = computed(() =>
  (detail.value?.Jobs ?? []).some(
    (job) => job.Status === 'queued' || job.Status === 'running',
  ),
)

async function load() {
  loading.value = true
  try {
    detail.value = await reportsApi.get(id)
  } finally {
    loading.value = false
  }
  schedulePoll()
}

function schedulePoll() {
  if (pollTimer) {
    window.clearTimeout(pollTimer)
    pollTimer = undefined
  }
  if (anyJobActive.value) {
    pollTimer = window.setTimeout(load, 3000)
  }
}

async function parse() {
  await reportsApi.parse(id)
  message.success('已提交解析任务，完成后会自动刷新')
  await load()
}

function goBack() {
  router.push('/reports')
}

function statementColumns(statement: ReportStatement) {
  const columns = statement.Columns?.length ? statement.Columns : ['本期金额', '上期金额']
  return [
    { title: '项目', key: 'label', width: 320 },
    { title: columns[0] ?? '本期金额', key: 'current' },
    { title: columns[1] ?? '上期金额', key: 'prior' },
  ]
}

function amountText(text: string, value: number | null) {
  if (text) return text
  if (value === null || value === undefined) return '-'
  return String(value)
}

function noteTitle(note: { NoteNo: string; Title: string }) {
  return [note.NoteNo, note.Title].filter(Boolean).join(' ') || '附注'
}

function jobKindText(kind: string) {
  return kind === 'parse' ? '解析与抽取' : kind === 'index' ? '向量化' : kind
}

function jobStatusText(status: string) {
  switch (status) {
    case 'queued':
      return '排队中'
    case 'running':
      return '执行中'
    case 'succeeded':
      return '成功'
    case 'failed':
      return '失败'
    default:
      return status
  }
}

function jobColor(status: string) {
  if (status === 'succeeded') return 'green'
  if (status === 'failed') return 'red'
  if (status === 'running') return 'blue'
  return 'default'
}

onMounted(load)
onUnmounted(() => {
  if (pollTimer) window.clearTimeout(pollTimer)
})
</script>
