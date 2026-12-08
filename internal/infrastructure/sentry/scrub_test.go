package sentry

import (
	"encoding/json"
	"errors"
	"testing"

	domsentry "main/internal/domain/sentry"
	"main/internal/shared/scrubmarker"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSalt = "00112233445566778899aabbccddeeff"

func TestScrubStringKeepsUnmarkedApplicationDataVerbatim(t *testing.T) {
	for _, input := range []string{
		`open C:\Users\alice\photo.jpg failed at line 42`,
		`GET /session/abc status=500 release=v1.2.3 trace=deadbeef`,
		`Error: cannot render DirectoryGrid in subdir/风景`,
	} {
		t.Run(input, func(t *testing.T) {
			assert.Equal(t, input, scrubString(input, testSalt))
		})
	}
}

func TestScrubStringReplacesOnlyMarkedIntervals(t *testing.T) {
	dirID := "dir:" + scrubmarker.Wrap("subdir/风景")
	imgID := "img:1700000000000000000:" + scrubmarker.Wrap("subdir/风景/a.png")
	input := "失败于 " + dirID + " 与 " + imgID + "，line=42"
	result := scrubString(input, testSalt)

	assert.Contains(t, result, "dir:!"+scrubmarker.Pseudonymize("subdir/风景", testSalt))
	assert.Contains(t, result, "img:1700000000000000000:!"+scrubmarker.Pseudonymize("subdir/风景/a.png", testSalt))
	assert.Contains(t, result, "失败于 ")
	assert.Contains(t, result, "，line=42")
	assert.NotContains(t, result, "风景")
	assert.NotContains(t, result, dirID)
}

func TestScrubStringKeepsBusinessCredentialRules(t *testing.T) {
	for name, tc := range map[string]struct {
		input  string
		prefix string
		secret string
	}{
		"credential":    {`token=s3cr3t-ABCDEFGHIJ`, "token=cred:", "s3cr3t-ABCDEFGHIJ"},
		"bearer header": {`Authorization: Bearer abc123XYZTOKEN`, "Authorization", "abc123XYZTOKEN"},
		"userinfo":      {`https://alice:s3cr3t@example.com/x`, "https://redacted@", "s3cr3t"},
	} {
		t.Run(name, func(t *testing.T) {
			result := scrubString(tc.input, testSalt)
			assert.Contains(t, result, tc.prefix)
			assert.NotContains(t, result, tc.secret)
		})
	}
}

func TestScrubStringUsesStableSaltWithinEvent(t *testing.T) {
	marked := scrubmarker.Wrap(`subdir/风景`)
	first := scrubString("dir:"+marked, testSalt)
	second := scrubString("dir:"+marked, testSalt)
	third := scrubString("dir:"+marked, "ffeeddccbbaa99887766554433221100")
	assert.Equal(t, first, second)
	assert.NotEqual(t, first, third)
}

func TestBuildEventIncludesSaltForRestoration(t *testing.T) {
	marked := "dir:" + scrubmarker.Wrap("subdir/风景")
	data, _, err := buildEvent(domsentry.Event{
		Err:         errors.New("failed at " + marked),
		Fingerprint: []string{"server"},
	}, "test")
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(data, &decoded))
	extra, ok := decoded["extra"].(map[string]any)
	require.True(t, ok, "服务端事件必须随事件下发盐")
	salt, ok := extra["scrubSalt"].(string)
	require.True(t, ok)
	assert.Len(t, salt, 32)
	assert.Contains(t, string(data), "dir:!"+scrubmarker.Pseudonymize("subdir/风景", salt))
}

func TestScrubValueScansMarkersInUnknownStructures(t *testing.T) {
	input := map[string]any{
		"message":           "see " + scrubmarker.Wrap("a-b\\c.png"),
		"arbitraryNewField": "前缀 " + scrubmarker.Wrap("new/server/defined/path") + " 后缀",
		"stack":             []any{"render", "file.ts:12"},
		"scrubSalt":         testSalt,
	}
	result := scrubValue(input, testSalt).(map[string]any)

	assert.NotContains(t, result["message"], "a-b\\c.png")
	assert.Contains(t, result["message"], "see !")
	assert.Equal(t, []any{"render", "file.ts:12"}, result["stack"])
	assert.Equal(t, testSalt, result["scrubSalt"])

	// 新字段直接按格式包装即被脱敏，无需改动脱敏器
	newField := result["arbitraryNewField"].(string)
	assert.Contains(t, newField, "前缀 !")
	assert.NotContains(t, newField, "new/server/defined/path")
}
