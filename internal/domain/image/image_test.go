package image

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"main/internal/shared/scrubmarker"
	"main/internal/testutil"
)

func TestEncodeIDKeepsModTimeAndMarksRelPath(t *testing.T) {
	const rootDir = "C:/mock_root"
	relPath := testutil.RelIn(t, rootDir, "subdir/风景/a.png")
	modTime := time.Unix(0, 1700000000000000000)
	id := encodeID(relPath, modTime)

	if !strings.HasPrefix(id.String(), "img:") {
		t.Fatalf("图片 ID 前缀应保持不变: %q", id)
	}
	parts := strings.SplitN(strings.TrimPrefix(id.String(), "img:"), ":", 2)
	if len(parts) != 2 {
		t.Fatalf("图片 ID 应保留修改时间分段: %q", id)
	}
	if parts[0] != strconv.FormatInt(modTime.UnixNano(), 10) {
		t.Fatalf("修改时间必须保持原样: %q", parts[0])
	}
	data, ok := scrubmarker.Unwrap(parts[1])
	if !ok {
		t.Fatalf("图片 ID 的路径段应带需脱敏标记: %q", id)
	}
	if data != relPath.String() {
		t.Fatalf("标记数据 %q 应为根相对路径 %q", data, relPath)
	}

	decodedRel, decodedModTime, err := decodeID(rootDir, id)
	if err != nil {
		t.Fatalf("decodeID 失败: %v", err)
	}
	if decodedRel != relPath {
		t.Fatalf("解码路径 %q 与原始路径 %q 不一致", decodedRel, relPath)
	}
	if !decodedModTime.Equal(modTime) {
		t.Fatalf("解码修改时间 %v 与原值 %v 不一致", decodedModTime, modTime)
	}
}
