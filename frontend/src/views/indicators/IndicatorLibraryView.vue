<template>
  <div>
    <PageHeader title="公式库" subtitle="内置财务指标与可复算的计算公式">
      <a-button @click="load">刷新</a-button>
    </PageHeader>

    <a-card>
      <div class="stats">
        <div class="stat-chip" :class="{ active: !category }" @click="category = undefined">
          <span>全部</span>
          <span class="stat-count">{{ matched.length }}</span>
        </div>
        <div
          v-for="s in categoryStats"
          :key="s.label"
          class="stat-chip"
          :class="{ active: category === s.label }"
          @click="toggleCategory(s.label)"
        >
          <span>{{ s.label }}</span>
          <span class="stat-count">{{ s.count }}</span>
        </div>
      </div>

      <div class="toolbar">
        <a-input-search
          v-model:value="keyword"
          placeholder="搜索编码、名称或公式"
          allow-clear
          style="max-width: 320px"
        />
        <span class="muted">共 {{ filtered.length }} 个指标</span>
      </div>

      <DataTable
        :columns="columns"
        :data-source="filtered"
        :loading="loading"
        row-key="code"
        size="middle"
        :pagination="false"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'code'">
            <span class="code">{{ record.code }}</span>
          </template>
          <template v-else-if="column.key === 'expression'">
            <code class="expr">{{ record.expression }}</code>
          </template>
          <template v-else-if="column.key === 'unit'">
            {{ record.unit || '-' }}
          </template>
          <template v-else-if="column.key === 'note'">
            <span class="muted">{{ record.note || '-' }}</span>
          </template>
        </template>
      </DataTable>
    </a-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

import { indicatorsApi } from '@/api/coa'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import type { IndicatorDefinition } from '@/types'

const route = useRoute()

const columns = [
  { title: '编码', dataIndex: 'code', key: 'code', width: 150 },
  { title: '名称', dataIndex: 'name', key: 'name', width: 160 },
  { title: '分类', dataIndex: 'category', key: 'category', width: 110 },
  { title: '单位', dataIndex: 'unit', key: 'unit', width: 80 },
  { title: '小数位', dataIndex: 'decimals', key: 'decimals', width: 80 },
  { title: '公式', dataIndex: 'expression', key: 'expression' },
  { title: '口径说明', dataIndex: 'note', key: 'note' },
]

const indicators = ref<IndicatorDefinition[]>([])
const loading = ref(false)
/** 支持从全局搜索跳转带入关键字：/indicators?q=GM */
const keyword = ref(String(route.query.q ?? ''))
// 已在公式库页面时再次从全局搜索跳转，需要同步关键字
watch(
  () => route.query.q,
  (q) => {
    keyword.value = typeof q === 'string' ? q : ''
  },
)
const category = ref<string | undefined>(undefined)

/** 关键字命中的指标（不含分类筛选），分类统计与数量提示都基于它。 */
const matched = computed(() => {
  const term = keyword.value.trim().toLowerCase()
  if (!term) return indicators.value
  return indicators.value.filter((item) =>
    [item.code, item.name, item.expression, item.note ?? ''].some((text) =>
      text.toLowerCase().includes(term),
    ),
  )
})

const filtered = computed(() =>
  category.value ? matched.value.filter((item) => item.category === category.value) : matched.value,
)

/** 按分类统计指标数量，顺序与指标定义保持一致。 */
const categoryStats = computed(() => {
  const counts = new Map<string, number>()
  for (const item of matched.value) {
    if (item.category) counts.set(item.category, (counts.get(item.category) ?? 0) + 1)
  }
  const labels: string[] = []
  for (const item of indicators.value) {
    if (item.category && !labels.includes(item.category)) labels.push(item.category)
  }
  return labels.map((label) => ({ label, count: counts.get(label) ?? 0 }))
})

function toggleCategory(label: string) {
  category.value = category.value === label ? undefined : label
}

async function load() {
  loading.value = true
  try {
    const res = await indicatorsApi.definitions()
    indicators.value = res.indicators ?? []
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.stats {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 16px;
}

.stat-chip {
  display: flex;
  gap: 8px;
  align-items: center;
  padding: 6px 14px;
  border: 1px solid #d9d9d9;
  border-radius: 16px;
  cursor: pointer;
  transition: all 0.2s;
}

.stat-chip:hover {
  color: #1677ff;
  border-color: #1677ff;
}

.stat-chip.active {
  color: #1677ff;
  background: rgba(22, 119, 255, 0.08);
  border-color: #1677ff;
}

.stat-count {
  font-weight: 600;
}

.toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  margin-bottom: 16px;
}

.code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
}

.expr {
  display: inline-block;
  padding: 2px 6px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  word-break: break-word;
  white-space: pre-wrap;
  background: rgba(0, 0, 0, 0.04);
  border-radius: 4px;
}
</style>
