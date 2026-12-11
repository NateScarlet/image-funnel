package image

import (
	"context"
	"main/internal/domain/relpath"
)

// SimilarityBlock 是图片单个块的摘要。
type SimilarityBlock struct {
	// Hash 是块内水平梯度符号位，编码由 Similarity 实现自行解释。
	Hash uint64
	// MeanLuma 是块内像素的平均亮度，取值 [0,255]。
	MeanLuma float64
}

// SimilarityDescriptor 是图片内容的可复用描述子。
// Width/Height 是原图像素尺寸；Blocks 按行优先排列，块网格由 Similarity 实现决定。
type SimilarityDescriptor struct {
	Width  int
	Height int
	Blocks []SimilarityBlock
}

// ComparableWith 判断两个描述子是否可比较：只有宽高完全相同的图片才可比较。
func (d SimilarityDescriptor) ComparableWith(other SimilarityDescriptor) bool {
	return d.Width == other.Width && d.Height == other.Height
}

// Similarity 是图片内容相似度端口：
// 从图片内容产出可复用描述子，并在共享块集合上比较两个描述子。
type Similarity interface {
	// Describe 解码图片内容并产出描述子。
	Describe(ctx context.Context, relPath relpath.Path) (SimilarityDescriptor, error)
	// ChangedBlocks 返回 reference 与 other 之间内容发生变化的块下标。
	// 尺寸不同的描述子不可比，返回 nil；可比较时返回变化块集合（可能为空）。
	ChangedBlocks(reference, other SimilarityDescriptor) []int
	// Similarity 只在 blocks 给定的共享块集合上比较，返回 [0,1]；
	// 集合外的块已知与参考一致，按完全相似计入。
	// 尺寸不同的描述子由调用方视为完全不相似，不应传入本方法。
	Similarity(a, b SimilarityDescriptor, blocks []int) float64
}
