package user

// PasswordHasher 是密码哈希端口，由基础设施层实现。
type PasswordHasher interface {
	// Hash 生成密码哈希。
	Hash(plain string) (string, error)
	// Compare 校验明文密码与哈希是否匹配，不匹配时返回错误。
	Compare(hash, plain string) error
}
