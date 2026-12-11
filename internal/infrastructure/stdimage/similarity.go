package stdimage

import (
	"context"
	"fmt"
	stdimage "image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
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

	// 判定一个块相对参考「发生变化」的阈值：梯度哈希的 Hamming 距离或均值亮度差
	// 超过阈值才计入共享变化块集合，以此容忍有损压缩带来的微小噪声。
	changedBlockHashThreshold = 8
	changedBlockLumaThreshold = 4

	// 块相似度的两项权重：梯度结构权重更高，均值亮度用于感知平滑的整体变化
	// （例如整体色调偏移，它不一定翻转梯度符号位）。
	blockHashWeight = 0.8
	blockLumaWeight = 0.2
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

// ChangedBlocks 返回两个同尺寸描述子之间发生变化的块下标（升序）。
func (s *Similarity) ChangedBlocks(reference, other image.SimilarityDescriptor) []int {
	if !reference.ComparableWith(other) || len(reference.Blocks) != len(other.Blocks) {
		return nil
	}

	changed := make([]int, 0)
	for i := range reference.Blocks {
		ref, candidate := reference.Blocks[i], other.Blocks[i]
		if bits.OnesCount64(ref.Hash^candidate.Hash) > changedBlockHashThreshold ||
			math.Abs(ref.MeanLuma-candidate.MeanLuma) > changedBlockLumaThreshold {
			changed = append(changed, i)
		}
	}
	return changed
}

// Similarity 只比较 blocks 给定的共享块集合：
// 每块综合梯度哈希相似度与均值亮度相似度，集合外的块视为与参考完全相似。
// 返回值因此可以理解为「整图相似度」：共享集合越小，说明两图在大片区域上一致。
func (s *Similarity) Similarity(a, b image.SimilarityDescriptor, blocks []int) float64 {
	total := len(a.Blocks)
	if total == 0 || len(b.Blocks) != total {
		return 0
	}

	var matched float64
	for _, block := range blocks {
		blockA, blockB := a.Blocks[block], b.Blocks[block]
		hashSimilarity := 1 - float64(bits.OnesCount64(blockA.Hash^blockB.Hash))/64
		lumaSimilarity := 1 - math.Min(1, math.Abs(blockA.MeanLuma-blockB.MeanLuma)/255)
		matched += blockHashWeight*hashSimilarity + blockLumaWeight*lumaSimilarity
	}
	return (float64(total-len(blocks)) + matched) / float64(total)
}

// describeImage 把图片切成固定像素块，每块计算梯度哈希与均值亮度。
func describeImage(img stdimage.Image) image.SimilarityDescriptor {
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	cols := (width + similarityBlockSize - 1) / similarityBlockSize
	rows := (height + similarityBlockSize - 1) / similarityBlockSize

	blocks := make([]image.SimilarityBlock, 0, cols*rows)
	for row := 0; row < rows; row++ {
		for col := 0; col < cols; col++ {
			x0 := bounds.Min.X + col*similarityBlockSize
			y0 := bounds.Min.Y + row*similarityBlockSize
			x1 := min(x0+similarityBlockSize, bounds.Max.X)
			y1 := min(y0+similarityBlockSize, bounds.Max.Y)
			hash, meanLuma := blockSummary(img, x0, y0, x1, y1)
			blocks = append(blocks, image.SimilarityBlock{Hash: hash, MeanLuma: meanLuma})
		}
	}

	return image.SimilarityDescriptor{Width: width, Height: height, Blocks: blocks}
}

// blockSummary 在块内按原分辨率求 9×8 个均值格子：
// 相邻格子的水平梯度符号位组成哈希，全部像素的平均亮度作为块均值亮度。
// 均值本身是块内聚合，但只影响本块；不存在把整图缩小的步骤。
func blockSummary(img stdimage.Image, x0, y0, x1, y1 int) (uint64, float64) {
	width, height := x1-x0, y1-y0
	if width <= 0 || height <= 0 {
		return 0, 0
	}

	var sum [hashCellsY][hashCellsX]float64
	var count [hashCellsY][hashCellsX]int
	var lumaSum float64
	var lumaCount int
	for y := 0; y < height; y++ {
		cellY := y * hashCellsY / height
		for x := 0; x < width; x++ {
			cellX := x * hashCellsX / width
			r, g, b, _ := img.At(x0+x, y0+y).RGBA()
			// RGBA 返回 16-bit 值：按标准亮度权重聚合后取 8-bit 灰度
			luma := float64((19595*r + 38470*g + 7471*b + 1<<15) >> 24)
			sum[cellY][cellX] += luma
			count[cellY][cellX]++
			lumaSum += luma
			lumaCount++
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
	return hash, lumaSum / float64(lumaCount)
}
