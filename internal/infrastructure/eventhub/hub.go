// Package eventhub 提供按用户隔离的内存事件广播，用于向前端推送状态变更（SSE）。
//
// 与领域事件总线不同：这里只关心「前端需要重新取数」这类通知，
// 事件是易失的，没有订阅者时直接丢弃，不落库、不影响业务事务。
package eventhub

import (
	"sync"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// 事件类型。
const (
	// TypeJobQueued 任务已入队。
	TypeJobQueued = "job_queued"
	// TypeJobStarted 任务开始执行。
	TypeJobStarted = "job_started"
	// TypeJobDone 任务结束（成功 / 失败 / 等待重试）。
	TypeJobDone = "job_done"
)

// Event 是推送给前端的状态变更事件。
type Event struct {
	Type     string    `json:"type"`
	ReportID string    `json:"reportId,omitempty"`
	JobID    string    `json:"jobId,omitempty"`
	JobKind  string    `json:"jobKind,omitempty"`
	Status   string    `json:"status,omitempty"`
	Error    string    `json:"error,omitempty"`
	Occurred time.Time `json:"occurred"`
}

// subscriber 是一个 SSE 连接。
type subscriber struct {
	ch chan Event
}

// Hub 是按归属用户分组的广播中心。
type Hub struct {
	mu   sync.RWMutex
	subs map[ddd.OwnerID]map[*subscriber]struct{}
}

// NewHub 创建广播中心。
func NewHub() *Hub {
	return &Hub{subs: make(map[ddd.OwnerID]map[*subscriber]struct{})}
}

// Subscribe 订阅某用户的事件，返回只读通道与取消函数（必须调用以避免泄漏）。
func (h *Hub) Subscribe(owner ddd.OwnerID) (<-chan Event, func()) {
	const bufferSize = 64
	s := &subscriber{ch: make(chan Event, bufferSize)}

	h.mu.Lock()
	if h.subs[owner] == nil {
		h.subs[owner] = make(map[*subscriber]struct{})
	}
	h.subs[owner][s] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			if set, ok := h.subs[owner]; ok {
				delete(set, s)
				if len(set) == 0 {
					delete(h.subs, owner)
				}
			}
			h.mu.Unlock()
			close(s.ch)
		})
	}
	return s.ch, cancel
}

// Publish 向指定用户广播事件。
//
// 没有订阅者或订阅者缓冲区满时直接丢弃，绝不阻塞后台任务。
func (h *Hub) Publish(owner ddd.OwnerID, ev Event) {
	if owner.IsZero() {
		return
	}
	if ev.Occurred.IsZero() {
		ev.Occurred = time.Now()
	}

	h.mu.RLock()
	targets := make([]*subscriber, 0, len(h.subs[owner]))
	for s := range h.subs[owner] {
		targets = append(targets, s)
	}
	h.mu.RUnlock()

	for _, s := range targets {
		select {
		case s.ch <- ev:
		default:
			// 客户端消费过慢，丢弃本次通知
		}
	}
}
