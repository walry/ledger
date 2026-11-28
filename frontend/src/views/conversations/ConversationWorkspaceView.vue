<template>
  <div>
    <PageHeader title="对话" subtitle="会话记录与流式问答">
      <a-tooltip :title="listCollapsed ? '展开会话列表' : '收起会话列表'">
        <a-button @click="listCollapsed = !listCollapsed">
          <MenuUnfoldOutlined v-if="listCollapsed" />
          <MenuFoldOutlined v-else />
        </a-button>
      </a-tooltip>
      <a-button @click="loadConversations">刷新</a-button>
      <a-button type="primary" @click="createOpen = true">新建会话</a-button>
    </PageHeader>

    <div class="workspace">
      <a-card v-show="!listCollapsed" class="side">
        <div class="side-head">
          <span class="side-title">会话列表</span>
          <span class="muted">{{ conversations.length }} 个</span>
        </div>
        <div class="side-body">
          <a-spin :spinning="listLoading">
            <a-empty v-if="!conversations.length" description="暂无会话" />
            <div v-else class="conv-list">
              <div
                v-for="c in conversations"
                :key="c.ConversationID"
                class="conv-item"
                :class="{ active: c.ConversationID === currentId }"
                @click="selectConversation(c.ConversationID)"
              >
                <div class="conv-main">
                  <div class="conv-title">{{ c.Title || '未命名会话' }}</div>
                  <div class="muted conv-time">{{ formatDateTime(c.CreatedAt) }}</div>
                </div>
                <StatusTag :status="c.Status" />
              </div>
            </div>
          </a-spin>
        </div>
      </a-card>

      <a-card class="main">
        <template v-if="current">
          <div class="chat-head">
            <div class="chat-head-main">
              <div class="chat-title">{{ current.Title || '未命名会话' }}</div>
              <div class="muted chat-meta">
                智能体 {{ current.AgentID }} · v{{ current.AgentVersion }} ·
                {{ formatDateTime(current.CreatedAt) }}
              </div>
            </div>
            <a-space>
              <StatusTag :status="current.Status" />
              <a-button size="small" :loading="compressing" @click="compress">压缩上下文</a-button>
            </a-space>
          </div>

          <div ref="chatBox" class="chat-list chat-scroll">
            <a-empty v-if="!messages.length" description="输入问题开始对话" />
            <div v-for="(msg, i) in messages" :key="i" class="chat-bubble" :class="msg.role">
              <div class="role muted">
                {{ roleLabel(msg.role) }}<template v-if="msg.name"> · {{ msg.name }}</template>
              </div>
              <MarkdownView
                v-if="msg.role === 'assistant' && msg.content"
                :content="msg.content"
                :sources="msg.sources"
                @cite="(idx) => onCite(msg, i, idx)"
              />
              <div v-else-if="msg.content" class="pre-wrap">{{ msg.content }}</div>
              <div v-for="call in msg.toolCalls" :key="call.ID" class="muted tool-call">
                → 调用 {{ call.Name }}({{ call.Arguments }})
              </div>
              <div v-if="msg.sources?.length" class="sources">
                <div class="sources-toggle" @click="msg.sourcesOpen = !msg.sourcesOpen">
                  <span>参考来源（{{ msg.sources.length }}）</span>
                  <DownOutlined :rotate="msg.sourcesOpen ? 180 : 0" class="sources-caret" />
                </div>
                <div v-show="msg.sourcesOpen" class="sources-list">
                  <div
                    v-for="s in msg.sources"
                    :id="`src-${i}-${s.index}`"
                    :key="s.index"
                    class="source-item"
                    :class="{ active: msg.highlightIndex === s.index }"
                  >
                    <div class="source-head">
                      <a-tag color="blue">[{{ s.index }}]</a-tag>
                      <span class="source-title">{{ s.metadata?.report_name || s.documentId }}</span>
                      <span class="muted source-score">
                        相关度 {{ formatNumber(s.score, { decimals: 3 }) }}
                      </span>
                      <a
                        v-if="s.metadata?.report_id"
                        :href="`/reports/${s.metadata.report_id}?tab=sections`"
                        target="_blank"
                        class="source-link"
                      >
                        查看原文
                      </a>
                    </div>
                    <div class="source-snippet pre-wrap">{{ s.content }}</div>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <div class="chat-input">
            <a-textarea
              v-model:value="question"
              :rows="2"
              placeholder="请输入问题（Ctrl/⌘ + Enter 发送）"
              @keydown="onKeydown"
            />
            <a-space>
              <a-button type="primary" :loading="streaming" @click="ask">发送</a-button>
              <a-button :disabled="!streaming" @click="stop">停止</a-button>
            </a-space>
          </div>
        </template>
        <a-empty v-else description="请选择左侧会话，或新建会话" class="empty-main" />
      </a-card>
    </div>

    <a-modal
      v-model:open="createOpen"
      title="新建会话"
      :confirm-loading="creating"
      @ok="createConversation"
    >
      <a-form layout="vertical">
        <a-form-item label="智能体" required>
          <a-select
            v-model:value="newConversation.agentId"
            :options="agentOptions"
            :loading="agentStore.loading"
            placeholder="选择智能体"
          />
        </a-form-item>
        <a-form-item label="标题">
          <a-input v-model:value="newConversation.title" placeholder="可选" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import { DownOutlined, MenuFoldOutlined, MenuUnfoldOutlined } from '@ant-design/icons-vue'
