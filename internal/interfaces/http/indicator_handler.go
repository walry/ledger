package http

import (
	nethttp "net/http"
	"strings"

	"github.com/gin-gonic/gin"

	indicatorapp "github.com/walry/ledger/internal/application/indicator"
)

// IndicatorHandler 处理指标字典与指标计算请求。
type IndicatorHandler struct {
	compute     *indicatorapp.ComputeUseCase
	definitions *indicatorapp.ListDefinitionsUseCase
}

// NewIndicatorHandler 创建处理器。
func NewIndicatorHandler(
	compute *indicatorapp.ComputeUseCase,
	definitions *indicatorapp.ListDefinitionsUseCase,
) *IndicatorHandler {
	return &IndicatorHandler{compute: compute, definitions: definitions}
}

// Definitions 返回内置指标字典（30 个，含表达式与口径说明）。
func (h *IndicatorHandler) Definitions(c *gin.Context) {
	respond(c, nethttp.StatusOK, gin.H{"indicators": h.definitions.Execute()})
}

// Compute 计算某份报告的财务指标。
//
//	GET /api/reports/:id/indicators?scope=consolidated&codes=GM,ROE
func (h *IndicatorHandler) Compute(c *gin.Context) {
	res, err := h.compute.Execute(c.Request.Context(), indicatorapp.ComputeCommand{
		ReportID: c.Param("id"),
		Scope:    c.Query("scope"),
		Codes:    splitCSV(c.Query("codes")),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

func splitCSV(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
