package http

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	agentapp "github.com/walry/ledger/internal/application/agent"
	analysisapp "github.com/walry/ledger/internal/application/analysis"
	mappingapp "github.com/walry/ledger/internal/application/coa"
	conversationapp "github.com/walry/ledger/internal/application/conversation"
	exportapp "github.com/walry/ledger/internal/application/export"
	indicatorapp "github.com/walry/ledger/internal/application/indicator"
	investorapp "github.com/walry/ledger/internal/application/investor"
	knowledgeapp "github.com/walry/ledger/internal/application/knowledge"
	modelconfigapp "github.com/walry/ledger/internal/application/modelconfig"
	qaapp "github.com/walry/ledger/internal/application/qa"
	reportapp "github.com/walry/ledger/internal/application/report"
	toolapp "github.com/walry/ledger/internal/application/tool"
	userapp "github.com/walry/ledger/internal/application/user"
	"github.com/walry/ledger/internal/infrastructure/eventhub"
	"github.com/walry/ledger/internal/interfaces/http/middleware"
)

// Deps 汇总路由所需的全部用例与适配器。
type Deps struct {
	Logger *slog.Logger
	Files  FileStore

	UploadReport   *reportapp.UploadReportUseCase
	ParseReport    *reportapp.EnqueueJobUseCase
	GetReport      *reportapp.GetReportUseCase
	ListReports    *reportapp.ListReportsUseCase
	DeleteReport   *reportapp.DeleteReportUseCase
	UpdateOverride *reportapp.UpdateStatementOverrideUseCase
	ResetOverride  *reportapp.ResetStatementOverrideUseCase
	GetParsed      *reportapp.GetParsedReportUseCase
	GetTrace       *reportapp.GetTraceUseCase
	RunExtract     *reportapp.RunExtractOnlyUseCase

	ComputeIndicators *indicatorapp.ComputeUseCase
	ListIndicatorDefs *indicatorapp.ListDefinitionsUseCase

	ListMappings   *mappingapp.ListMappingsUseCase
	UpdateMappings *mappingapp.UpdateMappingsUseCase
	ResetMappings  *mappingapp.ResetMappingsUseCase
	ListAccounts   *mappingapp.ListAccountsUseCase

	ExportIndicators *exportapp.IndicatorsUseCase

	CreateKnowledgeBase *knowledgeapp.CreateKnowledgeBaseUseCase
	AddDocument         *knowledgeapp.AddDocumentUseCase
	ReindexDocument     *knowledgeapp.ReindexDocumentUseCase
	SearchKnowledge     *knowledgeapp.SearchKnowledgeUseCase
	ListKnowledgeBases  *knowledgeapp.ListKnowledgeBasesUseCase
	GetKnowledgeBase    *knowledgeapp.GetKnowledgeBaseUseCase
	GetDocument         *knowledgeapp.GetDocumentUseCase
	DeleteDocument      *knowledgeapp.DeleteDocumentUseCase
	// EventHub 用于报告处理事件的 SSE 推送，可为 nil
	EventHub *eventhub.Hub

	CreateDraftAgent *agentapp.CreateDraftUseCase
	AddSkill         *agentapp.AddSkillUseCase
	BindTool         *agentapp.BindToolUseCase
	PublishAgent     *agentapp.PublishUseCase
	NewAgentVersion  *agentapp.NewVersionUseCase
	RollbackAgent    *agentapp.RollbackUseCase
	ListAgents       *agentapp.ListAgentsUseCase
	GetAgent         *agentapp.GetAgentUseCase
	DeleteAgent      *agentapp.DeleteAgentUseCase
	UpdatePrompt     *agentapp.UpdateSystemPromptUseCase
	RemoveSkill      *agentapp.RemoveSkillUseCase
	UnbindTool       *agentapp.UnbindToolUseCase

	CreateConversation *conversationapp.CreateConversationUseCase
	StartTurn          *conversationapp.StartTurnUseCase
	CompressContext    *conversationapp.CompressContextUseCase
	ListConversations  *conversationapp.ListConversationsUseCase
	GetConversation    *conversationapp.GetConversationUseCase

	Ask       *qaapp.AskUseCase
	AskStream *qaapp.AskStreamUseCase

	SubmitTask *analysisapp.SubmitTaskUseCase
	RunTask    *analysisapp.RunTaskUseCase
	GetResult  *analysisapp.GetResultUseCase
	ListTasks  *analysisapp.ListTasksUseCase

	RegisterTool *toolapp.RegisterToolUseCase
	EnableTool   *toolapp.EnableToolUseCase
	ListTools    *toolapp.ListToolsUseCase
	GetTool      *toolapp.GetToolUseCase

	CreateModelConfig *modelconfigapp.CreateModelConfigUseCase
	UpdateModelConfig *modelconfigapp.UpdateModelConfigUseCase
	ListModelConfigs  *modelconfigapp.ListModelConfigsUseCase
	GetModelConfig    *modelconfigapp.GetModelConfigUseCase
	ActivateModel     *modelconfigapp.ActivateModelConfigUseCase

	RegisterUser *userapp.RegisterUserUseCase
	LoginUser    *userapp.LoginUserUseCase
	GetProfile   *userapp.GetProfileUseCase

	ListStocks       *investorapp.ListStocksUseCase
	RegisterStock    *investorapp.RegisterStockUseCase
	UpdateStock      *investorapp.UpdateStockUseCase
	DeleteStock      *investorapp.DeleteStockUseCase
	ListUnassigned   *investorapp.ListUnassignedUseCase
	ListIndustries   *investorapp.ListIndustriesUseCase
	StockOverview    *investorapp.StockOverviewUseCase
	IndustryOverview *investorapp.IndustryOverviewUseCase

	SubmitAnalysis *investorapp.SubmitAnalysisUseCase
	GetAnalysis    *investorapp.GetAnalysisUseCase
	ListAnalyses   *investorapp.ListAnalysesUseCase

	TokenVerifier middleware.TokenVerifier
}

