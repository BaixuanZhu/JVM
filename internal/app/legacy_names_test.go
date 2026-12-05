package app

import "testing"

func TestLegacyReleaseName(t *testing.T) {
	// 条数与 2026-12-05 从夹具生成时一致 (dragonwell 55、kona 3、semeru 1); 与夹具的逐条一致性由
	// foojay 包的 TestLegacyReleaseNames 守。
	for distro, n := range map[string]int{"dragonwell": 55, "kona": 3, "semeru": 1} {
		if got := len(legacyReleaseNames[distro]); got != n {
			t.Errorf("%s 的对照条数 = %d, want %d", distro, got, n)
		}
	}
	tests := []struct {
		distro, old, want string
		wantOK            bool
	}{
		{"dragonwell", "21.0.13.1.14+2", "21.0.13.1.14.2", true},
		{"dragonwell", "11.0.32.28", "11.0.32.28.9", true},
		{"kona", "8.0.11", "8.0.11.b2", true},
		{"kona", "17.0.4.1", "17.0.4.b2", true},
		{"kona", "11.0.16.1", "11.0.16.b2", true},
		{"semeru", "8u352-b08-openj9-0.35.0", "8u352-b08_openj9-0.35.0", true},
		{"dragonwell", "21.0.13.1.14.2", "", false}, // 已是新写法
		{"kona", "17.0.4.b2", "", false},            // 已是新写法
		{"temurin", "21.0.13+9", "", false},         // 没有老写法的发行版
		{"dragonwell", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		got, ok := LegacyReleaseName(tt.distro, tt.old)
		if ok != tt.wantOK || got != tt.want {
			t.Errorf("LegacyReleaseName(%q, %q) = (%q, %v), want (%q, %v)", tt.distro, tt.old, got, ok, tt.want, tt.wantOK)
		}
	}
	// 改名不能串成两步: 一个新写法不能又是另一条的老写法; 也不能与自己相同。
	for distro, m := range legacyReleaseNames {
		for old, renamed := range m {
			if old == renamed {
				t.Errorf("%s: %q 的新旧写法相同", distro, old)
			}
			if again, ok := m[renamed]; ok {
				t.Errorf("%s: %q 改成 %q, 而 %q 又是 %q 的老写法", distro, old, renamed, renamed, again)
			}
		}
	}
}

func TestLegacyReleaseDistros(t *testing.T) {
	got := LegacyReleaseDistros()
	want := []string{"dragonwell", "kona", "semeru"}
	if len(got) != len(want) {
		t.Fatalf("LegacyReleaseDistros() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("LegacyReleaseDistros() = %v, want %v", got, want)
		}
	}
}

// TestLegacyReleaseNamesReturnsCopy: 返回的是副本, 改它不影响对照表。
func TestLegacyReleaseNamesReturnsCopy(t *testing.T) {
	c := LegacyReleaseNames()
	c["kona"]["17.0.4.1"] = "被改坏了"
	if got, _ := LegacyReleaseName("kona", "17.0.4.1"); got != "17.0.4.b2" {
		t.Errorf("对照表被副本的改动污染了: %q", got)
	}
}

func TestUnmappedLegacyReleaseName(t *testing.T) {
	tests := []struct {
		distro, version string
		want            bool
	}{
		{"semeru", "8u400-b10-openj9-0.40.0", true},  // 老写法的形状, 表里没有
		{"semeru", "8u352-b08-openj9-0.35.0", false}, // 表里有: 启动时自动改名
		{"semeru", "8u352-b08_openj9-0.35.0", false}, // 新写法
		{"semeru", "21.0.13.0", false},
		{"dragonwell", "11.0.99.99", true},      // 11 线四段, 表里没有
		{"dragonwell", "11.0.32.28", false},     // 表里有
		{"dragonwell", "11.0.32.28.9", false},   // 新写法五段
		{"dragonwell", "21.0.13.1.14+2", false}, // 表里有
		{"dragonwell", "21.0.99.1+9", false},    // 形状认不出 (与新写法 17.0.4.0.4+8 相同), 只能靠表
		{"dragonwell", "17.0.4.0.4+8", false},
		{"kona", "17.0.9.1", false}, // kona 认不出形状
		{"temurin", "21.0.13+9", false},
		{"", "", false},
	}
	for _, tt := range tests {
		if got := UnmappedLegacyReleaseName(tt.distro, tt.version); got != tt.want {
			t.Errorf("UnmappedLegacyReleaseName(%q, %q) = %v, want %v", tt.distro, tt.version, got, tt.want)
		}
	}
}
