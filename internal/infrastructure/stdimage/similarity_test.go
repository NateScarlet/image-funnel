package stdimage

import (
	"context"
	stdimage "image"
	"image/color"
	"image/png"
	"main/internal/domain/image"
	"main/internal/domain/relpath"
	"main/internal/domain/session"
	"main/internal/scalar"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pattern 生成确定性的彩色纹理，seed 不同即内容无关。
func pattern(width, height, seed int) stdimage.Image {
	img := stdimage.NewRGBA(stdimage.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{
				R: uint8((x*3 + y*5 + seed*37) % 256),
				G: uint8((x*7 + y*11 + seed*53) % 256),
				B: uint8((x*13 + y*17 + seed*71) % 256),
				A: 255,
			})
		}
	}
	return img
}

// repaint 复制原图并局部重绘一块区域，模拟「同一张图的局部修改」。
func repaint(src stdimage.Image, rect stdimage.Rectangle) stdimage.Image {
	bounds := src.Bounds()
	dst := stdimage.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			dst.Set(x, y, src.At(x, y))
		}
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Set(x, y, color.RGBA{R: 250, G: 20, B: 20, A: 255})
		}
	}
	return dst
}

// blur 做盒式模糊，模拟「整体相似但细节被平滑」的变体。
func blur(src stdimage.Image, radius int) stdimage.Image {
	bounds := src.Bounds()
	dst := stdimage.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			var r, g, b, count int
			for dy := -radius; dy <= radius; dy++ {
				for dx := -radius; dx <= radius; dx++ {
					px, py := x+dx, y+dy
					if !(stdimage.Point{X: px, Y: py}).In(bounds) {
						continue
					}
					pr, pg, pb, _ := src.At(px, py).RGBA()
					r += int(pr >> 8)
					g += int(pg >> 8)
					b += int(pb >> 8)
					count++
				}
			}
			dst.Set(x, y, color.RGBA{R: uint8(r / count), G: uint8(g / count), B: uint8(b / count), A: 255})
		}
	}
	return dst
}

// hueShift 轮换 RGB 通道，模拟整体色调偏移。
func hueShift(src stdimage.Image) stdimage.Image {
	bounds := src.Bounds()
	dst := stdimage.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := src.At(x, y).RGBA()
			dst.Set(x, y, color.RGBA{R: uint8(g >> 8), G: uint8(b >> 8), B: uint8(r >> 8), A: 255})
		}
	}
	return dst
}

// replaceBackground 保留主体区域，其余区域换成另一张背景图。
func replaceBackground(src stdimage.Image, subject stdimage.Rectangle, background stdimage.Image) stdimage.Image {
	bounds := src.Bounds()
	dst := stdimage.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if (stdimage.Point{X: x, Y: y}).In(subject) {
				dst.Set(x, y, src.At(x, y))
				continue
			}
			dst.Set(x, y, background.At(x, y))
		}
	}
	return dst
}

func describeFile(t *testing.T, root, name string, img stdimage.Image) (Similarity, relpath.Path) {
	t.Helper()

	file, err := os.Create(filepath.Join(root, name))
	require.NoError(t, err)
	require.NoError(t, png.Encode(file, img))
	require.NoError(t, file.Close())

	rel, err := relpath.New(root, name)
	require.NoError(t, err)
	return *NewSimilarity(root), rel
}

func describe(t *testing.T, sim Similarity, rel relpath.Path) image.SimilarityDescriptor {
	t.Helper()
	desc, err := sim.Describe(context.Background(), rel)
	require.NoError(t, err)
	return desc
}

// score 在与参考图的共享变化块集合上比较两图，即重排使用的整图相似度口径。
func score(sim Similarity, reference, candidate image.SimilarityDescriptor) float64 {
	return sim.Similarity(reference, candidate, sim.ChangedBlocks(reference, candidate))
}

