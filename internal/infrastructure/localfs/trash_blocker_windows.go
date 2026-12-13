//go:build windows

package localfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// firstBlockingFile 尽力探测目录中阻止删除/重命名的文件。
//
// Windows 上只要目录内任一文件被未共享删除的句柄打开，目录 rename 就返回 Access is denied。
// 这里以 DELETE 访问权限、全共享模式逐个尝试打开文件：现有句柄未共享删除时，
// CreateFile 会以 sharing violation 拒绝，该文件即阻塞者。
// 返回空串表示没有找到可归因的文件；遍历或探测中遇到的非预期错误如实返回。
// ctx 结束时立即停止遍历。
func firstBlockingFile(ctx context.Context, dir string) (string, error) {
	var blocking string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			// 遍历期间目录项消失是正常竞争，其余错误中断探测
			if errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}

		probeErr := probeDeleteAccess(path)
		switch {
		case probeErr == nil:
			return nil
		case errors.Is(probeErr, windows.ERROR_SHARING_VIOLATION),
			errors.Is(probeErr, windows.ERROR_ACCESS_DENIED):
			// 共享冲突或删除权限被拒都可能是阻塞者，作为候选报告
			blocking = path
			return filepath.SkipAll
		case errors.Is(probeErr, fs.ErrNotExist):
			// 探测前文件已被并发删除
			return nil
		default:
			return fmt.Errorf("probe %s: %w", path, probeErr)
		}
	})
	if err != nil {
		// 目录本身在遍历期间消失不算探测失败
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return blocking, nil
}

// probeDeleteAccess 请求删除权限并打开文件后立即关闭：
// 只有现有句柄允许删除共享时才会成功。
func probeDeleteAccess(path string) error {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(
		pathPtr,
		windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return err
	}
	return windows.CloseHandle(handle)
}
