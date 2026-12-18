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

func TestHasHelpFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"--help", []string{"--help"}, true},
		{"-h", []string{"-h"}, true},
		{"参数后跟 --help", []string{"21", "--help"}, true},
		{"exec 的 -- 之前有 -h", []string{"17", "-h", "--", "java"}, true},
		{"exec 的 -- 之后有 --help 不拦截", []string{"17", "--", "java", "--help"}, false},
		{"-- 在最前也不拦截后续 -h", []string{"--", "-h"}, false},
		{"普通参数", []string{"21", "-y"}, false},
		{"空参数", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := HasHelpFlag(tt.args); got != tt.want {
				t.Errorf("HasHelpFlag(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestDecideHelp(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantKind HelpKind
		wantCmd  string
	}{
		{"无参", nil, HelpTop, ""},
		{"顶层 -h", []string{"-h"}, HelpTop, ""},
		{"顶层 --help", []string{"--help"}, HelpTop, ""},
		{"顶层 help", []string{"help"}, HelpTop, ""},
		{"help install", []string{"help", "install"}, HelpCommand, "install"},
		{"help 别名 ls", []string{"help", "ls"}, HelpCommand, "list"},
		{"help 别名 remove", []string{"help", "remove"}, HelpCommand, "uninstall"},
		{"help --help", []string{"help", "--help"}, HelpCommand, "help"},
		{"help 未知命令", []string{"help", "instal"}, HelpUnknown, "instal"},
		{"install --help", []string{"install", "--help"}, HelpCommand, "install"},
		{"use -h", []string{"use", "-h"}, HelpCommand, "use"},
		{"未知命令 --help", []string{"instal", "--help"}, HelpUnknown, "instal"},
		{"exec -- 之后 --help 透传", []string{"exec", "17", "--", "java", "--help"}, HelpNone, ""},
		{"use --auto 正常走执行", []string{"use", "--auto"}, HelpNone, ""},
		{"doctor -j 正常走执行", []string{"doctor", "-j"}, HelpNone, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecideHelp(tt.args)
			if got.Kind != tt.wantKind {
				t.Fatalf("DecideHelp(%v).Kind = %v, want %v", tt.args, got.Kind, tt.wantKind)
			}
			switch tt.wantKind {
			case HelpCommand:
				if got.Command.Name != tt.wantCmd {
					t.Errorf("DecideHelp(%v).Command = %q, want %q", tt.args, got.Command.Name, tt.wantCmd)
				}
			case HelpUnknown:
				if got.RawCommand != tt.wantCmd {
					t.Errorf("DecideHelp(%v).RawCommand = %q, want %q", tt.args, got.RawCommand, tt.wantCmd)
				}
			}
		})
	}
}

func TestFormatCommandHelpAllCommands(t *testing.T) {
	cmds := Commands()
	for _, c := range cmds {
		text := FormatCommandHelp(c)
		for _, want := range []string{"jvm " + c.Name, "用法:", "-h, --help", "示例:", "docs/commands.zh-CN.md"} {
			if !strings.Contains(text, want) {
				t.Errorf("命令 %q 的帮助文本缺少 %q:\n%s", c.Name, want, text)
			}
		}
		errUsage := CommandUsageError(c.Name)
		if !strings.Contains(errUsage, "用法:") || !strings.Contains(errUsage, "--help") {
			t.Errorf("CommandUsageError(%q) 应含用法与 --help 引导:\n%s", c.Name, errUsage)
		}
	}
}
