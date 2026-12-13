//go:build windows

package localfs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	// 在测试中 Mock 掉不稳定的 Windows 外部回收站系统 API
	// 避免在无 GUI 测试环境中引发 COM apartment 挂起或临时目录无法回收产生的弹窗阻塞
	// 同时对参数传递、结构体装配与 flags 选项进行严谨的断言测试
	shFileOperationAPI = func(fileOp *shFileOpStructW) error {
		if fileOp.wFunc != foDelete {
			panic("invalid wFunc passed to SHFileOperationW mock")
		}
		if fileOp.pFrom == nil {
			panic("nil pFrom passed to SHFileOperationW mock")
		}
		hasUndo := (fileOp.fFlags & fofAllowUndo) != 0
		if hasUndo != expectedAllowUndo {
			panic("mismatch fofAllowUndo flag in SHFileOperationW mock")
		}
		expectedBaseFlags := uint16(fofNoConfirmation | fofSilent | fofNoErrorUI)
		if (fileOp.fFlags & expectedBaseFlags) != expectedBaseFlags {
			panic("invalid base flags passed to SHFileOperationW mock")
		}
		fileOp.fAnyOperationsAborted = 0
		return nil
	}

	shQueryRecycleBinAPI = func(rootPath *uint16, info *shQueryRBInfo) uintptr {
		if mockRecycleBinSupported {
			return 0 // S_OK, 表示支持回收站
		}
		return 0x80070002 // 模拟错误代码，表示不支持回收站
	}

	os.Exit(m.Run())
}

// firstBlockingFile 必须只在文件确实被未共享删除的句柄占用时指出它。
func TestFirstBlockingFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cover.jpg")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0644))

	blocker, err := firstBlockingFile(context.Background(), dir)
	require.NoError(t, err)
	assert.Empty(t, blocker, "无打开句柄时不应报告阻塞文件")

	file, err := os.Open(path)
	require.NoError(t, err)
	blocker, err = firstBlockingFile(context.Background(), dir)
	require.NoError(t, err)
	assert.Equal(t, path, blocker, "被打开的文件应被指出")

	require.NoError(t, file.Close())
	blocker, err = firstBlockingFile(context.Background(), dir)
	require.NoError(t, err)
	assert.Empty(t, blocker, "句柄释放后不应再报告阻塞文件")
}
