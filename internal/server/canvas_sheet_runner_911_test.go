package server

import "testing"

func TestIsTransientSheetGenErrExcludesCooldownAndQuota(t *testing.T) {
	nonTransient := []string{
		"429 content_policy_cooldown",
		"近期触发上游内容安全过滤次数过多，请 500 秒后修改提示词再试",
		"Too many recent upstream content safety rejections; please wait 600s",
		"今日免费次数已达上限",
		"余额不足，请充值",
	}
	for _, msg := range nonTransient {
		if isTransientSheetGenErr(msg) {
			t.Fatalf("expected isTransientSheetGenErr(%q) to be false", msg)
		}
	}

	transient := []string{
		"429 rate limit exceeded",
		"系统繁忙，请稍后再试",
		"请求超时 timeout",
		"connection reset by peer",
	}
	for _, msg := range transient {
		if !isTransientSheetGenErr(msg) {
			t.Fatalf("expected isTransientSheetGenErr(%q) to be true", msg)
		}
	}
}
