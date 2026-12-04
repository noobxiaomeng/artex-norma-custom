package tool

import (
	"context"
	"strings"
	"testing"
	"time"
)

// 本地补丁的用例：宿主装的 ShellWrapHook 决定模型发起的命令用什么程序、带什么前置参数启动。
// 三条派生路径（托管 / 同步的 Bash、PTY 会话）都经 shellArgv；这里钉 argv 的构造，并让同步执行那条路径
// 真的走一遍钩子。

func clearShellEnv(t *testing.T) {
	t.Helper()
	t.Setenv("ARTEX_SHELL", "")
	t.Setenv("ARTEX_BASH", "")
}

func TestShellArgvWithoutHook(t *testing.T) {
	clearShellEnv(t)
	name, argv := shellArgv("/w", "echo hi")
	if name != "bash" || strings.Join(argv, " ") != "-c echo hi" {
		t.Fatalf("没装钩子时应是 bash -c <命令>，实际 %q %q", name, argv)
	}
}

func TestShellArgvAppliesHook(t *testing.T) {
	clearShellEnv(t)
	shared := []string{"--ro-bind", "/", "/", "bash", "-c"}
	SetShellWrapHook(func(workDir, shell string, flags []string) (string, []string) {
		if workDir != "/w" || shell != "bash" || len(flags) != 1 || flags[0] != "-c" {
			t.Errorf("钩子应拿到工作目录与原来的 shell 及参数：%q %q %q", workDir, shell, flags)
		}
		return "/usr/bin/bwrap", shared
	})
	t.Cleanup(func() { SetShellWrapHook(nil) })

	name, argv := shellArgv("/w", "echo hi")
	if name != "/usr/bin/bwrap" {
		t.Fatalf("应改用钩子给的程序，实际 %q", name)
	}
	if got, want := strings.Join(argv, " "), "--ro-bind / / bash -c echo hi"; got != want {
		t.Fatalf("argv 应是钩子给的前缀接上命令：得到 %q，期望 %q", got, want)
	}
	if len(shared) != 5 {
		t.Fatalf("不得往钩子给的切片里追加（共用的底层数组被改了）：%q", shared)
	}
}

func TestShellArgvHookRemoved(t *testing.T) {
	clearShellEnv(t)
	SetShellWrapHook(func(_, _ string, flags []string) (string, []string) { return "x", flags })
	SetShellWrapHook(nil)
	if name, _ := shellArgv("", "true"); name != "bash" {
		t.Fatalf("卸掉钩子后应回到 bash，实际 %q", name)
	}
}

// 同步执行那条路径真的经钩子：钩子把命令换成自己的一句，输出里只能看到钩子的那句；钩子拿到的是这次
// 调用的工作目录。
func TestRunBashSyncGoesThroughHook(t *testing.T) {
	clearShellEnv(t)
	workDir := t.TempDir()
	var gotDir string
	SetShellWrapHook(func(workDir, _ string, _ []string) (string, []string) {
		gotDir = workDir
		return "sh", []string{"-c", "echo WRAPPED #"}
	})
	t.Cleanup(func() { SetShellWrapHook(nil) })

	res, err := runBashSync(context.Background(), &ToolContext{WorkingDir: workDir}, "echo ORIGINAL", 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	out := res.Flatten()
	if res.IsError || !strings.Contains(out, "WRAPPED") || strings.Contains(out, "ORIGINAL") {
		t.Fatalf("命令应被钩子换掉，实际 isError=%v 输出 %q", res.IsError, out)
	}
	if gotDir != workDir {
		t.Fatalf("钩子应拿到这次调用的工作目录：%q", gotDir)
	}
}
