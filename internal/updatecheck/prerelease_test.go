package updatecheck

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestCheckPrereleaseCurrent 守住"更新检查只认正式版"下当前是预发布版的两种情形: 同号的正式版出来之前不提示
// (最新的正式版更旧, 提示就等于让用户降级), 出来之后要提示。
func TestCheckPrereleaseCurrent(t *testing.T) {
	now := time.Date(2026, 8, 8, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		current  string
		latest   string // /releases/latest 返回的 tag (只会是正式版)
		wantHint bool
	}{
		{"最新正式版比当前的预发布版旧: 不提示", "0.19.0-beta.1", "v0.18.2", false},
		{"同号的正式版出来了: 提示", "0.19.0-beta.1", "v0.19.0", true},
		{"正式版之间: 相同则不提示", "0.18.2", "v0.18.2", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer redirectTimestamp(t)()
			var printed string
			fakeFetch := func(string) (string, error) { return tt.latest, nil }
			capturePrint := func(format string, args ...any) (int, error) {
				printed = fmt.Sprintf(format, args...)
				return len(printed), nil
			}
			check("any/repo", tt.current, 0, now, fakeFetch, capturePrint)
			if got := printed != ""; got != tt.wantHint {
				t.Errorf("是否提示 = %v, want %v (输出 %q)", got, tt.wantHint, printed)
			}
			if tt.wantHint && !strings.Contains(printed, tt.latest) {
				t.Errorf("提示里应含新版本 %s, got %q", tt.latest, printed)
			}
		})
	}
}
