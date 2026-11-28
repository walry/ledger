package http

import (
	nethttp "net/http"

	"github.com/gin-gonic/gin"

	investorapp "github.com/walry/ledger/internal/application/investor"
)

// InvestorHandler 处理投资者分析的全部请求：标的登记、行业字典、
// 个股概览，以及异步分析产物。
//
// 概览与分析是两种节奏：概览只算数值、毫秒级同步返回；分析要调模型，
// 提交后入队，用 GET /analyses/:id 轮询。
type InvestorHandler struct {
	list       *investorapp.ListStocksUseCase
	register   *investorapp.RegisterStockUseCase
	update     *investorapp.UpdateStockUseCase
	remove     *investorapp.DeleteStockUseCase
	unassigned *investorapp.ListUnassignedUseCase
	industries *investorapp.ListIndustriesUseCase
	overview   *investorapp.StockOverviewUseCase
	industry   *investorapp.IndustryOverviewUseCase
	submitRun  *investorapp.SubmitAnalysisUseCase
	getRun     *investorapp.GetAnalysisUseCase
	listRuns   *investorapp.ListAnalysesUseCase
}

// NewInvestorHandler 创建处理器。
func NewInvestorHandler(
	list *investorapp.ListStocksUseCase,
	register *investorapp.RegisterStockUseCase,
	update *investorapp.UpdateStockUseCase,
	remove *investorapp.DeleteStockUseCase,
	unassigned *investorapp.ListUnassignedUseCase,
	industries *investorapp.ListIndustriesUseCase,
	overview *investorapp.StockOverviewUseCase,
	industry *investorapp.IndustryOverviewUseCase,
	submitRun *investorapp.SubmitAnalysisUseCase,
	getRun *investorapp.GetAnalysisUseCase,
	listRuns *investorapp.ListAnalysesUseCase,
) *InvestorHandler {
	return &InvestorHandler{
		list: list, register: register, update: update, remove: remove,
		unassigned: unassigned, industries: industries, overview: overview, industry: industry,
		submitRun: submitRun, getRun: getRun, listRuns: listRuns,
	}
}

