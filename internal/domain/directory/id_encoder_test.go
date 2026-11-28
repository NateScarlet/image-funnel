package directory

import (
	"strings"
	"testing"

	"main/internal/shared/scrubmarker"
	"main/internal/testutil"
)

func TestEncodeIDMarksOnlyRelPath(t *testing.T) {
	relPath := testutil.Rel(t, "subdir/风景")
	id := encodeID(relPath)

	if !strings.HasPrefix(id.String(), idPrefix) {
		t.Fatalf("目录 ID 前缀应保持不变: %q", id)
	}
	payload := strings.TrimPrefix(id.String(), idPrefix)
	data, ok := scrubmarker.Unwrap(payload)
	if !ok {
		t.Fatalf("目录 ID 的路径段应带需脱敏标记: %q", id)
	}
	if data != relPath.String() {
		t.Fatalf("标记数据 %q 应为根相对路径 %q", data, relPath)
	}

	decoded, err := decodeID(testRootDir, id)
	if err != nil {
		t.Fatalf("decodeID 失败: %v", err)
	}
	if decoded != relPath {
		t.Fatalf("解码结果 %q 与原始路径 %q 不一致", decoded, relPath)
	}
}

func TestEncodeIDRootRoundTrip(t *testing.T) {
	id := encodeID(testutil.Rel(t, ""))
	if !strings.HasPrefix(id.String(), idPrefix) {
		t.Fatalf("根目录 ID 前缀应保持不变: %q", id)
	}
	decoded, err := decodeID(testRootDir, id)
	if err != nil {
		t.Fatalf("解码根目录 ID 失败: %v", err)
	}
	if decoded.String() != "" {
		t.Fatalf("根目录 ID 应解回零值根相对路径，实际 %q", decoded)
	}
}
