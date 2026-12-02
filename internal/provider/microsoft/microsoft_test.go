package microsoft

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 2026-11 重发包的真实哈希: 原包 (11-18) 与修复 cacerts 的重发包 (11-27)。
// 两者在 CDN 上 zip 同名, 靠 aka.ms 标签 (21.0.13.1 / 21.0.13.1-1) 各取各的旁路。
const (
	originalSHA256 = "071c10e8e7fa62cfef83137b152f5f40e37012dd48e4d5586c5125667cf0b8de"
	respunSHA256   = "206e1fff36e6651cf3317901f185b66e755b4a4cbac916260b3595444deb5452"
)

// TestExtractVersionFromFilename 验证从 aka.ms 最终 URL 路径解析版本号。
// 路径形如 microsoft-jdk-21.0.12-windows-x64.zip (可能带 CDN 前缀路径),
// 后缀按目标架构 (-windows-x64 / -windows-aarch64) 剥离。
func TestExtractVersionFromFilename(t *testing.T) {
	tests := []struct {
		name string
		path string
		arch string
		want string
	}{
		{"纯文件名", "microsoft-jdk-21.0.12-windows-x64.zip", "x64", "21.0.12"},
		{"带 CDN 前缀路径", "/download/pr/abc/def/microsoft-jdk-21.0.12-windows-x64.zip", "x64", "21.0.12"},
		{"JDK 11", "microsoft-jdk-11.0.32-windows-x64.zip", "x64", "11.0.32"},
		{"JDK 17", "microsoft-jdk-17.0.20-windows-x64.zip", "x64", "17.0.20"},
		{"JDK 25", "microsoft-jdk-25.0.4-windows-x64.zip", "x64", "25.0.4"},
		{"重发标签", "microsoft-jdk-21.0.13.1-1-windows-x64.zip", "x64", "21.0.13.1-1"},
		// aarch64 架构
		{"aarch64 纯文件名", "microsoft-jdk-21.0.12-windows-aarch64.zip", "aarch64", "21.0.12"},
		{"aarch64 带 CDN 前缀", "/download/pr/abc/def/microsoft-jdk-17.0.20-windows-aarch64.zip", "aarch64", "17.0.20"},
		{"aarch64 JDK 11", "microsoft-jdk-11.0.32-windows-aarch64.zip", "aarch64", "11.0.32"},
		// 边界 / 非法
		{"无前缀", "21.0.12-windows-x64.zip", "x64", ""},
		{"空串", "", "x64", ""},
		{"只有前缀", "microsoft-jdk-", "x64", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractVersionFromFilename(tt.path, tt.arch); got != tt.want {
				t.Errorf("extractVersionFromFilename(%q, %q) = %q, want %q", tt.path, tt.arch, got, tt.want)
			}
		})
	}
}

// TestConfigure 验证 Configure 设置目标架构 (含别名与非法值回退),
// 并在结束后恢复包级状态, 不污染其他测试。
func TestConfigure(t *testing.T) {
	origArch := arch
	t.Cleanup(func() { arch = origArch })

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"合法 x64", "x64", "x64"},
		{"合法 aarch64", "aarch64", "aarch64"},
		{"别名 amd64", "amd64", "x64"},
		{"别名 arm64", "arm64", "aarch64"},
		{"带空格", "  aarch64  ", "aarch64"},
		{"非法回退 x64", "riscv", "x64"},
		{"空值保持默认", "", "x64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arch = "x64" // 每个子用例从已知状态开始
			microsoft{}.Configure(tt.in, "https://ignored.mirror")
			if arch != tt.want {
				t.Errorf("Configure(%q) 后 arch = %q, want %q", tt.in, arch, tt.want)
			}
		})
	}
}

// TestIsSupportedLTS 验证 LTS 版本判定。
func TestIsSupportedLTS(t *testing.T) {
	supported := []int{11, 17, 21, 25}
	notSupported := []int{8, 9, 10, 12, 16, 18, 22, 23, 24, 26}
	for _, v := range supported {
		if !isSupportedLTS(v) {
			t.Errorf("isSupportedLTS(%d) = false, want true", v)
		}
	}
	for _, v := range notSupported {
		if isSupportedLTS(v) {
			t.Errorf("isSupportedLTS(%d) = true, want false", v)
		}
	}
}

// TestNameAndDisplayName 验证核心标识方法。
func TestNameAndDisplayName(t *testing.T) {
	p := microsoft{}
	if p.Name() != "microsoft" {
		t.Errorf("Name() = %q, want %q", p.Name(), "microsoft")
	}
	if p.DisplayName() != "Microsoft Build of OpenJDK" {
		t.Errorf("DisplayName() = %q, want %q", p.DisplayName(), "Microsoft Build of OpenJDK")
	}
}

