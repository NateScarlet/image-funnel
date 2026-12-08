package samplearchive

import (
	"path/filepath"
	"testing"

	"main/internal/shared/scrubmarker"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testScrubSalt = "00112233445566778899aabbccddeeff"

func TestScrubRecordReplacesOnlyIdentifierMarkedIntervals(t *testing.T) {
	imageID := "img:1700000000000000000:" + scrubmarker.Wrap("subdir/风景/a.png")
	baselineImageID := "img:1700000000000000001:" + scrubmarker.Wrap("subdir/风景/b.png")
	directoryID := "dir:" + scrubmarker.Wrap("subdir/风景")
	original := Record{
		ImageID:          imageID,
		DirectoryID:      directoryID,
		SessionID:        "session-1",
		Round:            4,
		Action:           "KEEP",
		CandidateCID:     "B-candidate",
		BaselineCIDs:     []string{"B-baseline"},
		BaselineImageIDs: []string{baselineImageID},
		Fingerprint:      "fingerprint",
	}
	originalBaseline := append([]string(nil), original.BaselineImageIDs...)

	scrubbed := ScrubRecord(original, testScrubSalt)

	assert.Equal(t, "img:1700000000000000000:!redcb51e59fc4a98c", scrubbed.ImageID)
	assert.Equal(t, "dir:!ra559e219bed4301b", scrubbed.DirectoryID)
	assert.Equal(t, []string{"img:1700000000000000001:!r2a4072b1ba233a5a"}, scrubbed.BaselineImageIDs)
	assert.Equal(t, original.SessionID, scrubbed.SessionID)
	assert.Equal(t, original.Round, scrubbed.Round)
	assert.Equal(t, original.Action, scrubbed.Action)
	assert.Equal(t, original.CandidateCID, scrubbed.CandidateCID)
	assert.Equal(t, original.BaselineCIDs, scrubbed.BaselineCIDs)
	assert.Equal(t, original.Fingerprint, scrubbed.Fingerprint)
	assert.Equal(t, imageID, original.ImageID)
	assert.Equal(t, originalBaseline, original.BaselineImageIDs)
}

func TestScrubRecordScrubsLegacyUnmarkedIDs(t *testing.T) {
	original := Record{
		ImageID:     "img:1700000000000000000:subdir/风景/a.png",
		DirectoryID: "dir:subdir/风景",
		BaselineImageIDs: []string{
			"img:1700000000000000001:subdir/风景/b.png",
		},
	}

	scrubbed := ScrubRecord(original, testScrubSalt)

	assert.Equal(t, "img:1700000000000000000:!redcb51e59fc4a98c", scrubbed.ImageID)
	assert.Equal(t, "dir:!ra559e219bed4301b", scrubbed.DirectoryID)
	require.Len(t, scrubbed.BaselineImageIDs, 1)
	assert.Regexp(t, `^img:1700000000000000001:!r[0-9a-f]{16}$`, scrubbed.BaselineImageIDs[0])
	assert.NotContains(t, scrubbed.ImageID, "subdir/风景/a.png")
	assert.NotContains(t, scrubbed.DirectoryID, "subdir/风景")
}

func TestScrubRecordScrubsLegacyRootDirectory(t *testing.T) {
	scrubbed := ScrubRecord(Record{DirectoryID: "dir:."}, testScrubSalt)
	assert.Regexp(t, `^dir:!r[0-9a-f]{16}$`, scrubbed.DirectoryID)
}

func TestScrubRecordRealDomainIDWithEarliestClosingConflict(t *testing.T) {
	// scrubmarker.Wrap 不为载荷中已有闭合序列加转义；真实领域 ID 也可能出现此形态。
	original := Record{DirectoryID: "dir:" + scrubmarker.Wrap("f00186")}

	scrubbed := ScrubRecord(original, testScrubSalt)

	want := "dir:!r" + scrubmarker.Pseudonymize("f00186", testScrubSalt) // 独立覆盖载荷自带闭合序列的完整恢复
	assert.Equal(t, want, scrubbed.DirectoryID)
	assert.Regexp(t, `^dir:!r[0-9a-f]{16}$`, scrubbed.DirectoryID)
}

func TestScrubRecordIsIdempotent(t *testing.T) {
	original := Record{
		ImageID:          "img:1700000000000000000:" + scrubmarker.Wrap("subdir/a.png"),
		DirectoryID:      "dir:" + scrubmarker.Wrap("subdir"),
		BaselineImageIDs: []string{"img:1700000000000000001:" + scrubmarker.Wrap("subdir/b.png")},
	}

	scrubbed := ScrubRecord(original, testScrubSalt)
	scrubbedAgain := ScrubRecord(scrubbed, testScrubSalt)

	assert.Equal(t, scrubbed, scrubbedAgain)
}

func TestScrubRecordSaltChangesPseudonyms(t *testing.T) {
	original := Record{DirectoryID: "dir:" + scrubmarker.Wrap("subdir/风景")}

	first := ScrubRecord(original, testScrubSalt)
	second := ScrubRecord(original, "ffeeddccbbaa99887766554433221100")

	assert.NotEqual(t, first.DirectoryID, second.DirectoryID)
}

func TestSaltPathIsSiblingWithArchiveNameSuffix(t *testing.T) {
	archiveRoot := filepath.Join("data", "training-samples-v2")
	assert.Equal(t, filepath.Join("data", "training-samples-v2.salt"), SaltPath(archiveRoot))
}
