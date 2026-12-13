package image

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"main/internal/shared"
	"main/internal/shared/transcode"
	"main/internal/util"

	"github.com/stretchr/testify/require"
)

// fileProbe 以真实文件句柄实现 SourceProbe，用于验证闸门随句柄生命周期持有。
type fileProbe struct{}

func (fileProbe) Open(_ context.Context, absPath string) (Source, error) {
	file, err := os.Open(absPath)
	if err != nil {
		return Source{}, err
	}
	return Source{ContentType: "image/jpeg", Reader: file}, nil
}

func (p fileProbe) Probe(ctx context.Context, absPath string) (Source, error) {
	source, err := p.Open(ctx, absPath)
	if err != nil {
		return Source{}, err
	}
	source.Width = 1
	return source, nil
}

// writeTrashFile 在闸门根下创建 trash_a/files/a.jpg 并返回相关路径。
func writeTrashFile(t *testing.T, root string) (historyDir, filePath string) {
	t.Helper()
	historyDir = filepath.Join(root, "trash_a")
	filePath = filepath.Join(historyDir, "files", "a.jpg")
	require.NoError(t, os.MkdirAll(filepath.Dir(filePath), 0755))
	require.NoError(t, os.WriteFile(filePath, []byte("x"), 0644))
	return historyDir, filePath
}

// writeTimesOut 断言在给定目录上短时间内拿不到写权限。
func writeTimesOut(t *testing.T, gate *util.PathGate, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err := gate.Write(ctx, dir)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// releaseWrite 取得并立即释放写权限，取得失败即测试失败。
func releaseWrite(t *testing.T, gate *util.PathGate, dir string) {
	t.Helper()
	release, err := gate.Write(context.Background(), dir)
	require.NoError(t, err)
	release()
}

// 探测返回的读取器在关闭前必须一直持有共享读权限，关闭后写权限立即可得。
func TestGatedSourceProbe_HoldsReadUntilReaderClosed(t *testing.T) {
	root := t.TempDir()
	gate := util.NewPathGate(root)
	historyDir, filePath := writeTrashFile(t, root)

	t.Run("open", func(t *testing.T) {
		source, err := NewGatedSourceProbe(fileProbe{}, gate).Open(context.Background(), filePath)
		require.NoError(t, err)

		writeTimesOut(t, gate, historyDir)

		require.NoError(t, source.Reader.Close())
		releaseWrite(t, gate, historyDir)
	})

	t.Run("probe", func(t *testing.T) {
		source, err := NewGatedSourceProbe(fileProbe{}, gate).Probe(context.Background(), filePath)
		require.NoError(t, err)

		writeTimesOut(t, gate, historyDir)

		require.NoError(t, source.Reader.Close())
		releaseWrite(t, gate, historyDir)
	})
}

// metaProcessor 记录 Process/Meta 调用次数。
type metaProcessor struct {
	processCalls int
	metaCalls    int
}

func (p *metaProcessor) Process(context.Context, string, transcode.Spec, io.Writer) error {
	p.processCalls++
	return nil
}

func (p *metaProcessor) Meta(context.Context, string) (*shared.ImageMeta, error) {
	p.metaCalls++
	return &shared.ImageMeta{Width: 10, Height: 10}, nil
}

// 写者持有时后台转码与元数据读取必须直接放弃，而不是排进写者队列
func TestGatedProcessor_SkipsWhileWriterHolds(t *testing.T) {
	root := t.TempDir()
	gate := util.NewPathGate(root)
	historyDir, filePath := writeTrashFile(t, root)

	inner := &metaProcessor{}
	gated := NewGatedProcessor(inner, gate)
	spec, err := transcode.NewSpec(256, transcode.ImageFormatWebP)
	require.NoError(t, err)

	// 无写者：正常执行
	require.NoError(t, gated.Process(context.Background(), filePath, spec, io.Discard))
	_, err = gated.Meta(context.Background(), filePath)
	require.NoError(t, err)
	require.Equal(t, 1, inner.processCalls)
	require.Equal(t, 1, inner.metaCalls)

	// 写者持有：放弃且不调用底层（以「未找到」语义报告，查询封面可降级）
	releaseWrite, err := gate.Write(context.Background(), historyDir)
	require.NoError(t, err)
	require.ErrorIs(t, gated.Process(context.Background(), filePath, spec, io.Discard), fs.ErrNotExist)
	_, err = gated.Meta(context.Background(), filePath)
	require.ErrorIs(t, err, fs.ErrNotExist)
	releaseWrite()

	require.Equal(t, 1, inner.processCalls)
	require.Equal(t, 1, inner.metaCalls)
}

// 文件已随历史被移走时，后台转码不得再打开旧路径
func TestGatedProcessor_SkipsMissingSource(t *testing.T) {
	root := t.TempDir()
	gate := util.NewPathGate(root)
	_, filePath := writeTrashFile(t, root)
	require.NoError(t, os.Remove(filePath))

	inner := &metaProcessor{}
	gated := NewGatedProcessor(inner, gate)
	spec, err := transcode.NewSpec(256, transcode.ImageFormatWebP)
	require.NoError(t, err)

	err = gated.Process(context.Background(), filePath, spec, io.Discard)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Equal(t, 0, inner.processCalls)
}
