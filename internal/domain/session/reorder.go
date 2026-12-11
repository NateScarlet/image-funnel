package session

import (
	"context"
	"fmt"
	"main/internal/apperror"
	"main/internal/domain/image"
	"main/internal/scalar"
	"main/internal/shared"
	"slices"
)

// ErrNoCurrentImage 在本轮已走完、没有当前图时执行相似度重排。
var ErrNoCurrentImage = apperror.New("INVALID_OPERATION", "no current image", "当前没有正在处理的图片")

// #region Session Methods

// SimilarityReorderMembers 返回参与相似度重排的图片：当前轮队列中的
// 「已标 KEEP 的图片 + 尚未标记的图片」，再补上当前图（即使它已标为搁置或排除，
// 界面始终把当前图视为未处理），按 ID 去重并保持当前队列顺序。
// 已被物理移除的图片不进入。
func (s *Session) SimilarityReorderMembers() []*image.Image {
	current := s.CurrentImage()
	members := make([]*image.Image, 0, len(s.queue)+1)
	seen := make(map[scalar.ID]bool, len(s.queue)+1)
	for _, idx := range s.queue {
		img := s.images[idx]
		if s.removed[img.ID()] {
			continue
		}
		action, marked := s.actions[img.ID()]
		if marked && action != shared.ImageActionKeep {
			continue
		}
		seen[img.ID()] = true
		members = append(members, img)
	}
	if current != nil && !s.removed[current.ID()] && !seen[current.ID()] {
		members = append(members, current)
	}
	return members
}

// NextRoundOrdered 以给定顺序开启新一轮：复用换轮的状态保存与撤销逻辑，
// 但不应用操作耗时排序或防连续对调，筛选条件保持不变。
func (s *Session) NextRoundOrdered(orderedImages []*image.Image) error {
	members := make([]*image.Image, len(orderedImages))
	copy(members, orderedImages)
	return s.openRound(nil, members, false)
}

// #endregion

// #region Service Methods

// ReorderBySimilarity 以「保留 + 未处理 + 当前图」的图片开启按相似度分组排列的新一轮。
// 每个分辨率组独立构建共享变化块集合，只比较发生变化的块；不同分辨率互不相似、各自成组。
// 整个操作只压入一个撤销项，且不修改图片标记、耗时、XMP 与目录配置。
func (s *Service) ReorderBySimilarity(ctx context.Context, id scalar.ID, imageSimilarity image.Similarity) error {
	sess, release, err := s.sessionRepo.Acquire(ctx, id)
	if err != nil {
		return err
	}
	defer release()

	current := sess.CurrentImage()
	if current == nil {
		return ErrNoCurrentImage
	}

	members := sess.SimilarityReorderMembers()

	// 每张成员图只解码一次，后续聚类与比较都只读描述子。
	descriptors := make(map[scalar.ID]image.SimilarityDescriptor, len(members))
	for _, img := range members {
		descriptor, err := imageSimilarity.Describe(ctx, img.RelPath())
		if err != nil {
			return fmt.Errorf("describe image %s: %w", img.RelPath(), err)
		}
		descriptors[img.ID()] = descriptor
	}

	groups := resolutionGroups(members, descriptors)
	currentGroup := 0
	for gi, group := range groups {
		if slices.ContainsFunc(group, func(img *image.Image) bool { return img.ID() == current.ID() }) {
			currentGroup = gi
			break
		}
	}

	// 当前图所在组在首位，其余组按原队列顺序稳定排列。
	groupOrder := make([]int, 0, len(groups))
	groupOrder = append(groupOrder, currentGroup)
	for gi := range groups {
		if gi != currentGroup {
			groupOrder = append(groupOrder, gi)
		}
	}

	ordered := make([]*image.Image, 0, len(members))
	for _, gi := range groupOrder {
		ordered = append(ordered, orderGroup(groups[gi], current, descriptors, imageSimilarity)...)
	}

	if err := sess.NextRoundOrdered(ordered); err != nil {
		return err
	}

	s.sessionSaved.Publish(ctx, sess.ID())
	return nil
}

// orderGroup 为一个分辨率组构建共享变化块集合，再在组内做聚类链式排序。
func orderGroup(group []*image.Image, current *image.Image, descriptors map[scalar.ID]image.SimilarityDescriptor, similarity image.Similarity) []*image.Image {
	// 组内参考：当前图在该组时用当前图，否则用该组在原顺序中的第一张。
	reference := group[0]
	for _, img := range group {
		if img.ID() == current.ID() {
			reference = img
			break
		}
	}

	blocks := sharedChangedBlocks(reference, group, descriptors, similarity)
	return OrderBySimilarity(group, current, func(a, b *image.Image) float64 {
		descriptorA, descriptorB := descriptors[a.ID()], descriptors[b.ID()]
		if !descriptorA.ComparableWith(descriptorB) {
			return 0
		}
		return similarity.Similarity(descriptorA, descriptorB, blocks)
	})
}

// sharedChangedBlocks 以参考图为基准逐图扩张变化块集合；集合覆盖全部块后不再继续比较。
func sharedChangedBlocks(reference *image.Image, group []*image.Image, descriptors map[scalar.ID]image.SimilarityDescriptor, similarity image.Similarity) []int {
	referenceDescriptor := descriptors[reference.ID()]
	changed := make([]bool, len(referenceDescriptor.Blocks))
	remaining := len(changed)

	for _, img := range group {
		if remaining == 0 {
			break
		}
		if img.ID() == reference.ID() {
			continue
		}
		for _, block := range similarity.ChangedBlocks(referenceDescriptor, descriptors[img.ID()]) {
			if changed[block] {
				continue
			}
			changed[block] = true
			remaining--
		}
	}

	blocks := make([]int, 0, len(changed)-remaining)
	for block, isChanged := range changed {
		if isChanged {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// resolutionKey 是描述子的分辨率分组键。
type resolutionKey struct {
	width  int
	height int
}

// resolutionGroups 按描述子分辨率分组，组与组内成员都保持原顺序。
func resolutionGroups(members []*image.Image, descriptors map[scalar.ID]image.SimilarityDescriptor) [][]*image.Image {
	groupIndex := make(map[resolutionKey]int)
	groups := make([][]*image.Image, 0)
	for _, img := range members {
		descriptor := descriptors[img.ID()]
		key := resolutionKey{width: descriptor.Width, height: descriptor.Height}
		gi, ok := groupIndex[key]
		if !ok {
			gi = len(groups)
			groupIndex[key] = gi
			groups = append(groups, nil)
		}
		groups[gi] = append(groups[gi], img)
	}
	return groups
}

// #endregion
