package directory

import (
	"context"
	"iter"

	"main/internal/domain/directorynavigation"
	"main/internal/scalar"
	"main/internal/shared"
)

// emptyNavigationService 供不涉及目录导航的应用层测试注入。
type emptyNavigationService struct{}

func (emptyNavigationService) Traverse(context.Context, scalar.ID, shared.DirectoryFilters, shared.DirectoryOrderBy, *shared.DirectoryNavigationCursor) iter.Seq2[shared.DirectoryNavigationEdge, error] {
	return func(func(shared.DirectoryNavigationEdge, error) bool) {}
}

var _ directorynavigation.Service = emptyNavigationService{}
