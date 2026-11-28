<template>
  <div>
    <PageHeader title="知识库" subtitle="知识库管理、文档切片与语义检索">
      <a-button v-if="activeTab === 'bases'" type="primary" @click="createOpen = true">
        创建知识库
      </a-button>
    </PageHeader>

    <a-tabs v-model:activeKey="activeTab">
      <a-tab-pane key="bases" tab="知识库">
        <a-card>
          <AsyncState
            :loading="loading"
            :error="loadError"
            :empty="!rows.length"
            variant="table"
            empty-text="暂无知识库"
            @retry="load"
          >
            <DataTable
              :columns="columns"
              :data-source="rows"
              :pagination="pagination"
              row-key="KnowledgeBaseID"
              :row-class-name="rowClass"
              @change="onTableChange"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'actions'">
                  <a-button size="small" @click="select(record.KnowledgeBaseID)">查看文档</a-button>
                </template>
              </template>
            </DataTable>
          </AsyncState>
        </a-card>

        <a-card v-if="detail" style="margin-top: 16px">
          <template #title>
            {{ detail.Name }} 的文档
            <a-tag style="margin-left: 8px">{{ detail.Documents.length }} 篇</a-tag>
          </template>
          <template #extra>
            <a-button type="primary" size="small" @click="openAddDoc">新增文档</a-button>
          </template>
          <a-empty v-if="!detail.Documents.length" description="暂无文档" />
          <DataTable
            v-else
            :columns="docColumns"
            :data-source="detail.Documents"
            row-key="DocumentID"
            size="small"
            :pagination="false"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'Status'">
                <StatusTag :status="record.Status" />
              </template>
              <template v-else-if="column.key === 'actions'">
                <a-space :size="4">
                  <a-button size="small" type="link" @click="openPreview(record.DocumentID)">
                    预览
                  </a-button>
                  <a-button size="small" type="link" @click="openReindex(record.DocumentID)">
                    重建索引
                  </a-button>
                  <a-popconfirm
                    title="确定删除该文档？切片与向量会一并删除，且不可恢复。"
                    ok-text="删除"
                    cancel-text="取消"
                    @confirm="deleteDoc(record.DocumentID)"
                  >
                    <a-button size="small" type="link" danger>删除</a-button>
                  </a-popconfirm>
                </a-space>
              </template>
            </template>
          </DataTable>
        </a-card>
      </a-tab-pane>

      <a-tab-pane key="search" tab="语义检索">
        <a-card>
          <a-form layout="vertical" @submit.prevent>
            <a-form-item label="查询">
              <a-textarea
                v-model:value="searchForm.query"
                :rows="2"
                placeholder="输入自然语言问题"
                @keydown="onKeydown"
              />
            </a-form-item>
            <a-row :gutter="16">
              <a-col :md="16">
                <a-form-item label="知识库（不选则检索全部）">
                  <a-select
                    v-model:value="searchForm.knowledgeBaseIds"
                    mode="multiple"
                    :options="kbOptions"
                    placeholder="可多选"
                  />
                </a-form-item>
              </a-col>
              <a-col :md="8">
                <a-form-item label="TopK">
                  <a-input-number
                    v-model:value="searchForm.topK"
                    :min="1"
                    :max="50"
                    style="width: 100%"
                  />
                </a-form-item>
              </a-col>
            </a-row>
            <a-button type="primary" :loading="searching" @click="search">检索</a-button>
          </a-form>
        </a-card>

        <a-card v-if="searched" title="检索结果" style="margin-top: 16px">
          <a-empty v-if="!chunks.length" description="未命中任何切片" />
          <a-list v-else :data-source="chunks" item-layout="vertical">
            <template #renderItem="{ item }">
              <a-list-item>
                <a-list-item-meta>
                  <template #title>
                    <a-space>
                      <a-tag color="blue">
                        score {{ formatNumber(item.Score, { decimals: 4 }) }}
                      </a-tag>
                      <span class="muted">文档 {{ item.DocumentID }}</span>
                    </a-space>
                  </template>
                </a-list-item-meta>
                <div class="pre-wrap">{{ item.Content }}</div>
              </a-list-item>
            </template>
          </a-list>
        </a-card>
      </a-tab-pane>
    </a-tabs>

    <a-modal v-model:open="createOpen" title="创建知识库" :confirm-loading="submitting" @ok="createKB">
      <a-form layout="vertical">
        <a-form-item label="名称" required>
          <a-input v-model:value="kbForm.name" />
        </a-form-item>
        <a-form-item label="描述">
          <a-input v-model:value="kbForm.description" />
        </a-form-item>
        <a-form-item label="Embedding 模型">
          <a-input v-model:value="kbForm.embeddingModel" placeholder="留空使用服务端默认" />
        </a-form-item>
        <a-form-item label="向量维度">
          <a-input-number v-model:value="kbForm.dimension" :min="1" style="width: 100%" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="docOpen" title="新增文档" :confirm-loading="submitting" @ok="addDoc">
      <a-form layout="vertical">
        <a-form-item label="标题">
          <a-input v-model:value="docForm.title" />
        </a-form-item>
        <a-form-item label="来源类型">
          <a-select v-model:value="docForm.sourceKind">
            <a-select-option value="file">文件</a-select-option>
            <a-select-option value="url">链接</a-select-option>
            <a-select-option value="report">报告</a-select-option>
          </a-select>
        </a-form-item>
        <a-form-item label="来源引用 ID" required>
          <a-input v-model:value="docForm.sourceRefId" :placeholder="sourceRefPlaceholder" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="reindexOpen" title="重建索引" :confirm-loading="submitting" @ok="reindex">
      <a-form layout="vertical">
        <a-form-item label="新的正文（留空则沿用现有切片）">
          <a-textarea v-model:value="reindexText" :rows="6" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-drawer
      v-model:open="previewOpen"
      :title="previewDoc?.Title || '文档预览'"
      width="720"
      placement="right"
    >
      <a-spin :spinning="previewLoading">
        <template v-if="previewDoc">
          <a-descriptions :column="2" size="small" style="margin-bottom: 12px">
            <a-descriptions-item label="来源">
              {{ previewDoc.SourceKind }}
              <template v-if="previewDoc.SourceRefID"> · {{ previewDoc.SourceRefID }}</template>
            </a-descriptions-item>
            <a-descriptions-item label="切片数">{{ previewDoc.ChunkCount }}</a-descriptions-item>
            <a-descriptions-item label="状态">
              <StatusTag :status="previewDoc.Status" />
            </a-descriptions-item>
            <a-descriptions-item label="更新时间">
              {{ formatTime(previewDoc.UpdatedAt) }}
            </a-descriptions-item>
          </a-descriptions>

          <a-tabs v-model:activeKey="previewTab">
            <a-tab-pane key="content" tab="原文">
              <a-empty v-if="!previewDoc.Content" description="该文档没有可预览的原文" />
              <div v-else class="preview-content">{{ previewDoc.Content }}</div>
            </a-tab-pane>
            <a-tab-pane key="chunks" :tab="`切片（${previewDoc.Chunks.length}）`">
              <a-empty v-if="!previewDoc.Chunks.length" description="暂无切片" />
              <a-list v-else :data-source="previewDoc.Chunks" item-layout="vertical" size="small">
                <template #renderItem="{ item }">
                  <a-list-item>
                    <template #title>
                      <a-space wrap>
                        <a-tag color="blue">#{{ item.Index }}</a-tag>
                        <a-tag v-if="item.TokenCount">{{ item.TokenCount }} tokens</a-tag>
                        <a-tag v-for="(v, k) in item.Metadata" :key="k">{{ k }}={{ v }}</a-tag>
                      </a-space>
                    </template>
                    <div class="pre-wrap">{{ item.Content }}</div>
                  </a-list-item>
                </template>
              </a-list>
            </a-tab-pane>
          </a-tabs>
        </template>
      </a-spin>
    </a-drawer>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { computed, onMounted, reactive, ref } from 'vue'
