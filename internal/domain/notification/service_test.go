package notification

import (
	"context"
	"iter"
	"testing"
	"time"

	"main/internal/apperror"
	"main/internal/pubsub"
	"main/internal/scalar"
	"main/internal/shared"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockRepo 实现 Repository，内存储存
type mockRepo struct {
	notifs map[string]*Notification
	// saveErr 非 nil 时 Save 直接返回该错误，用于模拟整行版本冲突
	saveErr error
	// updateStateCalls 记录定向状态更新的次数
	updateStateCalls int
	// lastStateUpdate 记录最近一次状态更新，供断言变更字段
	lastStateUpdate StateUpdate
}

func newMockRepo() *mockRepo {
	return &mockRepo{notifs: make(map[string]*Notification)}
}

func (r *mockRepo) Save(ctx context.Context, n *Notification) (bool, error) {
	if r.saveErr != nil {
		return false, r.saveErr
	}
	tag := n.Tag()
	_, exists := r.notifs[tag]
	r.notifs[tag] = n
	return !exists, nil
}

func (r *mockRepo) UpdateState(ctx context.Context, update StateUpdate) error {
	r.notifs[update.Notification.Tag()] = update.Notification
	r.updateStateCalls++
	r.lastStateUpdate = update
	return nil
}

func (r *mockRepo) Get(ctx context.Context, id string) (*Notification, error) {
	for _, n := range r.notifs {
		if n.ID().String() == id {
			return n, nil
		}
	}
	return nil, apperror.NewErrDocumentNotFound(scalar.ID{})
}

func (r *mockRepo) GetByTag(ctx context.Context, tag string) (*Notification, error) {
	n, ok := r.notifs[tag]
	if !ok {
		return nil, apperror.NewErrDocumentNotFound(scalar.ID{})
	}
	return n, nil
}

func (r *mockRepo) Find(ctx context.Context, opts ...FindOption) iter.Seq2[*Notification, error] {
	return func(yield func(*Notification, error) bool) {}
}

func (r *mockRepo) Channels(ctx context.Context) iter.Seq2[*ChannelStats, error] {
	return func(yield func(*ChannelStats, error) bool) {}
}

type mockTopic struct {
	published []*shared.NotificationChangedEventDTO
}

func (t *mockTopic) Publish(ctx context.Context, event *shared.NotificationChangedEventDTO, _ ...pubsub.PublishOption) error {
	t.published = append(t.published, event)
	return nil
}

func (t *mockTopic) Subscribe(ctx context.Context) iter.Seq2[*shared.NotificationChangedEventDTO, error] {
	return func(yield func(*shared.NotificationChangedEventDTO, error) bool) {}
}

func TestServiceSend_WithoutTag_GeneratesUUID(t *testing.T) {
	svc := NewService(newMockRepo(), &Factory{}, &mockTopic{})
	result, err := svc.Send(context.Background(), "test-channel", "Test Title", shared.WithBody("hello"))
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.DidCreate())

	idStr := result.ID().String()
	assert.Contains(t, idStr, "notify:")
	tagPart := idStr[len("notify:"):]
	_, err = uuid.Parse(tagPart)
	assert.NoError(t, err, "should generate valid UUID tag")
}

func TestServiceSend_WithTag(t *testing.T) {
	svc := NewService(newMockRepo(), &Factory{}, &mockTopic{})
	tag := uuid.NewString()
	result, err := svc.Send(context.Background(), "test-channel", "Test Title", shared.WithTag(tag))
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.DidCreate())
}

func TestServiceSend_WithSuffixTag(t *testing.T) {
	svc := NewService(newMockRepo(), &Factory{}, &mockTopic{})
	id := uuid.NewString()
	tag := id + ".progress"
	result, err := svc.Send(context.Background(), "test-channel", "Test Title", shared.WithTag(tag))
	assert.NoError(t, err)
	assert.NotNil(t, result)
	assert.True(t, result.DidCreate())
}

