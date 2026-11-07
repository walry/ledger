package report

import (
	"encoding/json"
	"fmt"
	"time"

	domain "github.com/walry/ledger/internal/domain/report"
)

// TraceRow 是 report_traces 的持久化模型：报告处理轨迹（解析 / 抽取 / 落库）。
//
// 主键是 (report_id, seq)：seq 在报告内单调递增，保证轨迹顺序稳定
// （id 是随机 UUID，不能用来排序）。
//
// run_id 标识「哪一次处理尝试」，与 report_parse_runs.id 同值但不是它的外键：
// 解析失败时轨迹有、run 行没有，加了外键就等于把最有价值的那份日志拒之门外。
type TraceRow struct {
	ReportID   string    `gorm:"column:report_id;type:text;primaryKey"`
	Seq        int64     `gorm:"column:seq;primaryKey;autoIncrement:false"`
	RunID      string    `gorm:"column:run_id;type:text;not null;index:idx_report_traces_run"`
	UserID     string    `gorm:"column:user_id;type:text;not null;index:idx_report_traces_user"`
	Stage      string    `gorm:"column:stage;type:text;not null"`
	Level      string    `gorm:"column:level;type:text;not null"`
	Message    string    `gorm:"column:message;type:text"`
	Fields     string    `gorm:"column:fields;type:text"`
	DurationMS int64     `gorm:"column:duration_ms;not null;default:0"`
	CreatedAt  time.Time `gorm:"column:created_at;not null"`
}

// TableName pins the physical table name.
func (TraceRow) TableName() string { return "report_traces" }

// traceFieldJSON 是轨迹字段在库中的存储形态（数组以保留顺序）。
type traceFieldJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func traceToRow(reportID, runID, userID string, seq int64, e domain.TraceEntry) (*TraceRow, error) {
	fields := ""
	if len(e.Fields) > 0 {
		items := make([]traceFieldJSON, 0, len(e.Fields))
		for _, f := range e.Fields {
			items = append(items, traceFieldJSON{Key: f.Key, Value: f.Value})
		}
		raw, err := json.Marshal(items)
		if err != nil {
			return nil, fmt.Errorf("report: marshal trace fields: %w", err)
		}
		fields = string(raw)
	}
	level := e.Level
	if level == "" {
		level = domain.TraceInfo
	}
	at := e.OccurredAt
	if at.IsZero() {
		at = time.Now()
	}
	return &TraceRow{
		ReportID:   reportID,
		Seq:        seq,
		RunID:      runID,
		UserID:     userID,
		Stage:      string(e.Stage),
		Level:      string(level),
		Message:    e.Message,
		Fields:     fields,
		DurationMS: e.DurationMS,
		CreatedAt:  at,
	}, nil
}

func traceFromRow(row *TraceRow) (domain.TraceEntry, error) {
	fields := make([]domain.TraceField, 0, 4)
	if row.Fields != "" {
		var items []traceFieldJSON
		if err := json.Unmarshal([]byte(row.Fields), &items); err != nil {
			return domain.TraceEntry{}, fmt.Errorf("report: unmarshal trace fields: %w", err)
		}
		for _, item := range items {
			fields = append(fields, domain.TraceField{Key: item.Key, Value: item.Value})
		}
	}
	return domain.TraceEntry{
		Stage:      domain.TraceStage(row.Stage),
		Level:      domain.TraceLevel(row.Level),
		Message:    row.Message,
		Fields:     fields,
		DurationMS: row.DurationMS,
		OccurredAt: row.CreatedAt,
	}, nil
}
