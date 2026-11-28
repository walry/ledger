// Package config 从环境变量加载应用配置。
//
// 本包不依赖任何外部配置库；所有键名与默认值见 configs/config.example.yaml。
package config

import (
	"os"
	"strconv"
)

// Config 汇总应用的运行时配置。
type Config struct {
	HTTPAddr              string
	DatabaseDSN           string
	VectorDimension       int
	WebSearchEndpoint     string
	WebSearchAPIKey       string
	SQLDSN                string
	DefaultKBID           string
	DefaultKBName         string
	AnalysisWorkers       int
	InvestorWorkers       int
	ReportWorkers         int
	ReportJobMaxAttempts  int
	ReportJobLeaseSeconds int
	AutoMigrate           bool
	AuthSecret            string
	AuthTokenHours        int
}

// Load 读取环境变量并填充默认值。
func Load() *Config {
	return &Config{
		HTTPAddr:    getString("HTTP_ADDR", ":8080"),
		DatabaseDSN: getString("DATABASE_DSN", ""),

		VectorDimension: getInt("VECTOR_DIMENSION", 1536),

		WebSearchEndpoint: getString("WEB_SEARCH_ENDPOINT", ""),
		WebSearchAPIKey:   getString("WEB_SEARCH_API_KEY", ""),
		SQLDSN:            getString("SQL_DSN", ""),

		DefaultKBID:           getString("DEFAULT_KB_ID", ""),
		DefaultKBName:         getString("DEFAULT_KB_NAME", "财务报告知识库"),
		AnalysisWorkers:       getInt("ANALYSIS_WORKERS", 2),
		InvestorWorkers:       getInt("INVESTOR_WORKERS", 2),
		ReportWorkers:         getInt("REPORT_WORKERS", 2),
		ReportJobMaxAttempts:  getInt("REPORT_JOB_MAX_ATTEMPTS", 3),
		ReportJobLeaseSeconds: getInt("REPORT_JOB_LEASE_SECONDS", 1800),
		AutoMigrate:           getBool("AUTO_MIGRATE", true),

		AuthSecret:     getString("AUTH_SECRET", "ledger-dev-secret-change-me"),
		AuthTokenHours: getInt("AUTH_TOKEN_HOURS", 168),
	}
}

func getString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func getBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}
