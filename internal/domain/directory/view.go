package directory

import (
	"time"

	"main/internal/scalar"
)

// DirectoryView 是目录领域提供给目录导航检查的只读记录，字段不导出，只能通过 getter 读取。
type DirectoryView struct {
	id              scalar.ID
	relPath         string
	isCompleted     bool
	hasChild        bool
	imageCount      int
	unratedCount    int
	latestImageTime *time.Time
}

// NewDirectoryView 构造只读目录视图，并防御性复制最新图片时间。
func NewDirectoryView(
	id scalar.ID,
	relPath string,
	isCompleted bool,
	hasChild bool,
	imageCount int,
	unratedCount int,
	latestImageTime *time.Time,
) DirectoryView {
	var copied *time.Time
	if latestImageTime != nil {
		t := *latestImageTime
		copied = &t
	}
	return DirectoryView{
		id:              id,
		relPath:         relPath,
		isCompleted:     isCompleted,
		hasChild:        hasChild,
		imageCount:      imageCount,
		unratedCount:    unratedCount,
		latestImageTime: copied,
	}
}

func (v DirectoryView) ID() scalar.ID { return v.id }

func (v DirectoryView) RelPath() string { return v.relPath }

func (v DirectoryView) IsCompleted() bool { return v.isCompleted }

func (v DirectoryView) HasChild() bool { return v.hasChild }

func (v DirectoryView) ImageCount() int { return v.imageCount }

func (v DirectoryView) UnratedCount() int { return v.unratedCount }

// LatestImageTime 返回最新图片时间的副本，调用方修改不会影响目录视图。
func (v DirectoryView) LatestImageTime() *time.Time {
	if v.latestImageTime == nil {
		return nil
	}
	t := *v.latestImageTime
	return &t
}
