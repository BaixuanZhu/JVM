// Command jvm 是 Windows 上的 Java 版本管理器 (类似 nvm-windows / jabba)。
// 支持 Temurin / Corretto / Microsoft / Zulu / Liberica / GraalVM / Dragonwell / Kona / Semeru 等发行版。
//
// 用法:
//
//	jvm install 21
//	jvm use 21
//	jvm list
//
// 本文件只做命令路由; 各命令实现在 cmd 包, 基础设施在 internal/ 各包。
package main

import (
	"fmt"
	"os"
	"strings"

	"jvm/cmd"
	"jvm/internal/app"
	"jvm/internal/config"
	"jvm/internal/doctor"
	"jvm/internal/env"
	"jvm/internal/junction"
	"jvm/internal/paths"
	"jvm/internal/provider"
	_ "jvm/internal/provider/foojay" // 注册 10 张 profile 的适配器 (init 副作用): 唯一的下载源实现
	"jvm/internal/shell"
	"jvm/internal/updatecheck"
	"jvm/internal/upgrade"
)

func main() {
	// 帮助请求 (-h/--help/help/无参) 在加载配置、自举与更新检查之前直接处理,
	// 保证零网络请求、不读本地状态、不触发任何环境副作用。
	if handleHelpDecision(app.DecideHelp(os.Args[1:])) {
		return
	}

	// 加载用户配置 (~/.jvm/config.toml 或环境变量), 把目标架构/镜像分发给
	// 所有实现了 provider.Configurable 的适配器 (temurin/corretto/microsoft/zulu/liberica/graalvm/dragonwell/kona/semeru)。
	// 必须在任何网络请求前完成, 故置于自举链路最前面。
	cfg := config.Load()
	provider.ConfigureAll(cfg.Arch, cfg.Mirror)

	// install_dir 配置把数据面 (versions/) 重定向到其他盘。必须先于所有读
	// paths.VersionsDir 的启动逻辑 (MigrateLegacyDirs 等) 与命令执行。
	if cfg.InstallDir != "" {
		if err := paths.SetInstallDir(cfg.InstallDir); err != nil {
			fmt.Fprintf(os.Stderr, "install_dir 配置无效, 使用默认目录: %v\n", err)
		}
	}

	// 静默自举: 把 jvm 自身目录加入 PATH + 安装 shell 集成 (首次运行, 幂等)
	// 这样用户无需任何手动配置, 重开终端后 jvm use 即在当前终端即时生效。
	// 跳过场景 (见 app.BootstrapEnabled): 开发构建 (make build/run 注入 off)、
	// JVM_NO_BOOTSTRAP 非空、自身位于易失目录 (系统 Temp / GOTMPDIR / GOCACHE /
	// go 构建缓存, 含 go env -w 持久化配置)。
	if app.BootstrapEnabled() {
		env.EnsureUserPath()
		shell.EnsureIntegration()
	}
	// 把旧版 jvm 遗留的版本目录迁移到新的纯 semver 命名 (幂等, 首次升级时触发)
	if err := junction.MigrateLegacyDirs(); err != nil {
		fmt.Fprintf(os.Stderr, "版本目录迁移失败: %v\n", err)
	}
	// 清理上次 upgrade 残留的 .bak (旧进程占用时删不掉, 下次启动再清)
	upgrade.CleanupStaleBak()
	// 静默检查 jvm 新版本 (24h 节流, 有新版才提示, 失败永不阻断);
	// 配置关闭、stderr 非交互终端、或高频/轻量命令直接跳过 (不读写时间戳文件也不触网)
	if shouldRunUpdateCheck(cfg, os.Args[1:], stderrIsTerminal()) {
		updatecheck.Run()
	}

	if len(os.Args) < 2 {
		usage()
		os.Exit(0)
	}

	command := os.Args[1]
	args := os.Args[2:]

	def, ok := app.LookupCommand(command)
	if !ok {
		fmt.Fprintln(os.Stderr, app.FormatUnknownCommand(command))
		os.Exit(1)
	}
	handler := commandHandlers()[def.Name]
	if handler == nil {
		// 正常情况下由 TestCommandTableDrift 保证命令表与路由表 1:1 对齐
		app.Fail(fmt.Sprintf("内部错误: 命令 %s 未绑定处理函数", def.Name))
	}
	handler(args, cfg)
}

