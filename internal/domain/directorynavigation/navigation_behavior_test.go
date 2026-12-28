package directorynavigation_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"main/internal/apperror"
	"main/internal/domain/directorynavigation"
	"main/internal/scalar"
	"main/internal/shared"
)

type queuedScheduler struct {
	mu        sync.Mutex
	tasks     []func()
	submitted chan struct{}
}

func newQueuedScheduler() *queuedScheduler {
	return &queuedScheduler{submitted: make(chan struct{}, 4096)}
}

func (q *queuedScheduler) Submit(task func()) error {
	q.mu.Lock()
	q.tasks = append(q.tasks, task)
	q.mu.Unlock()
	q.submitted <- struct{}{}
	return nil
}

func (q *queuedScheduler) waitSubmitted(t *testing.T, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		select {
		case <-q.submitted:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for task %d", i+1)
		}
	}
}

func (q *queuedScheduler) runNext() bool {
	q.mu.Lock()
	if len(q.tasks) == 0 {
		q.mu.Unlock()
		return false
	}
	task := q.tasks[0]
	q.tasks = q.tasks[1:]
	q.mu.Unlock()
	task()
	return true
}

func (q *queuedScheduler) pending() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.tasks)
}

type edgeResult struct {
	edge shared.DirectoryNavigationEdge
	err  error
}

func nextEdgeAsync(seq func(func(shared.DirectoryNavigationEdge, error) bool)) <-chan edgeResult {
	ch := make(chan edgeResult, 1)
	go func() {
		for edge, err := range seq {
			ch <- edgeResult{edge: edge, err: err}
			return
		}
		close(ch)
	}()
	return ch
}

func waitEdge(t *testing.T, ch <-chan edgeResult) shared.DirectoryNavigationEdge {
	t.Helper()
	select {
	case result, ok := <-ch:
		if !ok {
			t.Fatal("traversal ended without an edge")
		}
		if result.err != nil {
			t.Fatalf("traverse: %v", result.err)
		}
		return result.edge
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for edge")
	}
	return shared.DirectoryNavigationEdge{}
}

func takeEdges(t *testing.T, seq func(func(shared.DirectoryNavigationEdge, error) bool), n int) []shared.DirectoryNavigationEdge {
	t.Helper()
	var edges []shared.DirectoryNavigationEdge
	for edge, err := range seq {
		if err != nil {
			t.Fatalf("traverse: %v", err)
		}
		edges = append(edges, edge)
		if len(edges) == n {
			break
		}
	}
	return edges
}

type manualClock struct{ now time.Time }

func (c *manualClock) Now() time.Time          { return c.now }
func (c *manualClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func TestTraverse_IsLazyAndNewNavigationsAreIndependent(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	svc, cleanup := newTestService(g)
	defer cleanup()

	seq := svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil)
	if g.childrenCalls != 0 {
		t.Fatalf("Children called %d times before iteration started", g.childrenCalls)
	}

	firstA := takeEdges(t, seq, 1)
	firstB := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 1)
	if firstA[0].Cursor == firstB[0].Cursor {
		t.Fatal("different navigations must issue different cursors for the same directory")
	}
	assertSameIDs(t, firstA, "a")
	assertSameIDs(t, firstB, "a")

	// 新导航创建后新增目录：旧导航看不到，新导航能看到
	g.add("d", "parent", nil)
	restA := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &firstA[0].Cursor))
	assertSameIDs(t, restA, "b", "c")
	allNew := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	assertSameIDs(t, allNew, "a", "b", "c", "d")
}

func TestTraverse_ForwardAndBackwardUseFrozenPrefixAndStopAtEnd(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	svc, cleanup := newTestService(g)
	defer cleanup()

	first := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 2)
	assertSameIDs(t, first, "a", "b")

	previous := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, descending(), &first[1].Cursor))
	assertSameIDs(t, previous, "a")
	if previous[0].Cursor != first[0].Cursor {
		t.Fatal("backward traversal must reuse the cursor of the frozen item")
	}

	afterFirst := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &first[0].Cursor))
	assertSameIDs(t, afterFirst, "b", "c")
	if afterFirst[0].Cursor != first[1].Cursor {
		t.Fatal("already frozen successor must keep its cursor")
	}

	end := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &afterFirst[1].Cursor))
	if len(end) != 0 {
		t.Fatalf("expected end of navigation, got %v", ids(end))
	}
	start := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, descending(), &first[0].Cursor))
	if len(start) != 0 {
		t.Fatalf("expected no predecessor for first item, got %v", ids(start))
	}
}

