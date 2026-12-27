package directory

import (
	"context"
	"encoding/hex"
	"fmt"
	"main/internal/apperror"
	"main/internal/domain/directorynavigation"
	"main/internal/enum"
	"main/internal/pagination"
	"main/internal/scalar"
	"main/internal/shared"
	"slices"
	"sort"
)

// DirectoriesV2 按排序规则分流目录列表查询：NATURAL 沿用名称分页，渐进字段走目录导航。
func (h *Handler) DirectoriesV2(
	ctx context.Context,
	parentID scalar.ID,
	filterBy shared.DirectoryFilters,
	orderBy *shared.DirectoryOrderBy,
	first *int,
	after *string,
	last *int,
	before *string,
) (*shared.DirectoryConnectionDTO, error) {
	order, err := resolveDirectoryOrder(orderBy)
	if err != nil {
		return nil, err
	}
	switch order.Field {
	case shared.DirectoryOrderFieldNatural:
		if order.Direction == shared.OrderDirectionDesc {
			return h.directoriesNaturalDesc(ctx, parentID, filterBy, first, after, last, before)
		}
		if err := validateNaturalCursorArgs(after, before); err != nil {
			return nil, err
		}
		return h.Directories(ctx, parentID, filterBy, first, after, last, before)
	case shared.DirectoryOrderFieldProgressiveLatestImageTime:
		args, err := parseProgressiveDirectoryArgs(first, after, last, before)
		if err != nil {
			return nil, err
		}
		return h.directoriesProgressive(ctx, parentID, filterBy, order, args)
	default:
		return nil, invalidDirectoryQuery("unsupported directory order field")
	}
}

func resolveDirectoryOrder(orderBy *shared.DirectoryOrderBy) (shared.DirectoryOrderBy, error) {
	if orderBy == nil {
		return shared.DirectoryOrderBy{Field: shared.DirectoryOrderFieldNatural, Direction: shared.OrderDirectionAsc}, nil
	}
	if _, err := enum.Parse[shared.DirectoryOrderFieldMeta](orderBy.Field.String()); err != nil {
		return shared.DirectoryOrderBy{}, invalidDirectoryQuery("invalid directory order field")
	}
	if _, err := enum.Parse[shared.OrderDirectionMeta](orderBy.Direction.String()); err != nil {
		return shared.DirectoryOrderBy{}, invalidDirectoryQuery("invalid directory order direction")
	}
	return *orderBy, nil
}

func invalidDirectoryQuery(message string) error {
	return apperror.New("INVALID_INPUT", message, "目录查询参数无效")
}

// hasDirectoryViewFilters 判断是否需要读取目录视图字段；仅 ID/名称过滤时保持名称分页不触发统计扫描。
func hasDirectoryViewFilters(filter shared.DirectoryFilters) bool {
	return filter.IsCompleted != nil ||
		filter.HasChild != nil ||
		filter.ImageCount != nil ||
		filter.UnratedCount != nil ||
		filter.Selection != nil ||
		filter.Browse != nil
}

// #region 名称分页游标校验

func validateNaturalCursorArgs(after, before *string) error {
	for _, cursor := range []*string{after, before} {
		if cursor == nil || *cursor == "" {
			continue
		}
		if err := validateNaturalAscCursor(*cursor); err != nil {
			return err
		}
	}
	return nil
}

func validateNaturalAscCursor(cursor string) error {
	raw, err := hex.DecodeString(cursor)
	if err != nil || hex.EncodeToString(raw) != cursor {
		return invalidDirectoryQuery("invalid natural directory cursor")
	}
	return nil
}

const naturalDescCursorPrefix = "desc:"

func encodeNaturalDescCursor(nameCursor string) string {
	return naturalDescCursorPrefix + nameCursor
}

func decodeNaturalDescCursor(cursor string) (string, error) {
	if len(cursor) < len(naturalDescCursorPrefix) || cursor[:len(naturalDescCursorPrefix)] != naturalDescCursorPrefix {
		return "", invalidDirectoryQuery("invalid descending natural directory cursor")
	}
	nameCursor := cursor[len(naturalDescCursorPrefix):]
	if err := validateNaturalAscCursor(nameCursor); err != nil {
		return "", invalidDirectoryQuery("invalid descending natural directory cursor")
	}
	return nameCursor, nil
}

// #endregion

// #region NATURAL DESC 反向名称分页

type naturalDescItem struct {
	dto        *shared.DirectoryDTO
	nameCursor string
}