// sharedBlocks 复刻服务端的组内共享变化块集合：以参考图为基准逐图扩张，覆盖全图后停止。
func sharedBlocks(reference image.SimilarityDescriptor, candidates []image.SimilarityDescriptor, sim Similarity) []int {
	changed := make([]bool, len(reference.Blocks))
	remaining := len(changed)
	for _, candidate := range candidates {
		if remaining == 0 {
			break
		}
		if !reference.ComparableWith(candidate) {
			continue
		}
		for _, block := range sim.ChangedBlocks(reference, candidate) {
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

// descriptorList 按成员顺序取出描述子，供 sharedBlocks 使用。
func descriptorList(members []*image.Image, descriptors map[scalar.ID]image.SimilarityDescriptor) []image.SimilarityDescriptor {
	list := make([]image.SimilarityDescriptor, len(members))
	for i, img := range members {
		list[i] = descriptors[img.ID()]
	}
	return list
}

func TestSimilarity_SameContentIsIdentical(t *testing.T) {
	root := t.TempDir()
	img := pattern(160, 120, 1)

	sim, rel := describeFile(t, root, "base.png", img)
	base := describe(t, sim, rel)
	sim2, rel2 := describeFile(t, root, "base-copy.png", img)
	copyDesc := describe(t, sim2, rel2)

	assert.True(t, base.ComparableWith(copyDesc))
	assert.Empty(t, sim.ChangedBlocks(base, copyDesc))
	assert.InDelta(t, 1.0, score(sim, base, copyDesc), 1e-9)
}

// 局部重绘只应让被重绘的块进入变化集合，其余块保持与参考一致。
func TestSimilarity_LocalRepaintChangesOnlyItsBlock(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	edited := repaint(base, stdimage.Rect(10, 10, 40, 40))

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, editedRel := describeFile(t, root, "edited.png", edited)

	assert.Equal(t, []int{0}, sim.ChangedBlocks(describe(t, sim, baseRel), describe(t, sim, editedRel)))
}

// 无关图片的所有块都应进入变化集合。
func TestSimilarity_UnrelatedChangesAllBlocks(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)

	changed := sim.ChangedBlocks(describe(t, sim, baseRel), describe(t, sim, unrelatedRel))
	assert.Len(t, changed, 6, "192x128 共 3x2 个块")
}

// 比较只发生在共享变化块集合上：集合外的块无论怎么变都不影响分数。
func TestSimilarity_OnlySharedBlocksAffectScore(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)
	a := describe(t, sim, baseRel)
	b := describe(t, sim, unrelatedRel)

	blocks := []int{1}
	outsideModified := b
	outsideModified.Blocks = slices.Clone(b.Blocks)
	outsideModified.Blocks[0].Hash ^= 0xffffffffffffffff
	outsideModified.Blocks[2].Hash ^= 0xffffffffffffffff
	assert.Equal(t, sim.Similarity(a, b, blocks), sim.Similarity(a, outsideModified, blocks))

	insideModified := b
	insideModified.Blocks = slices.Clone(b.Blocks)
	insideModified.Blocks[1].Hash ^= 0xffffffffffffffff
	assert.NotEqual(t, sim.Similarity(a, b, blocks), sim.Similarity(a, insideModified, blocks))
}

// 三档分数关系：局部重绘 > 整体变体 > 无关图。
func TestSimilarity_ThreeTierScoreRelation(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	local := repaint(base, stdimage.Rect(10, 10, 40, 40))
	overall := blur(base, 8)
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, localRel := describeFile(t, root, "local.png", local)
	_, overallRel := describeFile(t, root, "overall.png", overall)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)
	baseDesc := describe(t, sim, baseRel)
	localDesc := describe(t, sim, localRel)
	overallDesc := describe(t, sim, overallRel)
	unrelatedDesc := describe(t, sim, unrelatedRel)

	// 与重排一致：在同一共享变化块集合上比较
	blocks := sharedBlocks(baseDesc, []image.SimilarityDescriptor{localDesc, overallDesc, unrelatedDesc}, sim)
	localScore := sim.Similarity(baseDesc, localDesc, blocks)
	overallScore := sim.Similarity(baseDesc, overallDesc, blocks)
	unrelatedScore := sim.Similarity(baseDesc, unrelatedDesc, blocks)

	assert.Greater(t, localScore, overallScore, "局部重绘 (%f) 应高于整体变体 (%f)", localScore, overallScore)
	assert.Greater(t, overallScore, unrelatedScore, "整体变体 (%f) 应高于无关图 (%f)", overallScore, unrelatedScore)
}

