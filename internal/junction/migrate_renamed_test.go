package junction

import (
	"os"
	"testing"

	"jvm/internal/paths"
)

// dirNames 列出 (临时) versions 目录下的目录名。
func dirNames(t *testing.T) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(paths.VersionsDir)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		got[e.Name()] = true
	}
	return got
}

// TestMigrateLegacyDirsRenamedByTable 覆盖切换到 foojay 时版本名换了写法的目录: 对照表里有的老写法就地改成
// 新写法; 表里没有的不动 (不联网、不猜, 留给 doctor 提示); 与迁移无关的目录不受影响; 重复执行不再改动。
func TestMigrateLegacyDirsRenamedByTable(t *testing.T) {
	withTempVersions(t,
		"dragonwell-21.0.13.1.14+2",      // 表里: 改成 21.0.13.1.14.2
		"dragonwell-11.0.32.28",          // 表里: 改成 11.0.32.28.9
		"kona-8.0.11",                    // 表里: 改成 8.0.11.b2
		"semeru-8u352-b08-openj9-0.35.0", // 表里: 改成下划线写法
		"semeru-8u400-b10-openj9-0.40.0", // 老写法的形状, 表里没有: 不动
		"temurin-21.0.13+9",              // 无关: 不动
		"dragonwell-17.0.4.0.4+8",        // 文件名里本来就带 + 的新写法 (不在对照表里): 不动
	)
	want := map[string]bool{
		"dragonwell-21.0.13.1.14.2":      true,
		"dragonwell-11.0.32.28.9":        true,
		"kona-8.0.11.b2":                 true,
		"semeru-8u352-b08_openj9-0.35.0": true,
		"semeru-8u400-b10-openj9-0.40.0": true,
		"temurin-21.0.13+9":              true,
		"dragonwell-17.0.4.0.4+8":        true,
	}
	for i := 0; i < 2; i++ { // 第二遍验证幂等
		if err := MigrateLegacyDirs(); err != nil {
			t.Fatalf("MigrateLegacyDirs (第 %d 遍): %v", i+1, err)
		}
		got := dirNames(t)
		if len(got) != len(want) {
			t.Fatalf("第 %d 遍之后的目录 = %v, want %v", i+1, got, want)
		}
		for name := range want {
			if !got[name] {
				t.Fatalf("第 %d 遍之后缺少目录 %s: %v", i+1, name, got)
			}
		}
	}
}

// TestMigrateLegacyDirsRenamedTargetExists: 新写法的目录已经存在时不覆盖 (用户可能已经用新写法装了同一个版本)。
func TestMigrateLegacyDirsRenamedTargetExists(t *testing.T) {
	withTempVersions(t, "kona-8.0.11", "kona-8.0.11.b2")
	if err := MigrateLegacyDirs(); err != nil {
		t.Fatalf("MigrateLegacyDirs: %v", err)
	}
	got := dirNames(t)
	if !got["kona-8.0.11"] || !got["kona-8.0.11.b2"] {
		t.Errorf("两个目录都应保留, 实际 %v", got)
	}
}

// TestRenamedByTable 覆盖按对照表取新目录名的纯函数。
func TestRenamedByTable(t *testing.T) {
	tests := []struct{ in, want string }{
		{"dragonwell-21.0.13.1.14+2", "dragonwell-21.0.13.1.14.2"},
		{"kona-8.0.11", "kona-8.0.11.b2"},
		{"semeru-8u352-b08-openj9-0.35.0", "semeru-8u352-b08_openj9-0.35.0"},
		{"dragonwell-21.0.13.1.14.2", ""},      // 已是新写法
		{"temurin-21.0.13+9", ""},              // 没有老写法的发行版
		{"semeru-8u400-b10-openj9-0.40.0", ""}, // 老写法的形状, 表里没有: 不猜
		{"21.0.13.1.14+2", ""},                 // 无 distro 前缀 (默认 temurin): 不是 dragonwell 的目录
		{"", ""},
	}
	for _, tt := range tests {
		if got := renamedByTable(tt.in); got != tt.want {
			t.Errorf("renamedByTable(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
