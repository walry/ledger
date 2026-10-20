package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	nethttp "net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/dig"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	agentapp "github.com/walry/ledger/internal/application/agent"
	analysisapp "github.com/walry/ledger/internal/application/analysis"
	conversationapp "github.com/walry/ledger/internal/application/conversation"
	knowledgeapp "github.com/walry/ledger/internal/application/knowledge"
	modelconfigapp "github.com/walry/ledger/internal/application/modelconfig"
	qaapp "github.com/walry/ledger/internal/application/qa"
	reportapp "github.com/walry/ledger/internal/application/report"
	toolapp "github.com/walry/ledger/internal/application/tool"
	userapp "github.com/walry/ledger/internal/application/user"

	agentdomain "github.com/walry/ledger/internal/domain/agent"
	analysisdomain "github.com/walry/ledger/internal/domain/analysis"
	conversationdomain "github.com/walry/ledger/internal/domain/conversation"
	convsrv "github.com/walry/ledger/internal/domain/conversation/service"
	"github.com/walry/ledger/internal/domain/ddd"
	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
	modelconfigdomain "github.com/walry/ledger/internal/domain/modelconfig"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
	runtimedomain "github.com/walry/ledger/internal/domain/runtime"
	tooldomain "github.com/walry/ledger/internal/domain/tool"
	userdomain "github.com/walry/ledger/internal/domain/user"

	authinfra "github.com/walry/ledger/internal/infrastructure/auth"
	"github.com/walry/ledger/internal/infrastructure/chunker"
	"github.com/walry/ledger/internal/infrastructure/config"
	"github.com/walry/ledger/internal/infrastructure/embedding"
	"github.com/walry/ledger/internal/infrastructure/eventbus"
	"github.com/walry/ledger/internal/infrastructure/extractor"
	"github.com/walry/ledger/internal/infrastructure/filestore"
	infraidgen "github.com/walry/ledger/internal/infrastructure/idgen"
	"github.com/walry/ledger/internal/infrastructure/llm"
	"github.com/walry/ledger/internal/infrastructure/parser"
	passwordinfra "github.com/walry/ledger/internal/infrastructure/password"
	"github.com/walry/ledger/internal/infrastructure/persistence"
	persistenceagent "github.com/walry/ledger/internal/infrastructure/persistence/agent"
	persistenceanalysis "github.com/walry/ledger/internal/infrastructure/persistence/analysis"
	persistenceconversation "github.com/walry/ledger/internal/infrastructure/persistence/conversation"
	persistenceknowledge "github.com/walry/ledger/internal/infrastructure/persistence/knowledge"
	persistencemodelconfig "github.com/walry/ledger/internal/infrastructure/persistence/modelconfig"
	persistencereport "github.com/walry/ledger/internal/infrastructure/persistence/report"
	persistencetool "github.com/walry/ledger/internal/infrastructure/persistence/tool"
	persistenceuser "github.com/walry/ledger/internal/infrastructure/persistence/user"
	"github.com/walry/ledger/internal/infrastructure/toolhandler"
	"github.com/walry/ledger/internal/infrastructure/vectorstore"
	httpiface "github.com/walry/ledger/internal/interfaces/http"
	"github.com/walry/ledger/internal/interfaces/http/middleware"
	"github.com/walry/ledger/internal/interfaces/job"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// application 持有进程级资源，由 dig 构造后驱动 HTTP 服务生命周期。
type application struct {
	ctx          context.Context
	stop         context.CancelFunc
	cfg          *config.Config
	logger       *slog.Logger
	server       *nethttp.Server
	worker       *job.AnalysisWorker
	reportWorker *job.ReportWorker
}

