<template>
  <div class="md-body" v-html="html" @click="onClick"></div>
</template>

<script setup lang="ts">
import DOMPurify from 'dompurify'
import { marked } from 'marked'
import { computed } from 'vue'

import type { StreamSource } from '@/api/sse'

const props = defineProps<{ content: string; sources?: StreamSource[] }>()
const emit = defineEmits<{ (e: 'cite', index: number): void }>()

// 把答案里的 [N] 引用角标渲染为可点击的上标；仅在来源列表范围内替换。
function injectCitations(md: string): string {
  const n = props.sources?.length ?? 0
  if (!n) return md
  return md.replace(/\[(\d{1,3})\](?![([\w])/g, (match, num: string) => {
    const idx = Number(num)
    if (idx < 1 || idx > n) return match
    return `<sup class="md-cite" data-cite="${idx}">[${idx}]</sup>`
  })
}

// 助手输出为 Markdown，渲染前统一做 XSS 清洗。
const html = computed(() =>
  DOMPurify.sanitize(
    marked.parse(injectCitations(props.content || ''), { async: false, gfm: true, breaks: true }) as string,
  ),
)

function onClick(ev: MouseEvent) {
  const target = (ev.target as HTMLElement).closest?.('.md-cite') as HTMLElement | null
  const idx = Number(target?.dataset.cite)
  if (target && Number.isInteger(idx) && idx > 0) {
    emit('cite', idx)
  }
}
</script>

<style scoped>
.md-body {
  font-size: 14px;
  line-height: 1.7;
  white-space: normal;
  word-break: break-word;
}

.md-body :deep(> :first-child) {
  margin-top: 0;
}

.md-body :deep(> :last-child) {
  margin-bottom: 0;
}

.md-body :deep(p) {
  margin: 0 0 8px;
}

.md-body :deep(h1),
.md-body :deep(h2),
.md-body :deep(h3),
.md-body :deep(h4) {
  margin: 12px 0 8px;
  font-weight: 600;
  line-height: 1.4;
}

.md-body :deep(h1) {
  font-size: 20px;
}

.md-body :deep(h2) {
  font-size: 18px;
}

.md-body :deep(h3) {
  font-size: 16px;
}

.md-body :deep(h4) {
  font-size: 14px;
}

.md-body :deep(ul),
.md-body :deep(ol) {
  margin: 0 0 8px;
  padding-left: 20px;
}

.md-body :deep(li) {
  margin: 2px 0;
}

.md-body :deep(code) {
  padding: 1px 5px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  background: rgba(0, 0, 0, 0.06);
  border-radius: 4px;
}

.md-body :deep(pre) {
  margin: 0 0 8px;
  padding: 10px 12px;
  overflow-x: auto;
  background: #f6f8fa;
  border-radius: 6px;
}

.md-body :deep(pre code) {
  padding: 0;
  background: none;
}

.md-body :deep(blockquote) {
  margin: 0 0 8px;
  padding-left: 10px;
  color: rgba(0, 0, 0, 0.55);
  border-left: 3px solid #d9d9d9;
}

.md-body :deep(table) {
  margin: 0 0 8px;
  border-collapse: collapse;
}

.md-body :deep(th),
.md-body :deep(td) {
  padding: 4px 8px;
  border: 1px solid #e8e8e8;
}

.md-body :deep(th) {
  font-weight: 600;
  background: rgba(0, 0, 0, 0.03);
}

.md-body :deep(a) {
  color: #1677ff;
}

.md-body :deep(hr) {
  margin: 12px 0;
  border: none;
  border-top: 1px solid #f0f0f0;
}

.md-body :deep(img) {
  max-width: 100%;
}

.md-body :deep(.md-cite) {
  color: #1677ff;
  cursor: pointer;
  font-size: 12px;
  padding: 0 2px;
}

.md-body :deep(.md-cite:hover) {
  text-decoration: underline;
}
</style>
