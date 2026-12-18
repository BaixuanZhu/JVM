package app

import "strings"

// CommandDef 定义单个 CLI 子命令的权威元数据 (路由、帮助、补全、错误建议共用单一出处)。
type CommandDef struct {
	Name     string   // 权威命令名 (如 "install")
	Aliases  []string // 命令别名 (如 "ls"、"rm"、"remove")
	TopFlags []string // 顶层 flag 别名 (如 version 的 "-v"/"--version"、help 的 "-h"/"--help")
	Args     string   // 顶层帮助中的参数占位符 (如 "<[distro@]版本>")
	Summary  string   // 顶层帮助中的一行摘要
	Hidden   bool     // 是否在顶层帮助列表中隐藏
}

// commandRegistry 是全部子命令的唯一权威注册表; 顺序即顶层帮助与补全的展示顺序,
// 平手建议也优先取靠前者。
var commandRegistry = []CommandDef{
	{
		Name:    "install",
		Args:    "<[distro@]版本>",
		Summary: "安装 JDK (大版本号取最新; 也可指定本地 zip 离线安装)",
	},
	{
		Name:    "use",
		Args:    "<[distro@]版本>",
		Summary: "切换到指定版本 (无参读 .jvmrc)",
	},
	{
		Name:    "pin",
		Args:    "[版本]",
		Summary: "固定当前目录的 JDK 版本到 .jvmrc (无参用当前版本)",
	},
	{
		Name:    "list",
		Aliases: []string{"ls"},
		Args:    "[--json]",
		Summary: "列出本地已安装的版本",
	},
	{
		Name:    "cache",
		Args:    "[clean]",
		Summary: "查看/清理下载缓存 (clean --older-than <Nd> 只清 N 天前的)",
	},
	{
		Name:    "available",
		Args:    "[distro] [...]",
		Summary: "列出可安装版本 (-a 全部子版本, --major <N> 指定大版本, -r 刷新)",
	},
	{
		Name:    "outdated",
		Args:    "[--json]",
		Summary: "检查已安装版本是否有新 patch 可升级",
	},
	{
		Name:    "update",
		Args:    "<[distro@]大版本>",
		Summary: "升级该大版本到最新 patch (--all 升级全部, -y 跳过确认)",
	},
	{
		Name:    "uninstall",
		Aliases: []string{"rm", "remove"},
		Args:    "<[distro@]版本>",
		Summary: "卸载指定版本 (--all 卸载整个大版本组, -y 跳过确认)",
	},
	{
		Name:    "current",
		Summary: "显示当前正在使用的版本",
	},
	{
		Name:    "home",
		Summary: "打印当前 JAVA_HOME 路径 (供脚本/IDE 引用)",
	},
	{
		Name:    "exec",
		Args:    "<版本> -- <命令>",
		Summary: "用指定版本执行命令, 不动全局 (例如: jvm exec 17 -- mvn test)",
	},
	{
		Name:    "doctor",
		Args:    "[--fix] [--json]",
		Summary: "诊断环境配置 (--fix 自动修复可修项)",
	},
	{
		Name:    "init",
		Args:    "<shell>",
		Summary: "打印/安装 shell 集成脚本 (通常自动完成)",
	},
	{
		Name:    "completion",
		Args:    "<shell>",
		Summary: "打印/安装 Tab 补全脚本 (通常自动完成)",
	},
	{
		Name:    "upgrade",
		Summary: "检查并更新 jvm 自身 (通过 GitHub Release)",
	},
	{
		Name:     "version",
		TopFlags: []string{"-v", "--version"},
		Summary:  "显示 jvm 版本号",
	},
	{
		Name:     "help",
		TopFlags: []string{"-h", "--help"},
		Summary:  "显示此帮助信息",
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