import { useRoute } from 'vue-router'

import { knowledgeApi } from '@/api/knowledge'
import DataTable from '@/components/DataTable.vue'
import AsyncState from '@/components/AsyncState.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatusTag from '@/components/StatusTag.vue'
import { COL_WIDTH, tablePagination } from '@/design/table'
import type {
  KnowledgeBaseDetail,
  KnowledgeBaseSummary,
  KnowledgeDocumentDetail,
  SearchChunk,
} from '@/types'
import { formatNumber } from '@/utils/number'

const route = useRoute()

const activeTab = ref<'bases' | 'search'>('bases')

const columns = [
  { title: '名称', dataIndex: 'Name', key: 'Name', width: 200 },
  {
    title: '描述',
    dataIndex: 'Description',
    key: 'Description',
    width: COL_WIDTH.description,
    ellipsis: true,
  },
  {
    title: 'Embedding',
    dataIndex: 'EmbeddingModel',
    key: 'EmbeddingModel',
    width: 200,
    ellipsis: true,
  },
  {
    title: '维度',
    dataIndex: 'Dimension',
    key: 'Dimension',
    width: COL_WIDTH.small,
    align: 'right',
    className: 'num',
  },
  {
    title: '文档数',
    dataIndex: 'DocumentCount',
    key: 'DocumentCount',
    width: COL_WIDTH.small,
    align: 'right',
    className: 'num',
  },
  { title: '操作', key: 'actions', width: COL_WIDTH.actions },
]

