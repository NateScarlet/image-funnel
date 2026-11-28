package sentry

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"main/internal/shared/scrubmarker"
)

// #region 脱敏

var (
	// URL userinfo 可能携带凭据，整段替换
	userInfoPattern = regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`)
	// 常见凭据赋值：token/password/api_key 等
	credentialPattern = regexp.MustCompile(`(?i)\b(token|secret|password|passwd|api[_-]?key|authorization|setup_token)\s*[=:]\s*([^\s"'&,;]+)`)
	bearerPattern     = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
)

func randomHex(size int) string {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // crypto/rand 不可用时无法安全上报，快速失败
	}
	return hex.EncodeToString(buf)
}

func newSalt() string { return randomHex(16) }

func newEventID() string { return randomHex(16) }

// pseudonymize 与前端 telemetryScrub 共用同一算法：HMAC-SHA256 取前 8 字节。
func pseudonymize(value, salt string) string {
	mac := hmac.New(sha256.New, []byte(salt))
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil)[:8])
}

func scrubID(value, salt, prefix string) string {
	return prefix + pseudonymize(value, salt)
}

// scrubString 先应用业务驱动的凭据规则，再扫描标记区间替换为用户数据伪标识。
// 标记外的一切内容（含栈帧、URL 路径与统计数值）逐字保留，不再按字符串形状猜测路径。
func scrubString(value, salt string) string {
	value = userInfoPattern.ReplaceAllString(value, "${1}redacted@")
	// Bearer 必须先处理：否则 credentialPattern 会把 "Authorization: Bearer" 整体吃掉，
	// 留下后面的明文 token。
	value = bearerPattern.ReplaceAllStringFunc(value, func(match string) string {
		return "bearer " + scrubID(strings.TrimSpace(match[len("bearer"):]), salt, "cred:")
	})
	value = credentialPattern.ReplaceAllStringFunc(value, func(match string) string {
		groups := credentialPattern.FindStringSubmatch(match)
		return groups[1] + "=" + scrubID(groups[2], salt, "cred:")
	})
	return scrubmarker.Scan(value, func(data string) string {
		return "!" + pseudonymize(data, salt)
	})
}

// scrubValue 递归脱敏整个事件；scrubSalt 等同名标记字段原样保留。
func scrubValue(value any, salt string) any {
	switch typed := value.(type) {
	case string:
		return scrubString(typed, salt)
	case []any:
		result := make([]any, len(typed))
		for i, item := range typed {
			result[i] = scrubValue(item, salt)
		}
		return result
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, item := range typed {
			if key == "scrubSalt" {
				result[key] = item
				continue
			}
			result[key] = scrubValue(item, salt)
		}
		return result
	default:
		return value
	}
}

// #endregion
