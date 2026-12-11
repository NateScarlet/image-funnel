package session

import (
	"context"
	"fmt"
	"main/internal/domain/image"
	"main/internal/domain/relpath"
	"main/internal/scalar"
	"main/internal/shared"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #region 链式最近邻排序

// orderFor 用图片 ID 之间的相似度函数驱动排序，便于直接表达链式选择的期望。
func orderFor(members []*image.Image, current *image.Image, similarity func(a, b scalar.ID) float64) []*image.Image {
	return OrderBySimilarity(members, current, func(a, b *image.Image) float64 {
		return similarity(a.ID(), b.ID())
	})
}

func TestOrderBySimilarity_ChainsNearestNeighbor(t *testing.T) {
	images := createTestImages(t, 4)
	a, b, c, d := images[0], images[1], images[2], images[3]

	ordered := orderFor(images, a, func(x, y scalar.ID) float64 {
		switch {
		case pair(x, y, a.ID(), b.ID()):
			return 0.1
		case pair(x, y, a.ID(), c.ID()):
			return 0.9
		case pair(x, y, a.ID(), d.ID()):
			return 0.2
		case pair(x, y, c.ID(), b.ID()):
			return 0.3
		case pair(x, y, c.ID(), d.ID()):
			return 0.8
		case pair(x, y, d.ID(), b.ID()):
			return 0.7
		}
		return 0
	})

	assert.Equal(t, []scalar.ID{a.ID(), c.ID(), d.ID(), b.ID()}, idsOf(ordered))
}

func TestOrderBySimilarity_TiesKeepOriginalOrder(t *testing.T) {
	images := createTestImages(t, 3)
	a, b, c := images[0], images[1], images[2]

	ordered := orderFor(images, a, func(x, y scalar.ID) float64 {
		if pair(x, y, a.ID(), b.ID()) || pair(x, y, a.ID(), c.ID()) {
			return 0.5
		}
		return 0
	})

	// a 与 b、c 并列时取原队列靠前者 b
	assert.Equal(t, []scalar.ID{a.ID(), b.ID(), c.ID()}, idsOf(ordered))
}

func TestOrderBySimilarity_IncomparableMembersKeepStableOrder(t *testing.T) {
	images := createTestImages(t, 4)
	a, b, c, d := images[0], images[1], images[2], images[3]

	ordered := orderFor(images, a, func(x, y scalar.ID) float64 {
		// a 与所有人不可比较：应回退到原顺序最靠前的 b，再从 b 继续成链
		if pair(x, y, b.ID(), c.ID()) {
			return 0.9
		}
		return 0
	})

	assert.Equal(t, []scalar.ID{a.ID(), b.ID(), c.ID(), d.ID()}, idsOf(ordered))
}

func TestOrderBySimilarity_CurrentNotInMembersUsesFirstMember(t *testing.T) {
	images := createTestImages(t, 3)
	a, b, c := images[0], images[1], images[2]
	outside := createTestImages(t, 1)[0]

	ordered := orderFor(images, outside, func(x, y scalar.ID) float64 {
		if pair(x, y, b.ID(), c.ID()) {
			return 1
		}
		return 0
	})

	assert.Equal(t, []scalar.ID{a.ID(), b.ID(), c.ID()}, idsOf(ordered))
}

func pair(x, y, wantX, wantY scalar.ID) bool {
	return (x == wantX && y == wantY) || (x == wantY && y == wantX)
}

// #endregion

// #region 聚合操作

func TestSession_SimilarityReorderMembers_KeepsKeepAndPending(t *testing.T) {
	images := createTestImages(t, 4)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	require.NoError(t, sess.MarkImage(images[0].ID(), shared.ImageActionKeep))
	require.NoError(t, sess.MarkImage(images[1].ID(), shared.ImageActionReject))
	require.NoError(t, sess.MarkImage(images[2].ID(), shared.ImageActionShelve))
	// images[3] 未处理

	members := sess.SimilarityReorderMembers()
	assert.Equal(t, []scalar.ID{images[0].ID(), images[3].ID()}, idsOf(members))
}

func TestSession_SimilarityReorderMembers_ExcludesRemoved(t *testing.T) {
	images := createTestImages(t, 2)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())
	sess.removed[images[0].ID()] = true

	assert.Equal(t, []scalar.ID{images[1].ID()}, idsOf(sess.SimilarityReorderMembers()))
}

