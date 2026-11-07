package coa

import (
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestSeedIntoDatabase 是集成测试，仅在设置 COA_TEST_DSN 时运行。
//
//	COA_TEST_DSN='postgres://ledger:ledger@127.0.0.1:5432/coa_verify?sslmode=disable' \
//	  go test ./internal/infrastructure/persistence/coa/ -run TestSeedIntoDatabase -v
func TestSeedIntoDatabase(t *testing.T) {
	dsn := os.Getenv("COA_TEST_DSN")
	if dsn == "" {
		t.Skip("set COA_TEST_DSN to run the database integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	if err := db.AutoMigrate(&AccountRow{}, &AliasRow{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	for round := 1; round <= 2; round++ { // 第二次验证幂等
		if err := SeedStandardAccounts(db); err != nil {
			t.Fatalf("seed round %d: %v", round, err)
		}
		var accounts, aliases int64
		if err := db.Model(&AccountRow{}).Count(&accounts).Error; err != nil {
			t.Fatalf("count accounts: %v", err)
		}
		if err := db.Model(&AliasRow{}).Count(&aliases).Error; err != nil {
			t.Fatalf("count aliases: %v", err)
		}
		if accounts != wantTotal {
			t.Errorf("round %d: accounts = %d, want %d", round, accounts, wantTotal)
		}
		if aliases == 0 {
			t.Errorf("round %d: aliases is empty", round)
		}
	}

	var total AccountRow
	if err := db.First(&total, "code = ?", "BS.ASSET.TOTAL").Error; err != nil {
		t.Fatalf("load BS.ASSET.TOTAL: %v", err)
	}
	if !total.IsTotal || total.Aggregatable {
		t.Errorf("BS.ASSET.TOTAL = %+v", total)
	}
	if total.Statement != "balance_sheet" || total.PeriodType != "point" {
		t.Errorf("BS.ASSET.TOTAL derived fields = %s/%s", total.Statement, total.PeriodType)
	}
	if total.COAVersion == "" {
		t.Error("coa_version not persisted")
	}

	var alias AliasRow
	if err := db.First(&alias, "alias = ?", "归母净利润").Error; err != nil {
		t.Fatalf("load alias 归母净利润: %v", err)
	}
	if alias.Code != "IS.PROFIT.NET_PARENT" {
		t.Errorf("alias 归母净利润 -> %s", alias.Code)
	}
}
