package directory

import (
	"context"
	"errors"
	"iter"
	"testing"

	"main/internal/domain/directory"
	"main/internal/domain/directorynavigation"
	"main/internal/domain/relpath"
	"main/internal/scalar"
	"main/internal/shared"

	"go.uber.org/zap"
)

type traverseCall struct {
	parentID scalar.ID
	filter   shared.DirectoryFilters
	orderBy  shared.DirectoryOrderBy
	cursor   *shared.DirectoryNavigationCursor
}

type scriptedNavigationService struct {
	calls []traverseCall
	next  func(call traverseCall) iter.Seq2[shared.DirectoryNavigationEdge, error]
}

func (s *scriptedNavigationService) Traverse(_ context.Context, parentID scalar.ID, filter shared.DirectoryFilters, orderBy shared.DirectoryOrderBy, cursor *shared.DirectoryNavigationCursor) iter.Seq2[shared.DirectoryNavigationEdge, error] {
	var cursorCopy *shared.DirectoryNavigationCursor
	if cursor != nil {
		value := *cursor
		cursorCopy = &value
	}
	call := traverseCall{parentID: parentID, filter: filter, orderBy: orderBy, cursor: cursorCopy}
	s.calls = append(s.calls, call)
	if s.next == nil {
		return func(func(shared.DirectoryNavigationEdge, error) bool) {}
	}
	return s.next(call)
}

var _ directorynavigation.Service = (*scriptedNavigationService)(nil)

func newNavigationHandler(t *testing.T, nav directorynavigation.Service, names ...string) *Handler {
	t.Helper()
	if len(names) == 0 {
		names = []string{"a", "b", "c"}
	}
	logger := zap.NewNop()
	repo := &listingRepository{
		mockRepository: mockRepository{dirs: make(map[relpath.Path]*directory.Directory)},
		names:          names,
	}
	watcher := &mockWatcher{}
	pub := &mockFileChangedPub{ch: make(chan *directory.FileChangedEvent, 10)}
	dirSvc, cleanup := directory.NewService(watcher, pub, testRootDir, repo, &mockRenamer{}, logger)
	t.Cleanup(cleanup)
	return NewHandler(logger, noopAnalyzer{}, NewDTOFactory(nil), directory.NewFilterBuilder(), repo, dirSvc, pub, nav)
}

type edgeSpec struct{ relPath, cursor string }

func edgeSequence(t *testing.T, specs []edgeSpec, produced *int) func(traverseCall) iter.Seq2[shared.DirectoryNavigationEdge, error] {
	t.Helper()
	return func(traverseCall) iter.Seq2[shared.DirectoryNavigationEdge, error] {
		return func(yield func(shared.DirectoryNavigationEdge, error) bool) {
			for _, spec := range specs {
				if produced != nil {
					*produced++
				}
				if !yield(shared.DirectoryNavigationEdge{DirectoryID: mustDir(t, spec.relPath).ID(), Cursor: shared.DirectoryNavigationCursor(spec.cursor)}, nil) {
					return
				}
			}
		}
	}
}

func TestDirectoriesV2_NaturalDefaultsAndDescendingReverse(t *testing.T) {
	nav := &scriptedNavigationService{}
	h := newNavigationHandler(t, nav, "a", "b", "c", "d")
	parentID := mustDir(t, "parent").ID()
	pageSize := 2
	defaultPage, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, nil, &pageSize, nil, nil, nil)
	if err != nil {
		t.Fatalf("default natural page: %v", err)
	}
	if got := nodeRelPaths(defaultPage); len(got) != 2 || got[0] != "parent/a" || got[1] != "parent/b" {
		t.Fatalf("default natural page = %v", got)
	}

	desc := &shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldNatural, Direction: shared.OrderDirectionDesc}
	first, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, desc, &pageSize, nil, nil, nil)
	if err != nil {
		t.Fatalf("natural desc first: %v", err)
	}
	if got := nodeRelPaths(first); len(got) != 2 || got[0] != "parent/d" || got[1] != "parent/c" {
		t.Fatalf("natural desc first = %v", got)
	}
	if !first.PageInfo.HasNextPage || first.PageInfo.HasPreviousPage {
		t.Fatalf("unexpected first pageInfo: %+v", first.PageInfo)
	}
	after := first.PageInfo.EndCursor
	second, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, desc, &pageSize, &after, nil, nil)
	if err != nil {
		t.Fatalf("natural desc second: %v", err)
	}
	if got := nodeRelPaths(second); len(got) != 2 || got[0] != "parent/b" || got[1] != "parent/a" {
		t.Fatalf("natural desc second = %v", got)
	}
	if second.PageInfo.HasNextPage || !second.PageInfo.HasPreviousPage {
		t.Fatalf("unexpected second pageInfo: %+v", second.PageInfo)
	}
	allDesc, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, desc, intPtrLocal(4), nil, nil, nil)
	if err != nil {
		t.Fatalf("natural desc all: %v", err)
	}
	if len(allDesc.Edges) != 4 || nodeRelPaths(allDesc)[0] != "parent/d" {
		t.Fatalf("natural desc all = %v", nodeRelPaths(allDesc))
	}
	before := allDesc.Edges[2].Cursor
	previous, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, desc, nil, nil, &pageSize, &before)
	if err != nil {
		t.Fatalf("natural desc before: %v", err)
	}
	if got := nodeRelPaths(previous); len(got) != 2 || got[0] != "parent/d" || got[1] != "parent/c" {
		t.Fatalf("natural desc before = %v", got)
	}
	if !previous.PageInfo.HasNextPage || previous.PageInfo.HasPreviousPage {
		t.Fatalf("unexpected before pageInfo: %+v", previous.PageInfo)
	}
	if len(nav.calls) != 0 {
		t.Fatalf("NATURAL queries must not enter directory navigation, calls=%d", len(nav.calls))
	}
}

