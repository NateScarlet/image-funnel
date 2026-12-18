package sqlite

import (
	"context"
	"database/sql"
	"iter"
	"sync"
	"testing"
	"time"

	"main/internal/apperror"
	"main/internal/domain/notification"
	"main/internal/pubsub"
	"main/internal/scalar"
	"main/internal/shared"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestExplainQueryPlans 用于手动校验与打印所有核心 SQL 语句的 SQLite EXPLAIN QUERY PLAN 结果
func TestExplainQueryPlans(t *testing.T) {
	t.Skip("手动校验 EXPLAIN QUERY PLAN 时取消 Skip 运行")

	repo, cleanup, err := NewNotificationRepository("file::memory:?mode=memory&cache=shared", notification.NewFilterBuilder())
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()

	queries := map[string]string{
		"Get":             `EXPLAIN QUERY PLAN SELECT ` + notificationColumnList + ` FROM notifications WHERE id = ?`,
		"GetByTag":        `EXPLAIN QUERY PLAN SELECT ` + notificationColumnList + ` FROM notifications WHERE tag = ?`,
		"SaveCheckTag":    `EXPLAIN QUERY PLAN SELECT COUNT(*) FROM notifications WHERE tag = ?`,
		"Find":            `EXPLAIN QUERY PLAN SELECT ` + notificationColumnList + ` FROM notifications WHERE 1=1 AND channel IN ('hook:test') AND not_before <= 100 AND not_after > 100 ORDER BY created_at DESC, id DESC`,
		"Channels":        `EXPLAIN QUERY PLAN SELECT channel, unread_count, latest_notification_id, latest_not_before, expires_at FROM channel_summary ORDER BY CASE WHEN expires_at <= :now THEN 0 ELSE 1 END ASC, latest_not_before DESC, channel ASC`,
		"freshRows":       `EXPLAIN QUERY PLAN SELECT channel, unread_count, latest_notification_id, latest_not_before FROM channel_summary WHERE expires_at > :now AND latest_notification_id != '' ORDER BY latest_not_before DESC, channel ASC`,
		"refreshSummary":  `EXPLAIN QUERY PLAN SELECT channel, unread_count, latest_notification_id, latest_not_before FROM channel_summary WHERE channel = ?`,
		"refreshTxDelete": `EXPLAIN QUERY PLAN DELETE FROM channel_summary WHERE channel = :channel AND (SELECT COUNT(*) FROM notifications WHERE channel = :channel AND not_before <= :now AND not_after > :now) = 0 AND (SELECT COUNT(*) FROM notifications WHERE channel = :channel AND not_before > :now) = 0`,
		"refreshTxUpsert": `EXPLAIN QUERY PLAN WITH visible AS (SELECT id, not_before FROM notifications WHERE channel = :channel AND not_before <= :now AND not_after > :now ORDER BY not_before DESC, id DESC LIMIT 1) INSERT OR REPLACE INTO channel_summary (channel, unread_count, latest_notification_id, latest_not_before, expires_at) SELECT :channel, (SELECT COUNT(*) FROM notifications WHERE channel = :channel AND read_at = :zeroTimeMs AND not_before <= :now AND not_after > :now), COALESCE((SELECT id FROM visible), ''), COALESCE((SELECT not_before FROM visible), 0), COALESCE((SELECT MIN(t) FROM (SELECT not_before AS t FROM notifications WHERE channel = :channel AND not_before > :now UNION ALL SELECT not_after AS t FROM notifications WHERE channel = :channel AND not_before <= :now AND not_after > :now)), 0) WHERE (SELECT COUNT(*) FROM visible) > 0 OR (SELECT COUNT(*) FROM notifications WHERE channel = :channel AND not_before > :now) > 0`,
		"reclaimFind":     `EXPLAIN QUERY PLAN SELECT DISTINCT channel FROM notifications WHERE not_after <= :cutoff`,
		"reclaimDelete":   `EXPLAIN QUERY PLAN DELETE FROM notifications WHERE not_after <= :cutoff`,
	}
	for name, q := range queries {
		dummyArgs := []any{
			sql.Named("channel", "test"),
			sql.Named("now", int64(0)),
			sql.Named("zeroTimeMs", zeroTimeMs),
			sql.Named("cutoff", int64(0)),
			"test", "test", "test", 0, 0, 0, 0,
		}
		rows, err := repo.db.QueryContext(ctx, q, dummyArgs...)
		if err != nil {
			t.Logf("EXPLAIN %s ERROR: %v", name, err)
			continue
		}
		t.Logf("=== EXPLAIN %s ===", name)
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err == nil {
				t.Logf("  %s", detail)
			}
		}
		rows.Close()
	}
}

