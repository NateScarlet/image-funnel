package session

import (
	"main/internal/domain/image"
	"main/internal/domain/metadata"
	"main/internal/scalar"
	"main/internal/shared"
	"main/internal/testutil"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewSession_ShouldInitializeCorrectly(t *testing.T) {
	filter := &shared.ImageFilters{Rating: []int{0, 1, 2}}
	images := createTestImages(t, 10)

	session := New(scalar.ToID("test-id"), scalar.ToID("test-dir-id"), filter, 5, images, image.NewFilterBuilder())

	assert.NotEmpty(t, session.ID(), "Session ID should not be empty")
	assert.Equal(t, scalar.ToID("test-dir-id"), session.DirectoryID(), "DirectoryID should match")
	assert.Equal(t, filter, session.Filter(), "Filter should match")
	assert.Equal(t, 5, session.TargetKeep(), "TargetKeep should match")
	assert.False(t, session.Stats().IsCompleted, "IsCompleted should be false initially")
	assert.Equal(t, 10, len(ImagesOf(session)), "Images count should match")
	assert.Equal(t, 10, len(session.queue), "Queue count should match")
	assert.Equal(t, 0, session.CurrentIndex(), "CurrentIndex should be 0")
	assert.False(t, session.CanUndo(), "CanUndo should be false initially")
}

func TestCurrentImage_ShouldReturnCorrectImage(t *testing.T) {
	session := setupTestSession(t, 10, 5)

	currentImage := session.CurrentImage()
	assert.NotNil(t, currentImage, "CurrentImage should not be nil")
	assert.Equal(t, session.images[session.queue[0]].ID(), currentImage.ID(), "CurrentImage ID should match")

	firstImageID := session.images[session.queue[0]].ID()
	err := session.MarkImage(firstImageID, shared.ImageActionKeep)
	require.NoError(t, err)

	currentImage = session.CurrentImage()
	assert.NotNil(t, currentImage, "CurrentImage should not be nil")
	assert.NotEqual(t, firstImageID, currentImage.ID(), "CurrentImage ID should not match first image")
	assert.Equal(t, session.images[session.queue[1]].ID(), currentImage.ID(), "CurrentImage ID should match second image")
}

func TestSession_KeptImages(t *testing.T) {
	images := []*image.Image{
		image.New(scalar.ToID("1"), "b.jpg", testutil.Rel(t, "path/b.jpg"), scalar.ToID("d1"), 100, time.Now(), nil, 100, 100),
		image.New(scalar.ToID("2"), "a.jpg", testutil.Rel(t, "path/a.jpg"), scalar.ToID("d1"), 200, time.Now(), nil, 100, 100),
		image.New(scalar.ToID("3"), "c.jpg", testutil.Rel(t, "path/c.jpg"), scalar.ToID("d1"), 300, time.Now(), nil, 100, 100),
		image.New(scalar.ToID("4"), "d.jpg", testutil.Rel(t, "path/d.jpg"), scalar.ToID("d1"), 400, time.Now(), nil, 100, 100),
	}

	session := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	kept := session.KeptImages(10, 0)
	assert.Empty(t, kept, "Should be empty initially")

	require.NoError(t, session.MarkImage(scalar.ToID("1"), shared.ImageActionReject)) // b.jpg
	require.NoError(t, session.MarkImage(scalar.ToID("2"), shared.ImageActionKeep))   // a.jpg
	require.NoError(t, session.MarkImage(scalar.ToID("3"), shared.ImageActionKeep))   // c.jpg

	kept = session.KeptImages(10, 0)
	require.Len(t, kept, 2)
	assert.Equal(t, "a.jpg", kept[0].Filename())
	assert.Equal(t, "c.jpg", kept[1].Filename())

	kept = session.KeptImages(1, 0)
	require.Len(t, kept, 1)
	assert.Equal(t, "a.jpg", kept[0].Filename())

	kept = session.KeptImages(10, 1)
	require.Len(t, kept, 1)
	assert.Equal(t, "c.jpg", kept[0].Filename())

	kept = session.KeptImages(1, 1)
	require.Len(t, kept, 1)
	assert.Equal(t, "c.jpg", kept[0].Filename())

	kept = session.KeptImages(10, 5)
	assert.Empty(t, kept)
}

// KeptImages 与 Stats().TotalKept 必须使用同一口径：
// 改筛选后，不再匹配筛选条件且本会话未提交过的 KEEP 图不应再出现在保留列表中。
func TestSession_KeptImages_ShouldMatchStatsAfterFilterChange(t *testing.T) {
	newRatingImage := func(id, filename string, rating int) *image.Image {
		return image.New(
			scalar.ToID(id), filename, testutil.Rel(t, "path/"+filename), scalar.ToID("d1"),
			100, time.Now(), metadata.NewXMPData(rating, "", time.Time{}, ""), 100, 100,
		)
	}

	images := []*image.Image{
		newRatingImage("1", "a.jpg", 1),
		newRatingImage("2", "b.jpg", 2),
		newRatingImage("3", "c.jpg", 3),
		newRatingImage("4", "d.jpg", 4),
		newRatingImage("5", "e.jpg", 5),
	}

	session := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	require.NoError(t, session.MarkImage(scalar.ToID("1"), shared.ImageActionKeep)) // a.jpg rating 1
	require.NoError(t, session.MarkImage(scalar.ToID("2"), shared.ImageActionKeep)) // b.jpg rating 2
	require.Len(t, session.KeptImages(-1, 0), 2)

	// 改筛选：只保留 rating 4、5
	require.NoError(t, session.NextRound(&shared.ImageFilters{Rating: []int{4, 5}}, []*image.Image{images[3], images[4]}))

	assert.Empty(t, session.KeptImages(-1, 0), "不再匹配筛选条件的保留图片应从列表移除")
	assert.Equal(t, session.Stats().TotalKept, len(session.KeptImages(-1, 0)), "KeptImages 与 TotalKept 口径一致")

	// 基准集合保持旧语义：baselinesForMark 取会话内全部 KEEP 图，不受筛选条件影响。
	// 必须在 MarkCommitted 之前断言：否则「已提交」也会让过滤后的集合返回同两张图，无法区分口径。
	require.NoError(t, session.MarkImage(scalar.ToID("4"), shared.ImageActionReject))
	samples := session.LiveSamples()
	require.NotEmpty(t, samples)
	baselineIDs := make([]scalar.ID, 0, len(samples[len(samples)-1].Baselines))
	for _, baseline := range samples[len(samples)-1].Baselines {
		baselineIDs = append(baselineIDs, baseline.ID)
	}
	assert.ElementsMatch(t, []scalar.ID{scalar.ToID("1"), scalar.ToID("2")}, baselineIDs)

	// 本会话已提交过的图片不受筛选条件影响，仍然保留（与 Stats 一致）
	session.MarkCommitted(scalar.ToID("1"))
	kept := session.KeptImages(-1, 0)
	require.Len(t, kept, 1)
	assert.Equal(t, scalar.ToID("1"), kept[0].ID())
	assert.Equal(t, 1, session.Stats().TotalKept)

	session.MarkCommitted(scalar.ToID("2"))
	assert.Equal(t, session.Stats().TotalKept, len(session.KeptImages(-1, 0)))

	// 分页在过滤后的集合上保持确定性（按文件名排序）
	paged := session.KeptImages(1, 0)
	require.Len(t, paged, 1)
	assert.Equal(t, "a.jpg", paged[0].Filename())
	paged = session.KeptImages(1, 1)
	require.Len(t, paged, 1)
	assert.Equal(t, "b.jpg", paged[0].Filename())
	assert.Empty(t, session.KeptImages(1, 2))
}

// 物理移除优先于「已提交」例外：被移除的 KEEP 图即使在本会话提交过也不再返回，
// 与 Stats().TotalKept 保持一致。
func TestSession_KeptImages_ExcludesRemovedImages(t *testing.T) {
	images := createTestImages(t, 2)
	session := New(scalar.ToID("s1"), scalar.ToID("d1"), nil, 10, images, image.NewFilterBuilder())

	removedID := images[0].ID()
	require.NoError(t, session.MarkImage(removedID, shared.ImageActionKeep))
	session.MarkCommitted(removedID)

	_, err := session.removeImageByRelPath(images[0].RelPath(), true)
	require.NoError(t, err)

	assert.Empty(t, session.KeptImages(-1, 0), "已物理移除的图片不应出现在保留列表")
	assert.Equal(t, 0, session.Stats().TotalKept, "已物理移除的图片不应计入 TotalKept")
}