func TestTraverse_BackwardDoesNotReadPendingOrWaitForScan(t *testing.T) {
	g := newFakeGateway()
	a := g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	_ = a
	sched := newQueuedScheduler()
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) { o.Scheduler = sched })
	defer cleanup()

	ch := nextEdgeAsync(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	sched.waitSubmitted(t, 3)
	if !sched.runNext() {
		t.Fatal("missing first inspect task")
	}
	first := waitEdge(t, ch)
	assertSameIDs(t, []shared.DirectoryNavigationEdge{first}, "a")

	ch2 := nextEdgeAsync(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &first.Cursor))
	if !sched.runNext() {
		t.Fatal("missing second inspect task")
	}
	second := waitEdge(t, ch2)
	assertSameIDs(t, []shared.DirectoryNavigationEdge{second}, "b")
	if sched.pending() != 1 {
		t.Fatalf("expected one pending scan, got %d", sched.pending())
	}

	previous := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, descending(), &second.Cursor))
	assertSameIDs(t, previous, "a")
	if sched.pending() != 1 {
		t.Fatal("backward traversal must not execute or cancel pending scans")
	}
}

func TestTraverse_SelectionFrozenMembersRemainReturnableAfterCompletion(t *testing.T) {
	g := newFakeGateway()
	a := g.add("a", "parent", nil)
	b := g.add("b", "parent", nil)
	// a 为有子目录且未完成、未评级数达标；b 为叶子且未评级数达标，二者都符合筛选。
	g.views[a] = directorynavigation.NewDirectoryView(a, "a", false, true, 1, 5, nil)
	g.views[b] = directorynavigation.NewDirectoryView(b, "b", false, false, 1, 5, nil)
	svc, cleanup := newTestService(g)
	defer cleanup()

	filter := shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: false, ShowSmallUnrated: false, MinUnratedCount: 2}}
	first := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), nil), 2)
	assertSameIDs(t, first, "a", "b")

	// 两个目录之后都变为已完成，不再是新导航的成员；已冻结成员仍保留且可返回。
	g.views[a] = directorynavigation.NewDirectoryView(a, "a", true, true, 1, 5, nil)
	g.views[b] = directorynavigation.NewDirectoryView(b, "b", true, false, 1, 5, nil)
	previous := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, descending(), &first[1].Cursor))
	assertSameIDs(t, previous, "a")
	if previous[0].Cursor != first[0].Cursor {
		t.Fatal("backward traversal must reuse the cursor of the frozen item")
	}
	forward := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), &first[0].Cursor))
	assertSameIDs(t, forward, "b")
}

func TestTraverse_InitialBudgetWaitsForComparableHead(t *testing.T) {
	g := newFakeGateway()
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	g.add("a", "parent", &t1)
	g.add("b", "parent", &t2)
	sched := newQueuedScheduler()
	budget := make(chan time.Time)
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) {
		o.Scheduler = sched
		o.After = func(time.Duration) <-chan time.Time { return budget }
	})
	defer cleanup()

	ch := nextEdgeAsync(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	sched.waitSubmitted(t, 2)
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	select {
	case result := <-ch:
		t.Fatalf("edge %v produced before initial budget elapsed", result)
	case <-time.After(10 * time.Millisecond):
	}
	budget <- time.Now()
	edge := waitEdge(t, ch)
	assertSameIDs(t, []shared.DirectoryNavigationEdge{edge}, "a")
}

