package image

import (
	"bytes"
	"context"
	"iter"
	"sync"
	"testing"

	"main/internal/shared/transcode"

	"github.com/stretchr/testify/require"
)

// closeTrackingProbe 返回的源图读取器关闭时可被观察。
type closeTrackingProbe struct {
	closed chan struct{}
	once   sync.Once
}

func (p *closeTrackingProbe) Open(context.Context, string) (Source, error) { return p.source() }

func (p *closeTrackingProbe) Probe(context.Context, string) (Source, error) { return p.source() }

func (p *closeTrackingProbe) source() (Source, error) {
	return Source{
		Width:       512,
		ContentType: "image/jpeg",
		Reader: &closeTrackingReader{
			Reader: bytes.NewReader([]byte("source-bytes")),
			closed: p.closed,
			once:   &p.once,
		},
	}, nil
}

// closeTrackingReader 在 Close 时关闭通知通道。
type closeTrackingReader struct {
	*bytes.Reader
	closed chan struct{}
	once   *sync.Once
}

func (r *closeTrackingReader) Close() error {
	r.once.Do(func() { close(r.closed) })
	return nil
}

// blockingQueue 把任务交给测试手动完成，用于观察等待转码期间的读取器生命周期。
type blockingQueue struct {
	enqueued chan *blockingWaiter
}

func (q *blockingQueue) Enqueue(context.Context, transcode.Item) (transcode.Waiter, error) {
	waiter := &blockingWaiter{done: make(chan struct{})}
	q.enqueued <- waiter
	return waiter, nil
}

func (q *blockingQueue) Consume(context.Context, transcode.Prio) iter.Seq2[transcode.Job, error] {
	// 本测试不启动 worker：任务由测试手动完成
	return func(func(transcode.Job, error) bool) {}
}

type blockingWaiter struct{ done chan struct{} }

func (w *blockingWaiter) Wait(ctx context.Context) (transcode.File, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-w.done:
	}
	return &mockFile{data: []byte("variant")}, nil
}

func (w *blockingWaiter) Timing() *transcode.VariantTiming { return nil }

// 转码等待期间必须保持源图读取器打开（闸门读权限因此覆盖排队中的转码）；
// 请求结束后读取器关闭、闸门释放。
func TestVariant_KeepsSourceReaderOpenDuringTranscodeWait(t *testing.T) {
	probe := &closeTrackingProbe{closed: make(chan struct{})}
	queue := &blockingQueue{enqueued: make(chan *blockingWaiter, 1)}
	c := newVariantTestCoordinator(newRecordingCache(), queue, probe, &fakeProcessor{result: []byte("encoded")})

	src := writeVariantSource(t)
	done := make(chan error, 1)
	go func() {
		_, err := c.Variant(context.Background(), VariantInput{
			AbsPath: src, Width: 256, Format: transcode.ImageFormatWebP,
			Accept: "image/webp", Priority: transcode.PrioHigh,
		})
		done <- err
	}()

	waiter := <-queue.enqueued
	select {
	case <-probe.closed:
		t.Fatal("转码等待期间源图读取器不应关闭")
	default:
	}

	close(waiter.done)
	require.NoError(t, <-done)
	select {
	case <-probe.closed:
	default:
		t.Fatal("请求结束后源图读取器应关闭")
	}
}
