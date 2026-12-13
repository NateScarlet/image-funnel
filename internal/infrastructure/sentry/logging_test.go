package sentry

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"main/internal/apperror"
	domsentry "main/internal/domain/sentry"
	"main/internal/shared/scrubmarker"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

type fakeReporter struct {
	events []domsentry.Event
	err    error
}

func (f *fakeReporter) Report(_ context.Context, event domsentry.Event) error {
	f.events = append(f.events, event)
	return f.err
}

func TestReportingCoreReportsUnexpectedErrorLogs(t *testing.T) {
	core, _ := observer.New(zap.DebugLevel)
	reporter := &fakeReporter{}
	logger := zap.New(NewReportingCore(core, reporter, zap.NewNop()))

	logger.Error("failed to save image",
		zap.Error(errors.New("disk full")),
		zap.String("path", `C:\Users\alice\photo.jpg`),
	)

	require.Len(t, reporter.events, 1)
	assert.Equal(t, "disk full", reporter.events[0].Err.Error())
}

func TestReportingCoreCarriesContextFields(t *testing.T) {
	core, _ := observer.New(zap.DebugLevel)
	reporter := &fakeReporter{}
	logger := zap.New(NewReportingCore(core, reporter, zap.NewNop()))

	logger.Error("external hook command failed",
		zap.String("hook_id", "hook-1"),
		zap.String("trigger", "image_dispatch"),
		zap.String("command", "uv run hook.py"),
		zap.Strings("image_paths", []string{"subdir/a.png", "subdir/b.png"}),
		zap.String("note_path", "notes/topic.md"),
		zap.String("stderr", "script exploded"),
		zap.Error(errors.New("exit status 1")),
	)

	require.Len(t, reporter.events, 1)
	event := reporter.events[0]
	assert.Equal(t, "hook-1", event.Tags["hook_id"], "低基数字段进入 tags")
	assert.Equal(t, "image_dispatch", event.Tags["trigger"], "低基数字段进入 tags")
	assert.Equal(t, "uv run hook.py", event.Extra["command"])
	assert.Equal(t, "script exploded", event.Extra["stderr"])
	assert.NotContains(t, event.Extra, "error", "主错误不得重复进入上下文")
	// 路径字段按标记包裹，离开进程时由统一脱敏器替换为伪名
	assert.Equal(t,
		scrubmarker.Wrap("subdir/a.png")+", "+scrubmarker.Wrap("subdir/b.png"),
		event.Extra["image_paths"],
	)
	assert.Equal(t, scrubmarker.Wrap("notes/topic.md"), event.Extra["note_path"])
}

func TestContextFieldsMarksUnexpectedPathValueTypes(t *testing.T) {
	_, extra := contextFields([]zapcore.Field{zap.Int("image_path", 42)})

	assert.Equal(t, scrubmarker.Wrap("42"), extra["image_path"], "未预期的路径值类型也必须脱敏")
}

func TestReportingCoreFingerprintDistinguishesCauses(t *testing.T) {
	core, _ := observer.New(zap.DebugLevel)
	reporter := &fakeReporter{}
	logger := zap.New(NewReportingCore(core, reporter, zap.NewNop()))

	logger.Error("hook failed", zap.Error(fmt.Errorf("hook script failed: %w", errors.New("exit status 1"))))
	logger.Error("hook failed", zap.Error(fmt.Errorf("hook script failed: %w", errors.New("exit status 2"))))
	logger.Error("hook failed", zap.Error(fmt.Errorf("hook script failed: %w", errors.New("exit status 1"))))

	require.Len(t, reporter.events, 3)
	assert.Equal(t, reporter.events[0].Fingerprint, reporter.events[2].Fingerprint, "相同原因应聚合到同一指纹")
	assert.NotEqual(t, reporter.events[0].Fingerprint, reporter.events[1].Fingerprint, "不同原因不得合并到同一指纹")
}

func TestReportingCoreSkipsErrorsReportedAtInnerBoundary(t *testing.T) {
	core, _ := observer.New(zap.DebugLevel)
	reporter := &fakeReporter{}
	logger := zap.New(NewReportingCore(core, reporter, zap.NewNop()))

	reported := domsentry.MarkReported(errors.New("hook script failed"))
	logger.Error("inner boundary", zap.Error(reported))
	logger.Error("outer boundary", zap.Error(fmt.Errorf("hook hook-1: %w", reported)))

	assert.Empty(t, reporter.events, "已上报的错误在外层不得重复上报")
}

func TestReportingCoreSkipsKnownAndRecoverableErrors(t *testing.T) {
	core, _ := observer.New(zap.DebugLevel)
	reporter := &fakeReporter{}
	logger := zap.New(NewReportingCore(core, reporter, zap.NewNop()))

	logger.Error("bad request", zap.Error(apperror.New("BAD_REQUEST", "bad", "错误")))
	logger.Error("canceled", zap.Error(context.Canceled))
	logger.Info("not an error", zap.Error(errors.New("boom")))

	assert.Empty(t, reporter.events, "已知用户错误、可恢复错误和非 Error 日志不得上报")
}

func TestReportingCoreLogsReportFailureWithoutRecursion(t *testing.T) {
	core, logs := observer.New(zap.ErrorLevel)
	hookedCore, _ := observer.New(zap.ErrorLevel)
	reporter := &fakeReporter{err: errors.New("network down")}
	logger := zap.New(NewReportingCore(hookedCore, reporter, zap.New(core)))

	logger.Error("boom", zap.Error(errors.New("unexpected")))

	require.Equal(t, 1, logs.Len())
	assert.Contains(t, logs.All()[0].Message, "failed to report")
}
