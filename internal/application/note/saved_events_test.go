package note

import (
	"context"
	"iter"
	"sync"
	"testing"
	"time"

	domnote "main/internal/domain/note"
	"main/internal/pubsub"
	"main/internal/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// recordingSavedTopic 记录发布的事件的事件总线替身，按发布顺序追加
type recordingSavedTopic struct {
	mu     sync.Mutex
	events []*domnote.SavedEvent
}

func (r *recordingSavedTopic) Publish(_ context.Context, v *domnote.SavedEvent, _ ...pubsub.PublishOption) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, v)
	return nil
}

func (r *recordingSavedTopic) Subscribe(_ context.Context) iter.Seq2[*domnote.SavedEvent, error] {
	return func(func(*domnote.SavedEvent, error) bool) {}
}

func (r *recordingSavedTopic) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func (r *recordingSavedTopic) snapshot() []*domnote.SavedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*domnote.SavedEvent(nil), r.events...)
}

func newSavedEventsForTest(t *testing.T, topic *recordingSavedTopic) *savedEvents {
	t.Helper()
	s, closeSavedEvents := NewSavedEvents(topic, zap.NewNop())
	t.Cleanup(closeSavedEvents)
	return s
}

func waitForCount(t *testing.T, topic *recordingSavedTopic, want int) {
	t.Helper()
	require.Eventually(t, func() bool { return topic.count() == want }, 3*time.Second, 5*time.Millisecond)
}

func publishedRelPaths(topic *recordingSavedTopic) []string {
	var rels []string
	for _, ev := range topic.snapshot() {
		rels = append(rels, ev.RelPath.String())
	}
	return rels
}