func TestTraverse_InitialBudgetSoftLimitWaitsForFirstQualifiedAndFiltersPrefix(t *testing.T) {
	g := newFakeGateway()
	a := scalar.ToID("a")
	b := scalar.ToID("b")
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.views[a] = directorynavigation.NewDirectoryView(a, "a", false, false, 1, 0, nil)
	g.views[b] = directorynavigation.NewDirectoryView(b, "b", false, true, 1, 0, nil)
	sched := newQueuedScheduler()
	budget := make(chan time.Time)
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) {
		o.Scheduler = sched
		o.After = func(time.Duration) <-chan time.Time { return budget }
	})
	defer cleanup()
	filter := shared.DirectoryFilters{HasChild: boolPtr(true)}
	ch := nextEdgeAsync(svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), nil))
	sched.waitSubmitted(t, 2)
	close(budget)
	select {
	case result := <-ch:
		t.Fatalf("edge produced before any field ready: %v", result)
	case <-time.After(10 * time.Millisecond):
	}
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	select {
	case result := <-ch:
		t.Fatalf("filtered-out edge produced: %v", result)
	case <-time.After(10 * time.Millisecond):
	}
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	edge := waitEdge(t, ch)
	assertSameIDs(t, []shared.DirectoryNavigationEdge{edge}, "b")
}

func TestTraverse_LateResultsOnlyAffectUnfrozenSuffix(t *testing.T) {
	g := newFakeGateway()
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Hour)
	t3 := t1.Add(time.Hour)
	g.add("a", "parent", &t1)
	g.add("b", "parent", &t2)
	g.add("c", "parent", &t3)
	sched := newQueuedScheduler()
	budget := make(chan time.Time)
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) {
		o.Scheduler = sched
		o.After = func(time.Duration) <-chan time.Time { return budget }
	})
	defer cleanup()

	ch := nextEdgeAsync(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	sched.waitSubmitted(t, 3)
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	close(budget)
	first := waitEdge(t, ch)
	assertSameIDs(t, []shared.DirectoryNavigationEdge{first}, "a")

	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	next := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &first.Cursor), 1)
	assertSameIDs(t, next, "b")
	if next[0].Cursor == "" {
		t.Fatal("missing cursor for frozen late result")
	}
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	rest := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &next[0].Cursor))
	assertSameIDs(t, rest, "c")
	// b 先到达并被冻结在 c 前面，晚到的 c 只进入未冻结后缀，不能回改冻结前缀
	back := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, descending(), &rest[0].Cursor))
	assertSameIDs(t, back, "b", "a")
}

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

func TestTraverse_DirectoryFiltersCombineWithAND(t *testing.T) {
	g := newFakeGateway()
	a := scalar.ToID("a")
	b := scalar.ToID("b")
	c := scalar.ToID("c")
	d := scalar.ToID("d")
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	g.add("d", "parent", nil)
	g.views[a] = directorynavigation.NewDirectoryView(a, "alpha", true, true, 5, 2, nil)
	g.views[b] = directorynavigation.NewDirectoryView(b, "beta", false, false, 3, 0, nil)
	g.views[c] = directorynavigation.NewDirectoryView(c, "gamma", true, false, 1, 5, nil)
	g.views[d] = directorynavigation.NewDirectoryView(d, "delta", false, true, 0, 1, nil)
	svc, cleanup := newTestService(g)
	defer cleanup()

	cases := []struct {
		name   string
		filter shared.DirectoryFilters
		want   []string
	}{
		{"unrestricted", shared.DirectoryFilters{}, []string{"a", "b", "d", "c"}},
		{"empty id matches none", shared.DirectoryFilters{ID: []scalar.ID{}}, nil},
		{"id set", shared.DirectoryFilters{ID: []scalar.ID{c, a}}, []string{"a", "c"}},
		{"query trims and ignores case", shared.DirectoryFilters{Query: "  TA "}, []string{"b", "d"}},
		{"completed true", shared.DirectoryFilters{IsCompleted: boolPtr(true)}, []string{"a", "c"}},
		{"completed false", shared.DirectoryFilters{IsCompleted: boolPtr(false)}, []string{"b", "d"}},
		{"has child true", shared.DirectoryFilters{HasChild: boolPtr(true)}, []string{"a", "d"}},
		{"has child false", shared.DirectoryFilters{HasChild: boolPtr(false)}, []string{"b", "c"}},
		{"image count range", shared.DirectoryFilters{ImageCount: &shared.IntComparison{Gte: intPtr(1), Lte: intPtr(3)}}, []string{"b", "c"}},
		{"image count eq", shared.DirectoryFilters{ImageCount: &shared.IntComparison{Eq: intPtr(5)}}, []string{"a"}},
		{"unrated count gte", shared.DirectoryFilters{UnratedCount: &shared.IntComparison{Gte: intPtr(2)}}, []string{"a", "c"}},
		{"and combination", shared.DirectoryFilters{IsCompleted: boolPtr(true), HasChild: boolPtr(true), ImageCount: &shared.IntComparison{Gte: intPtr(1)}}, []string{"a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edges := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), tc.filter, ascending(), nil))
			assertSameIDs(t, edges, tc.want...)
		})
	}
}

