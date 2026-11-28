<template>
  <div>
    <PageHeader title="投资者分析" subtitle="登记我关注的标的，进入个股趋势与同业对比">
      <router-link to="/investor/industries">
        <a-button>
          <template #icon><FundOutlined /></template>
          行业分析
        </a-button>
      </router-link>
      <a-button type="primary" @click="openRegister()">
        <template #icon><PlusOutlined /></template>
        登记标的
      </a-button>
    </PageHeader>

    <a-alert
      v-if="unassigned.length"
      type="info"
      show-icon
      class="unassigned-alert"
      :message="`有 ${unassigned.length} 家公司已经有报告，但还没登记成标的`"
      description="未登记的公司不会出现在下面的列表里，也无法参与行业横截面对比。"
    >
      <template #action>
        <a-button size="small" @click="openUnassigned">去登记</a-button>
      </template>
    </a-alert>

    <a-card>
      <div class="filter">
        <a-space wrap>
          <a-select
            v-model:value="query.industry"
            :options="industryOptions"
            placeholder="全部行业"
            style="width: 200px"
            allow-clear
            @change="onFilter"
          />
          <a-input
            v-model:value="keywordInput"
            placeholder="公司名称 / 股票代码"
            style="width: 220px"
            allow-clear
            @press-enter="onFilter"
          />
          <a-button type="primary" @click="onFilter">查询</a-button>
          <a-button v-if="hasFilter" @click="onReset">重置</a-button>
          <a-divider type="vertical" />
          <a-button :disabled="!selectedKeys.length" @click="openBatch">
            <template #icon><TagsOutlined /></template>
            批量归类{{ selectedKeys.length ? `（${selectedKeys.length}）` : '' }}
          </a-button>
          <a-button :loading="loading" @click="load()">
            <template #icon><SyncOutlined /></template>
            刷新
          </a-button>
        </a-space>
      </div>

      <AsyncState
        :loading="loading"
        :error="loadError"
        :empty="!rows.length"
        variant="table"
        :empty-text="hasFilter ? '没有匹配的标的' : '还没有登记标的'"
        @retry="load()"
      >
        <template #empty>
          <a-space direction="vertical">
            <span v-if="hasFilter">换个行业或关键字试试。</span>
            <span v-else>
              上传报告后，把公司登记成标的，才能看到趋势与同业对比。
            </span>
            <a-button v-if="!hasFilter" type="primary" @click="openRegister()">登记标的</a-button>
          </a-space>
        </template>

        <DataTable
          :columns="columns"
          :data-source="rows"
          :pagination="pagination"
          :row-selection="rowSelection"
          row-key="StockCode"
          @change="onTableChange"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'StockCode'">
              <router-link :to="`/investor/stocks/${record.StockCode}`" class="code-link">
                {{ formatStockCode(record.StockCode) }}
              </router-link>
            </template>
            <template v-else-if="column.key === 'CompanyName'">
              <router-link :to="`/investor/stocks/${record.StockCode}`" class="company-link">
                {{ record.CompanyName || '—' }}
              </router-link>
              <span v-if="record.Currency && record.Currency !== 'CNY'" class="muted currency">
                {{ record.Currency }}
              </span>
            </template>
            <template v-else-if="column.key === 'Industry'">
              <a-tag v-if="record.IndustryCode" color="blue">{{ record.IndustryName || record.IndustryCode }}</a-tag>
              <span v-else class="muted">未归类</span>
            </template>
            <template v-else-if="column.key === 'ReportCount'">
              <span class="num">{{ formatInteger(record.ReportCount) }}</span>
            </template>
            <template v-else-if="column.key === 'LatestPeriod'">
              {{ record.LatestPeriod || '—' }}
            </template>
            <template v-else-if="column.key === 'Tags'">
              <a-space v-if="record.Tags?.length" wrap :size="4">
                <a-tag v-for="tag in record.Tags" :key="tag">{{ tag }}</a-tag>
              </a-space>
              <span v-else class="muted">—</span>
            </template>
            <template v-else-if="column.key === 'actions'">
              <a-space :size="4">
                <router-link :to="`/investor/stocks/${record.StockCode}`">
                  <a-button size="small" type="link">分析</a-button>
                </router-link>
                <a-button size="small" type="link" @click="openEdit(record)">编辑</a-button>
                <a-popconfirm
                  title="删除这条标的登记？已上传的报告与分析产物都不会删除。"
                  ok-text="删除"
                  cancel-text="取消"
                  @confirm="remove(record)"
                >
                  <a-button size="small" type="link" danger :loading="deletingCode === record.StockCode">
                    删除
                  </a-button>
                </a-popconfirm>
              </a-space>
            </template>
          </template>
        </DataTable>
      </AsyncState>
    </a-card>

    <!-- 登记 / 编辑：同一个表单，编辑时代码只读 -->
    <a-modal
      v-model:open="formOpen"
      :title="editingCode ? '编辑标的' : '登记标的'"
      :confirm-loading="saving"
      @ok="submitForm"
    >
      <a-form layout="vertical">
        <a-form-item label="股票代码" required>
          <a-input
            v-model:value="form.stockCode"
            :disabled="Boolean(editingCode)"
            placeholder="如 600519 或 600519.SH"
          />
          <div class="muted hint">支持带交易所后缀；不带时按代码规则推断。</div>
        </a-form-item>
        <a-form-item label="公司名称">
          <a-input v-model:value="form.companyName" placeholder="留空则使用报告里的公司名" />
        </a-form-item>
        <a-form-item label="行业">
          <a-select
            v-model:value="form.industryCode"
            :options="industryOptions"
            placeholder="暂不归类"
            allow-clear
            show-search
            option-filter-prop="label"
          />
        </a-form-item>
        <a-form-item label="标签">
          <a-select v-model:value="form.tags" mode="tags" placeholder="回车创建标签，如 白酒、消费" />
        </a-form-item>
      </a-form>
    </a-modal>

    <!-- 未归类公司：上传了报告但还没登记 -->
    <a-modal v-model:open="unassignedOpen" title="有报告但未登记的标的" :footer="null" width="720px">
      <a-alert
        type="info"
        show-icon
        message="这些公司来自报告库的股票代码，登记后即可进入个股分析"
        style="margin-bottom: 12px"
      />
      <a-spin :spinning="unassignedLoading">
        <DataTable
          :columns="unassignedColumns"
          :data-source="unassigned"
          row-key="StockCode"
          size="small"
          :pagination="false"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'ReportCount'">
              <span class="num">{{ formatInteger(record.ReportCount) }}</span>
            </template>
            <template v-else-if="column.key === 'actions'">
              <a-button size="small" type="primary" @click="registerFromUnassigned(record)">
                登记
              </a-button>
            </template>
          </template>
        </DataTable>
      </a-spin>
    </a-modal>

    <!-- 批量归类 -->
    <a-modal v-model:open="batchOpen" title="批量归类" :confirm-loading="batching" @ok="submitBatch">
      <a-form layout="vertical">
        <a-form-item label="行业">
          <a-select
            v-model:value="batchIndustry"
            :options="industryOptions"
            placeholder="选择要归入的行业"
            show-search
            option-filter-prop="label"
          />
        </a-form-item>
        <div class="muted">
          将对已选的 {{ selectedKeys.length }} 个标的设置行业；留空并确认表示改为未归类。
        </div>
      </a-form>
    </a-modal>
  </div>
