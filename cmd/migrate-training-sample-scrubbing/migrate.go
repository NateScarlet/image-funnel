package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"main/internal/infrastructure/samplearchive"
	"main/internal/shared/appdir"
)

var allowedRecordFields = map[string]struct{}{
	"imageId":          {},
	"directoryId":      {},
	"sessionId":        {},
	"round":            {},
	"action":           {},
	"timestamp":        {},
	"candidateCid":     {},
	"baselineCids":     {},
	"baselineImageIds": {},
	"fingerprint":      {},
}

var requiredRecordFields = []string{
	"imageId",
	"directoryId",
	"sessionId",
	"round",
	"action",
	"timestamp",
	"candidateCid",
	"baselineCids",
	"baselineImageIds",
}

func migrate(dataRoot string, whatIf bool) (recordsChanged int, fieldsChanged int, err error) {
	archiveRoot := filepath.Join(dataRoot, "training-samples-v2")
	samplePath := filepath.Join(archiveRoot, "samples.jsonl")

	if whatIf {
		return migrateFile(samplePath, "", true)
	}

	salt, err := samplearchive.LoadOrCreateSalt(archiveRoot)
	if err != nil {
		return 0, 0, err
	}
	return migrateFile(samplePath, salt, false)
}

func migrateFile(samplePath, salt string, whatIf bool) (recordsChanged int, fieldsChanged int, err error) {
	file, err := os.Open(samplePath)
	if err != nil {
		return 0, 0, fmt.Errorf("open sample archive %s: %w", samplePath, err)
	}
	fileClosed := false
	defer func() {
		if !fileClosed {
			closeErr := file.Close()
			if closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close sample archive %s: %w", samplePath, closeErr))
			}
		}
	}()

	var temporary *os.File
	temporaryName := ""
	temporaryClosed := false
	if !whatIf {
		temporary, err = os.CreateTemp(filepath.Dir(samplePath), ".samples.jsonl.migrate-*.tmp")
		if err != nil {
			return 0, 0, fmt.Errorf("create temporary sample archive %s: %w", filepath.Dir(samplePath), err)
		}
		temporaryName = temporary.Name()
		defer func() {
			if temporaryName != "" {
				var closeErr error
				if !temporaryClosed {
					closeErr = temporary.Close()
				}
				removeErr := os.Remove(temporaryName)
				if errors.Is(removeErr, os.ErrNotExist) {
					removeErr = nil
				}
				err = errors.Join(err, closeErr, removeErr)
				temporaryName = ""
			}
		}()
	}

	reader := bufio.NewReader(file)
	lineNumber := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) == 0 && errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return 0, 0, fmt.Errorf("scan sample archive %s line %d: %w", samplePath, lineNumber+1, readErr)
		}
		lineNumber++

		content := trimLineEnding(line)
		if len(strings.TrimSpace(string(content))) == 0 {
			return 0, 0, lineError(samplePath, lineNumber, errors.New("empty line is not a v2 record"))
		}

		record, rawFields, err := decodeMigrationRecord(content)
		if err != nil {
			return 0, 0, lineError(samplePath, lineNumber, err)
		}

		scrubSalt := salt
		if whatIf {
			// 计数只需判断哪些标记区间会被替换；伪名化取值不影响变化集合。
			scrubSalt = ""
		}
		scrubbed := samplearchive.ScrubRecord(record, scrubSalt)
		changedFields := migrationChangedFields(record, scrubbed)
		if changedFields > 0 {
			recordsChanged++
			fieldsChanged += changedFields
		}

		if !whatIf {
			outputLine := content
			if changedFields > 0 {
				outputLine, err = renderScrubbedRecord(rawFields, scrubbed)
				if err != nil {
					return 0, 0, lineError(samplePath, lineNumber, err)
				}
			}
			if _, err := temporary.Write(append(outputLine, '\n')); err != nil {
				return 0, 0, fmt.Errorf("write temporary sample archive line %d: %w", lineNumber, err)
			}
		}

		if errors.Is(readErr, io.EOF) {
			break
		}
	}

	closeErr := file.Close()
	fileClosed = true
	if closeErr != nil {
		return 0, 0, fmt.Errorf("close sample archive %s: %w", samplePath, closeErr)
	}
	if whatIf || recordsChanged == 0 {
		return recordsChanged, fieldsChanged, nil
	}

	if err := temporary.Sync(); err != nil {
		return 0, 0, fmt.Errorf("sync temporary sample archive %s: %w", temporaryName, err)
	}
	if err := temporary.Close(); err != nil {
		temporaryClosed = true
		return 0, 0, fmt.Errorf("close temporary sample archive %s: %w", temporaryName, err)
	}
	temporaryClosed = true

	backupPath := samplePath + ".bak"
	if _, err := os.Lstat(backupPath); err == nil {
		return 0, 0, fmt.Errorf("backup sample archive %s already exists", backupPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, 0, fmt.Errorf("check backup sample archive %s: %w", backupPath, err)
	}

	if err := renameNoReplace(samplePath, backupPath); err != nil {
		return 0, 0, fmt.Errorf("backup sample archive %s to %s: %w", samplePath, backupPath, err)
	}
	if err := renameNoReplace(temporaryName, samplePath); err != nil {
		renameErr := fmt.Errorf("replace sample archive %s from %s: %w", samplePath, temporaryName, err)
		restoreErr := renameNoReplace(backupPath, samplePath)
		if restoreErr != nil {
			return 0, 0, errors.Join(renameErr, fmt.Errorf("restore original sample archive %s from %s: %w", samplePath, backupPath, restoreErr))
		}
		return 0, 0, renameErr
	}
	temporaryName = ""

	return recordsChanged, fieldsChanged, nil
}