// registerProviders 把所有依赖的构造方式注册进 dig 容器。
func registerProviders(c *dig.Container, logger *slog.Logger, ctx context.Context, stop context.CancelFunc) error {
	return provideAll(c,
		// 进程级基础依赖
		func() *slog.Logger { return logger },
		func() context.Context { return ctx },
		func() context.CancelFunc { return stop },
		config.Load,
		provideDB,
		provideIDs,
		provideClock,
		provideEventBus,
		provideEventBusPort,

		// 仓储（具体实现 + 领域接口绑定）
		persistencereport.NewRepository,
		persistencereport.NewStatementRepository,
		persistencereport.NewJobRepository,
		provideReportRepository,
		provideStatementRepository,
		provideJobRepository,
		persistenceknowledge.NewRepository,
		provideKnowledgeBaseRepository,
		provideDocumentRepository,
		persistenceagent.NewRepository,
		provideAgentRepository,
		persistenceconversation.NewRepository,
		provideConversationRepository,
		persistenceanalysis.NewRepository,
		provideAnalysisRepository,
		persistencetool.NewRepository,
		provideToolRepository,
		persistencemodelconfig.NewRepository,
		provideModelConfigRepository,
		persistenceuser.NewRepository,
		provideUserRepository,

		// 技术适配器（端口实现）
		provideParser,
		provideExtractor,
		provideFileLoader,
		provideChunker,
		provideLLMFactory,
		provideClientFactory,
		provideEmbedder,
		provideVectorStore,
		provideRetriever,
		provideReranker,
		provideToolRegistry,
		provideToolHandlerFactory,
		providePasswordHasher,
		provideTokenIssuer,
		provideUserTokenIssuer,
		provideTokenVerifier,
		provideFileStore,

		// 领域服务
		provideReportFactory,
		provideAgentFactory,
		provideCompressor,
		provideRAG,
		provideAgentExecutor,
		provideDigitalEmployee,
		provideQAAssistant,

		// 报告用例
		provideEnqueueJobUseCase,
		reportapp.NewUploadReportUseCase,
		reportapp.NewParseReportUseCase,
		reportapp.NewRunParseJobUseCase,
		provideRunIndexJobUseCase,
		reportapp.NewGetReportUseCase,
		reportapp.NewListReportsUseCase,

		// 知识库用例
		knowledgeapp.NewCreateKnowledgeBaseUseCase,
		knowledgeapp.NewAddDocumentUseCase,
		knowledgeapp.NewReindexDocumentUseCase,
		knowledgeapp.NewSearchKnowledgeUseCase,
		knowledgeapp.NewListKnowledgeBasesUseCase,
		knowledgeapp.NewGetKnowledgeBaseUseCase,
		provideIndexReportUseCase,
		provideReportIndexer,

		// 智能体用例
		agentapp.NewCreateDraftUseCase,
		agentapp.NewAddSkillUseCase,
		agentapp.NewBindToolUseCase,
		agentapp.NewPublishUseCase,
		agentapp.NewNewVersionUseCase,
		agentapp.NewRollbackUseCase,
		agentapp.NewListAgentsUseCase,
		agentapp.NewGetAgentUseCase,

		// 会话用例
		conversationapp.NewCreateConversationUseCase,
		conversationapp.NewStartTurnUseCase,
		conversationapp.NewCompressContextUseCase,
		conversationapp.NewListConversationsUseCase,
		conversationapp.NewGetConversationUseCase,

		// 问答用例
		qaapp.NewAskUseCase,
		qaapp.NewAskStreamUseCase,

		// 分析任务用例
		analysisapp.NewSubmitTaskUseCase,
		analysisapp.NewRunTaskUseCase,
		analysisapp.NewGetResultUseCase,
		analysisapp.NewListTasksUseCase,

		// 工具用例
		toolapp.NewRegisterToolUseCase,
		toolapp.NewEnableToolUseCase,
		toolapp.NewListToolsUseCase,
		toolapp.NewGetToolUseCase,

		// 模型配置用例
		modelconfigapp.NewCreateModelConfigUseCase,
		modelconfigapp.NewUpdateModelConfigUseCase,
		modelconfigapp.NewListModelConfigsUseCase,
		modelconfigapp.NewGetModelConfigUseCase,

		// 用户用例
		userapp.NewRegisterUserUseCase,
		userapp.NewLoginUserUseCase,
		userapp.NewGetProfileUseCase,

		// 启动副作用：事件订阅、种子数据
		provideSubscriptions,
		provideSeed,

		// 后台任务、HTTP 接口与进程生命周期
		provideWorker,
		provideReportWorker,
		provideRouterDeps,
		provideRouter,
		provideServer,
		provideApplication,
	)
}