func TestSession_NextRoundOrdered_DoesNotSortOrSwap(t *testing.T) {
	images := createTestImages(t, 3)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), &shared.ImageFilters{}, 10, images, image.NewFilterBuilder())

	// 若走 NextRound，耗时会重排、当前图片会被对调；NextRoundOrdered 必须原样采用给定顺序
	sess.durations[images[0].ID()] = scalar.DurationFromStandard(10)
	sess.durations[images[1].ID()] = scalar.DurationFromStandard(1)
	sess.durations[images[2].ID()] = scalar.DurationFromStandard(5)

	ordered := []*image.Image{images[2], images[0], images[1]}
	require.NoError(t, sess.NextRoundOrdered(ordered))

	assert.Equal(t, []scalar.ID{images[2].ID(), images[0].ID(), images[1].ID()}, queueIDsOf(sess))
	assert.Equal(t, 1, sess.CurrentRound())
	assert.Equal(t, 0, sess.CurrentIndex())
	assert.Equal(t, images[2].ID(), sess.CurrentImage().ID())
}

// 重排本身是一个撤销步骤：撤销后回到重排前的轮次与进度，不应连带撤销之前的标记。
func TestSession_NextRoundOrdered_UndoIsSingleStep(t *testing.T) {
	images := createTestImages(t, 2)
	filter := &shared.ImageFilters{Rating: []int{1}}
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), filter, 10, images, image.NewFilterBuilder())

	require.NoError(t, sess.MarkImage(images[0].ID(), shared.ImageActionKeep))
	require.NoError(t, sess.MarkImage(images[1].ID(), shared.ImageActionReject))
	require.Equal(t, 2, sess.CurrentIndex())

	require.NoError(t, sess.NextRoundOrdered([]*image.Image{images[0]}))
	require.Equal(t, 1, sess.CurrentRound())

	require.NoError(t, sess.Undo())

	assert.Equal(t, 0, sess.CurrentRound(), "轮次应恢复")
	assert.Equal(t, 2, sess.CurrentIndex(), "应恢复到本轮结束位置，而不是连带撤销上一张标记")
	assert.Len(t, sess.queue, 2)
	assert.Same(t, filter, sess.Filter(), "筛选条件应恢复")
	assert.Equal(t, shared.ImageActionKeep, sess.actions[images[0].ID()])
	assert.Equal(t, shared.ImageActionReject, sess.actions[images[1].ID()])
}

// #endregion

// #region 服务用例

func TestService_ReorderBySimilarity_OrdersMembersAndStartsRound(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 3)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), &shared.ImageFilters{}, 10, images, image.NewFilterBuilder())

	require.NoError(t, sess.MarkImage(images[0].ID(), shared.ImageActionKeep))
	require.NoError(t, sess.MarkImage(images[1].ID(), shared.ImageActionReject))
	// images[2] 未处理，链首应是当前图片 images[2]

	svc, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptor(1, images[0].Width(), images[0].Height()),
		images[2].RelPath(): descriptor(2, images[2].Width(), images[2].Height()),
	})
	sim.set(1, 2, 0.6)

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))

	assert.Equal(t, []scalar.ID{images[2].ID(), images[0].ID()}, queueIDsOf(sess))
	assert.Equal(t, 1, sess.CurrentRound())
	assert.Equal(t, 0, sess.CurrentIndex())
	assert.Equal(t, shared.ImageActionKeep, sess.actions[images[0].ID()], "KEEP 标记应保留")
	assert.Equal(t, shared.ImageActionReject, sess.actions[images[1].ID()], "REJECT 不进入新一轮也不改标记")
	assert.Equal(t, []relpath.Path{images[0].RelPath(), images[2].RelPath()}, sim.described,
		"只为新一轮成员计算描述子")
}

