package report

import (
	"crypto/sha256"
	"encoding/hex"
)

// Checksum 返回文件内容的指纹（SHA-256 十六进制）。
//
// 去重要认内容，不能认文件名：同一份年报另存成「年报.pdf」和「年报 副本.pdf」还是
// 同一次上传，而两份不同的文件恰好同名则不是。空内容返回空串表示「无法判定」，
// 调用方据此跳过查重——空文件本来也不该成为一份报告。
func Checksum(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
