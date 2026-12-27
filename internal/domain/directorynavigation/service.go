package directorynavigation

import (
	"context"
	"iter"
	"sort"
	"sync"
	"time"

	"main/internal/apperror"
	"main/internal/scalar"
	"main/internal/shared"
	"main/internal/util"
)

// DirectoryGateway 是目录导航读取目录信息的领域端口。
type DirectoryGateway interface {
	// Children 只枚举当前全部非隐藏直接子目录，不读取图片、XMP 或统计。
	Children(ctx context.Context, parentID scalar.ID) ([]scalar.ID, error)
	// Inspect 返回目录当前视图字段与最新图片时间，目录不存在时返回可判定的不存在错误。
	Inspect(ctx context.Context, directoryID scalar.ID) (DirectoryView, error)
}

// TaskScheduler 是服务级扫描执行器端口；所有目录导航共享同一注入实例，由其保证并发上限。
// Submit 无法接收任务时必须返回错误，由调用方中止本次创建并反馈。
type TaskScheduler interface {
	Submit(task func()) error
}

// Options 显式注入目录导航所需的全部外部依赖与策略参数。
type Options struct {
	Gateway       DirectoryGateway
	Scheduler     TaskScheduler
	Shuffle       func(n int, swap func(i, j int))
	Now           func() time.Time
	After         func(duration time.Duration) <-chan time.Time
	NextID        func() uint64
	IdleTTL       time.Duration
	InitialBudget time.Duration
}

// Service 是目录导航的领域 seam。迭代按需产生边，不接收返回数量。
type Service interface {
	// Traverse 是唯一的遍历方法：
	// cursor 为 nil 时开始迭代才按当前目录状态创建新导航，orderBy.direction 定义其排序方向；
	// cursor 非空且方向与导航创建方向相同：产生后继，必要时扩展后缀并冻结新项；
	// cursor 非空且方向反转：沿同一导航只读冻结前缀产生前驱，按所请求的反向顺序从最近前驱开始；
	// 非法、过期或定义不匹配的游标产生一个错误后结束迭代。
	Traverse(
		ctx context.Context,
		parentID scalar.ID,
		filter shared.DirectoryFilters,
		orderBy shared.DirectoryOrderBy,
		cursor *shared.DirectoryNavigationCursor,
	) iter.Seq2[shared.DirectoryNavigationEdge, error]
}

type itemState uint8

const (
	itemPending itemState = iota
	itemReady
	itemFrozen
	itemRemoved
	itemFailed
)

type navItem struct {
	id    scalar.ID
	state itemState
	view  DirectoryView
}

// navigation 是一份仅存于进程内存的目录导航状态；所有字段由 service.mu 保护。
type navigation struct {
	id           uint64
	parentID     scalar.ID
	filter       normalizedFilters
	orderBy      shared.DirectoryOrderBy
	frozen       []scalar.ID
	ready        []*navItem
	pending      []*navItem
	pendingCount int
	lastActivity time.Time
	wait         chan struct{}
	removed      bool
	errs         util.ErrorsBuilder
	ctx          context.Context
	cancel       context.CancelFunc
}

type service struct {
	gateway       DirectoryGateway
	scheduler     TaskScheduler
	shuffle       func(n int, swap func(i, j int))
	now           func() time.Time
	after         func(duration time.Duration) <-chan time.Time
	nextID        func() uint64
	idleTTL       time.Duration
	initialBudget time.Duration
	baseCtx       context.Context
	cancelBase    context.CancelFunc

	mu          sync.Mutex
	closed      bool
	navigations map[uint64]*navigation
}

var _ Service = (*service)(nil)

// NewService 构造目录导航领域服务并返回取消全部后台任务的清理函数。
func NewService(options Options) (Service, func()) {
	if options.Gateway == nil {
		panic("directorynavigation: Gateway is required")
	}
	if options.Scheduler == nil {
		panic("directorynavigation: Scheduler is required")
	}
	if options.Shuffle == nil {
		panic("directorynavigation: Shuffle is required")
	}
	if options.Now == nil {
		panic("directorynavigation: Now is required")
	}
	if options.After == nil {
		panic("directorynavigation: After is required")
	}
	if options.NextID == nil {
		panic("directorynavigation: NextID is required")
	}
	if options.IdleTTL <= 0 {
		panic("directorynavigation: IdleTTL must be positive")
	}
	if options.InitialBudget < 0 {
		panic("directorynavigation: InitialBudget must not be negative")
	}
	baseCtx, cancelBase := context.WithCancel(context.Background())
	s := &service{
		gateway:       options.Gateway,
		scheduler:     options.Scheduler,
		shuffle:       options.Shuffle,
		now:           options.Now,
		after:         options.After,
		nextID:        options.NextID,
		idleTTL:       options.IdleTTL,
		initialBudget: options.InitialBudget,
		baseCtx:       baseCtx,
		cancelBase:    cancelBase,
		navigations:   make(map[uint64]*navigation),
	}
	cleanup := func() {
		s.shutdown()
	}
	return s, cleanup
}

