import { defineStore } from 'pinia'
import { ref } from 'vue'

/**
 * 面包屑的动态叶子标题。
 *
 * 详情页（报告/智能体）拿到数据后写入真实名称，
 * 面包屑末级就能显示「2024 年度报告」而不是「报告详情」。
 */
export const useBreadcrumbStore = defineStore('breadcrumb', () => {
  const leaf = ref('')

  function setLeaf(value: string) {
    leaf.value = value
  }

  function clear() {
    leaf.value = ''
  }

  return { leaf, setLeaf, clear }
})