func TestNotificationRepository(t *testing.T) {
	testNow := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	// 使用共享内存数据库 DSN
	repo, cleanup, err := NewNotificationRepository(
		"file::memory:?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
		WithNow(func() time.Time { return testNow }),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()

	testURI := scalar.MustParseURI("open-dir://some/path?arg=1")

	// 1. 测试 Save (Create)
	id1 := scalar.ToID("notif:11111111-1111-1111-1111-111111111111")
	n1, err := notification.FromRepository(
		id1,
		"11111111-1111-1111-1111-111111111111",
		"hook:test",
		"Test Title 1",
		"Test Body 1",
		shared.NotificationPriorityNormal,
		time.Time{},
		time.Time{},
		testNow.Add(24*365*10*time.Hour), // notAfter: 10 年后才过期
		testNow.Add(-1*time.Hour),        // notBefore: 1 小时前已可见
		testNow.Add(-10*time.Minute),
		testNow.Add(-10*time.Minute),
		testURI,
	)
	require.NoError(t, err)

	didCreate, err := repo.Save(ctx, n1)
	require.NoError(t, err)
	assert.True(t, didCreate)

	// 2. 测试 Get & GetByTag
	got, err := repo.Get(ctx, id1.String())
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "11111111-1111-1111-1111-111111111111", got.Tag())
	assert.Equal(t, "hook:test", got.Channel())
	assert.Equal(t, "Test Title 1", got.Title())
	assert.Equal(t, testURI.String(), got.DetailsURL().String())

	gotByTag, err := repo.GetByTag(ctx, "11111111-1111-1111-1111-111111111111")
	require.NoError(t, err)
	require.NotNil(t, gotByTag)
	assert.Equal(t, id1, gotByTag.ID())
	assert.Equal(t, testURI.String(), gotByTag.DetailsURL().String())

	// 3. 测试 Save (Update - 同 tag)
	n1Updated, err := notification.FromRepository(
		scalar.ToID("notif:different-id-will-be-ignored-on-sqlite-upsert"),
		"11111111-1111-1111-1111-111111111111",
		"hook:test",
		"Updated Title",
		"Updated Body",
		shared.NotificationPriorityHigh,
		time.Time{},
		time.Time{},
		testNow.Add(24*365*10*time.Hour),
		testNow.Add(-1*time.Hour),
		testNow,
		testNow,
		testURI,
	)
	require.NoError(t, err)

	didCreate, err = repo.Save(ctx, n1Updated)
	require.NoError(t, err)
	assert.False(t, didCreate)

	// 验证 ID 依然为 id1 且内容已更新
	got, err = repo.GetByTag(ctx, "11111111-1111-1111-1111-111111111111")
	require.NoError(t, err)
	assert.Equal(t, id1, got.ID())
	assert.Equal(t, "Updated Title", got.Title())
	assert.Equal(t, shared.NotificationPriorityHigh, got.Priority())
	assert.Equal(t, testURI.String(), got.DetailsURL().String())

	// 4. 测试 Find (List)
	n2, err := notification.FromRepository(
		scalar.ToID("notif:22222222-2222-2222-2222-222222222222"),
		"22222222-2222-2222-2222-222222222222",
		"hook:another",
		"Test Title 2",
		"Test Body 2",
		shared.NotificationPriorityLow,
		time.Time{},
		time.Time{},
		testNow.Add(24*365*10*time.Hour),
		testNow.Add(-2*time.Hour), // notBefore: 2 小时前
		testNow,
		testNow,
		scalar.URI{},
	)
	require.NoError(t, err)
	_, err = repo.Save(ctx, n2)
	require.NoError(t, err)

	// 4a. 无 Filter 查询
	var list []*notification.Notification
	for item, err := range repo.Find(ctx) {
		require.NoError(t, err)
		list = append(list, item)
	}
	assert.Len(t, list, 2)

	// 4b. 过滤特定 channel（数组形式匹配任意一个）
	var filtered []*notification.Notification
	for item, err := range repo.Find(ctx, notification.FindWithFilter(shared.NotificationFilters{Channel: []string{"hook:test"}})) {
		require.NoError(t, err)
		filtered = append(filtered, item)
	}
	assert.Len(t, filtered, 1)
	assert.Equal(t, "11111111-1111-1111-1111-111111111111", filtered[0].Tag())

	// 5. 测试 Channels 聚合（按 latest_not_before DESC 排序）
	var channels []*notification.ChannelStats
	for ch, err := range repo.Channels(ctx) {
		require.NoError(t, err)
		channels = append(channels, ch)
	}
	assert.Len(t, channels, 2)

	// 确认排序和统计：hook:test (notBefore -1h) 应该在 hook:another (notBefore -2h) 之前
	assert.Equal(t, "hook:test", channels[0].Channel)
	assert.Equal(t, 1, channels[0].UnreadCount)
	assert.Equal(t, "notif:11111111-1111-1111-1111-111111111111", channels[0].LatestNotificationID.String())

	assert.Equal(t, "hook:another", channels[1].Channel)
	assert.Equal(t, 1, channels[1].UnreadCount)
	assert.Equal(t, "notif:22222222-2222-2222-2222-222222222222", channels[1].LatestNotificationID.String())

	// 6. 测试 Channels 被动增量刷新（pending 状态变为 visible 时）
	n3, err := notification.FromRepository(
		scalar.ToID("notif:33333333-3333-3333-3333-333333333333"),
		"33333333-3333-3333-3333-333333333333",
		"hook:pending",
		"Future Title",
		"Future Body",
		shared.NotificationPriorityNormal,
		time.Time{},
		time.Time{},
		testNow.Add(24*time.Hour),
		testNow.Add(1*time.Hour), // 1 小时后可见
		testNow,
		testNow,
		scalar.URI{},
	)
	require.NoError(t, err)
	_, err = repo.Save(ctx, n3)
	require.NoError(t, err)

	// Save 时未到 notBefore，该频道尚无可见通知，符合 GraphQL NonNull 规范不应该返回
	channels = nil
	for ch, err := range repo.Channels(ctx) {
		require.NoError(t, err)
		if ch.Channel == "hook:pending" {
			channels = append(channels, ch)
		}
	}
	assert.Len(t, channels, 0)

	// 推进测试时间 2 小时使 notBefore 到达，再次调用 Channels 触发被动增量刷新
	testNow = testNow.Add(2 * time.Hour)

	channels = nil
	for ch, err := range repo.Channels(ctx) {
		require.NoError(t, err)
		if ch.Channel == "hook:pending" {
			channels = append(channels, ch)
		}
	}
	require.Len(t, channels, 1)
	assert.Equal(t, "notif:33333333-3333-3333-3333-333333333333", channels[0].LatestNotificationID.String())

	// 7. 测试 reclaim 物理清理过期的旧通知
	nExpired, err := notification.FromRepository(
		scalar.ToID("notif:44444444-4444-4444-4444-444444444444"),
		"44444444-4444-4444-4444-444444444444",
		"hook:expired",
		"Expired Title",
		"Expired Body",
		shared.NotificationPriorityNormal,
		time.Time{},
		time.Time{},
		testNow.Add(-100*24*time.Hour), // notAfter: 100 天前已过期
		testNow.Add(-101*24*time.Hour),
		testNow.Add(-101*24*time.Hour),
		testNow.Add(-101*24*time.Hour),
		scalar.URI{},
	)
	require.NoError(t, err)
	_, err = repo.Save(ctx, nExpired)
	require.NoError(t, err)

	err = repo.reclaim(30 * 24 * time.Hour)
	require.NoError(t, err)

	_, err = repo.Get(ctx, "notif:44444444-4444-4444-4444-444444444444")
	assert.Error(t, err)
}

