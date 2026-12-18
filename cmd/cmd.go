// Package cmd 实现各子命令的业务逻辑 (install/use/list/available/uninstall/current)。
//
// 这是命令编排层: 解析参数, 调用 paths/provider/jdk/junction/env 完成具体工作,
// 输出结果给用户。不含命令路由 (路由在 main 包)。
package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"jvm/internal/app"
	"jvm/internal/env"
	"jvm/internal/jdk"
	"jvm/internal/junction"
	"jvm/internal/paths"
	"jvm/internal/pinrc"
	"jvm/internal/provider"
)

// Install 处理 jvm install 的两种形态:
//
//	jvm install <[distro@]版本> [--use]           远程下载安装
//	jvm install <[distro@]版本> <zip文件> [--use]  从本地 zip 安装 (内网/手动下载场景)
//
// 传 -u / --use 时在安装 (或命中已装版本) 成功后立即切换为全局版本。
func Install(args []string) {
	versionArg, zipPath, useAfter, err := parseInstallArgs(args)
	if err != nil {
		app.Fail(err.Error())
	}
	runInstall(versionArg, zipPath, useAfter, installRemote, installFromZip, Use)
}

// parseInstallArgs 解析 jvm install 参数: 提取位置参数 (<版本> [zip路径]) 与 -u / --use。
func parseInstallArgs(args []string) (versionArg, zipPath string, useAfter bool, err error) {
	var pos []string
	for _, a := range args {
		switch a {
		case "--use", "-u":
			useAfter = true
		default:
			if strings.HasPrefix(a, "-") {
				return "", "", false, errors.New(app.CommandUsageError("install"))
			}
			pos = append(pos, a)
		}
	}
	switch len(pos) {
	case 1:
		return pos[0], "", useAfter, nil
	case 2:
		return pos[0], pos[1], useAfter, nil
	default:
		return "", "", false, errors.New(app.CommandUsageError("install"))
	}
}

func runInstall(
	versionArg, zipPath string,
	useAfter bool,
	remoteFn func(string) (string, error),
	localFn func(string, string) (string, error),
	useFn func(string),
) {
	var switchSpec string
	var err error
	if zipPath == "" {
		switchSpec, err = remoteFn(versionArg)
	} else {
		switchSpec, err = localFn(versionArg, zipPath)
	}
	if err != nil {
		app.Fail(err.Error())
	}
	if useAfter && switchSpec != "" {
		fmt.Println()
		useFn(switchSpec)
	}
}

// installRemote 走 provider 查询 + 下载的常规安装链路, 返回完整精确 spec (<distro>@<version>)。
// 支持纯大版本、完整版本、点分数字前缀与 lts/latest 关键字。
func installRemote(arg string) (string, error) {
	p, asset, echo, err := resolveRemoteInstall(arg)
	if err != nil {
		return "", err
	}
	if echo != "" {
		fmt.Println(echo)
	}
	if err := jdk.Install(asset, p.Name()); err != nil {
		return "", err
	}
	return p.Name() + "@" + asset.ReleaseName, nil
}

// resolveRemoteInstall 完成 install 的输入解析、关键字替换 (经 available-cache.json 复用
// 大版本列表)、provider.Resolve 与前缀/关键字命中回显生成。拆出便于 fake provider 单测。
func resolveRemoteInstall(arg string) (provider.Provider, *app.Asset, string, error) {
	spec, err := app.ParseVersionSpec(arg)
	if err != nil {
		return nil, nil, "", err
	}
	p, err := provider.Get(spec.Distro)
	if err != nil {
		return nil, nil, "", err
	}

	origVersion := strings.TrimSpace(spec.Version)
	kw, isKW := isInstallKeyword(origVersion)
	fmt.Printf("正在查询 %s %s ...\n", p.DisplayName(), origVersion)

	if isKW {
		if p.Name() == "temurin-ea" {
			return nil, nil, "", fmt.Errorf("%s 是早期访问预览版 (非 GA/LTS), 不支持 %s 关键字, 请指定具体大版本号 (例如 jvm available %s)",
				p.DisplayName(), kw, p.Name())
		}
		releases, err := availableReleases(p, true)
		if err != nil {
			return nil, nil, "", fmt.Errorf("查询可用版本失败: %w", err)
		}
		major, err := pickKeyword(p.Name(), kw, releases)
		if err != nil {
			return nil, nil, "", err
		}
		spec.Version = itoa(major)
	}

	asset, err := p.Resolve(spec)
	if err != nil {
		return nil, nil, "", err
	}
	echo := ""
	if (isKW || app.IsDottedPrefix(origVersion)) && origVersion != asset.ReleaseName {
		echo = fmt.Sprintf("%s → %s（%s）", origVersion, asset.ReleaseName, p.Name())
	}
	return p, asset, echo, nil
}

// pickKeyword 从大版本清单中为 "lts" / "latest" 选出目标大版本号 (取最大者, 不假定输入顺序)。
// 纯函数, 便于表驱动测试。
func pickKeyword(distro, kw string, releases []app.Release) (int, error) {
	if len(releases) == 0 {
		return 0, fmt.Errorf("没有查询到 %s 的可用版本", distro)
	}
	best := 0
	for _, r := range releases {
		if kw == "lts" && !r.LTS {
			continue
		}
		if r.Major > best {
			best = r.Major
		}
	}
	if best == 0 {
		return 0, fmt.Errorf("没有找到 %s 的 LTS 版本", distro)
	}
	return best, nil
}

// installFromZip 从本地 zip 安装: distro 仍须是已注册发行版 (保持目录命名与
// use/uninstall 匹配的一致性), 版本串原样用作目录名 (完整版本号, 不做解析)。
func installFromZip(versionArg, zipPath string) (string, error) {
	spec, err := app.ParseVersionSpec(versionArg)
	if err != nil {
		return "", err
	}
	if _, err := provider.Get(spec.Distro); err != nil {
		return "", err
	}
	if strings.ToLower(filepath.Ext(zipPath)) != ".zip" {
		return "", fmt.Errorf("仅支持 zip 包: %s", zipPath)
	}
	if info, err := os.Stat(zipPath); err != nil || info.IsDir() {
		return "", fmt.Errorf("zip 文件不存在: %s", zipPath)
	}
	if err := jdk.InstallLocal(zipPath, spec); err != nil {
		return "", err
	}
	return spec.Distro + "@" + spec.Version, nil
}

// installCmd 拼出完整可复制的安装命令 ("jvm install <spec>"), spec 为完整的
// [distro@]版本 串, 原样回显。use/exec/auto/pin 四处的安装引导共用本函数
// (各处文案措辞不同, 但命令拼装单一出处, 见 installHint)。
func installCmd(spec string) string {
	return "jvm install " + spec
}

// installHint 返回版本未装错误的统一安装提示行: 换行 + 两空格缩进 +
// "先安装: " 前缀的完整安装命令, 追加在错误原因之后。use/exec 共用,
// 格式与 exec 既有提示一字不差。
func installHint(distro, version string) string {
	return "\n  先安装: " + installCmd(distro+"@"+version)
}

