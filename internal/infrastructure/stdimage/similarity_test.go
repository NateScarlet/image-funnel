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

func TestSimilarity_SameContentIsIdentical(t *testing.T) {
	root := t.TempDir()
	img := pattern(160, 120, 1)

	sim, rel := describeFile(t, root, "base.png", img)
	base, err := sim.Describe(context.Background(), rel)
	require.NoError(t, err)

	sim2, rel2 := describeFile(t, root, "base-copy.png", img)
	copyDesc, err := sim2.Describe(context.Background(), rel2)
	require.NoError(t, err)

	assert.True(t, base.ComparableWith(copyDesc))
	assert.Equal(t, 1.0, sim.Similarity(base, copyDesc))
}

func TestSimilarity_LocalRepaintIsCloserThanUnrelated(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	edited := repaint(base, stdimage.Rect(10, 10, 40, 40))
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, editedRel := describeFile(t, root, "edited.png", edited)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)

	baseDesc, err := sim.Describe(context.Background(), baseRel)
	require.NoError(t, err)
	editedDesc, err := sim.Describe(context.Background(), editedRel)
	require.NoError(t, err)
	unrelatedDesc, err := sim.Describe(context.Background(), unrelatedRel)
	require.NoError(t, err)

	editedScore := sim.Similarity(baseDesc, editedDesc)
	unrelatedScore := sim.Similarity(baseDesc, unrelatedDesc)

	assert.Greater(t, editedScore, unrelatedScore,
		"局部重绘 (%f) 应比无关图片 (%f) 更相似", editedScore, unrelatedScore)
	assert.Greater(t, editedScore, 0.8, "局部重绘只应影响少数块")
}

func TestSimilarity_RepaintSortsNextToOriginal(t *testing.T) {
	root := t.TempDir()
	base := pattern(192, 128, 1)
	edited := repaint(base, stdimage.Rect(10, 10, 40, 40))
	unrelated := pattern(192, 128, 9)

	sim, baseRel := describeFile(t, root, "base.png", base)
	_, editedRel := describeFile(t, root, "edited.png", edited)
	_, unrelatedRel := describeFile(t, root, "unrelated.png", unrelated)

	domainImage := func(rel relpath.Path, id string) *image.Image {
		return image.New(scalar.ToID(id), rel.Base(), rel, scalar.ToID("d1"), 1, time.Now(), nil, 192, 128)
	}
	baseImg := domainImage(baseRel, "img-base")
	editedImg := domainImage(editedRel, "img-edited")
	unrelatedImg := domainImage(unrelatedRel, "img-unrelated")

	// 原顺序故意打乱：链式最近邻应以当前图片为链首，并把局部重绘排在原图之后
	members := []*image.Image{unrelatedImg, baseImg, editedImg}
	descriptors := make(map[scalar.ID]image.SimilarityDescriptor, len(members))
	for _, img := range members {
		desc, err := sim.Describe(context.Background(), img.RelPath())
		require.NoError(t, err)
		descriptors[img.ID()] = desc
	}

	ordered := session.OrderBySimilarity(members, baseImg, func(a, b *image.Image) float64 {
		da, db := descriptors[a.ID()], descriptors[b.ID()]
		if !da.ComparableWith(db) {
			return 0
		}
		return sim.Similarity(da, db)
	})

	ids := make([]scalar.ID, len(ordered))
	for i, img := range ordered {
		ids[i] = img.ID()
	}
	assert.Equal(t, []scalar.ID{baseImg.ID(), editedImg.ID(), unrelatedImg.ID()}, ids)
}

func TestSimilarity_DescriptorCarriesDimensions(t *testing.T) {
	root := t.TempDir()
	sim, rel := describeFile(t, root, "small.png", pattern(100, 80, 1))

	desc, err := sim.Describe(context.Background(), rel)
	require.NoError(t, err)

	assert.Equal(t, 100, desc.Width)
	assert.Equal(t, 80, desc.Height)
	assert.False(t, desc.ComparableWith(image.SimilarityDescriptor{Width: 100, Height: 81}))
}
