// Package persistence wires up the GORM persistence adapters for every bounded
// context and exposes AutoMigrate for schema creation.
package persistence

import (
	"gorm.io/gorm"

	agentpersist "github.com/walry/ledger/internal/infrastructure/persistence/agent"
	analysispersist "github.com/walry/ledger/internal/infrastructure/persistence/analysis"
	conversationpersist "github.com/walry/ledger/internal/infrastructure/persistence/conversation"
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
		&reportpersist.ReportRow{},
		&reportpersist.SectionRow{},
		&reportpersist.StatementRow{},
		&reportpersist.StatementItemRow{},
		&reportpersist.NoteRow{},
		&reportpersist.JobRow{},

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
	)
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
	return db.Transaction(func(tx *gorm.DB) error {
		for _, table := range tables {
			if err := tx.Exec("UPDATE "+table+" SET user_id = ? WHERE user_id = ''", owner.ID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
