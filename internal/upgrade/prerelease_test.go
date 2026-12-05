package upgrade

import (
	"errors"
	"testing"

	"jvm/internal/app"
)

func TestStableVersion(t *testing.T) {
	tests := []struct {
		name    string
		rel     githubRelease
		want    string
		wantErr bool
	}{
		{"正式版: 去掉 v 前缀", githubRelease{TagName: "v0.18.2"}, "0.18.2", false},
		{"预发布版: 拒绝当成更新", githubRelease{TagName: "v0.19.0-beta.1", Prerelease: true}, "", true},
		{"草稿: 拒绝当成更新", githubRelease{TagName: "v0.19.0", Draft: true}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := stableVersion(&tt.rel)
			if got != tt.want {
				t.Errorf("stableVersion() = %q, want %q", got, tt.want)
			}
			if tt.wantErr && !errors.Is(err, errNotStableRelease) {
				t.Errorf("应报 errNotStableRelease, 实际 %v", err)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("不应报错, 实际 %v", err)
			}
		})
	}
}

// TestUpgradeDecisionForPrereleaseCurrent 守住 Run 里"是否需要更新"的比较依据: 装了预发布版的用户,
// 在同号的正式版出来之前不会被换回更旧的正式版 (那是降级), 出来之后会更新到正式版。
func TestUpgradeDecisionForPrereleaseCurrent(t *testing.T) {
	tests := []struct {
		name         string
		current      string
		latestStable string
		wantUpgrade  bool
	}{
		{"最新正式版比当前的预发布版旧: 不更新 (否则是降级)", "0.19.0-beta.1", "0.18.2", false},
		{"同号的正式版出来了: 更新", "0.19.0-beta.1", "0.19.0", true},
		{"正式版之间: 相同则不更新", "0.18.2", "0.18.2", false},
		{"正式版之间: 落后则更新", "0.18.2", "0.18.3", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := app.CompareReleaseVersions(tt.current, tt.latestStable) < 0; got != tt.wantUpgrade {
				t.Errorf("current=%s latest=%s: 是否更新 = %v, want %v", tt.current, tt.latestStable, got, tt.wantUpgrade)
			}
		})
	}
}