// ListStocks 查询标的列表。
func (h *InvestorHandler) ListStocks(c *gin.Context) {
	res, err := h.list.Execute(c.Request.Context(), investorapp.ListStocksCommand{
		IndustryCode: c.Query("industry"),
		Keyword:      c.Query("keyword"),
		Offset:       queryInt(c, "offset", 0),
		Limit:        queryInt(c, "limit", 20),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

type registerStockRequest struct {
	StockCode    string   `json:"stockCode" binding:"required"`
	CompanyName  string   `json:"companyName"`
	IndustryCode string   `json:"industryCode"`
	Tags         []string `json:"tags"`
}

// RegisterStock 登记标的；已存在则更新，返回 created=false。
func (h *InvestorHandler) RegisterStock(c *gin.Context) {
	var req registerStockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondBindError(c, err)
		return
	}
	res, err := h.register.Execute(c.Request.Context(), investorapp.RegisterStockCommand{
		StockCode:    req.StockCode,
		CompanyName:  req.CompanyName,
		IndustryCode: req.IndustryCode,
		Tags:         req.Tags,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	body := gin.H{"stockCode": res.StockCode, "created": res.Created}
	if res.Created {
		respondCreated(c, body)
		return
	}
	respond(c, nethttp.StatusOK, body)
}

type updateStockRequest struct {
	CompanyName  *string   `json:"companyName"`
	IndustryCode *string   `json:"industryCode"`
	Tags         *[]string `json:"tags"`
}

// UpdateStock 修改标的的行业、名称与标签。
//
// 字段缺省表示不改，显式传空串/空数组表示清空——因此请求体里的字段
// 必须是指针，否则「没传」和「清空」在 Go 侧看起来一样。
func (h *InvestorHandler) UpdateStock(c *gin.Context) {
	var req updateStockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondBindError(c, err)
		return
	}
	res, err := h.update.Execute(c.Request.Context(), investorapp.UpdateStockCommand{
		StockCode:    c.Param("code"),
		CompanyName:  req.CompanyName,
		IndustryCode: req.IndustryCode,
		Tags:         req.Tags,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, gin.H{"stockCode": res.StockCode})
}

// DeleteStock 删除标的登记（报告不受影响）。
func (h *InvestorHandler) DeleteStock(c *gin.Context) {
	code := c.Param("code")
	if err := h.remove.Execute(c.Request.Context(), investorapp.DeleteStockCommand{StockCode: code}); err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, gin.H{"stockCode": code, "deleted": true})
}

// Unassigned 列出有报告但未登记成标的的公司。
func (h *InvestorHandler) Unassigned(c *gin.Context) {
	res, err := h.unassigned.Execute(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// StockOverview 个股概览：期间序列 + 最新指标 + 来源报告。
//
// 只算数值、不调模型，所以同步返回；需要 LLM 解读的完整分析走 M3 的异步产物。
func (h *InvestorHandler) StockOverview(c *gin.Context) {
	res, err := h.overview.Execute(c.Request.Context(), investorapp.StockOverviewCommand{
		StockCode: c.Param("code"),
		Scope:     c.Query("scope"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// IndustryOverview 行业概览：成分股 + 同一期间的横截面。
//
// 与个股概览一样只算数值；样本不足时照样返回 200，只把
// insufficient_samples 放进 warnings——「人少」是正常的分析结论，
// 不是请求错误，前端按 warnings 渲染提示即可。
func (h *InvestorHandler) IndustryOverview(c *gin.Context) {
	res, err := h.industry.Execute(c.Request.Context(), investorapp.IndustryOverviewCommand{
		IndustryCode: c.Param("code"),
		Scope:        c.Query("scope"),
		Period:       c.Query("period"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

type submitAnalysisRequest struct {
	Kind    string `json:"kind"`
	Subject string `json:"subject" binding:"required"`
	Scope   string `json:"scope"`
	// Period 只对行业分析生效；为空时由用例挑样本里最常见的那个年报。
	Period string `json:"period"`
	// IncludeNarrative 缺省为 true：用户点「分析」通常就是要解读，
	// 用 bool 零值会把「没传」当成「不要」，那是最常见的误判。
	IncludeNarrative *bool `json:"includeNarrative"`
}

// SubmitAnalysis 提交一份分析产物。
//
// 数值在提交时算完（指纹要它才能判定复用），解读由 worker 异步补写；
// 因此新建返回 202，命中已有产物返回 200 并带 reused=true。
func (h *InvestorHandler) SubmitAnalysis(c *gin.Context) {
	var req submitAnalysisRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondBindError(c, err)
		return
	}
	includeNarrative := true
	if req.IncludeNarrative != nil {
		includeNarrative = *req.IncludeNarrative
	}
	res, err := h.submitRun.Execute(c.Request.Context(), investorapp.SubmitAnalysisCommand{
		Kind:             req.Kind,
		Subject:          req.Subject,
		Scope:            req.Scope,
		Period:           req.Period,
		IncludeNarrative: includeNarrative,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	body := gin.H{
		"analysisId":  res.AnalysisID,
		"kind":        res.Kind,
		"subject":     res.Subject,
		"revision":    res.Revision,
		"status":      res.Status,
		"reused":      res.Reused,
		"fingerprint": res.Fingerprint,
	}
	if res.Reused {
		respond(c, nethttp.StatusOK, body)
		return
	}
	respond(c, nethttp.StatusAccepted, body)
}

// GetAnalysis 查询单份产物；前端靠 status 决定是显示「分析中」还是内容。
func (h *InvestorHandler) GetAnalysis(c *gin.Context) {
	res, err := h.getRun.Execute(c.Request.Context(), investorapp.GetAnalysisCommand{
		AnalysisID: c.Param("id"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// ListAnalyses 查询产物列表；默认每个标的只给最新一版。
func (h *InvestorHandler) ListAnalyses(c *gin.Context) {
	res, err := h.listRuns.Execute(c.Request.Context(), investorapp.ListAnalysesCommand{
		Kind:         c.Query("kind"),
		Subject:      c.Query("subject"),
		AllRevisions: c.Query("all") == "true",
		Offset:       queryInt(c, "offset", 0),
		Limit:        queryInt(c, "limit", 10),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// Industries 查询行业字典（含每行业标的数）。
func (h *InvestorHandler) Industries(c *gin.Context) {
	res, err := h.industries.Execute(c.Request.Context())
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}
