package app

import "strings"

// OptionDef 描述命令的一个命令行选项, 供子命令帮助渲染。
type OptionDef struct {
	Flags string // 如 "-a, --all"
	Desc  string // 选项说明
}

// ExampleDef 描述一条命令示例, 供子命令帮助渲染。
type ExampleDef struct {
	Cmd  string // 如 "jvm install 21"
	Desc string // 示例说明
}

// CommandDef 定义单个 CLI 子命令的权威元数据 (路由、帮助、补全、错误建议共用单一出处)。
type CommandDef struct {
	Name       string       // 权威命令名 (如 "install")
	Aliases    []string     // 命令别名 (如 "ls"、"rm"、"remove")
	TopFlags   []string     // 顶层 flag 别名 (如 version 的 "-v"/"--version"、help 的 "-h"/"--help")
	Args       string       // 顶层帮助中的参数占位符 (如 "<[distro@]版本>")
	Summary    string       // 顶层帮助中的一行摘要
	Hidden     bool         // 是否在顶层帮助列表中隐藏
	UsageLines []string     // 子命令详细用法行 (不含 "用法: " 前缀)
	Options    []OptionDef  // 选项表 (默认会附带 -h, --help)
	Notes      []string     // 补充说明 (可选)
	Examples   []ExampleDef // 示例列表
}