// TestNotificationColumnsMatchTableSchema 断言列清单与表结构、持久化对象三者一致。
// 新增或删除一列时，若漏改列清单、notificationPO 字段或绑定/扫描目标序，本测试即失败。
func TestNotificationColumnsMatchTableSchema(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-columns?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	// 从表结构读取实际列序
	rows, err := repo.db.QueryContext(context.Background(), "PRAGMA table_info(notifications)")
	require.NoError(t, err)
	defer rows.Close()

	var schemaColumns []string
	for rows.Next() {
		var (
			cid          int
			name         string
			columnType   string
			notNull      int
			defaultValue sql.NullString
			primaryKey   int
		)
		require.NoError(t, rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey))
		schemaColumns = append(schemaColumns, name)
	}
	require.NoError(t, rows.Err())

	assert.Equal(t, notificationColumns, schemaColumns)

	// INSERT 绑定序与 SELECT 扫描序都必须恰好覆盖清单中的每一列
	po := &notificationPO{}
	assert.Len(t, po.columnValues(), len(notificationColumns))
	assert.Len(t, po.scanDest(), len(notificationColumns))
}

// TestNotificationColumnMappingOrder 用互异的列值端到端验证列映射：
// INSERT 的绑定序与 SELECT 的扫描序都与列清单一致，任何一处错位都会暴露，
// 而不是静默写入或读出错误的列。
func TestNotificationColumnMappingOrder(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-column-order?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	const tag = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	// 每列使用互异的值，便于逐位比对
	base := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	readAt := base.Add(1 * time.Hour)
	dismissedAt := base.Add(2 * time.Hour)
	notAfter := base.Add(3 * time.Hour)
	notBefore := base.Add(4 * time.Hour)
	createdAt := base.Add(5 * time.Hour)
	updatedAt := base.Add(6 * time.Hour)

	n, err := notification.FromRepository(
		scalar.ToID("notif:"+tag),
		tag,
		"channel-value",
		"title-value",
		"body-value",
		shared.NotificationPriorityHigh,
		readAt,
		dismissedAt,
		notAfter,
		notBefore,
		createdAt,
		updatedAt,
		scalar.MustParseURI("open-dir://col-order/path?arg=1"),
	)
	require.NoError(t, err)

	didCreate, err := repo.Save(context.Background(), n)
	require.NoError(t, err)
	require.True(t, didCreate)

	// 按列清单顺序直接扫描原始行，逐位比对落库值（校验 INSERT 的绑定序）
	row := repo.db.QueryRowContext(context.Background(),
		"SELECT "+notificationColumnList+" FROM notifications WHERE tag = ?", tag)
	got := make([]any, len(notificationColumns))
	dest := make([]any, len(got))
	for i := range got {
		dest[i] = &got[i]
	}
	require.NoError(t, row.Scan(dest...))

	assert.Equal(t, []any{
		"notif:" + tag,
		tag,
		"channel-value",
		"title-value",
		"body-value",
		shared.NotificationPriorityHigh.String(),
		readAt.UnixMilli(),
		dismissedAt.UnixMilli(),
		notAfter.UnixMilli(),
		notBefore.UnixMilli(),
		createdAt.UnixMilli(),
		updatedAt.UnixMilli(),
		n.DetailsURL().String(),
	}, got)

	// 经领域仓储读回同一行，逐字段比对（校验 SELECT 的扫描序）
	// 时间按毫秒时间戳比对：读回的是同一时刻但位于 Local 时区
	loaded, err := repo.Get(context.Background(), "notif:"+tag)
	require.NoError(t, err)
	assert.Equal(t, scalar.ToID("notif:"+tag), loaded.ID())
	assert.Equal(t, tag, loaded.Tag())
	assert.Equal(t, "channel-value", loaded.Channel())
	assert.Equal(t, "title-value", loaded.Title())
	assert.Equal(t, "body-value", loaded.Body())
	assert.Equal(t, shared.NotificationPriorityHigh, loaded.Priority())
	assert.Equal(t, readAt.UnixMilli(), loaded.ReadAt().UnixMilli())
	assert.Equal(t, dismissedAt.UnixMilli(), loaded.DismissedAt().UnixMilli())
	assert.Equal(t, notAfter.UnixMilli(), loaded.NotAfter().UnixMilli())
	assert.Equal(t, notBefore.UnixMilli(), loaded.NotBefore().UnixMilli())
	assert.Equal(t, createdAt.UnixMilli(), loaded.CreatedAt().UnixMilli())
	assert.Equal(t, updatedAt.UnixMilli(), loaded.UpdatedAt().UnixMilli())
	assert.Equal(t, n.DetailsURL(), loaded.DetailsURL())
}