func provideAll(c *dig.Container, providers ...any) error {
	for _, provider := range providers {
		if err := c.Provide(provider); err != nil {
			return fmt.Errorf("dig: provide %T: %w", provider, err)
		}
	}
	return nil
}

// ---------- 基础依赖 ----------

func provideDB(cfg *config.Config, logger *slog.Logger) (*gorm.DB, error) {
	if cfg.DatabaseDSN == "" {
		return nil, errors.New("DATABASE_DSN is required (postgres dsn)")
	}
	db, err := gorm.Open(postgres.Open(cfg.DatabaseDSN), &gorm.Config{})
	if err != nil {
		return nil, err
	}
	if cfg.AutoMigrate {
		if err := persistence.AutoMigrate(db); err != nil {
			return nil, err
		}
		if err := persistence.BackfillLegacyOwner(db); err != nil {
			logger.Warn("backfill legacy data owner failed", "error", err)
		}
	}
	return db, nil
}

func provideIDs() idgen.Generator { return infraidgen.NewUUIDGenerator() }

func provideClock() clock.Clock { return clock.System() }

func provideEventBus() *eventbus.InMemoryBus { return eventbus.NewInMemoryBus() }

func provideEventBusPort(bus *eventbus.InMemoryBus) ddd.EventBus { return bus }

// ---------- 仓储接口绑定 ----------

func provideReportRepository(r *persistencereport.Repository) reportdomain.Repository { return r }

func provideStatementRepository(r *persistencereport.StatementRepository) reportdomain.StatementRepository {
	return r
}

func provideJobRepository(r *persistencereport.JobRepository) reportdomain.JobRepository { return r }

func provideKnowledgeBaseRepository(store *persistenceknowledge.Repository) knowledgedomain.KnowledgeBaseRepository {
	return store
}

func provideDocumentRepository(store *persistenceknowledge.Repository) knowledgedomain.DocumentRepository {
	return store.Documents()
}

func provideAgentRepository(r *persistenceagent.Repository) agentdomain.Repository { return r }

func provideConversationRepository(r *persistenceconversation.Repository) conversationdomain.Repository {
	return r
}

func provideAnalysisRepository(r *persistenceanalysis.Repository) analysisdomain.Repository { return r }

func provideToolRepository(r *persistencetool.Repository) tooldomain.Repository { return r }

func provideModelConfigRepository(r *persistencemodelconfig.Repository) modelconfigdomain.Repository {
	return r
}

func provideUserRepository(r *persistenceuser.Repository) userdomain.Repository { return r }

// ---------- 技术适配器 ----------

func provideParser() reportservice.Parser { return parser.NewDefaultParser() }

func provideExtractor(
	cfg *config.Config,
	factory modelconfigdomain.ClientFactory,
	modelConfigs modelconfigdomain.Repository,
	logger *slog.Logger,
) reportservice.Extractor {
	resolver := func(ctx context.Context) (modelconfigdomain.ClientPort, string, error) {
		if client, model := defaultModelClient(factory, cfg); client != nil {
			return client, model, nil
		}
		if _, err := ddd.RequireOwner(ctx); err != nil {
			return nil, "", err
		}
		configs, _, err := modelConfigs.List(ctx, 0, 1)
		if err != nil || len(configs) == 0 {
			return nil, "", err
		}
		client, err := factory.Create(configs[0])
		if err != nil {
			return nil, "", err
		}
		return client, configs[0].Model(), nil
	}
	llm := extractor.NewLLMExtractorWithResolver(resolver, logger)
	return extractor.NewCompositeExtractor(extractor.NewRuleExtractor(), llm, logger)
}

