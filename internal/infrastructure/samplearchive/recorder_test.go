package samplearchive_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	domdirectory "main/internal/domain/directory"
	domimage "main/internal/domain/image"
	"main/internal/domain/session"
	"main/internal/infrastructure/samplearchive"
	"main/internal/scalar"
	"main/internal/shared"
	"main/internal/testutil"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// fakeSampleImageGenerator 只验证 Recorder 传给端口的图像身份与写出的引用，不做图像计算。
type fakeSampleImageGenerator struct {
	candidateCID string
	baselineCIDs []string
	err          error
	gotCandidate session.SampleImage
	gotBaselines []session.SampleImage
}

func (f *fakeSampleImageGenerator) Generate(_ context.Context, candidate session.SampleImage, baselines []session.SampleImage) (string, []string, error) {
	f.gotCandidate = candidate
	f.gotBaselines = append([]session.SampleImage(nil), baselines...)
	return f.candidateCID, f.baselineCIDs, f.err
}

type fakePromptReader struct {
	data []byte
}

func (f *fakePromptReader) Prompt(string) []byte { return f.data }

func newTestRecorder(t *testing.T, generator samplearchive.SampleImageGenerator) (*samplearchive.Recorder, string) {
	t.Helper()
	dataRoot := t.TempDir()
	recorder, err := samplearchive.NewRecorder(dataRoot, dataRoot, generator, &fakePromptReader{data: []byte(`{"prompt":"hello"}`)}, "00112233445566778899aabbccddeeff", zap.NewNop())
	require.NoError(t, err)
	return recorder, dataRoot
}

func readRecordLines(t *testing.T, dataRoot string) []map[string]any {
	t.Helper()
	lines, err := os.ReadFile(filepath.Join(dataRoot, "samples.jsonl"))
	require.NoError(t, err)
	var records []map[string]any
	for _, line := range splitLines(string(lines)) {
		var record map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &record))
		records = append(records, record)
	}
	return records
}