// commandRegistry 是全部子命令的唯一权威注册表; 顺序即顶层帮助与补全的展示顺序,
// 平手建议也优先取靠前者。
var commandRegistry = []CommandDef{
	{
		Name:    "install",
		Args:    "<[distro@]版本>",
		Summary: "安装 JDK (大版本号取最新; 也可指定本地 zip 离线安装)",
		UsageLines: []string{
			"jvm install <[distro@]版本号> [--use]",
			"jvm install <[distro@]版本号> <zip文件> [--use]",
		},
		Options: []OptionDef{
			{"-u, --use", "安装 (或命中已装版本) 后立即全局切换到该版本"},
		},
		Notes: []string{
			"版本支持纯大版本 (21)、点分前缀 (21.0 / 21.0.13)、完整版本号及 lts / latest 关键字",
			"省略 distro@ 前缀默认使用 temurin; 双参数形式从本地 zip 安装, 全程不查网络",
		},
		Examples: []ExampleDef{
			{"jvm install 21", "安装 Temurin JDK 21 最新版"},
			{"jvm install 21 --use", "安装 JDK 21 并立即全局切换到它"},
			{"jvm install 21.0", "安装 21.0.x 最新 patch (点分前缀)"},
			{"jvm install lts", "安装默认发行版最新 LTS 大版本"},
			{"jvm install corretto@21", "安装 Amazon Corretto 21"},
			{`jvm install temurin@21.0.5+11 D:\downloads\jdk.zip`, "从本地 zip 包离线安装"},
		},
	},
	{
		Name:    "use",
		Args:    "<[distro@]版本>",
		Summary: "切换到指定版本 (无参读 .jvmrc)",
		UsageLines: []string{
			"jvm use [<[distro@]版本号>]",
			"jvm use <[distro@]版本号> --session",
			"jvm use --reset",
		},
		Options: []OptionDef{
			{Flags: "--session", Desc: "仅在当前终端临时切换版本 (需 shell 集成, 不改全局)"},
			{Flags: "--reset", Desc: "退出会话级切换, 恢复使用全局版本"},
		},
		Notes: []string{
			"支持纯大版本 (21)、点分前缀 (21.0) 与完整版本号 (不支持 lts / latest)",
			"无参数时从当前目录向上查找 .jvmrc (兼容 .java-version / .tool-versions / .sdkmanrc)",
			"--session / --reset 需要 PowerShell 或 Git Bash 集成环境; CMD 请用 jvm exec",
		},
		Examples: []ExampleDef{
			{"jvm use 21", "切换到已装的 Temurin 21 最新版"},
			{"jvm use corretto@21", "切换到 Corretto 21"},
			{"jvm use", "读取版本固定文件并切换"},
			{"jvm use 17 --session", "仅在当前终端临时切换到 JDK 17"},
			{"jvm use --reset", "退出会话级切换并恢复全局版本"},
		},
	},
	{
		Name:    "pin",
		Args:    "[版本]",
		Summary: "固定当前目录的 JDK 版本到 .jvmrc (无参用当前版本)",
		UsageLines: []string{
			"jvm pin [<[distro@]版本号>]",
		},
		Notes: []string{
			"只写入当前目录的 .jvmrc, 不直接切换; 无参数时写入当前激活版本",
		},
		Examples: []ExampleDef{
			{"jvm pin corretto@21", "固定当前目录使用 Corretto 21"},
			{"jvm pin", "将当前正在使用的版本写入 .jvmrc"},
		},
	},
	{
		Name:    "list",
		Aliases: []string{"ls"},
		Args:    "[--size] [--json]",
		Summary: "列出本地已安装的版本",
		UsageLines: []string{
			"jvm list [--size] [--json]",
		},
		Options: []OptionDef{
			{"--size", "统计并显示各版本目录磁盘占用大小 (JSON 输出追加 size_bytes)"},
			{"-j, --json", "以机器可读 JSON 输出"},
		},
		Examples: []ExampleDef{
			{"jvm list", "表格列出所有已安装版本"},
			{"jvm list --size", "列出已安装版本并显示各目录磁盘占用"},
			{"jvm ls --json", "以 JSON 格式列出已安装版本"},
		},
	},
	{
		Name:    "cache",
		Args:    "[clean]",
		Summary: "查看/清理下载缓存 (clean --older-than <Nd> 只清 N 天前的)",
		UsageLines: []string{
			"jvm cache",
			"jvm cache clean [--older-than <Nd>]",
		},
		Options: []OptionDef{
			{"--older-than <Nd>", "clean 子命令仅删除修改于 N 天前的缓存文件 (如 30d)"},
		},
		Examples: []ExampleDef{
			{"jvm cache", "查看缓存文件列表与磁盘占用"},
			{"jvm cache clean", "清空全部下载缓存"},
			{"jvm cache clean --older-than 30d", "只清理 30 天前的缓存"},
		},
	},
	{
		Name:    "available",
		Args:    "[distro] [...]",
		Summary: "列出可安装版本 (-a 全部子版本, --major <N> 指定大版本, -r 刷新)",
		UsageLines: []string{
			"jvm available [distro] [-a | -m <N>] [-r] [--json]",
		},
		Options: []OptionDef{
			{"-a, --all", "列出每个大版本的全部子版本 (与 --major 互斥)"},
			{"-m, --major <N>", "仅列出大版本 N 的全部子版本 (支持 --major=<N>)"},
			{"-r, --refresh", "绕过本地 10 分钟查询缓存, 强制直查上游"},
			{"-j, --json", "以机器可读 JSON 输出"},
		},
		Examples: []ExampleDef{
			{"jvm available", "查看 Temurin 可安装大版本与 LTS 标记"},
			{"jvm available corretto -a", "查看 Corretto 全部分组子版本"},
			{"jvm available --major 21 -r", "强制刷新并列出 Temurin 21 全部子版本"},
		},
	},
	{
		Name:    "outdated",
		Args:    "[--json]",
		Summary: "检查已安装版本是否有新 patch 可升级",
		UsageLines: []string{
			"jvm outdated [--json]",
		},
		Options: []OptionDef{
			{"-j, --json", "以机器可读 JSON 输出"},
		},
		Examples: []ExampleDef{
			{"jvm outdated", "检查各已装版本组是否有新 patch"},
			{"jvm outdated --json", "以 JSON 输出检查结果"},
		},
	},
	{
		Name:    "update",
		Args:    "<[distro@]大版本>",
		Summary: "升级该大版本到最新 patch (--all 升级全部, -y 跳过确认)",
		UsageLines: []string{
			"jvm update <[distro@]大版本> [-y]",
			"jvm update --all [-y]",
		},
		Options: []OptionDef{
			{"-a, --all", "批量升级全部落后大版本组 (与版本号互斥)"},
			{"-y, --yes", "跳过升级确认提示"},
		},
		Examples: []ExampleDef{
			{"jvm update 21", "将 Temurin 21 升级到最新 patch"},
			{"jvm update corretto@17 -y", "免确认升级 Corretto 17"},
			{"jvm update --all -y", "批量升级全部落后版本组"},
		},
	},
	{
		Name:    "uninstall",
		Aliases: []string{"rm", "remove"},
		Args:    "<[distro@]版本>",
		Summary: "卸载指定版本 (--all 卸载整个大版本组, -y 跳过确认)",
		UsageLines: []string{
			"jvm uninstall <[distro@]版本号> [-a] [-y]",
		},
		Options: []OptionDef{
			{"-a, --all", "卸载整个大版本组 (仅接受大版本号)"},
			{"-y, --yes", "跳过删除确认 (对应缓存 zip 默认保留)"},
		},
		Examples: []ExampleDef{
			{"jvm uninstall 21.0.5+11", "卸载指定版本"},
			{"jvm uninstall temurin@21 --all -y", "免确认批量卸载 Temurin 21 全部版本"},
		},
	},
	{
		Name:    "current",
		Args:    "[--short]",
		Summary: "显示当前正在使用的版本",
		UsageLines: []string{
			"jvm current [--short]",
		},
		Options: []OptionDef{
			{"-s, --short", "仅打印单行版本标识 (如 temurin-21.0.8+7), 不启动 java.exe"},
		},
		Examples: []ExampleDef{
			{"jvm current", "显示当前版本并执行 java -version 验证"},
			{"jvm current --short", "快速打印当前版本名 (供脚本/提示符引用)"},
		},
	},
	{
		Name:    "home",
		Args:    "[版本]",
		Summary: "打印当前或指定版本的 JAVA_HOME 路径 (供脚本/IDE 引用)",
		UsageLines: []string{
			"jvm home",
			"jvm home <[distro@]版本>",
		},
		Examples: []ExampleDef{
			{"jvm home", "打印当前 JAVA_HOME 路径 (~/.jvm/current)"},
			{"jvm home 17", "打印已安装 JDK 17 的真实安装目录 (不动全局版本)"},
		},
	},
	{
		Name:    "exec",
		Args:    "<版本> -- <命令>",
		Summary: "用指定版本执行命令, 不动全局 (例如: jvm exec 17 -- mvn test)",
		UsageLines: []string{
			"jvm exec [<[distro@]版本>] -- <命令> [参数...]",
		},
		Notes: []string{
			"只在子进程环境注入 JAVA_HOME/PATH, 不改全局; 无版本号时依次读 .jvmrc > 会话级覆盖 > 当前版本",
		},
		Examples: []ExampleDef{
			{"jvm exec 17 -- mvn test", "用 JDK 17 跑测试 (不动全局版本)"},
			{"jvm exec corretto@21 -- java -version", "用 Corretto 21 执行命令"},
			{"jvm exec -- mvn -version", "按 .jvmrc 或当前版本执行"},
		},
	},
	{
		Name:    "doctor",
		Args:    "[--fix] [--strict] [--json]",
		Summary: "诊断环境配置 (--fix 自动修复可修项)",
		UsageLines: []string{
			"jvm doctor [--fix [-y]] [--strict] [--json]",
		},
		Options: []OptionDef{
			{"-f, --fix", "自动修复可修的环境与残留问题 (与 --json 互斥)"},
			{"-y, --yes", "配合 --fix 跳过逐条删除确认"},
			{"--strict", "存在未通过检查项时以退出码 1 结束 (配合 --fix 时先修复再复检)"},
			{"-j, --json", "以机器可读 JSON 输出诊断报告 (与 --fix 互斥)"},
		},
		Examples: []ExampleDef{
			{"jvm doctor", "执行 14 项环境诊断"},
			{"jvm doctor --fix -y", "自动修复可修项并清理残留"},
			{"jvm doctor --strict", "存在异常时返回非零退出码 (CI 门禁)"},
			{"jvm doctor --json", "输出 JSON 诊断报告"},
		},
	},
	{
		Name:    "init",
		Args:    "<shell>",
		Summary: "打印/安装 shell 集成脚本 (通常自动完成)",
		UsageLines: []string{
			"jvm init <powershell|bash> [--install]",
		},
		Options: []OptionDef{
			{"-i, --install", "自动写入对应的 shell profile"},
		},
		Examples: []ExampleDef{
			{"jvm init powershell", "打印 PowerShell 集成脚本"},
			{"jvm init powershell --install", "自动写入 $PROFILE"},
			{"jvm init bash --install", "自动写入 ~/.bashrc"},
		},
	},
	{
		Name:    "completion",
		Args:    "<shell>",
		Summary: "打印/安装 Tab 补全脚本 (通常自动完成)",
		UsageLines: []string{
			"jvm completion <powershell|bash> [--install]",
		},
		Options: []OptionDef{
			{"-i, --install", "自动写入对应的 shell profile"},
		},
		Examples: []ExampleDef{
			{"jvm completion powershell", "打印 PowerShell 补全脚本"},
			{"jvm completion powershell --install", "自动写入 $PROFILE"},
			{"jvm completion bash --install", "自动写入 ~/.bashrc"},
		},
	},
	{
		Name:    "upgrade",
		Summary: "检查并更新 jvm 自身 (通过 GitHub Release)",
		UsageLines: []string{
			"jvm upgrade",
		},
		Examples: []ExampleDef{
			{"jvm upgrade", "检查正式版发布并更新 jvm 自身"},
		},
	},
	{
		Name:     "version",
		TopFlags: []string{"-v", "--version"},
		Summary:  "显示 jvm 版本号",
		UsageLines: []string{
			"jvm version",
		},
		Options: []OptionDef{
			{"-v, --version", "顶层等价形式 (等同于 jvm version)"},
		},
		Examples: []ExampleDef{
			{"jvm version", "打印当前 jvm 版本号"},
		},
	},
	{
		Name:     "help",
		TopFlags: []string{"-h", "--help"},
		Args:     "[命令]",
		Summary:  "显示此帮助信息",
		UsageLines: []string{
			"jvm help [命令]",
		},
		Examples: []ExampleDef{
			{"jvm help", "显示顶层命令总览"},
			{"jvm help install", "查看 install 命令的详细用法"},
		},
	},
}

