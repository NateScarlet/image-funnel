package sentry

import (
	"context"
	"errors"
	"fmt"
	"strings"

	domsentry "main/internal/domain/sentry"
	"main/internal/shared/scrubmarker"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// ReportingCore 在普通业务 logger 上挂载上报钩子：Error 级别的 error 字段
// 若属于需要开发者处理的错误，就通过 Reporter 上报，并携带同一日志条目的上下文字段。
// 接收端与上报链路必须使用不带本 core 的安全 logger，避免错误自激循环。
type ReportingCore struct {
	zapcore.Core
	reporter   domsentry.Reporter
	safeLogger *zap.Logger
	withFields []zapcore.Field
}

var _ zapcore.Core = (*ReportingCore)(nil)

func NewReportingCore(core zapcore.Core, reporter domsentry.Reporter, safeLogger *zap.Logger) zapcore.Core {
	return &ReportingCore{Core: core, reporter: reporter, safeLogger: safeLogger}
}

// Check 让内嵌 core 按原逻辑完成采样与写入决策，再把本 core 加入 CheckedEntry。
// 本 core 的 Write 只负责上报，日志本身由内嵌 core 写入，避免重复输出。
func (c *ReportingCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if !c.Core.Enabled(ent.Level) {
		return ce
	}
	checked := c.Core.Check(ent, ce)
	if checked == nil {
		return nil
	}
	return checked.AddCore(ent, c)
}

func (c *ReportingCore) With(fields []zapcore.Field) zapcore.Core {
	next := &ReportingCore{
		Core:       c.Core.With(fields),
		reporter:   c.reporter,
		safeLogger: c.safeLogger,
		withFields: append(append([]zapcore.Field(nil), c.withFields...), fields...),
	}
	return next
}

func (c *ReportingCore) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	if entry.Level < zapcore.ErrorLevel {
		return nil
	}

	all := append(append([]zapcore.Field(nil), c.withFields...), fields...)
	// 混合 Join 只上报尚未上报的分支，已交付部分不重复进入事件
	reportErr := domsentry.Unreported(errorFromFields(all))
	if reportErr == nil || !domsentry.ShouldReport(reportErr) {
		return nil
	}
	tags, extra := contextFields(all)
	if reportErr := c.reporter.Report(context.Background(), domsentry.Event{
		Err:         reportErr,
		Fingerprint: errorFingerprint(reportErr),
		Tags:        tags,
		Extra:       extra,
	}); reportErr != nil {
		// 上报失败只能进不带钩子的 logger，绝不回灌为新的上报
		c.safeLogger.Error("failed to report server error", zap.Error(reportErr))
	}
	return nil
}

// errorFromFields 只识别常规的 error/err 字段，避免把 panic 等其它字段重复上报。
func errorFromFields(fields []zapcore.Field) error {
	for _, field := range fields {
		if field.Key != "error" && field.Key != "err" {
			continue
		}
		if err, ok := field.Interface.(error); ok {
			return err
		}
	}
	return nil
}

// errorFingerprint 按根因类型与完整错误消息分组：只按 Go 类型会让所有包装错误
// 合并成同一个 issue，无法按原因区分；消息则保留 stderr 等可区分内容。
func errorFingerprint(err error) []string {
	root := err
	for {
		next := errors.Unwrap(root)
		if next == nil {
			break
		}
		root = next
	}
	return []string{"server", fmt.Sprintf("%T", root), err.Error()}
}

// #region 上下文字段

// tagKeys 是进入 Sentry tags 的字段：取值集合小，适合作为筛选维度；其余字段进 extra。
var tagKeys = map[string]struct{}{
	"hook_id": {},
	"trigger": {},
}

// contextFields 把日志字段转成文本上下文；error/err 字段已作为事件主错误，不重复携带。
func contextFields(fields []zapcore.Field) (tags, extra map[string]string) {
	encoder := zapcore.NewMapObjectEncoder()
	for _, field := range fields {
		if field.Key == "error" || field.Key == "err" {
			continue
		}
		field.AddTo(encoder)
	}

	tags = make(map[string]string)
	extra = make(map[string]string, len(encoder.Fields))
	for key, value := range encoder.Fields {
		if isPathField(key) {
			value = markPath(value)
		}
		text := fieldText(value)
		if _, ok := tagKeys[key]; ok {
			tags[key] = text
			continue
		}
		extra[key] = text
	}
	return tags, extra
}

// isPathField 判断字段名是否指向文件系统位置：路径携带用户目录结构，
// 离开进程前必须按脱敏标记处理。约定按字段名而不是按值的形态判断，
// 与脱敏器「不按字符串形状猜测路径」的原则一致。
func isPathField(key string) bool {
	return key == "path" || key == "paths" ||
		strings.HasSuffix(key, "_path") || strings.HasSuffix(key, "_paths")
}

// markPath 用脱敏标记包裹路径值；字符串数组逐项包裹。
// 未预期的形态默认也包裹其文本：路径字段宁可多脱敏，也不能原样离开进程。
func markPath(value any) any {
	switch typed := value.(type) {
	case string:
		return scrubmarker.Wrap(typed)
	case []any:
		marked := make([]any, len(typed))
		for i, item := range typed {
			marked[i] = markPath(item)
		}
		return marked
	default:
		return scrubmarker.Wrap(fieldText(value))
	}
}

// fieldText 统一字段值的文本形态，保证事件中的上下文只有字符串一种类型。
func fieldText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := make([]string, len(typed))
		for i, item := range typed {
			parts[i] = fieldText(item)
		}
		return strings.Join(parts, ", ")
	default:
		return fmt.Sprint(value)
	}
}

// #endregion
