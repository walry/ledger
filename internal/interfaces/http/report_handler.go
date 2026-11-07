package http

import (
	"errors"
	"io"
	nethttp "net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	reportapp "github.com/walry/ledger/internal/application/report"
	"github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/internal/infrastructure/eventhub"
)

// ReportHandler 处理财务报告相关请求。
type ReportHandler struct {
	upload         *reportapp.UploadReportUseCase
	enqueue        *reportapp.EnqueueJobUseCase
	get            *reportapp.GetReportUseCase
	list           *reportapp.ListReportsUseCase
	del            *reportapp.DeleteReportUseCase
	updateOverride *reportapp.UpdateStatementOverrideUseCase
	resetOverride  *reportapp.ResetStatementOverrideUseCase
	getParsed      *reportapp.GetParsedReportUseCase
	getTrace       *reportapp.GetTraceUseCase
	runExtract     *reportapp.RunExtractOnlyUseCase
	files          FileStore
	hub            *eventhub.Hub
}

// NewReportHandler 创建处理器。hub 可为 nil（不提供事件推送）。
func NewReportHandler(
	upload *reportapp.UploadReportUseCase,
	enqueue *reportapp.EnqueueJobUseCase,
	get *reportapp.GetReportUseCase,
	list *reportapp.ListReportsUseCase,
	del *reportapp.DeleteReportUseCase,
	updateOverride *reportapp.UpdateStatementOverrideUseCase,
	resetOverride *reportapp.ResetStatementOverrideUseCase,
	getParsed *reportapp.GetParsedReportUseCase,
	getTrace *reportapp.GetTraceUseCase,
	runExtract *reportapp.RunExtractOnlyUseCase,
	files FileStore,
	hub *eventhub.Hub,
) *ReportHandler {
	return &ReportHandler{
		upload: upload, enqueue: enqueue, get: get, list: list, del: del,
		updateOverride: updateOverride, resetOverride: resetOverride,
		getParsed: getParsed, getTrace: getTrace, runExtract: runExtract, files: files, hub: hub,
	}
}

// Upload 上传报告（multipart/form-data，字段名 file，可选 name）。
func (h *ReportHandler) Upload(c *gin.Context) {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		respondError(c, err)
		return
	}
	f, err := fileHeader.Open()
	if err != nil {
		respondError(c, err)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		respondError(c, err)
		return
	}
	name := c.PostForm("name")
	if name == "" {
		name = fileHeader.Filename
	}
	ctx := c.Request.Context()
	path, err := h.files.Save(ctx, fileHeader.Filename, data)
	if err != nil {
		respondError(c, err)
		return
	}
	res, err := h.upload.Execute(ctx, reportapp.UploadReportCommand{
		Name:         name,
		Filename:     fileHeader.Filename,
		ContentType:  fileHeader.Header.Get("Content-Type"),
		Data:         data,
		StoragePath:  path,
		StockCode:    c.PostForm("stockCode"),
		CompanyName:  c.PostForm("companyName"),
		ReportPeriod: c.PostForm("reportPeriod"),
	})
	if errors.Is(err, reportdomain.ErrDuplicateReport) {
		// 文件是在查重之前写进来的，重复上传不该在存储里留一份没人认领的副本。
		_ = h.files.Delete(ctx, path)
		// 200 而不是 409：这份报告确实在，用户要的正是打开它。
		respond(c, nethttp.StatusOK, gin.H{"reportId": res.ReportID, "duplicate": true})
		return
	}
	if err != nil {
		respondError(c, err)
		return
	}
	respondCreated(c, gin.H{"reportId": res.ReportID, "jobId": res.JobID})
}

// Parse 重新入队解析/抽取任务。
func (h *ReportHandler) Parse(c *gin.Context) {
	res, err := h.enqueue.Parse(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusAccepted, gin.H{"jobId": res.JobID, "status": res.Status})
}