// #region 状态定向更新与并发

// newTestNotification 构造一条持久化用的通知，未指定的时间字段为零值
func newTestNotification(t *testing.T, tag, title string, updatedAt, readAt, dismissedAt time.Time) *notification.Notification {
	t.Helper()
	n, err := notification.FromRepository(
		scalar.ToID("notify:"+tag), tag, "hook:test", title, "body",
		shared.NotificationPriorityNormal,
		readAt, dismissedAt, time.Time{}, time.Time{},
		updatedAt.Add(-time.Hour), updatedAt, scalar.URI{},
	)
	require.NoError(t, err)
	return n
}

// TestNotificationRepositorySave_ContentVersionConflict 锁定内容更新的整行版本冲突检测：
// 基于旧版本的并发内容修改必须被拒绝，而不是静默覆盖。
func TestNotificationRepositorySave_ContentVersionConflict(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-version-conflict?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()
	tag := "aaaaaaaa-0000-0000-0000-000000000001"
	base := time.Now()

	_, err = repo.Save(ctx, newTestNotification(t, tag, "Original Title", base, time.Time{}, time.Time{}))
	require.NoError(t, err)

	// 基于旧版本修改内容：updatedAt 早于数据库中的版本
	_, err = repo.Save(ctx, newTestNotification(t, tag, "Stale Title", base.Add(-time.Minute), time.Time{}, time.Time{}))

	require.Error(t, err)
	assert.Equal(t, "VERSION_CONFLICT", apperror.ErrCode(err))

	got, err := repo.GetByTag(ctx, tag)
	require.NoError(t, err)
	assert.Equal(t, "Original Title", got.Title())
}

