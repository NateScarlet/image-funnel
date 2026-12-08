package scrubmarker

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
)

// Pseudonymize 对一个完整的敏感值计算加盐伪名化：HMAC-SHA256 取前 8 字节。
func Pseudonymize(value, salt string) string {
	mac := hmac.New(sha256.New, []byte(salt))
	if _, err := mac.Write([]byte(value)); err != nil {
		panic(err) // hash.Hash.Write 约定不返回错误；若实现违约，快速失败
	}
	return hex.EncodeToString(mac.Sum(nil)[:8])
}
