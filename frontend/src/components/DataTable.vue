<template>
  <a-table
    v-bind="attrs"
    :columns="columns"
    :data-source="dataSource"
    :loading="loading"
    :row-key="rowKey"
    :pagination="mergedPagination"
    :size="size"
    :sticky="sticky"
    :scroll="scroll"
    :bordered="bordered"
  >
    <!-- 透传父组件提供的插槽（主要是 bodyCell），未提供时不注册，避免覆盖默认渲染 -->
    <template v-for="(_, name) in $slots" :key="name" #[name]="slotProps">
      <slot :name="name" v-bind="slotProps || {}" />
    </template>
  </a-table>
</template>

<script setup lang="ts">
import { computed, useAttrs } from 'vue'

defineOptions({ inheritAttrs: false, name: 'DataTable' })

/**
 * DataTable 是 Ant Design Table 的统一封装。
 *
 * 默认值即「公司表格规范」：中等密度、表头吸顶、横向滚动、分页文案统一。
 * 所有未声明的属性和事件（如 row-selection、row-class-name、@change）
 * 都会原样透传给 a-table。
 */
const props = withDefaults(
  defineProps<{
    columns: unknown[]
    dataSource?: unknown[]
    loading?: boolean
    rowKey?: string | ((record: any) => string)
    /** false 关闭分页；对象形式与 AntD 一致，会自动补 showTotal */
    pagination?: false | Record<string, any>
    size?: 'large' | 'middle' | 'small'
    sticky?: boolean
    scroll?: Record<string, unknown>
    bordered?: boolean
  }>(),
  {
    dataSource: () => [],
    loading: false,
    rowKey: 'id',
    pagination: false,
    size: 'middle',
    sticky: true,
    scroll: () => ({ x: 'max-content' }),
    bordered: false,
  },
)

const attrs = useAttrs()

const mergedPagination = computed(() => {
  const p = props.pagination
  if (p === false || p == null) return false
  // 服务端分页才显示每页条数切换；客户端分页行数通常很少
  const serverSide = typeof p.total === 'number'
  return {
    showTotal: (total: number) => `共 ${total} 条`,
    ...(serverSide ? { showSizeChanger: true } : {}),
    ...p,
  }
})
</script>
