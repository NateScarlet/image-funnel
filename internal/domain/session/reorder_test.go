package session

import (
	"context"
	"fmt"
	"main/internal/domain/image"
	"main/internal/domain/relpath"
	"main/internal/scalar"
	"main/internal/shared"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #region 聚类与链式排列

// orderFor 用图片 ID 之间的相似度函数驱动排序，便于直接表达聚类与链式选择的期望。
func orderFor(members []*image.Image, current *image.Image, similarity func(a, b scalar.ID) float64) []*image.Image {
	return OrderBySimilarity(members, current, func(a, b *image.Image) float64 {
		return similarity(a.ID(), b.ID())
	})
}

func TestOrderBySimilarity_CurrentFirstAndClustersContiguous(t *testing.T) {
	images := createTestImages(t, 4)
	a, b, c, d := images[0], images[1], images[2], images[3]

	ordered := orderFor(images, a, func(x, y scalar.ID) float64 {
		switch {
		case pair(x, y, a.ID(), b.ID()):
			return 0.9
		case pair(x, y, c.ID(), d.ID()):
			return 0.9
		}
		return 0
	})

	assert.Equal(t, a.ID(), ordered[0].ID(), "当前图应在首位")
	assertContiguous(t, ordered, a, b)
	assertContiguous(t, ordered, c, d)
}

func TestOrderBySimilarity_ChainsClusterNearestNeighbor(t *testing.T) {
	images := createTestImages(t, 5)
	a, b, c, d, e := images[0], images[1], images[2], images[3], images[4]

	ordered := orderFor(images, a, func(x, y scalar.ID) float64 {
		switch {
		case pair(x, y, a.ID(), c.ID()):
			return 0.9
		case pair(x, y, b.ID(), d.ID()):
			return 0.75
		case pair(x, y, c.ID(), d.ID()):
			return 0.4
		case pair(x, y, c.ID(), b.ID()):
			return 0.2
		case pair(x, y, c.ID(), e.ID()):
			return 0.1
		}
		return 0
	})

	// 簇 {a,c} 在首位，链尾 c 与簇 {b,d} 最相似（经 d），故先 d 再 b，最后 e
	assert.Equal(t, []scalar.ID{a.ID(), c.ID(), d.ID(), b.ID(), e.ID()}, idsOf(ordered))
}

func TestOrderBySimilarity_TiesKeepOriginalOrder(t *testing.T) {
	images := createTestImages(t, 3)
	a, b, c := images[0], images[1], images[2]

	// 三者同簇且相似度并列：簇内链式排列应保持原顺序
	ordered := orderFor(images, a, func(x, y scalar.ID) float64 {
		if x == y {
			return 1
		}
		return 0.9
	})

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

// assertContiguous 断言给定图片在结果中占据连续的位置。
func assertContiguous(t *testing.T, ordered []*image.Image, want ...*image.Image) {
	t.Helper()
	positions := make([]int, 0, len(want))
	for _, img := range want {
		idx := slices.IndexFunc(ordered, func(o *image.Image) bool { return o.ID() == img.ID() })
		require.NotEqual(t, -1, idx, "图片 %s 应在结果中", img.ID())
		positions = append(positions, idx)
	}
	slices.Sort(positions)
	for i := 1; i < len(positions); i++ {
		assert.Equal(t, positions[i-1]+1, positions[i], "相似的一组应连续")
	}
}

// #endregion

// #region 聚合操作

func TestSession_SimilarityReorderMembers_KeepsKeepAndPending(t *testing.T) {
	images := createTestImages(t, 4)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	require.NoError(t, sess.MarkImage(images[0].ID(), shared.ImageActionKeep))
	require.NoError(t, sess.MarkImage(images[1].ID(), shared.ImageActionReject))
	require.NoError(t, sess.MarkImage(images[2].ID(), shared.ImageActionShelve))
	// images[3] 未处理，且是当前图

	members := sess.SimilarityReorderMembers()
	assert.Equal(t, []scalar.ID{images[0].ID(), images[3].ID()}, idsOf(members))
}

// 当前图即使已标为 SHELVE/REJECT 也参与重排：界面始终把当前图视为未处理。
func TestSession_SimilarityReorderMembers_IncludesMarkedCurrentImage(t *testing.T) {
	for _, action := range []shared.ImageAction{shared.ImageActionShelve, shared.ImageActionReject} {
		t.Run(action.String(), func(t *testing.T) {
			images := createTestImages(t, 2)
			sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

			require.NoError(t, sess.MarkImage(images[0].ID(), action))
			// 开启新一轮后，当前图就是上一轮已标记的图片
			require.NoError(t, sess.NextRoundOrdered([]*image.Image{images[0]}))

			assert.Equal(t, action, sess.actions[images[0].ID()])
			assert.Equal(t, images[0].ID(), sess.CurrentImage().ID())
			assert.Equal(t, []scalar.ID{images[0].ID()}, idsOf(sess.SimilarityReorderMembers()))
		})
	}
}

func TestSession_SimilarityReorderMembers_ExcludesRemoved(t *testing.T) {
	images := createTestImages(t, 2)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	removed, err := sess.removeImageByRelPath(images[0].RelPath(), true)
	require.NoError(t, err)
	require.True(t, removed)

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

	svc, _, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptorOf(images[0].Width(), images[0].Height(), 1),
		images[2].RelPath(): descriptorOf(images[2].Width(), images[2].Height(), 2),
	})
	sim.set(1, 2, 0.6)
	duration := scalar.DurationFromStandard(7)
	sess.durations[images[0].ID()] = duration

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))

	assert.Equal(t, []scalar.ID{images[2].ID(), images[0].ID()}, queueIDsOf(sess))
	assert.Equal(t, 1, sess.CurrentRound())
	assert.Equal(t, 0, sess.CurrentIndex())
	assert.Equal(t, duration, sess.durations[images[0].ID()], "重排不修改操作耗时")
	assert.Equal(t, shared.ImageActionKeep, sess.actions[images[0].ID()], "KEEP 标记应保留")
	assert.Equal(t, shared.ImageActionReject, sess.actions[images[1].ID()], "REJECT 不进入新一轮也不改标记")
	assert.Equal(t, []relpath.Path{images[0].RelPath(), images[2].RelPath()}, sim.described,
		"只为新一轮成员计算描述子")
}