// Commands 返回所有已注册命令的拷贝 (防止调用方意外修改注册表)。
func Commands() []CommandDef {
	out := make([]CommandDef, len(commandRegistry))
	for i, c := range commandRegistry {
		out[i] = cloneCommandDef(c)
	}
	return out
}

func cloneCommandDef(c CommandDef) CommandDef {
	if len(c.Aliases) > 0 {
		aliases := make([]string, len(c.Aliases))
		copy(aliases, c.Aliases)
		c.Aliases = aliases
	}
	if len(c.TopFlags) > 0 {
		flags := make([]string, len(c.TopFlags))
		copy(flags, c.TopFlags)
		c.TopFlags = flags
	}
	if len(c.UsageLines) > 0 {
		lines := make([]string, len(c.UsageLines))
		copy(lines, c.UsageLines)
		c.UsageLines = lines
	}
	if len(c.Options) > 0 {
		opts := make([]OptionDef, len(c.Options))
		copy(opts, c.Options)
		c.Options = opts
	}
	if len(c.Notes) > 0 {
		notes := make([]string, len(c.Notes))
		copy(notes, c.Notes)
		c.Notes = notes
	}
	if len(c.Examples) > 0 {
		exs := make([]ExampleDef, len(c.Examples))
		copy(exs, c.Examples)
		c.Examples = exs
	}
	return c
}

