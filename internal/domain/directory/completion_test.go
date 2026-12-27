package directory

import (
	"testing"

	"main/internal/shared"
)

func TestIsCompleted_UsesOwnEffectiveSessionConfig(t *testing.T) {
	statsWith := func(subdirs, images int, ratings map[int]int) *Stats {
		return NewStats(images, subdirs, nil, ratings)
	}
	cases := []struct {
		name  string
		state *shared.DirectoryStateDTO
		stats *Stats
		want  bool
	}{
		{"no state leaf single image", nil, statsWith(0, 1, map[int]int{0: 1}), true},
		{"no state with child", nil, statsWith(1, 1, map[int]int{0: 1}), false},
		{"no state two images", nil, statsWith(0, 2, map[int]int{0: 2}), false},
		{"no state empty", nil, statsWith(0, 0, map[int]int{}), false},
		{"state without last session", &shared.DirectoryStateDTO{}, statsWith(0, 1, map[int]int{5: 1}), true},
		{"any rating kept within target", &shared.DirectoryStateDTO{LastSession: &shared.DirectoryStateLastSessionDTO{TargetKeep: 3}}, statsWith(2, 3, map[int]int{0: 1, 5: 2}), true},
		{"any rating over target", &shared.DirectoryStateDTO{LastSession: &shared.DirectoryStateLastSessionDTO{TargetKeep: 2}}, statsWith(0, 3, map[int]int{0: 1, 5: 2}), false},
		{"rating subset within target", &shared.DirectoryStateDTO{LastSession: &shared.DirectoryStateLastSessionDTO{TargetKeep: 2, Filter: shared.ImageFilters{Rating: []int{5}}}}, statsWith(0, 5, map[int]int{0: 3, 5: 2}), true},
		{"rating subset over target", &shared.DirectoryStateDTO{LastSession: &shared.DirectoryStateLastSessionDTO{TargetKeep: 1, Filter: shared.ImageFilters{Rating: []int{5}}}}, statsWith(0, 5, map[int]int{0: 3, 5: 2}), false},
		{"non nil empty rating matches none", &shared.DirectoryStateDTO{LastSession: &shared.DirectoryStateLastSessionDTO{TargetKeep: 0, Filter: shared.ImageFilters{Rating: []int{}}}}, statsWith(0, 5, map[int]int{0: 5}), true},
		{"completion ignores child directories", &shared.DirectoryStateDTO{LastSession: &shared.DirectoryStateLastSessionDTO{TargetKeep: 1, Filter: shared.ImageFilters{Rating: []int{5}}}}, statsWith(4, 5, map[int]int{0: 4, 5: 1}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsCompleted(tc.state, tc.stats); got != tc.want {
				t.Fatalf("IsCompleted = %v, want %v", got, tc.want)
			}
		})
	}
}
