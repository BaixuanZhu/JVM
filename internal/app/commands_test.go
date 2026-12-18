package app

import (
	"strings"
	"testing"
)

func TestDamerauLevenshtein(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"abc", "", 3},
		{"", "abc", 3},
		{"install", "install", 0},
		{"instal", "install", 1},  // 漏字符
		{"isntall", "install", 1}, // 相邻换位
		{"isntal", "install", 2},  // 换位 + 漏字符
		{"unistall", "uninstall", 1},
		{"lst", "list", 1},
		{"updat", "update", 1},
		{"ca", "abc", 2}, // 完全 Damerau-Levenshtein
	}
	for _, tt := range tests {
		if got := damerauLevenshtein(tt.a, tt.b); got != tt.want {
			t.Errorf("damerauLevenshtein(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestLookupCommand(t *testing.T) {
	tests := []struct {
		in       string
		wantName string
		wantOK   bool
	}{
		{"install", "install", true},
		{"list", "list", true},
		{"ls", "list", true},
		{"uninstall", "uninstall", true},
		{"rm", "uninstall", true},
		{"remove", "uninstall", true},
		{"-v", "version", true},
		{"--version", "version", true},
		{"-h", "help", true},
		{"--help", "help", true},
		{"INSTALL", "", false},
		{"which", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := LookupCommand(tt.in)
		if ok != tt.wantOK || got.Name != tt.wantName {
			t.Errorf("LookupCommand(%q) = (%q, %v), want (%q, %v)", tt.in, got.Name, ok, tt.wantName, tt.wantOK)
		}
	}
}

func TestSuggestCommand(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		// 验收用例: 常见拼写错误与相邻换位
		{"instal", "install"},
		{"isntall", "install"},
		{"isntal", "install"},
		{"unistall", "uninstall"},
		{"lst", "list"},
		{"updat", "update"},
		{"updtae", "update"},
		{"rmove", "uninstall"},
		// 唯一前缀匹配
		{"inst", "install"},
		{"avai", "available"},
		{"cu", "current"},
		{"un", "uninstall"},
		// 大小写偏差
		{"INSTALL", "install"},
		// 单字母不误撞两字母别名 (i vs ls/rm), 不给模糊单字母瞎猜
		{"i", ""},
		{"x", ""},
		{"which", ""},
		{"zzzz", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := SuggestCommand(tt.in); got != tt.want {
			t.Errorf("SuggestCommand(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestFormatUnknownCommand(t *testing.T) {
	withSuggestion := FormatUnknownCommand("instal")
	if withSuggestion != "未知命令: instal\n你是不是想: jvm install\n运行 jvm help 查看全部命令" {
		t.Errorf("有建议输出不符合预期:\n%s", withSuggestion)
	}

	withoutSuggestion := FormatUnknownCommand("zzzz")
	if withoutSuggestion != "未知命令: zzzz\n运行 jvm help 查看全部命令" {
		t.Errorf("无建议输出不符合预期:\n%s", withoutSuggestion)
	}
	if strings.Contains(withoutSuggestion, "你是不是想") {
		t.Errorf("无近似命令不应出现建议行:\n%s", withoutSuggestion)
	}
}

func TestCommandsRegistryIntegrity(t *testing.T) {
	cmds := Commands()
	if len(cmds) == 0 {
		t.Fatal("命令表为空")
	}
	seen := map[string]string{}
	for _, c := range cmds {
		if c.Name == "" {
			t.Fatal("命令表中存在空命令名")
		}
		if prev, dup := seen[c.Name]; dup {
			t.Fatalf("命令名重复: %q (与 %q)", c.Name, prev)
		}
		seen[c.Name] = c.Name
		for _, a := range c.Aliases {
			if prev, dup := seen[a]; dup {
				t.Fatalf("别名 %q 冲突 (属于 %q 与 %q)", a, prev, c.Name)
			}
			seen[a] = c.Name
		}
	}
}
