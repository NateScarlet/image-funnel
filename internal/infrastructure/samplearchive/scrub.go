package samplearchive

import (
	"path/filepath"
	"strings"

	"main/internal/shared/scrubmarker"
)

const scrubbedMarkerPrefix = "!r"

// SaltPath 返回与归档根目录同级、以归档目录名加 .salt 命名的盐文件路径。
func SaltPath(archiveRoot string) string {
	cleaned := filepath.Clean(archiveRoot)
	return filepath.Join(filepath.Dir(cleaned), filepath.Base(cleaned)+".salt")
}

// ScrubRecord 返回仅将三个用户路径标识中的标记区间伪名化后的记录；其余字段原样保留。
// 无 scrubmarker 标记的旧格式 ID 按已知前缀脱敏其完整用户路径段。
func ScrubRecord(record Record, salt string) Record {
	scrubbed := record
	scrubbed.ImageID = scrubMarked(record.ImageID, salt)
	scrubbed.DirectoryID = scrubMarked(record.DirectoryID, salt)
	if record.BaselineImageIDs != nil {
		scrubbed.BaselineImageIDs = make([]string, len(record.BaselineImageIDs))
		for i, imageID := range record.BaselineImageIDs {
			scrubbed.BaselineImageIDs[i] = scrubMarked(imageID, salt)
		}
	}
	return scrubbed
}

func scrubMarked(value, salt string) string {
	replaceMarked := func(data string) string { return pseudonymizedMarked(data, salt) }
	// scrubmarker.Scan 在载荷自身包含闭合序列时会在首次闭合处结束；
	// 真实 ID 的 marked segment 覆盖字段剩余部分，可用 Unwrap 取回完整原始数据。
	if marked, ok := strings.CutPrefix(value, "dir:"); ok {
		if data, ok := scrubmarker.Unwrap(marked); ok {
			return "dir:" + pseudonymizedMarked(data, salt)
		}
	}
	if rest, ok := strings.CutPrefix(value, "img:"); ok {
		prefix, marked, ok := strings.Cut(rest, ":")
		if ok {
			if data, ok := scrubmarker.Unwrap(marked); ok {
				return "img:" + prefix + ":" + pseudonymizedMarked(data, salt)
			}
		}
	}

	scrubbedWithMarked := scrubmarker.Scan(value, replaceMarked)
	if scrubbedWithMarked != value {
		return scrubbedWithMarked
	}
	return scrubLegacyUnmarked(value, salt)
}

func scrubLegacyUnmarked(value, salt string) string {
	if payload, ok := strings.CutPrefix(value, "dir:"); ok {
		if isScrubbedMarked(payload) {
			return value
		}
		return "dir:" + pseudonymizedMarked(payload, salt)
	}
	if rest, ok := strings.CutPrefix(value, "img:"); ok {
		prefix, payload, ok := strings.Cut(rest, ":")
		if !ok {
			return value
		}
		if isScrubbedMarked(payload) {
			return value
		}
		return "img:" + prefix + ":" + pseudonymizedMarked(payload, salt)
	}
	return value
}

func isScrubbedMarked(value string) bool {
	if len(value) != len(scrubbedMarkerPrefix)+16 || !strings.HasPrefix(value, scrubbedMarkerPrefix) {
		return false
	}
	for _, char := range value[len(scrubbedMarkerPrefix):] {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f')) {
			return false
		}
	}
	return true
}

func pseudonymizedMarked(data, salt string) string {
	return scrubbedMarkerPrefix + scrubmarker.Pseudonymize(data, salt)
}
