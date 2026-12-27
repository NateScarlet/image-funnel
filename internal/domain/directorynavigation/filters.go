package directorynavigation

import (
	"sort"
	"strconv"
	"strings"

	"main/internal/domain/directory"
	"main/internal/enum"
	"main/internal/scalar"
	"main/internal/shared"
)

// normalizedFilters 是领域内部持有的防御性副本，规范化用于分组清理与游标归属校验。
type normalizedFilters struct {
	ids          []scalar.ID
	idSet        map[scalar.ID]struct{}
	query        string
	isCompleted  *bool
	hasChild     *bool
	imageCount   *shared.IntComparison
	unratedCount *shared.IntComparison
	selection    *shared.DirectorySelectionFilter
	browse       *shared.DirectoryBrowseFilter
	matcher      func(directory.DirectoryView) bool
}

func normalizeFilters(f shared.DirectoryFilters) normalizedFilters {
	var n normalizedFilters
	if f.ID != nil {
		n.ids = append([]scalar.ID{}, f.ID...)
		sort.Slice(n.ids, func(i, j int) bool { return n.ids[i].String() < n.ids[j].String() })
		deduped := n.ids[:0]
		for _, id := range n.ids {
			if len(deduped) == 0 || deduped[len(deduped)-1] != id {
				deduped = append(deduped, id)
			}
		}
		n.ids = deduped
		n.idSet = make(map[scalar.ID]struct{}, len(n.ids))
		for _, id := range n.ids {
			n.idSet[id] = struct{}{}
		}
	}
	n.query = strings.ToLower(strings.TrimSpace(f.Query))
	n.isCompleted = copyBoolPtr(f.IsCompleted)
	n.hasChild = copyBoolPtr(f.HasChild)
	n.imageCount = copyIntComparison(f.ImageCount)
	n.unratedCount = copyIntComparison(f.UnratedCount)
	if f.Selection != nil {
		copied := *f.Selection
		n.selection = &copied
	}
	if f.Browse != nil {
		copied := *f.Browse
		n.browse = &copied
	}
	// 视图匹配委托目录领域统一 FilterBuilder；这里只持有防御性副本。
	n.matcher = directory.NewFilterBuilder().BuildViews(shared.DirectoryFilters{
		ID:           n.ids,
		Query:        n.query,
		IsCompleted:  n.isCompleted,
		HasChild:     n.hasChild,
		ImageCount:   n.imageCount,
		UnratedCount: n.unratedCount,
		Selection:    n.selection,
		Browse:       n.browse,
	})
	return n
}

func copyBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	copied := *v
	return &copied
}

func copyIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	copied := *v
	return &copied
}

func copyIntComparison(v *shared.IntComparison) *shared.IntComparison {
	if v == nil {
		return nil
	}
	return &shared.IntComparison{Eq: copyIntPtr(v.Eq), Gte: copyIntPtr(v.Gte), Lte: copyIntPtr(v.Lte)}
}

func (f normalizedFilters) matches(v DirectoryView) bool {
	return f.matcher(v)
}

// key 返回无歧义的规范化分组键：每个字段带标签与值边界，nil 与零值可区分。
func (f normalizedFilters) key() string {
	var b strings.Builder
	if f.ids == nil {
		b.WriteString("id:nil;")
	} else {
		b.WriteString("id:[")
		for _, id := range f.ids {
			b.WriteString(strconv.Itoa(len(id.String())))
			b.WriteByte(':')
			b.WriteString(id.String())
			b.WriteByte(';')
		}
		b.WriteString("];")
	}
	b.WriteString("q:")
	b.WriteString(strconv.Itoa(len(f.query)))
	b.WriteByte(':')
	b.WriteString(f.query)
	b.WriteByte(';')
	writeBoolPtr(&b, "done", f.isCompleted)
	writeBoolPtr(&b, "child", f.hasChild)
	writeComparison(&b, "images", f.imageCount)
	writeComparison(&b, "unrated", f.unratedCount)
	writeSelectionFilter(&b, f.selection)
	writeBrowseFilter(&b, f.browse)
	return b.String()
}

