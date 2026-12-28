package directory

import (
	"strings"

	"main/internal/shared"
	"main/internal/util"
)

func NewFilterBuilder() *FilterBuilder {
	return &FilterBuilder{}
}

type FilterBuilder struct {
}

func (fb *FilterBuilder) Build(filters shared.DirectoryFilters) func(*Directory) bool {
	var b util.FilterBuilder[*Directory]
	if v := filters.ID; v != nil {
		var m = util.AddToSet(nil, v...)
		b.Add(func(dir *Directory) bool {
			return m.Has(dir.ID())
		})
	}
	if filters.Query != "" {
		query := strings.ToLower(strings.TrimSpace(filters.Query))
		b.Add(func(dir *Directory) bool {
			name := strings.ToLower(dir.relPath.Base())
			return strings.Contains(name, query)
		})
	}
	return b.Build()
}

// BuildViews 按目录视图字段构建最终筛选闭包；提供的字段按 AND 组合，省略字段不限制。
// 目录完成度与派生可见资格均由目录领域字段判定，应用层只负责提供读取到的视图。
func (fb *FilterBuilder) BuildViews(filters shared.DirectoryFilters) func(DirectoryView) bool {
	var b util.FilterBuilder[DirectoryView]
	if v := filters.ID; v != nil {
		var m = util.AddToSet(nil, v...)
		b.Add(func(view DirectoryView) bool {
			_, ok := m[view.ID()]
			return ok
		})
	}
	if filters.Query != "" {
		query := strings.ToLower(strings.TrimSpace(filters.Query))
		b.Add(func(view DirectoryView) bool {
			name := baseName(view.RelPath())
			return strings.Contains(strings.ToLower(name), query)
		})
	}
	if v := filters.IsCompleted; v != nil {
		b.Add(func(view DirectoryView) bool {
			return view.IsCompleted() == *v
		})
	}
	if v := filters.HasChild; v != nil {
		b.Add(func(view DirectoryView) bool {
			return view.HasChild() == *v
		})
	}
	if v := filters.ImageCount; v != nil {
		b.Add(func(view DirectoryView) bool {
			return matchesIntComparison(view.ImageCount(), v)
		})
	}
	if v := filters.UnratedCount; v != nil {
		b.Add(func(view DirectoryView) bool {
			return matchesIntComparison(view.UnratedCount(), v)
		})
	}
	if v := filters.Selection; v != nil {
		selection := *v
		b.Add(func(view DirectoryView) bool {
			// selection 对所有目录统一生效；含子目录的目录仅通过显式的 HasChild 条件作为选择器额外展示项。
			completedAllowed := selection.ShowCompleted || !view.IsCompleted()
			smallUnratedAllowed := selection.ShowSmallUnrated || view.UnratedCount() >= selection.MinUnratedCount
			return completedAllowed && smallUnratedAllowed
		})
	}
	if v := filters.Browse; v != nil {
		browse := *v
		b.Add(func(view DirectoryView) bool {
			if view.HasChild() {
				return true
			}
			completedAllowed := browse.ShowUncompleted || view.IsCompleted()
			largeUnratedAllowed := browse.ShowLargeUnrated || view.UnratedCount() <= browse.MaxUnratedCount
			return completedAllowed && largeUnratedAllowed
		})
	}
	return b.Build()
}

func matchesIntComparison(value int, comparison *shared.IntComparison) bool {
	if comparison == nil {
		return true
	}
	if comparison.Eq != nil && value != *comparison.Eq {
		return false
	}
	if comparison.Gte != nil && value < *comparison.Gte {
		return false
	}
	if comparison.Lte != nil && value > *comparison.Lte {
		return false
	}
	return true
}

func baseName(relPath string) string {
	normalized := strings.ReplaceAll(relPath, "\\", "/")
	normalized = strings.TrimRight(normalized, "/")
	if i := strings.LastIndexByte(normalized, '/'); i >= 0 {
		return normalized[i+1:]
	}
	return normalized
}
