package investor

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

var (
	// ErrAnalysisIDRequired 表示构造产物时缺少标识。
	ErrAnalysisIDRequired = errors.New("investor: analysis id is required")
	// ErrAnalysisOwnerRequired 表示构造产物时缺少归属用户。
	ErrAnalysisOwnerRequired = errors.New("investor: analysis owner is required")
	// ErrAnalysisKindInvalid 表示产物类型不受支持。
	ErrAnalysisKindInvalid = errors.New("investor: analysis kind is invalid")
	// ErrAnalysisSubjectRequired 表示产物缺少对象代码。
	ErrAnalysisSubjectRequired = errors.New("investor: analysis subject is required")
	// ErrAnalysisNotFound 表示该用户没有这份产物。
	ErrAnalysisNotFound = errors.New("investor: analysis not found")
	// ErrRevisionConflict 表示同一标的的目标版本号已被占用。
	// 只在并发提交时出现：两个请求同时算出同一个 next revision，
	// 唯一索引挡住后一个。调用方重算一次版本号即可，用户不必看到这个错误。
	ErrRevisionConflict = errors.New("investor: analysis revision conflict")
)

// RunStatus 是分析产物的生命周期状态。
type RunStatus string

const (
	// RunQueued 已入队，等待 worker 执行。
	RunQueued RunStatus = "queued"
	// RunRunning 执行中。
	RunRunning RunStatus = "running"
	// RunSucceeded 成功：payload 已固化，narrative 可能为空（见 NarrativeErr）。
	RunSucceeded RunStatus = "succeeded"
	// RunFailed 数值阶段失败——产物没有可用的 payload。
	RunFailed RunStatus = "failed"
)

// AnalysisRun 是一次分析计算产物的聚合根。
//
// 它是**不可变产物**的性质与 ParseRun 一致：succeeded 之后同样
// (owner, kind, subject) 的再次分析只能产生新的 revision，绝不覆盖旧行。
// 这样做让「上个月那份分析」永远读得回来，而不是随数据更新消失。
//
// 与 analysis 上下文的 AnalysisTask（提问 → 一段回答文本）的区别在于：
// 这里的主体是 payload 里的数字，narrative 是附加物；那里的主体就是文本。
type AnalysisRun struct {
	id          AnalysisRunId
	ownerID     ddd.OwnerID
	kind        Kind
	subject     string // 个股=归一化股票代码，行业=行业代码
	revision    int
	fingerprint string
	status      RunStatus
	payload     Payload
	narrative   string
	// narrativeErr 记录解读失败的原因。非空不影响 status：
	// 数字是主体，模型没配好不该让一份算对了的产物作废。
	narrativeErr     string
	modelConfigID    string
	promptVersion    string
	includeNarrative bool
	createdAt        time.Time
	startedAt        *time.Time
	finishedAt       *time.Time
}

// NewAnalysisRun 创建一份待执行的产物。
//
// revision 由调用方给出（提交时查同标的最大版本 + 1），聚合本身不去猜。
// includeNarrative 是提交时的用户意图，落库后不变：worker 重跑同一份产物时
// 不该因为「这次模型配好了」就擅自补写解读——那会让同一 revision 的内容
// 取决于执行时机。
func NewAnalysisRun(
	id AnalysisRunId,
	owner ddd.OwnerID,
	kind Kind,
	subject string,
	revision int,
	fingerprint string,
	payload Payload,
	includeNarrative bool,
	now time.Time,
) (*AnalysisRun, error) {
	if id.IsZero() {
		return nil, ErrAnalysisIDRequired
	}
	if owner.IsZero() {
		return nil, ErrAnalysisOwnerRequired
	}
	if !kind.Valid() {
		return nil, ErrAnalysisKindInvalid
	}
	subject = strings.TrimSpace(subject)
	if subject == "" {
		return nil, ErrAnalysisSubjectRequired
	}
	if revision < 1 {
		revision = 1
	}
	return &AnalysisRun{
		id:               id,
		ownerID:          owner,
		kind:             kind,
		subject:          subject,
		revision:         revision,
		fingerprint:      fingerprint,
		status:           RunQueued,
		payload:          payload,
		includeNarrative: includeNarrative,
		createdAt:        now,
	}, nil
}

// RehydrateAnalysisRun 从持久化状态重建产物。
//
// revision 不做下限纠正：库里读出来的 0 是坏数据，应当原样暴露，
// 而不是在重建时悄悄改成 1 造成「看起来正常」的假象。
func RehydrateAnalysisRun(
	id AnalysisRunId,
	owner ddd.OwnerID,
	kind Kind,
	subject string,
	revision int,
	fingerprint string,
	status RunStatus,
	payload Payload,
	narrative, narrativeErr, modelConfigID, promptVersion string,
	includeNarrative bool,
	createdAt time.Time,
	startedAt, finishedAt *time.Time,
) *AnalysisRun {
	return &AnalysisRun{
		id:               id,
		ownerID:          owner,
		kind:             kind,
		subject:          subject,
		revision:         revision,
		fingerprint:      fingerprint,
		status:           status,
		payload:          payload,
		narrative:        narrative,
		narrativeErr:     narrativeErr,
		modelConfigID:    modelConfigID,
		promptVersion:    promptVersion,
		includeNarrative: includeNarrative,
		createdAt:        createdAt,
		startedAt:        startedAt,
		finishedAt:       finishedAt,
	}
}

// ID 返回聚合标识。
func (r *AnalysisRun) ID() AnalysisRunId { return r.id }

// OwnerID 返回归属用户。
func (r *AnalysisRun) OwnerID() ddd.OwnerID { return r.ownerID }

