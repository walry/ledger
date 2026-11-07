<template>
  <div>
    <PageHeader title="模型配置" subtitle="按用途配置对话、Embedding 与重排模型，可分别指定厂商">
      <a-button type="primary" @click="openCreate">新建配置</a-button>
    </PageHeader>

    <a-card>
      <a-radio-group v-model:value="usage" button-style="solid" @change="onUsageChange">
        <a-radio-button value="chat">对话</a-radio-button>
        <a-radio-button value="embedding">Embedding</a-radio-button>
        <a-radio-button value="rerank">重排</a-radio-button>
      </a-radio-group>

      <AsyncState
        :loading="loading"
        :error="loadError"
        :empty="!rows.length"
        variant="table"
        empty-text="暂无模型配置"
        @retry="load"
      >
        <DataTable
          class="mt"
          :columns="columns"
          :data-source="rows"
          :pagination="pagination"
          row-key="ConfigID"
          @change="onTableChange"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'Active'">
              <a-tag :color="record.Active ? 'green' : 'default'">
                {{ record.Active ? '生效中' : '未生效' }}
              </a-tag>
            </template>
            <template v-else-if="column.key === 'Enabled'">
              <a-tag :color="record.Enabled ? 'blue' : 'default'">
                {{ record.Enabled ? '启用' : '停用' }}
              </a-tag>
            </template>
            <template v-else-if="column.key === 'actions'">
              <a-space>
                <a-button
                  v-if="!record.Active"
                  size="small"
                  :disabled="!record.Enabled || record.System"
                  @click="activate(record)"
                >
                  设为生效
                </a-button>
                <a-tooltip v-if="record.System" title="系统默认配置对所有用户共享，不可修改">
                  <a-button size="small" disabled>编辑</a-button>
                </a-tooltip>
                <a-button v-else size="small" @click="openEdit(record)">编辑</a-button>
              </a-space>
            </template>
          </template>
        </DataTable>
      </AsyncState>
    </a-card>

    <a-modal
      v-model:open="modalOpen"
      :title="editing ? '编辑模型配置' : '新建模型配置'"
      :confirm-loading="submitting"
      @ok="submit"
    >
      <a-form layout="vertical">
        <template v-if="!editing">
          <a-form-item label="名称" required>
            <a-input v-model:value="form.name" />
          </a-form-item>
          <a-form-item label="用途" required>
            <a-select v-model:value="form.usage" @change="onFormUsageChange">
              <a-select-option value="chat">对话</a-select-option>
              <a-select-option value="embedding">Embedding</a-select-option>
              <a-select-option value="rerank">重排</a-select-option>
            </a-select>
          </a-form-item>
        </template>
        <a-form-item label="供应商" required>
          <a-select v-model:value="form.provider" :disabled="editing">
            <a-select-option v-for="p in providerOptions" :key="p.value" :value="p.value">
              {{ p.label }}
            </a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="Base URL">
          <a-input v-model:value="form.baseUrl" :placeholder="baseURLPlaceholder" />
        </a-form-item>
        <a-form-item :label="editing ? 'API Key（留空表示不修改）' : 'API Key'">
          <a-input-password v-model:value="form.apiKey" />
        </a-form-item>
        <a-form-item label="模型名" required>
          <a-input v-model:value="form.model" :placeholder="modelPlaceholder" />
        </a-form-item>
        <a-form-item v-if="form.usage === 'embedding'" label="向量维度" required>
          <a-input-number v-model:value="form.dimension" :min="1" style="width: 100%" />
        </a-form-item>
        <template v-if="form.usage === 'chat'">
          <a-row :gutter="16">
            <a-col :span="12">
              <a-form-item label="Temperature">
                <a-input-number v-model:value="form.temperature" :min="0" :max="2" :step="0.1" style="width: 100%" />
              </a-form-item>
            </a-col>
            <a-col :span="12">
              <a-form-item label="Top P">
                <a-input-number v-model:value="form.topP" :min="0" :max="1" :step="0.05" style="width: 100%" />
              </a-form-item>
            </a-col>
          </a-row>
          <a-form-item label="Max Tokens">
            <a-input-number v-model:value="form.maxTokens" :min="1" style="width: 100%" />
          </a-form-item>
        </template>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, onMounted, reactive, ref } from 'vue'

import { modelConfigsApi } from '@/api/modelConfigs'
import AsyncState from '@/components/AsyncState.vue'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import { COL_WIDTH, tablePagination } from '@/design/table'
import type { ModelConfig, ModelParameters } from '@/types'

type Usage = 'chat' | 'embedding' | 'rerank'

const usage = ref<Usage>('chat')

const providerOptionsByUsage: Record<Usage, { label: string; value: string }[]> = {
  chat: [
    { label: 'OpenAI', value: 'openai' },
    { label: 'Anthropic', value: 'anthropic' },
    { label: 'OpenAI 兼容', value: 'openai_compatible' },
  ],
  embedding: [
    { label: 'OpenAI', value: 'openai' },
    { label: 'OpenAI 兼容', value: 'openai_compatible' },
  ],
  rerank: [
    { label: 'Cohere', value: 'cohere' },
    { label: 'Jina', value: 'jina' },
    { label: '重排兼容', value: 'rerank_compatible' },
  ],
}

