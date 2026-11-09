package tool

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestShellCmdDefaultsToBashOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only assertion")
	}
	os.Unsetenv("ARTEX_SHELL")
	os.Unsetenv("ARTEX_BASH")
	sh, flags := shellCmd()
	if sh != "bash" {
		t.Fatalf("want bash, got %q", sh)
	}
	if len(flags) != 1 || flags[0] != "-c" {
		t.Fatalf("want [-c], got %v", flags)
	}
}

func TestShellCmdPowerShellFallback(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only assertion")
	}
	t.Setenv("ARTEX_SHELL", "powershell")
	sh, flags := shellCmd()
	if sh != "powershell" {
		t.Fatalf("want powershell, got %q", sh)
	}
	if len(flags) != 3 || flags[0] != "-NoProfile" {
		t.Fatalf("want [-NoProfile -NonInteractive -Command], got %v", flags)
	}
}

func TestShellCmdCustomBashPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only assertion")
	}
	t.Setenv("ARTEX_SHELL", "")
	t.Setenv("ARTEX_BASH", `F:\Git\bin\bash.exe`)
	sh, _ := shellCmd()
	if sh != `F:\Git\bin\bash.exe` {
		t.Fatalf("want custom path, got %q", sh)
	}
}

// 端到端：用 shellCmd 真正跑一条只有 bash 才支持的命令。
func TestBashToolRunsShellSyntax(t *testing.T) {
	if runtime.GOOS == "windows" {
		os.Unsetenv("ARTEX_SHELL")
		os.Unsetenv("ARTEX_BASH")
	}
	dir := t.TempDir()
	tc := &ToolContext{WorkingDir: dir}
	out, err := NewBash().Call(t.Context(),
		[]byte(`{"command":"T=world; echo \"hi $T\" | tr a-z A-Z; printf 'a=1\n' | awk -F= '{print $2}' > out.txt; cat out.txt"}`), tc)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	_ = out
	b, rerr := os.ReadFile(filepath.Join(dir, "out.txt"))
	if rerr != nil {
		t.Fatalf("out.txt not written: %v", rerr)
	}
	if string(b) != "1\n" {
		t.Fatalf("unexpected: %q", string(b))
	}
}

func TestShellPathForBash(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only assertion")
	}
	os.Unsetenv("ARTEX_SHELL")
	if got := ShellPath(`E:\ARTEX\data\tasks\1`); got != "E:/ARTEX/data/tasks/1" {
		t.Fatalf("bash mode should emit forward slashes, got %q", got)
	}
	t.Setenv("ARTEX_SHELL", "powershell")
	if got := ShellPath(`E:\ARTEX\data`); got != `E:\ARTEX\data` {
		t.Fatalf("powershell mode must not rewrite, got %q", got)
	}
	// The converted form must actually be usable by the shell.
	os.Unsetenv("ARTEX_SHELL")
	dir := t.TempDir()
	target := filepath.Join(dir, "probe.txt")
	tc := &ToolContext{WorkingDir: dir}
	spec := ShellPath(target)
	raw, _ := json.Marshal(map[string]string{"command": "echo ok > " + spec + " && cat " + spec})
	if _, err := NewBash().Call(t.Context(), raw, tc); err != nil {
		t.Fatalf("call: %v", err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "ok\n" {
		t.Fatalf("ShellPath output not writable via bash: %v %q", err, string(b))
	}
}
