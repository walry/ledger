package http

import (
	"fmt"
	nethttp "net/http"
	neturl "net/url"

	"github.com/gin-gonic/gin"

	exportapp "github.com/walry/ledger/internal/application/export"
)

// ExportHandler 处理分析结果导出。
type ExportHandler struct {
	indicators *exportapp.IndicatorsUseCase
}

// NewExportHandler 创建处理器。
func NewExportHandler(indicators *exportapp.IndicatorsUseCase) *ExportHandler {
	return &ExportHandler{indicators: indicators}
}

// Indicators 导出指标分析结果（xlsx）。
func (h *ExportHandler) Indicators(c *gin.Context) {
	file, err := h.indicators.Execute(c.Request.Context(), exportapp.IndicatorsCommand{
		ReportID: c.Param("id"),
		Scope:    c.Query("scope"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	// 中文文件名必须走 RFC 5987 的 filename*，否则浏览器会存成乱码；
	// filename 保留一个 ASCII 兜底名给不支持的客户端。
	disposition := fmt.Sprintf(
		"attachment; filename=\"indicators.xlsx\"; filename*=UTF-8''%s",
		neturl.PathEscape(file.Name),
	)
	c.Header("Content-Disposition", disposition)
	c.Header("Content-Type", file.ContentType)
	c.Data(nethttp.StatusOK, file.ContentType, file.Data)
}