func provideFileLoader(files httpiface.FileStore) reportapp.FileLoader { return files }

func provideChunker() knowledgesvc.Chunker { return chunker.NewRecursiveChunker() }

func provideLLMFactory() *llm.ClientFactory { return llm.NewClientFactory() }

func provideClientFactory(factory *llm.ClientFactory) modelconfigdomain.ClientFactory { return factory }

func provideEmbedder(cfg *config.Config) knowledgesvc.Embedder {
	model := cfg.EmbeddingModel
	if model == "" {
		model = "text-embedding-3-small"
	}
	return embedding.NewOpenAIEmbedder(cfg.OpenAIBaseURL, cfg.OpenAIAPIKey, model, cfg.EmbeddingDimension)
}

func provideVectorStore(
	ctx context.Context,
	db *gorm.DB,
	embedder knowledgesvc.Embedder,
	cfg *config.Config,
	logger *slog.Logger,
) *vectorstore.PgVectorStore {
	store := vectorstore.NewPgVectorStore(db, embedder, cfg.VectorDimension)
	if err := store.EnsureSchema(ctx); err != nil {
		logger.Warn("ensure vector schema failed; retrieval may not work", "error", err)
	}
	return store
}

func provideRetriever(store *vectorstore.PgVectorStore) knowledgesvc.Retriever { return store }

func provideReranker() knowledgesvc.Reranker { return vectorstore.NewPassthroughReranker() }

func provideToolRegistry(cfg *config.Config) *toolhandler.Registry {
	registry := toolhandler.NewRegistry()
	toolhandler.RegisterBuiltins(registry, toolhandler.BuiltinConfig{
		WebSearchEndpoint: cfg.WebSearchEndpoint,
		WebSearchAPIKey:   cfg.WebSearchAPIKey,
		SQLDSN:            cfg.SQLDSN,
	})
	return registry
}

func provideToolHandlerFactory(registry *toolhandler.Registry) tooldomain.HandlerFactory {
	return registry
}

func providePasswordHasher() userdomain.PasswordHasher { return passwordinfra.NewBcryptHasher() }

func provideTokenIssuer(cfg *config.Config, logger *slog.Logger) *authinfra.TokenIssuer {
	if cfg.AuthSecret == "ledger-dev-secret-change-me" {
		logger.Warn("AUTH_SECRET uses the development default; set a strong secret in production")
	}
	return authinfra.NewTokenIssuer(cfg.AuthSecret, time.Duration(cfg.AuthTokenHours)*time.Hour)
}

func provideUserTokenIssuer(issuer *authinfra.TokenIssuer) userdomain.TokenIssuer { return issuer }

func provideTokenVerifier(issuer *authinfra.TokenIssuer) middleware.TokenVerifier { return issuer }

func provideFileStore() (httpiface.FileStore, error) {
	return filestore.NewLocalStore(os.Getenv("UPLOAD_DIR"))
}

// ---------- 领域服务 ----------

func provideReportFactory(ids idgen.Generator, clk clock.Clock) *reportdomain.Factory {
	return reportdomain.NewFactory(ids, clk)
}

func provideAgentFactory(ids idgen.Generator, clk clock.Clock) *agentdomain.Factory {
	return agentdomain.NewFactory(ids, clk)
}

func provideCompressor(
	cfg *config.Config,
	logger *slog.Logger,
	factory modelconfigdomain.ClientFactory,
) *convsrv.ContextCompressor {
	compressor := convsrv.NewContextCompressor(convsrv.TruncationStrategy{}, 20)
	if client, model := defaultModelClient(factory, cfg); client != nil {
		summarizer := convsrv.NewSummarizingStrategy(client, model)
		return convsrv.NewContextCompressor(convsrv.NewSlidingWindowSummaryStrategy(summarizer), 20)
	}
	logger.Warn("no default LLM configured; context compression falls back to truncation only")
	return compressor
}

