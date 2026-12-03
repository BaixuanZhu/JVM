package app

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Bootstrap 控制是否在启动时执行静默自举 (注册用户 PATH + shell 集成)。
// 源码默认 "on": 直接 go build / go install 产出的二进制行为与发行版一致。
// 本地开发构建由 Makefile 注入 -X jvm/internal/app.Bootstrap=off 关闭,
// 避免 dist/ 下的开发版污染系统环境 (与 Version 同为 ldflags 注入的 var)。
var Bootstrap = "on"

// BootstrapEnabled 报告本次运行是否应执行启动自举 (供 main 启动流程调用)。
// 易失目录覆盖系统 Temp、GOTMPDIR、GOCACHE、默认构建缓存根
// {os.UserCacheDir()}\go-build 以及 go env 文件 (go env -w 持久化配置)
// 指向的目录, 对应 go run 冷缓存 / 热缓存 / 持久化配置三层来源。
func BootstrapEnabled() bool {
	return bootstrapEnabled(currentExe(), os.Getenv("JVM_NO_BOOTSTRAP"), currentVolatileDirs())
}

// ExeInVolatileDir 报告当前进程 exe 是否位于易失目录 (系统 Temp、GOTMPDIR、
// GOCACHE、默认构建缓存根或 go env 持久化配置指向的目录)。
// 供自举守卫与 shell 集成等"把 exe 路径写入用户配置"的入口复用。
// 只看位置, 不看 JVM_NO_BOOTSTRAP / Bootstrap=off: make build 的开发产物
// 在显式 doctor --fix / jvm init --install 时仍应正常写 profile。
func ExeInVolatileDir() bool {
	return exeInVolatileDir(currentExe(), currentVolatileDirs())
}

// bootstrapEnabled 是自举判定逻辑。任一条件命中即关闭:
//  1. JVM_NO_BOOTSTRAP 环境变量非空 (显式开关, 对任何构建生效)
//  2. 构建时经 ldflags 注入 Bootstrap=off (Makefile 的 make build / make run 开发产物)
//  3. 自身 exe 位于易失目录下 (go run 冷缓存的 Temp\go-build<N>、热缓存的
//     构建缓存 -d 目录、GOTMPDIR / GOCACHE / go env 持久化配置指向的目录等)
//     —— 易失位置注册进 PATH 必然成为死链
//
// 收显式参数、不读全局 (Bootstrap var 除外, 与 Version 同惯例), 便于表驱动测试。
func bootstrapEnabled(exe, noBootEnv string, dirs []string) bool {
	if strings.TrimSpace(noBootEnv) != "" {
		return false
	}
	if Bootstrap == "off" {
		return false
	}
	if exe == "" {
		return true
	}
	return !exeInVolatileDir(exe, dirs)
}

// exeInVolatileDir 判断 exe 是否位于任一易失目录 (exe 为空视为否,
// 与"定位失败不阻断"一致)。纯路径比较, 便于表驱动测试。
func exeInVolatileDir(exe string, dirs []string) bool {
	if exe == "" {
		return false
	}
	for _, dir := range dirs {
		if isUnderDir(exe, dir) {
			return true
		}
	}
	return false
}

// currentExe 返回当前进程 exe 路径; 定位失败返回 "" (不阻断自举)。
func currentExe() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

// currentVolatileDirs 汇总本次运行应视为易失的目录, 只在入口处读环境、
// 便于判定核心保持纯函数。GOCACHE / GOTMPDIR 的取值优先级与 Go 的
// cfg.Getenv 一致 (环境变量 > go env 文件 > 默认值); 默认构建缓存根
// {os.UserCacheDir()}\go-build 由 volatileDirs 拼接。
func currentVolatileDirs() []string {
	goCache, goTmpDir := goEnvFileDirs(goEnvFile())
	if v := os.Getenv("GOCACHE"); v != "" {
		goCache = v
	}
	if v := os.Getenv("GOTMPDIR"); v != "" {
		goTmpDir = v
	}
	userCacheDir, err := os.UserCacheDir()
	if err != nil {
		userCacheDir = "" // 只在获取失败时跳过默认缓存根
	}
	return volatileDirs(os.TempDir(), goTmpDir, goCache, userCacheDir)
}

