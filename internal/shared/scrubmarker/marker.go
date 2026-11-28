// Package scrubmarker 定义应用级「需脱敏」标记的线格式：!<三位数字><数据><反向数字>。
// 标记只标识脱敏区间，不编码业务语义；上报方无需解析数据即可替换整个区间。
package scrubmarker

import (
	"fmt"
	"strings"
)

const (
	markerPrefix = '!'
	digitCount   = 3
	digitChoices = 1000
)

// baseDigits 用 FNV-1a 对数据做幂等派生，得到 000~999 的起始数字。
// 数字与脱敏盐无关：同一数据的标记稳定，不同数据一般不共用同一标记。
func baseDigits(data string) int {
	var hash uint32 = 2166136261
	for i := 0; i < len(data); i++ {
		hash ^= uint32(data[i])
		hash *= 16777619
	}
	return int(hash % digitChoices)
}

func digitsOf(value int) string {
	return fmt.Sprintf("%03d", value%digitChoices)
}

func reverseDigits(digits string) string {
	bytes := []byte(digits)
	for i, j := 0, len(bytes)-1; i < j; i, j = i+1, j-1 {
		bytes[i], bytes[j] = bytes[j], bytes[i]
	}
	return string(bytes)
}

func isDigits(value string) bool {
	if len(value) != digitCount {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

// Wrap 包裹服务端定义的数据（ID 路径段、相对路径等）。
// 数字只由数据派生；数据即使含有闭合序列也直接使用该标记：上报方在首次闭合处结束扫描，
// 前面的部分即被脱敏，剩余按「先漏后补」处理，不为保证某段被脱敏而穷举数字组合。
func Wrap(data string) string {
	digits := digitsOf(baseDigits(data))
	return string(markerPrefix) + digits + data + reverseDigits(digits)
}

// Unwrap 解包单个完整标记；ID 往返需要还原全部数据，因此按末尾闭合序列解包。
func Unwrap(value string) (string, bool) {
	if len(value) < 2*digitCount+1 || value[0] != markerPrefix || !isDigits(value[1:1+digitCount]) {
		return "", false
	}
	closing := reverseDigits(value[1 : 1+digitCount])
	if !strings.HasSuffix(value, closing) {
		return "", false
	}
	return value[1+digitCount : len(value)-digitCount], true
}

// Scan 扫描任意字符串，只把标记区间交给 repl 替换，区间外逐字保留。
// 闭合序列由开头三位数字反转直接算出，只认该精确序列在字符串中的首次出现；
// 数据中的 '-'、'\\' 等普通字符不构成闭合信号。
func Scan(value string, repl func(data string) string) string {
	var builder strings.Builder
	for i := 0; i < len(value); {
		if value[i] != markerPrefix || i+1+digitCount > len(value) || !isDigits(value[i+1:i+1+digitCount]) {
			builder.WriteByte(value[i])
			i++
			continue
		}
		closing := reverseDigits(value[i+1 : i+1+digitCount])
		relative := strings.Index(value[i+1+digitCount:], closing)
		if relative < 0 {
			builder.WriteByte(value[i])
			i++
			continue
		}
		builder.WriteString(repl(value[i+1+digitCount : i+1+digitCount+relative]))
		i += 1 + digitCount + relative + digitCount
	}
	return builder.String()
}