func trimLineEnding(line []byte) []byte {
	line = bytes.TrimSuffix(line, []byte{'\n'})
	line = bytes.TrimSuffix(line, []byte{'\r'})
	return line
}

func lineError(samplePath string, lineNumber int, err error) error {
	return fmt.Errorf("%s: line %d: %w", samplePath, lineNumber, err)
}

func decodeMigrationRecord(content []byte) (samplearchive.Record, map[string]json.RawMessage, error) {
	if err := checkDuplicateJSONKeys(content); err != nil {
		return samplearchive.Record{}, nil, fmt.Errorf("decode JSON object: %w", err)
	}

	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(content, &rawFields); err != nil {
		return samplearchive.Record{}, nil, fmt.Errorf("decode JSON object: %w", err)
	}
	if rawFields == nil {
		return samplearchive.Record{}, nil, errors.New("record must be a JSON object")
	}

	for name := range rawFields {
		if _, ok := allowedRecordFields[name]; !ok {
			return samplearchive.Record{}, nil, fmt.Errorf("unknown field %q; legacy thumbnailCid or format not matching v2", name)
		}
	}
	for _, name := range requiredRecordFields {
		value, ok := rawFields[name]
		if !ok {
			return samplearchive.Record{}, nil, fmt.Errorf("missing required v2 field %q", name)
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return samplearchive.Record{}, nil, fmt.Errorf("field %q must not be null", name)
		}
	}
	if value, ok := rawFields["fingerprint"]; ok && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return samplearchive.Record{}, nil, errors.New("field \"fingerprint\" must not be null")
	}
	for _, name := range []string{"baselineCids", "baselineImageIds"} {
		containsNull, err := hasNullArrayElement(rawFields[name])
		if err != nil {
			return samplearchive.Record{}, nil, fmt.Errorf("decode field %q: %w", name, err)
		}
		if containsNull {
			return samplearchive.Record{}, nil, fmt.Errorf("field %q must not contain null elements", name)
		}
	}

	var record samplearchive.Record
	if err := json.Unmarshal(content, &record); err != nil {
		return samplearchive.Record{}, nil, fmt.Errorf("decode v2 record: %w", err)
	}
	if record.CandidateCID == "" {
		return samplearchive.Record{}, nil, errors.New("missing candidateCid")
	}
	if record.BaselineCIDs == nil {
		return samplearchive.Record{}, nil, errors.New("baselineCids must be an array")
	}
	if record.BaselineImageIDs == nil {
		return samplearchive.Record{}, nil, errors.New("baselineImageIds must be an array")
	}
	if len(record.BaselineCIDs) != len(record.BaselineImageIDs) {
		return samplearchive.Record{}, nil, fmt.Errorf("baselineCids and baselineImageIds lengths differ: %d != %d", len(record.BaselineCIDs), len(record.BaselineImageIDs))
	}
	return record, rawFields, nil
}

func checkDuplicateJSONKeys(content []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	return scanJSONDuplicateKeys(decoder)
}

func scanJSONDuplicateKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}

	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("object key must be string, got %T", keyToken)
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate field %q", key)
			}
			seen[key] = struct{}{}
			if err := scanJSONDuplicateKeys(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		for decoder.More() {
			if err := scanJSONDuplicateKeys(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	default:
		return nil
	}
}

func hasNullArrayElement(value json.RawMessage) (bool, error) {
	var elements []json.RawMessage
	if err := json.Unmarshal(value, &elements); err != nil {
		return false, err
	}
	for _, element := range elements {
		if bytes.Equal(bytes.TrimSpace(element), []byte("null")) {
			return true, nil
		}
	}
	return false, nil
}

func renderScrubbedRecord(rawFields map[string]json.RawMessage, scrubbed samplearchive.Record) ([]byte, error) {
	imageID, err := json.Marshal(scrubbed.ImageID)
	if err != nil {
		return nil, err
	}
	directoryID, err := json.Marshal(scrubbed.DirectoryID)
	if err != nil {
		return nil, err
	}
	baselineImageIDs, err := json.Marshal(scrubbed.BaselineImageIDs)
	if err != nil {
		return nil, err
	}

	rawFields["imageId"] = imageID
	rawFields["directoryId"] = directoryID
	rawFields["baselineImageIds"] = baselineImageIDs
	return json.Marshal(rawFields)
}

func migrationChangedFields(original, scrubbed samplearchive.Record) int {
	changed := 0
	if original.ImageID != scrubbed.ImageID {
		changed++
	}
	if original.DirectoryID != scrubbed.DirectoryID {
		changed++
	}
	if !slices.Equal(original.BaselineImageIDs, scrubbed.BaselineImageIDs) {
		changed++
	}
	return changed
}

func defaultDataRoot() string {
	dataRoot, err := appdir.Root()
	if err != nil {
		return appdir.RootFromUserConfigDir(".")
	}
	return dataRoot
}