func writeBoolPtr(b *strings.Builder, name string, v *bool) {
	b.WriteString(name)
	b.WriteByte(':')
	if v == nil {
		b.WriteByte('-')
	} else if *v {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	b.WriteByte(';')
}

func writeComparison(b *strings.Builder, name string, v *shared.IntComparison) {
	b.WriteString(name)
	b.WriteByte(':')
	if v == nil {
		b.WriteString("nil;")
		return
	}
	writeIntPtr(b, v.Eq)
	writeIntPtr(b, v.Gte)
	writeIntPtr(b, v.Lte)
	b.WriteByte(';')
}

func writeIntPtr(b *strings.Builder, v *int) {
	if v == nil {
		b.WriteString("nil;")
		return
	}
	b.WriteString(strconv.Itoa(*v))
	b.WriteByte(';')
}

func writeSelectionFilter(b *strings.Builder, filter *shared.DirectorySelectionFilter) {
	b.WriteString("selection:")
	if filter == nil {
		b.WriteString("nil;")
		return
	}
	writeBoolValue(b, filter.ShowCompleted)
	writeBoolValue(b, filter.ShowSmallUnrated)
	b.WriteString(strconv.Itoa(filter.MinUnratedCount))
	b.WriteByte(';')
}

func writeBrowseFilter(b *strings.Builder, filter *shared.DirectoryBrowseFilter) {
	b.WriteString("browse:")
	if filter == nil {
		b.WriteString("nil;")
		return
	}
	writeBoolValue(b, filter.ShowUncompleted)
	writeBoolValue(b, filter.ShowLargeUnrated)
	b.WriteString(strconv.Itoa(filter.MaxUnratedCount))
	b.WriteByte(';')
}

func writeBoolValue(b *strings.Builder, value bool) {
	if value {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
}

// normalizeProgressiveOrder 只接受目录导航支持的渐进排序枚举。
func normalizeProgressiveOrder(orderBy shared.DirectoryOrderBy) (shared.DirectoryOrderBy, error) {
	if _, err := enum.Parse[shared.DirectoryOrderFieldMeta](orderBy.Field.String()); err != nil {
		return shared.DirectoryOrderBy{}, errOrderInvalid("directory order field is invalid")
	}
	if _, err := enum.Parse[shared.OrderDirectionMeta](orderBy.Direction.String()); err != nil {
		return shared.DirectoryOrderBy{}, errOrderInvalid("directory order direction is invalid")
	}
	if orderBy.Field != shared.DirectoryOrderFieldProgressiveLatestImageTime {
		return shared.DirectoryOrderBy{}, errOrderInvalid("directory navigation only accepts progressive order fields")
	}
	return shared.DirectoryOrderBy{Field: orderBy.Field, Direction: orderBy.Direction}, nil
}

// compareViews 比较目录在创建方向下的先后：先按最新图片时间的元数据方向，再按根相对路径升序；无时间项排在最后。
func compareViews(a, b DirectoryView, direction shared.OrderDirection) int {
	at, bt := a.LatestImageTime(), b.LatestImageTime()
	switch {
	case at == nil && bt == nil:
		return compareRelPath(a, b)
	case at == nil:
		return 1
	case bt == nil:
		return -1
	case at.Equal(*bt):
		return compareRelPath(a, b)
	}
	if direction.Meta().Descending() {
		if at.After(*bt) {
			return -1
		}
		return 1
	}
	if at.Before(*bt) {
		return -1
	}
	return 1
}

func compareRelPath(a, b DirectoryView) int {
	aPath, bPath := a.RelPath(), b.RelPath()
	if aPath < bPath {
		return -1
	}
	if aPath > bPath {
		return 1
	}
	aID, bID := a.ID().String(), b.ID().String()
	if aID < bID {
		return -1
	}
	if aID > bID {
		return 1
	}
	return 0
}
