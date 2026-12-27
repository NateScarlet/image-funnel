package directory

import (
	"context"
	"main/internal/domain/directory"
	"main/internal/domain/directorynavigation"
	"main/internal/scalar"
	"time"
)

// NavigationGateway 通过目录领域服务、目录仓储与统计分析器为目录导航提供只读视图。
type NavigationGateway struct {
	dirSvc   *directory.Service
	repo     directory.Repository
	analyzer directory.Analyzer
}

func NewNavigationGateway(dirSvc *directory.Service, repo directory.Repository, analyzer directory.Analyzer) *NavigationGateway {
	return &NavigationGateway{dirSvc: dirSvc, repo: repo, analyzer: analyzer}
}

var _ directorynavigation.DirectoryGateway = (*NavigationGateway)(nil)

// Children 只读取指定父目录下当前全部非隐藏直接子目录，不触发图片统计。
func (g *NavigationGateway) Children(ctx context.Context, parentID scalar.ID) ([]scalar.ID, error) {
	parent, err := g.dirSvc.GetDirectory(ctx, parentID)
	if err != nil {
		return nil, err
	}
	ids := make([]scalar.ID, 0)
	for child, scanErr := range g.repo.Find(ctx, parent.RelPath()) {
		if scanErr != nil {
			return nil, scanErr
		}
		if child.IsHidden() {
			continue
		}
		ids = append(ids, child.ID())
	}
	return ids, nil
}

// Inspect 将目录领域得出的事实转换为目录导航只读视图。
func (g *NavigationGateway) Inspect(ctx context.Context, directoryID scalar.ID) (directorynavigation.DirectoryView, error) {
	dir, err := g.dirSvc.GetDirectory(ctx, directoryID)
	if err != nil {
		return directorynavigation.DirectoryView{}, err
	}
	return inspectDirectory(ctx, g.repo, g.analyzer, dir)
}

func inspectDirectory(ctx context.Context, repo directory.Repository, analyzer directory.Analyzer, dir *directory.Directory) (directorynavigation.DirectoryView, error) {
	state, err := repo.ReadState(ctx, dir.RelPath())
	if err != nil {
		return directorynavigation.DirectoryView{}, err
	}
	stats, err := analyzer.Analyze(ctx, dir.RelPath())
	if err != nil {
		return directorynavigation.DirectoryView{}, err
	}
	var latest *time.Time
	if image := stats.LatestImage(); image != nil {
		modTime := image.ModTime()
		latest = &modTime
	}
	return directorynavigation.NewDirectoryView(
		dir.ID(),
		dir.RelPath().String(),
		directory.IsCompleted(state, stats),
		stats.SubdirectoryCount() > 0,
		stats.ImageCount(),
		stats.RatingCounts()[0],
		latest,
	), nil
}