// TestSavedEvents_PublishesAfterFixedOneSecondDelay 事件固定等待 1 秒后发布，1 秒内不发布
func TestSavedEvents_PublishesAfterFixedOneSecondDelay(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := testutil.RelIn(t, root, "note.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, rel)
	assert.Zero(t, topic.count(), "1 秒延迟到期前不应发布")

	time.Sleep(500 * time.Millisecond)
	assert.Zero(t, topic.count(), "1 秒延迟到期前不应发布")

	waitForCount(t, topic, 1)
	assert.Equal(t, rel, topic.snapshot()[0].RelPath)
}

// TestSavedEvents_DelayIsPerEventIndependent 1 秒从每个事件自身发生时间独立计算，不同笔记互不影响
func TestSavedEvents_DelayIsPerEventIndependent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	first := testutil.RelIn(t, root, "first.md")
	second := testutil.RelIn(t, root, "second.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, first)
	time.Sleep(500 * time.Millisecond)
	events.Saved(ctx, second)

	// 第二个事件 500ms 后才发生：第一个事件应先到期发布，不被第二个事件推迟
	waitForCount(t, topic, 1)
	assert.Equal(t, first.String(), topic.snapshot()[0].RelPath.String())
	assert.Equal(t, 1, topic.count(), "第二个事件自身 1 秒未到期前不应发布")

	waitForCount(t, topic, 2)
	assert.Equal(t, second.String(), topic.snapshot()[1].RelPath.String())
}

// TestSavedEvents_CancelsPendingEventWhenSupersededWithinOneSecond 同一笔记 1 秒内出现新事件取消待发布事件，只发布最新
func TestSavedEvents_CancelsPendingEventWhenSupersededWithinOneSecond(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := testutil.RelIn(t, root, "note.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, rel)
	time.Sleep(300 * time.Millisecond)
	events.Saved(ctx, rel)

	waitForCount(t, topic, 1)
	time.Sleep(1100 * time.Millisecond)
	assert.Equal(t, 1, topic.count(), "窗口内的旧事件必须被取消，只发布一次最新状态")
}

// TestSavedEvents_CancellationChainPublishesOnlyLatest 连续多个事件每次都在前一事件 1 秒内，仅最后一个发布
func TestSavedEvents_CancellationChainPublishesOnlyLatest(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := testutil.RelIn(t, root, "note.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, rel)
	time.Sleep(200 * time.Millisecond)
	events.Saved(ctx, rel)
	time.Sleep(200 * time.Millisecond)
	events.Saved(ctx, rel)

	waitForCount(t, topic, 1)
	time.Sleep(1100 * time.Millisecond)
	assert.Equal(t, 1, topic.count(), "连续取消后只发布最新一次")
}

// TestSavedEvents_DuplicateEventsAreDeterministic 重复事件输入结果确定：窗口内重复合并，窗口外重复逐个发布
func TestSavedEvents_DuplicateEventsAreDeterministic(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := testutil.RelIn(t, root, "note.md")

	// 窗口内重复：单次发布
	topicA := &recordingSavedTopic{}
	eventsA := newSavedEventsForTest(t, topicA)
	eventsA.Saved(ctx, rel)
	eventsA.Saved(ctx, rel)
	eventsA.Saved(ctx, rel)
	waitForCount(t, topicA, 1)
	time.Sleep(1100 * time.Millisecond)
	assert.Equal(t, 1, topicA.count())

	// 窗口外重复：逐个发布
	topicB := &recordingSavedTopic{}
	eventsB := newSavedEventsForTest(t, topicB)
	eventsB.Saved(ctx, rel)
	waitForCount(t, topicB, 1)
	time.Sleep(1100 * time.Millisecond)
	eventsB.Saved(ctx, rel)
	waitForCount(t, topicB, 2)
}

// TestSavedEvents_EventsSeparatedBeyondOneSecondDoNotCancel 同一笔记相隔超过各自 1 秒取消窗口的事件互不取消，保持实际顺序
func TestSavedEvents_EventsSeparatedBeyondOneSecondDoNotCancel(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	rel := testutil.RelIn(t, root, "note.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, rel)
	waitForCount(t, topic, 1)

	time.Sleep(200 * time.Millisecond) // 第一个已发布且超过 1 秒窗口
	events.Saved(ctx, rel)
	waitForCount(t, topic, 2)

	got := publishedRelPaths(topic)
	assert.Equal(t, []string{rel.String(), rel.String()}, got, "超过 1 秒的事件保持实际顺序逐个发布")
}

// TestSavedEvents_OutputIsSingleOrderedStream 输出单一有序流：事件按实际顺序发布，消费者无需重排
func TestSavedEvents_OutputIsSingleOrderedStream(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a := testutil.RelIn(t, root, "a.md")
	b := testutil.RelIn(t, root, "b.md")
	c := testutil.RelIn(t, root, "c.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	// 快速连续产生多个事件
	events.Saved(ctx, a)
	events.Saved(ctx, b)
	events.Saved(ctx, c)

	waitForCount(t, topic, 3)
	assert.Equal(t, []string{a.String(), b.String(), c.String()}, publishedRelPaths(topic))

	// 与上一次事件相隔超过 1 秒窗口的后续事件排在其后
	time.Sleep(1100 * time.Millisecond)
	events.Saved(ctx, a)
	waitForCount(t, topic, 4)
	got := publishedRelPaths(topic)
	assert.Equal(t, a.String(), got[3])
}

// TestSavedEvents_RepeatedScenarioIsDeterministic 重复执行同一场景结果确定
func TestSavedEvents_RepeatedScenarioIsDeterministic(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a := testutil.RelIn(t, root, "a.md")
	b := testutil.RelIn(t, root, "b.md")

	runScenario := func() []string {
		topic := &recordingSavedTopic{}
		events := newSavedEventsForTest(t, topic)
		events.Saved(ctx, a)
		time.Sleep(100 * time.Millisecond)
		events.Saved(ctx, b)
		events.Saved(ctx, a) // a 1 秒内再次出现，取消 a 的待发布事件
		waitForCount(t, topic, 2)
		time.Sleep(200 * time.Millisecond)
		return publishedRelPaths(topic)
	}

	first := runScenario()
	second := runScenario()
	assert.Equal(t, first, second)
}

// TestSavedEvents_DifferentPathsAreIndependent 不同笔记的保存互不干扰
func TestSavedEvents_DifferentPathsAreIndependent(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	first := testutil.RelIn(t, root, "first.md")
	second := testutil.RelIn(t, root, "second.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, first)
	events.Saved(ctx, second)

	waitForCount(t, topic, 2)
}

// TestSavedEvents_SameNoteCancellationDoesNotAffectOtherNotes 同一笔记取消不影响其他笔记
func TestSavedEvents_SameNoteCancellationDoesNotAffectOtherNotes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	a := testutil.RelIn(t, root, "a.md")
	b := testutil.RelIn(t, root, "b.md")
	topic := &recordingSavedTopic{}
	events := newSavedEventsForTest(t, topic)

	events.Saved(ctx, a)
	events.Saved(ctx, b)
	time.Sleep(200 * time.Millisecond)
	events.Saved(ctx, a) // 取消 a 的第一个事件，不影响 b

	waitForCount(t, topic, 2)
	got := publishedRelPaths(topic)
	assert.Equal(t, []string{b.String(), a.String()}, got)
}
