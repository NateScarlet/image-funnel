package directory

import (
	"main/internal/domain/directory"
	"main/internal/domain/directorynavigation"
	"main/internal/pubsub"
	"time"

	"go.uber.org/zap"
)

// Handler 目录应用层处理器
type Handler struct {
	dirAnalyzer                directory.Analyzer
	dtoFactory                 *DTOFactory
	filterBuilder              *directory.FilterBuilder
	repo                       directory.Repository
	dirSvc                     *directory.Service
	fileChangedSub             pubsub.Topic[*directory.FileChangedEvent]
	dirEntryDeletedBatchWindow time.Duration
	navService                 directorynavigation.Service
	logger                     *zap.Logger
}

// NewHandler 创建目录处理器
func NewHandler(
	logger *zap.Logger,
	dirAnalyzer directory.Analyzer,
	dtoFactory *DTOFactory,
	filterBuilder *directory.FilterBuilder,
	repo directory.Repository,
	dirSvc *directory.Service,
	fileChangedSub pubsub.Topic[*directory.FileChangedEvent],
	navService directorynavigation.Service,
) *Handler {
	if navService == nil {
		panic("directory: navService is required")
	}
	return &Handler{
		logger:         logger,
		dirAnalyzer:    dirAnalyzer,
		dtoFactory:     dtoFactory,
		filterBuilder:  filterBuilder,
		repo:           repo,
		dirSvc:         dirSvc,
		fileChangedSub: fileChangedSub,
		navService:     navService,
	}
}
