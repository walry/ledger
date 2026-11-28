package report

import (
	"context"
	"errors"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// ErrNotFound 表示报告不存在。
var ErrNotFound = errors.New("report: not found")

// ErrJobNotFound 表示没有可领取的任务。
var ErrJobNotFound = errors.New("report: job not found")

// ErrRunNotFound 表示报告没有对应版本的解析产物。
var ErrRunNotFound = errors.New("report: parse run not found")

// ErrRowNotFound 表示最新一次解析里没有这一行。
var ErrRowNotFound = errors.New("report: statement row not found")

// ErrDuplicateReport 表示该用户已经上传过内容完全相同的文档。
//
// 它不是「失败」而是「已经有了」：调用方应当把已有报告的 id 交给用户，
// 而不是让他对着一个 500 重试。
var ErrDuplicateReport = errors.New("report: duplicate document")

// ListQuery 描述报告列表查询。
type ListQuery struct {
	Status Status
	// Keyword 对企业信息做模糊匹配：报告名称、公司名称、股票代码。
	Keyword string
	Offset  int
	Limit   int
}

// Repository 是报告聚合的仓储接口（实现在基础设施层）。
type Repository interface {
	Save(ctx context.Context, r *Report) error
	FindByID(ctx context.Context, id ReportId) (*Report, error)
	// FindByChecksum 按文件指纹查找该用户已上传的报告，没有命中返回 ErrNotFound。
	//
	// 作用域是「同一用户」：跨用户内容相同是两份互不相干的报告，不能因为别人
	// 传过就拒绝。checksum 为空（旧数据、空文件）时直接返回 ErrNotFound。
	FindByChecksum(ctx context.Context, checksum string) (*Report, error)
	List(ctx context.Context, q ListQuery) ([]*Report, int64, error)
	Delete(ctx context.Context, id ReportId) error
}

// StockRef 是报告库里某只股票的聚合视图，用于标的列表与未归类清单。
type StockRef struct {
	// Code 已归一化；stock_key 解析失败的记录不会出现在结果里。
	Code         ddd.StockCode
	CompanyName  string
	ReportCount  int
	LatestPeriod string
}

// StockRepository 是按标的维度的只读查询。
//
// 单独成一个端口而不是往 Repository 上加方法：这些查询只服务投资者分析，
// 报告的上传/列表/删除没有理由因此多出三个必须实现的空方法。
type StockRepository interface {
	// ListByStock 返回该用户 stock_key 命中的报告，按报告期倒序。
	//
	// 精确匹配归一化后的代码，不做模糊搜索：600519 用 LIKE 匹配会同时命中
	// 代码为 600519 的报告和任何名称里含这串字符的报告，拼出来的序列会串公司。
	ListByStock(ctx context.Context, code ddd.StockCode) ([]*Report, error)
	// ListStocks 返回该用户报告库里出现过的全部标的，按报告数倒序。
	//
	// 报告数、公司名、最新报告期一次聚合取回：标的列表一屏几十行，
	// 逐个按代码再查一遍会让翻页明显变慢。
	ListStocks(ctx context.Context) ([]StockRef, error)
}

// NoteRepository 读取附注。
//
// 附注的写路径在 RunRepository.SaveRun（附注是 run 的一部分，随 run 一个事务落库），
// 读路径独立出来：详情页、向量化、数字员工都只关心「最新一版附注是什么」，
// 不关心它属于哪个 run。
type NoteRepository interface {
	// ListByReport 返回该报告最新一次成功解析的附注，按 sort_order 升序。
	// 没有解析产物时返回空切片而不是错误。
	ListByReport(ctx context.Context, reportID ReportId) ([]*Note, error)
}

// JobRepository 是报告处理任务的仓储接口。
type JobRepository interface {
	// Enqueue 插入任务；已存在且未在运行时重置为排队状态。
	Enqueue(ctx context.Context, job *ReportJob) (*ReportJob, error)
	// ClaimNext 原子领取最早可执行的排队任务。
	ClaimNext(ctx context.Context, now time.Time) (*ReportJob, error)
	MarkSucceeded(ctx context.Context, id JobId, now time.Time) error
	MarkRetry(ctx context.Context, id JobId, reason string, retryAt, now time.Time) error
	MarkFailed(ctx context.Context, id JobId, reason string, now time.Time) error
	// RequeueExpired 回收超过租约仍处于 running 的任务。
	RequeueExpired(ctx context.Context, before, now time.Time) error
	ListByReport(ctx context.Context, reportID ReportId) ([]*ReportJob, error)
}

// RunRepository 是解析产物（ParseRun）的仓储接口。
//
// 与旧的 StatementRepository.Replace 的根本区别：Replace 是「删了再写」，
// 历史一次都不留；SaveRun 是「只追加」，同一报告的第 N 次解析就是第 N 行，
// 两次解析可以逐科目 diff。
type RunRepository interface {
	// SaveRun 单事务写入 run 头与全部子表（表头、行目录、事实、勾稽结果）。
	//
	// 事务边界覆盖整个 run：库里不允许出现「表头写了、事实没写」的半截产物。
	SaveRun(ctx context.Context, run *ParseRun) error
	// FindLatest 返回该报告最新一次成功解析，子表一并加载。
	FindLatest(ctx context.Context, reportID ReportId) (*ParseRun, error)
	// FindByRevision 返回指定版本，子表一并加载。
	FindByRevision(ctx context.Context, reportID ReportId, revision int) (*ParseRun, error)
	// ListByReport 按版本倒序返回解析头（不含子表），用于「解析版本」列表。
	ListByReport(ctx context.Context, reportID ReportId) ([]*ParseRun, error)
	// NextRevision 返回该报告下一个可用的版本号（首次解析为 1）。
	//
	// 只给调用方一个「大概率可用」的号：真正的并发保护是
	// (report_id, revision) 唯一索引，冲突时 SaveRun 会返回明确错误。
	NextRevision(ctx context.Context, reportID ReportId) (int, error)
}

// FactOverrideRepository 是人工校对记录的仓储接口。
//
// 键是（报告, 口径, 科目, 期间），不含 run：人工值跨重解析存活。
type FactOverrideRepository interface {
	// ListByReport 返回报告下全部人工校对结果。
	ListByReport(ctx context.Context, reportID ReportId) ([]FactOverride, error)
	// Upsert 写入或更新一条校对结果。
	Upsert(ctx context.Context, o FactOverride) error
	// Reset 删除一条校对结果。
	Reset(ctx context.Context, reportID ReportId, scope StatementScope, accountCode string, periodID int64) error
}

// SnapshotRepository 读取一份报告「当前有效」的只读快照。
//
// 它横跨 run / 事实 / 人工校对三张表，实现必须把三条合并规则在存储层做完：
// 同一科目多行命中取首条非空、跨版本取最新、人工值压过机器值。
// 应用层只消费结果——这几条规则一旦在 Go 里再实现一遍，就有了第二个真相。
//
// 没有解析产物的报告返回空快照而不是错误：「还没解析」是正常状态，
// 详情页要能打开，指标要能给出「无法计算」而不是 500。
type SnapshotRepository interface {
	Load(ctx context.Context, reportID ReportId) (*ReportSnapshot, error)
}

// RowMappingRepository 更新最新一次解析里某一行的人工映射。
//
// 映射落在 report_fact_rows 上：自动匹配与人工确认是同一行的两种来源，
// 差别只在 mapping_status 与 confidence，不存在第二张覆盖表。
// 实现必须同时改名这一行的事实科目：改了映射而指标要等下一次解析才变，
// 分析师会以为改动没生效，然后反复点「确认」。
type RowMappingRepository interface {
	// Apply 更新一行。
	Apply(ctx context.Context, reportID ReportId, kind StatementKind, scope StatementScope, sortOrder int, mapping Mapping) error
	// ApplyAll 在一个事务里更新多行。
	//
	// 「整份报告恢复自动匹配」要改的是一整批行，逐行提交要么在半路失败留下
	// 一半人工值一半自动值，要么产生几十次事务。批量入口只为一个真实场景存在。
	ApplyAll(ctx context.Context, reportID ReportId, changes []RowMappingChange) error
}

// RowMappingChange 是一条待应用的行映射结果。
type RowMappingChange struct {
	Kind      StatementKind
	Scope     StatementScope
	SortOrder int
	Mapping   Mapping
}

// PeriodRepository 是期间维度（dim_period）的仓储接口。
//
// dim_period 是跨用户共享的维度表：期间只由日历决定，与报告、用户无关，
// 因此不带 user_id，也不做数据隔离。
type PeriodRepository interface {
	// Ensure 返回该期间对应的维度行，不存在时创建。
	//
	// 同一期间可能被多份报告（或多份并发任务的列头）同时解析到，
	// 实现必须保证并发下只产生一行，并把已有的主键回填到返回值里。
	Ensure(ctx context.Context, p Period) (Period, error)
}
