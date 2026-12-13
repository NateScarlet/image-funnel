package util

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
)

// PathGate 按受保护目录树中的一级子项协调共享读与独占写。
//
// 用途：让「读取某目录内的文件」与「重命名/删除该目录」互斥。
// 读者持有读权限直到文件句柄关闭，写者等待所有在途读取结束后才能重命名，
// 因此不会在句柄未释放时触发 Windows 的 Access is denied。
//
// 写者优先：写者一旦开始等待，新的读者就会让路，持续读取无法饿死清扫；
// 读写等待都响应 ctx 取消。
type PathGate struct {
	root    string
	mu      sync.Mutex
	entries map[string]*pathGateEntry
}

// pathGateEntry 是单个一级子项（如一个回收站历史目录）的读写状态。
type pathGateEntry struct {
	mu      sync.Mutex
	cond    *sync.Cond
	readers int
	writer  bool
	waiters int // 等待中的写者数；> 0 时新读者让路（写者优先）
	refs    int // 由 PathGate.mu 保护，保证锁实体在有人使用时不被回收
}

// gateHold 是一次已获得的闸门权限：释放幂等且只归还一次。
type gateHold struct {
	once   sync.Once
	entry  *pathGateEntry
	gate   *PathGate
	key    string
	unlock func()
}

func (h *gateHold) Release() {
	h.once.Do(func() {
		h.unlock()
		h.gate.releaseEntry(h.key, h.entry)
	})
}

// NewPathGate 创建以 root 为边界的路径闸门：只有 root 之下的路径参与同步。
func NewPathGate(root string) *PathGate {
	return &PathGate{
		root:    filepath.Clean(root),
		entries: make(map[string]*pathGateEntry),
	}
}

// acquireEntry 取得 key 对应的锁实体并增加引用。
func (g *PathGate) acquireEntry(key string) *pathGateEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	e, ok := g.entries[key]
	if !ok {
		e = &pathGateEntry{}
		e.cond = sync.NewCond(&e.mu)
		g.entries[key] = e
	}
	e.refs++
	return e
}

// releaseEntry 减少引用；无人使用时回收锁实体。
func (g *PathGate) releaseEntry(key string, e *pathGateEntry) {
	g.mu.Lock()
	defer g.mu.Unlock()
	e.refs--
	if e.refs == 0 {
		delete(g.entries, key)
	}
}

// key 返回 path 在受保护目录树中的一级子项名；不在树内时 ok 为 false。
func (g *PathGate) key(path string) (string, bool) {
	rel, err := filepath.Rel(g.root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	segment, _, _ := strings.Cut(rel, string(filepath.Separator))
	return segment, true
}

// Read 获取 path 所属子项的共享读权限，返回幂等的释放函数。
// path 不在受保护目录树内时不做任何同步；有写者等待时让路，ctx 结束时放弃等待。
func (g *PathGate) Read(ctx context.Context, path string) (func(), error) {
	key, ok := g.key(path)
	if !ok {
		return func() {}, nil
	}

	e := g.acquireEntry(key)
	if err := e.acquireRead(ctx); err != nil {
		g.releaseEntry(key, e)
		return nil, err
	}
	hold := &gateHold{entry: e, gate: g, key: key, unlock: e.releaseRead}
	return hold.Release, nil
}

// TryRead 尝试获取 path 所属子项的共享读权限：写者已持有或正在等待时不阻塞地放弃。
// 供后台任务使用：宁可跳过，也不排进写者队列（那样会与等待中的清扫互等）。
func (g *PathGate) TryRead(path string) (func(), bool) {
	key, ok := g.key(path)
	if !ok {
		return func() {}, true
	}

	e := g.acquireEntry(key)
	e.mu.Lock()
	ok = !e.writer && e.waiters == 0
	if ok {
		e.readers++
	}
	e.mu.Unlock()

	if !ok {
		g.releaseEntry(key, e)
		return nil, false
	}
	hold := &gateHold{entry: e, gate: g, key: key, unlock: e.releaseRead}
	return hold.Release, true
}

// Write 独占获取 dir 的写权限，等待所有在途读取释放。
// ctx 结束时放弃等待并返回其错误；未获得的权限不会泄漏。
func (g *PathGate) Write(ctx context.Context, dir string) (func(), error) {
	key, ok := g.key(dir)
	if !ok {
		return func() {}, nil
	}

	e := g.acquireEntry(key)
	if err := e.acquireWrite(ctx); err != nil {
		g.releaseEntry(key, e)
		return nil, err
	}
	hold := &gateHold{entry: e, gate: g, key: key, unlock: e.releaseWrite}
	return hold.Release, nil
}

// #region 单个子项的读写状态

// wakeOnCancel 在 ctx 结束时广播条件变量，使 cond.Wait 能及时返回。
// 回调只短暂持有 e.mu 做广播；返回的 stop 不会等待已启动的回调。
func (e *pathGateEntry) wakeOnCancel(ctx context.Context) func() bool {
	return context.AfterFunc(ctx, func() {
		e.mu.Lock()
		e.cond.Broadcast()
		e.mu.Unlock()
	})
}

func (e *pathGateEntry) acquireRead(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	// 已取消的请求不得在锁空闲时仍然获得权限
	if err := ctx.Err(); err != nil {
		return err
	}
	stop := e.wakeOnCancel(ctx)
	defer stop()

	for e.writer || e.waiters > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		e.cond.Wait()
	}
	e.readers++
	return nil
}

func (e *pathGateEntry) releaseRead() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.readers--
	e.cond.Broadcast()
}

func (e *pathGateEntry) acquireWrite(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	// 已取消的请求不得在锁空闲时仍然获得权限
	if err := ctx.Err(); err != nil {
		return err
	}

	e.waiters++
	defer func() {
		e.waiters--
		e.cond.Broadcast()
	}()
	stop := e.wakeOnCancel(ctx)
	defer stop()

	for e.writer || e.readers > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		e.cond.Wait()
	}
	e.writer = true
	return nil
}

func (e *pathGateEntry) releaseWrite() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.writer = false
	e.cond.Broadcast()
}

// #endregion
