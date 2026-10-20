package user

// UserId 是用户聚合根的标识。
type UserId string

// NewUserId 由原始字符串构造标识。
func NewUserId(v string) UserId { return UserId(v) }

// String 返回字符串形式。
func (id UserId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id UserId) IsZero() bool { return id == "" }