func provideRAG(
	retriever knowledgesvc.Retriever,
	reranker knowledgesvc.Reranker,
) *runtimedomain.RAGPipeline {
	return runtimedomain.NewRAGPipeline(retriever, reranker, 5)
}

func provideEnqueueJobUseCase(
	jobs reportdomain.JobRepository,
	reports reportdomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
	cfg *config.Config,
) *reportapp.EnqueueJobUseCase {
	return reportapp.NewEnqueueJobUseCase(jobs, reports, ids, clk, cfg.ReportJobMaxAttempts)
}

func provideIndexReportUseCase(
	reports reportdomain.Repository,
	statements reportdomain.StatementRepository,
	docs knowledgedomain.DocumentRepository,
	kbs knowledgedomain.KnowledgeBaseRepository,
	add *knowledgeapp.AddDocumentUseCase,
	reindex *knowledgeapp.ReindexDocumentUseCase,
	ids idgen.Generator,
	clk clock.Clock,
	cfg *config.Config,
) *knowledgeapp.IndexReportUseCase {
	return knowledgeapp.NewIndexReportUseCase(
		reports, statements, docs, kbs, add, reindex, ids, clk,
		knowledgeapp.ReportIndexConfig{
			DefaultKBID:    cfg.DefaultKBID,
			DefaultKBName:  cfg.DefaultKBName,
			EmbeddingModel: cfg.EmbeddingModel,
			Dimension:      cfg.EmbeddingDimension,
		},
	)
}

func provideReportIndexer(uc *knowledgeapp.IndexReportUseCase) reportapp.ReportIndexer { return uc }

func provideRunIndexJobUseCase(
	reports reportdomain.Repository,
	indexer reportapp.ReportIndexer,
) *reportapp.RunIndexJobUseCase {
	return reportapp.NewRunIndexJobUseCase(reports, indexer)
}

func provideAgentExecutor(
	agents agentdomain.Repository,
	conversations conversationdomain.Repository,
	tools tooldomain.Repository,
	toolFactory tooldomain.HandlerFactory,
	models modelconfigdomain.ClientFactory,
	modelConfigs modelconfigdomain.Repository,
	knowledgeBases knowledgedomain.KnowledgeBaseRepository,
	rag *runtimedomain.RAGPipeline,
	compressor *convsrv.ContextCompressor,
	bus ddd.EventBus,
	ids idgen.Generator,
	clk clock.Clock,
) *runtimedomain.AgentExecutor {
	return runtimedomain.NewAgentExecutor(runtimedomain.AgentExecutorConfig{
		Agents:         agents,
		Conversations:  conversations,
		Tools:          tools,
		ToolFactory:    toolFactory,
		Models:         models,
		ModelConfigs:   modelConfigs,
		KnowledgeBases: knowledgeBases,
		RAG:            rag,
		Compressor:     compressor,
		Events:         bus,
		IDs:            ids,
		Clock:          clk,
	})
}

func provideDigitalEmployee(
	executor *runtimedomain.AgentExecutor,
	tasks analysisdomain.Repository,
	reports reportdomain.Repository,
	statements reportdomain.StatementRepository,
	conversations conversationdomain.Repository,
	bus ddd.EventBus,
	ids idgen.Generator,
	clk clock.Clock,
) *runtimedomain.DigitalEmployee {
	return runtimedomain.NewDigitalEmployee(runtimedomain.DigitalEmployeeConfig{
		Executor:      executor,
		Tasks:         tasks,
		Reports:       reports,
		Statements:    statements,
		Conversations: conversations,
		Events:        bus,
		IDs:           ids,
		Clock:         clk,
	})
}

