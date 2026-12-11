package session

import (
	"context"
	"main/internal/scalar"
	"time"

	"go.uber.org/zap"
)

// ReorderBySimilarity 按图片内容相似度重排当前轮并开启新一轮
func (h *Handler) ReorderBySimilarity(ctx context.Context, sessionID scalar.ID) (err error) {
	startTime := time.Now()

	defer func() {
		if err != nil {
			h.logger.Error("reorder session by similarity failed",
				zap.Stringer("sessionID", sessionID),
				zap.Duration("duration", time.Since(startTime)),
				zap.Error(err),
			)
		} else {
			h.logger.Info("did reorder session by similarity",
				zap.Stringer("sessionID", sessionID),
				zap.Duration("duration", time.Since(startTime)),
			)
		}
	}()

	return h.sessionService.ReorderBySimilarity(ctx, sessionID, h.imageSimilarity)
}