// LookupCommand 按命令名、别名或顶层 flag 精确查找命令定义。
func LookupCommand(input string) (CommandDef, bool) {
	for _, c := range commandRegistry {
		if c.Name == input {
			return cloneCommandDef(c), true
		}
		for _, a := range c.Aliases {
			if a == input {
				return cloneCommandDef(c), true
			}
		}
		for _, f := range c.TopFlags {
			if f == input {
				return cloneCommandDef(c), true
			}
		}
	}
	return CommandDef{}, false
}

// AllCommandTokens 按注册顺序返回供 Tab 补全使用的全部命令名与别名 (不含顶层 flag)。
func AllCommandTokens() []string {
	var out []string
	for _, c := range commandRegistry {
		if c.Hidden {
			continue
		}
		out = append(out, c.Name)
		out = append(out, c.Aliases...)
	}
	return out
}

// HelpKind 表示命令行参数在路由分发前的帮助判定结果。
type HelpKind int

const (
	HelpNone HelpKind = iota
	HelpTop
	HelpCommand
	HelpUnknown
)

// HelpDecision 封装早期帮助拦截结果 (用于保证 -h/--help 与 help 零网络、零副作用)。
type HelpDecision struct {
	Kind       HelpKind
	Command    CommandDef
	RawCommand string
}