// resolveUseTarget 解析 use / home<版本> 共用的目标目录: arg 为空时读取版本固定文件
// (.jvmrc 及兼容格式, 见 rc.go), 解析出版本目录名与统一展示名 ({distro}-{version})。
func resolveUseTarget(arg string) (dir, display string, err error) {
	if err := paths.EnsureDirs(); err != nil {
		return "", "", err
	}

	loose := false
	if arg == "" {
		arg, loose = versionFromPinrc()
	}

	spec, err := app.ParseVersionSpec(arg)
	if err != nil {
		return "", "", err
	}
	dir, failMsg := resolveUseDir(spec, loose)
	if failMsg != "" {
		return "", "", errors.New(failMsg)
	}
	return dir, junction.DisplayName(dir), nil
}

// Use 处理 jvm use <[distro@]版本号>
// 无参数时从当前目录向上查找版本固定文件 (.jvmrc, 兼容 .java-version /
// .tool-versions / .sdkmanrc, 见 internal/pinrc), 用其中指定的版本
// (显式参数优先; 外来格式走宽松版本匹配, 见 rc.go)。
// 版本未装时错误附统一的先安装提示 (与 exec 同款, 见 installHint)。
func Use(arg string) {
	dir, display, err := resolveUseTarget(arg)
	if err != nil {
		app.Fail(err.Error())
	}
	target := filepath.Join(paths.VersionsDir, dir)

	fmt.Printf("切换到 %s ...\n", display)
	if err := switchTo(target); err != nil {
		app.Fail(err.Error())
	}
	clearAutoState() // 显式切换即新的手动基线, 清掉自动切换的待恢复状态

	fmt.Printf("已切换到 %s\n", display)
	fmt.Println()
	fmt.Println("已设置:")
	fmt.Printf("   JAVA_HOME = %s\n", paths.CurrentLink)
	fmt.Printf("   PATH 中已包含 %s\n", filepath.Join(paths.CurrentLink, "bin"))
	fmt.Println()
	fmt.Println("   集成了 shell 函数的终端 (PowerShell / Git Bash):")
	fmt.Println("   java -version 现在就是新版本。")
	fmt.Println("   未集成或老终端: 新开一个窗口即可。")
}

// useSessionPlan 解析并校验 --session 切换: 须跑在 shell wrapper 内 (JVM_WRAPPED=1)
// 且显式提供版本号, 解析出统一展示名但不触碰全局 junction / 注册表 / auto 状态。
func useSessionPlan(arg, wrapped string) (string, error) {
	if wrapped != "1" {
		return "", errors.New("--session 需要 shell 集成 (PowerShell / Git Bash)；CMD 请用 jvm exec")
	}
	if strings.TrimSpace(arg) == "" {
		return "", errors.New("--session 需要指定版本号 (例如: jvm use 17 --session)")
	}
	_, display, err := resolveUseTarget(arg)
	if err != nil {
		return "", err
	}
	return display, nil
}

// UseSession 处理 jvm use <[distro@]版本号> --session: 仅在当前终端临时切换版本,
// 不改全局 current junction / 注册表 / 自动切换状态; 当前终端 JAVA_HOME / PATH
// 与 JVM_SESSION_HOME 由外层 shell wrapper 在命令成功退出后刷新。
func UseSession(arg string) {
	display, err := useSessionPlan(arg, os.Getenv("JVM_WRAPPED"))
	if err != nil {
		app.Fail(err.Error())
	}
	fmt.Printf("已在当前终端临时切换到 %s (全局版本不变)\n", display)
}

func useResetMessage(wrapped, globalTarget string) (string, error) {
	if wrapped != "1" {
		return "", errors.New("--reset 需要 shell 集成 (PowerShell / Git Bash)；会话级覆盖仅存在于集成终端内")
	}
	if globalTarget != "" {
		return fmt.Sprintf("已退出会话级切换, 恢复使用全局版本 %s", junction.DisplayName(filepath.Base(globalTarget))), nil
	}
	return "已退出会话级切换 (当前无激活的全局版本)", nil
}

// UseReset 处理 jvm use --reset: 退出当前终端的会话级覆盖, 恢复使用全局版本
// (具体清 JVM_SESSION_HOME 与恢复 JAVA_HOME / PATH 由外层 shell wrapper 完成)。
func UseReset() {
	msg, err := useResetMessage(os.Getenv("JVM_WRAPPED"), junction.ReadTarget())
	if err != nil {
		app.Fail(err.Error())
	}
	fmt.Println(msg)
}

// Pin 处理 jvm pin [版本号]: 把版本号写入当前目录的 .jvmrc。
// 无参数时用当前 current 指向的版本 (转成 distro@version 形式)。
// 只写文件, 不切换版本; 想立即生效再 jvm use。
// 有参数时按 use 同规则校验本地已装: 未装打警告不阻断写入
// (钉待装版本是合法场景, 如 CI 先 pin 后 install); 已装静默。
func Pin(arg string) {
	if arg == "" {
		// 无参: 取当前 current 版本, 转成 distro@version 形式 (必已装, 不校验)
		t := junction.ReadTarget()
		if t == "" {
			app.Fail("当前没有选中任何版本, 先 jvm use <版本号>")
		}
		distro, ver := junction.SplitDistro(filepath.Base(t))
		arg = distro + "@" + ver
	} else {
		// 有参: 先校验是合法 spec (且非 install 专用关键字), 不写脏文件
		spec, err := app.ParseVersionSpec(arg)
		if err != nil {
			app.Fail("无效的版本号: " + err.Error())
		}
		if err := rejectInstallKeyword(spec); err != nil {
			app.Fail(err.Error())
		}
		// 未装校验 (与 use 同规则: 纯大版本取组内最新 / 完整版本精确),
		// 失败只警告不阻断 —— .jvmrc 生效 (use) 前先装即可
		if _, err := junction.ResolveVersion(spec.Distro, spec.Version); err != nil {
			pinSpec := spec.Distro + "@" + spec.Version
			fmt.Printf("注意: %s 未安装, .jvmrc 生效前需先 %s\n", pinSpec, installCmd(pinSpec))
		}
	}

	cwd, err := os.Getwd()
	if err != nil {
		app.Fail("获取当前目录失败: " + err.Error())
	}
	if err := pinrc.Write(cwd, arg); err != nil {
		app.Fail("写入 .jvmrc 失败: " + err.Error())
	}
	fmt.Printf("已写入 %s\n", filepath.Join(cwd, pinrc.Filename))
	fmt.Printf("   内容: %s\n", arg)
	fmt.Println("在此目录运行 jvm use (无参数) 即切换到该版本。")
}

// switchTo 切换的核心: 删旧 junction → 建新 → 持久化 JAVA_HOME/PATH
func switchTo(targetDir string) error {
	if _, err := os.Lstat(paths.CurrentLink); err == nil {
		if err := junction.Remove(paths.CurrentLink); err != nil {
			return fmt.Errorf("无法移除旧的 current 链接: %w", err)
		}
	}
	if err := junction.Create(paths.CurrentLink, targetDir); err != nil {
		return err
	}
	if err := env.Persist("JAVA_HOME", paths.CurrentLink); err != nil {
		fmt.Fprintf(os.Stderr, "设置 JAVA_HOME 失败: %v\n", err)
	}
	if err := env.EnsureCurrentInPath(); err != nil {
		fmt.Fprintf(os.Stderr, "设置 PATH 失败: %v\n", err)
	}
	return nil
}

// parseJSONFlag 解析只接受 --json / -j 的参数 (list / outdated 这类无其他选项的
// 只读命令共用), 重复给不报错。遇到任何其他参数返回错误。纯函数, 便于表驱动测试。
func parseJSONFlag(args []string) (jsonOut bool, err error) {
	for _, a := range args {
		switch a {
		case "--json", "-j":
			jsonOut = true
		default:
			return false, fmt.Errorf("未识别的参数: %s (本命令仅支持 --json)", a)
		}
	}
	return jsonOut, nil
}

