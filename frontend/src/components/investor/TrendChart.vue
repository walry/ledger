<template>
  <a-empty v-if="!filled.length" :description="emptyText" />
  <svg
    v-else
    class="trend-chart"
    :viewBox="`0 0 ${WIDTH} ${HEIGHT}`"
    role="img"
    :aria-label="ariaLabel"
  >
    <!-- 网格与纵轴刻度 -->
    <g v-for="tick in ticks" :key="tick.value">
      <line
        :x1="PAD_LEFT"
        :x2="WIDTH - PAD_RIGHT"
        :y1="tick.y"
        :y2="tick.y"
        class="grid"
        :class="{ base: tick.base }"
      />
      <text :x="PAD_LEFT - 8" :y="tick.y + 4" class="axis" text-anchor="end">
        {{ axisFormatter(tick.value) }}
      </text>
    </g>

    <!-- 折线：遇到空值断开，不把「没数」画成 0 -->
    <path v-if="path" :d="path" class="line" />

    <g v-for="point in dots" :key="point.label">
      <circle :cx="point.x" :cy="point.y" r="3.5" class="dot">
        <title>{{ point.label }}：{{ point.text }}</title>
      </circle>
      <text
        v-if="showValues"
        :x="point.x"
        :y="point.y - 10"
        class="value"
        text-anchor="middle"
      >
        {{ point.text }}
      </text>
      <text
        v-if="point.showLabel"
        :x="point.x"
        :y="HEIGHT - 8"
        class="axis"
        text-anchor="middle"
      >
        {{ point.label }}
      </text>
    </g>
  </svg>
</template>

<script setup lang="ts">
import { computed } from 'vue'

import type { TrendPoint } from '@/utils/investor'

/**
 * 轻量趋势图：只用 SVG 画折线，不引入图表库。
 *
 * 仓库里没有图表依赖，而投资者分析只需要「一年一个点」的折线与一个分布条，
 * 为两处图形引入 ECharts 会让首包多几百 KB。
 *
 * 入参的 text 是已格式化好的展示文本（含单位/百分号）：图只负责几何，
 * 格式化留在页面上，避免同一个数在图和表里两种写法。
 */
const props = withDefaults(
  defineProps<{
    series: TrendPoint[]
    /** 纵轴刻度文本；默认保留两位 */
    axisFormatter?: (value: number) => string
    /** 是否在点上方标出数值，点多时由调用方关掉 */
    showValues?: boolean
    emptyText?: string
    ariaLabel?: string
  }>(),
  {
    axisFormatter: (value: number) => String(Math.round(value * 100) / 100),
    showValues: true,
    emptyText: '暂无可绘制的数据',
    ariaLabel: '指标趋势',
  },
)

const WIDTH = 720
const HEIGHT = 200
const PAD_LEFT = 56
const PAD_RIGHT = 16
const PAD_TOP = 22
const PAD_BOTTOM = 28

const filled = computed(() =>
  props.series.filter((item) => item.value != null && Number.isFinite(item.value)),
)

const bounds = computed(() => {
  const values = filled.value.map((item) => item.value as number)
  if (!values.length) return { min: 0, max: 1 }
  let min = Math.min(...values)
  let max = Math.max(...values)
  if (min === max) {
    // 一条水平线：上下各留一点空间，否则点会贴在图框边上
    const pad = Math.abs(min) > 1 ? Math.abs(min) * 0.1 : 1
    min -= pad
    max += pad
  }
  return { min, max }
})

function yOf(value: number): number {
  const { min, max } = bounds.value
  return PAD_TOP + (1 - (value - min) / (max - min)) * (HEIGHT - PAD_TOP - PAD_BOTTOM)
}

/** 横坐标按原始序列位置算：空值那年不会把前后年份挤到一起 */
const layout = computed(() => {
  const n = props.series.length
  const span = WIDTH - PAD_LEFT - PAD_RIGHT
  const gap = n <= 1 ? 0 : span / (n - 1)
  const labelEvery = n > 8 ? Math.ceil(n / 8) : 1
  return props.series.map((item, index) => ({
    label: item.label,
    text: item.text,
    x: n <= 1 ? PAD_LEFT + span / 2 : PAD_LEFT + index * gap,
    y: item.value != null && Number.isFinite(item.value) ? yOf(item.value) : null,
    showLabel: index % labelEvery === 0 || index === n - 1,
  }))
})

const dots = computed(() =>
  layout.value.filter((item): item is typeof item & { y: number } => item.y !== null),
)

const path = computed(() => {
  let out = ''
  let drawing = false
  for (const item of layout.value) {
    if (item.y === null) {
      // 空值断开折线，不把「没有数据」画成一条穿过它的直线
      drawing = false
      continue
    }
    out += `${drawing ? 'L' : 'M'}${item.x.toFixed(1)},${item.y.toFixed(1)} `
    drawing = true
  }
  return out.trim()
})

const ticks = computed(() => {
  const { min, max } = bounds.value
  const mid = (min + max) / 2
  return [
    { value: max, y: yOf(max), base: false },
    { value: mid, y: yOf(mid), base: false },
    { value: min, y: yOf(min), base: true },
  ]
})
</script>

<style scoped>
.trend-chart {
  display: block;
  width: 100%;
  height: auto;
  overflow: visible;
}

.grid {
  stroke: var(--border-color-split);
  stroke-width: 1;
  stroke-dasharray: 3 3;
}

.grid.base {
  stroke: var(--border-color);
  stroke-dasharray: none;
}

.line {
  fill: none;
  stroke: var(--color-primary);
  stroke-width: 2;
  stroke-linejoin: round;
  stroke-linecap: round;
}

.dot {
  fill: var(--bg-container);
  stroke: var(--color-primary);
  stroke-width: 2;
}

.value {
  fill: var(--text-secondary);
  font-size: 11px;
}

.axis {
  fill: var(--text-tertiary);
  font-size: 11px;
}
</style>
