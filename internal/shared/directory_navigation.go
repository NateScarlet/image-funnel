package shared

import "main/internal/scalar"

// IntComparison 对整数字段的可选比较条件；省略的字段不限制，提供多个字段时按 AND 组合。
type IntComparison struct {
	Eq  *int
	Gte *int
	Lte *int
}

// DirectorySelectionFilter 表达创建筛选会话列表主导航的可见资格；
// 条件对叶子目录与含子目录的目录统一生效。
type DirectorySelectionFilter struct {
	ShowCompleted    bool
	ShowSmallUnrated bool
	MinUnratedCount  int
}

// DirectoryBrowseFilter 表达浏览与子目录网格的可见资格；
// 含子目录的目录始终保留以便继续浏览，阈值判断只作用于叶子目录。
type DirectoryBrowseFilter struct {
	ShowUncompleted  bool
	ShowLargeUnrated bool
	MaxUnratedCount  int
}

// DirectoryOrderBy 描述目录排序字段与方向。
type DirectoryOrderBy struct {
	Field     DirectoryOrderField
	Direction OrderDirection
}

// DirectoryNavigationCursor 是客户端携带的不透明导航游标；
// 签发、解码与归属校验由目录导航领域负责。
type DirectoryNavigationCursor string

// DirectoryNavigationEdge 是目录导航逐项返回的位置记录。
type DirectoryNavigationEdge struct {
	DirectoryID scalar.ID
	Cursor      DirectoryNavigationCursor
}