// #region 生命周期

func (s *service) shutdown() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	for _, navigation := range s.navigations {
		s.removeNavigationLocked(navigation)
	}
	s.mu.Unlock()
	s.cancelBase()
}

func (s *service) removeNavigationLocked(navigation *navigation) {
	if navigation.removed {
		return
	}
	navigation.removed = true
	delete(s.navigations, navigation.id)
	close(navigation.wait)
	navigation.cancel()
}

func (s *service) signalLocked(navigation *navigation) {
	if navigation.removed {
		return
	}
	close(navigation.wait)
	navigation.wait = make(chan struct{})
}

// #endregion

// #region 创建与后台检查

func (s *service) createNavigation(
	ctx context.Context,
	parentID scalar.ID,
	filter normalizedFilters,
	orderBy shared.DirectoryOrderBy,
) (*navigation, error) {
	children, err := s.gateway.Children(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ids := append([]scalar.ID(nil), children...)
	now := s.now()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, context.Canceled
	}
	s.shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	navigationCtx, cancelNavigation := context.WithCancel(s.baseCtx)
	navigation := &navigation{
		id:           s.nextID(),
		parentID:     parentID,
		filter:       filter,
		orderBy:      orderBy,
		pending:      make([]*navItem, 0, len(ids)),
		pendingCount: len(ids),
		lastActivity: now,
		wait:         make(chan struct{}),
		ctx:          navigationCtx,
		cancel:       cancelNavigation,
	}
	groupKey := filter.key()
	for _, other := range s.navigations {
		if other.parentID != parentID || other.orderBy != orderBy || other.filter.key() != groupKey {
			continue
		}
		if now.Sub(other.lastActivity) >= s.idleTTL {
			s.removeNavigationLocked(other)
		}
	}
	for _, id := range ids {
		item := &navItem{id: id, state: itemPending}
		navigation.pending = append(navigation.pending, item)
	}
	s.navigations[navigation.id] = navigation
	s.mu.Unlock()

	for _, item := range navigation.pending {
		item := item
		if err := s.scheduler.Submit(func() { s.inspect(navigation, item) }); err != nil {
			s.mu.Lock()
			s.removeNavigationLocked(navigation)
			s.mu.Unlock()
			return nil, err
		}
	}
	return navigation, nil
}

func (s *service) inspect(navigation *navigation, item *navItem) {
	if navigation.ctx.Err() != nil {
		return
	}
	view, err := s.gateway.Inspect(navigation.ctx, item.id)
	if navigation.ctx.Err() != nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || navigation.removed || s.navigations[navigation.id] != navigation {
		return
	}
	if s.now().Sub(navigation.lastActivity) >= s.idleTTL {
		s.removeNavigationLocked(navigation)
		return
	}
	if item.state != itemPending {
		return
	}
	navigation.pendingCount--
	if err != nil {
		if apperror.IsNotFound(err) {
			item.state = itemRemoved
		} else {
			item.state = itemFailed
			navigation.errs.Add(err)
		}
		s.signalLocked(navigation)
		return
	}
	item.view = view
	item.state = itemReady
	index := sort.Search(len(navigation.ready), func(i int) bool {
		return compareViews(view, navigation.ready[i].view, navigation.orderBy.Direction) < 0
	})
	navigation.ready = append(navigation.ready, nil)
	copy(navigation.ready[index+1:], navigation.ready[index:])
	navigation.ready[index] = item
	s.signalLocked(navigation)
}

// #endregion

// #region 遍历

