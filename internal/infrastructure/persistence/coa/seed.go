// Package coa 维护标准科目表（Chart of Accounts）。
//
// accounts.yaml 是唯一真源，启动时按 code 幂等 upsert 进 coa_accounts，
// 别名表 coa_account_aliases 每次全量重建——别名属于代码资产，库里改了会被覆盖。
package coa

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

//go:embed accounts.yaml
var seedYAML []byte

// RequiredLevel 是科目的强制执行级别，用于覆盖率统计与上线门槛。
const (
	RequiredMust     = "must"     // 12 个强制执行科目，缺失即阻断自动分析
	RequiredCore     = "core"     // 核心科目，参与覆盖率统计
	RequiredExtended = "extended" // 扩展科目，尽力映射
)

var (
	statementByDomain = map[string]string{
		"BS": "balance_sheet",
		"IS": "income_statement",
		"CF": "cash_flow_statement",
	}
	validRequired = map[string]bool{
		RequiredMust:     true,
		RequiredCore:     true,
		RequiredExtended: true,
	}
)

type seedFile struct {
	COAVersion string        `yaml:"coa_version"`
	Accounts   []seedAccount `yaml:"accounts"`
}

type seedAccount struct {
	Code         string   `yaml:"code"`
	Name         string   `yaml:"name"`
	Aliases      []string `yaml:"aliases"`
	Required     string   `yaml:"required"`
	IsTotal      bool     `yaml:"is_total"`
	Aggregatable *bool    `yaml:"aggregatable"`
	SignFactor   int      `yaml:"sign_factor"`
	Decimals     int      `yaml:"decimals"`
	Industries   []string `yaml:"industries"`
}

// LoadSeed 解析并校验内置的 accounts.yaml。
func LoadSeed() ([]AccountRow, []AliasRow, error) {
	return parseSeed(seedYAML)
}

// parseSeed 解析并校验种子数据。
//
// 校验是强制性的：编码格式、重复编码、跨科目的别名冲突都会让加载失败，
// 而不是带着错误数据进库（别名冲突会让映射器把两个科目混为一谈）。
func parseSeed(data []byte) ([]AccountRow, []AliasRow, error) {
	var file seedFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, nil, fmt.Errorf("coa: parse accounts.yaml: %w", err)
	}
	if strings.TrimSpace(file.COAVersion) == "" {
		return nil, nil, fmt.Errorf("coa: coa_version is required")
	}
	if len(file.Accounts) == 0 {
		return nil, nil, fmt.Errorf("coa: no accounts declared")
	}

	accounts := make([]AccountRow, 0, len(file.Accounts))
	aliases := make([]AliasRow, 0, len(file.Accounts)*2)
	seenCode := make(map[string]bool, len(file.Accounts))
	// 别名、名称、编码共享一个命名空间：同一个字符串只能指向一个科目。
	owner := make(map[string]string, len(file.Accounts)*3)
	var problems []string

	for i, item := range file.Accounts {
		code := strings.TrimSpace(item.Code)
		name := strings.TrimSpace(item.Name)
		if code == "" || name == "" {
			problems = append(problems, fmt.Sprintf("accounts[%d]: code and name are required", i))
			continue
		}
		domain, category, ok := splitCode(code)
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: code must look like BS.CA.CASH", code))
			continue
		}
		if seenCode[code] {
			problems = append(problems, fmt.Sprintf("%s: duplicate code", code))
			continue
		}
		seenCode[code] = true

		required := item.Required
		if required == "" {
			required = RequiredExtended
		}
		if !validRequired[required] {
			problems = append(problems, fmt.Sprintf("%s: unknown required level %q", code, required))
			continue
		}

		sign := item.SignFactor
		if sign == 0 {
			sign = 1
		}
		if sign != 1 && sign != -1 {
			problems = append(problems, fmt.Sprintf("%s: sign_factor must be 1 or -1", code))
			continue
		}

		decimals := item.Decimals
		if decimals == 0 {
			decimals = 2
		}
		if decimals < 0 || decimals > 6 {
			problems = append(problems, fmt.Sprintf("%s: decimals must be within 0..6", code))
			continue
		}

		aggregatable := true
		if item.Aggregatable != nil {
			aggregatable = *item.Aggregatable
		}
		// 合计行本身就是聚合结果，再参与明细加总会造成重复计算。
		if item.IsTotal && aggregatable {
			problems = append(problems, fmt.Sprintf("%s: total rows must set aggregatable: false", code))
			continue
		}

		industries := item.Industries
		if len(industries) == 0 {
			industries = []string{"*"}
		}
		industriesJSON, err := json.Marshal(industries)
		if err != nil {
			return nil, nil, fmt.Errorf("coa: marshal industries for %s: %w", code, err)
		}

		if prev, dup := owner[name]; dup {
			problems = append(problems, fmt.Sprintf("%s: name %q already used by %s", code, name, prev))
			continue
		}
		owner[name] = code

		accounts = append(accounts, AccountRow{
			Code:         code,
			Name:         name,
			Statement:    statementByDomain[domain],
			Category:     category,
			PeriodType:   derivePeriodType(domain),
			Direction:    deriveDirection(domain, category),
			SignFactor:   sign,
			IsTotal:      item.IsTotal,
			Aggregatable: aggregatable,
			Required:     required,
			Industries:   industriesJSON,
			Decimals:     decimals,
			COAVersion:   file.COAVersion,
		})

		for _, raw := range item.Aliases {
			alias := strings.TrimSpace(raw)
			if alias == "" {
				problems = append(problems, fmt.Sprintf("%s: empty alias", code))
				continue
			}
			if prev, dup := owner[alias]; dup {
				problems = append(problems, fmt.Sprintf("%s: alias %q already used by %s", code, alias, prev))
				continue
			}
			owner[alias] = code
			aliases = append(aliases, AliasRow{Code: code, Alias: alias})
		}
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, nil, fmt.Errorf("coa: accounts.yaml is invalid:\n  %s", strings.Join(problems, "\n  "))
	}
	return accounts, aliases, nil
}

// SeedStandardAccounts 把种子数据写入数据库。幂等：按 code upsert，别名全量重建。
func SeedStandardAccounts(db *gorm.DB) error {
	accounts, aliases, err := LoadSeed()
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "code"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"name", "statement", "category", "period_type", "direction", "sign_factor",
				"is_total", "aggregatable", "required", "industries", "decimals",
				"coa_version", "updated_at",
			}),
		}).CreateInBatches(accounts, 100).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM coa_account_aliases").Error; err != nil {
			return err
		}
		if len(aliases) == 0 {
			return nil
		}
		return tx.CreateInBatches(aliases, 200).Error
	})
}

func splitCode(code string) (domain, category string, ok bool) {
	parts := strings.Split(code, ".")
	if len(parts) != 3 {
		return "", "", false
	}
	if _, found := statementByDomain[parts[0]]; !found {
		return "", "", false
	}
	if parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func derivePeriodType(domain string) string {
	if domain == "BS" {
		return "point"
	}
	return "duration"
}

// deriveDirection 给出科目的会计方向。方向只用于语义标注与校验，
// 不参与计算——公式必须显式写加减法。
func deriveDirection(domain, category string) string {
	switch domain {
	case "BS":
		switch category {
		case "CA", "NCA", "ASSET":
			return "asset"
		case "EQ":
			return "equity"
		default:
			return "liability"
		}
	case "IS":
		switch category {
		case "REV":
			return "revenue"
		case "COST", "TAX", "EXP", "IMPAIR":
			return "expense"
		default:
			return "other"
		}
	case "CF":
		return "cash"
	}
	return "other"
}
