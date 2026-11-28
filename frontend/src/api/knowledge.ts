import { http } from './client'
import type {
  AddDocumentPayload,
  CreateKnowledgeBasePayload,
  CreateKnowledgeBaseResult,
  DocumentIndexResult,
  KnowledgeBaseDetail,
  KnowledgeDocumentDetail,
  ListKnowledgeBasesResult,
  PageQuery,
  SearchPayload,
  SearchResult,
} from '@/types'

export const knowledgeApi = {
  list: (params: PageQuery = {}) => http.get<ListKnowledgeBasesResult>('/knowledge-bases', params),
  get: (id: string) => http.get<KnowledgeBaseDetail>(`/knowledge-bases/${id}`),
  create: (payload: CreateKnowledgeBasePayload) =>
    http.post<CreateKnowledgeBaseResult>('/knowledge-bases', payload),
  addDocument: (kbID: string, payload: AddDocumentPayload) =>
    http.post<DocumentIndexResult>(`/knowledge-bases/${kbID}/documents`, payload),
  /** 文档预览：原文 + 有序切片 */
  getDocument: (documentID: string) =>
    http.get<KnowledgeDocumentDetail>(`/documents/${documentID}`),
  /** 删除文档及其向量与知识库引用（错误提示由调用方负责，避免重复弹窗） */
  deleteDocument: (documentID: string) =>
    http.del<{ deleted: boolean }>(`/documents/${documentID}`, { skipErrorToast: true }),
  reindex: (documentID: string, text?: string) =>
    http.post<DocumentIndexResult>(`/documents/${documentID}/reindex`, { text }),
  search: (payload: SearchPayload) => http.post<SearchResult>('/knowledge/search', payload),
}
