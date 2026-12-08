package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	domdirectory "main/internal/domain/directory"
	domimage "main/internal/domain/image"
	"main/internal/domain/relpath"
	"main/internal/infrastructure/samplearchive"
	"main/internal/scalar"
	"main/internal/shared"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var scrubbedImageIDPattern = regexp.MustCompile(`^img:[0-9]+:!r[0-9a-f]{16}$`)
var scrubbedDirectoryIDPattern = regexp.MustCompile(`^dir:!r[0-9a-f]{16}$`)

func TestMigrateScrubsOnlyTargetedFieldsAndPreservesBackupAndCAS(t *testing.T) {
	dataRoot := t.TempDir()
	archiveRoot, samplePath := createMigrationArchive(t, dataRoot)
	record := realMigrationRecord(t, dataRoot)
	original, err := json.Marshal(record)
	require.NoError(t, err)
	originalRaw := append(original, '\n')
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

	casPath := filepath.Join(archiveRoot, "cas", "shard", "B-image.data")
	require.NoError(t, os.MkdirAll(filepath.Dir(casPath), 0o755))
	casContent := []byte{0, 1, 2, 3, 255}
	require.NoError(t, os.WriteFile(casPath, casContent, 0o644))
	casModTime := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	require.NoError(t, os.Chtimes(casPath, casModTime, casModTime))
	casInfoBefore, err := os.Stat(casPath)
	require.NoError(t, err)
	casModTimeBefore := casInfoBefore.ModTime()

	records, fields, err := migrate(dataRoot, false)
	require.NoError(t, err)
	assert.Equal(t, 1, records)
	assert.Equal(t, 3, fields)

	scrubbedRaw, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	scrubbedContent := string(scrubbedRaw)
	assert.NotContains(t, scrubbedContent, "主题/风景")

	var originalFields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(originalRaw, &originalFields))
	var scrubbedFields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(scrubbedRaw, &scrubbedFields))

	targeted := map[string]bool{
		"imageId":          true,
		"directoryId":      true,
		"baselineImageIds": true,
	}
	for name, originalValue := range originalFields {
		if targeted[name] {
			continue
		}
		assert.JSONEq(t, string(originalValue), string(scrubbedFields[name]), "字段 %s 不应改变", name)
	}

	var scrubbedImageID string
	require.NoError(t, json.Unmarshal(scrubbedFields["imageId"], &scrubbedImageID))
	assert.Regexp(t, scrubbedImageIDPattern, scrubbedImageID)
	var scrubbedDirectoryID string
	require.NoError(t, json.Unmarshal(scrubbedFields["directoryId"], &scrubbedDirectoryID))
	assert.Regexp(t, scrubbedDirectoryIDPattern, scrubbedDirectoryID)
	var baselineImageIDs []string
	require.NoError(t, json.Unmarshal(scrubbedFields["baselineImageIds"], &baselineImageIDs))
	require.Len(t, baselineImageIDs, 1)
	assert.Regexp(t, scrubbedImageIDPattern, baselineImageIDs[0])

	backupPath := samplePath + ".bak"
	backupRaw, err := os.ReadFile(backupPath)
	require.NoError(t, err)
	assert.Equal(t, originalRaw, backupRaw)

	_, err = samplearchive.ReadRecords(archiveRoot)
	require.NoError(t, err)

	casAfter, err := os.ReadFile(casPath)
	require.NoError(t, err)
	assert.Equal(t, casContent, casAfter)
	casInfo, err := os.Stat(casPath)
	require.NoError(t, err)
	assert.True(t, casModTimeBefore.Equal(casInfo.ModTime()), "CAS 修改时间不应改变：want %s got %s", casModTimeBefore, casInfo.ModTime())

	saltRaw, err := os.ReadFile(samplearchive.SaltPath(archiveRoot))
	require.NoError(t, err)
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]+$`), string(saltRaw))
}

func TestMigrateIsIdempotentAndDoesNotReplaceBackupOnSecondRun(t *testing.T) {
	dataRoot := t.TempDir()
	_, samplePath := createMigrationArchive(t, dataRoot)
	record := realMigrationRecord(t, dataRoot)
	original, err := json.Marshal(record)
	require.NoError(t, err)
	originalRaw := append(original, '\n')
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

	records, fields, err := migrate(dataRoot, false)
	require.NoError(t, err)
	assert.Equal(t, 1, records)
	assert.Equal(t, 3, fields)

	scrubbedRaw, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	backupPath := samplePath + ".bak"
	backupInfo, err := os.Stat(backupPath)
	require.NoError(t, err)
	backupModTime := backupInfo.ModTime()

	records, fields, err = migrate(dataRoot, false)
	require.NoError(t, err)
	assert.Equal(t, 0, records)
	assert.Equal(t, 0, fields)

	scrubbedAfterSecondRun, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	assert.Equal(t, scrubbedRaw, scrubbedAfterSecondRun)
	backupRaw, err := os.ReadFile(backupPath)
	require.NoError(t, err)
	assert.Equal(t, originalRaw, backupRaw)
	backupInfoAfterSecondRun, err := os.Stat(backupPath)
	require.NoError(t, err)
	assert.True(t, backupModTime.Equal(backupInfoAfterSecondRun.ModTime()))

	entries, err := os.ReadDir(filepath.Dir(samplePath))
	require.NoError(t, err)
	backups := 0
	for _, entry := range entries {
		if entry.Name() == "samples.jsonl.bak" {
			backups++
		}
	}
	assert.Equal(t, 1, backups)
}

func TestMigrateDoesNotOverwriteExistingBackup(t *testing.T) {
	dataRoot := t.TempDir()
	_, samplePath := createMigrationArchive(t, dataRoot)
	record := realMigrationRecord(t, dataRoot)
	original, err := json.Marshal(record)
	require.NoError(t, err)
	originalRaw := append(original, '\n')
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))
	backupPath := samplePath + ".bak"
	existingBackup := []byte("existing backup\n")
	require.NoError(t, os.WriteFile(backupPath, existingBackup, 0o644))

	_, _, err = migrate(dataRoot, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), backupPath)

	sampleAfter, readErr := os.ReadFile(samplePath)
	require.NoError(t, readErr)
	assert.Equal(t, originalRaw, sampleAfter)
	backupAfter, readErr := os.ReadFile(backupPath)
	require.NoError(t, readErr)
	assert.Equal(t, existingBackup, backupAfter)
}

func TestMigrateWhatIfWritesNothingAndReportsRecordsAndFields(t *testing.T) {
	dataRoot := t.TempDir()
	archiveRoot, samplePath := createMigrationArchive(t, dataRoot)
	record := realMigrationRecord(t, dataRoot)
	original, err := json.Marshal(record)
	require.NoError(t, err)
	originalRaw := append(original, '\n')
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

	casPath := filepath.Join(archiveRoot, "cas", "B-image.data")
	require.NoError(t, os.MkdirAll(filepath.Dir(casPath), 0o755))
	require.NoError(t, os.WriteFile(casPath, []byte("cas"), 0o644))

	originalInfo, err := os.Stat(samplePath)
	require.NoError(t, err)
	originalModTime := originalInfo.ModTime()

	records, fields, err := migrate(dataRoot, true)
	require.NoError(t, err)
	assert.Equal(t, 1, records)
	assert.Equal(t, 3, fields)

	sampleAfter, err := os.ReadFile(samplePath)
	require.NoError(t, err)
	assert.Equal(t, originalRaw, sampleAfter)
	infoAfter, err := os.Stat(samplePath)
	require.NoError(t, err)
	assert.True(t, originalModTime.Equal(infoAfter.ModTime()))
	assert.NoFileExists(t, samplePath+".bak")
	assert.NoFileExists(t, samplearchive.SaltPath(archiveRoot))

	casAfter, err := os.ReadFile(casPath)
	require.NoError(t, err)
	assert.Equal(t, []byte("cas"), casAfter)

	entries, err := os.ReadDir(archiveRoot)
	require.NoError(t, err)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), ".migrate-", "WhatIf 不应创建临时文件")
	}
}

func TestMigrateRejectsInvalidRecordWithLineNumberAndLeavesOriginalUnchanged(t *testing.T) {
	dataRoot := t.TempDir()
	_, samplePath := createMigrationArchive(t, dataRoot)
	record := realMigrationRecord(t, dataRoot)
	validLine, err := json.Marshal(record)
	require.NoError(t, err)
	originalRaw := append(validLine, '\n')
	originalRaw = append(originalRaw, []byte("{not-json}\n")...)
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

	_, _, err = migrate(dataRoot, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "line 2")
	assert.Contains(t, err.Error(), samplePath) // 错误应指明归档文件；行号定位具体记录

	sampleAfter, readErr := os.ReadFile(samplePath)
	require.NoError(t, readErr)
	assert.Equal(t, originalRaw, sampleAfter)
	assert.NoFileExists(t, samplePath+".bak")

	entries, readErr := os.ReadDir(filepath.Dir(samplePath))
	require.NoError(t, readErr)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), ".migrate-")
	}
}

func TestMigrateScrubsLegacyUnmarkedIDs(t *testing.T) {
	dataRoot := t.TempDir()
	archiveRoot, samplePath := createMigrationArchive(t, dataRoot)
	record := realMigrationRecord(t, dataRoot)
	record.ImageID = "img:1:a"
	record.DirectoryID = "dir:topic"
	record.BaselineImageIDs = []string{"img:2:b"}
	originalRaw, err := json.Marshal(record)
	require.NoError(t, err)
	originalRaw = append(originalRaw, '\n')
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

	records, fields, err := migrate(dataRoot, false)
	require.NoError(t, err)
	assert.Equal(t, 1, records)
	assert.Equal(t, 3, fields)

	sampleAfter, readErr := os.ReadFile(samplePath)
	require.NoError(t, readErr)
	assert.NotContains(t, string(sampleAfter), "img:1:a")
	assert.NotContains(t, string(sampleAfter), "dir:topic")
	assert.NotContains(t, string(sampleAfter), "img:2:b")
	assert.FileExists(t, samplePath+".bak")

	scrubbedRecords, readErr := samplearchive.ReadRecords(archiveRoot)
	require.NoError(t, readErr)
	require.Len(t, scrubbedRecords, 1)
	assert.Regexp(t, scrubbedImageIDPattern, scrubbedRecords[0].ImageID)
	assert.Regexp(t, scrubbedDirectoryIDPattern, scrubbedRecords[0].DirectoryID)
	require.Len(t, scrubbedRecords[0].BaselineImageIDs, 1)
	assert.Regexp(t, scrubbedImageIDPattern, scrubbedRecords[0].BaselineImageIDs[0])
}

func TestMigrateRejectsDuplicateKeys(t *testing.T) {
	dataRoot := t.TempDir()
	_, samplePath := createMigrationArchive(t, dataRoot)

	record := realMigrationRecord(t, dataRoot)
	firstImageID := record.ImageID
	record.ImageID = "img:1:unmarked"
	body, err := json.Marshal(record)
	require.NoError(t, err)
	firstImageIDJSON, err := json.Marshal(firstImageID)
	require.NoError(t, err)
	originalRaw := []byte(`{"imageId":` + string(firstImageIDJSON) + `,` + string(body[1:]) + "\n")
	require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

	_, _, err = migrate(dataRoot, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "line 1")
	assert.Contains(t, err.Error(), `duplicate field "imageId"`)
	sampleAfter, readErr := os.ReadFile(samplePath)
	require.NoError(t, readErr)
	assert.Equal(t, originalRaw, sampleAfter)
	assert.NoFileExists(t, samplePath+".bak")
}

func TestMigrateRejectsBaselineLengthMismatch(t *testing.T) {
	for name, mutate := range map[string]func(*samplearchive.Record){
		"extra baseline image": func(record *samplearchive.Record) {
			record.BaselineImageIDs = append(record.BaselineImageIDs, record.ImageID)
		},
		"extra baseline CID": func(record *samplearchive.Record) { record.BaselineCIDs = append(record.BaselineCIDs, "B-extra") },
	} {
		t.Run(name, func(t *testing.T) {
			dataRoot := t.TempDir()
			_, samplePath := createMigrationArchive(t, dataRoot)
			record := realMigrationRecord(t, dataRoot)
			mutate(&record)
			originalRaw, err := json.Marshal(record)
			require.NoError(t, err)
			originalRaw = append(originalRaw, '\n')
			require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

			_, _, err = migrate(dataRoot, true)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "line 1")
			sampleAfter, readErr := os.ReadFile(samplePath)
			require.NoError(t, readErr)
			assert.Equal(t, originalRaw, sampleAfter)
		})
	}
}

func TestMigrateRejectsFormatNotMatchingV2(t *testing.T) {
	for name, content := range map[string]string{
		"legacy thumbnail":              `{"thumbnailCid":"B-old","candidateCid":"B-new","imageId":"img","directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","baselineCids":[],"baselineImageIds":[]}`,
		"missing candidate":             `{"imageId":"img","directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","baselineCids":[],"baselineImageIds":[]}`,
		"unknown field":                 `{"imageId":"img","directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","candidateCid":"B","baselineCids":[],"baselineImageIds":[],"rating":1}`,
		"wrong baseline":                `{"imageId":"img","directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","candidateCid":"B","baselineCids":[],"baselineImageIds":[1]}`,
		"null baselineCids element":     `{"imageId":"img","directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","candidateCid":"B","baselineCids":[null],"baselineImageIds":[]}`,
		"null baselineImageIds element": `{"imageId":"img","directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","candidateCid":"B","baselineCids":[],"baselineImageIds":[null]}`,
		"wrong imageId type":            `{"imageId":1,"directoryId":"dir","sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","candidateCid":"B","baselineCids":[],"baselineImageIds":[]}`,
		"wrong directoryId type":        `{"imageId":"img","directoryId":1,"sessionId":"s","round":0,"action":"KEEP","timestamp":"2026-11-18T03:00:00Z","candidateCid":"B","baselineCids":[],"baselineImageIds":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			dataRoot := t.TempDir()
			_, samplePath := createMigrationArchive(t, dataRoot)
			originalRaw := []byte(content + "\n")
			require.NoError(t, os.WriteFile(samplePath, originalRaw, 0o644))

			_, _, err := migrate(dataRoot, true)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "line 1")
			sampleAfter, readErr := os.ReadFile(samplePath)
			require.NoError(t, readErr)
			assert.Equal(t, originalRaw, sampleAfter)
			assert.NoFileExists(t, samplePath+".bak")
		})
	}
}

