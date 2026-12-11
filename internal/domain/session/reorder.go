package session

import (
	"context"
	"fmt"
	"main/internal/domain/image"
	"main/internal/scalar"
	"main/internal/shared"

	"slices"
)

// #region Session Methods

// SimilarityReorderMembers 返回参与相似度重排的图片：当前轮队列中的
// 「已标 KEEP 的图片 + 尚未标记的图片」，各出现一次，保持当前队列顺序。
// SHELVE/REJECT 与已被物理移除的图片不进入。
func (s *Session) SimilarityReorderMembers() []*image.Image {
	members := make([]*image.Image, 0, len(s.queue))
	for _, idx := range s.queue {
		img := s.images[idx]
		if s.removed[img.ID()] {
			continue
		}
		action, marked := s.actions[img.ID()]
		if marked && action != shared.ImageActionKeep {
			continue
		}
		members = append(members, img)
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

// #region 链式最近邻

// OrderBySimilarity 按链式最近邻重排成员：
// 以 current 为链首（current 不在成员中时取成员在原顺序中的第一张），
// 之后每一步在未访问成员中选择与链尾相似度最高的一张。
// 并列时取原顺序靠前者；与链尾相似度全为 0 时也取原顺序最靠前的一张继续成链，
// 从而让不可比较的图片保持稳定顺序。
func OrderBySimilarity(members []*image.Image, current *image.Image, similarity func(a, b *image.Image) float64) []*image.Image {
	if len(members) == 0 {
		return nil
	}

	remaining := slices.Clone(members)

	head := members[0]
	if current != nil {
		for _, img := range members {
			if img.ID() == current.ID() {
				head = img
				break
			}
		}
	}
	remaining = slices.DeleteFunc(remaining, func(img *image.Image) bool { return img.ID() == head.ID() })

	ordered := make([]*image.Image, 0, len(members))
	ordered = append(ordered, head)

	for len(remaining) > 0 {
		last := ordered[len(ordered)-1]
		bestIdx := 0
		bestSimilarity := similarity(last, remaining[0])
		for i := 1; i < len(remaining); i++ {
			if sim := similarity(last, remaining[i]); sim > bestSimilarity {
				bestSimilarity = sim
				bestIdx = i
			}
		}
		// bestSimilarity 为 0 时 bestIdx 仍是原顺序最靠前的一张（并列规则同一实现）
		ordered = append(ordered, remaining[bestIdx])
		remaining = slices.Delete(remaining, bestIdx, bestIdx+1)
	}

	return ordered
}

// #endregion

// #region Service Methods

// ReorderBySimilarity 以「保留 + 未处理」的图片开启按相似度链式排列的新一轮。
// 只有宽高完全相同的图片才参与比较，尺寸不同视为 100% 不同；
// 整个操作只压入一个撤销项，且不修改图片标记、耗时、XMP 与目录配置。
func (s *Service) ReorderBySimilarity(ctx context.Context, id scalar.ID, imageSimilarity image.Similarity) error {
	sess, release, err := s.sessionRepo.Acquire(ctx, id)
	if err != nil {
		return err
	}
	defer release()

	members := sess.SimilarityReorderMembers()
	descriptors := make(map[scalar.ID]image.SimilarityDescriptor, len(members))
	for _, img := range members {
		descriptor, err := imageSimilarity.Describe(ctx, img.RelPath())
		if err != nil {
			return fmt.Errorf("describe image %s: %w", img.RelPath(), err)
		}
		descriptors[img.ID()] = descriptor
	}

	ordered := OrderBySimilarity(members, sess.CurrentImage(), func(a, b *image.Image) float64 {
		da, db := descriptors[a.ID()], descriptors[b.ID()]
		if !da.ComparableWith(db) {
			return 0
		}
		return imageSimilarity.Similarity(da, db)
	})

	if err := sess.NextRoundOrdered(ordered); err != nil {
		return err
	}

	s.sessionSaved.Publish(ctx, sess.ID())
	return nil
}

// #endregion
