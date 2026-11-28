package investor

// IndustryStandardSW 是内置的申万分类标准标识。
//
// standard 单独成列是为了换分类标准时不用改表结构：内置种子写 sw，
// 用户自建的行业写 custom，两者可以并存，统计时按需过滤。
const IndustryStandardSW = "sw"

// Industry 是行业字典中的一个节点。
//
// 它是全局只读字典，与 dim_period 同一性质：行业由分类标准决定，
// 与具体用户无关，因此不带 user_id，也不做数据隔离。
// 它没有行为，只是一个稳定的引用目标，字段直接导出。
type Industry struct {
	Code       string // SW.801120
	Name       string // 食品饮料
	ParentCode string // 一级为空
	Level      int    // 1 / 2
	Standard   string // sw / csrc / custom
	SortOrder  int
}
