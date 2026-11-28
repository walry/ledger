// 与后端 HTTP 契约对应的类型定义。
//
// 注意大小写约定：
// - 由 struct DTO 序列化的「查询类」响应为 PascalCase（如 ReportID / Total）。
// - 由 gin.H 构造的「创建/操作类」响应为 camelCase（如 reportId / chunkCount）。
// - 请求体一律 camelCase。
// 详见后端 internal/interfaces/http 与各 application/<ctx>/dto.go。

/** 统一成功响应封装 */
export interface ApiEnvelope<T> {
  data: T
}

/** 统一错误响应封装 */
export interface ApiError {
  error: string
}

/** 分页请求通用参数 */
export interface PageQuery {
  offset?: number
  limit?: number
}

// ---------------------------------------------------------------------------
// 报告 report
// ---------------------------------------------------------------------------

export interface ReportSummary {
  ReportID: string
  Name: string
  Status: string
  SectionCount: number
  StockCode: string
  CompanyName: string
  ReportPeriod: string
}

export interface ListReportsResult {
  Reports: ReportSummary[]
  Total: number
}

export interface ReportSection {
  ID: string
  Type: string
  Title: string
  Level: number
  Order: number
  Content: string
}

/** 报表的一列所绑定的期间：列序 + 可比较的日历区间 */
export interface StatementPeriod {
  /** 列序，0 为本期列；与 StatementCell.Ordinal 一一对应 */
  Ordinal: number
  /** 期间标签，如 FY2024 / 2024Q3 */
  Label: string
  Start: string
  End: string
  /** instant | q | ytd | fy */
  Duration: string
}

/**
 * 一个行项目在一列上的取值，是列渲染的权威数据。
 *
 * 金额单位是报表披露单位（不是元），展示时按 Unit 换算。
 * Manual 有值时压过 Machine——人工确认「这里没有数」也走这条路径（Manual 为 null
 * 但 Confirm 为真），此时不要回退到机器值。
 */
export interface StatementCell {
  Ordinal: number
  Machine: number | null
  Manual: number | null
  Value: number | null
  Text: string
  TextManual: string
  Confirmed: boolean
}

/**
 * 一行原文的来源：这个数字是从源文件的哪一页、哪张表、哪一行读来的。
 *
 * Page 为 0 表示该格式没有页码（Excel / Word / 纯文本），
 * 此时 Table 仍然给出可定位的位置（sheet 名 / 表标题）。
 */
export interface StatementRowSource {
  Page: number
  Table: string
  /** 该行在源表格数据行里的序号，从 1 起；0 表示未知 */
  Row: number
  /** 原始行文本，单元格用「 | 」拼接 */
  Text: string
}

export interface StatementItem {
  StatementID: string
  Label: string
  Section: string
  Level: number
  SortOrder: number
  /** 按列展开的取值，列序见 ReportStatement.Periods */
  Cells: StatementCell[]
  /** 行内是否有人工校对 */
  Confirmed: boolean
  ModifiedBy: string
  ModifiedAt: string | null
  IsTotal: boolean
  /** 原始出处；null 表示来源未知（模型抽取、旧数据） */
  Source?: StatementRowSource | null
}

export interface ReportStatement {
  StatementID: string
  Kind: string
  Scope: string
  Title: string
  Period: string
  Currency: string
  Unit: string
  /** 表头原文，前若干列与 Periods 对齐，其后是识别不出期间的列 */
  Columns: string[]
  /** 有取值的列，前端按它生成金额列 */
  Periods: StatementPeriod[]
  Method: string
  Items: StatementItem[]
}

/** 人工校对某一列：按列序定位期间，value 为空表示「确认这里没有数」 */
export interface StatementOverrideCell {
  ordinal: number
  value: number | null
}

/** 人工校对某报表行的请求体（camelCase） */
export interface StatementOverridePayload {
  statementId: string
  sortOrder: number
  /** 按列提交，前端一次改多列；缺省时后端退回 current/prior 两列 */
  cells?: StatementOverrideCell[]
  confirmed?: boolean
  /** @deprecated 用 cells 代替 */
  current?: number | null
  /** @deprecated 用 cells 代替 */
  prior?: number | null
  /** @deprecated 用 cells 代替 */
  currentText?: string
  /** @deprecated 用 cells 代替 */
  priorText?: string
}

