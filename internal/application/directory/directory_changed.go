package directory

import (
	"context"
	"iter"
	"main/internal/domain/directory"
	"main/internal/scalar"
	"main/internal/shared"
	"main/internal/util"
	"time"
)

func NewDirectoryChangedOptions(options ...DirectoryChangedOption) *DirectoryChangedOptions {
	var opts = new(DirectoryChangedOptions)
	opts.throttle = time.Second
	for _, i := range options {
		i(opts)
	}
	return opts
}

type DirectoryChangedOptions struct {
	throttle time.Duration
}

type DirectoryChangedOption func(*DirectoryChangedOptions)

func DirectoryChangedWithThrottle(throttle time.Duration) DirectoryChangedOption {
	return func(opts *DirectoryChangedOptions) {
		opts.throttle = throttle
	}
}

// DirectoryChanged 订阅目录变更事件
// 根据过滤器返回变更的目录信息
func (h *Handler) DirectoryChanged(ctx context.Context, filters shared.DirectoryFilters, options ...DirectoryChangedOption) iter.Seq2[*shared.DirectoryDTO, error] {
	var opts = NewDirectoryChangedOptions(options...)

	keyOf := func(event *directory.FileChangedEvent, err error) scalar.ID {
		if err != nil {
			var zero scalar.ID
			return zero
		}
		return event.DirectoryID
	}

	throttledSeq := util.ThrottleBy(h.fileChangedSub.Subscribe(ctx), opts.throttle, keyOf)

	return func(yield func(*shared.DirectoryDTO, error) bool) {
		var filter = h.filterBuilder.Build(filters)
		viewFilter := h.filterBuilder.BuildViews(filters)
		hasViewFilters := hasDirectoryViewFilters(filters)
		for event, err := range throttledSeq {
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}

			dir, err := h.dirSvc.GetDirectory(ctx, event.DirectoryID)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}

			if !filter(dir) {
				continue
			}
			if hasViewFilters {
				view, inspectErr := inspectDirectory(ctx, h.repo, h.dirAnalyzer, dir)
				if inspectErr != nil {
					if !yield(nil, inspectErr) {
						return
					}
					continue
				}
				if !viewFilter(view) {
					continue
				}
			}
			if !yield(h.dtoFactory.New(dir), nil) {
				return
			}
		}
	}
}