func (h *Handler) directoriesNaturalDesc(
	ctx context.Context,
	parentID scalar.ID,
	filterBy shared.DirectoryFilters,
	first *int,
	after *string,
	last *int,
	before *string,
) (*shared.DirectoryConnectionDTO, error) {
	if first != nil && last != nil {
		return nil, invalidDirectoryQuery("use first and last at the same time is not supported")
	}
	if first == nil && last == nil {
		return nil, invalidDirectoryQuery("pagination is required (use first or last)")
	}
	if after != nil && before != nil {
		return nil, invalidDirectoryQuery("`after` and `before` cannot be used together")
	}
	forward := first != nil
	var limit int
	if forward {
		limit = *first
	} else {
		limit = *last
	}
	if err := pagination.CheckPageSize(limit); err != nil {
		return nil, invalidDirectoryQuery(err.Error())
	}
	if forward && before != nil && *before != "" {
		return nil, invalidDirectoryQuery("`before` is not supported during forward pagination")
	}
	if !forward && after != nil && *after != "" {
		return nil, invalidDirectoryQuery("`after` is not supported during backward pagination")
	}
	var afterNameCursor, beforeNameCursor string
	if after != nil && *after != "" {
		decoded, err := decodeNaturalDescCursor(*after)
		if err != nil {
			return nil, err
		}
		afterNameCursor = decoded
	}
	if before != nil && *before != "" {
		decoded, err := decodeNaturalDescCursor(*before)
		if err != nil {
			return nil, err
		}
		beforeNameCursor = decoded
	}

	parentDir, err := h.dirSvc.GetDirectory(ctx, parentID)
	if err != nil {
		return nil, err
	}
	dirFilter := h.filterBuilder.Build(filterBy)
	viewFilter := h.filterBuilder.BuildViews(filterBy)
	hasViewFilters := hasDirectoryViewFilters(filterBy)
	items := make([]naturalDescItem, 0)
	for dir, scanErr := range h.repo.Find(ctx, parentDir.RelPath()) {
		if scanErr != nil {
			return nil, scanErr
		}
		if !dirFilter(dir) {
			continue
		}
		if hasViewFilters {
			view, inspectErr := inspectDirectory(ctx, h.repo, h.dirAnalyzer, dir)
			if inspectErr != nil {
				return nil, inspectErr
			}
			if !viewFilter(view) {
				continue
			}
		}
		nameCursor, cursorErr := directoryCursor(dir.RelPath())
		if cursorErr != nil {
			return nil, cursorErr
		}
		items = append(items, naturalDescItem{dto: h.dtoFactory.New(dir), nameCursor: nameCursor})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].nameCursor > items[j].nameCursor })

	var page []naturalDescItem
	hasPreviousPage := false
	hasNextPage := false
	if forward {
		start := 0
		if afterNameCursor != "" {
			for start < len(items) && items[start].nameCursor >= afterNameCursor {
				start++
			}
			hasPreviousPage = true
		}
		candidates := items[start:]
		if len(candidates) > limit {
			hasNextPage = true
			candidates = candidates[:limit]
		}
		page = candidates
	} else {
		candidates := items
		if beforeNameCursor != "" {
			end := 0
			for end < len(candidates) && candidates[end].nameCursor > beforeNameCursor {
				end++
			}
			candidates = candidates[:end]
			hasNextPage = true
		}
		start := 0
		if len(candidates) > limit {
			hasPreviousPage = true
			start = len(candidates) - limit
		}
		page = candidates[start:]
	}

	edges := make([]*shared.DirectoryEdgeDTO, 0, len(page))
	nodes := make([]*shared.DirectoryDTO, 0, len(page))
	for _, item := range page {
		edges = append(edges, &shared.DirectoryEdgeDTO{Node: item.dto, Cursor: encodeNaturalDescCursor(item.nameCursor)})
		nodes = append(nodes, item.dto)
	}
	pageInfo := &shared.PageInfoDTO{
		HasNextPage:     hasNextPage,
		HasPreviousPage: hasPreviousPage,
	}
	if len(edges) > 0 {
		pageInfo.StartCursor = edges[0].Cursor
		pageInfo.EndCursor = edges[len(edges)-1].Cursor
	}
	return &shared.DirectoryConnectionDTO{Edges: edges, Nodes: nodes, PageInfo: pageInfo}, nil
}

// #endregion

// #region 渐进目录导航适配

type progressiveDirectoryArgs struct {
	forward      bool
	limit        int
	afterCursor  *shared.DirectoryNavigationCursor
	beforeCursor *shared.DirectoryNavigationCursor
}