// Kind 返回产物类型。
func (r *AnalysisRun) Kind() Kind { return r.kind }

// Subject 返回对象代码。
func (r *AnalysisRun) Subject() string { return r.subject }

// Revision 返回版本号，从 1 开始，只增。
func (r *AnalysisRun) Revision() int { return r.revision }

// Fingerprint 返回创建时的输入指纹。
func (r *AnalysisRun) Fingerprint() string { return r.fingerprint }

// Status 返回当前状态。
func (r *AnalysisRun) Status() RunStatus { return r.status }

// Payload 返回数值产物。切片是副本，调用方改不动聚合内部状态。
func (r *AnalysisRun) Payload() Payload {
	out := r.payload
	out.Points = append([]Point(nil), r.payload.Points...)
	out.Excluded = append([]ExcludedReport(nil), r.payload.Excluded...)
	out.Warnings = append([]Warning(nil), r.payload.Warnings...)
	out.Conclusions = append([]Conclusion(nil), r.payload.Conclusions...)
	if r.payload.CrossSection != nil {
		section := r.payload.CrossSection.clone()
		out.CrossSection = &section
	}
	return out
}

// Narrative 返回 LLM 解读，可能为空。
func (r *AnalysisRun) Narrative() string { return r.narrative }

// NarrativeErr 返回解读失败原因，空表示解读成功或未请求。
func (r *AnalysisRun) NarrativeErr() string { return r.narrativeErr }

// ModelConfigID 返回写解读用的模型配置，未调用模型时为空。
func (r *AnalysisRun) ModelConfigID() string { return r.modelConfigID }

// PromptVersion 返回提示词版本，便于复现「这段解读是哪版提示词写的」。
func (r *AnalysisRun) PromptVersion() string { return r.promptVersion }

// IncludeNarrative 返回提交时是否要求生成解读。
func (r *AnalysisRun) IncludeNarrative() bool { return r.includeNarrative }

// CreatedAt 返回提交时间。
func (r *AnalysisRun) CreatedAt() time.Time { return r.createdAt }

// StartedAt 返回开始执行时间，未开始为 nil。
func (r *AnalysisRun) StartedAt() *time.Time { return r.startedAt }

// FinishedAt 返回结束时间，未结束为 nil。
func (r *AnalysisRun) FinishedAt() *time.Time { return r.finishedAt }

// MarkRunning 置为执行中。
//
// 只在 queued 时生效：worker 的 claim 已经原子地把行改成 running，
// 这里重复置位是幂等的；但已 succeeded 的产物被改回 running 就说明
// 有人绕过仓储直接改状态，宁可让它保持原样。
func (r *AnalysisRun) MarkRunning(now time.Time) {
	if r.status != RunQueued {
		return
	}
	r.status = RunRunning
	r.startedAt = &now
}

// MarkSucceeded 置为成功，并写入解读结果。
//
// narrativeErr 非空**不会**把状态改成 failed：解读失败时 payload 仍然是
// 完整可用的分析产物，把它标记为失败会让用户重试一次纯 LLM 故障而重算全部数字。
// 需要重试解读时另行提交新版本。
func (r *AnalysisRun) MarkSucceeded(narrative, narrativeErr, modelConfigID, promptVersion string, now time.Time) {
	r.status = RunSucceeded
	r.narrative = strings.TrimSpace(narrative)
	r.narrativeErr = strings.TrimSpace(narrativeErr)
	r.modelConfigID = modelConfigID
	r.promptVersion = promptVersion
	r.finishedAt = &now
}

// MarkFailed 置为失败，reason 是数值阶段的错误。
//
// 失败同样保留 payload：半途失败的产物可能已经算出了部分点，
// 留着便于排查，但状态是 failed 就不会被当成可用结果返回给页面。
func (r *AnalysisRun) MarkFailed(reason string, now time.Time) {
	r.status = RunFailed
	r.narrative = ""
	r.narrativeErr = strings.TrimSpace(reason)
	r.finishedAt = &now
}

// AnalysisQuery 描述产物列表查询。
type AnalysisQuery struct {
	Kind    Kind
	Subject string
	// AllRevisions 为 false 时只返回每个标的最新一版（列表页默认认知）。
	AllRevisions bool
	Offset       int
	Limit        int
}

// AnalysisRepository 是分析产物的仓储接口。
type AnalysisRepository interface {
	// Create 追加一行。版本号冲突返回错误，调用方据此重算 revision。
	Create(ctx context.Context, run *AnalysisRun) error
	// Update 更新已存在的产物（状态流转与解读结果）。只能改状态相关列，
	// payload / fingerprint / revision 在写库后不可变。
	Update(ctx context.Context, run *AnalysisRun) error
	// FindByID 按标识查找，没有命中返回 ErrAnalysisNotFound。
	FindByID(ctx context.Context, id AnalysisRunId) (*AnalysisRun, error)
	// FindSucceededByFingerprint 查找同用户、同类型、同指纹的已成功产物。
	// 用于提交时复用：命中即直接返回，不再新建 revision。
	FindSucceededByFingerprint(ctx context.Context, kind Kind, subject, fingerprint string) (*AnalysisRun, error)
	// NextRevision 返回该标的下一个可用版本号（max + 1，无历史时为 1）。
	NextRevision(ctx context.Context, kind Kind, subject string) (int, error)
	List(ctx context.Context, q AnalysisQuery) ([]*AnalysisRun, int64, error)
	// ClaimNextQueued 原子地取出下一个排队产物并置为 running，无任务时返回 ErrAnalysisNotFound。
	ClaimNextQueued(ctx context.Context) (*AnalysisRun, error)
}