// 同一原图的多个局部重绘变体应在聚类结果中连续。
func TestSimilarity_LocalRepaintsStayTogether(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	editedA := repaint(base, stdimage.Rect(10, 10, 40, 40))
	editedB := repaint(base, stdimage.Rect(130, 70, 160, 100))
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, editedARel := describeFile(t, root, "edited-a.png", editedA)
	_, editedBRel := describeFile(t, root, "edited-b.png", editedB)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)

	baseImg := domainImage(baseRel, "img-base", 192, 128)
	editedAImg := domainImage(editedARel, "img-edited-a", 192, 128)
	editedBImg := domainImage(editedBRel, "img-edited-b", 192, 128)
	unrelatedImg := domainImage(unrelatedRel, "img-unrelated", 192, 128)

	descriptors := map[scalar.ID]image.SimilarityDescriptor{}
	members := []*image.Image{unrelatedImg, editedBImg, baseImg, editedAImg}
	for _, img := range members {
		descriptors[img.ID()] = describe(t, sim, img.RelPath())
	}

	blocks := sharedBlocks(descriptors[baseImg.ID()], descriptorList(members, descriptors), sim)
	ordered := session.OrderBySimilarity(members, baseImg, func(a, b *image.Image) float64 {
		return sim.Similarity(descriptors[a.ID()], descriptors[b.ID()], blocks)
	})

	ids := idsOf(ordered)
	assert.Equal(t, baseImg.ID(), ids[0], "当前图应在首位")
	positions := []int{
		slices.Index(ids, editedAImg.ID()),
		slices.Index(ids, editedBImg.ID()),
		slices.Index(ids, baseImg.ID()),
	}
	slices.Sort(positions)
	assert.Equal(t, []int{0, 1, 2}, positions, "同一原图的局部重绘变体应连续")
}

// 同源整体变体（模糊、色调偏移、背景替换）应在聚类结果中连续。
func TestSimilarity_OverallVariantsStayTogether(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	blurred := blur(base, 8)
	tinted := hueShift(base)
	background := replaceBackground(base, stdimage.Rect(60, 40, 130, 100), pattern(192, 128, 5))
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, blurredRel := describeFile(t, root, "blurred.png", blurred)
	_, tintedRel := describeFile(t, root, "tinted.png", tinted)
	_, backgroundRel := describeFile(t, root, "background.png", background)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)

	baseImg := domainImage(baseRel, "img-base", 192, 128)
	blurredImg := domainImage(blurredRel, "img-blurred", 192, 128)
	tintedImg := domainImage(tintedRel, "img-tinted", 192, 128)
	backgroundImg := domainImage(backgroundRel, "img-background", 192, 128)
	unrelatedImg := domainImage(unrelatedRel, "img-unrelated", 192, 128)

	members := []*image.Image{unrelatedImg, tintedImg, baseImg, backgroundImg, blurredImg}
	descriptors := map[scalar.ID]image.SimilarityDescriptor{}
	for _, img := range members {
		descriptors[img.ID()] = describe(t, sim, img.RelPath())
	}

	blocks := sharedBlocks(descriptors[baseImg.ID()], descriptorList(members, descriptors), sim)
	ordered := session.OrderBySimilarity(members, baseImg, func(a, b *image.Image) float64 {
		return sim.Similarity(descriptors[a.ID()], descriptors[b.ID()], blocks)
	})

	ids := idsOf(ordered)
	assert.Equal(t, baseImg.ID(), ids[0], "当前图应在首位")
	positions := []int{
		slices.Index(ids, baseImg.ID()),
		slices.Index(ids, blurredImg.ID()),
		slices.Index(ids, tintedImg.ID()),
		slices.Index(ids, backgroundImg.ID()),
	}
	slices.Sort(positions)
	assert.Equal(t, []int{0, 1, 2, 3}, positions, "同源整体变体应连续")
}

func TestSimilarity_DescriptorCarriesDimensions(t *testing.T) {
	root := t.TempDir()
	sim, rel := describeFile(t, root, "small.png", pattern(100, 80, 1))

	desc := describe(t, sim, rel)

	assert.Equal(t, 100, desc.Width)
	assert.Equal(t, 80, desc.Height)
	assert.False(t, desc.ComparableWith(image.SimilarityDescriptor{Width: 100, Height: 81}))
	assert.Nil(t, sim.ChangedBlocks(desc, image.SimilarityDescriptor{Width: 100, Height: 81}))
}

// 均值亮度参与每块相似度：哈希相同但亮度不同的块应被判为变化且分数下降。
func TestSimilarity_MeanLumaParticipates(t *testing.T) {
	root := t.TempDir()
	sim, rel := describeFile(t, root, "base.png", pattern(128, 64, 1))
	base := describe(t, sim, rel)

	brighter := base
	brighter.Blocks = slices.Clone(base.Blocks)
	brighter.Blocks[0].MeanLuma += 40

	assert.Equal(t, []int{0}, sim.ChangedBlocks(base, brighter))
	assert.Less(t, sim.Similarity(base, brighter, []int{0}), 1.0)
}

func domainImage(rel relpath.Path, id string, width, height int) *image.Image {
	return image.New(scalar.ToID(id), rel.Base(), rel, scalar.ToID("d1"), 1, time.Now(), nil, width, height)
}

func idsOf(images []*image.Image) []scalar.ID {
	ids := make([]scalar.ID, len(images))
	for i, img := range images {
		ids[i] = img.ID()
	}
	return ids
}
