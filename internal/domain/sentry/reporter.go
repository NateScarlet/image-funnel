package sentry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"

	"main/internal/apperror"
)

// #region 上报端口

// Event 是服务端上报的领域描述，不承载任何 SDK 细节。
// Err 用于普通错误；Panic 用于未处理 panic，两者互斥。
// Fingerprint 显式指定落盘分片目录的元素，缺省时由接收端按事件内容推导。
// Tags 是低基数的筛选维度，Extra 是其余上下文；两者离开进程前统一脱敏。
type Event struct {
	Err         error
	Panic       any
	Stack       []byte
	Fingerprint []string
	Tags        map[string]string
	Extra       map[string]string
}

// Reporter 是服务端错误上报端口，由最外层依据配置 DSN 注入实现。
// Report 的失败由调用方按日志处理，不得再次进入上报链路。
type Reporter interface {
	Report(ctx context.Context, event Event) error
}

type noopReporter struct{}

// NoopReporter 是 DSN 为空时的空实现：不创建客户端、不产生任何事件。
var NoopReporter Reporter = noopReporter{}

func (noopReporter) Report(context.Context, Event) error { return nil }

// #endregion

// #region 已上报标记

// reportedError 标记一个错误已经在上报边界交付过，外层记录同一错误时不得重复上报。
// 它只包装错误链，不改变错误消息与可判定的具体错误类型。
type reportedError struct{ err error }

func (e reportedError) Error() string { return e.err.Error() }
func (e reportedError) Unwrap() error { return e.err }

// MarkReported 标记 err 已上报；nil 保持 nil。
func MarkReported(err error) error {
	if err == nil {
		return nil
	}
	return reportedError{err: err}
}

// Unreported 返回错误中尚未上报的部分：已标记的分支被剥离，全部已上报时返回 nil。
// 对混合的 errors.Join 逐分支处理，只保留未上报的错误，
// 避免一个分支的标记连带吞掉同一 Join 中的其它错误。
func Unreported(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(reportedError); ok {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		remaining := make([]error, 0, len(children))
		for _, child := range children {
			if pending := Unreported(child); pending != nil {
				remaining = append(remaining, pending)
			}
		}
		switch len(remaining) {
		case 0:
			return nil
		case 1:
			return remaining[0]
		default:
			return errors.Join(remaining...)
		}
	}
	// 单链包装：内层已全部上报时整个包装也视为已上报；
	// 内层只部分上报时保留包装层自身的消息，只替换已被剥离的成因。
	if unwrapper, ok := err.(interface{ Unwrap() error }); ok {
		cause := unwrapper.Unwrap()
		if cause == nil {
			return err
		}
		pending := Unreported(cause)
		if pending == nil {
			return nil
		}
		var reported reportedError
		if !errors.As(cause, &reported) {
			return err // 没有可剥离的标记，保留原包装与消息
		}
		return withPrunedCause(err, cause, pending)
	}
	return err
}

// withPrunedCause 用未上报部分替换包装错误的成因，同时保留包装层自身的消息前缀。
// 无法从消息中拆出前缀时只返回未上报部分，绝不把已上报内容带回事件。
func withPrunedCause(wrapper, cause, pending error) error {
	prefix, ok := strings.CutSuffix(wrapper.Error(), cause.Error())
	if !ok {
		return pending
	}
	return fmt.Errorf("%s%w", prefix, pending)
}

// #endregion

// ShouldReport 只放开需要开发者处理的错误：
// 已知用户错误（apperror）与可恢复错误（取消、超时）只记日志，不进入上报。
// 已在上报边界交付过的错误不再重复上报。
func ShouldReport(err error) bool {
	err = Unreported(err)
	if err == nil {
		return false
	}
	var appErr *apperror.AppError
	if apperror.As(err, &appErr) || apperror.IsNotFound(err) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// 流结束与空查询结果都是正常控制流，不是需要开发者处理的错误
	if errors.Is(err, io.EOF) || errors.Is(err, sql.ErrNoRows) {
		return false
	}
	return true
}