// 不同分辨率分属不同组：当前图所在组在首位，其余组保持原队列顺序。
func TestService_ReorderBySimilarity_ResolutionGroups(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 4)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	svc, _, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	// img0 100x100（当前图）、img1 200x100、img2 100x100、img3 200x100
	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptorOf(100, 100, 1),
		images[1].RelPath(): descriptorOf(200, 100, 2),
		images[2].RelPath(): descriptorOf(100, 100, 3),
		images[3].RelPath(): descriptorOf(200, 100, 4),
	})
	sim.set(1, 3, 0.9) // img0-img2 同分辨率
	sim.set(2, 4, 0.9) // img1-img3 同分辨率
	sim.set(1, 2, 1.0) // 跨分辨率：尺寸不同，原始相似度再高也应视为 0

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))

	// 当前组 [img0,img2] 在首位；另一组 [img1,img3] 保持组内链式与原组顺序
	assert.Equal(t, []scalar.ID{images[0].ID(), images[2].ID(), images[1].ID(), images[3].ID()}, queueIDsOf(sess))
}

// 本轮已走完（没有当前图）时直接失败，不回退到首图。
func TestService_ReorderBySimilarity_NoCurrentImageFails(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 2)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())
	require.NoError(t, sess.MarkImage(images[0].ID(), shared.ImageActionReject))
	require.NoError(t, sess.MarkImage(images[1].ID(), shared.ImageActionReject))
	require.Nil(t, sess.CurrentImage())

	svc, _, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	before := queueIDsOf(sess)
	err := svc.ReorderBySimilarity(ctx, sess.ID(), newFakeSimilarity(nil))

	assert.ErrorIs(t, err, ErrNoCurrentImage)
	assert.Equal(t, before, queueIDsOf(sess), "失败时不应改变队列")
}

// 共享变化块集合覆盖全图后不再继续与后续成员比较。
func TestService_ReorderBySimilarity_SharedBlocksStopExpanding(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 4)
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	svc, _, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	// 两张图各覆盖一个块，第三张成员的扩张不会被调用
	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptorOf(100, 100, 1, 1),
		images[1].RelPath(): descriptorOf(100, 100, 2, 1),
		images[2].RelPath(): descriptorOf(100, 100, 1, 2),
		images[3].RelPath(): descriptorOf(100, 100, 3, 3),
	})

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))

	assert.Len(t, sim.changedCalls, 2, "集合覆盖全图后应停止扩张")
	for _, blocks := range sim.blockSets {
		assert.Equal(t, []int{0, 1}, blocks, "比较只发生在共享变化块集合上")
	}
}

// 当前图已标 SHELVE/REJECT 时仍参与重排并位于首位。
func TestService_ReorderBySimilarity_MarkedCurrentStillReorders(t *testing.T) {
	for _, action := range []shared.ImageAction{shared.ImageActionShelve, shared.ImageActionReject} {
		t.Run(action.String(), func(t *testing.T) {
			ctx := context.Background()
			images := createTestImages(t, 2)
			sess := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

			require.NoError(t, sess.MarkImage(images[0].ID(), action))
			require.NoError(t, sess.NextRoundOrdered([]*image.Image{images[0]}))
			require.Equal(t, images[0].ID(), sess.CurrentImage().ID())

			svc, _, cleanup := newReorderTestService(t, sess, images)
			defer cleanup()

			sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
				images[0].RelPath(): descriptorOf(100, 100, 1),
			})
			require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))

			assert.Equal(t, []scalar.ID{images[0].ID()}, queueIDsOf(sess))
			assert.Equal(t, 2, sess.CurrentRound())
			assert.Equal(t, action, sess.actions[images[0].ID()], "当前图原有标记应保持不变")
		})
	}
}