// handleHelpDecision 执行帮助拦截决定; 返回 true 表示已处理并输出, main 应直接结束。
func handleHelpDecision(d app.HelpDecision) bool {
	switch d.Kind {
	case app.HelpTop:
		usage()
		return true
	case app.HelpCommand:
		fmt.Print(app.FormatCommandHelp(d.Command))
		return true
	case app.HelpUnknown:
		fmt.Fprintln(os.Stderr, app.FormatUnknownCommand(d.RawCommand))
		os.Exit(1)
		return true
	default:
		return false
	}
}

type commandHandler func(args []string, cfg config.Config)

// commandHandlers 返回权威命令名到执行函数的映射 (与 app.Commands() 一一对应)。
func commandHandlers() map[string]commandHandler {
	return map[string]commandHandler{
		"install": func(args []string, _ config.Config) {
			if len(args) < 1 {
				app.Fail(app.CommandUsageError("install"))
			}
			cmd.Install(args)
		},
		"use": func(args []string, cfg config.Config) {
			arg, auto, session, reset, err := parseUseArgs(args)
			if err != nil {
				app.Fail(err.Error())
			}
			// --auto 由 shell 集成钩子调用 (cd 进/离开 .jvmrc 目录时), 用户不直接敲
			if auto {
				cmd.UseAuto(cfg.AutoSwitch)
				return
			}
			if reset {
				cmd.UseReset()
				return
			}
			if session {
				cmd.UseSession(arg)
				return
			}
			cmd.Use(arg)
		},
		"pin": func(args []string, _ config.Config) {
			arg := ""
			if len(args) >= 1 {
				arg = args[0]
			}
			cmd.Pin(arg)
		},
		"list": func(args []string, _ config.Config) {
			cmd.List(args)
		},
		"cache": func(args []string, _ config.Config) {
			cmd.Cache(args)
		},
		"available": func(args []string, _ config.Config) {
			opts, err := cmd.ParseAvailableArgs(args)
			if err != nil {
				app.Fail(err.Error())
			}
			cmd.Available(opts)
		},
		"outdated": func(args []string, _ config.Config) {
			cmd.Outdated(args)
		},
		"update": func(args []string, _ config.Config) {
			cmd.Update(args)
		},
		"uninstall": func(args []string, _ config.Config) {
			cmd.Uninstall(args)
		},
		"current": func(args []string, _ config.Config) {
			cmd.Current(args)
		},
		"home": func(args []string, _ config.Config) {
			cmd.Home(args)
		},
		"exec": func(args []string, _ config.Config) {
			cmd.Exec(args)
		},
		"doctor": func(args []string, cfg config.Config) {
			opts, err := parseDoctorArgs(args)
			if err != nil {
				app.Fail(err.Error())
			}
			opts.InstallDir = cfg.InstallDir
			doctor.Run(opts)
		},
		"init": func(args []string, _ config.Config) {
			shell.InitDispatch(args)
		},
		"completion": func(args []string, _ config.Config) {
			shell.InitCompletionDispatch(args)
		},
		"upgrade": func([]string, config.Config) {
			upgrade.Run()
		},
		"version": func([]string, config.Config) {
			fmt.Println("jvm", app.Version)
		},
		"help": func([]string, config.Config) {
			usage()
		},
	}
}

