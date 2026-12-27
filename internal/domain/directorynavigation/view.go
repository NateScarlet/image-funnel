package directorynavigation

import (
	"time"

	"main/internal/domain/directory"
	"main/internal/scalar"
)

// DirectoryView 是目录领域只读视图在目录导航模块中的别名，供网关与导航共享同一契约。
type DirectoryView = directory.DirectoryView

// NewDirectoryView 转发到目录领域构造函数。
func NewDirectoryView(
	id scalar.ID,
	relPath string,
	isCompleted bool,
	hasChild bool,
	imageCount int,
	unratedCount int,
	latestImageTime *time.Time,
) DirectoryView {
	return directory.NewDirectoryView(id, relPath, isCompleted, hasChild, imageCount, unratedCount, latestImageTime)
}
