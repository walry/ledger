package report

import (
	"context"
	"time"
)

// TraceLevel 是轨迹行的级别，前端据此着色。
type TraceLevel string

const (
	// TraceInfo 常规进展。
	TraceInfo TraceLevel = "info"
	// TraceWarn 能继续跑但结果可疑（例如没抽到表格）。
	TraceWarn TraceLevel = "warn"
	// TraceError 阶段失败。
	TraceError TraceLevel = "error"
)

// TraceStage 是轨迹行的阶段标识，前端据此分组与着色。
//
// 它定义在领域层而不是应用层：解析器与抽取器（基础设施层）也要往轨迹里写进度，
// 若常量留在应用层，基础设施就只能硬编码字符串，或者反向依赖应用层。
type TraceStage string

const (
	// TraceStageJob 任务编排（读文件、落库、入队等）。
	TraceStageJob TraceStage = "job"
	// TraceStageLoad 读取源文件。
	TraceStageLoad TraceStage = "load"
	// TraceStageParse 解析文档为章节与表格。
	TraceStageParse TraceStage = "parse"
	// TraceStageExtract 抽取三大报表与附注。
	TraceStageExtract TraceStage = "extract"
	// TraceStageSave 保存解析产物（追加一版 ParseRun）。
	TraceStageSave TraceStage = "save"
	// TraceStageRun 装配与写入细节（报表、事实、附注、勾稽的条数）。
	//
	// 它与 TraceStageSave 成对出现：save 说「成功了没有」，
	// run 说「写进去了什么」，排查时先看前者再展开后者。
	TraceStageRun TraceStage = "run"
	// TraceStageIndex 向量化。
	TraceStageIndex TraceStage = "index"
)

// TraceField 是轨迹行上的键值对，保持写入顺序（前端按顺序渲染标签）。
type TraceField struct {
	Key   string
	Value string
}

// TraceEntry 描述解析流程中某个阶段的一条轨迹。
type TraceEntry struct {
	// Stage 是阶段标识：job / load / parse / extract / save / index。
	Stage      TraceStage
	Level      TraceLevel
	Message    string
	Fields     []TraceField
	DurationMS int64
	OccurredAt time.Time
}

// TraceRun 是一次处理尝试的轨迹概要，供详情页的 run 选择器使用。
//
// 它不完全等于 ParseRun：解析失败时轨迹有、run 行没有，
// 而这种「失败了的那次」恰恰是最需要看日志的一次。
type TraceRun struct {
	RunID      RunId
	Entries    int
	StartedAt  time.Time
	FinishedAt time.Time
	// Failed 表示这一次尝试里有 error 级轨迹。
	Failed bool
}

// TraceRepository 是报告处理轨迹的仓储接口（实现在基础设施层）。
//
// 轨迹按「处理尝试」隔离：每次解析 / 重跑抽取用自己的 run id 写一份，
// 旧日志不再被清空——重解析后还能追查上一次为什么失败。
// 轨迹是排查辅助信息，不参与业务事务，因此实现可以失败而不影响解析主流程。
type TraceRepository interface {
	// Append 追加轨迹行，按写入顺序保留。
	Append(ctx context.Context, reportID ReportId, runID RunId, entries ...TraceEntry) error
	// List 返回指定 run 的轨迹；runID 为空时返回最近一次尝试的轨迹。
	// limit <= 0 表示使用实现默认上限。
	//
	// 条数超限时必须**保住结尾**：一次处理尝试的结局（成功收尾或失败原因）
	// 总写在最后几行，从头部截断等于把最有价值的日志删掉。
	List(ctx context.Context, reportID ReportId, runID RunId, limit int) ([]TraceEntry, error)
	// ListRuns 按时间倒序列出该报告的全部处理尝试。
	ListRuns(ctx context.Context, reportID ReportId) ([]TraceRun, error)
}