func provideQAAssistant(executor *runtimedomain.AgentExecutor) *runtimedomain.QAAssistant {
	return runtimedomain.NewQAAssistant(executor)
}

// ---------- 启动副作用 ----------

type eventSubscriptions struct{}

func provideSubscriptions(
	bus *eventbus.InMemoryBus,
	modelConfigs modelconfigdomain.Repository,
	llmFactory *llm.ClientFactory,
	logger *slog.Logger,
) *eventSubscriptions {
	bus.Subscribe("ModelConfigUpdated", func(ctx context.Context, event ddd.DomainEvent) error {
		ev, ok := event.(modelconfigdomain.ModelConfigUpdated)
		if !ok {
			return nil
		}
		mc, err := modelConfigs.FindByID(ctx, ev.ConfigID)
		if err != nil {
			return err
		}
		return llmFactory.OnConfigUpdated(ctx, mc)
	})
	bus.Subscribe("AgentPublished", func(ctx context.Context, event ddd.DomainEvent) error {
		if ev, ok := event.(agentdomain.AgentPublished); ok {
			logger.Info("agent published", "agentId", ev.AgentID.String(), "version", ev.Version)
		}
		return nil
	})
	return &eventSubscriptions{}
}

type seedMarker struct{}

func provideSeed(
	ctx context.Context,
	logger *slog.Logger,
	cfg *config.Config,
	modelConfigs modelconfigdomain.Repository,
	tools tooldomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
) *seedMarker {
	seed(ctx, logger, cfg, modelConfigs, tools, ids, clk)
	return &seedMarker{}
}

// ---------- 接口层与生命周期 ----------

func provideWorker(
	run *analysisapp.RunTaskUseCase,
	tasks analysisdomain.Repository,
	logger *slog.Logger,
) *job.AnalysisWorker {
	return job.NewAnalysisWorker(run, tasks, logger)
}

func provideReportWorker(
	parse *reportapp.RunParseJobUseCase,
	index *reportapp.RunIndexJobUseCase,
	jobs reportdomain.JobRepository,
	logger *slog.Logger,
	cfg *config.Config,
) *job.ReportWorker {
	lease := time.Duration(cfg.ReportJobLeaseSeconds) * time.Second
	return job.NewReportWorker(parse, index, jobs, logger, lease)
}

type routerDepsParams struct {
	dig.In

	Logger *slog.Logger
	Files  httpiface.FileStore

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

	RegisterUser *userapp.RegisterUserUseCase
	LoginUser    *userapp.LoginUserUseCase
	GetProfile   *userapp.GetProfileUseCase

	TokenVerifier middleware.TokenVerifier
}

func provideRouterDeps(p routerDepsParams) httpiface.Deps {
	return httpiface.Deps{
		Logger:              p.Logger,
		Files:               p.Files,
		UploadReport:        p.UploadReport,
		ParseReport:         p.ParseReport,
		GetReport:           p.GetReport,
		ListReports:         p.ListReports,
		CreateKnowledgeBase: p.CreateKnowledgeBase,
		AddDocument:         p.AddDocument,
		ReindexDocument:     p.ReindexDocument,
		SearchKnowledge:     p.SearchKnowledge,
		ListKnowledgeBases:  p.ListKnowledgeBases,
		GetKnowledgeBase:    p.GetKnowledgeBase,
		CreateDraftAgent:    p.CreateDraftAgent,
		AddSkill:            p.AddSkill,
		BindTool:            p.BindTool,
		PublishAgent:        p.PublishAgent,
		NewAgentVersion:     p.NewAgentVersion,
		RollbackAgent:       p.RollbackAgent,
		ListAgents:          p.ListAgents,
		GetAgent:            p.GetAgent,
		CreateConversation:  p.CreateConversation,
		StartTurn:           p.StartTurn,
		CompressContext:     p.CompressContext,
		ListConversations:   p.ListConversations,
		GetConversation:     p.GetConversation,
		Ask:                 p.Ask,
		AskStream:           p.AskStream,
		SubmitTask:          p.SubmitTask,
		RunTask:             p.RunTask,
		GetResult:           p.GetResult,
		ListTasks:           p.ListTasks,
		RegisterTool:        p.RegisterTool,
		EnableTool:          p.EnableTool,
		ListTools:           p.ListTools,
		GetTool:             p.GetTool,
		CreateModelConfig:   p.CreateModelConfig,
		UpdateModelConfig:   p.UpdateModelConfig,
		ListModelConfigs:    p.ListModelConfigs,
		GetModelConfig:      p.GetModelConfig,
		RegisterUser:        p.RegisterUser,
		LoginUser:           p.LoginUser,
		GetProfile:          p.GetProfile,
		TokenVerifier:       p.TokenVerifier,
	}
}

