<template>
  <a-layout style="min-height: 100vh">
    <a-layout-sider v-model:collapsed="collapsed" collapsible :trigger="null">
      <div class="brand">
        <span v-if="!collapsed">Ledger</span>
        <span v-else>L</span>
      </div>
      <a-menu
        v-model:selectedKeys="selectedKeys"
        theme="dark"
        mode="inline"
        :items="menuItems"
        @click="onMenuClick"
      />
    </a-layout-sider>

    <a-layout>
      <a-layout-header class="header">
        <a-tooltip :title="collapsed ? '展开菜单' : '收起菜单'">
          <span class="trigger" @click="collapsed = !collapsed">
            <MenuUnfoldOutlined v-if="collapsed" />
            <MenuFoldOutlined v-else />
          </span>
        </a-tooltip>
        <AppBreadcrumb />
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
      </a-layout-header>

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
  MenuFoldOutlined,
  MenuUnfoldOutlined,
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
const collapsed = ref(false)
const searchRef = ref<InstanceType<typeof GlobalSearch> | null>(null)

const menuItems = [
  { key: '/reports', icon: () => h(FileTextOutlined), label: '企业报告' },
  { key: '/indicators', icon: () => h(FunctionOutlined), label: '公式库' },
  { key: '/knowledge', icon: () => h(DatabaseOutlined), label: '知识库' },
  { key: '/agents', icon: () => h(RobotOutlined), label: '智能体' },
  { key: '/analysis', icon: () => h(ThunderboltOutlined), label: '分析任务' },
]

const selectedKeys = ref<string[]>([route.path])
watch(
  () => route.path,
  (path) => {
    selectedKeys.value = [path]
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
.brand {
  height: 48px;
  margin: 8px 16px;
  color: var(--text-inverse);
  font-size: var(--font-size-xl);
  font-weight: 600;
  line-height: 48px;
  text-align: center;
}

.header {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  height: var(--layout-header-height);
  padding: 0 var(--space-4);
  background: var(--bg-container);
  line-height: var(--layout-header-height);
}

.trigger {
  cursor: pointer;
  font-size: 18px;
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
</style>
