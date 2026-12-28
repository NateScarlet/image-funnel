package directorynavigation_test

import (
	"context"
	"testing"

	"main/internal/domain/directorynavigation"
	"main/internal/scalar"
	"main/internal/shared"
)

func TestTraverse_DerivedVisibilityFilters(t *testing.T) {
	g := newFakeGateway()
	// a: 叶子 已完成 未评级5；b: 叶子 未完成 未评级0；c: 叶子 未完成 未评级5；
	// d: 有子目录 已完成 未评级0；e: 有子目录 未完成 未评级5
	views := []struct {
		id        string
		completed bool
		hasChild  bool
		unrated   int
	}{
		{"a", true, false, 5},
		{"b", false, false, 0},
		{"c", false, false, 5},
		{"d", true, true, 0},
		{"e", false, true, 5},
	}
	for _, v := range views {
		dirID := scalar.ToID(v.id)
		g.add(v.id, "parent", nil)
		g.views[dirID] = directorynavigation.NewDirectoryView(dirID, v.id, v.completed, v.hasChild, 1, v.unrated, nil)
	}
	svc, cleanup := newTestService(g)
	defer cleanup()

	cases := []struct {
		name   string
		filter shared.DirectoryFilters
		want   []string
	}{
		{"selection hide completed and small unrated", shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: false, ShowSmallUnrated: false, MinUnratedCount: 2}}, []string{"c", "e"}},
		{"selection show completed", shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: true, ShowSmallUnrated: false, MinUnratedCount: 2}}, []string{"a", "c", "e"}},
		{"selection show small unrated", shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: false, ShowSmallUnrated: true, MinUnratedCount: 2}}, []string{"b", "c", "e"}},
		{"selection show both", shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: true, ShowSmallUnrated: true, MinUnratedCount: 2}}, []string{"a", "b", "c", "d", "e"}},
		{"browse hide uncompleted and large unrated", shared.DirectoryFilters{Browse: &shared.DirectoryBrowseFilter{ShowUncompleted: false, ShowLargeUnrated: false, MaxUnratedCount: 2}}, []string{"d", "e"}},
		{"browse show uncompleted", shared.DirectoryFilters{Browse: &shared.DirectoryBrowseFilter{ShowUncompleted: true, ShowLargeUnrated: false, MaxUnratedCount: 2}}, []string{"b", "d", "e"}},
		{"browse show large unrated", shared.DirectoryFilters{Browse: &shared.DirectoryBrowseFilter{ShowUncompleted: false, ShowLargeUnrated: true, MaxUnratedCount: 2}}, []string{"a", "d", "e"}},
		{"browse show both", shared.DirectoryFilters{Browse: &shared.DirectoryBrowseFilter{ShowUncompleted: true, ShowLargeUnrated: true, MaxUnratedCount: 2}}, []string{"a", "b", "c", "d", "e"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edges := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), tc.filter, ascending(), nil))
			assertSameIDs(t, edges, tc.want...)
		})
	}
}

func TestTraverse_SelectionShowCompletedIncludesCompletedChildDirectory(t *testing.T) {
	g := newFakeGateway()
	dirID := g.add("a", "parent", nil)
	g.views[dirID] = directorynavigation.NewDirectoryView(dirID, "a", true, true, 1, 5, nil)
	svc, cleanup := newTestService(g)
	defer cleanup()

	filter := shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: true, ShowSmallUnrated: false, MinUnratedCount: 2}}
	edges := collect(t, svc.Traverse(context.Background(), scalar.ToID("parent"), filter, ascending(), nil))
	assertSameIDs(t, edges, "a")
}