func provideRouter(deps httpiface.Deps) *gin.Engine { return httpiface.NewRouter(deps) }

func provideServer(cfg *config.Config, router *gin.Engine) *nethttp.Server {
	return &nethttp.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		// SSE 需要长连接，写超时必须为 0。
		WriteTimeout: 0,
		IdleTimeout:  120 * time.Second,
	}
}

func provideApplication(
	ctx context.Context,
	stop context.CancelFunc,
	cfg *config.Config,
	logger *slog.Logger,
	server *nethttp.Server,
	worker *job.AnalysisWorker,
	reportWorker *job.ReportWorker,
	_ *eventSubscriptions,
	_ *seedMarker,
) *application {
	return &application{
		ctx: ctx, stop: stop, cfg: cfg, logger: logger, server: server,
		worker: worker, reportWorker: reportWorker,
	}
}

// Run 启动后台工作者与 HTTP 服务，并在收到退出信号后优雅关闭。
func (a *application) Run() error {
	a.worker.Start(a.ctx, a.cfg.AnalysisWorkers)
	a.reportWorker.Start(a.ctx, a.cfg.ReportWorkers)

	go func() {
		a.logger.Info("http server listening", "addr", a.cfg.HTTPAddr)
		if err := a.server.ListenAndServe(); err != nil && !errors.Is(err, nethttp.ErrServerClosed) {
			a.logger.Error("http server error", "error", err)
			a.stop()
		}
	}()

	<-a.ctx.Done()
	a.logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return a.server.Shutdown(shutdownCtx)
}

// defaultModelClient 依据配置构造一个默认模型客户端（用于上下文摘要等辅助调用）。
func defaultModelClient(factory modelconfigdomain.ClientFactory, cfg *config.Config) (modelconfigdomain.ClientPort, string) {
	if cfg.DefaultModel == "" {
		return nil, ""
	}
	provider := modelconfigdomain.ProviderType(cfg.DefaultProvider)
	baseURL, apiKey := cfg.OpenAIBaseURL, cfg.OpenAIAPIKey
	switch provider {
	case modelconfigdomain.ProviderAnthropic:
		baseURL, apiKey = cfg.AnthropicBaseURL, cfg.AnthropicAPIKey
	case modelconfigdomain.ProviderOpenAI, modelconfigdomain.ProviderOpenAICompatible:
	default:
		provider = modelconfigdomain.ProviderOpenAI
	}
	if apiKey == "" {
		return nil, ""
	}
	tmp, err := modelconfigdomain.NewModelConfig(
		modelconfigdomain.NewModelConfigId("__bootstrap__"),
		"",
		"bootstrap", provider, baseURL, apiKey, cfg.DefaultModel,
		modelconfigdomain.DefaultParameters(), time.Now(),
	)
	if err != nil {
		return nil, ""
	}
	client, err := factory.Create(tmp)
	if err != nil {
		return nil, ""
	}
	return client, cfg.DefaultModel
}