const columns = computed(() => {
  const cols: {
    title: string
    dataIndex?: string
    key: string
    width?: number
    ellipsis?: boolean
    align?: 'left' | 'center' | 'right'
  }[] = [
    { title: '名称', dataIndex: 'Name', key: 'Name', width: 180 },
    { title: '供应商', dataIndex: 'Provider', key: 'Provider', width: 140 },
    { title: '模型', dataIndex: 'Model', key: 'Model', width: COL_WIDTH.nameWide, ellipsis: true },
  ]
  if (usage.value === 'embedding') {
    cols.push({ title: '维度', dataIndex: 'Dimension', key: 'Dimension', width: 100, align: 'right' })
  }
  cols.push(
    { title: '生效', key: 'Active', width: 100, align: 'center' },
    { title: '状态', key: 'Enabled', width: COL_WIDTH.small, align: 'center' },
    { title: '操作', key: 'actions', width: 190 },
  )
  return cols
})

const rows = ref<ModelConfig[]>([])
const loading = ref(false)
const loadError = ref('')
const total = ref(0)
const vectorDimension = ref(1536)
const query = reactive({ offset: 0, limit: 10 })

const pagination = computed(() =>
  tablePagination(total.value, Math.floor(query.offset / query.limit) + 1, query.limit),
)

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await modelConfigsApi.list({
      usage: usage.value,
      offset: query.offset,
      limit: query.limit,
    })
    rows.value = res.Configs ?? []
    total.value = res.Total ?? 0
    if (res.VectorDimension) vectorDimension.value = res.VectorDimension
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    loading.value = false
  }
}

function onUsageChange() {
  query.offset = 0
  void load()
}

function onTableChange(p: { current?: number; pageSize?: number }) {
  const pageSize = p.pageSize ?? query.limit
  query.limit = pageSize
  query.offset = ((p.current ?? 1) - 1) * pageSize
  void load()
}

const modalOpen = ref(false)
const submitting = ref(false)
const editing = ref(false)
const editingId = ref('')
const form = reactive({
  name: '',
  usage: 'chat' as Usage,
  provider: 'openai',
  baseUrl: '',
  apiKey: '',
  model: '',
  dimension: 1536,
  temperature: 0.3,
  topP: 1,
  maxTokens: 2048,
})

const providerOptions = computed(() => providerOptionsByUsage[form.usage])

const baseURLPlaceholder = computed(() => {
  switch (form.provider) {
    case 'anthropic':
      return 'https://api.anthropic.com'
    case 'cohere':
      return 'https://api.cohere.com'
    case 'jina':
      return 'https://api.jina.ai/v1'
    default:
      return 'https://api.openai.com/v1'
  }
})

const modelPlaceholder = computed(() => {
  switch (form.usage) {
    case 'embedding':
      return 'text-embedding-3-small'
    case 'rerank':
      return 'rerank-v3.5'
    default:
      return 'gpt-4o-mini'
  }
})

function resetForm() {
  form.name = ''
  form.usage = usage.value
  form.provider = providerOptionsByUsage[form.usage][0].value
  form.baseUrl = ''
  form.apiKey = ''
  form.model = ''
  form.dimension = vectorDimension.value
  form.temperature = 0.3
  form.topP = 1
  form.maxTokens = 2048
}

function onFormUsageChange() {
  if (!providerOptions.value.some((p) => p.value === form.provider)) {
    form.provider = providerOptions.value[0].value
  }
}

function openCreate() {
  editing.value = false
  editingId.value = ''
  resetForm()
  modalOpen.value = true
}

function openEdit(record: ModelConfig) {
  editing.value = true
  editingId.value = record.ConfigID
  form.name = record.Name
  form.usage = (record.Usage as Usage) || usage.value
  form.provider = record.Provider
  form.baseUrl = record.BaseURL
  form.apiKey = ''
  form.model = record.Model
  form.dimension = record.Dimension || vectorDimension.value
  form.temperature = record.Parameters?.Temperature ?? 0.3
  form.topP = record.Parameters?.TopP ?? 1
  form.maxTokens = record.Parameters?.MaxTokens ?? 2048
  modalOpen.value = true
}

function buildParameters(): ModelParameters {
  return {
    Temperature: form.temperature,
    TopP: form.topP,
    MaxTokens: form.maxTokens,
    PresencePenalty: 0,
    FrequencyPenalty: 0,
    Stop: [],
  }
}

async function submit() {
  submitting.value = true
  try {
    const parameters = form.usage === 'chat' ? buildParameters() : undefined
    const dimension = form.usage === 'embedding' ? form.dimension : undefined
    if (editing.value) {
      await modelConfigsApi.update(editingId.value, {
        usage: form.usage,
        baseUrl: form.baseUrl,
        apiKey: form.apiKey || undefined,
        model: form.model,
        dimension,
        parameters,
      })
      message.success('已更新')
    } else {
      await modelConfigsApi.create({
        name: form.name,
        usage: form.usage,
        provider: form.provider,
        baseUrl: form.baseUrl,
        apiKey: form.apiKey,
        model: form.model,
        dimension,
        parameters,
      })
      message.success('已创建')
    }
    modalOpen.value = false
    await load()
  } finally {
    submitting.value = false
  }
}

async function activate(record: ModelConfig) {
  await modelConfigsApi.activate(record.ConfigID)
  message.success('已设为生效配置')
  await load()
}

onMounted(load)
</script>

<style scoped>
.mt {
  margin-top: 16px;
}
</style>
