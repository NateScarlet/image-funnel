package util

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 读权限只在受保护目录树内生效；树外路径不参与同步，写权限应立即获得
func TestPathGate_OutsideRootIsNoop(t *testing.T) {
	gate := NewPathGate(t.TempDir())
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "a.jpg")

	releaseRead, err := gate.Read(context.Background(), outsideFile)
	require.NoError(t, err)
	releaseRead()

	releaseWrite, err := gate.Write(context.Background(), outsideDir)
	require.NoError(t, err)
	releaseWrite()
}

// 写权限必须等待同一历史目录内的在途读取释放；超时则如实返回
func TestPathGate_WriteWaitsForRead(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)
	historyDir := filepath.Join(root, "trash_a")
	filePath := filepath.Join(historyDir, "files", "a.jpg")

	releaseRead, err := gate.Read(context.Background(), filePath)
	require.NoError(t, err)

	writeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = gate.Write(writeCtx, historyDir)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// 读取释放后，写权限立即可得
	releaseRead()
	releaseWrite, err := gate.Write(context.Background(), historyDir)
	require.NoError(t, err)
	releaseWrite()
}

// 读权限必须等待写权限释放
func TestPathGate_ReadWaitsForWrite(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)
	historyDir := filepath.Join(root, "trash_a")
	filePath := filepath.Join(historyDir, "files", "a.jpg")

	releaseWrite, err := gate.Write(context.Background(), historyDir)
	require.NoError(t, err)

	readAcquired := make(chan error, 1)
	go func() {
		releaseRead, err := gate.Read(context.Background(), filePath)
		if err == nil {
			releaseRead()
		}
		readAcquired <- err
	}()

	select {
	case <-readAcquired:
		t.Fatal("写权限未释放时不应获得读权限")
	case <-time.After(30 * time.Millisecond):
	}

	releaseWrite()
	select {
	case err := <-readAcquired:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("写权限释放后读权限应获得")
	}
}

// 读权限本身可被 ctx 取消：写权限被持有时读请求不会无限阻塞
func TestPathGate_ReadIsCancellable(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)
	historyDir := filepath.Join(root, "trash_a")

	releaseWrite, err := gate.Write(context.Background(), historyDir)
	require.NoError(t, err)
	defer releaseWrite()

	readCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = gate.Read(readCtx, filepath.Join(historyDir, "files", "a.jpg"))
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// 写者优先：有写者在等待时，新读者让路，持续读取无法饿死写者
func TestPathGate_WriterPriority(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)
	historyDir := filepath.Join(root, "trash_a")
	filePath := filepath.Join(historyDir, "files", "a.jpg")

	releaseFirstRead, err := gate.Read(context.Background(), filePath)
	require.NoError(t, err)

	writeAcquired := make(chan func(), 1)
	go func() {
		releaseWrite, err := gate.Write(context.Background(), historyDir)
		if err != nil {
			writeAcquired <- nil
			return
		}
		writeAcquired <- releaseWrite
	}()

	// 等写者真正进入等待状态，避免依赖调度时序
	require.Eventually(t, func() bool {
		gate.mu.Lock()
		e := gate.entries["trash_a"]
		gate.mu.Unlock()
		if e == nil {
			return false
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.waiters > 0
	}, time.Second, time.Millisecond)

	// 写者已在等待：新读者必须让路
	readCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = gate.Read(readCtx, filePath)
	require.ErrorIs(t, err, context.DeadlineExceeded, "写者等待时新读者应让路")

	releaseFirstRead()
	select {
	case releaseWrite := <-writeAcquired:
		require.NotNil(t, releaseWrite)
		releaseWrite()
	case <-time.After(time.Second):
		t.Fatal("首读释放后写者应获得写权限")
	}
}

// 不同历史目录之间互不阻塞
func TestPathGate_DifferentKeysAreIndependent(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)

	releaseReadA, err := gate.Read(context.Background(), filepath.Join(root, "trash_a", "files", "a.jpg"))
	require.NoError(t, err)
	defer releaseReadA()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	releaseWriteB, err := gate.Write(ctx, filepath.Join(root, "trash_b"))
	require.NoError(t, err, "不同历史目录不应互相等待")
	releaseWriteB()
}

// TryRead 在写者已持有或正在等待时必须非阻塞地放弃，避免后台任务排进写者队列
func TestPathGate_TryReadSkipsWhenWriterPending(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)
	historyDir := filepath.Join(root, "trash_a")
	filePath := filepath.Join(historyDir, "files", "a.jpg")

	// 写者持有时放弃
	releaseWrite, err := gate.Write(context.Background(), historyDir)
	require.NoError(t, err)
	_, ok := gate.TryRead(filePath)
	assert.False(t, ok, "写者持有时不应获得读权限")
	releaseWrite()

	// 写者等待时放弃
	releaseRead, err := gate.Read(context.Background(), filePath)
	require.NoError(t, err)

	writeAcquired := make(chan func(), 1)
	go func() {
		releaseWrite, err := gate.Write(context.Background(), historyDir)
		if err == nil {
			writeAcquired <- releaseWrite
		}
	}()
	require.Eventually(t, func() bool { return gateHasWaiter(gate, "trash_a") }, time.Second, time.Millisecond)

	_, ok = gate.TryRead(filePath)
	assert.False(t, ok, "写者等待时不应插队获得读权限")

	releaseRead()
	releaseWrite = <-writeAcquired
	releaseWrite()

	// 无写者时正常获得
	releaseTry, ok := gate.TryRead(filePath)
	require.True(t, ok)
	releaseTry()
}

// gateHasWaiter 报告指定 key 是否有等待中的写者。
func gateHasWaiter(gate *PathGate, key string) bool {
	gate.mu.Lock()
	e := gate.entries[key]
	gate.mu.Unlock()
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.waiters > 0
}

// 释放函数必须幂等，避免包装层重复 Close 时误释放两次
func TestPathGate_ReleaseIsIdempotent(t *testing.T) {
	root := t.TempDir()
	gate := NewPathGate(root)
	historyDir := filepath.Join(root, "trash_a")

	releaseRead, err := gate.Read(context.Background(), filepath.Join(historyDir, "files", "a.jpg"))
	require.NoError(t, err)
	releaseRead()
	releaseRead()

	releaseWrite, err := gate.Write(context.Background(), historyDir)
	require.NoError(t, err)
	releaseWrite()
	releaseWrite()

	assert.Equal(t, 0, len(gate.entries), "所有引用释放后应回收锁实体")
}