// seed 首次启动时写入默认模型配置与内置工具（已存在则跳过）。
func seed(
	ctx context.Context,
	logger *slog.Logger,
	cfg *config.Config,
	modelConfigRepo modelconfigdomain.Repository,
	toolRepo tooldomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
) {
	if _, total, err := modelConfigRepo.List(ctx, 0, 1); err == nil && total == 0 && cfg.DefaultModel != "" {
		provider := modelconfigdomain.ProviderType(cfg.DefaultProvider)
		baseURL, apiKey := cfg.OpenAIBaseURL, cfg.OpenAIAPIKey
		if provider == modelconfigdomain.ProviderAnthropic {
			baseURL, apiKey = cfg.AnthropicBaseURL, cfg.AnthropicAPIKey
		}
		if apiKey != "" {
			mc, err := modelconfigdomain.NewModelConfig(
				modelconfigdomain.NewModelConfigId(ids.New()),
				"",
				"默认模型", provider, baseURL, apiKey, cfg.DefaultModel,
				modelconfigdomain.DefaultParameters(), clk.Now(),
			)
			if err == nil && modelConfigRepo.Save(ctx, mc) == nil {
				logger.Info("seeded default model config", "model", cfg.DefaultModel)
			}
		} else {
			logger.Warn("DEFAULT_MODEL set but no API key provided; skipping model config seed")
		}
	}

	if _, total, err := toolRepo.List(ctx, 0, 1); err == nil && total == 0 {
		for _, spec := range builtinToolSpecs() {
			t, err := tooldomain.NewTool(
				tooldomain.NewToolId(ids.New()),
				"",
				spec.name, spec.description, spec.schema,
				mustToolSource(), mustHandlerRef(spec.name), 30*time.Second, clk.Now(),
			)
			if err != nil {
				logger.Warn("seed tool failed", "tool", spec.name, "error", err)
				continue
			}
			if err := toolRepo.Save(ctx, t); err != nil {
				logger.Warn("persist seeded tool failed", "tool", spec.name, "error", err)
			}
		}
		logger.Info("seeded builtin tools")
	}
}

type toolSpec struct {
	name        string
	description string
	schema      tooldomain.JSONSchema
}

func builtinToolSpecs() []toolSpec {
	return []toolSpec{
		{
			name:        "calculator",
			description: "计算一个算术表达式，支持 + - * / % 与括号。",
			schema: tooldomain.ObjectSchema(map[string]tooldomain.JSONSchema{
				"expression": {Type: "string", Description: "需要计算的表达式，例如 (1+2)*3"},
			}, "expression"),
		},
		{
			name:        "http_request",
			description: "向指定 URL 发起 HTTP 请求并返回响应内容。",
			schema: tooldomain.ObjectSchema(map[string]tooldomain.JSONSchema{
				"url":     {Type: "string", Description: "目标 URL"},
				"method":  {Type: "string", Description: "HTTP 方法，默认 GET"},
				"headers": {Type: "object", Description: "请求头"},
				"body":    {Type: "string", Description: "请求体"},
			}, "url"),
		},
		{
			name:        "web_search",
			description: "联网搜索，返回与查询相关的网页摘要。",
			schema: tooldomain.ObjectSchema(map[string]tooldomain.JSONSchema{
				"query": {Type: "string", Description: "搜索关键词"},
			}, "query"),
		},
		{
			name:        "sql_query",
			description: "执行只读 SQL 查询（仅支持 SELECT）。",
			schema: tooldomain.ObjectSchema(map[string]tooldomain.JSONSchema{
				"sql": {Type: "string", Description: "只读 SQL 语句"},
			}, "sql"),
		},
	}
}

func mustToolSource() tooldomain.ToolSource {
	src, err := tooldomain.NewToolSource(tooldomain.SourceBuiltin, "", nil)
	if err != nil {
		panic(err)
	}
	return src
}

func mustHandlerRef(name string) tooldomain.HandlerRef {
	ref, err := tooldomain.NewHandlerRef(name)
	if err != nil {
		panic(err)
	}
	return ref
}
