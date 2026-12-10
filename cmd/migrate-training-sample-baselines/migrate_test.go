package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"main/internal/infrastructure/samplearchive"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testArchiveEntry(t *testing.T, sessionID, imageID string, round int, timestamp time.Time, baselines ...string) archiveEntry {
	t.Helper()
	baselineCIDs := make([]string, len(baselines))
	for i, baseline := range baselines {
		baselineCIDs[i] = "B-cid-" + baseline
	}
	record := samplearchive.Record{
		ImageID:          imageID,
		DirectoryID:      "dir:test",
		SessionID:        sessionID,
		Round:            round,
		Action:           "KEEP",
		Timestamp:        timestamp,
		CandidateCID:     "B-cid-" + imageID,
		BaselineCIDs:     baselineCIDs,
		BaselineImageIDs: append([]string{}, baselines...),
	}
	line, err := json.Marshal(record)
	require.NoError(t, err)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(line, &raw))
	return archiveEntry{record: record, raw: raw, line: line}
}

func TestPlanBaselineRemovalsKeepsSameRoundAndFutureCandidates(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []archiveEntry{
		testArchiveEntry(t, "s1", "A", 0, base.Add(0*time.Minute)),
		testArchiveEntry(t, "s1", "B", 0, base.Add(1*time.Minute), "A"),
		testArchiveEntry(t, "s1", "C", 0, base.Add(2*time.Minute), "A", "B"),
		testArchiveEntry(t, "s1", "A", 1, base.Add(3*time.Minute)),
		testArchiveEntry(t, "s1", "D", 1, base.Add(4*time.Minute), "B"),
		testArchiveEntry(t, "s1", "E", 1, base.Add(5*time.Minute), "A"),
	}

	removals := planBaselineRemovals(entries)

	assert.Empty(t, removals[0])
	assert.Empty(t, removals[1], "同轮出现过的基线应保留")
	assert.Empty(t, removals[2], "同轮出现过的基线应保留")
	assert.Empty(t, removals[3])
	assert.Equal(t, []int{0}, removals[4], "只在更早轮次出现过的基线应移除")
	assert.Empty(t, removals[5], "同轮出现过的基线应保留")
}

func TestPlanBaselineRemovalsUsesFutureCandidates(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []archiveEntry{
		testArchiveEntry(t, "s1", "A", 0, base.Add(0*time.Minute)),
		testArchiveEntry(t, "s1", "B", 1, base.Add(1*time.Minute), "A"),
		testArchiveEntry(t, "s1", "A", 2, base.Add(2*time.Minute)),
	}

	removals := planBaselineRemovals(entries)

	assert.Empty(t, removals[1], "之后还会作为候选出现的基线应保留")
}

func TestPlanBaselineRemovalsIsPerSession(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []archiveEntry{
		testArchiveEntry(t, "s2", "R", 0, base.Add(0*time.Minute), "A"),
		testArchiveEntry(t, "s1", "A", 0, base.Add(1*time.Minute)),
	}

	removals := planBaselineRemovals(entries)

	assert.Equal(t, []int{0}, removals[0], "另一个会话里的候选不算当前会话的未来候选")
}

func TestPlanBaselineRemovalsSortsByTimestampNotFileOrder(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []archiveEntry{
		// 文件顺序里后面的记录先出现，但时间戳更晚
		testArchiveEntry(t, "s1", "B", 2, base.Add(2*time.Minute), "A"),
		testArchiveEntry(t, "s1", "A", 0, base.Add(0*time.Minute)),
	}

	removals := planBaselineRemovals(entries)

	assert.Equal(t, []int{0}, removals[0], "按时间排序后 A 在过去，不属于未来候选；若按文件顺序会被误判为未来候选")
}

func TestPlanBaselineRemovalsRemovesBaselineWithoutCandidateRecord(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	entries := []archiveEntry{
		testArchiveEntry(t, "s1", "A", 0, base, "unknown"),
	}

	removals := planBaselineRemovals(entries)

	assert.Equal(t, []int{0}, removals[0])
}

