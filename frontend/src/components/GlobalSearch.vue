<template>
  <a-modal
    v-model:open="visible"
    :footer="null"
    :closable="false"
    :width="600"
    style="top: 12vh"
    :body-style="{ padding: 0 }"
  >
    <div class="gs">
      <div class="gs-input">
        <SearchOutlined class="gs-icon" />
        <input
          ref="inputEl"
          v-model="keyword"
          class="gs-field"
          placeholder="搜索报告 / 公司 / 股票代码 / 知识库 / 智能体 / 指标"
          @keydown="onInputKeydown"
        />
        <span class="gs-esc muted">Esc 关闭</span>
      </div>

      <div class="gs-body">
        <div v-if="loading" class="gs-loading">
          <a-spin />
        </div>
        <template v-else-if="groups.length">
          <div v-for="group in groups" :key="group.title" class="gs-section">
            <div class="gs-section-title">{{ group.title }}</div>
            <div
              v-for="item in group.items"
              :key="item.key"
              class="gs-item"
              :class="{ active: item.index === activeIndex }"
              @mouseenter="activeIndex = item.index"
              @click="go(item)"
            >
              <div class="gs-item-main">
                <span class="gs-item-title">{{ item.title }}</span>
                <span v-if="item.subtitle" class="gs-item-sub">{{ item.subtitle }}</span>
              </div>
              <EnterOutlined class="gs-enter" />
            </div>
          </div>
        </template>
        <a-empty v-else-if="keyword.trim()" description="没有匹配的结果" />
        <div v-else class="gs-hint muted">输入关键字开始搜索，↑↓ 选择，Enter 打开</div>
      </div>
    </div>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { EnterOutlined, SearchOutlined } from '@ant-design/icons-vue'

import { agentsApi } from '@/api/agents'
import { indicatorsApi } from '@/api/coa'
import { knowledgeApi } from '@/api/knowledge'
import { reportsApi } from '@/api/reports'
import type { AgentSummary, IndicatorDefinition, KnowledgeBaseSummary, ReportSummary } from '@/types'

interface SearchItem {
  key: string
  title: string
  subtitle?: string
  to: string
  index: number
}

interface SearchGroup {
  title: string
  items: SearchItem[]
}

const MAX_PER_GROUP = 8

const router = useRouter()

const visible = ref(false)
const keyword = ref('')
const loading = ref(false)
const loaded = ref(false)
const activeIndex = ref(0)
const inputEl = ref<HTMLInputElement | null>(null)

const reports = ref<ReportSummary[]>([])
const bases = ref<KnowledgeBaseSummary[]>([])
const agents = ref<AgentSummary[]>([])
const indicators = ref<IndicatorDefinition[]>([])

function joinSubtitle(parts: Array<string | undefined>) {
  return parts.filter((p) => p && p.trim()).join(' · ')
}

const groups = computed<SearchGroup[]>(() => {
  const kw = keyword.value.trim().toLowerCase()
  const out: SearchGroup[] = []
  let index = 0

  const add = (title: string, source: Array<{ title: string; subtitle?: string; to: string }>) => {
    const matched = kw
      ? source.filter((i) => `${i.title} ${i.subtitle ?? ''}`.toLowerCase().includes(kw))
      : source.slice()
    if (!matched.length) return
    out.push({
      title,
      items: matched.slice(0, MAX_PER_GROUP).map((i) => ({ ...i, key: i.to, index: index++ })),
    })
  }

  add(
    '报告',
    reports.value.map((r) => ({
      title: r.Name,
      subtitle: joinSubtitle([r.CompanyName, r.StockCode, r.ReportPeriod]),
      to: `/reports/${r.ReportID}`,
    })),
  )
  add(
    '知识库',
    bases.value.map((b) => ({
      title: b.Name,
      subtitle: b.Description,
      to: `/knowledge?kb=${b.KnowledgeBaseID}`,
    })),
  )
  add(
    '智能体',
    agents.value.map((a) => ({
      title: a.Name,
      subtitle: a.Model,
      to: `/agents/${a.AgentID}`,
    })),
  )
  add(
    '指标',
    indicators.value.map((i) => ({
      title: i.name,
      subtitle: joinSubtitle([i.code, i.category, i.unit]),
      to: `/indicators?q=${encodeURIComponent(i.code)}`,
    })),
  )
  return out
})

const flat = computed(() => groups.value.flatMap((g) => g.items))

watch(keyword, () => {
  activeIndex.value = 0
})

watch(visible, async (open) => {
  if (!open) {
    keyword.value = ''
    return
  }
  if (!loaded.value) await loadAll()
  await nextTick()
  // 弹窗动画结束后再聚焦，否则拿不到焦点
  window.setTimeout(() => inputEl.value?.focus(), 50)
})

async function loadAll() {
  loading.value = true
  try {
    const [reportRes, kbRes, agentRes, indicatorRes] = await Promise.all([
      reportsApi.list({ offset: 0, limit: 100 }),
      knowledgeApi.list({ limit: 200 }),
      agentsApi.list({ offset: 0, limit: 100 }),
      indicatorsApi.definitions(),
    ])
    reports.value = reportRes.Reports ?? []
    bases.value = kbRes.KnowledgeBases ?? []
    agents.value = agentRes.Agents ?? []
    indicators.value = indicatorRes.indicators ?? []
    loaded.value = true
  } catch {
    // 搜索是增强功能，失败时保持空列表即可，不打断用户
  } finally {
    loading.value = false
  }
}

function onInputKeydown(e: KeyboardEvent) {
  if (e.key === 'ArrowDown') {
    e.preventDefault()
    activeIndex.value = Math.min(activeIndex.value + 1, flat.value.length - 1)
    return
  }
  if (e.key === 'ArrowUp') {
    e.preventDefault()
    activeIndex.value = Math.max(activeIndex.value - 1, 0)
    return
  }
  if (e.key === 'Enter') {
    const item = flat.value[activeIndex.value]
    if (item) go(item)
  }
}

function go(item: SearchItem) {
  visible.value = false
  void router.push(item.to)
}

function show() {
  visible.value = true
}

/** Cmd/Ctrl + K 唤起搜索 */
function onGlobalKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    visible.value = !visible.value
  }
}

onMounted(() => window.addEventListener('keydown', onGlobalKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onGlobalKeydown))

defineExpose({ show })
</script>

<style scoped>
.gs-input {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: 12px var(--space-4);
  border-bottom: 1px solid var(--border-color-split);
}

.gs-icon {
  color: var(--text-tertiary);
}

.gs-field {
  flex: 1;
  border: none;
  outline: none;
  color: var(--text-primary);
  font-size: var(--font-size-lg);
  background: transparent;
}

.gs-esc {
  font-size: var(--font-size-xs);
}

.gs-body {
  max-height: 52vh;
  overflow-y: auto;
  padding: var(--space-2) 0;
}

.gs-loading {
  padding: var(--space-8);
  text-align: center;
}

.gs-section-title {
  padding: 6px var(--space-4);
  color: var(--text-tertiary);
  font-size: var(--font-size-xs);
}

.gs-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: 8px var(--space-4);
  cursor: pointer;
}

.gs-item.active {
  background: var(--bg-active);
}

.gs-item-main {
  min-width: 0;
}

.gs-item-title {
  display: block;
  color: var(--text-primary);
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.gs-item-sub {
  display: block;
  overflow: hidden;
  color: var(--text-tertiary);
  font-size: var(--font-size-xs);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.gs-enter {
  color: var(--text-tertiary);
}

.gs-hint {
  padding: var(--space-8);
  text-align: center;
  font-size: var(--font-size-sm);
}
</style>
