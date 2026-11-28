import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'

import MainLayout from '@/layouts/MainLayout.vue'
import { useAuthStore } from '@/stores/auth'

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'login',
    component: () => import('@/views/auth/LoginView.vue'),
    meta: { title: '登录', public: true },
  },
  {
    path: '/',
    component: MainLayout,
    children: [
      {
        path: '',
        redirect: { name: 'reports' },
      },
      {
        path: 'reports',
        name: 'reports',
        component: () => import('@/views/reports/ReportListView.vue'),
        meta: { title: '企业报告' },
      },
      {
        path: 'indicators',
        name: 'indicators',
        component: () => import('@/views/indicators/IndicatorLibraryView.vue'),
        meta: { title: '公式库' },
      },
      {
        path: 'reports/:id',
        name: 'report-detail',
        component: () => import('@/views/reports/ReportDetailView.vue'),
        meta: { title: '报告详情' },
      },
      {
        path: 'knowledge',
        name: 'knowledge',
        component: () => import('@/views/knowledge/KnowledgeBaseView.vue'),
        meta: { title: '知识库' },
      },
      {
        path: 'agents',
        name: 'agents',
        component: () => import('@/views/agents/AgentListView.vue'),
        meta: { title: '智能体' },
      },
      {
        path: 'agents/:id',
        name: 'agent-detail',
        component: () => import('@/views/agents/AgentDetailView.vue'),
        meta: { title: '智能体详情' },
      },
      {
        path: 'conversations',
        name: 'conversations',
        component: () => import('@/views/conversations/ConversationWorkspaceView.vue'),
        meta: { title: '对话' },
      },
      {
        path: 'analysis',
        name: 'analysis',
        component: () => import('@/views/analysis/AnalysisTaskView.vue'),
        meta: { title: '分析任务' },
      },
      {
        path: 'tools',
        name: 'tools',
        component: () => import('@/views/tools/ToolListView.vue'),
        meta: { title: '工具' },
      },
      {
        path: 'model-configs',
        name: 'model-configs',
        component: () => import('@/views/modelconfigs/ModelConfigListView.vue'),
        meta: { title: '模型配置' },
      },
      {
        path: 'investor/stocks',
        name: 'investor-stocks',
        component: () => import('@/views/investor/StockListView.vue'),
        meta: { title: '投资者分析' },
      },
      {
        path: 'investor/stocks/:code',
        name: 'stock-analysis',
        component: () => import('@/views/investor/StockAnalysisView.vue'),
        meta: { title: '个股分析' },
      },
      {
        path: 'investor/industries',
        name: 'industry-analysis',
        component: () => import('@/views/investor/IndustryAnalysisView.vue'),
        meta: { title: '行业分析' },
      },
    ],
  },
]

const router = createRouter({
  history: createWebHistory(),
  routes,
})

// 未登录访问业务页面时跳转登录页，登录后回到原页面。
router.beforeEach(async (to) => {
  const auth = useAuthStore()

  if (to.meta.public) {
    if (auth.isAuthenticated && to.name === 'login') {
      return { name: 'reports' }
    }
    return true
  }

  if (!auth.isAuthenticated) {
    return { name: 'login', query: { redirect: to.fullPath } }
  }

  if (!auth.user) {
    try {
      await auth.fetchMe()
    } catch {
      auth.logout()
      return { name: 'login', query: { redirect: to.fullPath } }
    }
  }
  return true
})

export default router