// parseListArgs 解析 jvm list 参数: 支持 --json / -j 与 --size。
func parseListArgs(args []string) (jsonOut, showSize bool, err error) {
	for _, a := range args {
		switch a {
		case "--json", "-j":
			jsonOut = true
		case "--size":
			showSize = true
		default:
			return false, false, fmt.Errorf("未识别的参数: %s (可用: --size, --json)", a)
		}
	}
	return jsonOut, showSize, nil
}

// dirSize 递归统计目录内所有常规文件的字节总和, 不穿透 junction 或符号链接
// (用 d.Type() 与 os.Lstat 双重检查 fs.ModeSymlink, 遇到重解析目录 SkipDir)。
func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if info, lerr := os.Lstat(path); lerr == nil && info.Mode()&fs.ModeSymlink != 0 {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// listEntry 是 jvm list --json 输出的一条已装版本 (字段导出供 encoding/json
// 序列化, 类型本身不出包; 各命令的 --json DTO 均沿用此约定)。
type listEntry struct {
	Distro    string `json:"distro"`               // 发行版标识 (旧无前缀目录归为 temurin)
	Version   string `json:"version"`              // 版本号 (目录名去掉 distro 前缀)
	Major     int    `json:"major"`                // 大版本号
	Dir       string `json:"dir"`                  // 磁盘上的真实目录名
	Current   bool   `json:"current"`              // 是否为 current 指向的在用版本
	SizeBytes *int64 `json:"size_bytes,omitempty"` // 仅 --size 时填充 (用指针保证 0 字节也显式输出)
}

// listOutput 是 jvm list --json 的顶层输出。
type listOutput struct {
	Installed []listEntry `json:"installed"`
}

// List 处理 jvm list [--size] [--json]: 列出本地已安装的版本 (降序; 表格的状态列 /
// --json 的 current 字段标记在用版本; 传 --size 时追加磁盘占用)。
func List(args []string) {
	jsonOut, showSize, err := parseListArgs(args)
	if err != nil {
		app.Fail(err.Error())
	}
	if err := paths.EnsureDirs(); err != nil {
		app.Fail(err.Error())
	}
	names, current := junction.ListLocal()
	var sizes map[string]int64
	if showSize && len(names) > 0 {
		sizes = make(map[string]int64, len(names))
		for _, n := range names {
			sizes[n] = dirSize(filepath.Join(paths.VersionsDir, n))
		}
	}
	if jsonOut {
		out := listOutput{Installed: make([]listEntry, 0, len(names))}
		for _, n := range names {
			distro, ver := junction.SplitDistro(n)
			entry := listEntry{
				Distro:  distro,
				Version: ver,
				Major:   junction.MajorOf(n),
				Dir:     n,
				Current: n == current,
			}
			if showSize {
				sz := sizes[n]
				entry.SizeBytes = &sz
			}
			out.Installed = append(out.Installed, entry)
		}
		app.PrintJSON(out)
		return
	}
	if len(names) == 0 {
		fmt.Println("还没有安装任何版本。")
		fmt.Println("运行 jvm available 查看可安装版本, 然后 jvm install <版本号>。")
		return
	}
	printInstalledTable(names, current, sizes)
}

// printInstalledTable 以对齐的 ASCII 表格形式打印已安装版本 (默认发行版/版本/状态三列;
// 传 sizes 时在状态前插入右对齐「大小」列并在表尾打印合计)。
func printInstalledTable(names []string, current string, sizes map[string]int64) {
	const (
		distroTitle  = "发行版"
		versionTitle = "版本"
		sizeTitle    = "大小"
		statusTitle  = "状态"
		statusActive = "当前"
	)
	showSize := sizes != nil

	// 列宽 = max(所有单元格显示宽度, 表头显示宽度)
	distroW := runeWidth(distroTitle)
	versionW := runeWidth(versionTitle)
	sizeW := runeWidth(sizeTitle)
	statusW := runeWidth(statusTitle)
	if w := runeWidth(statusActive); w > statusW {
		statusW = w
	}
	var totalBytes int64
	for _, n := range names {
		distro, ver := junction.SplitDistro(n)
		if w := runeWidth(distro); w > distroW {
			distroW = w
		}
		if w := runeWidth(ver); w > versionW {
			versionW = w
		}
		if showSize {
			sz := sizes[n]
			totalBytes += sz
			if w := runeWidth(formatMB(sz)); w > sizeW {
				sizeW = w
			}
		}
	}

	// 用 + - 画框, 兼容性最好 (任何控制台/字体都不会乱码); 上/中/下三条框线相同
	var border string
	if showSize {
		border = "+" + strings.Repeat("-", distroW+2) + "+" +
			strings.Repeat("-", versionW+2) + "+" +
			strings.Repeat("-", sizeW+2) + "+" +
			strings.Repeat("-", statusW+2) + "+"
	} else {
		border = "+" + strings.Repeat("-", distroW+2) + "+" +
			strings.Repeat("-", versionW+2) + "+" +
			strings.Repeat("-", statusW+2) + "+"
	}

	fmt.Println("已安装的版本:")
	fmt.Println()
	fmt.Println(border)
	if showSize {
		fmt.Printf("| %s | %s | %s | %s |\n",
			padRight(distroTitle, distroW),
			padRight(versionTitle, versionW),
			padLeft(sizeTitle, sizeW),
			padCenter(statusTitle, statusW),
		)
	} else {
		fmt.Printf("| %s | %s | %s |\n",
			padRight(distroTitle, distroW),
			padRight(versionTitle, versionW),
			padCenter(statusTitle, statusW),
		)
	}
	fmt.Println(border)
	for _, n := range names {
		distro, ver := junction.SplitDistro(n)
		status := "-"
		if n == current {
			status = statusActive
		}
		if showSize {
			fmt.Printf("| %s | %s | %s | %s |\n",
				padRight(distro, distroW),
				padRight(ver, versionW),
				padLeft(formatMB(sizes[n]), sizeW),
				padCenter(status, statusW),
			)
		} else {
			fmt.Printf("| %s | %s | %s |\n",
				padRight(distro, distroW),
				padRight(ver, versionW),
				padCenter(status, statusW),
			)
		}
	}
	fmt.Println(border)
	if showSize {
		fmt.Printf("合计 %d 个版本, 共 %s\n", len(names), formatMB(totalBytes))
	}
}

// availableRow 是表格里的一行: 每个大版本最新 GA 的简短版本号 + LTS 标记 + 本地已装
type availableRow struct {
	major     int
	latest    string // 简短版本号 "21.0.12+8"; 查询失败留空
	failed    bool   // 该大版本查询是否失败
	lts       bool
	installed string // 该 (distro, major) 本地最新已装版本号; 未装留空 (渲染时现算的本地叠加, 不进缓存)
}

// AvailableOptions 是 jvm available 的选项 (由 ParseAvailableArgs 解析)。
type AvailableOptions struct {
	Distro  string // 可选: 指定发行版 (如 corretto), 空 = 默认 temurin
	All     bool   // -a/--all: 列出每个大版本的全部子版本
	Major   int    // -m/--major: 仅列出该大版本的全部子版本 (0 表示未指定)
	Refresh bool   // -r/--refresh: 绕过本地缓存强制直查 provider
	JSON    bool   // --json: 以 JSON 输出 (机器消费), 抑制进度行与安装提示
}

// ParseAvailableArgs 解析 jvm available 的命令行参数。
// 支持:
//
//	[distro]                位置参数: 指定发行版 (如 corretto), 空 = 默认 temurin
//	-a / --all              列出所有大版本的全部子版本
//	-m <N> / --major <N>    仅列出大版本 N 的全部子版本
//	--major=<N>             同上 (等号形式)
//	-r / --refresh          绕过查询缓存, 强制直查各 provider
//	--json / -j             以 JSON 输出 (机器消费)
//
// -a 与 --major 互斥。distro 位置参数最多一个, 多余报错。
// 纯函数, 便于表驱动测试。
func ParseAvailableArgs(args []string) (AvailableOptions, error) {
	var opts AvailableOptions
	i := 0
	for i < len(args) {
		arg := args[i]
		switch {
		case arg == "-a" || arg == "--all":
			if opts.Major > 0 {
				return opts, fmt.Errorf("-a 与 --major 不能同时使用")
			}
			opts.All = true
		case arg == "-m" || arg == "--major":
			if opts.All {
				return opts, fmt.Errorf("-a 与 --major 不能同时使用")
			}
			if i+1 >= len(args) {
				return opts, fmt.Errorf("%s 需要一个大版本号参数", arg)
			}
			i++
			m, err := app.ParseMajorVersion(args[i])
			if err != nil {
				return opts, fmt.Errorf("无效的大版本号 %q: %w", args[i], err)
			}
			opts.Major = m
		case strings.HasPrefix(arg, "--major="):
			if opts.All {
				return opts, fmt.Errorf("-a 与 --major 不能同时使用")
			}
			val := strings.TrimPrefix(arg, "--major=")
			m, err := app.ParseMajorVersion(val)
			if err != nil {
				return opts, fmt.Errorf("无效的大版本号 %q: %w", val, err)
			}
			opts.Major = m
		case arg == "-r" || arg == "--refresh":
			opts.Refresh = true
		case arg == "--json" || arg == "-j":
			opts.JSON = true
		case strings.HasPrefix(arg, "-"):
			return opts, fmt.Errorf("未识别的选项: %s (可用: -a / --all / -m <N> / --major <N> / -r / --refresh / --json)", arg)
		default:
			// 位置参数: 第一个当 distro, 多余报错
			if opts.Distro != "" {
				return opts, fmt.Errorf("未识别的参数: %s (available 最多接受一个发行版名位置参数)", arg)
			}
			opts.Distro = arg
		}
		i++
	}
	return opts, nil
}

// versionGroup 是分组输出里一个大版本的全部子版本 (已规整, 降序)。
type versionGroup struct {
	major     int
	lts       bool
	versions  []string
	failed    bool     // 查询失败时为 true, versions 为空
	installed []string // 组内已装子版本 (降序, 未装 nil); 渲染时现算的本地叠加, 不进缓存
}

// rowJSON 是 --json 表格形态的一行 (availableRow 的序列化镜像)。
type rowJSON struct {
	Major     int    `json:"major"`
	Latest    string `json:"latest"` // 简短版本号; 查询失败留空
	LTS       bool   `json:"lts"`
	Failed    bool   `json:"failed"`
	Installed string `json:"installed"` // 该 (distro, major) 本地最新已装版本号; 未装空串
}

// tableOutput 是 jvm available --json 表格形态 (每个大版本最新 GA) 的顶层输出。
type tableOutput struct {
	Distro      string    `json:"distro"`       // 发行版标识
	DisplayName string    `json:"display_name"` // 人类可读名
	Rows        []rowJSON `json:"rows"`
}

// groupJSON 是 --json 分组形态的一组 (versionGroup 的序列化镜像)。
type groupJSON struct {
	Major     int      `json:"major"`
	LTS       bool     `json:"lts"`
	Versions  []string `json:"versions"` // 全部子版本 (降序); 失败组为 []
	Failed    bool     `json:"failed"`
	Installed []string `json:"installed"` // 组内已装子版本列表 (降序); 未装为 []
}

// groupsOutput 是 jvm available --json 分组形态 (-a / --major) 的顶层输出。
type groupsOutput struct {
	Distro      string      `json:"distro"`
	DisplayName string      `json:"display_name"`
	Groups      []groupJSON `json:"groups"`
}

// rowsToJSON 把表格行转为 --json 输出结构。纯函数, 便于表驱动测试。
func rowsToJSON(distro, displayName string, rows []availableRow) tableOutput {
	out := tableOutput{
		Distro:      distro,
		DisplayName: displayName,
		Rows:        make([]rowJSON, 0, len(rows)),
	}
	for _, r := range rows {
		out.Rows = append(out.Rows, rowJSON{
			Major:     r.major,
			Latest:    r.latest,
			LTS:       r.lts,
			Failed:    r.failed,
			Installed: r.installed,
		})
	}
	return out
}

// groupsToJSON 把分组结果转为 --json 输出结构 (nil 的 versions / installed
// 一并规范化为 [], 消费方拿到的恒是数组而非 null)。
// 纯函数, 便于表驱动测试。
func groupsToJSON(distro, displayName string, groups []versionGroup) groupsOutput {
	out := groupsOutput{
		Distro:      distro,
		DisplayName: displayName,
		Groups:      make([]groupJSON, 0, len(groups)),
	}
	for _, g := range groups {
		versions := g.versions
		if versions == nil {
			versions = []string{}
		}
		installed := g.installed
		if installed == nil {
			installed = []string{}
		}
		out.Groups = append(out.Groups, groupJSON{
			Major:     g.major,
			LTS:       g.lts,
			Versions:  versions,
			Failed:    g.failed,
			Installed: installed,
		})
	}
	return out
}

// Available 处理 jvm available [distro] [-a | --major <N>] [-r] [--json]。
// 无 flag 时以表格列出每个大版本的最新 GA; -a/--major 时按大版本分组列出全部子版本。
// distro 位置参数指定发行版 (空 = 默认 temurin)。查询结果经本地缓存加速
// (见 available_cache.go), -r 强制刷新; --json 输出同数据的机器可读 JSON。
// 本地已装版本在三种输出形态中同步标记 (表格"已装"列 / 分组 (已装) 后缀 /
// --json installed 字段), 标记渲染时现算, 不进缓存 —— 本地装/卸即时反映。
func Available(opts AvailableOptions) {
	distro := opts.Distro
	if distro == "" {
		distro = provider.Default
	}
	if opts.All || opts.Major > 0 {
		availableGroups(opts, distro)
		return
	}
	availableTable(opts, distro)
}

// installedIndex 是 available 渲染时叠加"已装"标记用的本地安装索引: 本地版本
// 目录按 (发行版, 大版本) 归组, 组内首个 (ListLocal 降序输出) 即该组本地语义
// 最新。表格/分组/--json 三渲染共用一份, 避免重复 ListLocal。缓存条目是纯远端
// 数据, 本索引每次渲染时现算 —— 本地装/卸即时反映, 不受 TTL 影响
// (query-cache 规范: 缓存里禁止放本地状态)。
type installedIndex struct {
	latest  map[string]string   // groupCacheKey(distro, major) → 组内最新已装版本号
	members map[string][]string // groupCacheKey(distro, major) → 组内全部已装版本号 (降序)
}

// buildInstalledIndex 把本地版本目录名列表 (ListLocal 的降序输出) 归并为
// installedIndex: SplitDistro 拆发行版 (旧无前缀目录归 temurin, 与 list 展示
// 口径一致), MajorOf 取大版本。纯函数, 便于表驱动测试。
func buildInstalledIndex(names []string) installedIndex {
	idx := installedIndex{
		latest:  map[string]string{},
		members: map[string][]string{},
	}
	for _, n := range names {
		distro, ver := junction.SplitDistro(n)
		major := junction.MajorOf(n)
		if major == 0 {
			continue // 非版本目录 (如解压残留), 跳过 (与 groupInstalled 同口径)
		}
		key := groupCacheKey(distro, major)
		if _, ok := idx.latest[key]; !ok {
			idx.latest[key] = ver // 降序输入, 组内首个即语义最新
		}
		idx.members[key] = append(idx.members[key], ver)
	}
	return idx
}

// latestInstalled 返回该 (发行版, 大版本) 组本地最新的已装版本号, 未装返回空串。
func (idx installedIndex) latestInstalled(distro string, major int) string {
	return idx.latest[groupCacheKey(distro, major)]
}

// installedMembers 返回该组全部已装版本号 (降序), 未装返回 nil。
func (idx installedIndex) installedMembers(distro string, major int) []string {
	return idx.members[groupCacheKey(distro, major)]
}

// localInstalledIndex 扫一次本地版本目录构建 installedIndex (availableTable 与
// availableGroups 渲染叠加"已装"标记的共用入口)。
func localInstalledIndex() installedIndex {
	names, _ := junction.ListLocal()
	return buildInstalledIndex(names)
}

// printAvailableHints 打印表格形态的尾部安装提示 (直查与缓存命中路径共用)。
func printAvailableHints(p provider.Provider) {
	fmt.Println()
	fmt.Printf("安装: jvm install %s@<大版本>      例如: jvm install %s@21\n", p.Name(), p.Name())
	fmt.Printf("      jvm install %s@<完整版本号>  (从上表复制, 格式因发行版而异)\n", p.Name())
	fmt.Printf("查看全部子版本: jvm available %s -a  或  jvm available %s --major 21\n", p.Name(), p.Name())
}

// availableTable 是默认的表格输出 (每个大版本最新 GA + 本地已装列)。--json 时
// 输出同数据的 JSON (抑制进度行 / 缓存说明 / 安装提示), 缓存读写逻辑与人类模式
// 完全一致。
func availableTable(opts AvailableOptions, distro string) {
	p, err := provider.Get(distro)
	if err != nil {
		app.Fail(err.Error())
	}
	// 本地已装标记渲染时现算 (缓存不含本地状态), 直查与缓存命中两条路径共用
	installed := localInstalledIndex()
	// 整表命中判据: 骨架表 (major+LTS) 命中且全部行的 LatestPatch 逐条缓存
	// 命中 → 零网络直接出表; 任一 miss 走下方查询路径 (骨架重取一次轻量的
	// Available, patch 由 patchOf 增量复用已命中的条目)。
	if !opts.Refresh {
		if rows, ok := loadTableCache(distro); ok {
			hit := true
			for i := range rows {
				latest, ok := loadPatchCache(distro, rows[i].major)
				if !ok {
					hit = false
					break
				}
				rows[i].latest = latest
			}
			if hit {
				for i := range rows {
					rows[i].installed = installed.latestInstalled(distro, rows[i].major)
				}
				if opts.JSON {
					app.PrintJSON(rowsToJSON(distro, p.DisplayName(), rows))
					return
				}
				printAvailableTable(rows, p.DisplayName())
				fmt.Println(cacheNoticeLine())
				printAvailableHints(p)
				return
			}
		}
	}
	if !opts.JSON {
		fmt.Printf("正在查询 %s 可安装的大版本...\n", p.DisplayName())
	}
	releases, err := p.Available()
	if err != nil {
		app.Fail("查询失败: " + err.Error())
	}
	if len(releases) == 0 {
		if opts.JSON {
			app.PrintJSON(rowsToJSON(distro, p.DisplayName(), nil))
			return
		}
		fmt.Println("没有查询到可用版本。")
		return
	}

	// 并发查每个大版本的最新 GA 版本号 (patchOf 读逐条缓存, miss 才走网络)
	rows := make([]availableRow, len(releases))
	var wg sync.WaitGroup
	for i, r := range releases {
		wg.Add(1)
		go func(i int, r app.Release) {
			defer wg.Done()
			row := availableRow{major: r.Major, lts: r.LTS}
			// LatestPatch 只取该 major 最新一条, 比 Resolve 轻量 (不解析用户输入/不内化 CDN)
			if v, e := patchOf(p, r.Major, !opts.Refresh); e == nil {
				row.latest = v
			} else {
				row.failed = true
			}
			rows[i] = row
		}(i, r)
	}
	wg.Wait()

	// 表格按 major 倒序展示 (新版本在前)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}

	// 叠加本地已装标记 (现算, 不随骨架落缓存)
	for i := range rows {
		rows[i].installed = installed.latestInstalled(distro, rows[i].major)
	}

	// 骨架表整表落缓存 (骨架来自成功的 Available(), 无 failed 概念); 行内
	// latest 已由 patchOf 按查询成败逐条落 Patches —— 两类数据分开, failed
	// 行不再拖累整表 (原先"全部成功才落缓存"的判据随之废除)。
	saveTableCache(distro, rows)
	if opts.JSON {
		app.PrintJSON(rowsToJSON(distro, p.DisplayName(), rows))
		return
	}
	printAvailableTable(rows, p.DisplayName())
	printAvailableHints(p)
}

// availableGroups 按 -a / --major 分组列出全部子版本。
// 缓存策略: 分组条目按 distro@major 逐组存取。--major 单组直接查缓存;
// -a 先打一次轻量的 Available 拿 majors 清单 (保证新发布的大版本不被缓存
// 遮蔽), 逐组查缓存, 只并发重查 miss/过期的组 (ListVersions 全量列表是最重的
// 一档查询, 增量复用收益最大), 成功的组回填缓存。
func availableGroups(opts AvailableOptions, distro string) {
	p, err := provider.Get(distro)
	if err != nil {
		app.Fail(err.Error())
	}
	// 本地已装标记渲染时现算 (缓存不含本地状态), 缓存命中与直查两条路径共用
	installed := localInstalledIndex()

	// --major 单组: 缓存命中直接出 (跳过 Available 的存在性检查, TTL 内以缓存为准)
	if !opts.Refresh && opts.Major > 0 {
		if g, ok := loadGroupCache(distro, opts.Major); ok {
			g.installed = installed.installedMembers(distro, opts.Major)
			if opts.JSON {
				app.PrintJSON(groupsToJSON(distro, p.DisplayName(), []versionGroup{g}))
				return
			}
			printAvailableGroups([]versionGroup{g}, p.DisplayName())
			printGroupHints(p, cacheNoticeLine())
			return
		}
	}

	if !opts.JSON {
		fmt.Printf("正在查询 %s 可安装的子版本 (可能稍慢)...\n", p.DisplayName())
	}

	// 取大版本列表 + LTS 标记 (单次 API; --major 场景也用它拿 LTS 标记)
	releases, err := p.Available()
	if err != nil {
		app.Fail("查询可用大版本失败: " + err.Error())
	}

	ltsOf := map[int]bool{}
	for _, r := range releases {
		ltsOf[r.Major] = r.LTS
	}

	// 确定要查哪些大版本
	var majors []int
	if opts.Major > 0 {
		if _, ok := ltsOf[opts.Major]; !ok {
			app.Fail(fmt.Sprintf("没有大版本 %d。运行 jvm available 查看可安装的大版本", opts.Major))
		}
		majors = []int{opts.Major}
	} else {
		for _, r := range releases {
			majors = append(majors, r.Major)
		}
	}
	// 降序 (新版本在前)
	sortIntsDesc(majors)

	// 先逐组试缓存 (-a 的增量复用), 记下 miss 的组下标
	groups := make([]versionGroup, len(majors))
	var missIdx []int
	for i, m := range majors {
		if !opts.Refresh {
			if g, ok := loadGroupCache(distro, m); ok {
				groups[i] = g
				continue
			}
		}
		groups[i] = versionGroup{major: m, lts: ltsOf[m]}
		missIdx = append(missIdx, i)
	}

	// 并发取 miss 组的全部子版本 (provider 自己负责拉全量, 不再有截断提示)
	var wg sync.WaitGroup
	for _, i := range missIdx {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if assets, e := p.ListVersions(groups[i].major); e == nil {
				g := groups[i]
				g.versions = make([]string, 0, len(assets))
				for _, a := range assets {
					g.versions = append(g.versions, a.ReleaseName)
				}
				groups[i] = g
			} else {
				groups[i].failed = true
			}
		}(i)
	}
	wg.Wait()

	// 成功的组回填缓存 (failed 组不落盘); 全部命中缓存时附说明行
	for _, g := range groups {
		if !g.failed {
			saveGroupCache(distro, g)
		}
	}

	// 叠加本地已装标记 (现算, 不随分组条目落缓存), 缓存命中与直查的组一并覆盖
	for i := range groups {
		groups[i].installed = installed.installedMembers(distro, groups[i].major)
	}

	notice := ""
	if len(missIdx) == 0 {
		notice = cacheNoticeLine()
	}
	if opts.JSON {
		app.PrintJSON(groupsToJSON(distro, p.DisplayName(), groups))
		return
	}
	printAvailableGroups(groups, p.DisplayName())
	printGroupHints(p, notice)
}