// TestAvailable 验证写死的 LTS 列表 (Microsoft 无可用版本 API)。
func TestAvailable(t *testing.T) {
	p := microsoft{}
	releases, err := p.Available()
	if err != nil {
		t.Fatalf("Available() 意外报错: %v", err)
	}
	if len(releases) != len(ltsReleases) {
		t.Fatalf("Available() 返回 %d 个, want %d", len(releases), len(ltsReleases))
	}
	for _, r := range releases {
		if !r.LTS {
			t.Errorf("大版本 %d 应为 LTS", r.Major)
		}
	}
}

// TestErrVersionNotFoundIsComparable 验证哨兵错误能被 errors.Is 识别。
// 回归保护: resolveRedirect 里 http.Client 会把 CheckRedirect 返回的错误
// 包进 *url.Error, 必须用 errors.Is 而非 == 比较 (曾因此导致 bing.com
// 跳转的错误信息泄漏内部 URL)。
func TestErrVersionNotFoundIsComparable(t *testing.T) {
	// 哨兵自身
	if !errors.Is(errVersionNotFound, errVersionNotFound) {
		t.Error("errors.Is(errVersionNotFound, errVersionNotFound) 应为 true")
	}
	// 被 fmt.Errorf %w 包装后仍可识别 (模拟生产代码的包装路径)
	wrapped := fmt.Errorf("包装: %w", errVersionNotFound)
	if !errors.Is(wrapped, errVersionNotFound) {
		t.Error("被 %w 包装后 errors.Is 仍应识别哨兵错误")
	}
}

