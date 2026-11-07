<template>
  <div class="trace-panel">
    <div class="toolbar">
      <a-space wrap :size="[4, 8]">
        <a-select
          v-if="runs.length > 1"
          v-model:value="selectedRunId"
          class="run-select"
          size="small"
          :options="runOptions"
          @change="load()"
        />
        <a-tag>共 {{ entries.length }} 步</a-tag>
        <a-tag v-if="filtered">显示 {{ visible.length }}</a-tag>
        <a-tag v-if="warnCount" color="orange">告警 {{ warnCount }}</a-tag>
        <a-tag v-if="errorCount" color="red">错误 {{ errorCount }}</a-tag>
        <a-tag v-if="spanText">{{ spanText }}</a-tag>
        <a-tag v-if="active" color="processing">任务进行中，自动刷新</a-tag>
      </a-space>
      <a-space :size="8">
        <!-- 两种过滤是同一份日志的不同视角，做成三选一而非两个开关，避免「两个都开」的歧义 -->
        <a-radio-group
          v-model:value="filterMode"
          size="small"
          option-type="button"
          button-style="solid"
          :options="filterOptions"
        />
        <a-button size="small" :loading="loading" @click="load()">刷新</a-button>
      </a-space>
    </div>

    <!-- 页级进度：解析 PDF 时把 pagesDone/pagesTotal 直接画成进度条，
         不必在几十行「读取第 N 页」里自己数到哪了 -->
    <div v-if="pageProgress" class="progress">
      <a-progress
        :percent="pageProgress.percent"
        :status="pageProgress.percent >= 100 ? 'success' : 'active'"
        :stroke-width="8"
        style="width: 240px"
      />
      <span class="progress-text">{{ pageProgress.text }}</span>
    </div>

    <a-spin :spinning="loading && !entries.length">
      <a-empty
        v-if="!loading && !entries.length"
        description="暂无解析日志：重新解析后会记录每一步处理过程"
      />

      <ol
        v-else
        ref="scroller"
        class="entries"
        :class="{ 'is-active': active }"
        @scroll.passive="onScroll"
      >
        <li
          v-for="(entry, index) in visible"
          :key="entry.OccurredAt + index"
          :class="entryClass(entry)"
        >
          <div class="row">
            <span class="time">{{ formatTime(entry.OccurredAt) }}</span>
            <a-tag :color="stageColor(entry.Stage)" class="stage">{{ stageText(entry.Stage) }}</a-tag>
            <span class="message">{{ entry.Message }}</span>
            <span v-if="entry.DurationMS > 0" class="duration">{{
              formatDuration(entry.DurationMS)
            }}</span>
            <span v-if="entry === currentEntry && currentElapsed" class="elapsed">{{
              currentElapsed
            }}</span>
          </div>
          <div v-if="entry.Fields?.length" class="fields">
            <span v-for="field in entry.Fields" :key="field.Key" class="field">
              <span class="field-key">{{ field.Key }}</span
              >=<span class="field-value">{{ field.Value }}</span>
            </span>
          </div>
        </li>
      </ol>
    </a-spin>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'

import { reportsApi } from '@/api/reports'
import type { ReportTraceEntry, ReportTraceRun } from '@/types'

const props = defineProps<{
  reportId: string
  /** 解析/索引任务结束后由详情页 +1，触发重新取数 */
  reloadKey?: number
  /** 任务进行中：每 2s 自动刷新，让处理过程逐步显形 */
  active?: boolean
}>()

type FilterMode = 'all' | 'problems' | 'milestones'

const entries = ref<ReportTraceEntry[]>([])
/** 可选的处理尝试，最新的在前；只有一轮时不必显示选择器 */
const runs = ref<ReportTraceRun[]>([])
/** 当前展示的那一轮；空串表示「跟着最新一次走」 */
const selectedRunId = ref('')
const loading = ref(false)
/** 全部 / 只看异常 / 只看里程碑 */
const filterMode = ref<FilterMode>('all')
const filterOptions: { label: string; value: FilterMode }[] = [
  { label: '全部', value: 'all' },
  { label: '只看异常', value: 'problems' },
  { label: '只看里程碑', value: 'milestones' },
]
/** 日志容器是否跟随末尾滚动；用户手动上滚时暂停，否则回看会被拉走 */
const followTail = ref(true)
const scroller = ref<HTMLElement | null>(null)
/** 当前阶段计时用的时钟，仅任务进行中每秒前进 */
const now = ref(Date.now())

let refreshTimer: number | undefined
let clockTimer: number | undefined