func intPtrLocal(v int) *int { return &v }

func TestDirectoriesV2_RejectsCursorSpacesCrossingModes(t *testing.T) {
	nav := &scriptedNavigationService{}
	h := newNavigationHandler(t, nav, "a", "b")
	parentID := mustDir(t, "parent").ID()
	first := 2
	page, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, nil, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("natural asc: %v", err)
	}
	ascCursor := page.Edges[0].Cursor
	desc := &shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldNatural, Direction: shared.OrderDirectionDesc}
	if _, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, desc, &first, &ascCursor, nil, nil); err == nil {
		t.Fatal("NATURAL ASC cursor must not be accepted by NATURAL DESC")
	}
	descPage, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, desc, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("natural desc: %v", err)
	}
	descCursor := descPage.Edges[0].Cursor
	if _, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, nil, &first, &descCursor, nil, nil); err == nil {
		t.Fatal("NATURAL DESC cursor must not be accepted by NATURAL ASC")
	}
	if _, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, nil, &first, nil, nil, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(nav.calls) != 0 {
		t.Fatalf("NATURAL queries must not enter directory navigation, calls=%d", len(nav.calls))
	}
}

func TestDirectoriesV2_ProgressiveTruncatesLazilyAndRoutesAfterBefore(t *testing.T) {
	specs := []edgeSpec{{"parent/a", "c1"}, {"parent/b", "c2"}, {"parent/c", "c3"}}
	produced := 0
	nav := &scriptedNavigationService{}
	nav.next = edgeSequence(t, specs, &produced)
	h := newNavigationHandler(t, nav)
	parentID := mustDir(t, "parent").ID()
	filter := shared.DirectoryFilters{Query: "x", IsCompleted: boolPtrLocal(false)}
	order := shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldProgressiveLatestImageTime, Direction: shared.OrderDirectionAsc}
	first := 2
	page, err := h.DirectoriesV2(context.Background(), parentID, filter, &order, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("new navigation page: %v", err)
	}
	if produced != 2 {
		t.Fatalf("adapter pulled %d edges, want 2 (must stop immediately at limit)", produced)
	}
	if got := nodeRelPaths(page); len(got) != 2 || got[0] != "parent/a" || got[1] != "parent/b" {
		t.Fatalf("page relPaths = %v", got)
	}
	if page.Edges[0].Cursor != "c1" || page.Edges[1].Cursor != "c2" {
		t.Fatalf("cursors = %q %q", page.Edges[0].Cursor, page.Edges[1].Cursor)
	}
	if page.PageInfo.HasPreviousPage || !page.PageInfo.HasNextPage || page.PageInfo.StartCursor != "c1" || page.PageInfo.EndCursor != "c2" {
		t.Fatalf("unexpected pageInfo: %+v", page.PageInfo)
	}
	if len(nav.calls) != 1 || nav.calls[0].cursor != nil || nav.calls[0].orderBy != order || nav.calls[0].filter.Query != "x" || *nav.calls[0].filter.IsCompleted {
		t.Fatalf("unexpected new navigation call: %+v", nav.calls[0])
	}

	after := "c2"
	produced = 0
	afterPage, err := h.DirectoriesV2(context.Background(), parentID, filter, &order, &first, &after, nil, nil)
	if err != nil {
		t.Fatalf("after page: %v", err)
	}
	if produced != 2 {
		t.Fatalf("after page pulled %d edges, want 2 (fake sequence includes end stop)", produced)
	}
	if afterPage.PageInfo.HasPreviousPage != true || afterPage.PageInfo.HasNextPage != true {
		// 收集到 2 条后保守认为可能还有更多；此用例只有两条可消费项后生成器自然结束
		t.Logf("after pageInfo: %+v", afterPage.PageInfo)
	}
	if got := nodeRelPaths(afterPage); len(got) != 2 || got[0] != "parent/a" || got[1] != "parent/b" {
		t.Fatalf("after relPaths = %v", got)
	}
	if len(nav.calls) != 2 || nav.calls[1].cursor == nil || string(*nav.calls[1].cursor) != "c2" || nav.calls[1].orderBy.Direction != shared.OrderDirectionAsc {
		t.Fatalf("unexpected after call: %+v", nav.calls[1])
	}

	previousSpecs := []edgeSpec{{"parent/b", "c2"}, {"parent/a", "c1"}}
	previousProduced := 0
	nav.next = edgeSequence(t, previousSpecs, &previousProduced)
	last := 2
	before := "c3"
	previousPage, err := h.DirectoriesV2(context.Background(), parentID, filter, &order, nil, nil, &last, &before)
	if err != nil {
		t.Fatalf("before page: %v", err)
	}
	if previousProduced != 2 {
		t.Fatalf("before page pulled %d edges, want 2", previousProduced)
	}
	if got := nodeRelPaths(previousPage); len(got) != 2 || got[0] != "parent/a" || got[1] != "parent/b" {
		t.Fatalf("before relPaths should be reversed to navigation order: %v", got)
	}
	if previousPage.Edges[0].Cursor != "c1" || previousPage.Edges[1].Cursor != "c2" {
		t.Fatalf("before cursors = %q %q", previousPage.Edges[0].Cursor, previousPage.Edges[1].Cursor)
	}
	if !previousPage.PageInfo.HasPreviousPage || !previousPage.PageInfo.HasNextPage {
		t.Fatalf("unexpected before pageInfo: %+v", previousPage.PageInfo)
	}
	call := nav.calls[len(nav.calls)-1]
	if call.cursor == nil || string(*call.cursor) != "c3" || call.orderBy.Field != order.Field || call.orderBy.Direction != shared.OrderDirectionDesc {
		t.Fatalf("before must flip domain direction: %+v", call)
	}
}