func (s *service) Traverse(
	ctx context.Context,
	parentID scalar.ID,
	filter shared.DirectoryFilters,
	orderBy shared.DirectoryOrderBy,
	cursor *shared.DirectoryNavigationCursor,
) iter.Seq2[shared.DirectoryNavigationEdge, error] {
	normalizedOrder, orderErr := normalizeProgressiveOrder(orderBy)
	normalized := normalizeFilters(filter)
	var cursorCopy *shared.DirectoryNavigationCursor
	if cursor != nil {
		value := *cursor
		cursorCopy = &value
	}
	return func(yield func(shared.DirectoryNavigationEdge, error) bool) {
		if orderErr != nil {
			yield(shared.DirectoryNavigationEdge{}, orderErr)
			return
		}
		if cursorCopy == nil {
			navigation, err := s.createNavigation(ctx, parentID, normalized, normalizedOrder)
			if err != nil {
				yield(shared.DirectoryNavigationEdge{}, err)
				return
			}
			s.traverseForward(ctx, navigation, 0, true, yield)
			return
		}

		payload, err := decodeCursor(*cursorCopy)
		if err != nil {
			yield(shared.DirectoryNavigationEdge{}, err)
			return
		}
		s.mu.Lock()
		navigation := s.navigations[payload.navigationID]
		if navigation == nil || navigation.removed {
			s.mu.Unlock()
			yield(shared.DirectoryNavigationEdge{}, errCursorExpired())
			return
		}
		now := s.now()
		if now.Sub(navigation.lastActivity) >= s.idleTTL {
			s.removeNavigationLocked(navigation)
			s.mu.Unlock()
			yield(shared.DirectoryNavigationEdge{}, errCursorExpired())
			return
		}
		if navigation.parentID != parentID ||
			navigation.filter.key() != normalized.key() ||
			navigation.orderBy.Field != normalizedOrder.Field {
			s.mu.Unlock()
			yield(shared.DirectoryNavigationEdge{}, errCursorMismatch())
			return
		}
		if int(payload.position) >= len(navigation.frozen) {
			s.mu.Unlock()
			yield(shared.DirectoryNavigationEdge{}, errCursorInvalid())
			return
		}
		navigation.lastActivity = now
		forward := normalizedOrder.Direction == navigation.orderBy.Direction
		if !forward {
			predecessors := append([]scalar.ID(nil), navigation.frozen[:payload.position]...)
			s.mu.Unlock()
			for i := len(predecessors) - 1; i >= 0; i-- {
				if err := ctx.Err(); err != nil {
					yield(shared.DirectoryNavigationEdge{}, err)
					return
				}
				edge := shared.DirectoryNavigationEdge{
					DirectoryID: predecessors[i],
					Cursor:      encodeCursor(navigation.id, navigation.orderBy.Direction, uint32(i)),
				}
				if !yield(edge, nil) {
					return
				}
			}
			return
		}
		start := int(payload.position) + 1
		s.mu.Unlock()
		s.traverseForward(ctx, navigation, start, false, yield)
	}
}

func (s *service) traverseForward(
	ctx context.Context,
	navigation *navigation,
	start int,
	useBudget bool,
	yield func(shared.DirectoryNavigationEdge, error) bool,
) {
	var budget <-chan time.Time
	budgetPending := useBudget
	if useBudget {
		budget = s.after(s.initialBudget)
	}
	for {
		if err := ctx.Err(); err != nil {
			yield(shared.DirectoryNavigationEdge{}, err)
			return
		}
		var edge shared.DirectoryNavigationEdge
		var hasEdge bool

		s.mu.Lock()
		if s.closed || navigation.removed || s.navigations[navigation.id] != navigation {
			s.mu.Unlock()
			yield(shared.DirectoryNavigationEdge{}, errCursorExpired())
			return
		}

		if start < len(navigation.frozen) {
			edge = shared.DirectoryNavigationEdge{
				DirectoryID: navigation.frozen[start],
				Cursor:      encodeCursor(navigation.id, navigation.orderBy.Direction, uint32(start)),
			}
			start++
			hasEdge = true
			s.mu.Unlock()
		} else {
			if err := navigation.errs.Build(); err != nil {
				s.mu.Unlock()
				yield(shared.DirectoryNavigationEdge{}, err)
				return
			}
			if budgetPending {
				if navigation.pendingCount == 0 {
					budgetPending = false
				} else {
					wait := navigation.wait
					budgetPending = false
					s.mu.Unlock()
					select {
					case <-ctx.Done():
						yield(shared.DirectoryNavigationEdge{}, ctx.Err())
						return
					case <-budget:
						continue
					case <-wait:
						budgetPending = true
						continue
					}
				}
			}
			for len(navigation.ready) > 0 && !navigation.filter.matches(navigation.ready[0].view) {
				item := navigation.ready[0]
				navigation.ready = navigation.ready[1:]
				item.state = itemRemoved
				s.signalLocked(navigation)
			}
			if len(navigation.ready) > 0 {
				item := navigation.ready[0]
				navigation.ready = navigation.ready[1:]
				position := len(navigation.frozen)
				navigation.frozen = append(navigation.frozen, item.id)
				item.state = itemFrozen
				start = position + 1
				edge = shared.DirectoryNavigationEdge{
					DirectoryID: item.id,
					Cursor:      encodeCursor(navigation.id, navigation.orderBy.Direction, uint32(position)),
				}
				hasEdge = true
				s.signalLocked(navigation)
				s.mu.Unlock()
			} else {
				for len(navigation.pending) > 0 && navigation.pending[0].state != itemPending {
					navigation.pending = navigation.pending[1:]
				}
				if len(navigation.pending) == 0 {
					s.mu.Unlock()
					return
				}
				wait := navigation.wait
				s.mu.Unlock()
				select {
				case <-ctx.Done():
					yield(shared.DirectoryNavigationEdge{}, ctx.Err())
					return
				case <-wait:
					continue
				}
			}
		}
		if hasEdge {
			if !yield(edge, nil) {
				return
			}
		}
	}
}

// #endregion