func TestTraverse_FrozenPrefixNotRefilteredAndMissingOrFailedKnown(t *testing.T) {
	g := newFakeGateway()
	a := g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	g.views[a] = directorynavigation.NewDirectoryView(a, "a", false, true, 1, 0, nil)
	g.views[scalar.ToID("c")] = directorynavigation.NewDirectoryView(scalar.ToID("c"), "c", false, true, 1, 0, nil)
	g.missing[scalar.ToID("b")] = true
	svc, cleanup := newTestService(g)
	defer cleanup()

	filter := shared.DirectoryFilters{HasChild: boolPtr(true)}
	first := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), nil), 1)
	assertSameIDs(t, first, "a")
	// 冻结后目录视图发生变化，不影响冻结成员及其回退读取
	g.views[a] = directorynavigation.NewDirectoryView(a, "a", false, false, 0, 0, nil)
	next := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), &first[0].Cursor))
	assertSameIDs(t, next, "c")
	previous := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, descending(), &next[0].Cursor))
	assertSameIDs(t, previous, "a")

	g.errors[scalar.ToID("c")] = errors.New("inspect exploded")
	err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), nil))
	if err == nil || err.Error() != "inspect exploded" {
		t.Fatalf("expected propagated inspect error, got %v", err)
	}
}

func TestTraverse_CursorValidationAndErrorCodes(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	svc, cleanup := newTestService(g)
	defer cleanup()
	first := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 1)
	cursor := first[0].Cursor

	invalid := shared.DirectoryNavigationCursor("not-a-cursor")
	natural := shared.DirectoryNavigationCursor("61")
	for _, c := range []shared.DirectoryNavigationCursor{invalid, natural} {
		if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &c)); apperror.ErrCode(err) != directorynavigation.CodeCursorInvalid {
			t.Fatalf("cursor %q error = %v, want %s", c, err, directorynavigation.CodeCursorInvalid)
		}
	}
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("other"), shared.DirectoryFilters{}, ascending(), &cursor)); apperror.ErrCode(err) != directorynavigation.CodeCursorMismatch {
		t.Fatalf("wrong parent error = %v", err)
	}
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{Query: "b"}, ascending(), &cursor)); apperror.ErrCode(err) != directorynavigation.CodeCursorMismatch {
		t.Fatalf("wrong filter error = %v", err)
	}
	naturalOrder := progressive(shared.DirectoryOrderFieldNatural, shared.OrderDirectionAsc)
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, naturalOrder, nil)); apperror.ErrCode(err) != directorynavigation.CodeOrderInvalid {
		t.Fatalf("natural order error = %v", err)
	}
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, naturalOrder, &cursor)); apperror.ErrCode(err) != directorynavigation.CodeOrderInvalid {
		t.Fatalf("natural cursor order error = %v", err)
	}

	otherGateway := newFakeGateway()
	otherGateway.add("a", "parent", nil)
	otherSvc, otherCleanup := newTestService(otherGateway, func(o *directorynavigation.Options) {
		base := nextID()
		o.NextID = func() uint64 { return 1000 + base() }
	})
	defer otherCleanup()
	if err := collectErr(otherSvc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &cursor)); apperror.ErrCode(err) != directorynavigation.CodeCursorExpired {
		t.Fatalf("cursor from expired navigation error = %v", err)
	}
}

