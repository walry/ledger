<template>
  <a-card size="small">
    <template #title>
      <span>AI 解读</span>
      <a-tag v-if="run" class="revision-tag">第 {{ run.Revision }} 版</a-tag>
    </template>
    <template #extra>
      <a-space>
        <StatusTag v-if="run" :status="run.Status" />
        <a-button size="small" :loading="loading" @click="loadLatest">刷新</a-button>
        <a-tooltip :title="generateHint">
          <a-button
            type="primary"
            size="small"
            :disabled="!canGenerate"
            :loading="submitting"
            @click="generate"
          >
            {{ run?.Narrative ? '重新生成' : '生成解读' }}
          </a-button>
        </a-tooltip>
      </a-space>
    </template>

    <a-alert
      v-if="modelsChecked && !modelReady"
      type="warning"
      show-icon
      message="未配置对话模型，暂时无法生成解读"
      description="数值、趋势与风险结论都由本地计算得出，不受影响；需要文字解读时请先激活一个对话模型。"
      style="margin-bottom: 12px"
    >
      <template #action>
        <router-link to="/model-configs">
          <a-button size="small">去配置</a-button>
        </router-link>
      </template>
    </a-alert>

    <a-alert v-if="errorText" type="error" show-icon :message="errorText" style="margin-bottom: 12px" />
    <a-alert
      v-if="pollingStopped"
      type="info"
      show-icon
      message="解读仍在后台生成，已停止自动刷新，可稍后点击「刷新」查看"
      style="margin-bottom: 12px"
    />

    <a-spin :spinning="loading || busy">
      <a-alert
        v-if="failed"
        type="error"
        show-icon
        message="这次分析没有算完"
        :description="run?.NarrativeErr || '数值阶段出错，没有可用的结果；重新生成会创建新的一版。'"
        style="margin-bottom: 12px"
      />
      <a-alert
        v-else-if="run?.NarrativeErr"
        type="warning"
        show-icon
        :message="`解读未生成：${run.NarrativeErr}`"
        description="数值产物已完整保存，重试解读会生成新的一版。"
        style="margin-bottom: 12px"
      />
      <MarkdownView v-if="run?.Narrative" :content="run.Narrative" />
      <div v-else-if="busy" class="muted">正在生成解读…</div>
      <a-empty
        v-else-if="!failed"
        description="还没有解读：点击「生成解读」由模型根据上面的数值撰写。"
      />

      <div v-if="run" class="meta muted">
        提示词版本 {{ run.PromptVersion || '—' }} · 覆盖 {{ run.Payload.Years }} 期
        <template v-if="run.FinishedAt"> · 完成于 {{ formatDateTime(run.FinishedAt) }}</template>
      </div>
    </a-spin>
  </a-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { investorApi } from '@/api/investor'
import MarkdownView from '@/components/MarkdownView.vue'
import StatusTag from '@/components/StatusTag.vue'
import { useModelConfigsStore } from '@/stores/modelConfigs'
import type { GetAnalysisResult } from '@/types'
import { formatDateTime } from '@/utils/format'

/**
 * 分析解读面板：提交产物 → 轮询状态 → 渲染 Markdown。
 *
 * 个股页与行业页只有 kind/subject 不同，行为完全一致，所以做成组件而不是
 * 两份轮询代码：轮询上限、错误提示、未配置模型的空态都只能有一种行为。
 */
const props = defineProps<{
  /** stock / industry */
  kind: 'stock' | 'industry'
  subject: string
  /** 口径；母公司口径要显式传给后端 */
  scope?: string
  /** 仅行业分析生效 */
  period?: string
}>()

const modelConfigs = useModelConfigsStore()
const modelsChecked = ref(false)

const run = ref<GetAnalysisResult | null>(null)
const loading = ref(false)
const submitting = ref(false)
const errorText = ref('')
const pollingStopped = ref(false)

/** 2s 一次，最多约 5 分钟；任务卡住时不让页面无限请求 */
const POLL_MS = 2000
const MAX_POLLS = 150
let timer: number | undefined
let polls = 0

const modelReady = computed(() =>
  modelConfigs.items.some((item) => item.Usage === 'chat' && item.Active),
)

const busy = computed(() => run.value?.Status === 'queued' || run.value?.Status === 'running')
/** 数值阶段失败：payload 不可用，和「解读没写出来」是两回事，必须分开提示 */
const failed = computed(() => run.value?.Status === 'failed')

const canGenerate = computed(() => Boolean(props.subject) && modelReady.value && !busy.value && !submitting.value)

const generateHint = computed(() => {
  if (!props.subject) return '缺少分析对象'
  if (!modelReady.value && modelsChecked.value) return '未配置对话模型'
  if (busy.value) return '解读生成中'
  return ''
})

function clearTimer() {
  if (timer) {
    window.clearTimeout(timer)
    timer = undefined
  }
}

async function poll(id: string) {
  clearTimer()
  try {
    const res = await investorApi.getAnalysis(id)
    run.value = res
    if (res.Status === 'queued' || res.Status === 'running') {
      if (polls >= MAX_POLLS) {
        pollingStopped.value = true
        return
      }
      polls += 1
      timer = window.setTimeout(() => void poll(id), POLL_MS)
    }
  } catch (e) {
    errorText.value = e instanceof Error ? e.message : '查询分析状态失败'
  }
}

async function loadLatest() {
  if (!props.subject) return
  loading.value = true
  errorText.value = ''
  try {
    const list = await investorApi.listAnalyses({ kind: props.kind, subject: props.subject, limit: 1 })
    const latest = list.Analyses?.[0]
    if (!latest) {
      run.value = null
      return
    }
    // 列表项不含 payload，详情要单独取一次；顺带把 narrative 一起拿回来
    run.value = await investorApi.getAnalysis(latest.AnalysisID)
    if (busy.value) {
      polls = 0
      pollingStopped.value = false
      void poll(latest.AnalysisID)
    }
  } catch (e) {
    errorText.value = e instanceof Error ? e.message : '加载已有解读失败'
  } finally {
    loading.value = false
  }
}

async function generate() {
  if (!props.subject) return
  submitting.value = true
  errorText.value = ''
  pollingStopped.value = false
  try {
    const res = await investorApi.submitAnalysis({
      kind: props.kind,
      subject: props.subject,
      scope: props.scope,
      period: props.period,
      includeNarrative: true,
    })
    polls = 0
    // 命中已有产物且已完成：直接取详情，不必再等一个轮询周期
    if (res.reused && res.status === 'succeeded') {
      run.value = await investorApi.getAnalysis(res.analysisId)
      return
    }
    await poll(res.analysisId)
  } catch (e) {
    errorText.value = e instanceof Error ? e.message : '提交分析失败'
  } finally {
    submitting.value = false
  }
}

// 切换标的/行业/口径/期间后，旧解读不再适用，重新加载
watch(
  () => [props.kind, props.subject, props.scope, props.period],
  () => {
    clearTimer()
    polls = 0
    pollingStopped.value = false
    run.value = null
    void loadLatest()
  },
  { immediate: true },
)

onMounted(async () => {
  try {
    await modelConfigs.fetchAll()
  } finally {
    modelsChecked.value = true
  }
})

onBeforeUnmount(clearTimer)
</script>

<style scoped>
.revision-tag {
  margin-left: var(--space-2);
  font-weight: 400;
}

.meta {
  margin-top: var(--space-3);
  font-size: var(--font-size-xs);
}
</style>
