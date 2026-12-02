package jdk

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jvm/internal/app"
	"jvm/internal/paths"
)

// withTempDataRoot 把 jdk 的落盘目录 (解压临时目录 / versions / cache) 换到临时
// 目录, 用完恢复, 不碰真实的 ~/.jvm。
func withTempDataRoot(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	origRoot, origVersions, origCache := paths.Root, paths.VersionsDir, paths.CacheDir
	paths.Root = dir
	paths.VersionsDir = filepath.Join(dir, "versions")
	paths.CacheDir = filepath.Join(dir, "cache")
	t.Cleanup(func() {
		paths.Root, paths.VersionsDir, paths.CacheDir = origRoot, origVersions, origCache
	})
}

// captureStdout 捕获 fn 执行期间写到标准输出的内容 (fmt.Print 走 os.Stdout)。
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	w.Close()
	os.Stdout = old
	return <-done
}

// TestInstallSwitchHint 用最小假 zip 走完整 Install 流程 (下载 → 校验 → 解压 →
// 落位 → 切换提示), 验证提示的 jvm use 目标: 默认发行版省略前缀, 其余带 distro@。
// 回归保护: 提示曾一律输出 `jvm use <大版本>`, 装完 microsoft@21 照着敲会切到 temurin。
func TestInstallSwitchHint(t *testing.T) {
	// 含顶层目录的最小 JDK 形状 zip (Install 从 zip 里读顶层目录名)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create("jdk-21.0.13.1-1/release")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("JAVA_VERSION=\"21.0.13.1\"\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(buf.Bytes())
	}))
	defer srv.Close()

	tests := []struct {
		name       string
		distro     string
		wantTarget string
	}{
		{"非默认发行版带 distro@ 前缀", "microsoft", "microsoft@21"},
		{"默认发行版省略前缀", "temurin", "21"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTempDataRoot(t)
			asset := &app.Asset{
				Semver:      "21.0.13.1-1",
				Major:       21,
				ZipURL:      srv.URL + "/jdk.zip",
				Checksum:    hex.EncodeToString(sum[:]),
				ReleaseName: "21.0.13.1-1",
				Distro:      tt.distro,
			}
			var installErr error
			out := captureStdout(t, func() { installErr = Install(asset, "") })
			if installErr != nil {
				t.Fatalf("Install 意外报错: %v\n输出:\n%s", installErr, out)
			}
			want := fmt.Sprintf("运行 `jvm use %s` 来切换到这个版本", tt.wantTarget)
			if !strings.Contains(out, want) {
				t.Errorf("安装提示应含 %q, 实际输出:\n%s", want, out)
			}
			// 落位目录名 {distro}-{ReleaseName}
			release := filepath.Join(paths.VersionsDir, tt.distro+"-21.0.13.1-1", "release")
			if _, err := os.Stat(release); err != nil {
				t.Errorf("版本目录落位异常 (%s): %v", release, err)
			}
		})
	}
}