export interface ReportNote {
  NoteID: string
  NoteNo: string
  NoteType: string
  Title: string
  Content: string
  SortOrder: number
  Method: string
}

export interface ReportJob {
  JobID: string
  Kind: string
  Status: string
  Attempts: number
  MaxAttempts: number
  LastError: string
  RunAfter: string
  StartedAt: string | null
  FinishedAt: string | null
}

/** 解析轨迹上的键值对（如 filename=a.pdf） */
export interface ReportTraceField {
  Key: string
  Value: string
}

/** 一条解析/抽取/入库轨迹，按发生顺序排列 */
export interface ReportTraceEntry {
  /** job | load | parse | extract | save | index */
  Stage: string
  /** info | warn | error */
  Level: string
  Message: string
  Fields: ReportTraceField[]
  /** 该步骤耗时（毫秒），非计时步骤为 0 */
  DurationMS: number
  OccurredAt: string
}

/** 一次处理尝试的概况，供「解析日志」的 run 选择器使用 */
export interface ReportTraceRun {
  RunID: string
  /** 这一轮的日志条数 */
  Entries: number
  StartedAt: string
  FinishedAt: string
  /** 这一轮以错误结束（失败尝试也有日志，恰恰最值得回看） */
  Failed: boolean
}

export interface ReportTraceResult {
  ReportID: string
  /** Entries 实际所属的那一轮；请求未指定时由后端回落到最近一次 */
  RunID: string
  /** 最近的处理尝试，最新的在前 */
  Runs: ReportTraceRun[]
  Entries: ReportTraceEntry[]
}

export interface ReportDetail {
  ReportID: string
  Name: string
  Status: string
  ContentType: string
  Filename: string
  StoragePath: string
  FailureReason: string
  SectionCount: number
  /** 公司信息 */
  StockCode: string
  CompanyName: string
  ReportPeriod: string
  Currency: string
  CompanySource: string
  Sections: ReportSection[]
  Statements: ReportStatement[]
  Notes: ReportNote[]
  Jobs: ReportJob[]
}

/** 上传响应（camelCase） */
export interface UploadReportResult {
  reportId: string
  /** 仅新上传有：重复上传不会建任务，因此没有 jobId */
  jobId?: string
  /**
   * true 表示这份文档之前已经传过（按内容指纹识别），reportId 指向已有报告。
   * 此时没有新任务，前端应当直接打开那份报告而不是显示解析进度。
   */
  duplicate?: boolean
}

/** 解析响应（camelCase） */
export interface ParseReportResult {
  jobId: string
  status: string
}

// ---------------------------------------------------------------------------
// 知识库 knowledge
// ---------------------------------------------------------------------------

export interface KnowledgeBaseSummary {
  KnowledgeBaseID: string
  Name: string
  Description: string
  EmbeddingModel: string
  Dimension: number
  DocumentCount: number
  CreatedAt: string
}

export interface ListKnowledgeBasesResult {
  KnowledgeBases: KnowledgeBaseSummary[]
  Total: number
}

export interface KnowledgeDocument {
  DocumentID: string
  Title: string
  SourceKind: string
  SourceRefID: string
  Status: string
  FailureReason: string
  ChunkCount: number
  CreatedAt: string
}

export interface KnowledgeBaseDetail {
  KnowledgeBaseID: string
  Name: string
  Description: string
  EmbeddingModel: string
  Dimension: number
  DocumentCount: number
  CreatedAt: string
  UpdatedAt: string
  Documents: KnowledgeDocument[]
}

/** 文档预览用的切片 */
export interface KnowledgeChunk {
  ChunkID: string
  Index: number
  Content: string
  TokenCount: number
  Metadata: Record<string, string>
}

