package report

import (
	"context"
	"sync"
	"time"

	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// 进度落库的两道闸。
//
// 解析器与抽取器可以逐页、逐表地上报，但 report_traces 是逐条事务写入的
// （见 persistence/report/trace_repository.go 的 Append），不设闸门的话
// 一份 300 页的 PDF 会写进几百行进度，把阶段里程碑挤出读取窗口
// （List 有 limit 上限）。
const (
	// progressMinInterval 是同一条进度的最短重复间隔：
	// 「读取第 N 页」这类同质进度因此最多每 2s 留一行。
	progressMinInterval = 2 * time.Second
	// progressMaxEntries 是单次处理尝试允许写入的 info 级进度行上限。
	progressMaxEntries = 120
	// stageHeartbeatInterval 是解析 / 抽取这类耗时阶段长时间无输出时的心跳间隔。
	//
	// 10s 是「人还愿意等」与「别把轨迹写满」之间的折中：40s 的模型调用得到 3 条心跳，
	// 一眼就能看出它是慢而不是死。
	stageHeartbeatInterval = 10 * time.Second
)

// progressSink 把解析 / 抽取过程中上报的进度转成轨迹行。
//
// 有状态，必须按「一次处理尝试」新建：它记住上一条同键进度的写入时间，
// 也记住已经写了多少行。放在包级变量里会让两份报告的进度互相节流。
//
// 状态全部由 mu 保护：上报来自解析 / 抽取的业务 goroutine，心跳来自
// startHeartbeat 起的另一条 goroutine，两者必然并发（-race 下会直接报竞争）。
// 锁同时兼作写入串行化：progressSink 会并发写同一个 run 的轨迹，而
// report_traces 的 seq 是「读当前最大值再 +1」，两条并发 Append 会撞主键。
type progressSink struct {
	mu       sync.Mutex
	trace    *tracer
	ctx      context.Context
	reportID reportdomain.ReportId
	last     map[string]time.Time
	infos    int
	capped   bool
	// createdAt 是这次尝试的起点，心跳据此算 elapsed。
	createdAt time.Time
	// lastActivity 是最近一次上报（含被节流掉的）的时间，心跳据此决定要不要开口。
	lastActivity time.Time
}

// newProgressSink 为一次处理尝试创建进度收集器；trace 为 nil（未配置轨迹存储）时返回 nil。
func newProgressSink(trace *tracer, ctx context.Context, reportID reportdomain.ReportId) *progressSink {
	if trace == nil {
		return nil
	}
	now := trace.clk.Now()
	return &progressSink{
		trace:        trace,
		ctx:          ctx,
		reportID:     reportID,
		last:         make(map[string]time.Time, 16),
		createdAt:    now,
		lastActivity: now,
	}
}

// Reporter 返回注入给解析器 / 抽取器的上报函数；sink 为 nil 时返回 nil（上报静默）。
func (s *progressSink) Reporter() reportservice.ProgressReporter {
	if s == nil {
		return nil
	}
	return s.report
}

func (s *progressSink) report(p reportservice.Progress) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.trace.clk.Now()
	// 任何上报都算「活着」，心跳因此不会与真实进度重复。
	s.lastActivity = now
	// warn / error 既不节流也不受条数上限约束：它们的数量由异常本身决定，
	// 而丢失一条异常行就等于丢失一次排查的起点。
	if p.Level != reportdomain.TraceInfo {
		s.write(p)
		return
	}
	key := p.Key
	if key == "" {
		key = p.Message
	}
	key = string(p.Stage) + "/" + key
	if at, ok := s.last[key]; ok && now.Sub(at) < progressMinInterval {
		return
	}
	if s.infos >= progressMaxEntries {
		// 只提示一次，之后静默：上限本身不该再变成噪音。
		if !s.capped {
			s.capped = true
			s.write(reportservice.Progress{
				Stage:   p.Stage,
				Level:   reportdomain.TraceWarn,
				Message: "进度日志已达上限，后续仅保留阶段里程碑",
				Fields:  []reportdomain.TraceField{reportservice.Field("limit", progressMaxEntries)},
			})
		}
		return
	}
	s.last[key] = now
	s.infos++
	s.write(p)
}

// write 直接落库，**要求调用方已持有 mu**（它在 report / beat / 中断分支内被调用）。
func (s *progressSink) write(p reportservice.Progress) {
	// 用 WithoutCancel：轨迹是 best-effort 的旁路信息，任务被取消时
	// 「最后发生了什么」恰恰最需要落下来。owner 等值仍随 ctx 传递。
	s.trace.record(context.WithoutCancel(s.ctx), s.reportID, reportdomain.TraceEntry{
		Stage:   p.Stage,
		Level:   p.Level,
		Message:    p.Message,
		Fields:     p.Fields,
		DurationMS: p.Duration.Milliseconds(),
	})
}

// startHeartbeat 在耗时调用期间定时写一条「仍在进行」，返回停止函数。
//
// 它回答的是「卡死还是在算」：抽取里的模型调用可能几分钟没有输出，
// 没有心跳时这段时间在轨迹上完全空白。期间有真实进度时心跳自动闭嘴。
func (s *progressSink) startHeartbeat(stage reportdomain.TraceStage, message string, interval time.Duration) func() {
	if s == nil || interval <= 0 {
		return func() {}
	}
	s.mu.Lock()
	s.lastActivity = s.trace.clk.Now()
	s.mu.Unlock()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-s.ctx.Done():
				// 任务被取消：心跳能落库靠的是 WithoutCancel，
				// 因此必须由这里补一条「中断」，否则取消会被读成「还在跑」。
				s.mu.Lock()
				s.write(reportservice.Progress{
					Stage:   stage,
					Level:   reportdomain.TraceWarn,
					Message: "任务被中断，抽取未完成",
					Fields:  []reportdomain.TraceField{reportservice.Field("elapsed", s.elapsed())},
				})
				s.mu.Unlock()
				return
			case <-ticker.C:
				s.beat(stage, message, interval)
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			close(done)
			<-stopped
		})
	}
}

// beat 在「距上一次活动超过一个间隔」时写一条心跳。
func (s *progressSink) beat(stage reportdomain.TraceStage, message string, interval time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.trace.clk.Now()
	if now.Sub(s.lastActivity) < interval {
		return
	}
	s.lastActivity = now
	s.write(reportservice.Progress{
		Stage:   stage,
		Level:   reportdomain.TraceInfo,
		Message: message,
		Fields:  []reportdomain.TraceField{reportservice.Field("elapsed", s.elapsed())},
	})
}

func (s *progressSink) elapsed() time.Duration {
	return s.trace.clk.Now().Sub(s.createdAt).Round(time.Second)
}