// 尺寸不同视为完全不相似：即使实现的原始相似度更高，也不能被选进可比较链。
func TestService_ReorderBySimilarity_DimensionMismatchIsZero(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 3)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	svc, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	// 当前图片 images[0]：与 images[1] 尺寸不同、与 images[2] 尺寸相同
	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptor(1, 100, 100),
		images[1].RelPath(): descriptor(2, 200, 100),
		images[2].RelPath(): descriptor(3, 100, 100),
	})
	sim.set(1, 2, 1.0) // 尺寸不同，原始相似度再高也应视为 0
	sim.set(1, 3, 0.4)

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))

	assert.Equal(t, []scalar.ID{images[0].ID(), images[2].ID(), images[1].ID()}, queueIDsOf(sess))
}

func TestService_ReorderBySimilarity_CanUndo(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 2)
	filter := &shared.ImageFilters{Rating: []int{0}}
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), filter, 10, images, image.NewFilterBuilder())

	svc, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	before := queueIDsOf(sess)
	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptor(1, 100, 100),
		images[1].RelPath(): descriptor(2, 100, 100),
	})
	sim.set(1, 2, 1)

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))
	require.Equal(t, 1, sess.CurrentRound())
	require.NoError(t, svc.Undo(ctx, sess.ID()))

	assert.Equal(t, before, queueIDsOf(sess))
	assert.Equal(t, 0, sess.CurrentRound())
	assert.Equal(t, 0, sess.CurrentIndex())
	assert.Same(t, filter, sess.Filter(), "筛选条件应恢复")
}

// newReorderTestService 组装相似度重排用例所需的最小服务依赖。
func newReorderTestService(t *testing.T, sess *Session, images []*image.Image) (*Service, func()) {
	t.Helper()

	metaRepo := NewFakeMetadataRepo()
	imgRepo := &FakeImageRepo{MetaRepo: metaRepo, Images: map[relpath.Path]*image.Image{}}
	for _, img := range images {
		imgRepo.Images[img.RelPath()] = img
	}
	sessionRepo := &FakeSessionRepo{Sessions: map[scalar.ID]*Session{sess.ID(): sess}}
	return newNextRoundTestService(t, sessionRepo, metaRepo, imgRepo, &mockSessionSaved{ids: make(chan scalar.ID, 4)})
}

// #endregion

// #region Fakes

type fakeSimilarity struct {
	descriptors map[relpath.Path]image.SimilarityDescriptor
	values      map[[2]uint64]float64
	described   []relpath.Path
	err         error
}

func newFakeSimilarity(descriptors map[relpath.Path]image.SimilarityDescriptor) *fakeSimilarity {
	return &fakeSimilarity{
		descriptors: descriptors,
		values:      make(map[[2]uint64]float64),
	}
}

func descriptor(hash uint64, width, height int) image.SimilarityDescriptor {
	return image.SimilarityDescriptor{Width: width, Height: height, Hashes: []uint64{hash}}
}

func (f *fakeSimilarity) set(a, b uint64, value float64) {
	f.values[[2]uint64{a, b}] = value
}

func (f *fakeSimilarity) Describe(_ context.Context, relPath relpath.Path) (image.SimilarityDescriptor, error) {
	f.described = append(f.described, relPath)
	if f.err != nil {
		return image.SimilarityDescriptor{}, f.err
	}
	d, ok := f.descriptors[relPath]
	if !ok {
		return image.SimilarityDescriptor{}, fmt.Errorf("no descriptor for %s", relPath)
	}
	return d, nil
}

func (f *fakeSimilarity) Similarity(a, b image.SimilarityDescriptor) float64 {
	if len(a.Hashes) == 0 || len(b.Hashes) == 0 {
		return 0
	}
	if v, ok := f.values[[2]uint64{a.Hashes[0], b.Hashes[0]}]; ok {
		return v
	}
	if v, ok := f.values[[2]uint64{b.Hashes[0], a.Hashes[0]}]; ok {
		return v
	}
	return 0
}

var _ image.Similarity = (*fakeSimilarity)(nil)

// #endregion