// printGroupHints 打印分组形态的尾部安装提示; notice 非空时先输出缓存说明行。
func printGroupHints(p provider.Provider, notice string) {
	fmt.Println()
	if notice != "" {
		fmt.Println(notice)
	}
	fmt.Printf("安装: jvm install %s@<版本号>  (从上方列表复制完整版本号)\n", p.Name())
}

// sortIntsDesc 原地把切片降序排序 (仅用于一组 major 号, 避免引入 sort 到调用点)。
func sortIntsDesc(a []int) {
	sort.Slice(a, func(i, j int) bool { return a[i] > a[j] })
}

// printAvailableGroups 按大版本分组打印全部子版本, 每组最新版标记 ← 最新,
// 已装的子版本行追加 (已装) 后缀 (最新且已装时两个标记并列)。
func printAvailableGroups(groups []versionGroup, displayName string) {
	fmt.Printf("可安装的大版本 (%s):\n", displayName)
	fmt.Println()
	for _, g := range groups {
		header := fmt.Sprintf("JDK %d", g.major)
		if g.lts {
			header += " (LTS)"
		}
		fmt.Println(header + ":")
		if g.failed {
			fmt.Println("  (查询失败)")
			fmt.Println()
			continue
		}
		if len(g.versions) == 0 {
			fmt.Println("  (无)")
			fmt.Println()
			continue
		}
		// 已装子版本集合 (行标记用): 组内可能装多个, 逐行对照远端子版本号
		mark := map[string]bool{}
		for _, v := range g.installed {
			mark[v] = true
		}
		for i, v := range g.versions {
			line := "  " + v
			if i == 0 {
				line += "  ← 最新"
			}
			if mark[v] {
				line += " (已装)"
			}
			fmt.Println(line)
		}
		fmt.Printf("  (共 %d 个)\n", len(g.versions))
		fmt.Println()
	}
}

