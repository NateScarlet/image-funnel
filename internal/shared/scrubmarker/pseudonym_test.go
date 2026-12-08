package scrubmarker

import "testing"

func TestPseudonymizeKnownVector(t *testing.T) {
	got := Pseudonymize("subdir/风景/a.png", "00112233445566778899aabbccddeeff")
	want := "edcb51e59fc4a98c" // 独立用 HMAC-SHA256 计算并取前 8 字节生成
	if got != want {
		t.Fatalf("Pseudonymize() = %q, want %q", got, want)
	}
}