func parseProgressiveDirectoryArgs(first *int, after *string, last *int, before *string) (progressiveDirectoryArgs, error) {
	if first != nil && last != nil {
		return progressiveDirectoryArgs{}, invalidDirectoryQuery("use first and last at the same time is not supported")
	}
	if first == nil && last == nil {
		return progressiveDirectoryArgs{}, invalidDirectoryQuery("pagination is required (use first or last)")
	}
	hasAfter := after != nil && *after != ""
	hasBefore := before != nil && *before != ""
	if hasAfter && hasBefore {
		return progressiveDirectoryArgs{}, invalidDirectoryQuery("`after` and `before` cannot be used together")
	}
	if first != nil {
		if hasBefore {
			return progressiveDirectoryArgs{}, invalidDirectoryQuery("`before` is not supported during forward pagination")
		}
		if err := pagination.CheckPageSize(*first); err != nil {
			return progressiveDirectoryArgs{}, invalidDirectoryQuery(err.Error())
		}
		args := progressiveDirectoryArgs{forward: true, limit: *first}
		if hasAfter {
			cursor := shared.DirectoryNavigationCursor(*after)
			args.afterCursor = &cursor
		}
		return args, nil
	}
	if hasAfter {
		return progressiveDirectoryArgs{}, invalidDirectoryQuery("`after` is not supported during backward pagination")
	}
	if !hasBefore {
		return progressiveDirectoryArgs{}, invalidDirectoryQuery("`last` requires `before` for directory navigation")
	}
	if err := pagination.CheckPageSize(*last); err != nil {
		return progressiveDirectoryArgs{}, invalidDirectoryQuery(err.Error())
	}
	cursor := shared.DirectoryNavigationCursor(*before)
	return progressiveDirectoryArgs{forward: false, limit: *last, beforeCursor: &cursor}, nil
}

func (h *Handler) directoriesProgressive(
	ctx context.Context,
	parentID scalar.ID,
	filterBy shared.DirectoryFilters,
	orderBy shared.DirectoryOrderBy,
	args progressiveDirectoryArgs,
) (*shared.DirectoryConnectionDTO, error) {
	traverseOrder := orderBy
	var cursor *shared.DirectoryNavigationCursor
	if args.forward {
		cursor = args.afterCursor
	} else {
		traverseOrder.Direction = shared.ReverseOrderDirection(orderBy.Direction)
		cursor = args.beforeCursor
	}
	if cursor != nil {
		// GraphQL 的 orderBy 方向必须与导航创建方向一致；before 的翻转只由适配层在验证后完成。
		if err := directorynavigation.ValidateCursorDirection(*cursor, orderBy); err != nil {
			return nil, err
		}
	}
	edges := make([]*shared.DirectoryEdgeDTO, 0, args.limit)
	if args.limit > 0 {
		var existingChildren map[scalar.ID]struct{}
		loadExistingChildren := func() error {
			if existingChildren != nil {
				return nil
			}
			parentDir, err := h.dirSvc.GetDirectory(ctx, parentID)
			if err != nil {
				return err
			}
			existingChildren = make(map[scalar.ID]struct{})
			for child, scanErr := range h.repo.Find(ctx, parentDir.RelPath()) {
				if scanErr != nil {
					return scanErr
				}
				existingChildren[child.ID()] = struct{}{}
			}
			return nil
		}
		for edge, err := range h.navService.Traverse(ctx, parentID, filterBy, traverseOrder, cursor) {
			if err != nil {
				return nil, err
			}
			if err := loadExistingChildren(); err != nil {
				return nil, err
			}
			if _, ok := existingChildren[edge.DirectoryID]; !ok {
				return nil, apperror.New("NOT_FOUND", fmt.Sprintf("directory %q not found", edge.DirectoryID), "目录不存在")
			}
			dir, err := h.dirSvc.GetDirectory(ctx, edge.DirectoryID)
			if err != nil {
				return nil, err
			}
			edges = append(edges, &shared.DirectoryEdgeDTO{
				Node:   h.dtoFactory.New(dir),
				Cursor: string(edge.Cursor),
			})
			if len(edges) >= args.limit {
				break
			}
		}
	}

	hasPreviousPage := false
	hasNextPage := false
	if args.forward {
		hasPreviousPage = args.afterCursor != nil
		hasNextPage = args.limit > 0 && len(edges) == args.limit
	} else {
		slices.Reverse(edges)
		hasNextPage = true
		hasPreviousPage = args.limit > 0 && len(edges) == args.limit
	}
	nodes := make([]*shared.DirectoryDTO, len(edges))
	for i, edge := range edges {
		nodes[i] = edge.Node
	}
	pageInfo := &shared.PageInfoDTO{
		HasNextPage:     hasNextPage,
		HasPreviousPage: hasPreviousPage,
	}
	if len(edges) > 0 {
		pageInfo.StartCursor = edges[0].Cursor
		pageInfo.EndCursor = edges[len(edges)-1].Cursor
	}
	return &shared.DirectoryConnectionDTO{Edges: edges, Nodes: nodes, PageInfo: pageInfo}, nil
}

// #endregion