// newFakeAKA 起一个模拟 aka.ms + CDN 的 httptest 服务器并把短链根指过去, 复现
// 2026-11 重发包的链路形态: 大版本短链 → aka.ms 上带重发序号的标签 (21.0.13.1-1)
// → CDN 上与原包同名的 zip; 两个包的旁路文件各归各的标签。
func newFakeAKA(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirect := func(to string) {
			http.Redirect(w, r, to, http.StatusMovedPermanently)
		}
		switch r.URL.Path {
		// JDK 21: 大版本短链当前指向重发包; 原包仍可按标签精确访问
		case "/download-jdk/microsoft-jdk-21-windows-x64.zip":
			redirect("/download-jdk/microsoft-jdk-21.0.13.1-1-windows-x64.zip")
		case "/download-jdk/microsoft-jdk-21.0.13.1-1-windows-x64.zip":
			redirect("/cdn/new/microsoft-jdk-21.0.13.1-windows-x64.zip")
		case "/download-jdk/microsoft-jdk-21.0.13.1-windows-x64.zip":
			redirect("/cdn/old/microsoft-jdk-21.0.13.1-windows-x64.zip")
		case "/download-jdk/microsoft-jdk-21.0.13.1-1-windows-x64.zip.sha256sum.txt":
			fmt.Fprintf(w, "%s  microsoft-jdk-21.0.13.1-windows-x64.zip\n", respunSHA256)
		case "/download-jdk/microsoft-jdk-21.0.13.1-windows-x64.zip.sha256sum.txt":
			fmt.Fprintf(w, "%s  microsoft-jdk-21.0.13.1-windows-x64.zip\n", originalSHA256)
		// JDK 17: 标签与 CDN 文件名版本对不上的异常链路
		case "/download-jdk/microsoft-jdk-17-windows-x64.zip":
			redirect("/download-jdk/microsoft-jdk-17.0.99-1-windows-x64.zip")
		case "/download-jdk/microsoft-jdk-17.0.99-1-windows-x64.zip":
			redirect("/cdn/odd/microsoft-jdk-17.0.21.1-windows-x64.zip")
		// JDK 22: 不存在的版本, aka.ms 跳 bing
		case "/download-jdk/microsoft-jdk-22-windows-x64.zip":
			http.Redirect(w, r, "https://www.bing.com/", http.StatusFound)
		default:
			if strings.HasPrefix(r.URL.Path, "/cdn/") {
				fmt.Fprint(w, "zip")
				return
			}
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	// 短链根指向假服务器; 用完恢复, 不污染其他测试
	origBase := akaBase
	akaBase = srv.URL + "/download-jdk"
	t.Cleanup(func() { akaBase = origBase })
	return srv
}

// TestProbeRespunLabel 验证重发包链路: 大版本短链经 aka.ms 的重发标签 (21.0.13.1-1)
// 落到与原包同名的 CDN zip, 版本号与校验值都取自重发标签而非文件名版本。
// 回归保护: 2026-11-27 Microsoft 重发全部 LTS 包后, 按文件名版本取旁路拿到的是
// 原包哈希, 所有 microsoft@<大版本> 安装的 SHA256 校验全部失败。
func TestProbeRespunLabel(t *testing.T) {
	srv := newFakeAKA(t)

	a, err := microsoft{}.probe("21", 21)
	if err != nil {
		t.Fatalf("probe(\"21\") 意外报错: %v", err)
	}
	if a.Semver != "21.0.13.1-1" || a.ReleaseName != "21.0.13.1-1" {
		t.Errorf("重发包版本号 = %q / %q, 想取 aka.ms 标签 21.0.13.1-1", a.Semver, a.ReleaseName)
	}
	if a.Checksum != respunSHA256 {
		t.Errorf("重发包校验值 = %s, 想按标签 -1 取到的新包哈希 %s", a.Checksum, respunSHA256)
	}
	if want := srv.URL + "/cdn/new/microsoft-jdk-21.0.13.1-windows-x64.zip"; a.ZipURL != want {
		t.Errorf("ZipURL = %q, 想 %q", a.ZipURL, want)
	}
}

// TestProbeExactLabels 验证按标签精确指定: 原包 (21.0.13.1) 与重发包 (21.0.13.1-1)
// 各取各的校验值 —— 两个包上游都在, 用户点哪个装哪个。
func TestProbeExactLabels(t *testing.T) {
	srv := newFakeAKA(t)
	tests := []struct {
		input      string
		wantVer    string
		wantZip    string
		wantSHA256 string
	}{
		{"21.0.13.1", "21.0.13.1", "/cdn/old/microsoft-jdk-21.0.13.1-windows-x64.zip", originalSHA256},
		{"21.0.13.1-1", "21.0.13.1-1", "/cdn/new/microsoft-jdk-21.0.13.1-windows-x64.zip", respunSHA256},
	}
	for _, tt := range tests {
		a, err := microsoft{}.probe(tt.input, 21)
		if err != nil {
			t.Fatalf("probe(%q) 意外报错: %v", tt.input, err)
		}
		if a.ReleaseName != tt.wantVer || a.Checksum != tt.wantSHA256 || a.ZipURL != srv.URL+tt.wantZip {
			t.Errorf("probe(%q) = 版本 %q / 校验 %s / URL %q, 想 %q / %s / %s",
				tt.input, a.ReleaseName, a.Checksum, a.ZipURL, tt.wantVer, tt.wantSHA256, srv.URL+tt.wantZip)
		}
	}
}

// TestResolveRedirectLabelMismatch 验证 aka.ms 标签与 CDN 文件名版本对不上时报错
// 而不是硬猜 (猜错等于拿别的包的哈希来校验)。
func TestResolveRedirectLabelMismatch(t *testing.T) {
	newFakeAKA(t)
	if _, _, err := resolveRedirect("17", "x64"); err == nil {
		t.Fatal("标签 17.0.99-1 与文件名版本 17.0.21.1 对不上, 应报错")
	}
}

// TestResolveRedirectVersionNotFound 验证 aka.ms 跳 bing.com 时报「版本不存在」,
// 且 CheckRedirect 先于跟随执行, 不会真的向 bing 发请求。
func TestResolveRedirectVersionNotFound(t *testing.T) {
	newFakeAKA(t)
	_, _, err := resolveRedirect("22", "x64")
	if err == nil || !strings.Contains(err.Error(), "Microsoft 没有 22 版本") {
		t.Errorf("不存在的版本应报「版本不存在」, 实际: %v", err)
	}
}

// TestReleaseLabel 覆盖标签与文件名版本的一致性判据。
func TestReleaseLabel(t *testing.T) {
	tests := []struct {
		label, file string
		want        bool
	}{
		{"21.0.13.1", "21.0.13.1", true},
		{"21.0.13.1-1", "21.0.13.1", true},  // 重发序号
		{"21.0.13.1-12", "21.0.13.1", true}, // 序号多位
		{"21.0.13.1-", "21.0.13.1", false},  // 序号缺失
		{"21.0.13.1-a", "21.0.13.1", false}, // 序号非数字
		{"21.0.13.1-1-2", "21.0.13.1", false},
		{"21.0.14", "21.0.13.1", false},
		{"21.0.13", "21.0.13.1", false}, // 仅为文件名版本的前缀不算
		{"", "21.0.13.1", false},
	}
	for _, tt := range tests {
		if got := releaseLabel(tt.label, tt.file); got != tt.want {
			t.Errorf("releaseLabel(%q, %q) = %v, want %v", tt.label, tt.file, got, tt.want)
		}
	}
}
