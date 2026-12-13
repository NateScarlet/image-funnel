package image

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"

	"main/internal/shared"
	"main/internal/shared/transcode"
	"main/internal/util"
)

// GatedSourceProbe 让源图读取持有 PathGate 的共享读权限，直到返回的读取器被关闭。
// 转码协调器会一直持有探源读取器直到变体请求结束（含转码等待），
// 因此封面读取、raw 直出与排队中的转码都不会与回收站目录重命名竞争。
type GatedSourceProbe struct {
	inner SourceProbe
	gate  *util.PathGate
}

// NewGatedSourceProbe 创建带闸门保护的源图探针。
func NewGatedSourceProbe(inner SourceProbe, gate *util.PathGate) *GatedSourceProbe {
	if inner == nil {
		panic("gated source probe requires an inner probe")
	}
	if gate == nil {
		panic("gated source probe requires a path gate")
	}
	return &GatedSourceProbe{inner: inner, gate: gate}
}

func (p *GatedSourceProbe) Open(ctx context.Context, absPath string) (Source, error) {
	return p.withReadHold(ctx, absPath, func() (Source, error) { return p.inner.Open(ctx, absPath) })
}

func (p *GatedSourceProbe) Probe(ctx context.Context, absPath string) (Source, error) {
	return p.withReadHold(ctx, absPath, func() (Source, error) { return p.inner.Probe(ctx, absPath) })
}

// withReadHold 在读取器生命周期内持有读权限：成功时把释放动作挂到 Close 上，失败则立即释放。
func (p *GatedSourceProbe) withReadHold(ctx context.Context, absPath string, open func() (Source, error)) (Source, error) {
	release, err := p.gate.Read(ctx, absPath)
	if err != nil {
		return Source{}, err
	}

	source, err := open()
	if err != nil {
		release()
		return Source{}, err
	}
	source.Reader = &releasingReadSeekCloser{ReadSeekCloser: source.Reader, release: release}
	return source, nil
}

// releasingReadSeekCloser 在底层读取器关闭后释放闸门权限。
type releasingReadSeekCloser struct {
	io.ReadSeekCloser
	release func()
}

func (r *releasingReadSeekCloser) Close() error {
	err := r.ReadSeekCloser.Close()
	r.release()
	return err
}

// GatedProcessor 让转码执行在读取源图期间持有 PathGate 的共享读权限。
// 使用非阻塞的 TryRead：清扫写者已持有时任务直接失败，不会形成
// 「worker 等写者、写者等请求读」的互等；写者启动后也不会再打开旧路径。
type GatedProcessor struct {
	inner Processor
	gate  *util.PathGate
}

// NewGatedProcessor 创建带闸门保护的转码处理器。
func NewGatedProcessor(inner Processor, gate *util.PathGate) *GatedProcessor {
	if inner == nil {
		panic("gated processor requires an inner processor")
	}
	if gate == nil {
		panic("gated processor requires a path gate")
	}
	return &GatedProcessor{inner: inner, gate: gate}
}

// errSourceBeingDeleted 表示源文件所在的历史正在被清扫。
// 包装 fs.ErrNotExist：对调用方而言该源已不可用，查询封面等场景可按「未找到」降级。
func errSourceBeingDeleted(srcPath string) error {
	return fmt.Errorf("source %s is being deleted: %w", srcPath, fs.ErrNotExist)
}

func (p *GatedProcessor) Process(ctx context.Context, srcPath string, spec transcode.Spec, w io.Writer) error {
	release, ok := p.gate.TryRead(srcPath)
	if !ok {
		return errSourceBeingDeleted(srcPath)
	}
	defer release()
	// 持读期间清扫无法重命名目录；此处再确认文件仍在，避免对已随历史移走的旧路径打开句柄
	if _, err := os.Stat(srcPath); err != nil {
		return fmt.Errorf("source %s is no longer available: %w", srcPath, err)
	}
	return p.inner.Process(ctx, srcPath, spec, w)
}

func (p *GatedProcessor) Meta(ctx context.Context, srcPath string) (*shared.ImageMeta, error) {
	release, ok := p.gate.TryRead(srcPath)
	if !ok {
		return nil, errSourceBeingDeleted(srcPath)
	}
	defer release()
	return p.inner.Meta(ctx, srcPath)
}

var _ SourceProbe = (*GatedSourceProbe)(nil)
var _ Processor = (*GatedProcessor)(nil)
