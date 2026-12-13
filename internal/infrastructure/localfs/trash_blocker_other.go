//go:build !windows

package localfs

import "context"

// firstBlockingFile 在非 Windows 平台恒为空：类 Unix 允许在文件被打开时重命名与删除目录，
// 不存在共享冲突这一失败原因。
func firstBlockingFile(context.Context, string) (string, error) { return "", nil }