// NewRouter 组装 HTTP 路由。
func NewRouter(d Deps) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}

	r := gin.New()
	r.Use(middleware.RequestIDMiddleware(), middleware.RecoveryMiddleware(logger), middleware.LogMiddleware(logger))

	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })

	reports := NewReportHandler(d.UploadReport, d.ParseReport, d.GetReport, d.ListReports, d.DeleteReport, d.UpdateOverride, d.ResetOverride, d.GetParsed, d.GetTrace, d.RunExtract, d.Files, d.EventHub)
	kb := NewKnowledgeHandler(d.CreateKnowledgeBase, d.AddDocument, d.ReindexDocument, d.SearchKnowledge, d.ListKnowledgeBases, d.GetKnowledgeBase, d.GetDocument, d.DeleteDocument)
	agents := NewAgentHandler(d.CreateDraftAgent, d.AddSkill, d.BindTool, d.PublishAgent, d.NewAgentVersion, d.RollbackAgent, d.ListAgents, d.GetAgent, d.DeleteAgent, d.UpdatePrompt, d.RemoveSkill, d.UnbindTool)
	convs := NewConversationHandler(d.CreateConversation, d.StartTurn, d.CompressContext, d.ListConversations, d.GetConversation)
	qa := NewQAHandler(d.Ask, d.AskStream)
	analysis := NewAnalysisHandler(d.SubmitTask, d.RunTask, d.GetResult, d.ListTasks)
	tools := NewToolHandler(d.RegisterTool, d.EnableTool, d.ListTools, d.GetTool)
	investor := NewInvestorHandler(d.ListStocks, d.RegisterStock, d.UpdateStock, d.DeleteStock, d.ListUnassigned, d.ListIndustries, d.StockOverview, d.IndustryOverview, d.SubmitAnalysis, d.GetAnalysis, d.ListAnalyses)
	models := NewModelConfigHandler(d.CreateModelConfig, d.UpdateModelConfig, d.ListModelConfigs, d.GetModelConfig, d.ActivateModel)
	auth := NewAuthHandler(d.RegisterUser, d.LoginUser, d.GetProfile)
	indicators := NewIndicatorHandler(d.ComputeIndicators, d.ListIndicatorDefs)
	mappings := NewMappingHandler(d.ListMappings, d.UpdateMappings, d.ResetMappings, d.ListAccounts)
	exports := NewExportHandler(d.ExportIndicators)

	api := r.Group("/api")
	{
		// 公开接口：注册与登录。
		api.POST("/auth/register", auth.Register)
		api.POST("/auth/login", auth.Login)
	}

	// 其余接口均需携带 Bearer 令牌。
	secured := api.Group("")
	secured.Use(middleware.AuthMiddleware(d.TokenVerifier))
	{
		secured.GET("/auth/me", auth.Me)

		secured.POST("/reports", reports.Upload)
		secured.GET("/reports", reports.List)
		secured.GET("/reports/:id", reports.Get)
		secured.DELETE("/reports/:id", reports.Delete)
		secured.PUT("/reports/:id/statement-overrides", reports.UpdateStatementOverride)
		secured.DELETE("/reports/:id/statement-overrides", reports.ResetStatementOverride)
		secured.POST("/reports/:id/parse", reports.Parse)
		// 解析调试入口：只读中间产物 / 完整原文 / 只重跑抽取
		secured.GET("/reports/:id/parsed", reports.GetParsed)
		secured.GET("/reports/:id/raw", reports.GetRaw)
		secured.GET("/reports/:id/trace", reports.Trace)
		secured.POST("/reports/:id/extract", reports.RunExtract)
		// 事件推送（SSE）：放在 /reports/:id 之外，避免与路径参数冲突
		secured.GET("/report-events", reports.Events)
		secured.GET("/reports/:id/indicators", indicators.Compute)
		secured.GET("/accounts", mappings.Accounts)
		secured.GET("/reports/:id/mappings", mappings.List)
		secured.PUT("/reports/:id/mappings", mappings.Update)
		secured.DELETE("/reports/:id/mappings", mappings.Reset)
		secured.GET("/reports/:id/export/indicators.xlsx", exports.Indicators)
		secured.GET("/indicators", indicators.Definitions)

		secured.GET("/knowledge-bases", kb.ListKnowledgeBases)
		secured.POST("/knowledge-bases", kb.CreateKnowledgeBase)
		secured.GET("/knowledge-bases/:id", kb.GetKnowledgeBase)
		secured.POST("/knowledge-bases/:id/documents", kb.AddDocument)
		secured.GET("/documents/:id", kb.GetDocument)
		secured.DELETE("/documents/:id", kb.DeleteDocument)
		secured.POST("/documents/:id/reindex", kb.Reindex)
		secured.POST("/knowledge/search", kb.Search)

		secured.GET("/agents", agents.List)
		secured.GET("/agents/:id", agents.Get)
		secured.DELETE("/agents/:id", agents.Delete)
		secured.POST("/agents", agents.CreateDraft)
		secured.PUT("/agents/:id/system-prompt", agents.UpdateSystemPrompt)
		secured.POST("/agents/:id/skills", agents.AddSkill)
		secured.DELETE("/agents/:id/skills/:skillId", agents.RemoveSkill)
		secured.POST("/agents/:id/tools", agents.BindTool)
		secured.DELETE("/agents/:id/tools/:toolId", agents.UnbindTool)
		secured.POST("/agents/:id/publish", agents.Publish)
		secured.POST("/agents/:id/versions", agents.NewVersion)
		secured.POST("/agents/:id/rollback", agents.Rollback)

		secured.GET("/conversations", convs.List)
		secured.POST("/conversations", convs.Create)
		secured.GET("/conversations/:id", convs.Get)
		secured.POST("/conversations/:id/turns", convs.StartTurn)
		secured.POST("/conversations/:id/compress", convs.Compress)

		secured.POST("/qa/ask", qa.Ask)
		secured.GET("/qa/ask/stream", qa.AskStream)
		secured.POST("/qa/ask/stream", qa.AskStream)

		secured.GET("/analysis/tasks", analysis.List)
		secured.POST("/analysis/tasks", analysis.Submit)
		secured.POST("/analysis/tasks/:id/run", analysis.Run)
		secured.GET("/analysis/tasks/:id", analysis.Get)

		// 投资者分析：标的登记、行业归类、未归类清单。
		// 静态路径 unassigned 必须与 :code 同级共存，gin 会优先匹配静态段。
		secured.GET("/investor/stocks", investor.ListStocks)
		secured.GET("/investor/stocks/unassigned", investor.Unassigned)
		secured.GET("/investor/stocks/:code/overview", investor.StockOverview)
		secured.POST("/investor/stocks", investor.RegisterStock)
		secured.PUT("/investor/stocks/:code", investor.UpdateStock)
		secured.DELETE("/investor/stocks/:code", investor.DeleteStock)
		secured.GET("/investor/industries", investor.Industries)
		secured.GET("/investor/industries/:code/overview", investor.IndustryOverview)

		// 异步分析产物。提交与复用都是这里的入口：命中同指纹的 succeeded
		// 产物时返回 200 + reused=true，不新占一个 revision。
		secured.POST("/investor/analyses", investor.SubmitAnalysis)
		secured.GET("/investor/analyses", investor.ListAnalyses)
		secured.GET("/investor/analyses/:id", investor.GetAnalysis)

		secured.GET("/tools", tools.List)
		secured.POST("/tools", tools.Register)
		secured.GET("/tools/:id", tools.Get)
		secured.POST("/tools/:id/enable", tools.Enable)

		secured.GET("/model-configs", models.List)
		secured.POST("/model-configs", models.Create)
		secured.GET("/model-configs/:id", models.Get)
		secured.PUT("/model-configs/:id", models.Update)
		secured.POST("/model-configs/:id/activate", models.Activate)
	}

	return r
}
