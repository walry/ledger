package agent

// 系统内置智能体的固定 ID。
//
// 固定 ID 保证重复启动幂等；同时历史数据归属回填（BackfillLegacyOwner）
// 需要据此排除系统内置智能体，避免把它们误挂到某个用户名下。
const (
	// BuiltinQAAgentID 财务报告问答助手。
	BuiltinQAAgentID AgentId = "agent-builtin-qa"
	// BuiltinFinanceAgentID 财务分析数字员工。
	BuiltinFinanceAgentID AgentId = "agent-builtin-finance"
)

// BuiltinAgentIDs 返回全部系统内置智能体 ID。
func BuiltinAgentIDs() []AgentId {
	return []AgentId{BuiltinQAAgentID, BuiltinFinanceAgentID}
}