/** 文档详情：原文 + 有序切片 */
export interface KnowledgeDocumentDetail {
  DocumentID: string
  KnowledgeBaseID: string
  Title: string
  SourceKind: string
  SourceRefID: string
  Status: string
  FailureReason: string
  ChunkCount: number
  Content: string
  Chunks: KnowledgeChunk[]
  CreatedAt: string
  UpdatedAt: string
}

export interface SearchChunk {
  KnowledgeBaseID: string
  DocumentID: string
  ChunkID: string
  Content: string
  Score: number
  Metadata: Record<string, string>
}

export interface SearchResult {
  Chunks: SearchChunk[]
}

export interface CreateKnowledgeBasePayload {
  name: string
  description?: string
  embeddingModel?: string
  dimension?: number
}

export interface AddDocumentPayload {
  title?: string
  sourceKind: string
  /** 来源引用：文件存储路径 / 链接 / 报告 ID —— 正文由服务端按类型读取 */
  sourceRefId: string
}

export interface SearchPayload {
  query: string
  knowledgeBaseIds?: string[]
  topK?: number
}

/** 创建知识库响应（camelCase） */
export interface CreateKnowledgeBaseResult {
  knowledgeBaseId: string
}

/** 新增文档 / 重建索引响应（camelCase） */
export interface DocumentIndexResult {
  documentId: string
  chunkCount: number
}

// ---------------------------------------------------------------------------
// 智能体 agent
// ---------------------------------------------------------------------------

export interface AgentSummary {
  AgentID: string
  Name: string
  Description: string
  Status: string
  Version: number
  ModelConfigID: string
  Model: string
  Provider: string
  /** 系统内置智能体（只读，模型跟随当前激活配置） */
  IsSystem: boolean
}

export interface ListAgentsResult {
  Agents: AgentSummary[]
  Total: number
}

export interface SkillBinding {
  SkillID: string
  Version: number
  Enabled: boolean
}

export interface ToolBinding {
  ToolID: string
  Version: number
  Enabled: boolean
  Config: Record<string, string>
}

export interface AgentDetail {
  AgentID: string
  Name: string
  Description: string
  Status: string
  SystemPrompt: string
  ModelConfigID: string
  Model: string
  Provider: string
  KnowledgeBaseIDs: string[]
  MaxSteps: number
  RetrievalTopK: number
  Version: number
  ParentVersion: number
  CreatedAt: string
  UpdatedAt: string
  PublishedAt: string | null
  Skills: SkillBinding[]
  Tools: ToolBinding[]
  /** 系统内置智能体（只读，模型跟随当前激活配置） */
  IsSystem: boolean
}

export interface CreateAgentPayload {
  name: string
  description?: string
  systemPrompt: string
  modelConfigId: string
  knowledgeBaseIds?: string[]
  maxSteps?: number
  retrievalTopK?: number
}

export interface AddSkillPayload {
  skillId: string
  version?: number
}

export interface BindToolPayload {
  toolId: string
  version?: number
  config?: Record<string, string>
}

/** 创建草稿响应（camelCase） */
export interface AgentVersionResult {
  agentId: string
  version: number
}

/** 派生 / 回滚响应（camelCase） */
export interface AgentVersionChangeResult {
  agentId: string
  version: number
  parentVersion: number
}

/** 绑定技能 / 工具响应（camelCase） */
export interface AgentActionRef {
  agentId: string
}

// ---------------------------------------------------------------------------
// 会话 conversation
// ---------------------------------------------------------------------------

export interface ConversationSummary {
  ConversationID: string
  Title: string
  AgentID: string
  AgentVersion: number
  Status: string
  CreatedAt: string
}

export interface ListConversationsResult {
  Conversations: ConversationSummary[]
  Total: number
}

export interface ChatToolCall {
  ID: string
  Name: string
  Arguments: string
}

export interface ChatMessage {
  Role: string
  Content: string
  Name: string
  ToolCalls: ChatToolCall[]
  CreatedAt: string
}

export interface ConversationTurn {
  TurnID: string
  Index: number
  AgentVersion: number
  Status: string
  Failure: string
  CreatedAt: string
  Messages: ChatMessage[]
}