// printAvailableTable 以对齐的 ASCII 表格形式打印可安装版本 (大版本/最新版本/
// 类型/已装 四列)。列宽按显示宽度 (runeWidth) 计算, 这样中文表头与 ASCII
// 版本号能正确对齐。
func printAvailableTable(rows []availableRow, displayName string) {
	// 四列的表头标题
	const (
		majorTitle     = "大版本"
		latestTitle    = "最新版本"
		ltsTitle       = "类型"
		installedTitle = "已装"
	)

	// 列宽 = max(所有单元格显示宽度, 表头显示宽度)
	majorW := runeWidth(majorTitle)
	latestW := runeWidth(latestTitle)
	ltsW := runeWidth(ltsTitle)
	installedW := runeWidth(installedTitle)
	for _, r := range rows {
		if w := runeWidth(itoa(r.major)); w > majorW {
			majorW = w
		}
		latest := r.latest
		if latest == "" {
			latest = "N/A"
		}
		if w := runeWidth(latest); w > latestW {
			latestW = w
		}
		lts := ""
		if r.lts {
			lts = "LTS"
		}
		if w := runeWidth(lts); w > ltsW {
			ltsW = w
		}
		if w := runeWidth(installedCell(r.installed)); w > installedW {
			installedW = w
		}
	}

	// 用 + - | 画框, 兼容性最好 (任何控制台/字体都不会乱码)
	border := func(left, mid, right string) string {
		return left + strings.Repeat("-", majorW+2) + mid +
			strings.Repeat("-", latestW+2) + mid +
			strings.Repeat("-", ltsW+2) + mid +
			strings.Repeat("-", installedW+2) + right
	}
	borderTop := border("+", "+", "+")
	borderMid := border("+", "+", "+")
	borderBot := border("+", "+", "+")

	fmt.Printf("可安装的大版本 (%s):\n", displayName)
	fmt.Println()
	fmt.Println(borderTop)
	// 表头行: 大版本 (靠右) | 最新版本 (靠左) | 类型 (居中) | 已装 (靠左)
	fmt.Printf("| %s | %s | %s | %s |\n",
		padLeft(majorTitle, majorW),
		padRight(latestTitle, latestW),
		padCenter(ltsTitle, ltsW),
		padRight(installedTitle, installedW),
	)
	fmt.Println(borderMid)
	for _, r := range rows {
		latest := r.latest
		if latest == "" {
			latest = "N/A"
		}
		lts := ""
		if r.lts {
			lts = "LTS"
		}
		fmt.Printf("| %s | %s | %s | %s |\n",
			padLeft(itoa(r.major), majorW),
			padRight(latest, latestW),
			padCenter(lts, ltsW),
			padRight(installedCell(r.installed), installedW),
		)
	}
	fmt.Println(borderBot)
}

