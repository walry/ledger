<template>
  <a-tag :color="meta.color">{{ meta.label }}</a-tag>
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ status: string }>()

interface StatusMeta {
  label: string
  color: string
}

/**
 * 状态 → 中文文案 + 语义色。
 *
 * 来源为后端各聚合的状态枚举（报告/智能体/会话/分析/文档/工具来源）。
 * 色语义：进行中橙、成功绿、失败红、等待灰、信息蓝。
 */
const STATUS_MAP: Record<string, StatusMeta> = {
  // 智能体
  draft: { label: '草稿', color: 'default' },
  published: { label: '已发布', color: 'green' },
  // 报告
  uploaded: { label: '待解析', color: 'blue' },
  parsing: { label: '解析中', color: 'orange' },
  parsed: { label: '已解析', color: 'green' },
  // 会话 / 轮次
  active: { label: '进行中', color: 'green' },
  running: { label: '执行中', color: 'orange' },
  completed: { label: '已完成', color: 'green' },
  // 分析任务
  queued: { label: '排队中', color: 'default' },
  succeeded: { label: '已完成', color: 'green' },
  // 知识库文档
  pending: { label: '待索引', color: 'default' },
  indexed: { label: '已索引', color: 'green' },
  // 工具来源
  builtin: { label: '内置', color: 'blue' },
  http: { label: 'HTTP', color: 'purple' },
  mcp: { label: 'MCP', color: 'gold' },
  // 通用
  archived: { label: '已归档', color: 'default' },
  failed: { label: '失败', color: 'red' },
}

const meta = computed<StatusMeta>(() => {
  const key = (props.status ?? '').trim()
  // 未知状态保留原值，便于排查后端新增枚举；空值统一占位符
  if (!key) return { label: '—', color: 'default' }
  return STATUS_MAP[key] ?? { label: key, color: 'default' }
})
</script>
