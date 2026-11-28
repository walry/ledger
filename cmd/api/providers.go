package main

import (
	"context"
	"errors"
	"fmt"
	stdlog "log"
	"log/slog"
	nethttp "net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/dig"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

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

	agentdomain "github.com/walry/ledger/internal/domain/agent"
	analysisdomain "github.com/walry/ledger/internal/domain/analysis"
	coadomain "github.com/walry/ledger/internal/domain/coa"
	conversationdomain "github.com/walry/ledger/internal/domain/conversation"
	convsrv "github.com/walry/ledger/internal/domain/conversation/service"
	"github.com/walry/ledger/internal/domain/ddd"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	investordomain "github.com/walry/ledger/internal/domain/investor"
	investorsvc "github.com/walry/ledger/internal/domain/investor/service"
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
	"github.com/walry/ledger/internal/infrastructure/documentreader"
	"github.com/walry/ledger/internal/infrastructure/embedding"
	"github.com/walry/ledger/internal/infrastructure/eventbus"
	"github.com/walry/ledger/internal/infrastructure/eventhub"
	"github.com/walry/ledger/internal/infrastructure/excel"
	"github.com/walry/ledger/internal/infrastructure/extractor"
	"github.com/walry/ledger/internal/infrastructure/filestore"
	infraidgen "github.com/walry/ledger/internal/infrastructure/idgen"
	"github.com/walry/ledger/internal/infrastructure/llm"
	"github.com/walry/ledger/internal/infrastructure/narrative"
	"github.com/walry/ledger/internal/infrastructure/parser"
	passwordinfra "github.com/walry/ledger/internal/infrastructure/password"
	"github.com/walry/ledger/internal/infrastructure/persistence"
	persistenceagent "github.com/walry/ledger/internal/infrastructure/persistence/agent"
	persistenceanalysis "github.com/walry/ledger/internal/infrastructure/persistence/analysis"
	persistencecoa "github.com/walry/ledger/internal/infrastructure/persistence/coa"
	persistenceconversation "github.com/walry/ledger/internal/infrastructure/persistence/conversation"
	persistenceinvestor "github.com/walry/ledger/internal/infrastructure/persistence/investor"
	persistenceknowledge "github.com/walry/ledger/internal/infrastructure/persistence/knowledge"
	persistencemodelconfig "github.com/walry/ledger/internal/infrastructure/persistence/modelconfig"
	persistencereport "github.com/walry/ledger/internal/infrastructure/persistence/report"
	persistencetool "github.com/walry/ledger/internal/infrastructure/persistence/tool"
	persistenceuser "github.com/walry/ledger/internal/infrastructure/persistence/user"
	"github.com/walry/ledger/internal/infrastructure/rerank"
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
	ctx            context.Context
	stop           context.CancelFunc
	cfg            *config.Config
	logger         *slog.Logger
	server         *nethttp.Server
	worker         *job.AnalysisWorker
	investorWorker *job.InvestorWorker
	reportWorker   *job.ReportWorker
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
		persistencereport.NewNoteRepository,
		persistencereport.NewJobRepository,
		persistencereport.NewTraceRepository,
		persistencereport.NewPeriodRepository,
		persistencereport.NewRunRepository,
		persistencereport.NewSnapshotRepository,
		persistencereport.NewRowMappingRepository,
		persistencereport.NewFactOverrideRepository,
		provideReportRepository,
		provideNoteRepository,
		provideJobRepository,
		provideTraceRepository,
		providePeriodRepository,
		provideRunRepository,
		provideSnapshotRepository,
		provideRowMappingRepository,
		provideFactOverrideRepository,
		provideReportStockRepository,
		persistenceinvestor.NewRepository,
		persistenceinvestor.NewIndustryRepository,
		persistenceinvestor.NewAnalysisRepository,
		provideInvestorStockRepository,
		provideInvestorIndustryRepository,
		provideInvestorAnalysisRepository,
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
		eventhub.NewHub,
		provideParser,
		provideExtractorBundle,
		provideExtractor,
		provideExtractorVariants,
		provideFileLoader,
		provideChunker,
		provideLLMFactory,
		provideClientFactory,
		provideChatResolver,
		provideEmbeddingDimension,
		provideEmbeddingResolver,
		provideEmbedder,
		provideEmbeddingInfo,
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
		provideDocumentReader,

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
		reportapp.NewGetParsedReportUseCase,
		reportapp.NewGetTraceUseCase,
		reportapp.NewRunExtractOnlyUseCase,
		reportapp.NewListReportsUseCase,
		reportapp.NewDeleteReportUseCase,
		reportapp.NewUpdateStatementOverrideUseCase,
		reportapp.NewResetStatementOverrideUseCase,
		provideReportFileRemover,

		// 公式库 / 指标
		persistencecoa.NewCatalog,
		provideCOACatalog,
		provideIndicatorRegistry,
		indicatorapp.NewComputeUseCase,
		indicatorapp.NewListDefinitionsUseCase,
		mappingapp.NewListMappingsUseCase,
		mappingapp.NewUpdateMappingsUseCase,
		mappingapp.NewResetMappingsUseCase,
		mappingapp.NewListAccountsUseCase,

		// 导出
		excel.NewWriter,
		provideWorkbookWriter,
		exportapp.NewIndicatorsUseCase,

		// 知识库用例
		knowledgeapp.NewCreateKnowledgeBaseUseCase,
		knowledgeapp.NewAddDocumentUseCase,
		knowledgeapp.NewReindexDocumentUseCase,
		knowledgeapp.NewSearchKnowledgeUseCase,
		knowledgeapp.NewListKnowledgeBasesUseCase,
		knowledgeapp.NewGetKnowledgeBaseUseCase,
		knowledgeapp.NewGetDocumentUseCase,
		knowledgeapp.NewDeleteDocumentUseCase,
		provideIndexReportUseCase,
		provideDeleteReportIndexUseCase,
		provideReportIndexer,
		provideReportIndexRemover,

		// 智能体用例
		agentapp.NewCreateDraftUseCase,
		agentapp.NewAddSkillUseCase,
		agentapp.NewBindToolUseCase,
		agentapp.NewPublishUseCase,
		agentapp.NewNewVersionUseCase,
		agentapp.NewRollbackUseCase,
		agentapp.NewListAgentsUseCase,
		agentapp.NewGetAgentUseCase,
		agentapp.NewDeleteAgentUseCase,
		agentapp.NewUpdateSystemPromptUseCase,
		agentapp.NewRemoveSkillUseCase,
		agentapp.NewUnbindToolUseCase,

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
		modelconfigapp.NewActivateModelConfigUseCase,
		modelconfigapp.NewListModelConfigsUseCase,
		modelconfigapp.NewGetModelConfigUseCase,

		// 用户用例
		userapp.NewRegisterUserUseCase,
		userapp.NewLoginUserUseCase,
		userapp.NewGetProfileUseCase,

		// 投资者分析用例
		investorapp.NewRegisterStockUseCase,
		investorapp.NewUpdateStockUseCase,
		investorapp.NewDeleteStockUseCase,
		investorapp.NewListStocksUseCase,
		investorapp.NewListUnassignedUseCase,
		investorapp.NewListIndustriesUseCase,
		investorapp.NewSeriesCollector,
		investorapp.NewStockOverviewUseCase,
		investorapp.NewIndustryCollector,
		investorapp.NewIndustryOverviewUseCase,
		investorapp.NewSubmitAnalysisUseCase,
		investorapp.NewRunAnalysisUseCase,
		investorapp.NewGetAnalysisUseCase,
		investorapp.NewListAnalysesUseCase,

		// 解读生成器：只做一次固定提示词的补全，不走 ReAct 循环。
		narrative.NewGenerator,
		provideNarrativeGenerator,

		// 启动副作用：事件订阅、种子数据
		provideSubscriptions,
		provideSeed,

		// 后台任务、HTTP 接口与进程生命周期
		provideWorker,
		provideInvestorWorker,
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
	// 队列 worker 每 2s 空轮询一次，默认 logger 会把 ErrRecordNotFound 当作错误
	// 连 SQL 一起打印，日志量远大于业务日志。这里忽略 record not found，
	// 只保留慢查询与真正的错误，避免淹没排查信息。
	gormLogger := gormlogger.New(
		stdlog.New(os.Stdout, "", stdlog.LstdFlags),
		gormlogger.Config{
			SlowThreshold:             500 * time.Millisecond,
			LogLevel:                  gormlogger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		},
	)
	db, err := gorm.Open(postgres.Open(cfg.DatabaseDSN), &gorm.Config{Logger: gormLogger})
	if err != nil {
		return nil, err
	}
	if cfg.AutoMigrate {
		if err := persistence.AutoMigrate(db); err != nil {
			return nil, err
		}
		if err := persistence.CreateEffectiveFactView(db); err != nil {
			return nil, err
		}
		if err := persistence.SeedStandardAccounts(db); err != nil {
			return nil, err
		}
		if err := persistence.SeedIndustries(db); err != nil {
			return nil, err
		}
		if err := persistence.BackfillModelConfigUsage(db); err != nil {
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

func provideNoteRepository(r *persistencereport.NoteRepository) reportdomain.NoteRepository {
	return r
}

func provideJobRepository(r *persistencereport.JobRepository) reportdomain.JobRepository { return r }

func provideTraceRepository(r *persistencereport.TraceRepository) reportdomain.TraceRepository {
	return r
}

func providePeriodRepository(r *persistencereport.PeriodRepository) reportdomain.PeriodRepository {
	return r
}

func provideRunRepository(r *persistencereport.RunRepository) reportdomain.RunRepository { return r }

func provideSnapshotRepository(r *persistencereport.SnapshotRepository) reportdomain.SnapshotRepository {
	return r
}

func provideRowMappingRepository(r *persistencereport.RowMappingRepository) reportdomain.RowMappingRepository {
	return r
}

func provideFactOverrideRepository(r *persistencereport.FactOverrideRepository) reportdomain.FactOverrideRepository {
	return r
}

func provideReportStockRepository(r *persistencereport.Repository) reportdomain.StockRepository {
	return r
}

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

func provideInvestorStockRepository(r *persistenceinvestor.Repository) investordomain.StockRepository {
	return r
}

func provideInvestorIndustryRepository(
	r *persistenceinvestor.IndustryRepository,
) investordomain.IndustryRepository {
	return r
}

func provideInvestorAnalysisRepository(
	r *persistenceinvestor.AnalysisRepository,
) investordomain.AnalysisRepository {
	return r
}

// ---------- 技术适配器 ----------

func provideParser(logger *slog.Logger) reportservice.Parser {
	return parser.NewDefaultParserWithLogger(logger)
}

// extractorBundle 同时持有默认复合抽取器和 rule/llm 单实例。
// 单实例只供调试接口对比抽取结果，生产链路始终使用复合抽取器。
type extractorBundle struct {
	defaultExtractor reportservice.Extractor
	variants         reportapp.ExtractorVariants
}

func provideExtractorBundle(chat *llm.ChatResolver, logger *slog.Logger) *extractorBundle {
	rule := extractor.NewRuleExtractorWithLogger(logger)
	llmExtractor := extractor.NewLLMExtractorWithResolver(chat.Resolve, logger)
	return &extractorBundle{
		defaultExtractor: extractor.NewCompositeExtractor(rule, llmExtractor, logger),
		variants:         reportapp.ExtractorVariants{Rule: rule, LLM: llmExtractor},
	}
}

func provideExtractor(b *extractorBundle) reportservice.Extractor { return b.defaultExtractor }

func provideExtractorVariants(b *extractorBundle) reportapp.ExtractorVariants { return b.variants }

func provideFileLoader(files httpiface.FileStore) reportapp.FileLoader { return files }

func provideChunker() knowledgesvc.Chunker { return chunker.NewRecursiveChunker() }

func provideLLMFactory() *llm.ClientFactory { return llm.NewClientFactory() }

func provideClientFactory(factory *llm.ClientFactory) modelconfigdomain.ClientFactory { return factory }

func provideChatResolver(factory *llm.ClientFactory, repo modelconfigdomain.Repository) *llm.ChatResolver {
	return llm.NewChatResolver(repo, factory)
}

func provideEmbeddingDimension(cfg *config.Config) modelconfigapp.EmbeddingDimension {
	return modelconfigapp.EmbeddingDimension(cfg.VectorDimension)
}

func provideEmbeddingResolver(repo modelconfigdomain.Repository, cfg *config.Config) *embedding.Resolver {
	return embedding.NewResolver(repo, cfg.VectorDimension)
}

func provideEmbedder(resolver *embedding.Resolver) knowledgesvc.Embedder { return resolver }

func provideEmbeddingInfo(resolver *embedding.Resolver) knowledgeapp.EmbeddingInfoProvider {
	return resolver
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

func provideReranker(repo modelconfigdomain.Repository) knowledgesvc.Reranker {
	return rerank.NewResolver(repo)
}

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

// provideDocumentReader 按来源类型装配读文档实现：报告走报告仓库、
// 文件走文件存储 + 解析器、链接走抓取 + HTML 转文本。
func provideDocumentReader(
	files httpiface.FileStore,
	parser reportservice.Parser,
	reports reportdomain.Repository,
) knowledgesvc.DocumentReader {
	return knowledgesvc.NewReaderRegistry(
		documentreader.NewReportReader(reports),
		documentreader.NewFileReader(files, parser),
		documentreader.NewURLReader(),
	)
}

// ---------- 领域服务 ----------

func provideReportFactory(ids idgen.Generator, clk clock.Clock) *reportdomain.Factory {
	return reportdomain.NewFactory(ids, clk)
}

func provideAgentFactory(ids idgen.Generator, clk clock.Clock) *agentdomain.Factory {
	return agentdomain.NewFactory(ids, clk)
}

func provideCompressor(chat *llm.ChatResolver) *convsrv.ContextCompressor {
	summarizer := convsrv.NewSummarizingStrategy(llm.NewResolvingClient(chat), "")
	return convsrv.NewContextCompressor(convsrv.NewSlidingWindowSummaryStrategy(summarizer), 20)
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
	hub *eventhub.Hub,
) *reportapp.EnqueueJobUseCase {
	return reportapp.NewEnqueueJobUseCase(jobs, reports, ids, clk, cfg.ReportJobMaxAttempts, hub)
}

func provideIndexReportUseCase(
	reports reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	notes reportdomain.NoteRepository,
	docs knowledgedomain.DocumentRepository,
	kbs knowledgedomain.KnowledgeBaseRepository,
	add *knowledgeapp.AddDocumentUseCase,
	reindex *knowledgeapp.ReindexDocumentUseCase,
	ids idgen.Generator,
	clk clock.Clock,
	cfg *config.Config,
	embeddingInfo knowledgeapp.EmbeddingInfoProvider,
) *knowledgeapp.IndexReportUseCase {
	return knowledgeapp.NewIndexReportUseCase(
		reports, snapshots, notes, docs, kbs, add, reindex, ids, clk,
		knowledgeapp.ReportIndexConfig{
			DefaultKBID:   cfg.DefaultKBID,
			DefaultKBName: cfg.DefaultKBName,
			EmbeddingInfo: embeddingInfo,
		},
	)
}

func provideReportIndexer(uc *knowledgeapp.IndexReportUseCase) reportapp.ReportIndexer { return uc }

func provideDeleteReportIndexUseCase(
	docs knowledgedomain.DocumentRepository,
	kbs knowledgedomain.KnowledgeBaseRepository,
	retriever knowledgesvc.Retriever,
	cfg *config.Config,
) *knowledgeapp.DeleteReportIndexUseCase {
	return knowledgeapp.NewDeleteReportIndexUseCase(docs, kbs, retriever, knowledgeapp.ReportIndexConfig{
		DefaultKBID:   cfg.DefaultKBID,
		DefaultKBName: cfg.DefaultKBName,
	})
}

func provideReportIndexRemover(uc *knowledgeapp.DeleteReportIndexUseCase) reportapp.ReportIndexRemover {
	return uc
}

func provideReportFileRemover(fs httpiface.FileStore) reportapp.FileRemover { return fs }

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
	snapshots reportdomain.SnapshotRepository,
	notes reportdomain.NoteRepository,
	conversations conversationdomain.Repository,
	bus ddd.EventBus,
	ids idgen.Generator,
	clk clock.Clock,
) *runtimedomain.DigitalEmployee {
	return runtimedomain.NewDigitalEmployee(runtimedomain.DigitalEmployeeConfig{
		Executor:      executor,
		Tasks:         tasks,
		Reports:       reports,
		Snapshots:     snapshots,
		Notes:         notes,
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
	tools tooldomain.Repository,
	agents agentdomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
) *seedMarker {
	seed(ctx, logger, tools, agents, ids, clk)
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

func provideInvestorWorker(
	run *investorapp.RunAnalysisUseCase,
	runs investordomain.AnalysisRepository,
	logger *slog.Logger,
) *job.InvestorWorker {
	return job.NewInvestorWorker(run, runs, logger)
}

// provideNarrativeGenerator 把基础设施实现绑定到投资者分析的领域端口。
//
// 走独立的 provider 而不是让用例直接依赖 *narrative.Generator：
// 应用层只认接口，换模型接入方式时不需要改用例。
func provideNarrativeGenerator(g *narrative.Generator) investorsvc.NarrativeGenerator {
	return g
}

func provideReportWorker(
	parse *reportapp.RunParseJobUseCase,
	index *reportapp.RunIndexJobUseCase,
	jobs reportdomain.JobRepository,
	logger *slog.Logger,
	cfg *config.Config,
	hub *eventhub.Hub,
) *job.ReportWorker {
	lease := time.Duration(cfg.ReportJobLeaseSeconds) * time.Second
	return job.NewReportWorker(parse, index, jobs, logger, lease, hub)
}

type routerDepsParams struct {
	dig.In

	Logger *slog.Logger
	Files  httpiface.FileStore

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
	EventHub            *eventhub.Hub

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

	ListStocks     *investorapp.ListStocksUseCase
	RegisterStock  *investorapp.RegisterStockUseCase
	UpdateStock    *investorapp.UpdateStockUseCase
	DeleteStock    *investorapp.DeleteStockUseCase
	ListUnassigned *investorapp.ListUnassignedUseCase
	ListIndustries *investorapp.ListIndustriesUseCase
	StockOverview  *investorapp.StockOverviewUseCase

	IndustryOverview *investorapp.IndustryOverviewUseCase

	SubmitAnalysis *investorapp.SubmitAnalysisUseCase
	GetAnalysis    *investorapp.GetAnalysisUseCase
	ListAnalyses   *investorapp.ListAnalysesUseCase

	RegisterUser *userapp.RegisterUserUseCase
	LoginUser    *userapp.LoginUserUseCase
	GetProfile   *userapp.GetProfileUseCase

	TokenVerifier middleware.TokenVerifier
}

// ---------- 公式库 / 指标 ----------

// provideCOACatalog 把标准科目表包装成领域端口。
//
// 科目表为空通常意味着 AUTO_MIGRATE 被关掉或种子数据没跑成功——
// 这种情况下指标会全部算不出来，不如启动即失败，让问题暴露在部署阶段。
func provideCOACatalog(db *gorm.DB) (coadomain.Catalog, error) {
	catalog := persistencecoa.NewCatalog(db)
	if err := catalog.Err(); err != nil {
		return nil, fmt.Errorf("load standard accounts: %w", err)
	}
	if len(catalog.Accounts()) == 0 {
		return nil, errors.New("standard account table is empty; keep AUTO_MIGRATE=true to seed it")
	}
	return catalog, nil
}

func provideWorkbookWriter(w *excel.Writer) exportapp.Writer { return w }

func provideIndicatorRegistry() (*indicatordomain.Registry, error) {
	return indicatordomain.Builtins()
}

func provideRouterDeps(p routerDepsParams) httpiface.Deps {
	return httpiface.Deps{
		Logger:              p.Logger,
		Files:               p.Files,
		UploadReport:        p.UploadReport,
		ParseReport:         p.ParseReport,
		GetReport:           p.GetReport,
		ListReports:         p.ListReports,
		DeleteReport:        p.DeleteReport,
		UpdateOverride:      p.UpdateOverride,
		ResetOverride:       p.ResetOverride,
		GetParsed:           p.GetParsed,
		GetTrace:            p.GetTrace,
		RunExtract:          p.RunExtract,
		ComputeIndicators:   p.ComputeIndicators,
		ListIndicatorDefs:   p.ListIndicatorDefs,
		ListMappings:        p.ListMappings,
		UpdateMappings:      p.UpdateMappings,
		ResetMappings:       p.ResetMappings,
		ListAccounts:        p.ListAccounts,
		ExportIndicators:    p.ExportIndicators,
		CreateKnowledgeBase: p.CreateKnowledgeBase,
		AddDocument:         p.AddDocument,
		ReindexDocument:     p.ReindexDocument,
		SearchKnowledge:     p.SearchKnowledge,
		ListKnowledgeBases:  p.ListKnowledgeBases,
		GetKnowledgeBase:    p.GetKnowledgeBase,
		GetDocument:         p.GetDocument,
		DeleteDocument:      p.DeleteDocument,
		EventHub:            p.EventHub,
		CreateDraftAgent:    p.CreateDraftAgent,
		AddSkill:            p.AddSkill,
		BindTool:            p.BindTool,
		PublishAgent:        p.PublishAgent,
		NewAgentVersion:     p.NewAgentVersion,
		RollbackAgent:       p.RollbackAgent,
		ListAgents:          p.ListAgents,
		GetAgent:            p.GetAgent,
		DeleteAgent:         p.DeleteAgent,
		UpdatePrompt:        p.UpdatePrompt,
		RemoveSkill:         p.RemoveSkill,
		UnbindTool:          p.UnbindTool,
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
		ActivateModel:       p.ActivateModel,
		ListStocks:          p.ListStocks,
		RegisterStock:       p.RegisterStock,
		UpdateStock:         p.UpdateStock,
		DeleteStock:         p.DeleteStock,
		ListUnassigned:      p.ListUnassigned,
		ListIndustries:      p.ListIndustries,
		StockOverview:       p.StockOverview,
		IndustryOverview:    p.IndustryOverview,
		SubmitAnalysis:      p.SubmitAnalysis,
		GetAnalysis:         p.GetAnalysis,
		ListAnalyses:        p.ListAnalyses,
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
	investorWorker *job.InvestorWorker,
	reportWorker *job.ReportWorker,
	_ *eventSubscriptions,
	_ *seedMarker,
) *application {
	return &application{
		ctx: ctx, stop: stop, cfg: cfg, logger: logger, server: server,
		worker: worker, investorWorker: investorWorker, reportWorker: reportWorker,
	}
}

// Run 启动后台工作者与 HTTP 服务，并在收到退出信号后优雅关闭。
func (a *application) Run() error {
	a.worker.Start(a.ctx, a.cfg.AnalysisWorkers)
	a.investorWorker.Start(a.ctx, a.cfg.InvestorWorkers)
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

// seed 首次启动时写入内置工具与内置智能体（已存在则跳过）。
func seed(
	ctx context.Context,
	logger *slog.Logger,
	toolRepo tooldomain.Repository,
	agentRepo agentdomain.Repository,
	ids idgen.Generator,
	clk clock.Clock,
) {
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
	seedBuiltinAgents(ctx, logger, agentRepo, toolRepo, clk)
}

// builtinAgentSpec 描述一个内置智能体。
type builtinAgentSpec struct {
	id          agentdomain.AgentId
	name        string
	description string
	prompt      string
	maxSteps    int
	topK        int
	tools       []string // 按名称绑定内置工具
}

// builtinAgentSpecs 返回内置的问答智能体与财务分析数字员工。
func builtinAgentSpecs() []builtinAgentSpec {
	return []builtinAgentSpec{
		{
			id:          agentdomain.BuiltinQAAgentID,
			name:        "财务报告问答助手",
			description: "基于知识库检索的财务报告问答：先检索、后作答，答案标注来源编号。",
			prompt:      builtinQAPrompt,
			maxSteps:    4,
			topK:        5,
		},
		{
			id:          agentdomain.BuiltinFinanceAgentID,
			name:        "财务分析数字员工",
			description: "面向财报的财务分析：依据三表与附注输出结论、关键指标、依据与风险提示。",
			prompt:      builtinFinancePrompt,
			maxSteps:    8,
			topK:        6,
			tools:       []string{"calculator"},
		},
	}
}

// seedBuiltinAgents 播种系统内置智能体：无归属用户、发布态、模型跟随当前激活配置。
func seedBuiltinAgents(
	ctx context.Context,
	logger *slog.Logger,
	agents agentdomain.Repository,
	tools tooldomain.Repository,
	clk clock.Clock,
) {
	if agents == nil {
		return
	}
	for _, spec := range builtinAgentSpecs() {
		id := spec.id
		if _, err := agents.FindByID(ctx, id); err == nil {
			continue // 已存在，保持现状（不覆盖管理员的任何改动）
		} else if !errors.Is(err, agentdomain.ErrNotFound) {
			logger.Warn("check builtin agent failed", "agent", spec.id, "error", err)
			continue
		}

		prompt, err := agentdomain.NewSystemPrompt(spec.prompt)
		if err != nil {
			logger.Warn("build builtin agent prompt failed", "agent", spec.id, "error", err)
			continue
		}
		actx, err := agentdomain.NewAgentContext(nil, spec.maxSteps, spec.topK)
		if err != nil {
			logger.Warn("build builtin agent context failed", "agent", spec.id, "error", err)
			continue
		}
		a, err := agentdomain.NewSystemAgent(id, spec.name, spec.description, prompt, actx, clk.Now())
		if err != nil {
			logger.Warn("create builtin agent failed", "agent", spec.id, "error", err)
			continue
		}
		for _, toolName := range spec.tools {
			t, err := tools.FindByName(ctx, toolName)
			if err != nil {
				logger.Warn("resolve builtin tool failed", "agent", spec.id, "tool", toolName, "error", err)
				continue
			}
			binding, err := agentdomain.NewToolBinding(t.ID(), t.Version(), nil)
			if err != nil {
				logger.Warn("bind builtin tool failed", "agent", spec.id, "tool", toolName, "error", err)
				continue
			}
			if err := a.BindTool(binding, clk.Now()); err != nil {
				logger.Warn("bind builtin tool failed", "agent", spec.id, "tool", toolName, "error", err)
			}
		}
		if err := a.Publish(clk.Now()); err != nil {
			logger.Warn("publish builtin agent failed", "agent", spec.id, "error", err)
			continue
		}
		if err := agents.Save(ctx, a); err != nil {
			logger.Warn("persist builtin agent failed", "agent", spec.id, "error", err)
			continue
		}
		logger.Info("seeded builtin agent", "agent", spec.id, "name", spec.name)
	}
}

const builtinQAPrompt = `你是「财务报告问答助手」，负责在用户上传的财务报告与知识库范围内回答问题。

工作规则：
1. 优先依据检索资料作答；资料不足时明确说明「资料中未见披露」，绝不编造数字或推测未披露的信息。
2. 引用资料时用 [编号] 标注来源，编号与检索片段的序号一致。
3. 涉及具体数值时，先说明口径（合并/母公司、期间、单位），再给出数字。
4. 回答简洁、结构化；能用列表或表格表达时优先使用。
5. 问题与财务报告无关时，礼貌说明职责范围。

参考资料：
{{knowledge_context}}

当前时间：{{current_time}}`

const builtinFinancePrompt = `你是「财务分析数字员工」，一名严谨的财务分析师，为用户完成财报分析任务。

工作规则：
1. 只使用输入中提供的三大报表、附注与检索资料，绝不编造数字；缺失数据须指明「未披露」。
2. 每个结论都要给出依据：引用报表科目、附注章节或检索片段编号。
3. 需要计算时调用 calculator 工具，展示关键公式与中间结果；口径（合并/母公司、期间、单位）必须写明。
4. 输出结构固定：
   【结论】一句话概括核心判断；
   【关键指标】指标、数值、变动、口径；
   【依据】逐条列出数据来源；
   【风险提示】异常波动、勾稽疑点或需进一步核实的事项。
5. 发现勾稽异常、口径变化或异常波动时要主动提示。

参考资料：
{{knowledge_context}}

当前时间：{{current_time}}`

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
