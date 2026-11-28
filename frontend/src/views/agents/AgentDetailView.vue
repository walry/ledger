<template>
  <div>
    <PageHeader :title="detail?.Name || '智能体详情'" :subtitle="detail?.AgentID">
      <a-button @click="goBack">返回</a-button>
      <template v-if="!detail?.IsSystem">
        <a-button @click="newVersion">派生新版本</a-button>
        <a-button @click="rollback">回滚</a-button>
        <a-button type="primary" :disabled="!canEdit" @click="publish">发布</a-button>
      </template>
      <a-tag v-else color="blue">系统内置</a-tag>
    </PageHeader>

    <a-spin :spinning="loading">
      <a-descriptions v-if="detail" bordered :column="2">
        <a-descriptions-item label="状态"><StatusTag :status="detail.Status" /></a-descriptions-item>
        <a-descriptions-item label="版本">
          v{{ detail.Version }}（父版本 {{ detail.ParentVersion || '-' }}）
        </a-descriptions-item>
        <a-descriptions-item label="模型">
          <template v-if="detail.IsSystem && !detail.Model">跟随当前激活的对话模型</template>
          <template v-else>{{ detail.Model }}（{{ detail.Provider }}）</template>
        </a-descriptions-item>
        <a-descriptions-item label="模型配置">{{ detail.ModelConfigID || '-' }}</a-descriptions-item>
        <a-descriptions-item label="最大步数">{{ detail.MaxSteps }}</a-descriptions-item>
        <a-descriptions-item label="检索 TopK">{{ detail.RetrievalTopK }}</a-descriptions-item>
        <a-descriptions-item label="关联知识库" :span="2">
          <a-space v-if="detail.KnowledgeBaseIDs?.length" wrap>
            <a-tag v-for="kb in detail.KnowledgeBaseIDs" :key="kb">{{ kb }}</a-tag>
          </a-space>
          <span v-else class="muted">-</span>
        </a-descriptions-item>
        <a-descriptions-item label="系统提示词" :span="2">
          <div class="pre-wrap">{{ detail.SystemPrompt }}</div>
          <a-button v-if="canEdit" size="small" type="link" style="padding: 0" @click="openPrompt">
            编辑
          </a-button>
          <div v-else-if="!detail.IsSystem" class="muted">已发布，派生新版本后可编辑</div>
        </a-descriptions-item>
      </a-descriptions>

      <a-row :gutter="16" style="margin-top: 16px">
        <a-col :md="12">
          <a-card title="技能绑定">
            <template v-if="canEdit" #extra>
              <a-button size="small" @click="skillOpen = true">添加技能</a-button>
            </template>
            <DataTable
              :columns="skillColumns"
              :data-source="detail?.Skills ?? []"
              row-key="SkillID"
              size="small"
              :pagination="false"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'actions'">
                  <a-popconfirm
                    v-if="canEdit"
                    title="解绑该技能？"
                    ok-text="解绑"
                    cancel-text="取消"
                    @confirm="unbindSkill(record.SkillID)"
                  >
                    <a-button size="small" type="link" danger>解绑</a-button>
                  </a-popconfirm>
                </template>
              </template>
            </DataTable>
          </a-card>
        </a-col>
        <a-col :md="12">
          <a-card title="工具绑定">
            <template v-if="canEdit" #extra>
              <a-button size="small" @click="openBindTool">添加工具</a-button>
            </template>
            <DataTable
              :columns="toolColumns"
              :data-source="detail?.Tools ?? []"
              row-key="ToolID"
              size="small"
              :pagination="false"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'actions'">
                  <a-popconfirm
                    v-if="canEdit"
                    title="解绑该工具？"
                    ok-text="解绑"
                    cancel-text="取消"
                    @confirm="unbindTool(record.ToolID)"
                  >
                    <a-button size="small" type="link" danger>解绑</a-button>
                  </a-popconfirm>
                </template>
              </template>
            </DataTable>
          </a-card>
        </a-col>
      </a-row>
    </a-spin>

    <a-modal
      v-model:open="promptOpen"
      title="编辑系统提示词"
      width="720px"
      :confirm-loading="submitting"
      @ok="submitPrompt"
    >
      <a-form layout="vertical">
        <a-form-item label="系统提示词" required :extra="promptHint">
          <a-textarea v-model:value="promptForm.systemPrompt" :rows="10" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="skillOpen" title="绑定技能" :confirm-loading="submitting" @ok="submitSkill">
      <a-form layout="vertical">
        <a-form-item label="技能 ID" required>
          <a-input v-model:value="skillForm.skillId" />
        </a-form-item>
        <a-form-item label="版本">
          <a-input-number v-model:value="skillForm.version" :min="1" style="width: 100%" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="toolOpen" title="绑定工具" :confirm-loading="submitting" @ok="submitTool">
      <a-form layout="vertical">
        <a-form-item label="工具" required>
          <a-select v-model:value="toolForm.toolId" :options="toolOptions" placeholder="选择工具" />
        </a-form-item>
        <a-form-item label="版本">
          <a-input-number v-model:value="toolForm.version" :min="1" style="width: 100%" />
        </a-form-item>
        <a-form-item label="配置（JSON，可选）">
          <a-textarea v-model:value="toolForm.config" :rows="4" placeholder='{"key":"value"}' />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { agentsApi } from '@/api/agents'