func TestService_ReorderBySimilarity_CanUndo(t *testing.T) {
	ctx := context.Background()
	images := createTestImages(t, 2)
	filter := &shared.ImageFilters{Rating: []int{0}}
	sess := New(scalar.ToID("s1"), scalar.ToID("d1"), filter, 10, images, image.NewFilterBuilder())

	svc, metaRepo, cleanup := newReorderTestService(t, sess, images)
	defer cleanup()

	before := queueIDsOf(sess)
	sim := newFakeSimilarity(map[relpath.Path]image.SimilarityDescriptor{
		images[0].RelPath(): descriptorOf(100, 100, 1),
		images[1].RelPath(): descriptorOf(100, 100, 2),
	})
	sim.set(1, 2, 1)

	require.NoError(t, svc.ReorderBySimilarity(ctx, sess.ID(), sim))
	require.Equal(t, 1, sess.CurrentRound())
	require.NoError(t, svc.Undo(ctx, sess.ID()))

	assert.Equal(t, before, queueIDsOf(sess))
	assert.Equal(t, 0, sess.CurrentRound())
	assert.Equal(t, 0, sess.CurrentIndex())
	assert.Same(t, filter, sess.Filter(), "筛选条件应恢复")
	assert.Empty(t, metaRepo.Data, "重排不应写 XMP")
}

// newReorderTestService 组装相似度重排用例所需的最小服务依赖。
func newReorderTestService(t *testing.T, sess *Session, images []*image.Image) (*Service, *FakeMetadataRepo, func()) {
	t.Helper()

	metaRepo := NewFakeMetadataRepo()
	imgRepo := &FakeImageRepo{MetaRepo: metaRepo, Images: map[relpath.Path]*image.Image{}}
	for _, img := range images {
		imgRepo.Images[img.RelPath()] = img
	}
	sessionRepo := &FakeSessionRepo{Sessions: map[scalar.ID]*Session{sess.ID(): sess}}
	svc, cleanup := newNextRoundTestService(t, sessionRepo, metaRepo, imgRepo, &mockSessionSaved{ids: make(chan scalar.ID, 4)})
	return svc, metaRepo, cleanup
}

// #endregion

// #region Fakes

type fakeSimilarity struct {
	descriptors  map[relpath.Path]image.SimilarityDescriptor
	values       map[[2]uint64]float64
	described    []relpath.Path
	changedCalls [][2]uint64
	blockSets    [][]int
	err          error
}

func newFakeSimilarity(descriptors map[relpath.Path]image.SimilarityDescriptor) *fakeSimilarity {
	return &fakeSimilarity{
		descriptors: descriptors,
		values:      make(map[[2]uint64]float64),
	}
}

func descriptorOf(width, height int, hashes ...uint64) image.SimilarityDescriptor {
	blocks := make([]image.SimilarityBlock, len(hashes))
	for i, hash := range hashes {
		blocks[i] = image.SimilarityBlock{Hash: hash}
	}
	return image.SimilarityDescriptor{Width: width, Height: height, Blocks: blocks}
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

// ChangedBlocks 用块哈希是否完全相同判定变化，变化集合由测试数据直接控制。
func (f *fakeSimilarity) ChangedBlocks(reference, other image.SimilarityDescriptor) []int {
	f.changedCalls = append(f.changedCalls, [2]uint64{firstHash(reference), firstHash(other)})
	changed := make([]int, 0)
	for i := range reference.Blocks {
		if i >= len(other.Blocks) {
			break
		}
		if reference.Blocks[i].Hash != other.Blocks[i].Hash {
			changed = append(changed, i)
		}
	}
	return changed
}

func (f *fakeSimilarity) Similarity(a, b image.SimilarityDescriptor, blocks []int) float64 {
	f.blockSets = append(f.blockSets, slices.Clone(blocks))
	if len(a.Blocks) == 0 || len(b.Blocks) == 0 {
		return 0
	}
	if v, ok := f.values[[2]uint64{firstHash(a), firstHash(b)}]; ok {
		return v
	}
	if v, ok := f.values[[2]uint64{firstHash(b), firstHash(a)}]; ok {
		return v
	}
	return 0
}

func firstHash(d image.SimilarityDescriptor) uint64 {
	if len(d.Blocks) == 0 {
		return 0
	}
	return d.Blocks[0].Hash
}

var _ image.Similarity = (*fakeSimilarity)(nil)

// #endregion
