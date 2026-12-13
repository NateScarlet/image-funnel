package hook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"main/internal/domain/directory"
	"main/internal/domain/relpath"
	domsentry "main/internal/domain/sentry"
	infrasentry "main/internal/infrastructure/sentry"
	"main/internal/shared/scrubmarker"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestHookExecutor_CancelPropagatesToProcess 普通单次执行路径的同类取消测试：
// 注入进程替身并断言替身收到取消，不再探测操作系统进程表。
func TestHookExecutor_CancelPropagatesToProcess(t *testing.T) {
	process := newBlockingProcessRunner()
	deps := newIsolatedDeps(t, nil, process, nil, zap.NewNop())

	done := make(chan hookRunResult, 1)
	go func() {
		done <- deps.exec.Execute(hookExecutionTask{
			HookID:      "cancel-test",
			Command:     "uv run slow.py",
			TriggerName: "image_dispatch",
			Dir:         directory.FromRepository(relpath.Path{}),
		})
	}()
	process.awaitCall(t)

	// 关闭执行器即取消其生命周期，正在运行的钩子进程随之被终止
	deps.exec.Close()
	process.canceled(t)

	assert.ErrorIs(t, (<-done).Err, context.Canceled, "执行器关闭后等待方应以取消错误收尾")
}

// TestHookExecutor_ReportsFailedScriptOnce 同一次脚本失败只在执行器这个上下文完整的边界上报一次：
// 外层再记录同一个错误不会产生第二条事件，且路径字段离开进程前已脱敏。
func TestHookExecutor_ReportsFailedScriptOnce(t *testing.T) {
	var bodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, readErr := io.ReadAll(r.Body)
		// 处理函数运行在服务端 goroutine，不能用 require（FailNow 只能在测试 goroutine 调用）
		assert.NoError(t, readErr)
		bodies = append(bodies, body)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	dsn, err := domsentry.SelfDSN(server.URL)
	require.NoError(t, err)
	reporter, err := infrasentry.NewReporter(dsn, "test", server.Client())
	require.NoError(t, err)
	core, _ := observer.New(zap.DebugLevel)
	logger := zap.New(infrasentry.NewReportingCore(core, reporter, zap.NewNop()))

	process := &scriptedProcessRunner{onRun: func([]string) (processOutput, error) {
		return processOutput{Stderr: "script exploded"}, errors.New("exit status 1")
	}}
	deps := newIsolatedDeps(t, nil, process, nil, logger)

	imagePath := filepath.Join(deps.rootDir, "a.png")
	res := deps.exec.Execute(hookExecutionTask{
		HookID:      "hook-1",
		HookName:    "示例钩子",
		Command:     "uv run hook.py",
		TriggerName: "image_dispatch",
		Events:      []hookEvent{{ID: "img:1", Path: imagePath}},
		Dir:         directory.FromRepository(relpath.Path{}),
	})
	require.Error(t, res.Err)

	// 外层边界（应用层或触发路径）记录同一个错误
	logger.Error("dispatch failed", zap.Error(fmt.Errorf("hook hook-1: %w", res.Err)))

	require.Len(t, bodies, 1, "同一次失败只能产生一条服务端事件")
	envelope, err := domsentry.ParseEnvelope(bodies[0])
	require.NoError(t, err)
	var event map[string]any
	require.NoError(t, json.Unmarshal(envelope.EventJSON, &event))

	tags := event["tags"].(map[string]any)
	extra := event["extra"].(map[string]any)
	assert.Equal(t, "hook-1", tags["hook_id"])
	assert.Equal(t, "image_dispatch", tags["trigger"])
	assert.Equal(t, "uv run hook.py", extra["command"])
	assert.Contains(t, event["message"].(string), "script exploded")

	imagePaths := extra["image_paths"].(string)
	assert.NotContains(t, imagePaths, imagePath, "图片路径必须脱敏")
	salt := extra["scrubSalt"].(string)
	assert.Contains(t, imagePaths, scrubmarker.Pseudonymize(imagePath, salt))
}

// TestHookExecutor_ResolvesActionFromConfig 脚本未写 IMAGE_FUNNEL_ACTION 时，
// 执行结果的操作回退到配置声明的指令成功/失败动作
func TestHookExecutor_ResolvesActionFromConfig(t *testing.T) {
	env := newTestHooks(t, testHooksOptions{
		Hooks: map[string]string{
			"resolve.toml": noteHookTOML("resolve-test", shellPrint("echo done"), "t", "KEEP", "COMMENT_OUT", "[on.image_dispatch]\n"),
		},
	})

	hooks, err := env.config.Load()
	require.NoError(t, err)
	require.Len(t, hooks, 1)

	dir := directory.FromRepository(relpath.Path{})

	success := env.runner.exec.Execute(newHookTask(hooks[0], "image_dispatch", nil, "", dir))
	assert.NoError(t, success.Err)
	assert.Equal(t, "KEEP", success.Action, "脚本未覆盖操作时应回退到 on_success_action")

	failing := hooks[0]
	failing.Command = shellPrint("exit 1")
	failed := env.runner.exec.Execute(newHookTask(failing, "image_dispatch", nil, "", dir))
	require.Error(t, failed.Err)
	assert.Equal(t, "COMMENT_OUT", failed.Action, "脚本失败时应回退到 on_fail_action")

	// 脚本写出的 IMAGE_FUNNEL_ACTION 优先于配置声明
	overridden := hooks[0]
	overridden.Command = keepWriterCmd("REMOVE")
	over := env.runner.exec.Execute(newHookTask(overridden, "image_dispatch", nil, "", dir))
	assert.NoError(t, over.Err)
	assert.Equal(t, "REMOVE", over.Action, "脚本覆盖的操作应优先于配置声明")
}