import { message } from 'ant-design-vue'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'

import { conversationsApi } from '@/api/conversations'
import { askStream, type StreamController, type StreamSource } from '@/api/qa'
import MarkdownView from '@/components/MarkdownView.vue'
import PageHeader from '@/components/PageHeader.vue'
import StatusTag from '@/components/StatusTag.vue'
import { useAgentsStore } from '@/stores/agents'
import type { ChatToolCall, ConversationDetail, ConversationSummary } from '@/types'
import { formatDateTime, truncate } from '@/utils/format'
import { formatNumber } from '@/utils/number'

interface ChatMsg {
  role: string
  content: string
  name?: string
  toolCalls?: ChatToolCall[]
  sources?: StreamSource[]
  sourcesOpen?: boolean
  highlightIndex?: number
}

const agentStore = useAgentsStore()

const conversations = ref<ConversationSummary[]>([])
const listLoading = ref(false)
const listCollapsed = ref(true)
const currentId = ref('')
const current = ref<ConversationDetail | null>(null)

const messages = ref<ChatMsg[]>([])
const question = ref('')
const streaming = ref(false)
const chatBox = ref<HTMLElement | null>(null)
let controller: StreamController | null = null

const agentOptions = computed(() =>
  agentStore.items.map((a) => ({ label: `${a.Name}（v${a.Version}）`, value: a.AgentID })),
)

async function loadConversations() {
  listLoading.value = true
  try {
    const res = await conversationsApi.list({ limit: 100 })
    conversations.value = res.Conversations ?? []
    if (!currentId.value && conversations.value.length) {
      await selectConversation(conversations.value[0].ConversationID)
    }
  } finally {
    listLoading.value = false
  }
}

async function selectConversation(id: string) {
  if (id === currentId.value) return
  stopStream()
  currentId.value = id
  const detail = await conversationsApi.get(id)
  current.value = detail
  messages.value = flattenMessages(detail)
  await scrollToBottom()
}

function flattenMessages(detail: ConversationDetail): ChatMsg[] {
  return (detail.Turns ?? []).flatMap((turn) =>
    (turn.Messages ?? []).map((m) => ({
      role: m.Role,
      content: m.Content,
      name: m.Name || undefined,
      toolCalls: m.ToolCalls ?? [],
    })),
  )
}

function roleLabel(role: string): string {
  switch (role) {
    case 'user':
      return '用户'
    case 'assistant':
      return '助手'
    case 'system':
      return '系统'
    case 'tool':
      return '工具'
    default:
      return role
  }
}

async function scrollToBottom() {
  await nextTick()
  if (chatBox.value) chatBox.value.scrollTop = chatBox.value.scrollHeight
}

// 点击答案中的引用角标时，展开来源列表并定位到对应片段。
function onCite(msg: ChatMsg, msgIndex: number, citeIndex: number) {
  msg.sourcesOpen = true
  msg.highlightIndex = citeIndex
  void nextTick(() => {
    document
      .getElementById(`src-${msgIndex}-${citeIndex}`)
      ?.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  })
}

function ask() {
  if (!currentId.value) {
    message.warning('请先选择或新建会话')
    return
  }
  const q = question.value.trim()
  if (!q || streaming.value) return

  // 固定当前会话的消息数组，切换会话后流式回调不会写到新会话上。
  const target = messages.value
  target.push({ role: 'user', content: q })
  const index = target.push({ role: 'assistant', content: '' }) - 1
  question.value = ''
  streaming.value = true
  void scrollToBottom()

  const patch = (delta: string) => {
    if (delta) target[index].content += delta
    void scrollToBottom()
  }

  controller = askStream(
    { conversationId: currentId.value, question: q },
    {
      onDelta: patch,
      onToolCall: (e) => {
        target.push({ role: 'system', content: `调用工具 ${e.name}…` })
        void scrollToBottom()
      },
      onToolResult: (e) => {
        target.push({ role: 'system', content: `工具 ${e.name} 返回：${truncate(e.result, 200)}` })
        void scrollToBottom()
      },
      onError: (msg) => {
        message.error(msg)
        streaming.value = false
      },
      onDone: async (e) => {
        streaming.value = false
        if (!target[index].content && e.answer) {
          target[index].content = e.answer
        }
        target[index].sources = e.sources ?? []
        // 兜底：流式未拿到答案时，从会话记录里取最后一条助手消息。
        if (!target[index].content) {
          await recoverAnswer(index, target)
        }
        void scrollToBottom()
        void refreshConversationSummary()
      },
    },
  )
}

