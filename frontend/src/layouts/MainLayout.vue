<template>
  <a-layout style="min-height: 100vh">
    <a-layout-header class="header">
      <div class="brand">Ledger</div>

      <a-menu
        class="nav"
        v-model:selectedKeys="selectedKeys"
        mode="horizontal"
        :items="menuItems"
        @click="onMenuClick"
      />

      <div class="header-actions">
        <a-tooltip title="全局搜索（⌘K / Ctrl + K）">
          <a-button type="text" class="header-action" @click="searchRef?.show()">
            <SearchOutlined />
          </a-button>
        </a-tooltip>
        <a-tooltip title="对话">
          <a-button
            type="text"
            class="header-action"
            :class="{ active: isConversations }"
            @click="router.push({ name: 'conversations' })"
          >
            <CustomerServiceOutlined />
          </a-button>
        </a-tooltip>
        <a-dropdown placement="bottomRight">
          <span class="user">
            <UserOutlined />
            <span class="user-name">{{ auth.displayName }}</span>
          </span>
          <template #overlay>
            <a-menu @click="onUserMenuClick">
              <a-menu-item key="tools">
                <ToolOutlined />
                <span>工具</span>
              </a-menu-item>
              <a-menu-item key="model-configs">
                <ApiOutlined />
                <span>模型配置</span>
              </a-menu-item>
              <a-menu-divider />
              <a-menu-item key="logout">退出登录</a-menu-item>
            </a-menu>
          </template>
        </a-dropdown>
      </div>
    </a-layout-header>

    <div class="subbar">
      <AppBreadcrumb />
    </div>

    <a-layout-content>
      <div class="page">
        <router-view />
      </div>
    </a-layout-content>

    <GlobalSearch ref="searchRef" />

    <a-layout-footer style="text-align: center" class="muted">
      智能财务报告分析 · DDD 智能体应用
    </a-layout-footer>
  </a-layout>
</template>

<script setup lang="ts">
import { computed, h, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  ApiOutlined,
  CustomerServiceOutlined,
  DatabaseOutlined,
  FileTextOutlined,
  FunctionOutlined,
  LineChartOutlined,
  RobotOutlined,
  SearchOutlined,
  ThunderboltOutlined,
  ToolOutlined,
  UserOutlined,
} from '@ant-design/icons-vue'
import AppBreadcrumb from '@/components/AppBreadcrumb.vue'
import GlobalSearch from '@/components/GlobalSearch.vue'
import { useAuthStore } from '@/stores/auth'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const searchRef = ref<InstanceType<typeof GlobalSearch> | null>(null)

const menuItems = [
  { key: '/reports', icon: () => h(FileTextOutlined), label: '企业报告' },
  { key: '/indicators', icon: () => h(FunctionOutlined), label: '公式库' },
  { key: '/knowledge', icon: () => h(DatabaseOutlined), label: '知识库' },
  { key: '/agents', icon: () => h(RobotOutlined), label: '智能体' },
  { key: '/analysis', icon: () => h(ThunderboltOutlined), label: '分析任务' },
  { key: '/investor/stocks', icon: () => h(LineChartOutlined), label: '投资者分析' },
]

/** 详情页归到所属菜单项，否则 /investor/stocks/:code 会让父级高亮丢失。 */
function menuKeyOf(path: string): string {
  return path.startsWith('/investor/') ? '/investor/stocks' : path
}

const selectedKeys = ref<string[]>([menuKeyOf(route.path)])
watch(
  () => route.path,
  (path) => {
    selectedKeys.value = [menuKeyOf(path)]
  },
)

const isConversations = computed(() => route.path.startsWith('/conversations'))

function onMenuClick({ key }: { key: string }) {
  if (key !== route.path) router.push(key)
}

function onUserMenuClick({ key }: { key: string }) {
  if (key === 'tools') {
    router.push({ name: 'tools' })
    return
  }
  if (key === 'model-configs') {
    router.push({ name: 'model-configs' })
    return
  }
  if (key === 'logout') {
    auth.logout()
    router.replace({ name: 'login' })
  }
}
</script>

<style scoped>
.header {
  position: sticky;
  top: 0;
  z-index: 20;
  display: flex;
  align-items: center;
  gap: var(--space-6);
  height: var(--layout-header-height);
  padding: 0 var(--space-6);
  background: var(--bg-container);
  border-bottom: 1px solid var(--border-color);
}

.brand {
  color: var(--color-primary);
  font-size: var(--font-size-xl);
  font-weight: 700;
  letter-spacing: 0.5px;
  white-space: nowrap;
}

.nav {
  flex: 1;
  min-width: 0;
  background: transparent;
  border-bottom: none;
  line-height: var(--layout-header-height);
}

.nav :deep(.ant-menu-item) {
  line-height: var(--layout-header-height);
}

.header-actions {
  display: flex;
  gap: var(--space-2);
  align-items: center;
}

.header-action {
  display: flex;
  align-items: center;
  font-size: var(--font-size-lg);
}

.header-action.active {
  color: var(--color-primary);
  background: var(--bg-active);
}

.user {
  display: flex;
  gap: 6px;
  align-items: center;
  padding: 4px 8px;
  border-radius: 6px;
  cursor: pointer;
}

.user:hover {
  background: var(--bg-hover);
}

.user-name {
  max-width: 160px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.subbar {
  display: flex;
  align-items: center;
  height: 40px;
  padding: 0 var(--space-6);
  background: var(--bg-container);
  border-bottom: 1px solid var(--border-color-split);
}
</style>
