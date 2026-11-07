import { http } from './client'
import type {
  AccountOption,
  IndicatorComputeResult,
  IndicatorDefinition,
  MappingListResult,
  MappingUpdate,
} from '@/types'

export const mappingsApi = {
  list: (reportId: string, scope = 'consolidated') =>
    http.get<MappingListResult>(`/reports/${reportId}/mappings`, { scope }),
  update: (reportId: string, items: MappingUpdate[]) =>
    http.put<{ updated: number }>(`/reports/${reportId}/mappings`, { items }),
  reset: (reportId: string) => http.del<{ reset: boolean }>(`/reports/${reportId}/mappings`),
  resetRow: (reportId: string, statementId: string, sortOrder: number) =>
    http.del<{ reset: boolean }>(
      `/reports/${reportId}/mappings?statementId=${encodeURIComponent(statementId)}&sortOrder=${sortOrder}`,
    ),
}

export const accountsApi = {
  list: () => http.get<{ accounts: AccountOption[] }>('/accounts'),
}

export const indicatorsApi = {
  definitions: () => http.get<{ indicators: IndicatorDefinition[] }>('/indicators'),
  compute: (reportId: string, params: { scope?: string; codes?: string } = {}) =>
    http.get<IndicatorComputeResult>(`/reports/${reportId}/indicators`, params),
  exportExcel: (reportId: string, scope = 'consolidated') =>
    http.getBlob(`/reports/${reportId}/export/indicators.xlsx`, { scope }),
}