async function recoverAnswer(index: number, target: ChatMsg[]) {
  if (!currentId.value) return
  try {
    const detail = await conversationsApi.get(currentId.value)
    const turns = detail.Turns ?? []
    for (let t = turns.length - 1; t >= 0; t--) {
      const msgs = turns[t].Messages ?? []
      for (let m = msgs.length - 1; m >= 0; m--) {
        if (msgs[m].Role === 'assistant' && msgs[m].Content) {
          target[index].content = msgs[m].Content
          return
        }
      }
    }
  } catch {
    // 忽略：答案缺失时保持为空即可
  }
}

// 刷新列表中的标题、状态与时间，不重载当前对话，避免打断已渲染的消息。
async function refreshConversationSummary() {
  try {
    const res = await conversationsApi.list({ limit: 100 })
    conversations.value = res.Conversations ?? []
    const latest = conversations.value.find((c) => c.ConversationID === currentId.value)
    if (latest) current.value = { ...(current.value as ConversationDetail), ...latest }
  } catch {
    // 忽略：列表刷新失败不影响对话
  }
}

function stopStream() {
  controller?.abort()
  controller = null
  streaming.value = false
}

function stop() {
  stopStream()
  message.info('已停止')
}

function onKeydown(e: KeyboardEvent) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    e.preventDefault()
    ask()
  }
}

// 压缩上下文
const compressing = ref(false)

async function compress() {
  if (!currentId.value) return
  compressing.value = true
  try {
    const res = await conversationsApi.compress(currentId.value)
    message.success(res.compressed ? '已压缩上下文' : '无需压缩')
    const detail = await conversationsApi.get(currentId.value)
    current.value = detail
  } finally {
    compressing.value = false
  }
}

// 新建会话
const createOpen = ref(false)
const creating = ref(false)
const newConversation = reactive({ agentId: undefined as string | undefined, title: '' })

async function createConversation() {
  if (!newConversation.agentId) {
    message.warning('请选择智能体')
    return
  }
  creating.value = true
  try {
    const res = await conversationsApi.create({
      agentId: newConversation.agentId,
      title: newConversation.title,
    })
    message.success('已创建会话')
    createOpen.value = false
    newConversation.agentId = undefined
    newConversation.title = ''
    const created = await conversationsApi.get(res.conversationId)
    currentId.value = res.conversationId
    current.value = created
    messages.value = []
    await loadConversations()
  } finally {
    creating.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadConversations(), agentStore.fetchAll()])
})

onBeforeUnmount(stopStream)
</script>

<style scoped>
.workspace {
  display: flex;
  gap: 16px;
  height: calc(100vh - 240px);
  min-height: 420px;
}

.side {
  flex: 0 0 280px;
  width: 280px;
}

.main {
  flex: 1;
  min-width: 0;
}

.side :deep(.ant-card-body),
.main :deep(.ant-card-body) {
  display: flex;
  flex-direction: column;
  height: 100%;
  padding: 0;
  overflow: hidden;
}

.side-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  font-size: 13px;
  border-bottom: 1px solid rgba(0, 0, 0, 0.06);
}

.side-title {
  font-weight: 500;
}

.side-body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}

.conv-list {
  display: flex;
  flex-direction: column;
}

.conv-item {
  display: flex;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
  padding: 10px 16px;
  border-bottom: 1px solid rgba(0, 0, 0, 0.04);
  cursor: pointer;
}

.conv-item:hover {
  background: rgba(0, 0, 0, 0.03);
}

.conv-item.active {
  background: #e6f4ff;
}

.conv-main {
  min-width: 0;
}

.conv-title {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.conv-time {
  font-size: 12px;
}

.chat-head {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  border-bottom: 1px solid rgba(0, 0, 0, 0.06);
}

.chat-head-main {
  min-width: 0;
}

.chat-title {
  overflow: hidden;
  font-size: 15px;
  font-weight: 500;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.chat-meta {
  font-size: 12px;
}

.chat-scroll {
  flex: 1;
  min-height: 0;
  max-height: none;
  overflow-y: auto;
  padding: 8px 16px;
}

.tool-call {
  margin-top: 4px;
  font-size: 12px;
}

.chat-input {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 16px;
  border-top: 1px solid rgba(0, 0, 0, 0.06);
}

.role {
  font-size: 12px;
  margin-bottom: 4px;
}

.empty-main {
  margin-top: 80px;
}

.sources {
  margin-top: 8px;
  font-size: 13px;
}

.sources-toggle {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  color: #1677ff;
  cursor: pointer;
}

.sources-caret {
  font-size: 12px;
}

.sources-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 6px;
}

.source-item {
  padding: 8px 10px;
  background: #fafafa;
  border: 1px solid #f0f0f0;
  border-radius: 6px;
}

.source-item.active {
  border-color: #1677ff;
  background: #f0f7ff;
}

.source-head {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}

.source-title {
  font-weight: 500;
}

.source-score {
  font-size: 12px;
}

.source-link {
  font-size: 12px;
}

.source-snippet {
  margin-top: 6px;
  font-size: 12px;
  color: rgba(0, 0, 0, 0.65);
}
</style>