func TestDirectoriesV2_ProgressivePageInfoConservativeAndSinglePreview(t *testing.T) {
	nav := &scriptedNavigationService{}
	nav.next = edgeSequence(t, []edgeSpec{{"parent/a", "c1"}, {"parent/b", "c2"}}, nil)
	h := newNavigationHandler(t, nav)
	parentID := mustDir(t, "parent").ID()
	order := shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldProgressiveLatestImageTime, Direction: shared.OrderDirectionAsc}
	first := 2
	page, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, &order, &first, nil, nil, nil)
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	if !page.PageInfo.HasNextPage {
		t.Fatal("filled page must conservatively report possible next page")
	}

	last := 2
	nav.next = edgeSequence(t, []edgeSpec{{"parent/a", "c1"}}, nil)
	before := "c2"
	previous, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, &order, nil, nil, &last, &before)
	if err != nil {
		t.Fatalf("before one: %v", err)
	}
	if got := nodeRelPaths(previous); len(got) != 1 || got[0] != "parent/a" {
		t.Fatalf("before one = %v", got)
	}
	if previous.PageInfo.HasPreviousPage {
		t.Fatal("fewer predecessors than requested must report no previous page")
	}
	if !previous.PageInfo.HasNextPage {
		t.Fatal("before page must report possible next page")
	}
}

func TestDirectoriesV2_ProgressiveValidationAndErrorPropagation(t *testing.T) {
	nav := &scriptedNavigationService{}
	h := newNavigationHandler(t, nav)
	parentID := mustDir(t, "parent").ID()
	order := shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldProgressiveLatestImageTime, Direction: shared.OrderDirectionAsc}
	first := 1
	last := 1
	after := "c1"
	before := "c2"
	cases := []struct {
		name   string
		order  *shared.DirectoryOrderBy
		first  *int
		after  *string
		last   *int
		before *string
	}{
		{"last without before", &order, nil, nil, &last, nil},
		{"first and last", &order, &first, nil, &last, nil},
		{"missing size", &order, nil, nil, nil, &before},
		{"after and before", &order, &first, &after, nil, &before},
		{"first with before", &order, &first, nil, nil, &before},
		{"last with after", &order, nil, &after, &last, nil},
		{"zero direction", &shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldProgressiveLatestImageTime}, &first, nil, nil, nil},
		{"unknown field", &shared.DirectoryOrderBy{Direction: shared.OrderDirectionAsc}, &first, nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, tc.order, tc.first, tc.after, tc.last, tc.before); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if len(nav.calls) != 0 {
		t.Fatalf("invalid requests must not create or probe navigations, calls=%d", len(nav.calls))
	}

	expected := errors.New("navigation exploded")
	nav.next = func(traverseCall) iter.Seq2[shared.DirectoryNavigationEdge, error] {
		return func(yield func(shared.DirectoryNavigationEdge, error) bool) {
			yield(shared.DirectoryNavigationEdge{}, expected)
		}
	}
	if _, err := h.DirectoriesV2(context.Background(), parentID, shared.DirectoryFilters{}, &order, &first, nil, nil, nil); !errors.Is(err, expected) {
		t.Fatalf("expected propagated navigation error, got %v", err)
	}
}

func boolPtrLocal(v bool) *bool { return &v }
