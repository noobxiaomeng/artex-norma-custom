package tool

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestChildEnv pins how a child process environment is assembled: BaseEnv replaces the
// parent environment when set; Env is layered on top of it; both empty = inherit (nil).
func TestChildEnv(t *testing.T) {
	t.Setenv("NORMA_CHILDENV_PROBE", "from-parent")
	base := []string{"SYSTEMROOT=C:\\Windows", "NORMA_CHILDENV_PROBE=from-base"}
	extra := []string{"NORMA_CHILDENV_PROBE=from-extra", "HTTP_PROXY=http://127.0.0.1:1"}
	cases := []struct {
		name  string
		base  []string
		extra []string
		want  []string
	}{
		{name: "nothing set: child inherits (nil)", want: nil},
		{name: "base only: exactly the base", base: base, want: base},
		{name: "no base: parent env + extra", extra: extra, want: append(os.Environ(), extra...)},
		{name: "base + extra: extra layered on the base", base: base, extra: extra, want: append(slices.Clone(base), extra...)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := childEnv(c.base, c.extra)
			if !slices.Equal(got, c.want) {
				t.Fatalf("childEnv = %q, want %q", got, c.want)
			}
		})
	}
	// The inputs are never mutated in place.
	_ = childEnv(base, extra)
	if !slices.Equal(base, []string{"SYSTEMROOT=C:\\Windows", "NORMA_CHILDENV_PROBE=from-base"}) {
		t.Fatalf("base mutated: %q", base)
	}
	// An empty but non-nil base means "no environment at all": it must never fall back to
	// inheriting the parent (that would be a silent fail-open for callers that whitelist).
	if got := childEnv([]string{}, nil); got == nil || len(got) != 0 {
		t.Fatalf("childEnv(empty base) = %q, want an empty non-nil environment", got)
	}
	if got := childEnv([]string{}, []string{"A=1"}); !slices.Equal(got, []string{"A=1"}) {
		t.Fatalf("childEnv(empty base, extra) = %q, want just the extra", got)
	}
}

// minimalBase is the smallest environment in which a shell still starts on this machine:
// PATH so the shell is found, SYSTEMROOT / COMSPEC because Windows needs them to create
// the process. Nothing else from the parent comes along.
func minimalBase(t *testing.T) []string {
	t.Helper()
	return []string{
		"PATH=" + os.Getenv("PATH"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"COMSPEC=" + os.Getenv("COMSPEC"),
	}
}

// TestBashBaseEnvReplacesInherited: with BaseEnv set, a foreground Bash child no longer
// inherits anything from the parent beyond the base; Env entries still arrive on top.
func TestBashBaseEnvReplacesInherited(t *testing.T) {
	t.Setenv("NORMA_BASEENV_SECRET", "leak-me")
	raw, err := json.Marshal(map[string]any{
		"command": "echo secret=[$NORMA_BASEENV_SECRET] extra=[$NORMA_BASEENV_EXTRA] path_set=[${PATH:+yes}]",
	})
	if err != nil {
		t.Fatal(err)
	}
	tc := &ToolContext{BaseEnv: minimalBase(t), Env: []string{"NORMA_BASEENV_EXTRA=injected"}}
	res, err := NewBash().Call(context.Background(), raw, tc)
	if err != nil {
		t.Fatalf("bash: %v", err)
	}
	out := res.Flatten()
	for _, want := range []string{"secret=[]", "extra=[injected]", "path_set=[yes]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output %q does not contain %q", out, want)
		}
	}
	if strings.Contains(out, "leak-me") {
		t.Fatalf("parent secret leaked into the child: %q", out)
	}
}

// TestBashBaseEnvUnsetInherits: without BaseEnv nothing changes — the child inherits the
// parent environment, exactly as before the field existed.
func TestBashBaseEnvUnsetInherits(t *testing.T) {
	t.Setenv("NORMA_BASEENV_SECRET", "leak-me")
	res := runTC(t, NewBash(), &ToolContext{}, map[string]any{"command": "echo secret=[$NORMA_BASEENV_SECRET]"})
	if !strings.Contains(res.Flatten(), "secret=[leak-me]") {
		t.Fatalf("expected the parent environment to be inherited: %q", res.Flatten())
	}
}

// TestBackgroundTaskBaseEnv: a background task is launched by the task manager, a second
// exec site — it must start from the same base, not from the parent environment.
func TestBackgroundTaskBaseEnv(t *testing.T) {
	t.Setenv("NORMA_BASEENV_SECRET", "leak-me")
	m := newTestManager(t)
	tc := &ToolContext{Tasks: m, BaseEnv: minimalBase(t)}
	res := runTC(t, NewBash(), tc, map[string]any{
		"command": "echo secret=[$NORMA_BASEENV_SECRET]", "run_in_background": true,
	})
	if res.IsError {
		t.Fatalf("background launch failed: %q", res.Flatten())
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
		t.Fatalf("background task did not start from the base environment: %q", out)
	}
}
