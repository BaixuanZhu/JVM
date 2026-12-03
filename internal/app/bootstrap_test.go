package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// TestIsUnderDir 表驱动验证目录包含判断 (输入均为规整形式,
// 长短名展开由 TestNormalizePathExpandsShortName 覆盖)。
func TestIsUnderDir(t *testing.T) {
	temp := `C:\Users\tester\AppData\Local\Temp`
	tests := []struct {
		name string
		exe  string
		temp string
		want bool
	}{
		{"go run 临时二进制", `C:\Users\tester\AppData\Local\Temp\go-build123\b001\exe\jvm.exe`, temp, true},
		{"Temp 根下的 exe", `C:\Users\tester\AppData\Local\Temp\jvm.exe`, temp, true},
		{"exe 即 Temp 目录本身 (边界)", temp, temp, true},
		{"大小写不敏感", `c:\users\tester\appdata\local\temp\jvm.exe`, temp, true},
		{"正斜杠归一化", `C:/Users/tester/AppData/Local/Temp/jvm.exe`, temp, true},
		{"temp 参数带尾部分隔符", `C:\Users\tester\AppData\Local\Temp\jvm.exe`, temp + `\`, true},
		{"安装目录不受影响", `D:\Program Files\jvm\jvm.exe`, temp, false},
		{"LocalAppData 程序目录不受影响", `C:\Users\tester\AppData\Local\Programs\jvm\jvm.exe`, temp, false},
		{"前缀陷阱: Temp2 不是 Temp 的子目录", `C:\Users\tester\AppData\Local\Temp2\jvm.exe`, temp, false},
		{"开发目录不受影响", `D:\code\jvm\dist\amd64\jvm.exe`, temp, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isUnderDir(tt.exe, tt.temp); got != tt.want {
				t.Errorf("isUnderDir(%q, %q) = %v, want %v", tt.exe, tt.temp, got, tt.want)
			}
		})
	}
}

// TestNormalizePathExpandsShortName 用真实存在的路径验证 8.3 短名展开:
// t.TempDir() 一定存在, 其短名形式经 normalizePath 展开后应与长名归一化一致。
func TestNormalizePathExpandsShortName(t *testing.T) {
	dir := t.TempDir() // 真实存在, GetLongPathName 才能展开
	short, err := shortPathName(dir)
	if err != nil || short == dir {
		t.Skipf("无法生成短名形式 (系统可能未启用 8.3 短名): %v", err)
	}
	gotShort, gotLong := normalizePath(short), normalizePath(dir)
	if gotShort != gotLong {
		t.Errorf("短名 %q 与长名 %q 归一化后应一致, got %q vs %q", short, dir, gotShort, gotLong)
	}
}

// TestExeInVolatileDir 表驱动验证易失根集合的纯判定核心:
// 热缓存默认根、自定义 GOCACHE、GOTMPDIR 命中, 安装目录 / go\bin / 空 exe 不命中。
func TestExeInVolatileDir(t *testing.T) {
	temp := `C:\Users\tester\AppData\Local\Temp`
	userCache := `C:\Users\tester\AppData\Local`
	dirs := []string{
		temp,
		`D:\gotmp`,
		`C:\Users\tester\AppData\Local\CustomCache`,
		filepath.Join(userCache, "go-build"),
	}
	tests := []struct {
		name string
		exe  string
		want bool
	}{
		{"热缓存默认构建缓存根", filepath.Join(userCache, "go-build", "55", "0123abcd-d", "jvm.exe"), true},
		{"自定义 GOCACHE 下的 -d 目录", `C:\Users\tester\AppData\Local\CustomCache\55\0123abcd-d\jvm.exe`, true},
		{"GOTMPDIR 下的冷缓存 exe", `D:\gotmp\go-build123\b001\exe\jvm.exe`, true},
		{"系统 Temp 下的冷缓存 exe", filepath.Join(temp, "go-build123", "b001", "exe", "jvm.exe"), true},
		{"安装目录", `D:\Program Files\jvm\jvm.exe`, false},
		{"go install 的 go\\bin", `C:\Users\tester\go\bin\jvm.exe`, false},
		{"空 exe 不视为易失", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exeInVolatileDir(tt.exe, dirs); got != tt.want {
				t.Errorf("exeInVolatileDir(%q, dirs) = %v, want %v", tt.exe, got, tt.want)
			}
		})
	}
}

// TestBootstrapEnabled 表驱动验证三层判定: env 开关 > ldflags var > 易失目录守卫。
func TestBootstrapEnabled(t *testing.T) {
	orig := Bootstrap
	t.Cleanup(func() { Bootstrap = orig })

	temp := `C:\Users\tester\AppData\Local\Temp`
	userCache := `C:\Users\tester\AppData\Local`
	customCache := `C:\Users\tester\AppData\Local\CustomCache`
	goTmp := `D:\gotmp`
	dirs := []string{temp, goTmp, customCache, filepath.Join(userCache, "go-build")}
	tests := []struct {
		name      string
		bootstrap string // ldflags 注入值
		noBootEnv string // JVM_NO_BOOTSTRAP
		exe       string // 自身 exe 路径
		want      bool
	}{
		{"发行构建 + 安装目录", "on", "", `D:\Program Files\jvm\jvm.exe`, true},
		{"发行构建 + 开发目录 (go build 源码)", "on", "", `D:\code\jvm\jvm.exe`, true},
		{"开发构建 (ldflags off)", "off", "", `D:\code\jvm\dist\amd64\jvm.exe`, false},
		{"env 显式关闭", "on", "1", `D:\Program Files\jvm\jvm.exe`, false},
		{"env 空白视为未设置", "on", "   ", `D:\Program Files\jvm\jvm.exe`, true},
		{"go run 冷缓存临时二进制被守卫拦截", "on", "", temp + `\go-build123\b001\exe\jvm.exe`, false},
		{"go run 热缓存默认构建缓存根被守卫拦截", "on", "", userCache + `\go-build\55\0123abcd-d\jvm.exe`, false},
		{"自定义 GOCACHE 下的热缓存 exe 被守卫拦截", "on", "", customCache + `\55\0123abcd-d\jvm.exe`, false},
		{"GOTMPDIR 下的冷缓存 exe 被守卫拦截", "on", "", goTmp + `\go-build42\b001\exe\jvm.exe`, false},
		{"go install 的 go\\bin 仍自举", "on", "", `C:\Users\tester\go\bin\jvm.exe`, true},
		{"前缀陷阱: go-build2 不是 go-build 的子目录", "on", "", userCache + `\go-build2\jvm.exe`, true},
		{"易失根自身 (边界)", "on", "", temp, false},
		{"exe 定位失败不阻断", "on", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Bootstrap = tt.bootstrap
			if got := bootstrapEnabled(tt.exe, tt.noBootEnv, dirs); got != tt.want {
				t.Errorf("bootstrapEnabled(%q, %q, dirs) = %v, want %v (Bootstrap=%q)",
					tt.exe, tt.noBootEnv, got, tt.want, tt.bootstrap)
			}
		})
	}
}

// TestVolatileDirs 表驱动验证易失根收集规则: 顺序、空值跳过、GOCACHE=off、
// UserCacheDir 不可用与相对路径展开。
func TestVolatileDirs(t *testing.T) {
	temp := `C:\Users\tester\AppData\Local\Temp`
	userCache := `C:\Users\tester\AppData\Local`
	defaultBuildRoot := filepath.Join(userCache, "go-build")
	absOf := func(p string) string {
		abs, err := filepath.Abs(p)
		if err != nil {
			t.Fatalf("filepath.Abs(%q) 失败: %v", p, err)
		}
		return abs
	}
	relTemp, relTmp, relCache := absOf("rel-temp"), absOf("rel-tmp"), absOf("rel-cache")
	tests := []struct {
		name         string
		tempDir      string
		goTmpDir     string
		goCache      string
		userCacheDir string
		want         []string
	}{
		{"默认根: Temp + 默认构建缓存", temp, "", "", userCache, []string{temp, defaultBuildRoot}},
		{"GOTMPDIR 与 GOCACHE 按序加入", temp, `D:\gotmp`, `D:\cache`, userCache, []string{temp, `D:\gotmp`, `D:\cache`, defaultBuildRoot}},
		{"GOCACHE=off 小写跳过", temp, "", "off", userCache, []string{temp, defaultBuildRoot}},
		{"GOCACHE=OFF 大写同样跳过", temp, "", "OFF", userCache, []string{temp, defaultBuildRoot}},
		{"空值全部跳过", "", "", "", "", []string{}},
		{"UserCacheDir 为空只保留 Temp", temp, "", "", "", []string{temp}},
		{"相对路径按工作目录展开", "rel-temp", "rel-tmp", "rel-cache", "", []string{relTemp, relTmp, relCache}},
		{"首尾空白裁剪", "  " + temp + "  ", "", "", "", []string{temp}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := volatileDirs(tt.tempDir, tt.goTmpDir, tt.goCache, tt.userCacheDir)
			if !slices.Equal(got, tt.want) {
				t.Errorf("volatileDirs(%q, %q, %q, %q) =\n  %q\nwant\n  %q",
					tt.tempDir, tt.goTmpDir, tt.goCache, tt.userCacheDir, got, tt.want)
			}
		})
	}
}

// TestGoEnvFileDirs 验证 go env 文件解析: 只取 GOCACHE / GOTMPDIR, 重复键后者
// 生效、CRLF 裁 \r、注释/无效行/小写键忽略、值原样保留、文件缺失与空路径返回空。
func TestGoEnvFileDirs(t *testing.T) {
	dir := t.TempDir()
	tests := []struct {
		name       string
		content    string
		create     bool
		wantCache  string
		wantTmpDir string
	}{
		{
			name:       "GOCACHE 与 GOTMPDIR 基本解析",
			content:    "GOCACHE=C:\\cache\\go-build\nGOTMPDIR=D:\\tmp\n",
			create:     true,
			wantCache:  `C:\cache\go-build`,
			wantTmpDir: `D:\tmp`,
		},
		{
			name:       "重复键最后一行生效",
			content:    "GOCACHE=C:\\first\nGOCACHE=C:\\second\nGOTMPDIR=D:\\first-tmp\nGOTMPDIR=D:\\second-tmp\n",
			create:     true,
			wantCache:  `C:\second`,
			wantTmpDir: `D:\second-tmp`,
		},
		{
			name:       "CRLF 行尾裁掉 \\r",
			content:    "GOCACHE=C:\\crlf\r\nGOTMPDIR=D:\\crlf-tmp\r\n",
			create:     true,
			wantCache:  `C:\crlf`,
			wantTmpDir: `D:\crlf-tmp`,
		},
		{
			name:       "注释/无效行/小写键忽略",
			content:    "# GOCACHE=C:\\commented\nGOCACHE=C:\\real\nnoequals\n=value\n GOCACHE=C:\\leading-space\nGOTMPDIR=\nGO111MODULE=on\n",
			create:     true,
			wantCache:  `C:\real`,
			wantTmpDir: "",
		},
		{
			name:      "值中的空格原样保留",
			content:   "GOCACHE=C:\\Program Files\\go-build\n",
			create:    true,
			wantCache: `C:\Program Files\go-build`,
		},
		{
			name:       "GOTMPDIR 空值视为未设置",
			content:    "GOTMPDIR=\n",
			create:     true,
			wantCache:  "",
			wantTmpDir: "",
		},
		{
			name:      "GOCACHE=off 原样返回 (由 volatileDirs 跳过)",
			content:   "GOCACHE=off\n",
			create:    true,
			wantCache: "off",
		},
		{
			name:       "文件缺失返回空",
			create:     false,
			wantCache:  "",
			wantTmpDir: "",
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(dir, fmt.Sprintf("goenv-%d", i))
			if tt.create {
				if err := os.WriteFile(file, []byte(tt.content), 0o600); err != nil {
					t.Fatalf("写临时 go env 文件失败: %v", err)
				}
			}
			gotCache, gotTmpDir := goEnvFileDirs(file)
			if gotCache != tt.wantCache || gotTmpDir != tt.wantTmpDir {
				t.Errorf("goEnvFileDirs(%q) = (%q, %q), want (%q, %q)",
					file, gotCache, gotTmpDir, tt.wantCache, tt.wantTmpDir)
			}
		})
	}

	// 空 file 参数直接返回空, 不读默认位置。
	if gotCache, gotTmpDir := goEnvFileDirs(""); gotCache != "" || gotTmpDir != "" {
		t.Errorf("goEnvFileDirs(\"\") = (%q, %q), want (\"\", \"\")", gotCache, gotTmpDir)
	}
}

// TestCurrentVolatileDirs 验证三层来源合并: 环境变量覆盖 go env 文件值,
// GOENV=off 时文件值不参与 (t.Setenv 与 t.Parallel 互斥, 本测试不并行)。
func TestCurrentVolatileDirs(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, "goenv")
	fileCache := filepath.Join(dir, "file-cache")
	fileTmp := filepath.Join(dir, "file-tmp")
	content := "GOCACHE=" + fileCache + "\nGOTMPDIR=" + fileTmp + "\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("写临时 go env 文件失败: %v", err)
	}

	t.Setenv("GOENV", envFile)
	envCache := filepath.Join(dir, "env-cache")
	envTmp := filepath.Join(dir, "env-tmp")
	t.Setenv("GOCACHE", envCache)
	t.Setenv("GOTMPDIR", envTmp)

	dirs := currentVolatileDirs()
	if !hasDir(dirs, envCache) {
		t.Errorf("环境变量 GOCACHE=%q 应出现在易失根中: %q", envCache, dirs)
	}
	if !hasDir(dirs, envTmp) {
		t.Errorf("环境变量 GOTMPDIR=%q 应出现在易失根中: %q", envTmp, dirs)
	}
	if hasDir(dirs, fileCache) {
		t.Errorf("环境变量 GOCACHE 应覆盖 go env 文件值, 但出现 %q: %q", fileCache, dirs)
	}
	if hasDir(dirs, fileTmp) {
		t.Errorf("环境变量 GOTMPDIR 应覆盖 go env 文件值, 但出现 %q: %q", fileTmp, dirs)
	}

	// GOENV=off 关闭 go env 文件; 环境变量清空后文件值不应再出现。
	t.Setenv("GOENV", "off")
	t.Setenv("GOCACHE", "")
	t.Setenv("GOTMPDIR", "")
	dirs = currentVolatileDirs()
	if hasDir(dirs, fileCache) || hasDir(dirs, fileTmp) {
		t.Errorf("GOENV=off 时不应读取 go env 文件值: %q", dirs)
	}
}

// hasDir 判断易失根集合 (归一化后) 是否包含指定目录 (测试辅助)。
func hasDir(dirs []string, want string) bool {
	w := normalizePath(want)
	for _, dir := range dirs {
		if normalizePath(dir) == w {
			return true
		}
	}
	return false
}

// shortPathName 取路径的 8.3 短名形式 (测试辅助)。
func shortPathName(p string) (string, error) {
	p16, err := syscall.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, 4096)
	n, err := syscall.GetShortPathName(p16, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return "", err
	}
	return syscall.UTF16ToString(buf[:n]), nil
}
