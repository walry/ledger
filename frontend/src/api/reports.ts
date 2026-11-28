import { http } from './client'
import type {
  ListReportsResult,
  PageQuery,
  ParseReportResult,
  ReportDetail,
  ReportTraceResult,
  StatementOverridePayload,
  UploadReportResult,
} from '@/types'

/** 上传时可选填写的公司信息（留空则由解析结果补齐） */
export interface UploadCompanyInfo {
  stockCode?: string
  companyName?: string
  reportPeriod?: string
}

export const reportsApi = {
  list: (params: PageQuery & { status?: string; keyword?: string } = {}) =>
    http.get<ListReportsResult>('/reports', params),
  get: (id: string) => http.get<ReportDetail>(`/reports/${id}`),
  /**
   * 解析处理轨迹（详情页「解析日志」）。
   * runId 省略时返回最近一次处理的日志；limit 省略时由后端套用默认上限。
   */
  trace: (id: string, params: { runId?: string; limit?: number } = {}) =>
    http.get<ReportTraceResult>(`/reports/${id}/trace`, params),
  upload: (file: File, name?: string, company: UploadCompanyInfo = {}) => {
    const form = new FormData()
    form.append('file', file)
    if (name) form.append('name', name)
    if (company.stockCode) form.append('stockCode', company.stockCode)
    if (company.companyName) form.append('companyName', company.companyName)
    if (company.reportPeriod) form.append('reportPeriod', company.reportPeriod)
    return http.postForm<UploadReportResult>('/reports', form)
  },
  parse: (id: string) => http.post<ParseReportResult>(`/reports/${id}/parse`),
  del: (id: string) => http.del<{ deleted: boolean }>(`/reports/${id}`),
  /** 写入/更新某报表行的人工校对值 */
  updateStatement: (reportId: string, payload: StatementOverridePayload) =>
    http.put<{ updated: boolean }>(`/reports/${reportId}/statement-overrides`, payload),
  /** 撤销某报表行的人工校对值 */
  resetStatement: (reportId: string, statementId: string, sortOrder: number) =>
    http.del<{ reset: boolean }>(
      `/reports/${reportId}/statement-overrides?statementId=${encodeURIComponent(statementId)}&sortOrder=${sortOrder}`,
    ),
}