import { toolsApi } from '@/api/tools'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatusTag from '@/components/StatusTag.vue'
import { useBreadcrumbStore } from '@/stores/breadcrumb'
import type { AgentDetail } from '@/types'

const route = useRoute()
const router = useRouter()
const id = route.params.id as string

const skillColumns = [
  { title: '技能 ID', dataIndex: 'SkillID', key: 'SkillID', width: 220, ellipsis: true },
  { title: '版本', dataIndex: 'Version', key: 'Version', width: 80, align: 'center' },
  { title: '启用', dataIndex: 'Enabled', key: 'Enabled', width: 80, align: 'center' },
  { title: '操作', key: 'actions', width: 90 },
]
const toolColumns = [
  { title: '工具 ID', dataIndex: 'ToolID', key: 'ToolID', width: 220, ellipsis: true },
  { title: '版本', dataIndex: 'Version', key: 'Version', width: 80, align: 'center' },
  { title: '启用', dataIndex: 'Enabled', key: 'Enabled', width: 80, align: 'center' },
  { title: '操作', key: 'actions', width: 90 },
]

const detail = ref<AgentDetail | null>(null)
const loading = ref(false)
const submitting = ref(false)
// 仅草稿态的自定义智能体可编辑；系统内置只读，已发布需先派生新版本
const canEdit = computed(() => !detail.value?.IsSystem && detail.value?.Status === 'draft')
// 面包屑末级显示智能体真实名称
const breadcrumb = useBreadcrumbStore()
watch(
  detail,
  (d) => breadcrumb.setLeaf(d?.Name ?? ''),
  { immediate: true },
)
onUnmounted(() => breadcrumb.clear())

async function load() {
  loading.value = true
  try {
    detail.value = await agentsApi.get(id)
  } finally {
    loading.value = false
  }
}

async function publish() {
  await agentsApi.publish(id)
  message.success('已发布')
  await load()
}

async function newVersion() {
  const res = await agentsApi.newVersion(id)
  message.success(`已派生 v${res.version}`)
  router.push(`/agents/${res.agentId}`)
}

async function rollback() {
  const res = await agentsApi.rollback(id)
  message.success(`已回滚为 v${res.version}（新草稿）`)
  router.push(`/agents/${res.agentId}`)
}

// 系统提示词
const promptHint = '支持 {{变量}} 模板语法（如 {{current_time}}）；发布后配置冻结，需派生新版本再改'
const promptOpen = ref(false)
const promptForm = reactive({ systemPrompt: '' })

function openPrompt() {
  promptForm.systemPrompt = detail.value?.SystemPrompt ?? ''
  promptOpen.value = true
}

async function submitPrompt() {
  if (!promptForm.systemPrompt.trim()) {
    message.warning('系统提示词不能为空')
    return
  }
  submitting.value = true
  try {
    await agentsApi.updateSystemPrompt(id, promptForm.systemPrompt)
    message.success('已更新系统提示词')
    promptOpen.value = false
    await load()
  } finally {
    submitting.value = false
  }
}

// 技能
const skillOpen = ref(false)
const skillForm = reactive({ skillId: '', version: 1 })

async function submitSkill() {
  if (!skillForm.skillId.trim()) {
    message.warning('请填写技能 ID')
    return
  }
  submitting.value = true
  try {
    await agentsApi.addSkill(id, { skillId: skillForm.skillId.trim(), version: skillForm.version })
    message.success('已绑定技能')
    skillOpen.value = false
    skillForm.skillId = ''
    await load()
  } finally {
    submitting.value = false
  }
}

async function unbindSkill(skillId: string) {
  await agentsApi.removeSkill(id, skillId)
  message.success('已解绑技能')
  await load()
}

// 工具
const toolOpen = ref(false)
const toolForm = reactive({ toolId: undefined as string | undefined, version: 1, config: '' })
const toolOptions = ref<{ label: string; value: string }[]>([])

async function openBindTool() {
  if (toolOptions.value.length === 0) {
    const res = await toolsApi.list({ limit: 200 })
    toolOptions.value = (res.Tools ?? []).map((t) => ({ label: t.Name, value: t.ToolID }))
  }
  toolOpen.value = true
}

async function submitTool() {
  if (!toolForm.toolId) {
    message.warning('请选择工具')
    return
  }
  let config: Record<string, string> | undefined
  if (toolForm.config.trim()) {
    try {
      config = JSON.parse(toolForm.config) as Record<string, string>
    } catch {
      message.error('配置不是合法 JSON')
      return
    }
  }
  submitting.value = true
  try {
    await agentsApi.bindTool(id, {
      toolId: toolForm.toolId,
      version: toolForm.version,
      config,
    })
    message.success('已绑定工具')
    toolOpen.value = false
    toolForm.toolId = undefined
    toolForm.config = ''
    await load()
  } finally {
    submitting.value = false
  }
}

async function unbindTool(toolId: string) {
  await agentsApi.unbindTool(id, toolId)
  message.success('已解绑工具')
  await load()
}

function goBack() {
  router.push('/agents')
}

onMounted(load)
</script>