// volatileDirs 汇总不应触发自举的易失目录: 系统 Temp、GOTMPDIR、GOCACHE 与
// 默认构建缓存根 {UserCacheDir}\go-build。
// 收集规则:
//   - 去空白后为空 → 跳过
//   - GOCACHE 为 "off" (大小写不敏感) → 跳过, 它不是目录
//   - 相对路径经 filepath.Abs 按当前工作目录展开, 失败则跳过
//   - UserCacheDir 为空 (获取失败) → 不加入默认缓存根
//
// 默认缓存根只要 UserCacheDir 可用就无条件加入: 实测热缓存 go run 的 exe
// 直接落在该根下, 而子进程环境变量 GOCACHE 为空, 必须自行拼接。
// 返回顺序固定 (Temp → GOTMPDIR → GOCACHE → 默认缓存根), 允许重复, 判定不受影响。
func volatileDirs(tempDir, goTmpDir, goCache, userCacheDir string) []string {
	candidates := []string{tempDir, goTmpDir}
	if !strings.EqualFold(strings.TrimSpace(goCache), "off") {
		candidates = append(candidates, goCache)
	}
	if uc := strings.TrimSpace(userCacheDir); uc != "" {
		candidates = append(candidates, filepath.Join(uc, "go-build"))
	}
	dirs := make([]string, 0, len(candidates))
	for _, dir := range candidates {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			abs, err := filepath.Abs(dir)
			if err != nil {
				continue
			}
			dir = abs
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// goEnvFile 返回用户 go env 文件路径: GOENV 非空且不为 "off" 时用 GOENV,
// 否则 {os.UserConfigDir()}\go\env (Windows 上即 %AppData%\go\env, 注意与
// UserCacheDir 的 %LocalAppData% 区分); GOENV=off / UserConfigDir 失败返回 ""。
func goEnvFile() string {
	if file := os.Getenv("GOENV"); file != "" {
		if file == "off" {
			return ""
		}
		return file
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "go", "env")
}

// goEnvFileDirs 解析 go env 文件中的 GOCACHE / GOTMPDIR (go env -w 持久化配置)。
// 格式与 Go 的 readEnvFile 一致: KEY=VALUE 行, key 必须以 A-Z 开头
// (忽略注释/空行/非法行), 重复键最后一行为准; 值原样返回 (不做引号/变量展开)。
// 文件缺失/不可读时返回空。CRLF 行尾的 \r 会被裁掉, 避免手工编辑过的文件
// 把 \r 带进路径。
func goEnvFileDirs(file string) (goCache, goTmpDir string) {
	if file == "" {
		return "", ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" || key[0] < 'A' || key[0] > 'Z' {
			continue
		}
		switch key {
		case "GOCACHE":
			goCache = value
		case "GOTMPDIR":
			goTmpDir = value
		}
	}
	return goCache, goTmpDir
}

// isUnderDir 判断 exe 是否位于 dir 下 (dir 本身也算)。
// 两侧先 normalizePath (8.3 长名展开 + Clean + 小写), 再按
// e == d || HasPrefix(e, d+`\`) 判断, 避免 go-build2 之类前缀误判;
// 收显式参数便于表驱动测试。
func isUnderDir(exe, dir string) bool {
	e := normalizePath(exe)
	d := normalizePath(dir)
	return e == d || strings.HasPrefix(e, d+`\`)
}

// normalizePath 归一化 Windows 路径供比较: 尽力展开 8.3 短名 + Clean + 小写。
// 路径不存在时展开失败, 回退 Clean + 小写后的原值 (比较仍可能失配, 由调用方兜底)。
func normalizePath(p string) string {
	if lp := longPathName(p); lp != "" {
		p = lp
	}
	return strings.ToLower(filepath.Clean(p))
}

// longPathName 调 Win32 GetLongPathName 展开 8.3 短名 (如 ZBXCOM~1 → zbxComputer)。
// os.TempDir() 可能返回短名形式而 os.Executable() 返回长名 (或反之), 不展开
// 直接比较会失配。路径不存在等失败场景返回 "", 由调用方回退原值。
func longPathName(p string) string {
	p16, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 4096)
	n, err := syscall.GetLongPathName(p16, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || int(n) > len(buf) {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}