// TestNotificationRepositoryUpdateState_StaleVersionConverges 证明状态定向更新不参与整行版本比较：
// 后到请求即使携带更早的 updatedAt 也会成功，已读时间只前进不后退，版本号也不会后退。
func TestNotificationRepositoryUpdateState_StaleVersionConverges(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-state-converge?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()
	tag := "aaaaaaaa-0000-0000-0000-000000000002"
	base := time.Now()

	_, err = repo.Save(ctx, newTestNotification(t, tag, "Title", base, time.Time{}, time.Time{}))
	require.NoError(t, err)

	// 另一个请求先提交了更晚的版本
	first := newTestNotification(t, tag, "Title", base.Add(time.Minute), base.Add(time.Second), time.Time{})
	require.NoError(t, repo.UpdateState(ctx, notification.StateUpdate{Notification: first, ReadChanged: true}))

	// 后到的请求基于旧快照：updatedAt 与 readAt 都更早
	second := newTestNotification(t, tag, "Title", base.Add(30*time.Second), base.Add(500*time.Millisecond), time.Time{})
	require.NoError(t, repo.UpdateState(ctx, notification.StateUpdate{Notification: second, ReadChanged: true}))

	got, err := repo.GetByTag(ctx, tag)
	require.NoError(t, err)
	// 已读时间单调收敛：更早的写入不会把已读时间拨回去
	assert.Equal(t, first.ReadAt().UnixMilli(), got.ReadAt().UnixMilli())
	// updated_at 只前进不后退，保持整行版本号的单调性
	assert.Equal(t, first.UpdatedAt().UnixMilli(), got.UpdatedAt().UnixMilli())

	// 已读状态变化必须刷新频道未读计数
	var channels []*notification.ChannelStats
	for ch, err := range repo.Channels(ctx) {
		require.NoError(t, err)
		channels = append(channels, ch)
	}
	require.Len(t, channels, 1)
	assert.Equal(t, 0, channels[0].UnreadCount)
}

