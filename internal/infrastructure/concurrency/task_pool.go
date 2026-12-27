package concurrency

import (
	"errors"
	"sync"
)

// ErrTaskPoolClosed 表示任务池已关闭，调用方不得把未入队的任务当作已提交。
var ErrTaskPoolClosed = errors.New("concurrency: task pool is closed")

// FixedTaskPool 是服务级固定并发上限的后台任务池。
// Submit 只入队不阻塞调用方；Close 会等待已入队任务完成。
type FixedTaskPool struct {
	mu     sync.Mutex
	cond   *sync.Cond
	queue  []func()
	closed bool
	wg     sync.WaitGroup
}

// NewFixedTaskPool 启动固定数量的工作协程。
func NewFixedTaskPool(workers int) *FixedTaskPool {
	if workers <= 0 {
		panic("concurrency: workers must be positive")
	}
	p := &FixedTaskPool{}
	p.cond = sync.NewCond(&p.mu)
	p.wg.Add(workers)
	for i := 0; i < workers; i++ {
		go p.worker()
	}
	return p
}

// Submit 将任务加入队列，由固定数量的工作协程按提交顺序执行。
func (p *FixedTaskPool) Submit(task func()) error {
	if task == nil {
		panic("concurrency: nil task")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return ErrTaskPoolClosed
	}
	p.queue = append(p.queue, task)
	p.cond.Signal()
	return nil
}

func (p *FixedTaskPool) worker() {
	defer p.wg.Done()
	for {
		p.mu.Lock()
		for len(p.queue) == 0 && !p.closed {
			p.cond.Wait()
		}
		if len(p.queue) == 0 && p.closed {
			p.mu.Unlock()
			return
		}
		task := p.queue[0]
		p.queue = p.queue[1:]
		p.mu.Unlock()
		task()
	}
}

// Close 停止接收新任务并排空已入队任务。
func (p *FixedTaskPool) Close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.cond.Broadcast()
	}
	p.mu.Unlock()
	p.wg.Wait()
}