func writeTestArchive(t *testing.T, dataRoot string, records []samplearchive.Record) string {
	t.Helper()
	archiveRoot := filepath.Join(dataRoot, "training-samples-v2")
	require.NoError(t, os.MkdirAll(archiveRoot, 0o755))
	samplePath := filepath.Join(archiveRoot, "samples.jsonl")
	var content []byte
	for _, record := range records {
		line, err := json.Marshal(record)
		require.NoError(t, err)
		content = append(content, line...)
		content = append(content, '\n')
	}
	require.NoError(t, os.WriteFile(samplePath, content, 0o644))
	return samplePath
}

func testRecord(imageID string, round int, timestamp time.Time, baselines ...string) samplearchive.Record {
	baselineCIDs := make([]string, len(baselines))
	for i, baseline := range baselines {
		baselineCIDs[i] = "B-cid-" + baseline
	}
	return samplearchive.Record{
		ImageID:          imageID,
		DirectoryID:      "dir:test",
		SessionID:        "session-1",
		Round:            round,
		Action:           "KEEP",
		Timestamp:        timestamp,
		CandidateCID:     "B-cid-" + imageID,
		BaselineCIDs:     baselineCIDs,
		BaselineImageIDs: append([]string{}, baselines...),
		Fingerprint:      "fingerprint-" + imageID,
	}
}

func TestMigrateRewritesBothBaselineArraysAndKeepsBackup(t *testing.T) {
	dataRoot := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	records := []samplearchive.Record{
		testRecord("P", 0, base),
		testRecord("Q", 1, base.Add(time.Minute), "P"),
	}
	samplePath := writeTestArchive(t, dataRoot, records)
	original, err := os.ReadFile(samplePath)
	require.NoError(t, err)

	result, err := migrate(dataRoot, true)
	require.NoError(t, err)
	assert.Equal(t, migrationResult{recordsChanged: 1, baselinesRemoved: 1}, result)

	backup, err := os.ReadFile(samplePath + ".bak")
	require.NoError(t, err)
	assert.Equal(t, original, backup)

	migrated, err := readArchive(samplePath)
	require.NoError(t, err)
	require.Len(t, migrated, 2)
	assert.Empty(t, migrated[1].record.BaselineImageIDs)
	assert.Empty(t, migrated[1].record.BaselineCIDs)
	assert.Equal(t, "fingerprint-Q", migrated[1].record.Fingerprint, "其余字段应保持原值")

	// 幂等：再次运行无改动，也不会因已存在 .bak 而失败
	second, err := migrate(dataRoot, true)
	require.NoError(t, err)
	assert.Equal(t, migrationResult{}, second)
}

func TestMigrateWhatIfDoesNotWrite(t *testing.T) {
	dataRoot := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	samplePath := writeTestArchive(t, dataRoot, []samplearchive.Record{
		testRecord("P", 0, base),
		testRecord("Q", 1, base.Add(time.Minute), "P"),
	})
	original, err := os.ReadFile(samplePath)
	require.NoError(t, err)

	result, err := migrate(dataRoot, false)
	require.NoError(t, err)
	assert.Equal(t, migrationResult{recordsChanged: 1, baselinesRemoved: 1}, result)

	after, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	assert.Equal(t, original, after)
	assert.NoFileExists(t, samplePath+".bak")
}

func TestMigrateFailsWhenBackupExists(t *testing.T) {
	dataRoot := t.TempDir()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	samplePath := writeTestArchive(t, dataRoot, []samplearchive.Record{
		testRecord("P", 0, base),
		testRecord("Q", 1, base.Add(time.Minute), "P"),
	})
	original, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(samplePath+".bak", []byte("existing"), 0o644))

	_, err = migrate(dataRoot, true)
	require.Error(t, err)

	after, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	assert.Equal(t, original, after)
}

func TestMigrateFailsOnMalformedRecordWithoutChangingArchive(t *testing.T) {
	dataRoot := t.TempDir()
	archiveRoot := filepath.Join(dataRoot, "training-samples-v2")
	require.NoError(t, os.MkdirAll(archiveRoot, 0o755))
	samplePath := filepath.Join(archiveRoot, "samples.jsonl")
	original := []byte("{\"imageId\":\"A\"}\n")
	require.NoError(t, os.WriteFile(samplePath, original, 0o644))

	_, err := migrate(dataRoot, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "line 1")

	after, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	assert.Equal(t, original, after)
	assert.NoFileExists(t, samplePath+".bak")
}
