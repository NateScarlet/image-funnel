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
	"sort"

	"main/internal/infrastructure/samplearchive"
	"main/internal/util"
)

// migrationResult 汇总一次迁移的改动量。
type migrationResult struct {
	recordsChanged   int
	baselinesRemoved int
}

// archiveEntry 是一条归档记录及其原始 JSON 字段。
// 迁移只改 baseline 数组；其余字段保留原始 JSON 值（对象键顺序可能被 encoding/json 规范化），
// 避免时间戳等值被重新编码。
type archiveEntry struct {
	record samplearchive.Record
	raw    map[string]json.RawMessage
	line   []byte
}

// migrate 读取 <DataRoot>/training-samples-v2/samples.jsonl，按「只保留能证明属于当前筛选的基线」重写。
// apply 为 false 时只预演。运行前必须先停止 ImageFunnel 应用，避免与追加写入并发。
func migrate(dataRoot string, apply bool) (migrationResult, error) {
	samplePath := filepath.Join(dataRoot, "training-samples-v2", "samples.jsonl")

	entries, err := readArchive(samplePath)
	if err != nil {
		return migrationResult{}, err
	}

	removals := planBaselineRemovals(entries)

	var result migrationResult
	for i := range entries {
		if len(removals[i]) == 0 {
			continue
		}
		result.recordsChanged++
		result.baselinesRemoved += len(removals[i])
	}
	if !apply || result.recordsChanged == 0 {
		return result, nil
	}

	if err := rewriteArchive(samplePath, entries, removals); err != nil {
		return migrationResult{}, err
	}
	return result, nil
}

// readArchive 逐行读取并校验 v2 归档，保留原始行内容供写回。
func readArchive(samplePath string) (entries []archiveEntry, err error) {
	file, err := os.Open(samplePath)
	if err != nil {
		return nil, fmt.Errorf("open sample archive %s: %w", samplePath, err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close sample archive %s: %w", samplePath, closeErr))
		}
	}()

	reader := bufio.NewReader(file)
	lineNumber := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) == 0 && errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return nil, fmt.Errorf("scan sample archive %s line %d: %w", samplePath, lineNumber+1, readErr)
		}
		lineNumber++

		content := trimLineEnding(line)
		if len(bytes.TrimSpace(content)) == 0 {
			return nil, lineError(samplePath, lineNumber, errors.New("empty line is not a v2 record"))
		}
		entry, err := decodeEntry(content)
		if err != nil {
			return nil, lineError(samplePath, lineNumber, err)
		}
		entries = append(entries, entry)

		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return entries, nil
}

func decodeEntry(content []byte) (archiveEntry, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(content, &raw); err != nil {
		return archiveEntry{}, fmt.Errorf("decode JSON object: %w", err)
	}
	if raw == nil {
		return archiveEntry{}, errors.New("record must be a JSON object")
	}

	var record samplearchive.Record
	if err := json.Unmarshal(content, &record); err != nil {
		return archiveEntry{}, fmt.Errorf("decode v2 record: %w", err)
	}
	if record.CandidateCID == "" {
		return archiveEntry{}, errors.New("missing candidateCid")
	}
	if record.ImageID == "" {
		return archiveEntry{}, errors.New("missing imageId")
	}
	if record.SessionID == "" {
		return archiveEntry{}, errors.New("missing sessionId")
	}
	if record.Timestamp.IsZero() {
		return archiveEntry{}, errors.New("missing timestamp")
	}
	if record.BaselineCIDs == nil || record.BaselineImageIDs == nil {
		return archiveEntry{}, errors.New("baselineCids and baselineImageIds must be arrays")
	}
	if len(record.BaselineCIDs) != len(record.BaselineImageIDs) {
		return archiveEntry{}, fmt.Errorf(
			"baselineCids and baselineImageIds lengths differ: %d != %d",
			len(record.BaselineCIDs), len(record.BaselineImageIDs),
		)
	}
	return archiveEntry{record: record, raw: raw, line: content}, nil
}

// planBaselineRemovals 为每条记录算出要移除的 baseline 下标。
//
// 只保留能证明属于当前筛选的基线：
//   - 与记录在同一轮出现过：同一轮内筛选条件不变，图片必然在当前队列里；
//   - 或在记录之后的时间线中再次作为候选出现：旧筛选的保留图不会再被排队。
//
// 其余基线（包括归档中完全没有候选记录的）一律移除。
// 每张图可能在多个会话中重复出现，所以只在同一 sessionId 内计算。
func planBaselineRemovals(entries []archiveEntry) [][]int {
	bySession := make(map[string][]int)
	for i := range entries {
		sessionID := entries[i].record.SessionID
		bySession[sessionID] = append(bySession[sessionID], i)
	}

	removals := make([][]int, len(entries))
	for _, indices := range bySession {
		sort.SliceStable(indices, func(a, b int) bool {
			left := entries[indices[a]].record
			right := entries[indices[b]].record
			if !left.Timestamp.Equal(right.Timestamp) {
				return left.Timestamp.Before(right.Timestamp)
			}
			if left.Round != right.Round {
				return left.Round < right.Round
			}
			return indices[a] < indices[b]
		})

		// 同一轮的候选集合：用于判断基线是否与记录处于同一筛选上下文。
		roundCandidates := make(map[int]map[string]struct{})
		for _, index := range indices {
			record := entries[index].record
			set := roundCandidates[record.Round]
			if set == nil {
				set = make(map[string]struct{})
				roundCandidates[record.Round] = set
			}
			set[record.ImageID] = struct{}{}
		}

		// 逆序扫描：future 保存当前记录之后出现过的候选。
		future := make(map[string]struct{})
		for position := len(indices) - 1; position >= 0; position-- {
			index := indices[position]
			record := entries[index].record
			roundSet := roundCandidates[record.Round]
			for baselinePosition, baseline := range record.BaselineImageIDs {
				if _, ok := future[baseline]; ok {
					continue
				}
				if _, ok := roundSet[baseline]; ok {
					continue
				}
				removals[index] = append(removals[index], baselinePosition)
			}
			future[record.ImageID] = struct{}{}
		}
	}
	return removals
}

