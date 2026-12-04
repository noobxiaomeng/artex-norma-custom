package tool

import (
	"strings"
	"testing"
)

// TestMonitorStartsFromBaseEnv：Monitor 是工具层第二个起后台进程的入口（monitor.go 的 Spawn），
// 与 Bash 的后台起法同形——子进程从基底环境出发，平台进程环境里的密钥形状变量进不去。
// 2026-12-02 需求轴审查 I-1：这里原先没传 BaseEnv / Env，childEnv(nil, nil) 回 nil，等于全量继承。
func TestMonitorStartsFromBaseEnv(t *testing.T) {
	t.Setenv("NORMA_BASEENV_SECRET", "leak-me")
	m := newTestManager(t)
	tc := &ToolContext{Tasks: m, BaseEnv: minimalBase(t)}
	res := runTC(t, NewMonitor(), tc, map[string]any{
		"command": "echo secret=[$NORMA_BASEENV_SECRET]",
	})
	if res.IsError {
		t.Fatalf("monitor launch failed: %q", res.Flatten())
	}
	tasks := m.List()
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(tasks))
	}
	id := tasks[0].ID
	info := waitTerminal(t, m, id)
	if info.Status != TaskCompleted {
		t.Fatalf("status=%s exit=%d", info.Status, info.ExitCode)
	}
	out := runTC(t, NewTaskOutput(), tc, map[string]any{"task_id": id}).Flatten()
	if !strings.Contains(out, "secret=[]") || strings.Contains(out, "leak-me") {
		t.Fatalf("monitor did not start from the base environment: %q", out)
	}
}
