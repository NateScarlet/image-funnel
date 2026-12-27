package directorynavigation

import (
	"testing"

	"main/internal/scalar"
	"main/internal/shared"
)

func TestNormalizedFiltersKey_NoBoundaryCollisions(t *testing.T) {
	one, twentyThree := 1, 23
	twelve, three := 12, 3
	first := normalizeFilters(shared.DirectoryFilters{ImageCount: &shared.IntComparison{Gte: &one, Lte: &twentyThree}})
	second := normalizeFilters(shared.DirectoryFilters{ImageCount: &shared.IntComparison{Gte: &twelve, Lte: &three}})
	if first.key() == second.key() {
		t.Fatalf("different comparisons must not share group key: %q", first.key())
	}

	equivalent := normalizeFilters(shared.DirectoryFilters{ImageCount: &shared.IntComparison{Gte: &one, Lte: &twentyThree}})
	if first.key() != equivalent.key() {
		t.Fatalf("equivalent filters should share key: %q != %q", first.key(), equivalent.key())
	}

	id := scalar.ToID("a")
	nilIDs := normalizeFilters(shared.DirectoryFilters{})
	emptyIDs := normalizeFilters(shared.DirectoryFilters{ID: []scalar.ID{}})
	idSet := normalizeFilters(shared.DirectoryFilters{ID: []scalar.ID{id}})
	if nilIDs.key() == emptyIDs.key() || emptyIDs.key() == idSet.key() || nilIDs.key() == idSet.key() {
		t.Fatalf("distinct ID modes must have distinct keys: %q %q %q", nilIDs.key(), emptyIDs.key(), idSet.key())
	}

	selectionA := normalizeFilters(shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowCompleted: true, MinUnratedCount: 2}})
	selectionB := normalizeFilters(shared.DirectoryFilters{Selection: &shared.DirectorySelectionFilter{ShowSmallUnrated: true, MinUnratedCount: 2}})
	if selectionA.key() == selectionB.key() {
		t.Fatalf("different selection filters must not share key: %q", selectionA.key())
	}

	browseA := normalizeFilters(shared.DirectoryFilters{Browse: &shared.DirectoryBrowseFilter{ShowUncompleted: true, MaxUnratedCount: 2}})
	browseB := normalizeFilters(shared.DirectoryFilters{Browse: &shared.DirectoryBrowseFilter{ShowLargeUnrated: true, MaxUnratedCount: 2}})
	if browseA.key() == browseB.key() {
		t.Fatalf("different browse filters must not share key: %q", browseA.key())
	}
}
