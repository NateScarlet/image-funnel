package stdimage

import (
	"context"
	"fmt"
	stdimage "image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math/bits"
	"os"

	_ "github.com/chai2010/webp"

	"main/internal/domain/image"
	"main/internal/domain/relpath"
)

const (
	// similarityBlockSize 是分块感知哈希的固定像素块边长。
	// 按块比较而不是整图降采样，局部改动只会影响少数块。
	similarityBlockSize = 64
	// hashCellsX/hashCellsY 是每块内的均值网格：9×8 个格子产生 8×8 个水平梯度位。
	hashCellsX = 9
	hashCellsY = 8
)

// Similarity 基于原始像素的分块感知哈希实现图片相似度端口。
type Similarity struct {
	rootDir string
}

func NewSimilarity(rootDir string) *Similarity {
	return &Similarity{rootDir: rootDir}
}

var _ image.Similarity = (*Similarity)(nil)

// Describe 解码图片并产出分块描述子。
func (s *Similarity) Describe(ctx context.Context, relPath relpath.Path) (image.SimilarityDescriptor, error) {
	if err := ctx.Err(); err != nil {
		return image.SimilarityDescriptor{}, err
	}

	file, err := os.Open(relPath.Abs(s.rootDir))
	if err != nil {
		return image.SimilarityDescriptor{}, fmt.Errorf("open image %s: %w", relPath, err)
	}
	defer file.Close()

	img, _, err := stdimage.Decode(file)
	if err != nil {
		return image.SimilarityDescriptor{}, fmt.Errorf("decode image %s: %w", relPath, err)
	}

	return describeImage(img), nil
}

// Similarity 返回逐块 1 - Hamming/64 的均值，取值 [0,1]。
func (s *Similarity) Similarity(a, b image.SimilarityDescriptor) float64 {
	if len(a.Hashes) == 0 || len(a.Hashes) != len(b.Hashes) {
		return 0
	}

	var total float64
	for i := range a.Hashes {
		total += 1 - float64(bits.OnesCount64(a.Hashes[i]^b.Hashes[i]))/64
	}
	return total / float64(len(a.Hashes))
}

// describeImage 把图片切成固定像素块，每块计算 64-bit 梯度哈希。
func describeImage(img stdimage.Image) image.SimilarityDescriptor {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	cols := (width + similarityBlockSize - 1) / similarityBlockSize
	rows := (height + similarityBlockSize - 1) / similarityBlockSize

	hashes := make([]uint64, 0, cols*rows)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			x0 := bounds.Min.X + col*similarityBlockSize
			y0 := bounds.Min.Y + row*similarityBlockSize
			x1 := min(x0+similarityBlockSize, bounds.Max.X)
			y1 := min(y0+similarityBlockSize, bounds.Max.Y)
			hashes = append(hashes, blockGradientHash(img, x0, y0, x1, y1))
		}
	}

	return image.SimilarityDescriptor{Width: width, Height: height, Hashes: hashes}
}

// blockGradientHash 在块内按原分辨率求 9×8 个均值格子，再对相邻格子的水平梯度取符号位。
// 均值本身是块内聚合，但只影响本块；不存在把整图缩小的步骤。
func blockGradientHash(img stdimage.Image, x0, y0, x1, y1 int) uint64 {
	width, height := x1-x0, y1-y0
	if width <= 0 || height <= 0 {
		return 0
	}

	var sum [hashCellsY][hashCellsX]float64
	var count [hashCellsY][hashCellsX]int
	for y := 0; y < height; y++ {
		cellY := y * hashCellsY / height
		for x := 0; x < width; x++ {
			cellX := x * hashCellsX / width
			r, g, b, _ := img.At(x0+x, y0+y).RGBA()
			// RGBA 返回 16-bit 值：按标准亮度权重聚合后取 8-bit 灰度
			luma := (19595*r + 38470*g + 7471*b + 1<<15) >> 24
			sum[cellY][cellX] += float64(luma)
			count[cellY][cellX]++
		}
	}

	var mean [hashCellsY][hashCellsX]float64
	for y := range hashCellsY {
		for x := range hashCellsX {
			if count[y][x] > 0 {
				mean[y][x] = sum[y][x] / float64(count[y][x])
			}
		}
	}

	var hash uint64
	for y := range hashCellsY {
		for x := 0; x < hashCellsX-1; x++ {
			if mean[y][x] > mean[y][x+1] {
				hash |= 1 << (y*(hashCellsX-1) + x)
			}
		}
	}
	return hash
}