// TestNotificationRepositoryUpdateState_MixedConcurrentKeepsDismiss 证明并发的「标记已读」与「关闭」
// 交错提交时互不覆盖：已读请求携带的旧快照（dismissed_at 为零）不得撤销已提交的关闭状态。
func TestNotificationRepositoryUpdateState_MixedConcurrentKeepsDismiss(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-state-mixed?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()
	tag := "aaaaaaaa-0000-0000-0000-000000000003"
	base := time.Now()

	_, err = repo.Save(ctx, newTestNotification(t, tag, "Title", base, time.Time{}, time.Time{}))
	require.NoError(t, err)

	// 两个请求都基于同一旧快照：此时 read_at 与 dismissed_at 都为零
	readAt := base.Add(2 * time.Second)
	dismissedAt := base.Add(time.Second)
	readSide := newTestNotification(t, tag, "Title", base.Add(30*time.Second), readAt, time.Time{})
	// 关闭会把未读的通知隐式标记已读（与服务层语义一致）
	dismissSide := newTestNotification(t, tag, "Title", base.Add(time.Minute), dismissedAt, dismissedAt)

	// 关闭先提交（同时隐式标记已读），已读请求后提交且携带旧快照
	require.NoError(t, repo.UpdateState(ctx, notification.StateUpdate{
		Notification:     dismissSide,
		ReadChanged:      true,
		DismissedChanged: true,
	}))
	require.NoError(t, repo.UpdateState(ctx, notification.StateUpdate{
		Notification: readSide,
		ReadChanged:  true,
	}))

	got, err := repo.GetByTag(ctx, tag)
	require.NoError(t, err)
	assert.Equal(t, dismissedAt.UnixMilli(), got.DismissedAt().UnixMilli())
	assert.Equal(t, readAt.UnixMilli(), got.ReadAt().UnixMilli())
}

// TestNotificationRepositoryUpdateState_ExplicitReset 证明显式传 null（清零）仍可重置状态，
// 不受非零写入取最大值的影响。
func TestNotificationRepositoryUpdateState_ExplicitReset(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-state-reset?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()
	tag := "aaaaaaaa-0000-0000-0000-000000000004"
	base := time.Now()

	readAt := base.Add(time.Second)
	_, err = repo.Save(ctx, newTestNotification(t, tag, "Title", base, readAt, readAt))
	require.NoError(t, err)

	cleared := newTestNotification(t, tag, "Title", base.Add(time.Minute), time.Time{}, time.Time{})
	require.NoError(t, repo.UpdateState(ctx, notification.StateUpdate{
		Notification:     cleared,
		ReadChanged:      true,
		DismissedChanged: true,
	}))

	got, err := repo.GetByTag(ctx, tag)
	require.NoError(t, err)
	assert.True(t, got.ReadAt().IsZero())
	assert.True(t, got.DismissedAt().IsZero())
}