export interface ConversationDetail {
  ConversationID: string
  Title: string
  AgentID: string
  AgentVersion: number
  Status: string
  Summary: string
  CreatedAt: string
  UpdatedAt: string
  Turns: ConversationTurn[]
}

/** 创建会话响应（camelCase） */
export interface CreateConversationResult {
  conversationId: string
  agentId: string
  agentVersion: number
}

export interface CreateConversationPayload {
  agentId: string
  title?: string
}

/** 开启轮次响应（camelCase） */
export interface StartTurnResult {
  conversationId: string
  turnId: string
}

/** 压缩上下文响应（camelCase） */
export interface CompressContextResult {
  conversationId: string
  summary: string
  compressed: boolean
}

// ---------------------------------------------------------------------------
// 问答 qa
// ---------------------------------------------------------------------------

export interface AskResult {
  Answer: string
  TurnID: string
  Tips: string[]
  Sources: QASource[]
}

export interface QASource {
  Index: number
  KBID: string
  DocumentID: string
  Content: string
  Score: number
  Metadata?: Record<string, string>
}

export interface AskPayload {
  conversationId: string
  question: string
  knowledgeBaseIds?: string[]
}

export interface TokenUsage {
  promptTokens: number
  completionTokens: number
  totalTokens: number
}

// ---------------------------------------------------------------------------
// 分析任务 analysis
// ---------------------------------------------------------------------------

export interface AnalysisTaskSummary {
  TaskID: string
  Title: string
  Status: string
  ConversationID: string
  CreatedAt: string
}

export interface ListTasksResult {
  Tasks: AnalysisTaskSummary[]
  Total: number
}

export interface AnalysisResult {
  TaskID: string
  Title: string
  Status: string
  Result: string
  Failure: string
  ConversationID: string
  ReportIDs: string[]
}

export interface SubmitTaskPayload {
  title?: string
  question: string
  agentId: string
  reportIds?: string[]
}

/** 提交任务响应（camelCase） */
export interface SubmitTaskResult {
  taskId: string
}

/** 执行任务响应（camelCase） */
export interface RunTaskResult {
  taskId: string
  status: string
}

// ---------------------------------------------------------------------------
// 工具 tool
// ---------------------------------------------------------------------------

export interface JSONSchema {
  type?: string
  description?: string
  properties?: Record<string, JSONSchema>
  required?: string[]
  items?: JSONSchema
  enum?: string[]
}

export interface ToolSummary {
  ToolID: string
  Name: string
  Description: string
  Enabled: boolean
  SourceKind: string
  Version: number
  /** 系统内置工具：所有用户可见但不可启停 */
  System: boolean
}

export interface ListToolsResult {
  Tools: ToolSummary[]
  Total: number
}

export interface ToolDetail {
  ToolID: string
  Name: string
  Description: string
  Enabled: boolean
  Version: number
  SourceKind: string
  SourceURI: string
  Handler: string
  Schema: JSONSchema
  TimeoutSeconds: number
  CreatedAt: string
  UpdatedAt: string
}

export interface RegisterToolPayload {
  name: string
  description?: string
  handlerName: string
  schema: JSONSchema
  sourceKind?: string
  sourceUri?: string
  sourceConfig?: Record<string, string>
  timeoutSeconds?: number
}

/** 注册工具响应（camelCase） */
export interface RegisterToolResult {
  toolId: string
}

/** 启用/停用响应（camelCase） */
export interface EnableToolResult {
  toolId: string
  enabled: boolean
}

// ---------------------------------------------------------------------------
// 用户 user
// ---------------------------------------------------------------------------

export interface AuthUser {
  UserID: string
  Username: string
  DisplayName: string
  CreatedAt: string
}

/** 注册 / 登录响应（camelCase + 嵌套用户 DTO） */
export interface AuthResult {
  token: string
  expiresAt: string
  user: AuthUser
}

export interface RegisterPayload {
  username: string
  password: string
  displayName?: string
}

export interface LoginPayload {
  username: string
  password: string
}

// ---------------------------------------------------------------------------
// 模型配置 modelconfig
// ---------------------------------------------------------------------------