func TestRecorder_Record_ScrubsIdentifiersBeforeWriting(t *testing.T) {
	generator := &fakeSampleImageGenerator{
		candidateCID: "B-candidate",
		baselineCIDs: []string{"B-baseline"},
	}
	recorder, dataRoot := newTestRecorder(t, generator)

	dirRelPath := testutil.Rel(t, "主题/风景")
	directoryID := domdirectory.FromRepository(dirRelPath).ID().String()
	sourceRelPath := testutil.Rel(t, "主题/风景/a.png")
	modTime := time.Date(2026, 11, 18, 3, 0, 0, 123, time.UTC)
	imageID := domimage.FromRelPath("a.png", sourceRelPath, scalar.ToID(directoryID), 0, modTime, nil, 0, 0).ID().String()
	baselineRelPath := testutil.Rel(t, "主题/风景/b.png")
	baselineImageID := domimage.FromRelPath("b.png", baselineRelPath, scalar.ToID(directoryID), 0, modTime, nil, 0, 0).ID().String()
	sessionID := scalar.NewID().String()
	timestamp := time.Date(2026, 11, 18, 3, 4, 5, 678, time.UTC)

	require.NoError(t, recorder.Record(context.Background(), &session.Sample{
		ImageID:       scalar.ToID(imageID),
		DirectoryID:   scalar.ToID(directoryID),
		SessionID:     scalar.ToID(sessionID),
		Round:         3,
		Action:        shared.ImageActionReject,
		Timestamp:     timestamp,
		SourceRelPath: sourceRelPath,
		Baselines:     []session.SampleImage{{ID: scalar.ToID(baselineImageID), RelPath: baselineRelPath}},
	}))

	raw, err := os.ReadFile(filepath.Join(dataRoot, "samples.jsonl"))
	require.NoError(t, err)
	rawContent := string(raw)
	assert.NotContains(t, rawContent, "主题/风景")
	assert.NotContains(t, rawContent, "a.png")
	assert.NotContains(t, rawContent, "b.png")

	records := readRecordLines(t, dataRoot)
	require.Len(t, records, 1)
	record := records[0]

	imageIDPattern := regexp.MustCompile(`^img:[0-9]+:!r[0-9a-f]{16}$`)
	directoryIDPattern := regexp.MustCompile(`^dir:!r[0-9a-f]{16}$`)
	scrubbedImageID, ok := record["imageId"].(string)
	require.True(t, ok)
	assert.Regexp(t, imageIDPattern, scrubbedImageID)
	assert.Contains(t, scrubbedImageID, fmt.Sprintf("img:%d:", modTime.UnixNano()))

	scrubbedDirectoryID, ok := record["directoryId"].(string)
	require.True(t, ok)
	assert.Regexp(t, directoryIDPattern, scrubbedDirectoryID)

	baselineImageIDs, ok := record["baselineImageIds"].([]any)
	require.True(t, ok)
	require.Len(t, baselineImageIDs, 1)
	scrubbedBaselineImageID, ok := baselineImageIDs[0].(string)
	require.True(t, ok)
	assert.Regexp(t, imageIDPattern, scrubbedBaselineImageID)

	assert.Equal(t, sessionID, record["sessionId"])
	assert.Equal(t, float64(3), record["round"])
	assert.Equal(t, "REJECT", record["action"])
	assert.Equal(t, timestamp.Format(time.RFC3339Nano), record["timestamp"])
	assert.Equal(t, "B-candidate", record["candidateCid"])
	assert.Equal(t, []any{"B-baseline"}, record["baselineCids"])
	assert.Equal(t, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", record["fingerprint"])
}

func TestRecorder_Record_AppendsRecordReferencingCandidateAndBaselineCIDs(t *testing.T) {
	generator := &fakeSampleImageGenerator{
		candidateCID: "B-candidate",
		baselineCIDs: []string{"B-baseline"},
	}
	recorder, dataRoot := newTestRecorder(t, generator)

	sample := &session.Sample{
		ImageID:       scalar.ToID("img-1"),
		DirectoryID:   scalar.ToID("dir-1"),
		SessionID:     scalar.ToID("session-1"),
		Round:         2,
		Action:        shared.ImageActionReject,
		Timestamp:     time.Date(2026, 11, 18, 3, 0, 0, 0, time.UTC),
		SourceRelPath: testutil.Rel(t, "source.png"),
		Baselines: []session.SampleImage{{
			ID:      scalar.ToID("base-1"),
			RelPath: testutil.Rel(t, "baseline.png"),
		}},
	}
	require.NoError(t, recorder.Record(context.Background(), sample))

	records := readRecordLines(t, dataRoot)
	require.Len(t, records, 1)
	assert.Equal(t, "img-1", records[0]["imageId"])
	assert.Equal(t, "dir-1", records[0]["directoryId"])
	assert.Equal(t, "session-1", records[0]["sessionId"])
	assert.Equal(t, float64(2), records[0]["round"])
	assert.Equal(t, "REJECT", records[0]["action"])
	assert.Equal(t, "B-candidate", records[0]["candidateCid"])
	assert.Equal(t, []any{"B-baseline"}, records[0]["baselineCids"])
	assert.Equal(t, []any{"base-1"}, records[0]["baselineImageIds"])
	// rating 仅作为 action 的 XMP 载体，不进入 v2 归档
	assert.NotContains(t, records[0], "rating")
	assert.NotContains(t, records[0], "thumbnailCid")
	// SHA256("hello")，由 pwsh 预先算出
	assert.Equal(t, "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", records[0]["fingerprint"])

	assert.Equal(t, scalar.ToID("img-1"), generator.gotCandidate.ID)
	assert.Equal(t, "source.png", generator.gotCandidate.RelPath.String())
	require.Len(t, generator.gotBaselines, 1)
	assert.Equal(t, scalar.ToID("base-1"), generator.gotBaselines[0].ID)
	assert.Equal(t, "baseline.png", generator.gotBaselines[0].RelPath.String())
}

func TestRecorder_Record_WithoutBaselines_WritesEmptyLists(t *testing.T) {
	generator := &fakeSampleImageGenerator{candidateCID: "B-candidate"}
	recorder, dataRoot := newTestRecorder(t, generator)

	require.NoError(t, recorder.Record(context.Background(), &session.Sample{
		ImageID:       scalar.ToID("img-1"),
		Action:        shared.ImageActionReject,
		SourceRelPath: testutil.Rel(t, "source.png"),
	}))

	records := readRecordLines(t, dataRoot)
	require.Len(t, records, 1)
	assert.Equal(t, []any{}, records[0]["baselineCids"])
	assert.Equal(t, []any{}, records[0]["baselineImageIds"])
	assert.Empty(t, generator.gotBaselines)
}

func TestRecorder_Record_AppendsOneRecordPerSample(t *testing.T) {
	generator := &fakeSampleImageGenerator{candidateCID: "B-candidate", baselineCIDs: []string{"B-base"}}
	recorder, dataRoot := newTestRecorder(t, generator)

	for i := range 2 {
		require.NoError(t, recorder.Record(context.Background(), &session.Sample{
			ImageID:       scalar.ToID("img-1"),
			Action:        shared.ImageActionKeep,
			Round:         i,
			SourceRelPath: testutil.Rel(t, "source.png"),
			Baselines:     []session.SampleImage{{ID: scalar.ToID("base-1"), RelPath: testutil.Rel(t, "baseline.png")}},
		}))
	}

	assert.Len(t, readRecordLines(t, dataRoot), 2)
}

func TestLoadOrCreateSaltIsStableRandomHexOutsideArchive(t *testing.T) {
	archiveRoot := t.TempDir()
	firstSalt, err := samplearchive.LoadOrCreateSalt(archiveRoot)
	require.NoError(t, err)

	saltPath := samplearchive.SaltPath(archiveRoot)
	assert.Equal(t, filepath.Join(filepath.Dir(archiveRoot), filepath.Base(archiveRoot)+".salt"), saltPath)
	assert.NotEqual(t, archiveRoot, filepath.Dir(saltPath))
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]+$`), firstSalt)
	assert.NotEmpty(t, firstSalt)

	if runtime.GOOS != "windows" {
		info, err := os.Stat(saltPath)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	secondSalt, err := samplearchive.LoadOrCreateSalt(archiveRoot)
	require.NoError(t, err)
	assert.Equal(t, firstSalt, secondSalt)
	saltOnDisk, err := os.ReadFile(saltPath)
	require.NoError(t, err)
	assert.Equal(t, []byte(firstSalt), saltOnDisk)
}

func TestLoadOrCreateSaltEnsuresPermissions(t *testing.T) {
	archiveRoot := t.TempDir()
	saltPath := samplearchive.SaltPath(archiveRoot)
	require.NoError(t, os.WriteFile(saltPath, []byte("00112233445566778899aabbccddeeff"), 0o644))
	require.NoError(t, os.Chmod(saltPath, 0o644))

	_, err := samplearchive.LoadOrCreateSalt(archiveRoot)
	require.NoError(t, err)

	if runtime.GOOS != "windows" {
		info, err := os.Stat(saltPath)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
}

func TestLoadOrCreateSaltRejectsInvalidHexWithSaltPath(t *testing.T) {
	archiveRoot := t.TempDir()
	saltPath := samplearchive.SaltPath(archiveRoot)
	require.NoError(t, os.WriteFile(saltPath, []byte("not-hex"), 0o600))

	_, err := samplearchive.LoadOrCreateSalt(archiveRoot)
	require.Error(t, err)
	assert.Contains(t, err.Error(), saltPath)
}

func TestLoadOrCreateSaltUnavailableFailsWithSaltPath(t *testing.T) {
	archiveRoot := t.TempDir()
	saltPath := samplearchive.SaltPath(archiveRoot)
	require.NoError(t, os.Mkdir(saltPath, 0o755))

	_, err := samplearchive.LoadOrCreateSalt(archiveRoot)
	require.Error(t, err)
	assert.Contains(t, err.Error(), saltPath)
}

func TestRecorder_Record_GeneratorErrorPropagatesWithoutAppending(t *testing.T) {
	recorder, dataRoot := newTestRecorder(t, &fakeSampleImageGenerator{err: errors.New("magick failed")})

	err := recorder.Record(context.Background(), &session.Sample{ImageID: scalar.ToID("img-1")})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "magick failed")
	_, statErr := os.Stat(filepath.Join(dataRoot, "samples.jsonl"))
	assert.True(t, os.IsNotExist(statErr))
}

func TestRecorder_Record_LogsStageDurations(t *testing.T) {
	core, logs := observer.New(zap.DebugLevel)
	dataRoot := t.TempDir()
	recorder, err := samplearchive.NewRecorder(dataRoot, dataRoot,
		&fakeSampleImageGenerator{candidateCID: "B-candidate"},
		&fakePromptReader{}, "00112233445566778899aabbccddeeff", zap.New(core),
	)
	require.NoError(t, err)

	require.NoError(t, recorder.Record(context.Background(), &session.Sample{
		ImageID:       scalar.ToID("img-1"),
		Action:        shared.ImageActionKeep,
		SourceRelPath: testutil.Rel(t, "source.png"),
	}))

	for _, msg := range []string{
		"did generate sample images",
		"did read prompt and compute fingerprint",
		"did append training sample log",
		"did record training sample in archive",
	} {
		entries := logs.FilterMessage(msg).All()
		require.Len(t, entries, 1, "缺少阶段日志 %s", msg)
		assert.Contains(t, entries[0].ContextMap(), "duration", "阶段日志 %s 应带 duration 字段", msg)
	}
}

func splitLines(content string) []string {
	var lines []string
	start := 0
	for i, r := range content {
		if r == '\n' {
			lines = append(lines, content[start:i])
			start = i + 1
		}
	}
	return lines
}
