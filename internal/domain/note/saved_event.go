package note

import (
	"context"
	"iter"

	"main/internal/domain/relpath"
)

// SavedEvent 笔记保存完成事件：一次实际笔记文件保存，固定延迟后发布。
// 事件只是信号，订阅端按相对路径读取磁盘上的最新内容；不代表 hook、指令改写等后续处理完成。
type SavedEvent struct {
	RelPath relpath.Path
}

// SavedEvents 笔记保存完成事件的发布与订阅端口。
// 每次笔记文件保存登记一个事件，固定 1 秒后发布；同一笔记 1 秒窗口内新事件取消旧事件；
// 输出单一有序事件流，与 hook 及其他后续处理无关。
type SavedEvents interface {
	// Saved 登记一次笔记文件保存；固定延迟后发布，不等待 hook 或其他后续处理
	Saved(ctx context.Context, relPath relpath.Path)
	// Subscribe 订阅保存完成事件
	Subscribe(ctx context.Context) iter.Seq2[*SavedEvent, error]
}
