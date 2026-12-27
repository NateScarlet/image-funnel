package directorynavigation_test

import (
	"context"
	"iter"
	"testing"
	"time"

	"main/internal/apperror"
	"main/internal/domain/directorynavigation"
	"main/internal/scalar"
	"main/internal/shared"
)

// #region 测试替身

type inlineScheduler struct{}

func (inlineScheduler) Submit(task func()) error {
	task()
	return nil
}

type fakeGateway struct {
	children      map[scalar.ID][]scalar.ID
	views         map[scalar.ID]directorynavigation.DirectoryView
	missing       map[scalar.ID]bool
	errors        map[scalar.ID]error
	childrenCalls int
	inspectCalls  int
}

func newFakeGateway() *fakeGateway {
	return &fakeGateway{
		children: map[scalar.ID][]scalar.ID{},
		views:    map[scalar.ID]directorynavigation.DirectoryView{},
		missing:  map[scalar.ID]bool{},
		errors:   map[scalar.ID]error{},
	}
}

func (g *fakeGateway) Children(_ context.Context, parentID scalar.ID) ([]scalar.ID, error) {
	g.childrenCalls++
	return append([]scalar.ID(nil), g.children[parentID]...), nil
}

func (g *fakeGateway) Inspect(_ context.Context, directoryID scalar.ID) (directorynavigation.DirectoryView, error) {
	g.inspectCalls++
	if err := g.errors[directoryID]; err != nil {
		return directorynavigation.DirectoryView{}, err
	}
	if g.missing[directoryID] {
		return directorynavigation.DirectoryView{}, apperror.New("NOT_FOUND", "directory not found", "目录不存在")
	}
	return g.views[directoryID], nil
}

func (g *fakeGateway) add(id, parent string, latest *time.Time) scalar.ID {
	dirID := scalar.ToID(id)
	parentID := scalar.ToID(parent)
	g.children[parentID] = append(g.children[parentID], dirID)
	g.views[dirID] = directorynavigation.NewDirectoryView(dirID, id, false, false, 1, 0, latest)
	return dirID
}

func identityShuffle(n int, swap func(i, j int)) {}

func immediateAfter(time.Duration) <-chan time.Time {
	ch := make(chan time.Time)
	close(ch)
	return ch
}

func fixedNow(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func nextID() func() uint64 {
	var id uint64
	return func() uint64 { id++; return id }
}

func newTestService(g directorynavigation.DirectoryGateway, opts ...func(*directorynavigation.Options)) (directorynavigation.Service, func()) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	o := directorynavigation.Options{
		Gateway:       g,
		Scheduler:     inlineScheduler{},
		Shuffle:       identityShuffle,
		Now:           fixedNow(t0),
		After:         immediateAfter,
		NextID:        nextID(),
		IdleTTL:       time.Hour,
		InitialBudget: time.Millisecond,
	}
	for _, apply := range opts {
		apply(&o)
	}
	return directorynavigation.NewService(o)
}

func collect(t *testing.T, seq iter.Seq2[shared.DirectoryNavigationEdge, error]) []shared.DirectoryNavigationEdge {
	t.Helper()
	var edges []shared.DirectoryNavigationEdge
	for edge, err := range seq {
		if err != nil {
			t.Fatalf("traverse: %v", err)
		}
		edges = append(edges, edge)
	}
	return edges
}

func collectErr(seq iter.Seq2[shared.DirectoryNavigationEdge, error]) error {
	for _, err := range seq {
		if err != nil {
			return err
		}
	}
	return nil
}

func progressive(field shared.DirectoryOrderField, direction shared.OrderDirection) shared.DirectoryOrderBy {
	return shared.DirectoryOrderBy{Field: field, Direction: direction}
}

func ascending() shared.DirectoryOrderBy {
	return progressive(shared.DirectoryOrderFieldProgressiveLatestImageTime, shared.OrderDirectionAsc)
}

func descending() shared.DirectoryOrderBy {
	return progressive(shared.DirectoryOrderFieldProgressiveLatestImageTime, shared.OrderDirectionDesc)
}

func ids(edges []shared.DirectoryNavigationEdge) []string {
	got := make([]string, len(edges))
	for i, edge := range edges {
		got[i] = edge.DirectoryID.String()
	}
	return got
}

func assertSameIDs(t *testing.T, edges []shared.DirectoryNavigationEdge, expected ...string) {
	t.Helper()
	want := make([]string, len(expected))
	for i, id := range expected {
		want[i] = scalar.ToID(id).String()
	}
	got := ids(edges)
	if len(got) != len(want) {
		t.Fatalf("edges = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("edges = %v, want %v", got, want)
		}
	}
}

// #endregion

func TestTraverse_NewNavigationSortsInspectedByLatestImageTime(t *testing.T) {
	g := newFakeGateway()
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Hour)
	t3 := t1.Add(time.Hour)
	g.add("a", "parent", &t1)
	g.add("b", "parent", &t2)
	g.add("c", "parent", &t3)
	svc, cleanup := newTestService(g)
	defer cleanup()

	edges := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, ascending(), nil))
	assertSameIDs(t, edges, "a", "c", "b")
	seen := map[shared.DirectoryNavigationCursor]bool{}
	for _, edge := range edges {
		if edge.Cursor == "" {
			t.Fatal("cursor must not be empty")
		}
		if seen[edge.Cursor] {
			t.Fatalf("duplicate cursor %q", edge.Cursor)
		}
		seen[edge.Cursor] = true
	}

	reversed := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), shared.DirectoryFilters{}, descending(), nil))
	assertSameIDs(t, reversed, "b", "c", "a")
}