// installedCell 返回已装列的单元格文案: 本地最新已装版本号, 未装显示 "-"。
func installedCell(v string) string {
	if v == "" {
		return "-"
	}
	return v
}

// itoa 是 strconv.Itoa 的别名, 避免引入 strconv (保持 cmd 包 import 精简)
func itoa(n int) string {
	return fmt.Sprintf("%d", n)
}

// runeWidth 委托 app.RuneWidth 计算显示宽度 (与顶层帮助共享单一实现)。
func runeWidth(s string) int {
	return app.RuneWidth(s)
}

// padRight 委托 app.PadRight 按显示列数右侧补齐空格。
func padRight(s string, w int) string {
	return app.PadRight(s, w)
}

// padLeft 委托 app.PadLeft 按显示列数左侧补齐空格。
func padLeft(s string, w int) string {
	return app.PadLeft(s, w)
}

// padCenter 把 s 在宽度 w 里居中 (左 padding 比 right 少一个空格以处理奇数)
func padCenter(s string, w int) string {
	pad := w - runeWidth(s)
	if pad <= 0 {
		return s
	}
	left := pad / 2
	right := pad - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

// confirm 在终端打印 prompt 并等待 y/N 确认: 输入 y/yes (大小写不敏感) 返回 true,
// 其余任何输入 (含 EOF) 返回 false。供 Uninstall / Update 等破坏性操作共用。
func confirm(prompt string) bool {
	fmt.Print(prompt)
	reader := bufio.NewReader(os.Stdin)
	line, _ := reader.ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

// Uninstall 处理 jvm uninstall <[distro@]版本号> [-a|--all] [-y|--yes]。
// 默认在删除前要求确认, 加 -y/--yes 可跳过 (便于脚本调用)。
// 删除正在使用的版本后自动回退到剩余最新已装版本 (current 不再悬空)。
// 目录删除完成后若缓存里存在对应安装包 zip, 询问是否同时删除; -y 跳过询问
// 且默认保留 (见 promptCacheCleanup)。
// --all: 版本参数须为大版本号, 删除该 (发行版, 大版本) 组的全部已装版本。
func Uninstall(args []string) {
	versionArg, all, assumeYes, err := parseUninstallArgs(args)
	if err != nil {
		app.Fail(err.Error())
	}

	if err := paths.EnsureDirs(); err != nil {
		app.Fail(err.Error())
	}
	spec, err := app.ParseVersionSpec(versionArg)
	if err != nil {
		app.Fail(err.Error())
	}
	if all {
		major, err := app.ParseMajorVersion(spec.Version)
		if err != nil {
			app.Fail("--all 只接受大版本号 (例如: jvm uninstall temurin@21 --all)\n" +
				"  卸载单个版本请去掉 --all")
		}
		uninstallGroup(spec.Distro, major, assumeYes)
		return
	}

	// uninstall 必须精确匹配 (大版本号或完整版本号), 不接受点分前缀以免误删多个版本
	dir, err := junction.ResolveVersionExact(spec.Distro, spec.Version)
	if err != nil {
		app.Fail(err.Error())
	}

	// 删除前确认 (除非 -y)
	target := filepath.Join(paths.VersionsDir, dir)
	if !assumeYes {
		freed := dirSize(target)
		if !confirm(fmt.Sprintf("将永久删除 ~/.jvm/versions/%s (将释放约 %s), 确定? [y/N] ", dir, formatMB(freed))) {
			fmt.Println("已取消。")
			return
		}
	}

	// 如果正在用这个版本, 先解除 current (删除后由 fallbackAfterRemoval 回退)
	wasCurrent := currentDir() == dir
	if wasCurrent {
		fmt.Printf("当前正在使用 %s, 先解除 current 链接...\n", dir)
		if err := junction.Remove(paths.CurrentLink); err != nil {
			app.Fail("解除 current 失败: " + err.Error())
		}
	}

	fmt.Printf("正在删除 %s ...\n", dir)
	if err := os.RemoveAll(target); err != nil {
		// Windows 不允许删除已被运行中 JVM 加载的 DLL (extnet.dll 等): 常见占用方
		// 是还没停的 java 进程。带原因与出口, 不让用户卡在裸错误上。
		app.Fail("删除失败 (可能被运行中的 java 进程占用, 如 Gradle daemon / IDE / 应用;\n" +
			"  停止相关进程后重试): " + err.Error())
	}
	fmt.Printf("已卸载 %s\n", dir)
	if wasCurrent {
		fallbackAfterRemoval()
	}
	// 缓存 zip 去留是独立于版本删除的决定, 故放目录删除成功之后询问
	// (版本目录要删是已确认过的); 无缓存 zip 时静默返回, 行为与从前一致。
	promptCacheCleanup([]string{dir}, assumeYes)
}

// parseUninstallArgs 解析 jvm uninstall 的命令行参数:
//
//	[distro@]版本   位置参数: 要卸载的版本 (--all 时须为大版本号)
//	-a / --all      卸载该 distro@大版本 组的全部已装版本
//	-y / --yes      跳过删除确认
//
// 位置参数必需, 多余位置参数或未知选项报错。纯函数, 便于表驱动测试。
func parseUninstallArgs(args []string) (versionArg string, all, assumeYes bool, err error) {
	for _, a := range args {
		switch a {
		case "-y", "--yes":
			assumeYes = true
		case "--all", "-a":
			all = true
		default:
			if strings.HasPrefix(a, "-") {
				return "", false, false, fmt.Errorf("未识别的选项: %s (可用: -a / --all / -y / --yes)", a)
			}
			if versionArg != "" {
				return "", false, false, fmt.Errorf("未识别的参数: %s (uninstall 最多接受一个版本参数)", a)
			}
			versionArg = a
		}
	}
	if versionArg == "" {
		return "", false, false, errors.New(app.CommandUsageError("uninstall"))
	}
	return versionArg, all, assumeYes, nil
}

// uninstallGroup 删除 (发行版, 大版本) 组的全部已装版本目录 (uninstall --all):
// 打印删除计划 (标注在用版本) → 一次确认 → 逐目录删除 (单个失败不阻断,
// Windows 进程占用场景) → 在用版本被删后回退 → 删除成功目录的缓存 zip 合并为
// 一次询问 (见 promptCacheCleanup)。存在删除失败时以非零码退出
// (与 update --all 的汇总模式一致)。
func uninstallGroup(distro string, major int, assumeYes bool) {
	names, _ := junction.ListLocal()
	var dirs []string
	for _, n := range names {
		if d, _ := junction.SplitDistro(n); d == distro && junction.MajorOf(n) == major {
			dirs = append(dirs, n)
		}
	}
	if len(dirs) == 0 {
		app.Fail(fmt.Sprintf("没有安装 %s@%d 的任何版本。运行 jvm list 查看已安装版本", distro, major))
	}

	current := currentDir()
	wasCurrent := false
	var totalFreed int64
	fmt.Printf("将删除 %s@%d 组的全部 %d 个版本:\n", distro, major, len(dirs))
	for _, d := range dirs {
		sz := dirSize(filepath.Join(paths.VersionsDir, d))
		totalFreed += sz
		if d == current {
			wasCurrent = true
			fmt.Printf("  删除  %s  (%s, 当前正在使用, 删除后自动回退)\n", d, formatMB(sz))
		} else {
			fmt.Printf("  删除  %s  (%s)\n", d, formatMB(sz))
		}
	}
	if !assumeYes && !confirm(fmt.Sprintf("确定删除以上全部 (将释放约 %s)? [y/N] ", formatMB(totalFreed))) {
		fmt.Println("已取消。")
		return
	}

	if wasCurrent {
		if err := junction.Remove(paths.CurrentLink); err != nil {
			app.Fail("解除 current 失败: " + err.Error())
		}
	}

	var failed []string
	var removed []string
	for _, d := range dirs {
		fmt.Printf("正在删除 %s ...\n", d)
		if err := os.RemoveAll(filepath.Join(paths.VersionsDir, d)); err != nil {
			fmt.Printf("删除 %s 失败 (可能被进程占用)\n", d)
			failed = append(failed, d)
			continue
		}
		removed = append(removed, d)
	}
	if wasCurrent {
		fallbackAfterRemoval()
	}

	// 缓存 zip 去留是独立决定, 放目录删除完成后: 只覆盖删除成功的目录 (失败
	// 目录的版本仍在, 其 zip 语义未死), 一次询问覆盖全部 (含合计大小)。
	promptCacheCleanup(removed, assumeYes)

	if len(failed) > 0 {
		fmt.Printf("%d 个版本未能删除, 可稍后重试 (jvm uninstall %s@%d --all)\n", len(failed), distro, major)
		os.Exit(1)
	}
	fmt.Printf("已卸载 %s@%d 全部 %d 个版本\n", distro, major, len(dirs))
}

// fallbackAfterRemoval 在删除了 current 指向的版本目录后调用: 重新枚举剩余
// 已装版本, 切换到语义最新的那个 (与 doctor --fix 重建 current 的选择一致),
// 避免删完在用版本后 java 直接不可用。无剩余版本时保持解除并提示。
// 自动切换的待恢复基线 (auto-state) 若指向已不存在的目录, 恢复无意义, 一并清掉。
func fallbackAfterRemoval() {
	names, _ := junction.ListLocal()
	if len(names) == 0 {
		fmt.Println("(已无已装版本, current 保持解除, 运行 jvm install <版本号> 重装)")
		return
	}
	target := names[0] // ListLocal 降序, 首个即全局语义最新
	if err := switchTo(filepath.Join(paths.VersionsDir, target)); err != nil {
		fmt.Printf("回退失败: %v (可手动 jvm use 选择其他版本)\n", err)
		return
	}
	fmt.Printf("已回退到剩余最新版本 %s\n", junction.DisplayName(target))

	if s := readAutoState(); s != "" {
		for _, n := range names {
			if n == s {
				return // 基线仍有效 (本次删除没动它), 保留待恢复状态
			}
		}
		clearAutoState()
	}
}

// Home 处理 jvm home [<[distro@]版本>]:
// 无参数时打印当前 JAVA_HOME 的值 (~/.jvm/current, 单行无装饰, 与注册表持久化同值);
// 指定版本时按 use 同款规则解析本地已安装版本并打印其真实根目录 (不切换全局版本, 不触发自动切换状态)。
func Home(args []string) {
	p, err := homePath(args)
	if err != nil {
		app.Fail(err.Error())
	}
	fmt.Println(p)
}

func homePath(args []string) (string, error) {
	switch len(args) {
	case 0:
		if junction.ReadTarget() == "" {
			return "", errors.New("当前没有选中任何版本, 先 jvm use <版本号>")
		}
		return paths.CurrentLink, nil
	case 1:
		arg := strings.TrimSpace(args[0])
		if arg == "" || strings.HasPrefix(arg, "-") {
			return "", errors.New(app.CommandUsageError("home"))
		}
		dir, _, err := resolveUseTarget(arg)
		if err != nil {
			return "", err
		}
		return filepath.Join(paths.VersionsDir, dir), nil
	default:
		return "", errors.New(app.CommandUsageError("home"))
	}
}

type currentTarget struct {
	homeDir        string
	displayDirName string
	isSession      bool
	sessionMissing bool
	globalDirName  string
}

// resolveCurrentTarget 计算 current 的生效目标: 会话级 JVM_SESSION_HOME 优先于全局 junction。
func resolveCurrentTarget(sessionHome, globalTarget string) currentTarget {
	globalName := ""
	if globalTarget != "" {
		globalName = filepath.Base(globalTarget)
	}
	sessionHome = strings.TrimSpace(sessionHome)
	if sessionHome != "" {
		info, err := os.Stat(sessionHome)
		missing := err != nil || !info.IsDir()
		return currentTarget{
			homeDir:        sessionHome,
			displayDirName: filepath.Base(sessionHome),
			isSession:      true,
			sessionMissing: missing,
			globalDirName:  globalName,
		}
	}
	if globalTarget == "" {
		return currentTarget{}
	}
	return currentTarget{
		homeDir:        paths.CurrentLink,
		displayDirName: globalName,
		globalDirName:  globalName,
	}
}

// parseCurrentArgs 解析 jvm current 的参数: 支持 -s / --short, 拒绝未知参数。
func parseCurrentArgs(args []string) (short bool, err error) {
	for _, a := range args {
		switch a {
		case "-s", "--short":
			short = true
		default:
			return false, errors.New(app.CommandUsageError("current"))
		}
	}
	return short, nil
}

func currentShortOutput(sessionHome, globalTarget string) (string, error) {
	st := resolveCurrentTarget(sessionHome, globalTarget)
	if st.displayDirName == "" {
		return "", errors.New("当前没有选中任何版本。运行 jvm use <版本号> 来选择。")
	}
	if st.sessionMissing {
		return "", fmt.Errorf("会话级版本目录已不存在: %s, 运行 jvm use --reset 恢复", st.displayDirName)
	}
	return st.displayDirName, nil
}

// Current 处理 jvm current [--short]:
// 默认显示当前版本并实际执行 java -version 验证; 指定 -s / --short 时仅打印单行
// 版本标识 (不启动 java.exe), 无选中版本时返回非零退出码。
// 处于会话级覆盖 (JVM_SESSION_HOME) 时优先反映会话版本。
func Current(args []string) {
	short, err := parseCurrentArgs(args)
	if err != nil {
		app.Fail(err.Error())
	}
	if short {
		out, err := currentShortOutput(os.Getenv("JVM_SESSION_HOME"), junction.ReadTarget())
		if err != nil {
			app.Fail(err.Error())
		}
		fmt.Println(out)
		return
	}

	st := resolveCurrentTarget(os.Getenv("JVM_SESSION_HOME"), junction.ReadTarget())
	if st.displayDirName == "" {
		fmt.Println("当前没有选中任何版本。运行 jvm use <版本号> 来选择。")
		return
	}
	if st.isSession {
		if st.sessionMissing {
			fmt.Printf("当前版本 (会话级覆盖): %s (目录已不存在, 运行 jvm use --reset 恢复)\n", st.displayDirName)
			if st.globalDirName != "" {
				fmt.Printf("全局版本: %s\n", st.globalDirName)
			}
			return
		}
		fmt.Printf("当前版本 (会话级覆盖): %s\n", st.displayDirName)
		if st.globalDirName != "" {
			fmt.Printf("全局版本: %s\n", st.globalDirName)
		}
	} else {
		fmt.Printf("当前版本: %s\n", st.displayDirName)
	}

	javaBin := filepath.Join(st.homeDir, "bin", "java.exe")
	if info, _ := os.Stat(javaBin); info == nil {
		if st.isSession {
			fmt.Println("(会话级版本目录存在, 但 java.exe 未找到)")
		} else {
			fmt.Println("(current 链接存在, 但 java.exe 未找到)")
		}
		return
	}

	// 实际跑一次 java -version (输出走 stderr), 5 秒超时避免卡死
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, javaBin, "-version").CombinedOutput()
	if err != nil {
		fmt.Printf("执行 java -version 失败: %v\n", err)
		fmt.Printf("   可在新终端手动运行: \"%s\" -version\n", javaBin)
		return
	}
	fmt.Println("java -version:")
	// 缩进输出, 保持整洁
	for _, line := range strings.Split(strings.TrimRight(string(out), "\r\n"), "\n") {
		fmt.Printf("  %s\n", line)
	}
}