const runOptions = computed(() =>
  runs.value.map((run) => ({
    value: run.RunID,
    label: formatRunTime(run.StartedAt) + ' · ' + run.Entries + ' 步' + (run.Failed ? ' · 失败' : ''),
  })),
)

/** 节流产生的重复行：页级进度与阶段心跳。它们只说明「还在动」，不说明「做了什么」 */
function isProgress(entry: ReportTraceEntry) {
  return Boolean(entry.Fields?.some((f) => f.Key === 'pagesDone' || f.Key === 'elapsed'))
}

/**
 * 里程碑视角：保留所有非进度行，只留最后一条进度行。
 *
 * 留最后一条是因为它带着最新的 pagesDone —— 折叠后仍要知道「停在哪」，
 * 否则「只看里程碑」会让人误以为解析根本没动。
 */
const milestones = computed(() => {
  const list = entries.value
  let lastProgress = -1
  list.forEach((entry, index) => {
    if (isProgress(entry)) lastProgress = index
  })
  return list.filter((entry, index) => !isProgress(entry) || index === lastProgress)
})

const visible = computed(() => {
  switch (filterMode.value) {
    case 'problems':
      return entries.value.filter((e) => e.Level === 'warn' || e.Level === 'error')
    case 'milestones':
      return milestones.value
    default:
      return entries.value
  }
})

const filtered = computed(() => visible.value.length !== entries.value.length)
const warnCount = computed(() => entries.value.filter((e) => e.Level === 'warn').length)
const errorCount = computed(() => entries.value.filter((e) => e.Level === 'error').length)

/** 最后一条若仍是 info，说明这一步还没收尾，可以显示「已持续」 */
const currentEntry = computed(() => {
  const list = entries.value
  const last = list[list.length - 1]
  return last && last.Level === 'info' ? last : null
})

const currentElapsed = computed(() => {
  if (!props.active || !currentEntry.value) return ''
  const started = Date.parse(currentEntry.value.OccurredAt)
  if (Number.isNaN(started)) return ''
  const diff = now.value - started
  // 不到 1s 不显示：闪一下的数字只会让人以为卡住了
  return diff < 1000 ? '' : '已持续 ' + formatDuration(diff)
})

/** 页级进度条：从最后一条带 pagesDone/pagesTotal 的记录里取 */
const pageProgress = computed(() => {
  const list = entries.value
  for (let i = list.length - 1; i >= 0; i -= 1) {
    const done = numericField(list[i], 'pagesDone')
    const total = numericField(list[i], 'pagesTotal')
    if (done === null || total === null || total <= 0) continue
    const percent = Math.min(100, Math.round((done / total) * 100))
    // 跑完且 100% 时不再占位置：末尾的「解析文档完成」已经把页数说清楚了
    if (!props.active && percent >= 100) return null
    return { percent, text: '第 ' + done + ' / ' + total + ' 页' }
  }
  return null
})

/** 首末两条的时间跨度，等价于本次处理的总耗时 */
const spanText = computed(() => {
  const list = entries.value
  if (list.length < 2) return ''
  const first = Date.parse(list[0].OccurredAt)
  const last = Date.parse(list[list.length - 1].OccurredAt)
  if (Number.isNaN(first) || Number.isNaN(last) || last <= first) return ''
  return '总耗时 ' + formatDuration(last - first)
})

async function load(silent = false) {
  if (!silent) loading.value = true
  try {
    const res = await reportsApi.trace(props.reportId, {
      runId: selectedRunId.value || undefined,
    })
    // 以服务端回落的 run 为准：请求没指定时它给的是最近一次，
    // 前端照抄即可，不必自己判断「哪一轮最新」。
    selectedRunId.value = res?.RunID ?? ''
    runs.value = res?.Runs ?? []
    entries.value = res?.Entries ?? []
  } catch {
    // 拦截器已提示；日志缺失不影响详情页其它区块，保持旧数据
  } finally {
    loading.value = false
  }
}

function scheduleAutoRefresh() {
  if (refreshTimer) {
    window.clearInterval(refreshTimer)
    refreshTimer = undefined
  }
  if (!props.active) return
  refreshTimer = window.setInterval(() => void load(true), 2000)
}

function scheduleClock() {
  if (clockTimer) {
    window.clearInterval(clockTimer)
    clockTimer = undefined
  }
  if (!props.active) return
  now.value = Date.now()
  clockTimer = window.setInterval(() => {
    now.value = Date.now()
  }, 1000)
}

function onScroll() {
  const el = scroller.value
  if (!el) return
  const distance = el.scrollHeight - el.scrollTop - el.clientHeight
  // 40px 容差：末尾一行半露时仍算「在底部」，避免手动滚到底却不再跟随
  followTail.value = distance < 40
}

