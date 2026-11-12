package tool

import "testing"

// TestFetchUA 回归：出站 UA 三条规则——显式覆盖优先；默认必须是无产品标识的
// 中性浏览器串（工具特征 UA 是可被封禁的指纹，AhnLab 公开收录 agent 工具 UA）；
// 永不回落到 "norma/0.4" 之类产品名。
func TestFetchUA(t *testing.T) {
	if got := fetchUA(WebFetchConfig{UserAgent: "custom/1.0"}); got != "custom/1.0" {
		t.Errorf("explicit override not honored: %q", got)
	}
	def := fetchUA(WebFetchConfig{})
	if def != NeutralUserAgent {
		t.Errorf("default UA = %q, want NeutralUserAgent", def)
	}
	for _, banned := range []string{"norma", "artex", "Spa-api-recon"} {
		if containsFold(def, banned) {
			t.Errorf("default UA leaks product identity %q: %q", banned, def)
		}
	}
	if got := fetchUA(WebFetchConfig{UserAgent: "  "}); got != NeutralUserAgent {
		t.Errorf("whitespace-only override should fall back to neutral, got %q", got)
	}
}

func containsFold(s, sub string) bool {
	n, m := len(s), len(sub)
	if m == 0 || m > n {
		return false
	}
	for i := 0; i+m <= n; i++ {
		if equalFold(s[i:i+m], sub) {
			return true
		}
	}
	return false
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
