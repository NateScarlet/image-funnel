//go:build !linux && !windows && !darwin

package util

import (
	"errors"
	"os"
)

// RenameNoReplace 重命名文件，目标已存在时失败而不是覆盖。
// 该平台没有原子 no-replace 原语，用硬链接 + 删除源文件模拟：链接失败即目标已存在。
func RenameNoReplace(oldPath, newPath string) error {
	if err := os.Link(oldPath, newPath); err != nil {
		return err
	}
	if err := os.Remove(oldPath); err != nil {
		removeLinkErr := os.Remove(newPath)
		return errors.Join(err, removeLinkErr)
	}
	return nil
}