</template>

<script setup lang="ts">
import {
  FundOutlined,
  PlusOutlined,
  SyncOutlined,
  TagsOutlined,
} from '@ant-design/icons-vue'
import { message } from 'ant-design-vue'
import { computed, onMounted, reactive, ref } from 'vue'

import { investorApi } from '@/api/investor'
import AsyncState from '@/components/AsyncState.vue'
import DataTable from '@/components/DataTable.vue'
import PageHeader from '@/components/PageHeader.vue'
import { COL_WIDTH, tablePagination } from '@/design/table'
import type { IndustryDTO, StockDTO, UnassignedDTO } from '@/types'
import { formatInteger, formatStockCode } from '@/utils/number'

const columns = [
  { title: '代码', dataIndex: 'StockCode', key: 'StockCode', width: COL_WIDTH.code },
  { title: '公司', dataIndex: 'CompanyName', key: 'CompanyName', width: COL_WIDTH.company },
  { title: '行业', key: 'Industry', width: 160 },
  {
    title: '报告数',
    dataIndex: 'ReportCount',
    key: 'ReportCount',
    width: COL_WIDTH.count,
    align: 'right',
    className: 'num',
  },
  { title: '最近报告期', dataIndex: 'LatestPeriod', key: 'LatestPeriod', width: COL_WIDTH.period },
  { title: '标签', key: 'Tags', width: 200 },
  { title: '操作', key: 'actions', width: COL_WIDTH.actionsWide },
]

