package hook

import (
	"os"
	"testing"
	"time"

	"main/internal/domain/directory"
	"main/internal/domain/relpath"
	"main/internal/scalar"
	"main/internal/shared"
	"main/internal/testutil"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNoteUpdateTrigger_RegistersSavedEventForNoteChange 普通笔记变更登记保存完成事件，不等待钩子
func TestNoteUpdateTrigger_RegistersSavedEventForNoteChange(t *testing.T) {
	env := newTestHooks(t, testHooksOptions{})
	rel := testutil.RelIn(t, env.rootDir, "note.md")
	require.NoError(t, os.WriteFile(rel.Abs(env.rootDir), []byte("plain content"), 0644))

	require.NoError(t, env.runner.noteUpdate.HandleFileChanged(&directory.FileChangedEvent{
		DirectoryID: scalar.ToID("dir:1"),
		RelPath:     rel,
		Action:      shared.FileActionWrite,
		OccurredAt:  time.Now(),
	}))

	assert.Equal(t, []relpath.Path{rel}, env.savedEvents.saved())
}

// TestNoteUpdateTrigger_DoesNotRegisterSelfWrite 服务端自身写入产生的事件不登记保存事件、不再触发钩子
func TestNoteUpdateTrigger_DoesNotRegisterSelfWrite(t *testing.T) {
	env := newTestHooks(t, testHooksOptions{})
	rel := testutil.RelIn(t, env.rootDir, "own-write.md")
	content := []byte("content written by server")
	// 经防重入守卫登记为自身写入，模拟钩子回写产生的文件变更事件
	require.NoError(t, env.runner.noteUpdate.guard.Write(rel.Abs(env.rootDir), content, 0644))

	require.NoError(t, env.runner.noteUpdate.HandleFileChanged(&directory.FileChangedEvent{
		DirectoryID: scalar.ToID("dir:1"),
		RelPath:     rel,
		Action:      shared.FileActionWrite,
		OccurredAt:  time.Now(),
	}))

	assert.Empty(t, env.savedEvents.saved())
}

// TestNoteUpdateTrigger_PostUpdateNoteRewriteSavingFileProducesNewSavedEvent
// 原始变更先登记、不等待指令改写；post_update_note 指令改写（钩子回写）保存了文件作为新的实际保存再登记新事件
func TestNoteUpdateTrigger_PostUpdateNoteRewriteSavingFileProducesNewSavedEvent(t *testing.T) {
	env := newTestHooks(t, testHooksOptions{
		Hooks: map[string]string{
			"alpha.toml": noteHookTOML("alpha-test", shellPrint("echo alpha_out"), "alpha", "REMOVE", "REMOVE", "[on.post_update_note]\n"),
		},
	})
	rel := testutil.RelIn(t, env.rootDir, "directive.md")
	require.NoError(t, os.WriteFile(rel.Abs(env.rootDir), []byte("before\n/alpha\nafter\n"), 0644))

	require.NoError(t, env.runner.noteUpdate.HandleFileChanged(&directory.FileChangedEvent{
		DirectoryID: scalar.ToID("dir:1"),
		RelPath:     rel,
		Action:      shared.FileActionWrite,
		OccurredAt:  time.Now(),
	}))

	// 指令行已被擦除，说明改写保存已落位
	content, err := os.ReadFile(rel.Abs(env.rootDir))
	require.NoError(t, err)
	assert.NotContains(t, string(content), "/alpha")
	// 原始变更 + 改写保存 = 两次实际保存登记；有序合并由 savedEvents 协调器处理
	assert.Equal(t, []relpath.Path{rel, rel}, env.savedEvents.saved())
}

// TestNoteUpdateTrigger_SlowHookDoesNotBlockSavedEvent 慢钩子不阻塞 noteSaved：
// 保存事件在钩子执行前登记，不等待钩子完成（100 分钟钩子同理不阻塞）
func TestNoteUpdateTrigger_SlowHookDoesNotBlockSavedEvent(t *testing.T) {
	env := newTestHooks(t, testHooksOptions{
		Hooks: map[string]string{
			"slow.toml": hookTOML("slow", "slow", shellSleep("3"), "[on.post_update_note]\n"),
		},
	})
	rel := testutil.RelIn(t, env.rootDir, "slow.md")
	require.NoError(t, os.WriteFile(rel.Abs(env.rootDir), []byte("content"), 0644))

	done := make(chan error, 1)
	go func() {
		done <- env.runner.noteUpdate.HandleFileChanged(&directory.FileChangedEvent{
			DirectoryID: scalar.ToID("dir:1"),
			RelPath:     rel,
			Action:      shared.FileActionWrite,
			OccurredAt:  time.Now(),
		})
	}()

	// 钩子仍在执行时，保存事件已登记
	require.Eventually(t, func() bool { return len(env.savedEvents.saved()) > 0 }, time.Second, 10*time.Millisecond)
	assert.Equal(t, []relpath.Path{rel}, env.savedEvents.saved()[:1])

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("等待慢钩子完成超时")
	}
}

// shellSleep 生成一条由 shell 执行的睡眠命令
func shellSleep(seconds string) string {
	if os.PathSeparator == '/' {
		return `sh -c 'sleep ` + seconds + `'`
	}
	return `cmd /c "ping -n ` + seconds + ` 127.0.0.1 >nul"`
}
