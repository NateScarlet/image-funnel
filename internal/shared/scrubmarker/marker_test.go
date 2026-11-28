package scrubmarker

import (
	"fmt"
	"strings"
	"testing"
)

func TestWrapUsesIdempotentDigitsAndReversibleFormat(t *testing.T) {
	data := "subdir/风景/a.png"
	marked := Wrap(data)

	if !strings.HasPrefix(marked, "!") {
		t.Fatalf("标记应以 ! 开头: %q", marked)
	}
	if len(marked) < 7 {
		t.Fatalf("标记长度不足: %q", marked)
	}
	digits := marked[1:4]
	for _, ch := range digits {
		if ch < '0' || ch > '9' {
			t.Fatalf("前三位必须是十进制数字: %q", marked)
		}
	}
	if closing := reverseDigits(digits); !strings.HasSuffix(marked, closing) {
		t.Fatalf("闭合序列应为开头数字的反转 %q: %q", closing, marked)
	}
	if got := Wrap(data); got != marked {
		t.Fatalf("同一数据的标记必须幂等: %q != %q", got, marked)
	}
	if marked == Wrap("other/file.png") {
		t.Fatal("不同数据不应得到完全相同的标记")
	}
}

func TestUnwrapRoundTripsAwkwardData(t *testing.T) {
	for _, data := range []string{
		"a-b\\c.png",
		"subdir/风景",
		".",
		"含!123数字的路径",
		"dir:not-a-marker",
	} {
		t.Run(data, func(t *testing.T) {
			got, ok := Unwrap(Wrap(data))
			if !ok {
				t.Fatalf("合法标记应能解包: %q", Wrap(data))
			}
			if got != data {
				t.Fatalf("解包结果 %q 与原始数据 %q 不一致", got, data)
			}
		})
	}
}

func TestUnwrapRejectsOrdinaryText(t *testing.T) {
	for _, value := range []string{
		"subdir/风景/a.png",
		"!12abc21",
		"!123abc",
		"!123abc999",
		"!abc321",
	} {
		if _, ok := Unwrap(value); ok {
			t.Fatalf("非标记文本不应被解包: %q", value)
		}
	}
}

func TestScanReplacesOnlyMarkedIntervals(t *testing.T) {
	data := "subdir/风景/a.png"
	input := "前缀 " + Wrap(data) + " 后缀 " + Wrap("note") + " 结束"
	result := Scan(input, func(payload string) string { return "[" + payload + "]" })

	want := "前缀 [subdir/风景/a.png] 后缀 [note] 结束"
	if result != want {
		t.Fatalf("扫描结果 %q，期望 %q", result, want)
	}
}

func TestScanLeavesUnmarkedTextUntouched(t *testing.T) {
	input := "C:\\Users\\alice\\photo.jpg 与 !123 未闭合 都不是标记"
	if got := Scan(input, func(string) string { return "[redacted]" }); got != input {
		t.Fatalf("无标记文本应逐字保留: %q != %q", got, input)
	}
}

func TestConflictUsesDerivedMarkerAndMasksPrefix(t *testing.T) {
	// 构造「数据本身含有起始数字的反转」的样本，验证冲突时直接使用派生标记
	var conflictData string
	for i := 0; i < 20000 && conflictData == ""; i++ {
		candidate := fmt.Sprintf("f%05d", i)
		if strings.Contains(candidate, reverseDigits(digitsOf(baseDigits(candidate)))) {
			conflictData = candidate
		}
	}
	if conflictData == "" {
		t.Fatal("未能构造出闭合序列冲突样本")
	}

	marked := Wrap(conflictData)
	digits := marked[1:4]
	closing := reverseDigits(digits)
	if marked != "!"+digits+conflictData+closing {
		t.Fatalf("冲突不应改变派生标记: %q", marked)
	}

	first := strings.Index(conflictData, closing)
	result := Scan("前"+marked, func(data string) string { return "[" + data + "]" })
	if !strings.HasPrefix(result, "前["+conflictData[:first]+"]") {
		t.Fatalf("冲突时闭合在首次出现处结束，应脱敏其前面的部分: %q", result)
	}

	// 服务端解码按末尾闭合还原完整数据，冲突不影响 ID 往返
	if got, ok := Unwrap(marked); !ok || got != conflictData {
		t.Fatalf("冲突标记仍应完整解包: %q, %v", got, ok)
	}
}