export interface ModelParameters {
  Temperature: number
  TopP: number
  MaxTokens: number
  PresencePenalty: number
  FrequencyPenalty: number
  Stop: string[]
}

export interface ModelConfig {
  ConfigID: string
  Name: string
  /** 用途：chat / embedding / rerank */
  Usage: string
  Provider: string
  BaseURL: string
  Model: string
  /** embedding 维度；其他用途为 0 */
  Dimension: number
  Parameters: ModelParameters
  Enabled: boolean
  /** 当前用户该用途下生效的配置 */
  Active: boolean
  /** 系统默认配置：所有用户可见但不可修改 */
  System: boolean
  CreatedAt: string
  UpdatedAt: string
}

export interface ListModelConfigsResult {
  Configs: ModelConfig[]
  Total: number
  /** 向量表维度，供 embedding 配置填写维度时参考 */
  VectorDimension: number
}

export interface CreateModelConfigPayload {
  name: string
  usage: string
  provider: string
  baseUrl?: string
  apiKey?: string
  model: string
  dimension?: number
  parameters?: ModelParameters
}

export interface UpdateModelConfigPayload {
  usage?: string
  baseUrl?: string
  apiKey?: string
  model: string
  dimension?: number
  parameters?: ModelParameters
}

/** 创建 / 更新模型配置响应（camelCase） */
export interface ModelConfigRef {
  configId: string
}

/** 映射来源：自动建议 / 人工确认 / 人工指定 / 人工否决 / 未匹配 */
export type MappingSource = 'auto' | 'confirmed' | 'manual' | 'rejected' | 'unmapped' | 'section'

/** 一行报表科目的映射全貌 */
export interface MappingItem {
  statementId: string
  sortOrder: number
  label: string
  section?: string
  level: number
  /** 按列序展开的金额（披露单位），列标签见 periods */
  cells?: (number | null)[]
  /** 该行所属报表的列标签，季报会有三列 */
  periods?: string[]
  unit?: string
  suggestedCode?: string
  confidence?: number
  code?: string
  source: MappingSource
}

export interface MappingSummary {
  total: number
  mapped: number
  confirmed: number
  manual: number
  rejected: number
  unmapped: number
  section: number
  mustTotal: number
  mustMapped: number
}

export interface MappingListResult {
  reportId: string
  scope: string
  items: MappingItem[]
  summary: MappingSummary
}

export interface MappingUpdate {
  statementId: string
  sortOrder: number
  code: string
  status: 'confirmed' | 'manual' | 'rejected'
}

/** 勾稽校验结果 */
export interface CheckResult {
  code: string
  name: string
  status: 'pass' | 'fail' | 'skipped'
  left?: number
  right?: number
  diff?: number
  tolerance?: number
  detail?: string
}

/** 指标求值过程中引用到的底层科目（下钻用） */
export interface IndicatorOperand {
  code: string
  name?: string
  phase?: 'current' | 'opening'
  value?: number | null
  statementId?: string
  sortOrder?: number
  label?: string
}

/** 单个指标的求值结果 */
export interface IndicatorResult {
  code: string
  name: string
  category: string
  unit: string
  value?: number | null
  raw?: number | null
  status: 'ok' | 'undefined'
  reason?: string
  missing?: string[]
  basis?: string
  decimals: number
  expression: string
  note?: string
  operands?: IndicatorOperand[]
}

export interface IndicatorCoverage {
  mustTotal: number
  mustMapped: number
  missingMust?: string[]
}

export interface IndicatorComputeResult {
  reportId: string
  scope: string
  period: string
  indicators: IndicatorResult[]
  checks: CheckResult[]
  healthy: boolean
  coverage: IndicatorCoverage
  unmapped?: string[]
  warnings?: string[]
}

/** 指标字典条目 */
export interface IndicatorDefinition {
  code: string
  name: string
  category: string
  unit: string
  scale: number
  decimals: number
  expression: string
  note?: string
}

/** 标准科目字典条目（映射下拉用） */
export interface AccountOption {
  code: string
  name: string
  statement: string
  category: string
  periodType: string
  direction: string
  required: 'must' | 'core' | 'extended'
  decimals: number
  aliases?: string[]
}