func TestServiceSend_UpdateExisting(t *testing.T) {
	svc := NewService(newMockRepo(), &Factory{}, &mockTopic{})
	tag := uuid.NewString()

	result1, err := svc.Send(context.Background(), "test-channel", "Test Title", shared.WithTag(tag))
	assert.NoError(t, err)
	assert.True(t, result1.DidCreate())

	result2, err := svc.Send(context.Background(), "test-channel", "Updated Title", shared.WithTag(tag))
	assert.NoError(t, err)
	assert.False(t, result2.DidCreate())
}

func TestServiceSend_ChannelConflict(t *testing.T) {
	svc := NewService(newMockRepo(), &Factory{}, &mockTopic{})
	tag := uuid.NewString()

	_, err := svc.Send(context.Background(), "channel-a", "Test Title", shared.WithTag(tag))
	assert.NoError(t, err)

	_, err = svc.Send(context.Background(), "channel-b", "Test Title", shared.WithTag(tag))
	assert.Error(t, err)
	assert.Equal(t, "CHANNEL_CONFLICT", apperror.ErrCode(err))
}

// newTestNotification 构造一条已持久化的未读通知
func newTestNotification(t *testing.T, tag string) *Notification {
	t.Helper()
	createdAt := time.Now().Add(-time.Hour)
	n, err := FromRepository(
		scalar.ToID("notify:"+tag), tag, "test-channel", "Test Title", "",
		shared.NotificationPriorityNormal,
		time.Time{}, time.Time{}, time.Time{}, time.Time{},
		createdAt, createdAt, scalar.URI{},
	)
	require.NoError(t, err)
	return n
}

// TestServiceUpdate_MarkAsReadAvoidsVersionedSave 证明标记已读走定向状态更新：
// 即使整行 Save 会因陈旧版本冲突，已读操作仍然成功。
func TestServiceUpdate_MarkAsReadAvoidsVersionedSave(t *testing.T) {
	repo := newMockRepo()
	n := newTestNotification(t, uuid.NewString())
	repo.notifs[n.Tag()] = n
	// 模拟并发：数据库中已有更晚的版本，整行 Save 会返回 VERSION_CONFLICT
	repo.saveErr = apperror.New("VERSION_CONFLICT", "stale version", "版本冲突")

	svc := NewService(repo, &Factory{}, &mockTopic{})
	readAt := time.Now()
	err := svc.Update(context.Background(), n.ID(), shared.WithUpdateReadAt(readAt))

	require.NoError(t, err)
	assert.Equal(t, 1, repo.updateStateCalls)
	assert.True(t, repo.lastStateUpdate.ReadChanged)
	assert.False(t, repo.lastStateUpdate.DismissedChanged)
	assert.Equal(t, readAt.UnixMilli(), repo.notifs[n.Tag()].ReadAt().UnixMilli())
}

// TestServiceUpdate_DismissImplicitlyMarksRead 证明关闭通知时若尚未已读，则同时写入已读时间
func TestServiceUpdate_DismissImplicitlyMarksRead(t *testing.T) {
	repo := newMockRepo()
	n := newTestNotification(t, uuid.NewString())
	repo.notifs[n.Tag()] = n

	svc := NewService(repo, &Factory{}, &mockTopic{})
	dismissedAt := time.Now()
	err := svc.Update(context.Background(), n.ID(), shared.WithUpdateDismissedAt(dismissedAt))

	require.NoError(t, err)
	updated := repo.notifs[n.Tag()]
	assert.True(t, repo.lastStateUpdate.ReadChanged)
	assert.True(t, repo.lastStateUpdate.DismissedChanged)
	assert.Equal(t, dismissedAt.UnixMilli(), updated.DismissedAt().UnixMilli())
	assert.Equal(t, dismissedAt.UnixMilli(), updated.ReadAt().UnixMilli())
}
