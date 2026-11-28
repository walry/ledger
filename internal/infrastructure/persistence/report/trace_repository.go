package report

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// 轨迹读取的默认与最大条数（详情页一次展示的日志行数）。
const (
	defaultTraceLimit = 200
	maxTraceLimit     = 500
	// traceHeadEntries 是轨迹超限时保留的开头行数，剩下的额度全部给结尾。
	//
	// 开头是「任务开始 / 读取文件 / 选择解析器」这类定调的行，缺了就说不清这一轮
	// 拿什么输入跑的；结尾是失败落笔的地方，比中间任何一行都值得看。原来是
	// seq asc + limit，一超限就把结尾砍掉——砍的恰好是最该看的那几行。
	traceHeadEntries = 20
)

// TraceRepository 是 domain.TraceRepository 的 GORM 实现。
type TraceRepository struct {
	db *gorm.DB
}

// NewTraceRepository constructs the repository.
func NewTraceRepository(db *gorm.DB) *TraceRepository { return &TraceRepository{db: db} }

var _ domain.TraceRepository = (*TraceRepository)(nil)

// Append 追加轨迹行：先在事务内取当前最大 seq，再按顺序写入后续行。
//
// seq 在报告内单调递增（而不是按 run 递增）：主键仍是 (report_id, seq)，
// 一次处理尝试的日志因此也是连续的一段，按 run 过滤只是加一个 where。
//
// 「串行执行」只约束任务与任务之间，管不住任务内部：解析 / 抽取阶段的进度
// 由业务 goroutine 上报，同时心跳在另一条 goroutine 上定时写入，两条 Append
// 会读到同一个 MAX(seq) 然后撞主键（report_traces_pkey）。因此事务开头先取
// 一把按 report_id 的事务级 advisory lock，把同一报告内的分配串行化——
// 锁在提交时自动释放，失败回滚也释放，不需要额外清理。
func (r *TraceRepository) Append(ctx context.Context, reportID domain.ReportId, runID domain.RunId, entries ...domain.TraceEntry) error {
	if len(entries) == 0 {
		return nil
	}
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	rid := reportID.String()
	uid := owner.String()
	run := runID.String()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// hashtext 把 report_id 映射进 advisory lock 的命名空间；不同报告偶发撞同一个
		// 锁值只会让两次写入短暂排队，不影响正确性。
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", rid).Error; err != nil {
			return err
		}
		var maxSeq int64
		if err := tx.Raw("SELECT COALESCE(MAX(seq), 0) FROM report_traces WHERE report_id = ?", rid).
			Scan(&maxSeq).Error; err != nil {
			return err
		}
		rows := make([]TraceRow, 0, len(entries))
		for i, entry := range entries {
			row, err := traceToRow(rid, run, uid, maxSeq+int64(i)+1, entry)
			if err != nil {
				return err
			}
			rows = append(rows, *row)
		}
		return tx.Create(&rows).Error
	})
}

// List 按写入顺序返回指定 run 的轨迹；runID 为空时取最近一次尝试。
//
// 超过 limit 时保留「开头 traceHeadEntries 条 + 结尾其余条数」，中间的直接不读：
// 一次处理尝试的日志首尾都是有用信息（开头说明输入与取舍，结尾说明成败），
// 中间才是可牺牲的进度流水。返回结果仍然按 seq 升序，调用方看不出取法差异。
func (r *TraceRepository) List(ctx context.Context, reportID domain.ReportId, runID domain.RunId, limit int) ([]domain.TraceEntry, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = defaultTraceLimit
	}
	if limit > maxTraceLimit {
		limit = maxTraceLimit
	}
	rid, uid := reportID.String(), owner.String()
	run := runID.String()
	if run == "" {
		if err := r.db.WithContext(ctx).Model(&TraceRow{}).
			Where("report_id = ? AND user_id = ? AND run_id IS NOT NULL AND run_id <> ''", rid, uid).
			Order("seq desc").Limit(1).Pluck("run_id", &run).Error; err != nil {
			return nil, err
		}
		if run == "" {
			return []domain.TraceEntry{}, nil
		}
	}
	// 每次查询各建一条语句：上一个 Finisher 会把条件揉进同一条 statement，
	// 复用同一个 *gorm.DB 连着 Find 会带上前一次的 order/limit。
	scope := func() *gorm.DB {
		return r.db.WithContext(ctx).Where("report_id = ? AND user_id = ? AND run_id = ?", rid, uid, run)
	}

	var total int64
	if err := scope().Model(&TraceRow{}).Count(&total).Error; err != nil {
		return nil, err
	}
	if total == 0 {
		return []domain.TraceEntry{}, nil
	}

	rows := make([]TraceRow, 0, min(int(total), limit))
	if int(total) <= limit {
		if err := scope().Order("seq asc").Limit(limit).Find(&rows).Error; err != nil {
			return nil, err
		}
		return traceEntriesFromRows(rows)
	}

	// limit 很小（例如调用方只要 10 条）时对半分，保证头尾都有；
	// 任一段为 0 就跳过该段查询，因为 GORM 的 Limit(0) 是「不限条数」而不是「不要」。
	head := traceHeadEntries
	if head > limit/2 {
		head = limit / 2
	}
	tail := limit - head
	if head > 0 {
		if err := scope().Order("seq asc").Limit(head).Find(&rows).Error; err != nil {
			return nil, err
		}
	}
	if tail > 0 {
		var last []TraceRow
		if err := scope().Order("seq desc").Limit(tail).Find(&last).Error; err != nil {
			return nil, err
		}
		slices.Reverse(last)
		rows = append(rows, last...)
	}
	return traceEntriesFromRows(rows)
}

// traceEntriesFromRows 把行转成领域对象，顺序沿用给定的行顺序。
func traceEntriesFromRows(rows []TraceRow) ([]domain.TraceEntry, error) {
	out := make([]domain.TraceEntry, 0, len(rows))
	for i := range rows {
		entry, err := traceFromRow(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, entry)
	}
	return out, nil
}

// ListRuns 按时间倒序列出该报告的全部处理尝试。
//
// 失败的尝试同样在列表里（它有轨迹、没有 run 行），否则「上一次为什么失败」
// 永远查不到——那正是打开解析日志的理由。
//
// 没有 run_id 的行（M7 之前写入的历史轨迹）被排除：空 run_id 在接口上
// 表示「看最近一次」，把它列出来既选不中，还会让选择器多一行空白项。
func (r *TraceRepository) ListRuns(ctx context.Context, reportID domain.ReportId) ([]domain.TraceRun, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		RunID      string
		Entries    int
		StartedAt  time.Time
		FinishedAt time.Time
		Failed     bool
	}
	if err := r.db.WithContext(ctx).Model(&TraceRow{}).
		Select("run_id, count(*) AS entries, min(created_at) AS started_at, max(created_at) AS finished_at, bool_or(level = ?) AS failed", string(domain.TraceError)).
		Where("report_id = ? AND user_id = ? AND run_id IS NOT NULL AND run_id <> ''", reportID.String(), owner.String()).
		Group("run_id").
		Order("min(created_at) desc").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]domain.TraceRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.TraceRun{
			RunID:      domain.RunId(row.RunID),
			Entries:    row.Entries,
			StartedAt:  row.StartedAt,
			FinishedAt: row.FinishedAt,
			Failed:     row.Failed,
		})
	}
	return out, nil
}