// ---------------------------------------------------------------------------
// 投资者分析 investor
// ---------------------------------------------------------------------------

/** 标的列表项 */
export interface StockDTO {
  StockCode: string
  CompanyName: string
  /** 行业代码；未归类为空串 */
  IndustryCode: string
  /** 行业中文名；未归类为空串 */
  IndustryName: string
  Currency: string
  Tags: string[]
  /** 报告库里归到这只股票的已上传报告数 */
  ReportCount: number
  /** 最近报告期的 dim_period 标签（如 FY2024）；没有报告为空串 */
  LatestPeriod: string
  CreatedAt: string
  UpdatedAt: string
}

export interface ListStocksResult {
  Stocks: StockDTO[]
  Total: number
}

/** 有报告但尚未登记成标的的公司 */
export interface UnassignedDTO {
  StockCode: string
  CompanyName: string
  ReportCount: number
  LatestPeriod: string
}

export interface ListUnassignedResult {
  Items: UnassignedDTO[]
  Total: number
}

export interface IndustryDTO {
  Code: string
  Name: string
  ParentCode: string
  Level: number
  /** 行业字典来源：sw / custom */
  Standard: string
  SortOrder: number
  /** 该用户归到这个行业下的标的数 */
  StockCount: number
}

export interface ListIndustriesResult {
  Industries: IndustryDTO[]
}

/** 必填科目的映射率；MustTotal 为 0 表示没有科目清单 */
export interface CoverageDTO {
  MustTotal: number
  MustMapped: number
}

/** 指标在某一点上的值；Value 为 null 时 Status 非 ok，Reason 说明原因 */
export interface IndicatorValueDTO {
  Value: number | null
  Status: string
  Reason: string
}

export interface EvidenceDTO {
  Source: string
  Code: string
  Period: string
  /** 报告级证据没有数值 */
  Value: number | null
}

/** 派生结论；Level 为 info / warn / risk */
export interface ConclusionDTO {
  Code: string
  Level: string
  Message: string
  Evidence: EvidenceDTO[] | null
}

/** 序列级提示；Code 为 restated / interim_only / insufficient_history 等 */
export interface WarningDTO {
  Code: string
  Message: string
}

/** 被排除在序列之外的报告；Reason 为机器可读原因 */
export interface ExcludedReportDTO {
  ReportID: string
  ReportName: string
  Period: string
  ParsedAt: string | null
  Reason: string
  Detail: string
}

/** 序列点：一年一个点 */
export interface SeriesPointDTO {
  /** 期间标签（如 FY2024），来自 dim_period */
  Label: string
  Year: number
  /** fy / cumulative / quarter / instant */
  Duration: string
  Quarter: number
  ReportID: string
  Revision: number
  ParsedAt: string
  Healthy: boolean
  Restated: boolean
  Coverage: CoverageDTO
  Indicators: Record<string, IndicatorValueDTO>
  Amounts: Record<string, number>
}

export interface OverviewSourceDTO {
  ReportID: string
  Revision: number
  Period: string
  ParsedAt: string
}

export interface StockOverviewResult {
  StockCode: string
  CompanyName: string
  IndustryCode: string
  IndustryName: string
  Currency: string
  Scope: string
  Points: SeriesPointDTO[]
  Excluded: ExcludedReportDTO[]
  Warnings: WarningDTO[]
  Conclusions: ConclusionDTO[]
  Sources: OverviewSourceDTO[]
}

/** 一个指标的分布；样本不足时后端返回 null */
export interface DistributionDTO {
  Count: number
  Min: number
  P25: number
  Median: number
  P75: number
  Max: number
  Mean: number
}

export interface PeerRankDTO {
  StockCode: string
  StockName: string
  Value: number
  /** 竞赛排名（3,3,5），不是序号 */
  Rank: number
  /** (n-rank)/(n-1)；n 为 1 时为 null */
  Percentile: number | null
}

export interface IndicatorDistributionDTO {
  Code: string
  /** 该指标有值的样本数，可能小于 SampleSize */
  Participants: number
  Distribution: DistributionDTO | null
  Ranking: PeerRankDTO[] | null
}

