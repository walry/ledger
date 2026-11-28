package service

import (
	"fmt"
	"time"

	"github.com/walry/ledger/internal/domain/report"
)

// Progress 是一条处理进度：解析器或抽取器在内部关键点上报，
// 由调用方决定是否落成报告轨迹。
//
// 它只是数据载体，不带 report/run 标识——「这份进度属于哪份报告的哪一次尝试」
// 是调用方的事，解析器不该知道，也就无法写错。
type Progress struct {
	Stage   report.TraceStage
	Level   report.TraceLevel
	Message string
	Fields  []report.TraceField
	// Duration 是这一步自身花掉的时间，0 表示不适用（例如「识别到报表」这种瞬时事件）。
	Duration time.Duration
	// Key 是节流去重用的标识，留空时退回 Message。
	//
	// 「读取第 N 页」这类同质进度不需要 Key：同一句 Message 天然被合并。
	// 而「识别到报表」可能在同一毫秒内发生三次（资产负债表 / 利润表 / 现金流量表），
	// 只有 Message 的话后两条会被当成重复丢掉，因此这类事件必须给出区分性的 Key。
	Key string
}

// ProgressReporter 接收一条进度；nil 表示调用方不关心。
//
// 端口（Parser / Extractor）把它放在入参结构里而不是方法参数里：
// 签名不变，测试与调试路径传 nil 即可静默。
type ProgressReporter func(Progress)

// Info 上报一条常规进展。reporter 为 nil 时什么也不做。
func (r ProgressReporter) Info(stage report.TraceStage, message string, fields ...report.TraceField) {
	r.report(Progress{Stage: stage, Level: report.TraceInfo, Message: message, Fields: fields})
}

// Warn 上报一条「能继续跑但结果可疑」的提示。
func (r ProgressReporter) Warn(stage report.TraceStage, message string, fields ...report.TraceField) {
	r.report(Progress{Stage: stage, Level: report.TraceWarn, Message: message, Fields: fields})
}

// Fail 上报一次失败，cause 的文本会作为 error 字段带上。
func (r ProgressReporter) Fail(stage report.TraceStage, message string, cause error, fields ...report.TraceField) {
	if cause != nil {
		fields = append(fields, report.TraceField{Key: "error", Value: cause.Error()})
	}
	r.report(Progress{Stage: stage, Level: report.TraceError, Message: message, Fields: fields})
}

// Report 上报一条已经组装好的进度（需要自定义 Key 或字段顺序时使用）。
func (r ProgressReporter) Report(p Progress) {
	r.report(p)
}

func (r ProgressReporter) report(p Progress) {
	if r == nil {
		return
	}
	r(p)
}

// Field 构造一条进度字段；值统一格式化为字符串，与轨迹的存储形态一致。
func Field(key string, value any) report.TraceField {
	return report.TraceField{Key: key, Value: fmt.Sprint(value)}
}