function scrollToBottom() {
  const el = scroller.value
  if (!el || !props.active || !followTail.value) return
  el.scrollTop = el.scrollHeight
}

watch(
  () => visible.value.length,
  async () => {
    await nextTick()
    scrollToBottom()
  },
)

watch(
  () => props.reloadKey,
  () => {
    // 新的一轮开始了：回到「最新一次」，否则会停在上一次的日志上让人误判。
    selectedRunId.value = ''
    followTail.value = true
    void load(true)
  },
)
watch(
  () => props.active,
  (active) => {
    if (active) {
      selectedRunId.value = ''
      followTail.value = true
      void nextTick().then(scrollToBottom)
    }
    scheduleAutoRefresh()
    scheduleClock()
  },
  { immediate: true },
)
watch(
  () => props.reportId,
  () => {
    selectedRunId.value = ''
    void load()
  },
)
onUnmounted(() => {
  if (refreshTimer) window.clearInterval(refreshTimer)
  if (clockTimer) window.clearInterval(clockTimer)
})

void load()

function numericField(entry: ReportTraceEntry, key: string) {
  const raw = entry.Fields?.find((f) => f.Key === key)?.Value
  if (raw === undefined) return null
  const parsed = Number(raw)
  return Number.isFinite(parsed) ? parsed : null
}

function entryClass(entry: ReportTraceEntry) {
  const classes = ['entry', 'level-' + entry.Level]
  if (entry === currentEntry.value) classes.push('is-current')
  return classes
}

function formatDuration(ms: number) {
  if (ms < 1000) return ms + 'ms'
  if (ms < 60000) return (ms / 1000).toFixed(1) + 's'
  return Math.floor(ms / 60000) + 'm' + Math.round((ms % 60000) / 1000) + 's'
}

function formatRunTime(value: string) {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return '未知时间'
  const pad = (n: number) => String(n).padStart(2, '0')
  return (
    pad(d.getMonth() + 1) +
    '-' +
    pad(d.getDate()) +
    ' ' +
    pad(d.getHours()) +
    ':' +
    pad(d.getMinutes()) +
    ':' +
    pad(d.getSeconds())
  )
}

function formatTime(value: string) {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return '--:--:--'
  return d.toLocaleTimeString('zh-CN', { hour12: false })
}

function stageText(stage: string) {
  switch (stage) {
    case 'job':
      return '任务'
    case 'load':
      return '读取'
    case 'parse':
      return '解析'
    case 'extract':
      return '抽取'
    case 'save':
      return '入库'
    case 'run':
      return '产物'
    case 'index':
      return '向量化'
    default:
      return stage
  }
}

function stageColor(stage: string) {
  switch (stage) {
    case 'parse':
      return 'blue'
    case 'extract':
      return 'purple'
    case 'save':
      return 'green'
    case 'run':
      return 'gold'
    case 'index':
      return 'cyan'
    default:
      return undefined
  }
}
</script>

<style scoped>
.trace-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
}

.run-select {
  min-width: 190px;
}

.progress {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.progress-text {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--text-secondary);
}

.entries {
  list-style: none;
  margin: 0;
  padding: 0;
  border-left: 2px solid var(--border-color-split);
}

/* 任务进行中才限高：跟随末尾滚动需要一个滚动容器，
   而回看旧日志时让它自然展开更方便通读 */
.entries.is-active {
  max-height: 56vh;
  overflow-y: auto;
}

.entry {
  position: relative;
  padding: var(--space-2) 0 var(--space-2) var(--space-4);
}

.entry::before {
  content: '';
  position: absolute;
  left: -5px;
  top: 14px;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--text-tertiary);
}

.entry.level-warn::before {
  background: #faad14;
}

.entry.level-error::before {
  background: #ff4d4f;
}

.entry.is-current::before {
  background: var(--color-primary);
}

.row {
  display: flex;
  align-items: baseline;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.time {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--text-tertiary);
}

.stage {
  margin-inline-end: 0;
}

.message {
  font-weight: 500;
}

.entry.is-current .message {
  color: var(--color-primary);
}

.entry.level-error .message {
  color: #cf1322;
}

.entry.level-warn .message {
  color: #d46b08;
}

.duration {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--text-tertiary);
}

.elapsed {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--color-primary);
}

.fields {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1) var(--space-3);
  margin-top: var(--space-1);
  padding: var(--space-1) var(--space-2);
  background: var(--bg-subtle);
  border-radius: var(--radius-sm);
}

.field {
  font-family: var(--font-mono);
  font-size: 12px;
}

.field-key {
  color: var(--text-tertiary);
}
</style>