// stderrIsTerminal 判断 stderr 是否连到交互终端 (非终端如管道/文件/CI 重定向跳过更新检查);
// 提取成可替换函数变量以支持子进程 CLI 测试模拟交互终端 stderr。
var stderrIsTerminal = func() bool {
	fi, err := os.Stderr.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

// shouldRunUpdateCheck 判断是否应执行启动更新检查: 配置开关 / 终端检测 / 高频轻量命令跳过清单。
func shouldRunUpdateCheck(cfg config.Config, rawArgs []string, stderrTTY bool) bool {
	if !cfg.UpdateCheck || !stderrTTY || len(rawArgs) == 0 {
		return false
	}
	def, ok := app.LookupCommand(rawArgs[0])
	if !ok {
		return false
	}
	switch def.Name {
	case "version", "help", "home", "exec", "init", "completion":
		return false
	case "use":
		for _, a := range rawArgs[1:] {
			if a == "--auto" {
				return false
			}
		}
	}
	return true
}

// parseDoctorArgs 解析 jvm doctor 命令行标志并校验 --fix 与 --json 互斥。
func parseDoctorArgs(args []string) (doctor.Options, error) {
	var opts doctor.Options
	for _, a := range args {
		switch a {
		case "--fix", "-f":
			opts.Fix = true
		case "-y", "--yes":
			opts.AssumeYes = true
		case "--json", "-j":
			opts.JSON = true
		case "--strict":
			opts.Strict = true
		default:
			return doctor.Options{}, fmt.Errorf("%s", app.CommandUsageError("doctor"))
		}
	}
	if opts.Fix && opts.JSON {
		return doctor.Options{}, fmt.Errorf("--fix 与 --json 不能同时使用 (--fix 是修复动作, --json 是只读报告)")
	}
	return opts, nil
}

// parseUseArgs 解析 jvm use 的标志与版本参数: 支持 --auto / --session / --reset,
// 拒绝三者互斥组合及未知选项。
func parseUseArgs(args []string) (arg string, auto, session, reset bool, err error) {
	for _, a := range args {
		switch a {
		case "--auto":
			auto = true
		case "--session":
			session = true
		case "--reset":
			reset = true
		default:
			if strings.HasPrefix(a, "-") {
				return "", false, false, false, fmt.Errorf("%s", app.CommandUsageError("use"))
			}
			if arg != "" {
				return "", false, false, false, fmt.Errorf("%s", app.CommandUsageError("use"))
			}
			arg = a
		}
	}
	flags := 0
	for _, b := range []bool{auto, session, reset} {
		if b {
			flags++
		}
	}
	if flags > 1 {
		return "", false, false, false, fmt.Errorf("--auto / --session / --reset 不能同时使用")
	}
	if auto && arg != "" {
		return "", false, false, false, fmt.Errorf("%s", app.CommandUsageError("use"))
	}
	if reset && arg != "" {
		return "", false, false, false, fmt.Errorf("--reset 不接受版本号参数 (直接运行 jvm use --reset)")
	}
	return arg, auto, session, reset, nil
}

// usage 打印帮助信息
func usage() {
	fmt.Print(usageText())
}

// usageText 根据权威命令表 app.Commands() 派生顶层帮助文本, 避免与路由/补全漂移。
func usageText() string {
	cmds := app.Commands()
	labels := make([]string, len(cmds))
	maxW := 0
	for i, c := range cmds {
		if c.Hidden {
			continue
		}
		label := c.Name
		if len(c.Aliases) > 0 {
			label += ", " + strings.Join(c.Aliases, ", ")
		}
		if c.Args != "" {
			label += " " + c.Args
		}
		labels[i] = label
		if w := app.RuneWidth(label); w > maxW {
			maxW = w
		}
	}

	var b strings.Builder
	b.WriteString("jvm - Windows 上的 Java 版本管理器\n\n用法:\n  jvm <命令> [参数]\n\n命令:\n")
	for i, c := range cmds {
		if c.Hidden {
			continue
		}
		b.WriteString("  ")
		b.WriteString(app.PadRight(labels[i], maxW+2))
		b.WriteString(c.Summary)
		b.WriteByte('\n')
	}
	b.WriteString("\n示例:\n" +
		"  jvm install 21              # 安装 temurin JDK 21 最新版\n" +
		"  jvm use 21                  # 切换到 21\n" +
		"  jvm install corretto@21     # 安装 corretto JDK 21\n" +
		"  jvm install microsoft@21    # 安装 microsoft JDK 21\n" +
		"  jvm available corretto      # 查看 corretto 可安装版本\n" +
		"  jvm list --json             # 机器可读输出 (list/available/outdated/doctor 通用)\n" +
		"  jvm pin corretto@21         # 固定此目录用 corretto 21 (写入 .jvmrc)\n" +
		"  jvm use                     # 无参时读 .jvmrc 切换版本\n")
	return b.String()
}