const docColumns = [
  { title: '标题', dataIndex: 'Title', key: 'Title', width: COL_WIDTH.nameWide, ellipsis: true },
  { title: '来源', dataIndex: 'SourceKind', key: 'SourceKind', width: 100 },
  { title: '状态', dataIndex: 'Status', key: 'Status', width: COL_WIDTH.status },
  {
    title: '切片数',
    dataIndex: 'ChunkCount',
    key: 'ChunkCount',
    width: COL_WIDTH.small,
    align: 'right',
    className: 'num',
  },
  { title: '操作', key: 'actions', width: 220 },
]

const rows = ref<KnowledgeBaseSummary[]>([])
const loading = ref(false)
const loadError = ref('')
const total = ref(0)
const query = reactive({ offset: 0, limit: 10 })
const selectedId = ref('')

const pagination = computed(() =>
  tablePagination(total.value, Math.floor(query.offset / query.limit) + 1, query.limit),
)

const detail = ref<KnowledgeBaseDetail | null>(null)

function rowClass(record: KnowledgeBaseSummary) {
  return record.KnowledgeBaseID === selectedId.value ? 'ant-table-row-selected' : ''
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const res = await knowledgeApi.list({ offset: query.offset, limit: query.limit })
    rows.value = res.KnowledgeBases ?? []
    total.value = res.Total ?? 0
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    loading.value = false
  }
}

function onTableChange(p: { current?: number; pageSize?: number }) {
  const pageSize = p.pageSize ?? query.limit
  query.limit = pageSize
  query.offset = ((p.current ?? 1) - 1) * pageSize
  void load()
}

async function select(id: string) {
  selectedId.value = id
  detail.value = await knowledgeApi.get(id)
}

// 创建知识库
const createOpen = ref(false)
const submitting = ref(false)
const kbForm = reactive({ name: '', description: '', embeddingModel: '', dimension: 1536 })

async function createKB() {
  submitting.value = true
  try {
    await knowledgeApi.create({
      name: kbForm.name,
      description: kbForm.description,
      embeddingModel: kbForm.embeddingModel || undefined,
      dimension: kbForm.dimension,
    })
    message.success('已创建知识库')
    createOpen.value = false
    kbForm.name = ''
    kbForm.description = ''
    await Promise.all([load(), loadKbOptions()])
  } finally {
    submitting.value = false
  }
}

// 新增文档
const docOpen = ref(false)
const docForm = reactive({ title: '', sourceKind: 'file', sourceRefId: '' })

// 正文由服务端按来源类型读取，这里只提示每种来源该填什么
const sourceRefPlaceholder = computed(() =>
  docForm.sourceKind === 'url'
    ? '文档链接，如 https://example.com/report'
    : docForm.sourceKind === 'report'
      ? '已入库的报告 ID'
      : '上传文件的存储路径',
)

