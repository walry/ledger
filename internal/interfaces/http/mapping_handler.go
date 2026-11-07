package http

import (
	nethttp "net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	mappingapp "github.com/walry/ledger/internal/application/coa"
)

// MappingHandler 处理「报表行 → 标准科目」的确认与修正。
type MappingHandler struct {
	list     *mappingapp.ListMappingsUseCase
	update   *mappingapp.UpdateMappingsUseCase
	reset    *mappingapp.ResetMappingsUseCase
	accounts *mappingapp.ListAccountsUseCase
}

// NewMappingHandler 创建处理器。
func NewMappingHandler(
	list *mappingapp.ListMappingsUseCase,
	update *mappingapp.UpdateMappingsUseCase,
	reset *mappingapp.ResetMappingsUseCase,
	accounts *mappingapp.ListAccountsUseCase,
) *MappingHandler {
	return &MappingHandler{list: list, update: update, reset: reset, accounts: accounts}
}

// Accounts 返回标准科目表，供映射下拉选择。
func (h *MappingHandler) Accounts(c *gin.Context) {
	respond(c, nethttp.StatusOK, gin.H{"accounts": h.accounts.Execute()})
}

// List 返回该报告的映射清单（自动建议 + 人工决定）。
func (h *MappingHandler) List(c *gin.Context) {
	res, err := h.list.Execute(c.Request.Context(), mappingapp.ListMappingsCommand{
		ReportID: c.Param("id"),
		Scope:    c.Query("scope"),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

type updateMappingsRequest struct {
	Items []mappingapp.MappingUpdate `json:"items"`
}

// Update 批量确认 / 修正 / 否决映射。
func (h *MappingHandler) Update(c *gin.Context) {
	var body updateMappingsRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		respondBindError(c, err)
		return
	}
	res, err := h.update.Execute(c.Request.Context(), mappingapp.UpdateMappingsCommand{
		ReportID: c.Param("id"),
		Items:    body.Items,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

// Reset 清空人工决定，恢复自动匹配。
//
// 带 statementId + sortOrder 时只重置该行，否则重置整份报告。
func (h *MappingHandler) Reset(c *gin.Context) {
	statementID := c.Query("statementId")
	if statementID != "" {
		sortOrder, err := strconv.Atoi(c.DefaultQuery("sortOrder", "0"))
		if err != nil {
			respondBindError(c, err)
			return
		}
		if err := h.reset.ExecuteRow(c.Request.Context(), mappingapp.ResetRowCommand{
			ReportID:    c.Param("id"),
			StatementID: statementID,
			SortOrder:   sortOrder,
		}); err != nil {
			respondError(c, err)
			return
		}
		respond(c, nethttp.StatusOK, gin.H{"reset": true})
		return
	}
	if err := h.reset.Execute(c.Request.Context(), c.Param("id")); err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, gin.H{"reset": true})
}
