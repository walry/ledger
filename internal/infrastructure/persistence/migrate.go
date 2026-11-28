// Package persistence wires up the GORM persistence adapters for every bounded
// context and exposes AutoMigrate for schema creation.
package persistence

import (
	"gorm.io/gorm"

	agentdomain "github.com/walry/ledger/internal/domain/agent"
	agentpersist "github.com/walry/ledger/internal/infrastructure/persistence/agent"
	analysispersist "github.com/walry/ledger/internal/infrastructure/persistence/analysis"
	coapersist "github.com/walry/ledger/internal/infrastructure/persistence/coa"
	conversationpersist "github.com/walry/ledger/internal/infrastructure/persistence/conversation"
	investorpersist "github.com/walry/ledger/internal/infrastructure/persistence/investor"
	knowledgepersist "github.com/walry/ledger/internal/infrastructure/persistence/knowledge"
	modelconfigpersist "github.com/walry/ledger/internal/infrastructure/persistence/modelconfig"
	reportpersist "github.com/walry/ledger/internal/infrastructure/persistence/report"
	toolpersist "github.com/walry/ledger/internal/infrastructure/persistence/tool"
	userpersist "github.com/walry/ledger/internal/infrastructure/persistence/user"
)

// AutoMigrate creates/updates all tables, foreign keys and indexes. Parents are
// listed before their children so foreign keys can be created.
func AutoMigrate(db *gorm.DB) error {
	// 模型配置改为按用户唯一：先删除旧的全局名称唯一索引。
	if db.Migrator().HasIndex(&modelconfigpersist.ModelConfigRow{}, "ux_model_configs_name") {
		if err := db.Migrator().DropIndex(&modelconfigpersist.ModelConfigRow{}, "ux_model_configs_name"); err != nil {
			return err
		}
	}
	// 工具同样改为 (user_id, name) 唯一，允许不同用户使用相同工具名。
	if db.Migrator().HasIndex(&toolpersist.ToolRow{}, "ux_tools_name") {
		if err := db.Migrator().DropIndex(&toolpersist.ToolRow{}, "ux_tools_name"); err != nil {
			return err
		}
	}
	return db.AutoMigrate(
		// report
		&reportpersist.PeriodRow{},
		&reportpersist.ReportRow{},
		&reportpersist.SectionRow{},
		&reportpersist.NoteRow{},
		&reportpersist.JobRow{},
		&reportpersist.TraceRow{},
		&reportpersist.ParseRunRow{},
		&reportpersist.StatementHeaderRow{},
		&reportpersist.FactDirRow{},
		&reportpersist.FactRow{},
		&reportpersist.CheckRow{},
		&reportpersist.FactOverrideRow{},

		// knowledge
		&knowledgepersist.KnowledgeBaseRow{},
		&knowledgepersist.DocumentRow{},
		&knowledgepersist.ChunkRow{},

		// agent
		&agentpersist.AgentRow{},

		// conversation
		&conversationpersist.ConversationRow{},
		&conversationpersist.TurnRow{},
		&conversationpersist.MessageRow{},

		// analysis
		&analysispersist.AnalysisTaskRow{},

		// tool
		&toolpersist.ToolRow{},

		// modelconfig
		&modelconfigpersist.ModelConfigRow{},

		// user
		&userpersist.UserRow{},

		// coa（标准科目表，系统级配置）
		&coapersist.AccountRow{},
		&coapersist.AliasRow{},

		// investor（行业字典是标的的外键父表，必须排在标的之前）
		&investorpersist.IndustryRow{},
		&investorpersist.StockRow{},
		&investorpersist.AnalysisRunRow{},
	)
}

// CreateEffectiveFactView 重建报表分析用的有效事实视图（v_fact_effective）。
//
// 放在 AutoMigrate 之后由调用方执行，而不是塞进 AutoMigrate 内部：
// 建表失败与建视图失败是两件事，分开返回错误更容易定位是哪一步炸了。
func CreateEffectiveFactView(db *gorm.DB) error {
	return reportpersist.CreateEffectiveFactView(db)
}

// SeedStandardAccounts 把标准科目表种子数据（coa/accounts.yaml）写入数据库。
// 幂等，可安全地在每次启动时调用。
func SeedStandardAccounts(db *gorm.DB) error {
	return coapersist.SeedStandardAccounts(db)
}

// SeedIndustries 把内置行业字典（申万一级）写入数据库。幂等，可安全地在每次启动时调用。
func SeedIndustries(db *gorm.DB) error {
	return investorpersist.SeedIndustries(db)
}

// BackfillModelConfigUsage 把历史模型配置归类为对话用途，并为每个用户每个用途
// 补选一条生效配置，保证升级后对话/向量化链路仍可直接使用。
func BackfillModelConfigUsage(db *gorm.DB) error {
	if err := db.Exec("UPDATE model_configs SET usage = 'chat' WHERE usage IS NULL OR usage = ''").Error; err != nil {
		return err
	}
	return db.Exec(`UPDATE model_configs c SET is_active = true
		WHERE c.enabled = true
		  AND c.id IN (
			SELECT DISTINCT ON (user_id, usage) id
			FROM model_configs
			WHERE enabled = true
			ORDER BY user_id, usage, created_at ASC, id ASC
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM model_configs a
			WHERE a.user_id = c.user_id AND a.usage = c.usage AND a.is_active = true
		  )`).Error
}

// BackfillLegacyOwner 把历史数据（user_id 为空）归属到唯一的用户。
//
// 仅当数据库里恰好只有一个账号时执行；多账号场景无法判断历史数据归属，
// 保持为空（即对所有人不可见），避免误把数据划给错误用户。
func BackfillLegacyOwner(db *gorm.DB) error {
	var users int64
	if err := db.Model(&userpersist.UserRow{}).Count(&users).Error; err != nil {
		return err
	}
	if users != 1 {
		return nil
	}
	var owner userpersist.UserRow
	if err := db.First(&owner).Error; err != nil {
		return err
	}

	tables := []string{
		"report_reports",
		"knowledge_bases",
		"knowledge_documents",
		"agents",
		"conversations",
		"analysis_tasks",
	}
	builtinIDs := make([]string, 0, len(agentdomain.BuiltinAgentIDs()))
	for _, id := range agentdomain.BuiltinAgentIDs() {
		builtinIDs = append(builtinIDs, id.String())
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, table := range tables {
			if table == "agents" {
				// 系统内置智能体保持 user_id=''（系统级、只读），不归属任何用户
				if err := tx.Exec(
					"UPDATE agents SET user_id = ? WHERE user_id = '' AND id NOT IN ?",
					owner.ID, builtinIDs,
				).Error; err != nil {
					return err
				}
				continue
			}
			if err := tx.Exec("UPDATE "+table+" SET user_id = ? WHERE user_id = ''", owner.ID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
