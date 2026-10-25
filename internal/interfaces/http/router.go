package http

import (
	"log/slog"

	"github.com/gin-gonic/gin"

	agentapp "github.com/walry/ledger/internal/application/agent"
	analysisapp "github.com/walry/ledger/internal/application/analysis"
	conversationapp "github.com/walry/ledger/internal/application/conversation"
	knowledgeapp "github.com/walry/ledger/internal/application/knowledge"
	modelconfigapp "github.com/walry/ledger/internal/application/modelconfig"
	qaapp "github.com/walry/ledger/internal/application/qa"
	reportapp "github.com/walry/ledger/internal/application/report"
	toolapp "github.com/walry/ledger/internal/application/tool"
	userapp "github.com/walry/ledger/internal/application/user"
	"github.com/walry/ledger/internal/interfaces/http/middleware"
)

// Deps 汇总路由所需的全部用例与适配器。
type Deps struct {
	Logger *slog.Logger
	Files  FileStore

	UploadReport *reportapp.UploadReportUseCase
	ParseReport  *reportapp.EnqueueJobUseCase
	GetReport    *reportapp.GetReportUseCase
	ListReports  *reportapp.ListReportsUseCase

	CreateKnowledgeBase *knowledgeapp.CreateKnowledgeBaseUseCase
	AddDocument         *knowledgeapp.AddDocumentUseCase
	ReindexDocument     *knowledgeapp.ReindexDocumentUseCase
	SearchKnowledge     *knowledgeapp.SearchKnowledgeUseCase
	ListKnowledgeBases  *knowledgeapp.ListKnowledgeBasesUseCase
	GetKnowledgeBase    *knowledgeapp.GetKnowledgeBaseUseCase

	CreateDraftAgent *agentapp.CreateDraftUseCase
	AddSkill         *agentapp.AddSkillUseCase
	BindTool         *agentapp.BindToolUseCase
	PublishAgent     *agentapp.PublishUseCase
	NewAgentVersion  *agentapp.NewVersionUseCase
	RollbackAgent    *agentapp.RollbackUseCase
	ListAgents       *agentapp.ListAgentsUseCase
	GetAgent         *agentapp.GetAgentUseCase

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

	reports := NewReportHandler(d.UploadReport, d.ParseReport, d.GetReport, d.ListReports, d.Files)
	kb := NewKnowledgeHandler(d.CreateKnowledgeBase, d.AddDocument, d.ReindexDocument, d.SearchKnowledge, d.ListKnowledgeBases, d.GetKnowledgeBase)
	agents := NewAgentHandler(d.CreateDraftAgent, d.AddSkill, d.BindTool, d.PublishAgent, d.NewAgentVersion, d.RollbackAgent, d.ListAgents, d.GetAgent)
	convs := NewConversationHandler(d.CreateConversation, d.StartTurn, d.CompressContext, d.ListConversations, d.GetConversation)
	qa := NewQAHandler(d.Ask, d.AskStream)
	analysis := NewAnalysisHandler(d.SubmitTask, d.RunTask, d.GetResult, d.ListTasks)
	tools := NewToolHandler(d.RegisterTool, d.EnableTool, d.ListTools, d.GetTool)
	models := NewModelConfigHandler(d.CreateModelConfig, d.UpdateModelConfig, d.ListModelConfigs, d.GetModelConfig, d.ActivateModel)
	auth := NewAuthHandler(d.RegisterUser, d.LoginUser, d.GetProfile)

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
		secured.POST("/reports/:id/parse", reports.Parse)

		secured.GET("/knowledge-bases", kb.ListKnowledgeBases)
		secured.POST("/knowledge-bases", kb.CreateKnowledgeBase)
		secured.GET("/knowledge-bases/:id", kb.GetKnowledgeBase)
		secured.POST("/knowledge-bases/:id/documents", kb.AddDocument)
		secured.POST("/documents/:id/reindex", kb.Reindex)
		secured.POST("/knowledge/search", kb.Search)

		secured.GET("/agents", agents.List)
		secured.GET("/agents/:id", agents.Get)
		secured.POST("/agents", agents.CreateDraft)
		secured.POST("/agents/:id/skills", agents.AddSkill)
		secured.POST("/agents/:id/tools", agents.BindTool)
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