// Get 查询报告详情。
func (h *ReportHandler) Get(c *gin.Context) {
	res, err := h.get.Execute(c.Request.Context(), reportapp.GetReportCommand{ReportID: c.Param("id")})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// GetParsed 返回解析中间产物与抽取结果（默认实时重算，?extract=false 跳过）。
// 仅用于排查解析问题；走仓储的用户隔离，跨用户返回 404。
func (h *ReportHandler) GetParsed(c *gin.Context) {
	extract := true
	if raw := c.Query("extract"); raw != "" {
		if v, err := strconv.ParseBool(raw); err == nil {
			extract = v
		}
	}
	res, err := h.getParsed.Execute(c.Request.Context(), reportapp.GetParsedReportCommand{
		ReportID:  c.Param("id"),
		Extract:   extract,
		Extractor: c.Query("extractor"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// GetRaw 以 text/plain 返回完整 RawText，便于离线分析。
func (h *ReportHandler) GetRaw(c *gin.Context) {
	text, _, err := h.getParsed.RawText(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.Data(nethttp.StatusOK, "text/plain; charset=utf-8", []byte(text))
}

// Trace 返回解析处理轨迹（详情页「解析日志」），按写入顺序排列。
func (h *ReportHandler) Trace(c *gin.Context) {
	limit := 0
	if raw := c.Query("limit"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil {
			limit = v
		}
	}
	res, err := h.getTrace.Execute(c.Request.Context(), reportapp.GetTraceCommand{
		ReportID: c.Param("id"),
		RunID:    c.Query("runId"),
		Limit:    limit,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// RunExtract 只重跑报表抽取，不重新解析、不触发向量化。
func (h *ReportHandler) RunExtract(c *gin.Context) {
	res, err := h.runExtract.Execute(c.Request.Context(), reportapp.RunExtractOnlyCommand{ReportID: c.Param("id")})
	if err != nil {
		if errors.Is(err, reportapp.ErrExtractRequiresParsed) {
			c.JSON(nethttp.StatusConflict, gin.H{"error": err.Error()})
			return
		}
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// List 分页查询报告。
func (h *ReportHandler) List(c *gin.Context) {
	res, err := h.list.Execute(c.Request.Context(), reportapp.ListReportsCommand{
		Status:  c.Query("status"),
		Keyword: c.Query("keyword"),
		Offset:  queryInt(c, "offset", 0),
		Limit:   queryInt(c, "limit", 20),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// Delete 删除报告及其全部关联数据（三表、附注、向量、文件）。
func (h *ReportHandler) Delete(c *gin.Context) {
	if err := h.del.Execute(c.Request.Context(), reportapp.DeleteReportCommand{ReportID: c.Param("id")}); err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, gin.H{"deleted": true})
}

// statementOverrideCell 是一列上的人工值，按列序定位。
type statementOverrideCell struct {
	Ordinal int      `json:"ordinal"`
	Value   *float64 `json:"value"`
	Text    string   `json:"text"`
}

type statementOverrideRequest struct {
	StatementID string `json:"statementId"`
	SortOrder   int    `json:"sortOrder"`
	// Cells 按列序写入，季报三列也能逐列校对。
	Cells []statementOverrideCell `json:"cells"`
	// Current / Prior 是两列版本的兼容入参，仅在 Cells 为空时读取。
	Current     *float64 `json:"current"`
	Prior       *float64 `json:"prior"`
	CurrentText string   `json:"currentText"`
	PriorText   string   `json:"priorText"`
	Confirmed   *bool    `json:"confirmed"`
}

// cells 返回本次要写入的列：优先取 Cells，否则把两列旧入参折成列序 0、1。
func (r statementOverrideRequest) cells() []reportapp.OverrideCell {
	if len(r.Cells) > 0 {
		out := make([]reportapp.OverrideCell, 0, len(r.Cells))
		for _, c := range r.Cells {
			out = append(out, reportapp.OverrideCell{Ordinal: c.Ordinal, Value: c.Value, Text: c.Text})
		}
		return out
	}
	return []reportapp.OverrideCell{
		{Ordinal: 0, Value: r.Current, Text: r.CurrentText},
		{Ordinal: 1, Value: r.Prior, Text: r.PriorText},
	}
}

// UpdateStatementOverride 写入/更新某报表行的值。
func (h *ReportHandler) UpdateStatementOverride(c *gin.Context) {
	var body statementOverrideRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		respondBindError(c, err)
		return
	}
	if body.StatementID == "" {
		respondBindError(c, errMissingFields)
		return
	}
	confirmed := true
	if body.Confirmed != nil {
		confirmed = *body.Confirmed
	}
	err := h.updateOverride.Execute(c.Request.Context(), reportapp.UpdateStatementOverrideCommand{
		ReportID:    c.Param("id"),
		StatementID: body.StatementID,
		SortOrder:   body.SortOrder,
		Cells:       body.cells(),
		Confirmed:   confirmed,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, gin.H{"updated": true})
}

// ResetStatementOverride 撤销某报表行的值校对。
func (h *ReportHandler) ResetStatementOverride(c *gin.Context) {
	statementID := c.Query("statementId")
	if statementID == "" {
		respondBindError(c, errMissingFields)
		return
	}
	err := h.resetOverride.Execute(c.Request.Context(), reportapp.ResetStatementOverrideCommand{
		ReportID:    c.Param("id"),
		StatementID: statementID,
		SortOrder:   queryInt(c, "sortOrder", 0),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, gin.H{"reset": true})
}

// Events 以 SSE 方式推送当前用户的报告处理事件（任务入队 / 开始 / 结束），
// 前端据此刷新列表与详情，替代定时轮询。
func (h *ReportHandler) Events(c *gin.Context) {
	owner, err := ddd.RequireOwner(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	if h.hub == nil {
		respondError(c, errors.New("report: event hub is not configured"))
		return
	}

	ch, cancel := h.hub.Subscribe(owner)
	defer cancel()

	c.Writer.Header().Set("Content-Type", "text/event-stream")
	c.Writer.Header().Set("Cache-Control", "no-cache")
	c.Writer.Header().Set("Connection", "keep-alive")
	// 关闭 Nginx 缓冲，否则事件会被攒着一起下发
	c.Writer.Header().Set("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(nethttp.StatusOK)
	c.Writer.Flush()

	// 心跳注释：避免代理/负载均衡断开空闲连接
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := c.Writer.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			c.Writer.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			c.SSEvent("report", ev)
			c.Writer.Flush()
		}
	}
}
