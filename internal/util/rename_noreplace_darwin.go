//go:build darwin

package util

import "golang.org/x/sys/unix"

// RenameNoReplace 重命名文件，目标已存在时失败而不是覆盖。
func RenameNoReplace(oldPath, newPath string) error {
	return unix.RenamexNp(oldPath, newPath, unix.RENAME_EXCL)
}
