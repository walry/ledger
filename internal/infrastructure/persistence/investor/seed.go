package investor

import (
	_ "embed"
	"fmt"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

//go:embed industries.yaml
var industrySeedYAML []byte

// codePattern 约束行业代码写法：{标准}.{6 位数字}，与申万行业指数代码一致。
var codePattern = regexp.MustCompile(`^[A-Z]{2}\.[0-9]{6}$`)

type industrySeedFile struct {
	Standard   string            `yaml:"standard"`
	Level      int               `yaml:"level"`
	Industries []industrySeedRow `yaml:"industries"`
}

type industrySeedRow struct {
	Code string `yaml:"code"`
	Name string `yaml:"name"`
}

// LoadIndustrySeed 解析并校验内置的 industries.yaml。
//
// sort_order 按文件顺序推导（步长 10），避免在 YAML 里维护一列纯序号。
func LoadIndustrySeed() ([]IndustryRow, error) {
	var file industrySeedFile
	if err := yaml.Unmarshal(industrySeedYAML, &file); err != nil {
		return nil, fmt.Errorf("investor: parse industries.yaml: %w", err)
	}
	standard := strings.TrimSpace(file.Standard)
	if standard == "" {
		return nil, fmt.Errorf("investor: industries.yaml: standard is required")
	}
	level := file.Level
	if level <= 0 {
		level = 1
	}
	if len(file.Industries) == 0 {
		return nil, fmt.Errorf("investor: industries.yaml: no industries")
	}

	rows := make([]IndustryRow, 0, len(file.Industries))
	seen := make(map[string]struct{}, len(file.Industries))
	for i, item := range file.Industries {
		code := strings.TrimSpace(item.Code)
		name := strings.TrimSpace(item.Name)
		if !codePattern.MatchString(code) {
			return nil, fmt.Errorf("investor: industries.yaml: invalid code %q", item.Code)
		}
		if name == "" {
			return nil, fmt.Errorf("investor: industries.yaml: %s has no name", code)
		}
		if _, dup := seen[code]; dup {
			return nil, fmt.Errorf("investor: industries.yaml: duplicate code %s", code)
		}
		seen[code] = struct{}{}
		rows = append(rows, IndustryRow{
			Code:      code,
			Name:      name,
			Level:     level,
			Standard:  standard,
			SortOrder: (i + 1) * 10,
		})
	}
	return rows, nil
}

// SeedIndustries 把行业字典写入数据库。幂等：按 code upsert，不删除任何行。
//
// 不删除是刻意的：用户自建的 standard=custom 行业也在这张表里，
// 每次启动清空重建会把它们一起抹掉。
func SeedIndustries(db *gorm.DB) error {
	rows, err := LoadIndustrySeed()
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	return db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "code"}},
		DoUpdates: clause.AssignmentColumns([]string{"name", "parent_code", "level", "standard", "sort_order"}),
	}).CreateInBatches(rows, 100).Error
}