// HasHelpFlag 报告 args 中是否在 "--" 分隔符之前出现 -h 或 --help。
// "--" 之后的参数属于子进程命令 (如 jvm exec 17 -- java --help), 绝不拦截。
func HasHelpFlag(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

// DecideHelp 根据 os.Args[1:] 在命令分发、自举和更新检查前判断是否属于帮助或未知命令请求。
func DecideHelp(rawArgs []string) HelpDecision {
	if len(rawArgs) == 0 {
		return HelpDecision{Kind: HelpTop}
	}
	first := rawArgs[0]
	rest := rawArgs[1:]

	def, ok := LookupCommand(first)
	if ok && def.Name == "help" {
		if len(rest) == 0 {
			return HelpDecision{Kind: HelpTop}
		}
		if strings.HasPrefix(rest[0], "-") {
			if HasHelpFlag(rest) {
				return HelpDecision{Kind: HelpCommand, Command: def}
			}
			return HelpDecision{Kind: HelpTop}
		}
		target, tok := LookupCommand(rest[0])
		if !tok {
			return HelpDecision{Kind: HelpUnknown, RawCommand: rest[0]}
		}
		return HelpDecision{Kind: HelpCommand, Command: target}
	}

	if HasHelpFlag(rest) {
		if !ok {
			return HelpDecision{Kind: HelpUnknown, RawCommand: first}
		}
		return HelpDecision{Kind: HelpCommand, Command: def}
	}

	return HelpDecision{Kind: HelpNone}
}

// FormatCommandHelp 生成单个子命令的完整帮助文本 (供 stdout 输出, 末尾含换行)。
func FormatCommandHelp(c CommandDef) string {
	var b strings.Builder
	b.WriteString("jvm ")
	b.WriteString(c.Name)
	b.WriteString(" - ")
	b.WriteString(c.Summary)
	if len(c.Aliases) > 0 {
		b.WriteString(" (别名: ")
		b.WriteString(strings.Join(c.Aliases, ", "))
		b.WriteByte(')')
	}
	b.WriteString("\n\n用法:\n")
	lines := c.UsageLines
	if len(lines) == 0 {
		lines = []string{"jvm " + c.Name}
	}
	for _, line := range lines {
		b.WriteString("  ")
		b.WriteString(line)
		b.WriteByte('\n')
	}

	opts := make([]OptionDef, 0, len(c.Options)+1)
	opts = append(opts, c.Options...)
	opts = append(opts, OptionDef{Flags: "-h, --help", Desc: "显示此命令帮助"})
	maxOptW := 0
	for _, o := range opts {
		if w := RuneWidth(o.Flags); w > maxOptW {
			maxOptW = w
		}
	}
	b.WriteString("\n选项:\n")
	for _, o := range opts {
		b.WriteString("  ")
		b.WriteString(PadRight(o.Flags, maxOptW+2))
		b.WriteString(o.Desc)
		b.WriteByte('\n')
	}

	if len(c.Notes) > 0 {
		b.WriteString("\n说明:\n")
		for _, n := range c.Notes {
			b.WriteString("  ")
			b.WriteString(n)
			b.WriteByte('\n')
		}
	}

	if len(c.Examples) > 0 {
		maxCmdW := 0
		for _, ex := range c.Examples {
			if w := RuneWidth(ex.Cmd); w > maxCmdW {
				maxCmdW = w
			}
		}
		b.WriteString("\n示例:\n")
		for _, ex := range c.Examples {
			b.WriteString("  ")
			b.WriteString(PadRight(ex.Cmd, maxCmdW+2))
			b.WriteString("# ")
			b.WriteString(ex.Desc)
			b.WriteByte('\n')
		}
	}

	b.WriteString("\n完整文档见 docs/commands.zh-CN.md\n")
	return b.String()
}

// CommandUsageError 从同一命令表派生缺参/用法错误提示 (消除各命令分支手写重复用法)。
func CommandUsageError(name string) string {
	def, ok := LookupCommand(name)
	if !ok {
		return ""
	}
	var b strings.Builder
	lines := def.UsageLines
	if len(lines) == 0 {
		lines = []string{"jvm " + def.Name}
	}
	b.WriteString("用法: ")
	b.WriteString(lines[0])
	for _, line := range lines[1:] {
		b.WriteString("\n  或: ")
		b.WriteString(line)
	}
	for _, ex := range def.Examples {
		b.WriteString("\n  示例: ")
		b.WriteString(ex.Cmd)
		if ex.Desc != "" {
			b.WriteString("  (")
			b.WriteString(ex.Desc)
			b.WriteByte(')')
		}
	}
	b.WriteString("\n运行 jvm ")
	b.WriteString(def.Name)
	b.WriteString(" --help 查看详细说明")
	return b.String()
}

// SuggestCommand 对未知命令输入给出最接近的权威命令名, 无合理近似时返回空串。
//
// 规则: 唯一前缀匹配 (按权威命令去重) 优先于编辑距离; 否则对所有命令名与别名计算
// Damerau-Levenshtein 编辑距离 (阈值 <= 2; 要求输入至少 2 个字符, dist < maxLen,
// 且 dist == 2 时较短串至少 3 个字符, 防止 "i" / "x" 等极短串误撞), 平手取命令表靠前者。
func SuggestCommand(input string) string {
	in := strings.ToLower(strings.TrimSpace(input))
	if in == "" {
		return ""
	}
	inLen := len([]rune(in))

	bestDist1 := ""
	bestDist2 := ""
	var prefixCmd string
	prefixCount := 0

	for _, c := range commandRegistry {
		tokens := make([]string, 0, 1+len(c.Aliases))
		tokens = append(tokens, c.Name)
		tokens = append(tokens, c.Aliases...)

		matchedPrefix := false
		for _, tok := range tokens {
			if strings.HasPrefix(tok, in) {
				matchedPrefix = true
			}
			if inLen < 2 {
				continue
			}
			tl := len([]rune(tok))
			maxLen, minLen := inLen, tl
			if tl > maxLen {
				maxLen = tl
				minLen = inLen
			}
			dist := damerauLevenshtein(in, tok)
			if dist >= maxLen {
				continue
			}
			if dist <= 1 && bestDist1 == "" {
				bestDist1 = c.Name
			} else if dist == 2 && minLen >= 3 && bestDist2 == "" {
				bestDist2 = c.Name
			}
		}
		if matchedPrefix {
			prefixCmd = c.Name
			prefixCount++
		}
	}

	if prefixCount == 1 {
		return prefixCmd
	}
	if bestDist1 != "" {
		return bestDist1
	}
	return bestDist2
}

// FormatUnknownCommand 生成未知命令的精简 stderr 报错与 did-you-mean 提示。
func FormatUnknownCommand(input string) string {
	var b strings.Builder
	b.WriteString("未知命令: ")
	b.WriteString(input)
	if suggestion := SuggestCommand(input); suggestion != "" {
		b.WriteString("\n你是不是想: jvm ")
		b.WriteString(suggestion)
	}
	b.WriteString("\n运行 jvm help 查看全部命令")
	return b.String()
}

// damerauLevenshtein 计算两串的完全 Damerau-Levenshtein 编辑距离
// (替换/插入/删除/相邻换位代价均为 1), 按 rune 切分以安全处理非 ASCII 输入。
func damerauLevenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}

	maxDist := la + lb
	cols := lb + 2
	d := make([]int, (la+2)*cols)
	at := func(i, j int) int { return i*cols + j }

	d[at(0, 0)] = maxDist
	for i := 0; i <= la; i++ {
		d[at(i+1, 0)] = maxDist
		d[at(i+1, 1)] = i
	}
	for j := 0; j <= lb; j++ {
		d[at(0, j+1)] = maxDist
		d[at(1, j+1)] = j
	}

	da := make(map[rune]int, la)
	for i := 1; i <= la; i++ {
		db := 0
		for j := 1; j <= lb; j++ {
			k := da[rb[j-1]]
			l := db
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
				db = j
			}
			sub := d[at(i, j)] + cost
			ins := d[at(i+1, j)] + 1
			del := d[at(i, j+1)] + 1
			trans := d[at(k, l)] + (i - k - 1) + 1 + (j - l - 1)

			best := sub
			if ins < best {
				best = ins
			}
			if del < best {
				best = del
			}
			if trans < best {
				best = trans
			}
			d[at(i+1, j+1)] = best
		}
		da[ra[i-1]] = i
	}
	return d[at(la+1, lb+1)]
}