func TestDefaultDataRootUsesImageFunnelDataDir(t *testing.T) {
	dataRoot := t.TempDir()
	t.Setenv("IMAGE_FUNNEL_DATA_DIR", dataRoot)
	assert.Equal(t, dataRoot, defaultDataRoot())
}

func createMigrationArchive(t *testing.T, dataRoot string) (archiveRoot, samplePath string) {
	t.Helper()
	archiveRoot = filepath.Join(dataRoot, "training-samples-v2")
	require.NoError(t, os.MkdirAll(archiveRoot, 0o755))
	samplePath = filepath.Join(archiveRoot, "samples.jsonl")
	return archiveRoot, samplePath
}

func realMigrationRecord(t *testing.T, dataRoot string) samplearchive.Record {
	t.Helper()

	dirRelPath, err := relpath.New(dataRoot, "主题/风景")
	require.NoError(t, err)
	directoryID := domdirectory.FromRepository(dirRelPath).ID().String()
	sourceRelPath, err := relpath.New(dataRoot, "主题/风景/a.png")
	require.NoError(t, err)
	imageID := domimage.FromRelPath("a.png", sourceRelPath, scalar.ToID(directoryID), 0, time.Unix(0, 1700000000000000123), nil, 0, 0).ID().String()
	baselineRelPath, err := relpath.New(dataRoot, "主题/风景/b.png")
	require.NoError(t, err)
	baselineImageID := domimage.FromRelPath("b.png", baselineRelPath, scalar.ToID(directoryID), 0, time.Unix(0, 1700000000000000456), nil, 0, 0).ID().String()

	return samplearchive.Record{
		ImageID:          imageID,
		DirectoryID:      directoryID,
		SessionID:        "random-session",
		Round:            4,
		Action:           shared.ImageActionKeep.String(),
		Timestamp:        time.Date(2026, 11, 18, 3, 0, 0, 123, time.UTC),
		CandidateCID:     "B-candidate",
		BaselineCIDs:     []string{"B-baseline"},
		BaselineImageIDs: []string{baselineImageID},
		Fingerprint:      "fingerprint",
	}
}
