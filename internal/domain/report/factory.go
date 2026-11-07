package report

import (
	"github.com/walry/ledger/internal/domain/ddd"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// Factory 负责创建 Report 聚合（封装 ID 生成与时间来源）。
type Factory struct {
	ids   idgen.Generator
	clock clock.Clock
}

// NewFactory 创建工厂。
func NewFactory(ids idgen.Generator, clk clock.Clock) *Factory {
	return &Factory{ids: ids, clock: clk}
}

// Create 新建一份报告。company 为用户上传时填写的公司信息，可为空。
func (f *Factory) Create(ownerID ddd.OwnerID, name string, source Source, company CompanyInfo) (*Report, error) {
	return NewReport(ReportId(f.ids.New()), ownerID, name, source, company, f.clock.Now())
}
