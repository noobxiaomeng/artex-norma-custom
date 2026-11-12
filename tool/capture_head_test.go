package tool

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCaptureSpillHeadCap 锁定 D2 语义：超限输出落盘后，进上下文的只有
// spillHeadCap 的 head + 指针（旧行为保留整个 max=30000，上下文照付全价）。
func TestCaptureSpillHeadCap(t *testing.T) {
	dir := t.TempDir()
	tc := &ToolContext{OutputDir: dir, WorkingDir: dir, MaxOutputChars: 16000}
	big := strings.Repeat("x", 40000) // 超 16000 上限

	out := Capture(tc, big)
	if !strings.Contains(out, "<persisted-output>") {
		t.Fatalf("应有落盘指针，got %.80s", out)
	}
	// 上下文部分 = head(4000) + 指针行，必须远小于旧行为的 16000。
	if len(out) > spillHeadCap+600 {
		t.Errorf("上下文残留过大：len=%d（head=%d + 指针），应≈spillHeadCap", len(out), spillHeadCap)
	}
	// 全文确实落盘且完整。
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("应恰有一个落盘文件，got %d entries err=%v", len(entries), err)
	}
	b, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil || len(b) != len(big) {
		t.Errorf("落盘全文应完整：got %d bytes want %d err=%v", len(b), len(big), err)
	}
	// 未超限输出原样返回。
	if got := Capture(tc, "short output"); got != "short output" {
		t.Errorf("未超限应原样返回，got %q", got)
	}
}