const unassignedColumns = [
  { title: '代码', dataIndex: 'StockCode', key: 'StockCode', width: COL_WIDTH.code },
  { title: '公司', dataIndex: 'CompanyName', key: 'CompanyName', width: COL_WIDTH.company },
  {
    title: '报告数',
    dataIndex: 'ReportCount',
    key: 'ReportCount',
    width: COL_WIDTH.count,
    align: 'right',
    className: 'num',
  },
  { title: '最近报告期', dataIndex: 'LatestPeriod', key: 'LatestPeriod', width: COL_WIDTH.period },
  { title: '操作', key: 'actions', width: 100 },
]

const rows = ref<StockDTO[]>([])
const loading = ref(false)
const loadError = ref('')
const total = ref(0)
const query = reactive({ offset: 0, limit: 20, industry: undefined as string | undefined })
const keywordInput = ref('')

const hasFilter = computed(() => Boolean(query.industry || keywordInput.value.trim()))

const pagination = computed(() =>
  tablePagination(total.value, Math.floor(query.offset / query.limit) + 1, query.limit),
)

const selectedKeys = ref<string[]>([])
const rowSelection = computed(() => ({
  selectedRowKeys: selectedKeys.value,
  onChange: (keys: (string | number)[]) => {
    selectedKeys.value = keys.map(String)
  },
}))

async function load(silent = false) {
  if (!silent) loading.value = true
  loadError.value = ''
  try {
    const res = await investorApi.listStocks({
      industry: query.industry || undefined,
      keyword: keywordInput.value.trim() || undefined,
      offset: query.offset,
      limit: query.limit,
    })
    rows.value = res.Stocks ?? []
    total.value = res.Total ?? 0
    // 每次刷新都清空选择：翻页后旧选择不可见，保留它会误伤别的行
    selectedKeys.value = []
  } catch (e) {
    loadError.value = e instanceof Error ? e.message : '加载失败'
  } finally {
    if (!silent) loading.value = false
  }
}

function onFilter() {
  query.offset = 0
  void load()
}

function onReset() {
  keywordInput.value = ''
  query.industry = undefined
  query.offset = 0
  void load()
}

function onTableChange(p: { current?: number; pageSize?: number }) {
  const pageSize = p.pageSize ?? query.limit
  query.limit = pageSize
  query.offset = ((p.current ?? 1) - 1) * pageSize
  void load()
}

// 行业字典
const industries = ref<IndustryDTO[]>([])
const industryOptions = computed(() =>
  industries.value.map((item) => ({
    label: `${item.Name}（${item.StockCount}）`,
    value: item.Code,
  })),
)

async function loadIndustries() {
  try {
    const res = await investorApi.listIndustries()
    industries.value = res.Industries ?? []
  } catch {
    // 行业字典只是筛选/归类用，取不到不该让整页失败
    industries.value = []
  }
}

// 未归类清单
const unassigned = ref<UnassignedDTO[]>([])
const unassignedOpen = ref(false)
const unassignedLoading = ref(false)

