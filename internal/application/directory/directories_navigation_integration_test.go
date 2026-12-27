package directory

import (
	"context"
	"testing"
	"time"

	"main/internal/apperror"
	"main/internal/domain/directory"
	"main/internal/domain/directorynavigation"
	"main/internal/domain/relpath"
	"main/internal/scalar"
	"main/internal/shared"

	"go.uber.org/zap"
)

type syncNavScheduler struct{}

func (syncNavScheduler) Submit(task func()) error {
	task()
	return nil
}

type integrationNavGateway struct {
	children map[scalar.ID][]scalar.ID
	views    map[scalar.ID]directorynavigation.DirectoryView
}

func (g *integrationNavGateway) Children(_ context.Context, parentID scalar.ID) ([]scalar.ID, error) {
	return append([]scalar.ID(nil), g.children[parentID]...), nil
}

func (g *integrationNavGateway) Inspect(_ context.Context, directoryID scalar.ID) (directorynavigation.DirectoryView, error) {
	return g.views[directoryID], nil
}

type progressiveTestEnv struct {
	handler *Handler
	repo    *listingRepository
	parent  *directory.Directory
	order   shared.DirectoryOrderBy
}

func newProgressiveTestEnv(t *testing.T) progressiveTestEnv {
	t.Helper()
	logger := zap.NewNop()
	repo := &listingRepository{mockRepository: mockRepository{dirs: make(map[relpath.Path]*directory.Directory)}, names: []string{"a", "b", "c"}}
	watcher := &mockWatcher{}
	pub := &mockFileChangedPub{ch: make(chan *directory.FileChangedEvent, 10)}
	dirSvc, cleanupDir := directory.NewService(watcher, pub, testRootDir, repo, &mockRenamer{}, logger)
	t.Cleanup(cleanupDir)
	parent := mustDir(t, "parent")
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	gw := &integrationNavGateway{children: map[scalar.ID][]scalar.ID{}, views: map[scalar.ID]directorynavigation.DirectoryView{}}
	for i, name := range []string{"a", "b", "c"} {
		dir := mustDir(t, "parent/"+name)
		timeValue := t1.Add(time.Duration(i) * time.Hour)
		gw.children[parent.ID()] = append(gw.children[parent.ID()], dir.ID())
		gw.views[dir.ID()] = directorynavigation.NewDirectoryView(dir.ID(), "parent/"+name, false, false, 1, 0, &timeValue)
	}
	var nextID uint64
	closedBudget := make(chan time.Time)
	close(closedBudget)
	navSvc, cleanupNav := directorynavigation.NewService(directorynavigation.Options{
		Gateway:       gw,
		Scheduler:     syncNavScheduler{},
		Shuffle:       func(int, func(int, int)) {},
		Now:           func() time.Time { return t1 },
		After:         func(time.Duration) <-chan time.Time { return closedBudget },
		NextID:        func() uint64 { nextID++; return nextID },
		IdleTTL:       time.Hour,
		InitialBudget: time.Millisecond,
	})
	t.Cleanup(cleanupNav)
	h := NewHandler(logger, noopAnalyzer{}, NewDTOFactory(nil), directory.NewFilterBuilder(), repo, dirSvc, pub, navSvc)
	return progressiveTestEnv{
		handler: h,
		repo:    repo,
		parent:  parent,
		order:   shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldProgressiveLatestImageTime, Direction: shared.OrderDirectionAsc},
	}
}

func TestDirectoriesV2_ProgressiveIntegratesWithNavigationDomain(t *testing.T) {
	env := newProgressiveTestEnv(t)
	h := env.handler
	order := env.order
	first := 2
	page, err := h.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if got := nodeRelPaths(page); len(got) != 2 || got[0] != "parent/a" || got[1] != "parent/b" {
		t.Fatalf("first page = %v", got)
	}
	next := page.PageInfo.EndCursor
	one := 1
	second, err := h.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, &one, &next, nil, nil)
	if err != nil {
		t.Fatalf("after page: %v", err)
	}
	if got := nodeRelPaths(second); len(got) != 1 || got[0] != "parent/c" {
		t.Fatalf("after page = %v", got)
	}
	if !second.PageInfo.HasPreviousPage {
		t.Fatal("after page should have previous items")
	}
	end := second.Edges[0].Cursor
	empty, err := h.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, &one, &end, nil, nil)
	if err != nil {
		t.Fatalf("after end: %v", err)
	}
	if len(empty.Edges) != 0 || empty.PageInfo.HasNextPage {
		t.Fatalf("after end should be empty without next page: %+v", empty.PageInfo)
	}
	two := 2
	previous, err := h.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, nil, nil, &two, &end)
	if err != nil {
		t.Fatalf("before page: %v", err)
	}
	if got := nodeRelPaths(previous); len(got) != 2 || got[0] != "parent/a" || got[1] != "parent/b" {
		t.Fatalf("before page = %v", got)
	}
	if previous.Edges[1].Cursor != page.Edges[1].Cursor {
		t.Fatal("frozen cursor must be stable across forward and backward reads")
	}
	descending := shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldProgressiveLatestImageTime, Direction: shared.OrderDirectionDesc}
	descPage, err := h.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &descending, &two, nil, nil, nil)
	if err != nil {
		t.Fatalf("descending first page: %v", err)
	}
	if got := nodeRelPaths(descPage); len(got) != 2 || got[0] != "parent/c" || got[1] != "parent/b" {
		t.Fatalf("descending first page = %v", got)
	}
}

