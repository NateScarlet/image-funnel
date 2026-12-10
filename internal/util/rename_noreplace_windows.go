//go:build windows

package util

import "golang.org/x/sys/windows"

// RenameNoReplace 重命名文件，目标已存在时失败而不是覆盖。
// 迁移类操作需要在落位备份与替换文件时避免覆盖既有文件，普通 os.Rename 在 Windows 上会覆盖目标。
func RenameNoReplace(oldPath, newPath string) error {
	from, err := windows.UTF16PtrFromString(oldPath)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(newPath)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}
