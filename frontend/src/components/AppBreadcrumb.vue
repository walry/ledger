<template>
  <a-breadcrumb class="app-breadcrumb">
    <a-breadcrumb-item v-for="item in items" :key="item.key">
      <router-link v-if="item.to" :to="item.to">{{ item.title }}</router-link>
      <span v-else>{{ item.title }}</span>
    </a-breadcrumb-item>
  </a-breadcrumb>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'

import { useBreadcrumbStore } from '@/stores/breadcrumb'

interface Crumb {
  key: string
  title: string
  to?: string
}

/** 详情页 → 所属列表页，用于生成两级面包屑。 */
const PARENT_OF: Record<string, Crumb> = {
  'report-detail': { key: 'reports', title: '企业报告', to: '/reports' },
  'agent-detail': { key: 'agents', title: '智能体', to: '/agents' },
  'stock-analysis': { key: 'investor-stocks', title: '投资者分析', to: '/investor/stocks' },
  'industry-analysis': { key: 'investor-stocks', title: '投资者分析', to: '/investor/stocks' },
}

const route = useRoute()
const breadcrumb = useBreadcrumbStore()

const items = computed<Crumb[]>(() => {
  const name = String(route.name ?? '')
  const title = (route.meta.title as string) ?? ''
  const parent = PARENT_OF[name]
  const list: Crumb[] = []
  if (parent) list.push(parent)
  // 末级优先展示动态名称（如报告名、智能体名），回退到路由标题
  list.push({ key: name || title, title: breadcrumb.leaf || title || '当前页面' })
  return list
})
</script>

<style scoped>
.app-breadcrumb {
  flex: 1;
  min-width: 0;
}
</style>
