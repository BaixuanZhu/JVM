package app

import "testing"

func TestCompareReleaseVersions(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{"预发布版小于同号的正式版", "0.19.0-beta.1", "0.19.0", -1},
		{"正式版大于同号的预发布版", "0.19.0", "0.19.0-beta.1", 1},
		{"预发布版大于更早的正式版", "0.19.0-beta.1", "0.18.2", 1},
		{"rc 大于 beta", "0.19.0-rc.1", "0.19.0-beta.2", 1},
		{"alpha 小于 beta", "0.19.0-beta.1", "0.19.0-alpha.3", 1},
		{"预发布编号按数字比", "0.19.0-beta.2", "0.19.0-beta.1", 1},
		{"预发布编号按数字比 (10 大于 9)", "0.19.0-beta.10", "0.19.0-beta.9", 1},
		{"相同", "0.19.0-beta.1", "0.19.0-beta.1", 0},
		{"v 前缀不影响", "v0.19.0-beta.1", "0.19.0-beta.1", 0},
		{"标识符少的更小", "0.19.0-beta", "0.19.0-beta.1", -1},
		{"数字标识符小于字母标识符", "0.19.0-1", "0.19.0-alpha", -1},
		{"三段数字比大小", "0.18.2", "0.19.0", -1},
		{"修订号按数字比", "0.19.10", "0.19.9", 1},
		{"开发构建比它的 tag 新", "0.18.2-13-g9738b12", "0.18.2", 1},
		{"开发构建比之后的正式版旧", "0.18.2-13-g9738b12", "0.18.3", -1},
		{"两个开发构建按提交距离比", "0.18.2-13-g9738b12", "0.18.2-14-g0000000", -1},
		{"开发构建的 -dirty 不影响", "0.18.2-13-g9738b12-dirty", "0.18.2-13-g9738b12", 0},
		{"默认的开发版本号小于同号正式版", "0.1.0-dev", "0.1.0", -1},
		{"解析不了的输入退回 CompareVersions", "abc", "0.1.0", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CompareReleaseVersions(tt.a, tt.b); got != tt.want {
				t.Errorf("CompareReleaseVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
			if reverse := CompareReleaseVersions(tt.b, tt.a); reverse != -tt.want {
				t.Errorf("CompareReleaseVersions(%q, %q) = %d, want %d (应与正向相反)", tt.b, tt.a, reverse, -tt.want)
			}
		})
	}
}

// TestCompareReleaseVersionsUnchangedForJDKVersions 守住分工: JDK 版本号 (带 build 号、带发行版特有的尾巴)
// 不走发版号的规则, 仍由 CompareVersions 负责, 这里只验证发版号比较器不会被误用到它们身上时得出不同结论的典型例子。
func TestCompareReleaseVersionsNotForJDKVersions(t *testing.T) {
	// 21.0.13+9 小于 21.0.13.1+2 是 CompareVersions 的职责; 发版号比较器对带 "+" 的输入解析不了, 退回同一个比较器。
	if got := CompareReleaseVersions("21.0.13+9", "21.0.13.1+2"); got != -1 {
		t.Errorf("带 build 号的 JDK 版本应退回 CompareVersions, got %d", got)
	}
}
