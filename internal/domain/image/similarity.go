package image

import (
	"context"
	"main/internal/domain/relpath"
)

// SimilarityDescriptor 是图片内容的可复用描述子。
// Width/Height 是原图像素尺寸；Hashes 的编码由 Similarity 实现自行解释。
type SimilarityDescriptor struct {
	Width  int
	Height int
	Hashes []uint64
}

// ComparableWith 判断两个描述子是否可比较：只有宽高完全相同的图片才可比较。
func (d SimilarityDescriptor) ComparableWith(other SimilarityDescriptor) bool {
	return d.Width == other.Width && d.Height == other.Height
}

// Similarity 是图片内容相似度端口：
// 从图片内容产出可复用描述子，并对两个描述子求相似度。
type Similarity interface {
	// Describe 解码图片内容并产出描述子。
	Describe(ctx context.Context, relPath relpath.Path) (SimilarityDescriptor, error)
	// Similarity 返回两个同尺寸描述子的相似度，取值 [0,1]；
	// 尺寸不同的描述子由调用方视为完全不相似，不应传入本方法。
	Similarity(a, b SimilarityDescriptor) float64
}
