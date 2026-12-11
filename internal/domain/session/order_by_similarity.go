package session

import (
	"main/internal/domain/image"
	"slices"
)

// #region 聚类与链式排列

// similarityClusterThreshold 是聚类阈值：两图相似度不低于它即归入同一簇。
// 由 stdimage 的合成验收用例标定，不暴露为配置。
const similarityClusterThreshold = 0.7

// OrderBySimilarity 先把成员按相似度阈值聚成簇，再链式输出：
// 当前图为链首（不在成员中时取成员在原顺序中的第一张）；
// 簇按与前一簇的相似度链式排列；簇内同样按链式排列，
// 后续簇从与前一簇链尾最相似的成员开始。
// 并列时都取原顺序靠前者；相似度全为 0 时保持原顺序。
func OrderBySimilarity(members []*image.Image, current *image.Image, similarity func(a, b *image.Image) float64) []*image.Image {
	if len(members) == 0 {
		return nil
	}

	// 全对比较只做一次：聚类与链式选择共用缓存结果。
	cache := make(map[[2]int]float64, len(members)*(len(members)-1)/2)
	pairwise := func(i, j int) float64 {
		if i == j {
			return 1
		}
		key := [2]int{i, j}
		if i > j {
			key = [2]int{j, i}
		}
		if value, ok := cache[key]; ok {
			return value
		}
		value := similarity(members[i], members[j])
		cache[key] = value
		return value
	}

	head := 0
	if current != nil {
		for i, img := range members {
			if img.ID() == current.ID() {
				head = i
				break
			}
		}
	}

	clusters := clusterByThreshold(len(members), pairwise)
	order := orderClusters(clusters, head, pairwise)

	ordered := make([]*image.Image, len(order))
	for i, idx := range order {
		ordered[i] = members[idx]
	}
	return ordered
}

// clusterByThreshold 用单链接聚类：相似度达到阈值的两图连通，连通分量即一簇。
// 返回的簇之间、簇内成员都保持原顺序。
func clusterByThreshold(n int, similarity func(i, j int) float64) [][]int {
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}

	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if similarity(i, j) < similarityClusterThreshold {
				continue
			}
			if ri, rj := find(i), find(j); ri != rj {
				parent[rj] = ri
			}
		}
	}

	clusterIndex := make(map[int]int)
	clusters := make([][]int, 0)
	for i := 0; i < n; i++ {
		root := find(i)
		if ci, ok := clusterIndex[root]; ok {
			clusters[ci] = append(clusters[ci], i)
			continue
		}
		clusterIndex[root] = len(clusters)
		clusters = append(clusters, []int{i})
	}
	return clusters
}

// orderClusters 把簇排成一条链：从 head 所在簇开始，
// 每步选择与上一簇最相似的簇（相似度取两簇成员间的最大值），并列时保持原顺序。
func orderClusters(clusters [][]int, head int, similarity func(i, j int) float64) []int {
	headCluster := 0
	for ci, cluster := range clusters {
		if slices.Contains(cluster, head) {
			headCluster = ci
			break
		}
	}

	remaining := make([][]int, 0, len(clusters)-1)
	for ci, cluster := range clusters {
		if ci != headCluster {
			remaining = append(remaining, cluster)
		}
	}

	ordered := chainWithinCluster(clusters[headCluster], head, similarity)
	tail := ordered[len(ordered)-1]
	for len(remaining) > 0 {
		best := argmaxIndex(len(remaining), func(ci int) float64 {
			return similarity(tail, mostSimilar(remaining[ci], tail, similarity))
		})
		cluster := remaining[best]
		remaining = slices.Delete(remaining, best, best+1)

		chain := chainWithinCluster(cluster, mostSimilar(cluster, tail, similarity), similarity)
		ordered = append(ordered, chain...)
		tail = chain[len(chain)-1]
	}
	return ordered
}

// chainWithinCluster 从 head 开始，每步在簇内未访问成员中选择与链尾最相似的一张，
// 并列时取原顺序靠前者。
func chainWithinCluster(cluster []int, head int, similarity func(i, j int) float64) []int {
	remaining := slices.Clone(cluster)
	remaining = slices.DeleteFunc(remaining, func(i int) bool { return i == head })

	chain := make([]int, 0, len(cluster))
	chain = append(chain, head)
	for len(remaining) > 0 {
		last := chain[len(chain)-1]
		best := mostSimilar(remaining, last, similarity)
		chain = append(chain, best)
		remaining = slices.DeleteFunc(remaining, func(i int) bool { return i == best })
	}
	return chain
}

// mostSimilar 返回 candidates 中与 target 最相似的成员，并列时取最靠前者。
func mostSimilar(candidates []int, target int, similarity func(i, j int) float64) int {
	return candidates[argmaxIndex(len(candidates), func(i int) float64 {
		return similarity(target, candidates[i])
	})]
}

// argmaxIndex 返回 [0, count) 中得分最高的下标，并列时取最靠前者。
func argmaxIndex(count int, score func(int) float64) int {
	best := 0
	bestScore := score(0)
	for i := 1; i < count; i++ {
		if value := score(i); value > bestScore {
			best, bestScore = i, value
		}
	}
	return best
}

// #endregion