func TestDirectoriesV2_ProgressiveCursorDirectionMismatchIsRejected(t *testing.T) {
	env := newProgressiveTestEnv(t)
	order := env.order
	first := 2
	page, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	cursorB := page.Edges[1].Cursor
	opposite := shared.DirectoryOrderBy{Field: order.Field, Direction: shared.OrderDirectionDesc}
	one := 1
	if _, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &opposite, &one, &cursorB, nil, nil); apperror.ErrCode(err) != directorynavigation.CodeCursorMismatch {
		t.Fatalf("after with opposite direction error = %v, want cursor mismatch", err)
	}
	if _, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &opposite, nil, nil, &one, &cursorB); apperror.ErrCode(err) != directorynavigation.CodeCursorMismatch {
		t.Fatalf("before with opposite direction error = %v, want cursor mismatch", err)
	}
	// 同创建方向配合 before 仍是合法回退
	previous, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, nil, nil, &one, &cursorB)
	if err != nil {
		t.Fatalf("valid before: %v", err)
	}
	if got := nodeRelPaths(previous); len(got) != 1 || got[0] != "parent/a" {
		t.Fatalf("valid before = %v", got)
	}
}

func TestDirectoriesV2_FrozenDeletedDirectoryReturnsNotFound(t *testing.T) {
	env := newProgressiveTestEnv(t)
	order := env.order
	all := 3
	page, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, &all, nil, nil, nil)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	cursorA, cursorB, cursorC := page.Edges[0].Cursor, page.Edges[1].Cursor, page.Edges[2].Cursor
	// 目录 b 从磁盘消失：冻结位置保留，但解析为节点时必须返回目录不存在错误
	env.repo.names = []string{"a", "c"}
	one := 1
	if _, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, &one, &cursorA, nil, nil); apperror.ErrCode(err) != "NOT_FOUND" {
		t.Fatalf("after cursor before deleted frozen item error = %v, want NOT_FOUND", err)
	}
	two := 2
	if _, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{}, &order, nil, nil, &two, &cursorC); apperror.ErrCode(err) != "NOT_FOUND" {
		t.Fatalf("before returning deleted frozen item error = %v, want NOT_FOUND", err)
	}
	_ = cursorB
}

func TestDirectoriesV2_NaturalAppliesDirectoryViewFilters(t *testing.T) {
	env := newProgressiveTestEnv(t)
	trueValue := true
	first := 10
	page, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{HasChild: &trueValue}, nil, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("natural asc filtered: %v", err)
	}
	if len(page.Edges) != 0 {
		t.Fatalf("natural asc hasChild=true should inspect and filter leaf dirs, got %v", nodeRelPaths(page))
	}
	desc := shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldNatural, Direction: shared.OrderDirectionDesc}
	descPage, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{HasChild: &trueValue}, &desc, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("natural desc filtered: %v", err)
	}
	if len(descPage.Edges) != 0 {
		t.Fatalf("natural desc hasChild=true should inspect and filter leaf dirs, got %v", nodeRelPaths(descPage))
	}
	falseValue := false
	all, err := env.handler.DirectoriesV2(context.Background(), env.parent.ID(), shared.DirectoryFilters{HasChild: &falseValue}, &desc, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("natural desc leaf filter: %v", err)
	}
	if got := nodeRelPaths(all); len(got) != 3 || got[0] != "parent/c" || got[1] != "parent/b" || got[2] != "parent/a" {
		t.Fatalf("natural desc leaf filter = %v", got)
	}
}
