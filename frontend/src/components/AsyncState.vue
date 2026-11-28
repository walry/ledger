<template>
  <div class="async-state">
    <!-- 加载：骨架屏（表格/列表用行骨架，详情用块骨架） -->
    <a-skeleton
      v-if="loading"
      active
      :title="variant === 'list'"
      :paragraph="{ rows: skeletonRows }"
    />

    <!-- 失败：错误信息 + 重试 -->
    <a-result v-else-if="hasError" status="error" :title="title" :sub-title="error || undefined">
      <template #extra>
        <a-button type="primary" @click="emit('retry')">{{ retryText }}</a-button>
      </template>
    </a-result>

    <!-- 空数据 -->
    <a-empty v-else-if="showEmpty" :description="emptyText">
      <template v-if="$slots.empty" #default>
        <slot name="empty" />
      </template>
    </a-empty>

    <!-- 正常内容 -->
    <slot v-else />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'

defineOptions({ name: 'AsyncState' })

/**
 * 异步数据的四态容器：加载 / 失败 / 空 / 内容。
 *
 * 优先级：loading > error > empty > content。
 * 用途是让每个列表页的「加载中、空、失败」表现一致，而不是各自拼 spin/empty。
 */
const props = withDefaults(
  defineProps<{
    /** 是否加载中 */
    loading?: boolean
    /** 错误信息，非空即进入失败态 */
    error?: string | null
    /** 是否为空数据（由调用方按数据长度判断） */
    empty?: boolean
    /** 空态文案 */
    emptyText?: string
    /** 骨架形态：表格用 table、列表用 list、详情块用 block */
    variant?: 'table' | 'list' | 'block'
    /** 骨架行数 */
    rows?: number
    /** 失败标题 */
    title?: string
    /** 重试按钮文案 */
    retryText?: string
  }>(),
  {
    loading: false,
    error: null,
    empty: false,
    emptyText: '暂无数据',
    variant: 'block',
    rows: 0,
    title: '加载失败',
    retryText: '重试',
  },
)

const emit = defineEmits<{ (e: 'retry'): void }>()

const hasError = computed(() => Boolean(props.error && props.error.trim()))
const showEmpty = computed(() => !props.loading && !hasError.value && props.empty)

const skeletonRows = computed(() => {
  if (props.rows > 0) return props.rows
  return props.variant === 'table' ? 6 : 3
})
</script>

<style scoped>
.async-state {
  width: 100%;
}
</style>
