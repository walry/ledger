package report

import (
	"errors"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// Note 是财务报表附注。
//
// 附注挂在 run 上而不是报告上：同一份报告每次解析都会重新抽一遍附注，
// 挂报告意味着「这一条附注是哪次解析的产物」永远说不清，
// 也意味着重解析必须覆盖旧值——而覆盖就是丢失。
type Note struct {
	id        NoteId
	reportID  ReportId
	runID     RunId
	ownerID   ddd.OwnerID
	noteNo    string
	noteType  string
	title     string
	content   string
	sortOrder int
	method    string
	createdAt time.Time
}

// NewNote 创建附注。
func NewNote(
	id NoteId,
	reportID ReportId,
	runID RunId,
	ownerID ddd.OwnerID,
	noteNo, noteType, title, content string,
	sortOrder int,
	method string,
	now time.Time,
) (*Note, error) {
	if id.IsZero() {
		return nil, errors.New("report: note id is required")
	}
	if reportID.IsZero() {
		return nil, errors.New("report: note report id is required")
	}
	if runID.IsZero() {
		return nil, errors.New("report: note run id is required")
	}
	if ownerID.IsZero() {
		return nil, errors.New("report: note owner is required")
	}
	title = strings.TrimSpace(title)
	content = strings.TrimSpace(content)
	if title == "" && content == "" {
		return nil, errors.New("report: note title or content is required")
	}
	if title == "" {
		title = strings.TrimSpace(noteNo)
	}
	if noteType == "" {
		noteType = "other"
	}
	return &Note{
		id:        id,
		reportID:  reportID,
		runID:     runID,
		ownerID:   ownerID,
		noteNo:    strings.TrimSpace(noteNo),
		noteType:  strings.TrimSpace(noteType),
		title:     title,
		content:   content,
		sortOrder: sortOrder,
		method:    strings.TrimSpace(method),
		createdAt: now,
	}, nil
}

// RehydrateNote 从持久化状态重建附注。
func RehydrateNote(
	id NoteId,
	reportID ReportId,
	runID RunId,
	ownerID ddd.OwnerID,
	noteNo, noteType, title, content string,
	sortOrder int,
	method string,
	createdAt time.Time,
) *Note {
	return &Note{
		id: id, reportID: reportID, runID: runID, ownerID: ownerID,
		noteNo: noteNo, noteType: noteType, title: title, content: content,
		sortOrder: sortOrder, method: method, createdAt: createdAt,
	}
}

// ID 返回附注标识。
func (n *Note) ID() NoteId { return n.id }

// ReportID 返回所属报告。
func (n *Note) ReportID() ReportId { return n.reportID }

// RunID 返回产出这条附注的解析版本。
func (n *Note) RunID() RunId { return n.runID }

// OwnerID 返回归属用户。
func (n *Note) OwnerID() ddd.OwnerID { return n.ownerID }

// NoteNo 返回附注编号。
func (n *Note) NoteNo() string { return n.noteNo }

// NoteType 返回附注类型。
func (n *Note) NoteType() string { return n.noteType }

// Title 返回附注标题。
func (n *Note) Title() string { return n.title }

// Content 返回附注正文。
func (n *Note) Content() string { return n.content }

// SortOrder 返回排序序号。
func (n *Note) SortOrder() int { return n.sortOrder }

// Method 返回抽取方式。
func (n *Note) Method() string { return n.method }

// CreatedAt 返回创建时间。
func (n *Note) CreatedAt() time.Time { return n.createdAt }