// rewriteArchive 把过滤后的记录写入同目录临时文件，成功后再备份并替换原文件。
// 替换前失败时原文件保持不变；替换失败会尝试把备份恢复回原路径。
func rewriteArchive(samplePath string, entries []archiveEntry, removals [][]int) (err error) {
	info, err := os.Stat(samplePath)
	if err != nil {
		return fmt.Errorf("stat sample archive %s: %w", samplePath, err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(samplePath), ".samples.jsonl.baselines-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary sample archive in %s: %w", filepath.Dir(samplePath), err)
	}
	temporaryName := temporary.Name()
	closed := false
	defer func() {
		if temporaryName == "" {
			return
		}
		var closeErr error
		if !closed {
			closeErr = temporary.Close()
		}
		removeErr := os.Remove(temporaryName)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		err = errors.Join(err, closeErr, removeErr)
	}()

	writer := bufio.NewWriter(temporary)
	for i := range entries {
		line := entries[i].line
		if len(removals[i]) > 0 {
			line, err = renderRecord(entries[i].raw, removals[i])
			if err != nil {
				return fmt.Errorf("render record at line %d: %w", i+1, err)
			}
		}
		if _, err := writer.Write(line); err != nil {
			return fmt.Errorf("write temporary sample archive line %d: %w", i+1, err)
		}
		if err := writer.WriteByte('\n'); err != nil {
			return fmt.Errorf("write temporary sample archive line %d: %w", i+1, err)
		}
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("flush temporary sample archive: %w", err)
	}
	// 临时文件默认 0600；落位前恢复原归档权限，避免迁移后文件权限收紧。
	if err := temporary.Chmod(info.Mode().Perm()); err != nil {
		return fmt.Errorf("chmod temporary sample archive %s: %w", temporaryName, err)
	}
	if err := temporary.Sync(); err != nil {
		return fmt.Errorf("sync temporary sample archive %s: %w", temporaryName, err)
	}
	if err := temporary.Close(); err != nil {
		closed = true
		return fmt.Errorf("close temporary sample archive %s: %w", temporaryName, err)
	}
	closed = true

	backupPath := samplePath + ".bak"
	if _, statErr := os.Lstat(backupPath); statErr == nil {
		return fmt.Errorf("backup sample archive %s already exists", backupPath)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("check backup sample archive %s: %w", backupPath, statErr)
	}

	if err := util.RenameNoReplace(samplePath, backupPath); err != nil {
		return fmt.Errorf("backup sample archive %s to %s: %w", samplePath, backupPath, err)
	}
	if err := util.RenameNoReplace(temporaryName, samplePath); err != nil {
		renameErr := fmt.Errorf("replace sample archive %s from %s: %w", samplePath, temporaryName, err)
		restoreErr := util.RenameNoReplace(backupPath, samplePath)
		if restoreErr != nil {
			return errors.Join(renameErr, fmt.Errorf("restore original sample archive %s from %s: %w", samplePath, backupPath, restoreErr))
		}
		return renameErr
	}
	temporaryName = ""
	return nil
}

// renderRecord 只重写 baseline 两个数组，其余字段保持原始 JSON 值。
func renderRecord(raw map[string]json.RawMessage, removed []int) ([]byte, error) {
	imageIDs, err := filterArray(raw["baselineImageIds"], removed)
	if err != nil {
		return nil, fmt.Errorf("decode baselineImageIds: %w", err)
	}
	cids, err := filterArray(raw["baselineCids"], removed)
	if err != nil {
		return nil, fmt.Errorf("decode baselineCids: %w", err)
	}
	raw["baselineImageIds"] = imageIDs
	raw["baselineCids"] = cids
	return marshalRecord(raw)
}

// marshalRecord 序列化记录并关闭 HTML 转义，避免 <>& 在重写时被改写成 \u003c 等形式。
func marshalRecord(raw map[string]json.RawMessage) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(raw); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
}

// filterArray 按下标移除元素，其余元素保留原始 JSON 字节。
func filterArray(value json.RawMessage, removed []int) (json.RawMessage, error) {
	var elements []json.RawMessage
	if err := json.Unmarshal(value, &elements); err != nil {
		return nil, err
	}
	drop := make(map[int]struct{}, len(removed))
	for _, position := range removed {
		if position < 0 || position >= len(elements) {
			return nil, fmt.Errorf("baseline index %d out of range %d", position, len(elements))
		}
		drop[position] = struct{}{}
	}
	kept := make([]json.RawMessage, 0, len(elements)-len(removed))
	for position, element := range elements {
		if _, ok := drop[position]; ok {
			continue
		}
		kept = append(kept, element)
	}
	return json.Marshal(kept)
}

func trimLineEnding(line []byte) []byte {
	line = bytes.TrimSuffix(line, []byte{'\n'})
	line = bytes.TrimSuffix(line, []byte{'\r'})
	return line
}

func lineError(samplePath string, lineNumber int, err error) error {
	return fmt.Errorf("%s: line %d: %w", samplePath, lineNumber, err)
}