async function loadUnassigned() {
  unassignedLoading.value = true
  try {
    const res = await investorApi.listUnassigned()
    unassigned.value = res.Items ?? []
  } catch {
    unassigned.value = []
  } finally {
    unassignedLoading.value = false
  }
}

function openUnassigned() {
  unassignedOpen.value = true
  if (!unassigned.value.length) void loadUnassigned()
}

function registerFromUnassigned(item: UnassignedDTO) {
  unassignedOpen.value = false
  openRegister(item)
}

// 登记 / 编辑
const formOpen = ref(false)
const saving = ref(false)
const editingCode = ref('')
const form = reactive({
  stockCode: '',
  companyName: '',
  industryCode: undefined as string | undefined,
  tags: [] as string[],
})

function openRegister(source?: { StockCode: string; CompanyName: string }) {
  editingCode.value = ''
  form.stockCode = source?.StockCode ?? ''
  form.companyName = source?.CompanyName ?? ''
  form.industryCode = undefined
  form.tags = []
  formOpen.value = true
}

function openEdit(record: StockDTO) {
  editingCode.value = record.StockCode
  form.stockCode = record.StockCode
  form.companyName = record.CompanyName
  form.industryCode = record.IndustryCode || undefined
  form.tags = [...(record.Tags ?? [])]
  formOpen.value = true
}

async function submitForm() {
  if (!form.stockCode.trim()) {
    message.warning('请填写股票代码')
    return
  }
  saving.value = true
  try {
    if (editingCode.value) {
      await investorApi.updateStock(editingCode.value, {
        companyName: form.companyName.trim(),
        industryCode: form.industryCode ?? '',
        tags: form.tags,
      })
      message.success('已保存')
    } else {
      const res = await investorApi.registerStock({
        stockCode: form.stockCode.trim(),
        companyName: form.companyName.trim() || undefined,
        industryCode: form.industryCode ?? '',
        tags: form.tags,
      })
      message.success(res.created ? '已登记标的' : '该标的已存在，已更新')
    }
    formOpen.value = false
    await Promise.all([load(), loadUnassigned(), loadIndustries()])
  } finally {
    saving.value = false
  }
}

const deletingCode = ref('')

async function remove(record: StockDTO) {
  deletingCode.value = record.StockCode
  try {
    await investorApi.removeStock(record.StockCode)
    message.success('已删除标的登记')
    await Promise.all([load(), loadUnassigned(), loadIndustries()])
  } finally {
    deletingCode.value = ''
  }
}

// 批量归类
const batchOpen = ref(false)
const batching = ref(false)
const batchIndustry = ref<string | undefined>(undefined)

function openBatch() {
  batchIndustry.value = undefined
  batchOpen.value = true
}

async function submitBatch() {
  batching.value = true
  try {
    const codes = [...selectedKeys.value]
    const results = await Promise.allSettled(
      codes.map((code) => investorApi.updateStock(code, { industryCode: batchIndustry.value ?? '' })),
    )
    const ok = results.filter((item) => item.status === 'fulfilled').length
    if (ok === codes.length) {
      message.success(`已归类 ${ok} 个标的`)
    } else {
      message.warning(`已归类 ${ok} 个，${codes.length - ok} 个失败`)
    }
    batchOpen.value = false
    await Promise.all([load(), loadIndustries()])
  } finally {
    batching.value = false
  }
}

onMounted(() => {
  void load()
  void loadIndustries()
  void loadUnassigned()
})
</script>

<style scoped>
.unassigned-alert {
  margin-bottom: var(--space-4);
}

.filter {
  margin-bottom: var(--space-4);
}

.code-link,
.company-link {
  color: var(--text-primary);
}

.code-link {
  font-family: var(--font-mono);
  font-size: var(--font-size-sm);
}

.code-link:hover,
.company-link:hover {
  color: var(--color-primary);
}

.currency {
  margin-left: var(--space-2);
  font-size: var(--font-size-xs);
}

.hint {
  margin-top: var(--space-1);
  font-size: var(--font-size-xs);
}
</style>
