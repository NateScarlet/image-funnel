package note

import (
	"context"
	"iter"
	"sync"
	"time"

	domnote "main/internal/domain/note"
	"main/internal/domain/relpath"
	"main/internal/pubsub"

	"go.uber.org/zap"
)

// SavedEventDelay 笔记保存事件固定 1 秒整体延迟：每个事件从自身发生时间独立计时，不做整秒对齐。
// 同一笔记在事件发生后 1 秒内出现新事件时，取消该待发布事件，只发布最新状态。
const SavedEventDelay = time.Second

// savedEvents 笔记保存完成事件的发布协调器。
//
// 每次笔记文件保存调用 Saved 登记一个事件，固定延迟 SavedEventDelay 后发布；
// 窗口内同一笔记的新事件取消旧事件。单个分发 goroutine 串行发布，输出为单一有序事件流，
// 按发生时间（同刻按登记顺序）排序，消费者无需序列号重排。与 hook / 指令改写等后续处理无关。
type savedEvents struct {
	pub    pubsub.Topic[*domnote.SavedEvent]
	logger *zap.Logger

	inbox chan registration
	done  chan struct{}
	wg    sync.WaitGroup

	// seqMu 串行化 seq 分配与 inbox 投递，保证通道内顺序与 seq 顺序一致、occurredAt 单调
	seqMu sync.Mutex
	seq   uint64
}

// registration 一次笔记文件保存事件登记；occurredAt 为事件自身发生时间
type registration struct {
	relPath    relpath.Path
	occurredAt time.Time
	seq        uint64
}

// scheduledEvent 一条待发布事件，pending 按 (publishAt, seq) 排序
type scheduledEvent struct {
	relPath    relpath.Path
	occurredAt time.Time
	seq        uint64
	publishAt  time.Time
}

func NewSavedEvents(pub pubsub.Topic[*domnote.SavedEvent], logger *zap.Logger) (*savedEvents, func()) {
	s := &savedEvents{
		pub:    pub,
		logger: logger,
		inbox:  make(chan registration, 256),
		done:   make(chan struct{}),
	}
	s.wg.Add(1)
	go s.run()
	var closeOnce sync.Once
	return s, func() {
		closeOnce.Do(func() {
			close(s.done)
			s.wg.Wait()
		})
	}
}

var _ domnote.SavedEvents = (*savedEvents)(nil)

// Saved 登记一次笔记文件保存；固定延迟后发布，不等待 hook 或其他后续处理
func (s *savedEvents) Saved(_ context.Context, relPath relpath.Path) {
	s.seqMu.Lock()
	defer s.seqMu.Unlock()
	s.seq++
	reg := registration{relPath: relPath, occurredAt: time.Now(), seq: s.seq}
	select {
	case s.inbox <- reg:
	case <-s.done:
	}
}

func (s *savedEvents) Subscribe(ctx context.Context) iter.Seq2[*domnote.SavedEvent, error] {
	return s.pub.Subscribe(ctx)
}

// run 单一分发 goroutine：先处理已到达登记，再发布到期事件，串行输出保证有序
func (s *savedEvents) run() {
	defer s.wg.Done()
	var pending []scheduledEvent

	for {
		// 先吸收已到达的登记，再检查到期发布，避免窗口边界上的取消被漏掉
		for {
			select {
			case reg := <-s.inbox:
				pending = s.register(pending, reg)
			default:
				goto drained
			}
		}

	drained:
		// 发布已到期事件，按 (发布时间, 登记顺序) 串行输出
		pending = s.publishDue(pending, time.Now())

		var next <-chan time.Time
		var timer *time.Timer
		if len(pending) > 0 {
			wait := time.Until(pending[0].publishAt)
			if wait < 0 {
				wait = 0
			}
			timer = time.NewTimer(wait)
			next = timer.C
		}

		select {
		case <-s.done:
			if timer != nil {
				timer.Stop()
			}
			return
		case reg := <-s.inbox:
			if timer != nil {
				timer.Stop()
			}
			pending = s.register(pending, reg)
		case <-next:
		}
	}
}

// register 先发布发布时间不晚于本事件发生时间的事件，再取消同一笔记窗口内的旧待发布事件并追加新事件。
// pending 输入与输出均按 (publishAt, seq) 排序。
func (s *savedEvents) register(pending []scheduledEvent, reg registration) []scheduledEvent {
	pending = s.publishDue(pending, reg.occurredAt)

	out := make([]scheduledEvent, 0, len(pending)+1)
	for _, p := range pending {
		if p.relPath == reg.relPath && reg.occurredAt.Sub(p.occurredAt) < SavedEventDelay {
			// 同一笔记 1 秒内出现新事件：取消旧待发布事件，只保留最新
			continue
		}
		out = append(out, p)
	}
	out = append(out, scheduledEvent{
		relPath:    reg.relPath,
		occurredAt: reg.occurredAt,
		seq:        reg.seq,
		publishAt:  reg.occurredAt.Add(SavedEventDelay),
	})
	return out
}

// publishDue 发布所有到期事件（发布时间不晚于 at），返回剩余待发布事件
func (s *savedEvents) publishDue(pending []scheduledEvent, at time.Time) []scheduledEvent {
	for len(pending) > 0 && !pending[0].publishAt.After(at) {
		s.publish(pending[0].relPath)
		pending = pending[1:]
	}
	return pending
}

// publish 发布保存事件。笔记写入已经成功，通知失败不回滚保存，Saved 调用方不等待发布结果（fire-and-forget）。
// 单一分发 goroutine 按序调用 Publish 以保证单一有序事件流；Publish 失败不影响后续事件，仅记录日志。
func (s *savedEvents) publish(relPath relpath.Path) {
	if err := s.pub.Publish(context.Background(), &domnote.SavedEvent{RelPath: relPath}); err != nil {
		s.logger.Error("failed to publish note saved event",
			zap.String("relPath", relPath.String()),
			zap.Error(err),
		)
	}
}
