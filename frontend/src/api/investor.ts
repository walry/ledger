import { http } from './client'
import type {
  GetAnalysisResult,
  IndustryOverviewResult,
  ListAnalysesResult,
  ListIndustriesResult,
  ListStocksResult,
  ListUnassignedResult,
  RegisterStockPayload,
  StockOverviewResult,
  SubmitAnalysisPayload,
  SubmitAnalysisResult,
  UpdateStockPayload,
} from '@/types'

/**
 * 投资者分析接口。
 *
 * 概览（overview）只算数值、同步返回；需要模型解读的完整分析走
 * analyses：先 submit 拿到 id，再按 2s 轮询 get，靠 Status 判断进度。
 */
export const investorApi = {
  listStocks: (params: { industry?: string; keyword?: string; offset?: number; limit?: number } = {}) =>
    http.get<ListStocksResult>('/investor/stocks', params),
  registerStock: (payload: RegisterStockPayload) =>
    http.post<{ stockCode: string; created: boolean }>('/investor/stocks', payload),
  updateStock: (code: string, payload: UpdateStockPayload) =>
    http.put<{ stockCode: string }>(`/investor/stocks/${code}`, payload),
  removeStock: (code: string) =>
    http.del<{ stockCode: string; deleted: boolean }>(`/investor/stocks/${code}`),
  /** 有报告但还没登记成标的的公司：标的列表的归类入口 */
  listUnassigned: () => http.get<ListUnassignedResult>('/investor/stocks/unassigned'),
  stockOverview: (code: string, params: { scope?: string } = {}) =>
    http.get<StockOverviewResult>(`/investor/stocks/${code}/overview`, params),
  listIndustries: () => http.get<ListIndustriesResult>('/investor/industries'),
  industryOverview: (code: string, params: { scope?: string; period?: string } = {}) =>
    http.get<IndustryOverviewResult>(`/investor/industries/${code}/overview`, params),
  submitAnalysis: (payload: SubmitAnalysisPayload) =>
    http.post<SubmitAnalysisResult>('/investor/analyses', payload),
  listAnalyses: (
    params: { kind?: string; subject?: string; all?: boolean; offset?: number; limit?: number } = {},
  ) => http.get<ListAnalysesResult>('/investor/analyses', params),
  getAnalysis: (id: string) => http.get<GetAnalysisResult>(`/investor/analyses/${id}`),
}