func TestTraverse_IdleExpiryRefreshAndGroupCleanup(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	clock := &manualClock{now: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)}
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) {
		o.Now = clock.Now
		o.IdleTTL = time.Hour
	})
	defer cleanup()

	firstA := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 1)
	assertSameIDs(t, firstA, "a")
	clock.Advance(30 * time.Minute)
	afterA := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &firstA[0].Cursor))
	assertSameIDs(t, afterA, "b", "c")
	clock.Advance(40 * time.Minute)

	// 新建同组导航只清理已过期导航，仍活跃的 A 保留且可继续使用
	firstB := takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 1)
	assertSameIDs(t, firstB, "a")
	if firstB[0].Cursor == firstA[0].Cursor {
		t.Fatal("new navigation should issue its own cursor")
	}
	continueA := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &firstA[0].Cursor))
	assertSameIDs(t, continueA, "b", "c")
	if continueA[0].Cursor != afterA[0].Cursor {
		t.Fatal("cursor of frozen item should stay stable")
	}

	clock.Advance(2 * time.Hour)
	// 触发同组清理，使 A 过期移除
	_ = takeEdges(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil), 1)
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &firstA[0].Cursor)); apperror.ErrCode(err) != directorynavigation.CodeCursorExpired {
		t.Fatalf("expired cursor error = %v", err)
	}
}

func TestTraverse_BackgroundScanResultsDoNotExtendIdleLife(t *testing.T) {
	g := newFakeGateway()
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	sched := newQueuedScheduler()
	clock := &manualClock{now: time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)}
	svc, cleanup := newTestService(g, func(o *directorynavigation.Options) {
		o.Scheduler = sched
		o.Now = clock.Now
		o.IdleTTL = time.Hour
	})
	defer cleanup()

	ch := nextEdgeAsync(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	sched.waitSubmitted(t, 2)
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	first := waitEdge(t, ch)
	assertSameIDs(t, []shared.DirectoryNavigationEdge{first}, "a")
	clock.Advance(30 * time.Minute)
	if !sched.runNext() {
		t.Fatal("missing inspect task")
	}
	clock.Advance(31 * time.Minute)
	if err := collectErr(svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), &first.Cursor)); apperror.ErrCode(err) != directorynavigation.CodeCursorExpired {
		t.Fatalf("cursor should expire based on client activity only, got %v", err)
	}
}

func TestDirectoryViewAndSharedInputsAreDefensivelyCopied(t *testing.T) {
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	input := t1
	view := directorynavigation.NewDirectoryView(scalar.ToID("x"), "x", true, true, 3, 1, &input)
	input = input.Add(time.Hour)
	if got := view.LatestImageTime(); got == nil || !got.Equal(t1) {
		t.Fatalf("constructor must copy latest image time, got %v", got)
	}
	got := view.LatestImageTime()
	*got = got.Add(2 * time.Hour)
	if again := view.LatestImageTime(); again == nil || !again.Equal(t1) {
		t.Fatalf("getter must return copy, got %v", again)
	}

	g := newFakeGateway()
	a := scalar.ToID("a")
	b := scalar.ToID("b")
	c := scalar.ToID("c")
	g.add("a", "parent", nil)
	g.add("b", "parent", nil)
	g.add("c", "parent", nil)
	g.views[a] = directorynavigation.NewDirectoryView(a, "a", true, false, 1, 0, nil)
	g.views[b] = directorynavigation.NewDirectoryView(b, "b", false, false, 1, 0, nil)
	g.views[c] = directorynavigation.NewDirectoryView(c, "c", true, false, 1, 0, nil)
	svc, cleanup := newTestService(g)
	defer cleanup()
	completed := true
	filter := shared.DirectoryFilters{ID: []scalar.ID{a, c}, Query: "", IsCompleted: &completed}
	seq := svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), nil)
	// 调用方在迭代开始前修改输入的切片、指针和查询串，不得影响已捕获的筛选定义
	filter.ID[0] = b
	completed = false
	filter.Query = "zzz"
	first := takeEdges(t, seq, 1)
	assertSameIDs(t, first, "a")
	rest := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{ID: []scalar.ID{a, c}, IsCompleted: boolPtr(true)}, ascending(), &first[0].Cursor))
	assertSameIDs(t, rest, "c")
}