// TestNotificationRepositoryUpdateState_NoopSkipsWrite 证明没有任何状态列变更时不写库、不刷新频道摘要：
// updated_at 不被推进，物化视图中的哨兵值保持不变。
func TestNotificationRepositoryUpdateState_NoopSkipsWrite(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-state-noop?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()
	tag := "aaaaaaaa-0000-0000-0000-000000000005"
	base := time.Now()

	// 通知在可见时间窗口内，Save 后频道摘要必然存在
	build := func(updatedAt time.Time) *notification.Notification {
		n, buildErr := notification.FromRepository(
			scalar.ToID("notify:"+tag), tag, "hook:test", "Title", "body",
			shared.NotificationPriorityNormal,
			time.Time{}, time.Time{},
			base.Add(24*time.Hour), base.Add(-time.Hour),
			base, updatedAt, scalar.URI{},
		)
		require.NoError(t, buildErr)
		return n
	}

	_, err = repo.Save(ctx, build(base))
	require.NoError(t, err)

	before, err := repo.GetByTag(ctx, tag)
	require.NoError(t, err)

	// 在频道摘要中写入哨兵值：任何刷新都会用真实计数覆盖它
	_, err = repo.db.ExecContext(ctx,
		"UPDATE channel_summary SET unread_count = 42 WHERE channel = ?", "hook:test")
	require.NoError(t, err)

	// 只传 id、不带任何变更标记：应直接返回，不写库也不刷新摘要
	require.NoError(t, repo.UpdateState(ctx, notification.StateUpdate{Notification: build(base.Add(time.Hour))}))

	after, err := repo.GetByTag(ctx, tag)
	require.NoError(t, err)
	assert.Equal(t, before.UpdatedAt().UnixMilli(), after.UpdatedAt().UnixMilli(), "no-op 不应推进 updated_at")

	var unread int
	require.NoError(t, repo.db.QueryRowContext(ctx,
		"SELECT unread_count FROM channel_summary WHERE channel = ?", "hook:test").Scan(&unread))
	assert.Equal(t, 42, unread, "no-op 不应重算频道摘要")
}

// noopTopic 实现 pubsub.Topic，仅用于装配领域服务
type noopTopic struct{}

func (noopTopic) Publish(ctx context.Context, _ *shared.NotificationChangedEventDTO, _ ...pubsub.PublishOption) error {
	return nil
}

func (noopTopic) Subscribe(ctx context.Context) iter.Seq2[*shared.NotificationChangedEventDTO, error] {
	return func(yield func(*shared.NotificationChangedEventDTO, error) bool) {}
}

// TestNotificationConcurrentMarkAsRead 多个并发请求同时标记同一条通知已读时，
// 全部成功收敛，不出现 VERSION_CONFLICT。
func TestNotificationConcurrentMarkAsRead(t *testing.T) {
	repo, cleanup, err := NewNotificationRepository(
		"file:notification-concurrent-read?mode=memory&cache=shared",
		notification.NewFilterBuilder(),
	)
	require.NoError(t, err)
	defer cleanup()

	ctx := context.Background()
	svc := notification.NewService(repo, &notification.Factory{}, noopTopic{})
	result, err := svc.Send(ctx, "hook:test", "Title", shared.WithTag("bbbbbbbb-0000-0000-0000-000000000001"))
	require.NoError(t, err)

	// 并发执行完整的「读取 → 修改 readAt → 保存」读改写流程
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- svc.Update(ctx, result.ID(), shared.WithUpdateReadAt(time.Now()))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		assert.NoError(t, err)
	}

	got, err := repo.Get(ctx, result.ID().String())
	require.NoError(t, err)
	assert.False(t, got.ReadAt().IsZero())
}

// #endregion
