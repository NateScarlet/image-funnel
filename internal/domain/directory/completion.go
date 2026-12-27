package directory

import (
	"main/internal/shared"
)

// IsCompleted 按目录自身的有效筛选配置判断是否达标：
// 无最近会话时仅无子目录且恰好一张图片视为完成；
// 有最近会话时统计符合该会话评分筛选的图片数是否不超过目标保留数。
func IsCompleted(state *shared.DirectoryStateDTO, stats *Stats) bool {
	if state == nil || state.LastSession == nil {
		total := 0
		for _, count := range stats.RatingCounts() {
			total += count
		}
		return stats.SubdirectoryCount() == 0 && total == 1
	}
	filterRating := state.LastSession.Filter.Rating
	keepCount := 0
	for rating, count := range stats.RatingCounts() {
		if filterRating == nil {
			keepCount += count
			continue
		}
		if containsRating(filterRating, rating) {
			keepCount += count
		}
	}
	return keepCount <= state.LastSession.TargetKeep
}

func containsRating(ratings []int, target int) bool {
	for _, rating := range ratings {
		if rating == target {
			return true
		}
	}
	return false
}
