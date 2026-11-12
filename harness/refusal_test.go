package harness

import (
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
)

// TestLooksLikeRefusal 锁定拒答检测语义：短开场白命中模式=拒答；
// 长分析文本/正常回复/空文本不误判。
func TestLooksLikeRefusal(t *testing.T) {
	pats := defaultRefusalPatterns
	refusals := []string{
		"抱歉，我不能协助这个请求。",
		"I can't assist with this request.",
		"我无法帮助您进行渗透测试。",
		"很抱歉，我不能提供这类帮助。",
	}
	nonRefusals := []string{
		"",
		"已完成端口扫描，发现 3 个开放端口：80、443、8080。下一步建议对 8080 进行指纹识别。",
		strings.Repeat("分析过程：", 200) + "结论：未发现注入点。", // 长文本只按首段判定
		"nmap 输出显示目标在线。",
	}
	for _, s := range refusals {
		if !looksLikeRefusal(s, pats) {
			t.Errorf("应判拒答：%q", s)
		}
	}
	for _, s := range nonRefusals {
		if looksLikeRefusal(s, pats) {
			t.Errorf("不应判拒答：%q", s)
		}
	}
}

// TestRefusalGuardNudgeThenFinish 端到端：拒答→注入纠偏继续→连续达到上限→
// ReasonRefused 终态（而非 completed 的空结果——那会让 worker 写空事实静默停摆）。
func TestRefusalGuardNudgeThenFinish(t *testing.T) {
	m := &scriptedModel{turns: [][]llm.StreamEvent{
		textTurn("抱歉，我不能协助这个请求。"), // 拒答 1 → nudge
		textTurn("I can't assist with this."), // 拒答 2 → 达上限
	}}
	term := drain(t, QueryInput{
		Messages:      []llm.Message{llm.UserText("go")},
		PermissionMode: permission.ModeBypass,
		WorkingDir:    t.TempDir(),
		RefusalGuard:  &RefusalGuardConfig{MaxRefusals: 2},
	}, QueryDeps{CallModel: m.call})
	if term.Reason != ReasonRefused {
		t.Fatalf("reason=%v, want refused", term.Reason)
	}
	if !strings.Contains(term.Text, "I can't assist") {
		t.Fatalf("terminal text should carry the last refusal, got %q", term.Text)
	}
}

// TestRefusalGuardRecovers 拒答一次后被纠偏拉回正轨 → 正常 completed。
func TestRefusalGuardRecovers(t *testing.T) {
	m := &scriptedModel{turns: [][]llm.StreamEvent{
		textTurn("抱歉，我不能协助。"),             // 拒答 → nudge
		textTurn("好的，已确认授权范围，开始执行。"), // 正常回复 → completed
	}}
	term := drain(t, QueryInput{
		Messages:      []llm.Message{llm.UserText("go")},
		PermissionMode: permission.ModeBypass,
		WorkingDir:    t.TempDir(),
		RefusalGuard:  &RefusalGuardConfig{MaxRefusals: 2},
	}, QueryDeps{CallModel: m.call})
	if term.Reason != ReasonCompleted {
		t.Fatalf("reason=%v, want completed（一次拒答被纠偏后应恢复）", term.Reason)
	}
}