/** 行业规模合计（元） */
export interface IndustryScaleDTO {
  Revenue: number
  NetProfit: number
  TotalAssets: number
}

/** CR4/HHI 都是 0..1 的小数；HHI 不是万分制 */
export interface ConcentrationDTO {
  CR4: number
  HHI: number
  Members: number
}

export interface IndustryTrendPointDTO {
  Label: string
  Year: number
  Members: number
  Medians: Record<string, number>
}

export interface PeerSampleDTO {
  StockCode: string
  StockName: string
  Coverage: CoverageDTO
  Indicators: Record<string, number>
  Amounts: Record<string, number>
}

/** 没有进入横截面的标的；Reason 为 peer 级原因 */
export interface PeerExclusionDTO {
  StockCode: string
  StockName: string
  Reason: string
  Detail: string
}

export interface CrossSectionDTO {
  Period: string
  Year: number
  Duration: string
  SampleSize: number
  /** Registered = SampleSize + Excluded.length，候选标的全部有交代 */
  Registered: number
  Samples: PeerSampleDTO[]
  Excluded: PeerExclusionDTO[]
  Indicators: IndicatorDistributionDTO[]
  Scale: IndustryScaleDTO | null
  Concentration: ConcentrationDTO | null
  Trend: IndustryTrendPointDTO[]
  Warnings: WarningDTO[]
}

export interface IndustryOverviewResult {
  IndustryCode: string
  IndustryName: string
  Scope: string
  Candidates: number
  CrossSection: CrossSectionDTO
}

/** 分析产物的数值内容；个股与行业共用，行业才有 CrossSection */
export interface AnalysisPayloadDTO {
  Kind: string
  Subject: string
  SubjectName: string
  IndustryCode: string
  IndustryName: string
  Scope: string
  FromYear: number
  ToYear: number
  Years: number
  Points: SeriesPointDTO[]
  Excluded: ExcludedReportDTO[]
  Warnings: WarningDTO[]
  Conclusions: ConclusionDTO[]
  CrossSection: CrossSectionDTO | null
}

export interface GetAnalysisResult {
  AnalysisID: string
  Kind: string
  Subject: string
  Revision: number
  /** queued / running / succeeded / failed */
  Status: string
  Fingerprint: string
  Payload: AnalysisPayloadDTO
  Narrative: string
  /** 解读失败原因（model 未配置等），不影响 Status */
  NarrativeErr: string
  ModelConfigID: string
  PromptVersion: string
  IncludeNarrative: boolean
  CreatedAt: string
  StartedAt: string | null
  FinishedAt: string | null
}

/** 产物列表项：不含 payload，只有状态与区间 */
export interface AnalysisSummaryDTO {
  AnalysisID: string
  Kind: string
  Subject: string
  SubjectName: string
  Revision: number
  Status: string
  FromYear: number
  ToYear: number
  Years: number
  HasNarrative: boolean
  NarrativeErr: string
  CreatedAt: string
  FinishedAt: string | null
}

export interface ListAnalysesResult {
  Analyses: AnalysisSummaryDTO[]
  Total: number
}

/** 登记标的请求体；industryCode 留空表示暂不归类 */
export interface RegisterStockPayload {
  stockCode: string
  companyName?: string
  industryCode?: string
  tags?: string[]
}

/** 修改标的请求体：字段缺省表示不改，空串/空数组表示清空 */
export interface UpdateStockPayload {
  companyName?: string
  industryCode?: string
  tags?: string[]
}

export interface SubmitAnalysisPayload {
  /** stock（默认）/ industry */
  kind?: string
  subject: string
  scope?: string
  /** 仅行业分析生效；为空由后端挑样本里最常见的年报 */
  period?: string
  includeNarrative?: boolean
}

/** 提交结果：status 202 为新建、200 为命中已有产物 */
export interface SubmitAnalysisResult {
  analysisId: string
  kind: string
  subject: string
  revision: number
  status: string
  reused: boolean
  fingerprint: string
}