function openAddDoc() {
  docOpen.value = true
}

async function addDoc() {
  if (!detail.value) return
  if (!docForm.sourceRefId.trim()) {
    message.warning('请填写来源引用 ID，正文会按来源类型由服务端读取')
    return
  }
  submitting.value = true
  try {
    await knowledgeApi.addDocument(detail.value.KnowledgeBaseID, {
      title: docForm.title,
      sourceKind: docForm.sourceKind,
      sourceRefId: docForm.sourceRefId,
    })
    message.success('已新增文档并建立索引')
    docOpen.value = false
    docForm.title = ''
    docForm.sourceRefId = ''
    await select(detail.value.KnowledgeBaseID)
  } finally {
    submitting.value = false
  }
}

// 重建索引
const reindexOpen = ref(false)
const reindexText = ref('')
const reindexDocId = ref('')

function openReindex(docId: string) {
  reindexDocId.value = docId
  reindexText.value = ''
  reindexOpen.value = true
}

async function reindex() {
  submitting.value = true
  try {
    await knowledgeApi.reindex(reindexDocId.value, reindexText.value || undefined)
    message.success('已重建索引')
    reindexOpen.value = false
    if (detail.value) await select(detail.value.KnowledgeBaseID)
  } finally {
    submitting.value = false
  }
}

async function deleteDoc(docId: string) {
  try {
    await knowledgeApi.deleteDocument(docId)
    message.success('已删除文档')
    if (detail.value) await select(detail.value.KnowledgeBaseID)
    await load()
  } catch (err) {
    // 删除失败要明确告知，而不是让列表「静默未变」
    message.error(`删除失败：${(err as Error).message || '请稍后重试'}`)
  }
}

// 文档预览：原文 + 切片
const previewOpen = ref(false)
const previewLoading = ref(false)
const previewTab = ref<'content' | 'chunks'>('content')
const previewDoc = ref<KnowledgeDocumentDetail | null>(null)

async function openPreview(docId: string) {
  previewOpen.value = true
  previewLoading.value = true
  previewTab.value = 'content'
  previewDoc.value = null
  try {
    previewDoc.value = await knowledgeApi.getDocument(docId)
  } finally {
    previewLoading.value = false
  }
}

function formatTime(v: string) {
  if (!v) return '—'
  return new Date(v).toLocaleString('zh-CN', { hour12: false })
}

// 语义检索
const searchForm = reactive({
  query: '',
  knowledgeBaseIds: [] as string[],
  topK: 5,
})
const chunks = ref<SearchChunk[]>([])
const searching = ref(false)
const searched = ref(false)
const kbOptions = ref<{ label: string; value: string }[]>([])

async function loadKbOptions() {
  const res = await knowledgeApi.list({ limit: 200 })
  kbOptions.value = (res.KnowledgeBases ?? []).map((k) => ({
    label: k.Name,
    value: k.KnowledgeBaseID,
  }))
}

async function search() {
  if (!searchForm.query.trim()) return
  searching.value = true
  try {
    const res = await knowledgeApi.search({
      query: searchForm.query,
      knowledgeBaseIds: searchForm.knowledgeBaseIds,
      topK: searchForm.topK,
    })
    chunks.value = res.Chunks ?? []
    searched.value = true
  } finally {
    searching.value = false
  }
}

function onKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    e.preventDefault()
    void search()
  }
}

onMounted(async () => {
  await load()
  void loadKbOptions()
  // 支持从全局搜索跳转直接打开某个知识库：/knowledge?kb=xxx
  const kb = route.query.kb
  if (typeof kb === 'string' && kb) {
    await select(kb)
  }
})
</script>

<style scoped>
.preview-content {
  max-height: calc(100vh - 240px);
  overflow: auto;
  color: rgba(0, 0, 0, 0.82);
  font-size: 13px;
  line-height: 1.75;
  white-space: pre-wrap;
  word-break: break-word;
}
</style>
