package sentry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"main/internal/apperror"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestShouldReport(t *testing.T) {
	known := apperror.New("BAD_REQUEST", "bad request", "请求错误")
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"nil":              {nil, false},
		"unexpected":       {errors.New("disk full"), true},
		"known user error": {known, false},
		"wrapped known":    {fmt.Errorf("handle request: %w", known), false},
		"canceled":         {context.Canceled, false},
		"deadline":         {context.DeadlineExceeded, false},
		"not found":        {os.ErrNotExist, false},
		"end of stream":    {io.EOF, false},
		"empty query":      {sql.ErrNoRows, false},
		"reported":         {MarkReported(errors.New("hook script failed")), false},
		"wrapped reported": {fmt.Errorf("hook h1: %w", MarkReported(errors.New("hook script failed"))), false},
		"mixed join":       {errors.Join(MarkReported(errors.New("hook script failed")), errors.New("disk full")), true},
		"fully reported join": {
			errors.Join(MarkReported(errors.New("hook a")), MarkReported(errors.New("hook b"))), false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, ShouldReport(tc.err))
		})
	}
}

func TestMarkReportedKeepsMessageAndChain(t *testing.T) {
	inner := errors.New("exit status 1")
	reported := MarkReported(inner)

	assert.Nil(t, Unreported(reported))
	assert.Nil(t, Unreported(fmt.Errorf("hook h1: %w", reported)), "包装后的错误仍携带上报标记")
	assert.Equal(t, inner, Unreported(inner))
	assert.Equal(t, inner.Error(), reported.Error(), "标记不得改变对用户可见的错误消息")
	assert.ErrorIs(t, reported, inner, "标记不得破坏错误链")
	assert.Nil(t, MarkReported(nil))
}

// TestUnreportedKeepsUnmarkedBranchesOfMixedJoin 一个分支的上报标记不能代表整个 Join：
// 未上报的分支必须原样保留，供外层继续上报。
func TestUnreportedKeepsUnmarkedBranchesOfMixedJoin(t *testing.T) {
	fresh := errors.New("disk full")
	mixed := errors.Join(MarkReported(errors.New("hook failed")), fresh)

	assert.Equal(t, fresh, Unreported(mixed))

	fullyReported := errors.Join(MarkReported(errors.New("hook a")), MarkReported(errors.New("hook b")))
	assert.Nil(t, Unreported(fullyReported))
}

// TestUnreportedPrunesWrapperAroundPartialJoin 包装层自身的新消息要保留，
// 但已上报的分支不得随包装整体回到下一次上报。
func TestUnreportedPrunesWrapperAroundPartialJoin(t *testing.T) {
	fresh := errors.New("disk full")
	wrapped := fmt.Errorf("batch: %w", errors.Join(MarkReported(errors.New("old failure")), fresh))

	pending := Unreported(wrapped)
	require.Error(t, pending)
	assert.NotContains(t, pending.Error(), "old failure")
	assert.Contains(t, pending.Error(), "batch: ")
	assert.Contains(t, pending.Error(), "disk full")

	nested := Unreported(fmt.Errorf("outer: %w", wrapped))
	require.Error(t, nested)
	assert.NotContains(t, nested.Error(), "old failure")
	assert.Contains(t, nested.Error(), "outer: batch: ")
}

func TestNoopReporterIsSafeZeroValue(t *testing.T) {
	var reporter Reporter = NoopReporter
	assert.NoError(t, reporter.Report(context.Background(), Event{Err: errors.New("boom")}))
}
