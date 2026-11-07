package coa

import (
	"sort"
	"sync"

	"gorm.io/gorm"

	domain "github.com/walry/ledger/internal/domain/coa"
)

// Catalog 是标准科目表的 GORM 实现，进程内缓存，首次访问时加载。
type Catalog struct {
	db   *gorm.DB
	once sync.Once

	accounts []domain.Account
	byCode   map[string]domain.Account
	err      error
}

// NewCatalog 创建科目目录。
func NewCatalog(db *gorm.DB) *Catalog {
	return &Catalog{db: db}
}

// Accounts 返回全部标准科目（按编码排序，保证输出稳定）。
func (c *Catalog) Accounts() []domain.Account {
	c.load()
	out := make([]domain.Account, len(c.accounts))
	copy(out, c.accounts)
	return out
}

// Lookup 按编码取科目。
func (c *Catalog) Lookup(code string) (domain.Account, bool) {
	c.load()
	a, ok := c.byCode[code]
	return a, ok
}

// Err 返回加载错误。调用方在启动校验时可据此判断科目表是否为空。
func (c *Catalog) Err() error {
	c.load()
	return c.err
}

func (c *Catalog) load() {
	c.once.Do(func() {
		var rows []AccountRow
		if err := c.db.Order("code").Find(&rows).Error; err != nil {
			c.err = err
			return
		}
		var aliases []AliasRow
		if err := c.db.Find(&aliases).Error; err != nil {
			c.err = err
			return
		}
		aliasesByCode := make(map[string][]string, len(aliases))
		for _, a := range aliases {
			aliasesByCode[a.Code] = append(aliasesByCode[a.Code], a.Alias)
		}

		c.byCode = make(map[string]domain.Account, len(rows))
		c.accounts = make([]domain.Account, 0, len(rows))
		for _, row := range rows {
			list := aliasesByCode[row.Code]
			sort.Strings(list)
			account := domain.Account{
				Code:       row.Code,
				Name:       row.Name,
				Statement:  row.Statement,
				Category:   row.Category,
				PeriodType: row.PeriodType,
				Direction:  row.Direction,
				Required:   row.Required,
				Decimals:   row.Decimals,
				Aliases:    list,
			}
			c.byCode[row.Code] = account
			c.accounts = append(c.accounts, account)
		}
	})
}
