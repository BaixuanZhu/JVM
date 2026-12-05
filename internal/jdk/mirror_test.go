package jdk

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"jvm/internal/paths"
)

// 本文件是镜像两道防线的用例: 下载前的 HEAD 探测 (mirrorUnusable) 与"镜像下来的文件内容不对就回退
// 官方源重下一次" (verifyZip 的失败分支)。沿用 size_test.go 的假下载源 (newFakeSource) 与最小 zip (sizeZip)。

func TestMirrorUnusable(t *testing.T) {
	body, _ := sizeZip(t, "jdk-21.0.8+15", "official-jdk")
	cases := []struct {
		name    string
		handler func(w http.ResponseWriter)
		want    string // 空 = 可用; 否则是原因里应出现的片段
	}{
		{"200, 类型与大小都对", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}, ""},
		{"200, 没给 Content-Length (没法比, 不拦)", func(w http.ResponseWriter) {}, ""},
		{"200, 回的是网页", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}, "返回的是网页"},
		{"200, 大小与元数据不符", func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)+1))
		}, "不符"},
		{"404", func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, "HTTP 404"},
		{"503", func(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }, "HTTP 503"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodHead {
					t.Errorf("探测只该发 HEAD, 实际收到 %s", r.Method)
				}
				c.handler(w)
			}))
			defer srv.Close()
			asset := sizeAsset("21.0.8+15", int64(len(body)), "")
			got := mirrorUnusable(srv.URL, asset)
			if c.want == "" && got != "" {
				t.Errorf("应判为可用, 实际: %q", got)
			}
			if c.want != "" && !strings.Contains(got, c.want) {
				t.Errorf("原因应含 %q, 实际: %q", c.want, got)
			}
		})
	}

	t.Run("元数据不知道尺寸时不比大小", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)+999))
		}))
		defer srv.Close()
		if got := mirrorUnusable(srv.URL, sizeAsset("21.0.8+15", 0, "")); got != "" {
			t.Errorf("Size 未知时不该拿 Content-Length 拦, 实际: %q", got)
		}
	})

	t.Run("连不上按不可用处理", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()
		if got := mirrorUnusable(url, sizeAsset("21.0.8+15", 0, "")); got != "连不上" {
			t.Errorf("连不上应报 %q, 实际: %q", "连不上", got)
		}
	})
}

// TestInstallMirrorBadContentFallsBack 覆盖"镜像下来的文件内容不对": 校验和不对 (同尺寸、不同内容的合法 zip)、
// 根本不是 zip (一页 HTML)。两种都删掉、回退官方源重下一次, 最终文件来自官方源且校验通过。
func TestInstallMirrorBadContentFallsBack(t *testing.T) {
	const top = "jdk-21.0.8+15"
	officialZip, officialSum := sizeZip(t, top, "official-jdk")
	tamperedZip, _ := sizeZip(t, top, "tampered-jdk") // 与官方包等长: 尺寸核对发现不了, 只有校验和能
	cases := []struct {
		name      string
		mirrorZip []byte
		wantLine  string
	}{
		{"校验和不对", tamperedZip, "镜像下载的文件有问题 (校验失败 (sha256)), 回退官方源重新下载..."},
		{"不是 zip", []byte("<html><body>404 Not Found</body></html>"), "镜像下载的文件有问题 ("},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			mirror := newFakeSource(t, c.mirrorZip, false)
			official := newFakeSource(t, officialZip, false)
			asset := sizeAsset("21.0.8+15", int64(len(officialZip)), officialSum)
			asset.ZipURL, asset.MirrorURL = official.url(), mirror.url()

			out, err := installCaptured(t, asset)
			if err != nil {
				t.Fatalf("镜像文件内容不对应回退官方源并安装成功, 实际报错: %v\n输出:\n%s", err, out)
			}
			if !strings.Contains(out, c.wantLine) {
				t.Errorf("输出应含 %q, 实际输出:\n%s", c.wantLine, out)
			}
			if mirror.getCount() != 1 || official.getCount() != 1 {
				t.Errorf("镜像 GET = %d, 官方 GET = %d, want 1 / 1", mirror.getCount(), official.getCount())
			}
			if ranges := official.rangeHeaders(); len(ranges) != 1 || ranges[0] != "" {
				t.Errorf("回退官方源应从头下载, 实际 Range 头 = %q", ranges)
			}
			assertFileBytes(t, filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip"), officialZip, "最终缓存文件 (应来自官方源)")
		})
	}
}

// TestInstallMirrorAndOfficialBothBad: 官方源的文件也不对时照常报错, 可疑的文件一个不留。
func TestInstallMirrorAndOfficialBothBad(t *testing.T) {
	const top = "jdk-21.0.8+15"
	_, officialSum := sizeZip(t, top, "official-jdk")
	badZip, _ := sizeZip(t, top, "tampered-jdk") // 两个源都是这一份, 校验和却是官方包的
	withTempJdkDirs(t)
	mirror := newFakeSource(t, badZip, false)
	official := newFakeSource(t, badZip, false)
	asset := sizeAsset("21.0.8+15", int64(len(badZip)), officialSum)
	asset.ZipURL, asset.MirrorURL = official.url(), mirror.url()

	out, err := installCaptured(t, asset)
	if err == nil || !strings.Contains(err.Error(), "校验失败") {
		t.Fatalf("两边都不对应报校验失败, 实际: %v\n输出:\n%s", err, out)
	}
	if _, statErr := os.Stat(filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip")); statErr == nil {
		t.Error("校验失败的文件不应留在缓存里")
	}
}

// TestInstallMirrorProbeSkipsMirror: 探测不通 (404 / 网页 / 大小不符) 时不向镜像发 GET, 直接走官方源。
func TestInstallMirrorProbeSkipsMirror(t *testing.T) {
	const top = "jdk-21.0.8+15"
	officialZip, officialSum := sizeZip(t, top, "official-jdk")
	cases := []struct {
		name    string
		onHead  func(w http.ResponseWriter)
		wantWhy string
	}{
		{"404", func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) }, "HTTP 404"},
		{"网页", func(w http.ResponseWriter) { w.Header().Set("Content-Type", "text/html") }, "返回的是网页"},
		{"大小不符", func(w http.ResponseWriter) {
			w.Header().Set("Content-Length", strconv.Itoa(len(officialZip)+1))
		}, fmt.Sprintf("文件大小 %d 与元数据记载的 %d 不符", len(officialZip)+1, len(officialZip))},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			mirror := newFakeSource(t, []byte("should not be downloaded"), false)
			mirror.onHead = c.onHead
			official := newFakeSource(t, officialZip, false)
			asset := sizeAsset("21.0.8+15", int64(len(officialZip)), officialSum)
			asset.ZipURL, asset.MirrorURL = official.url(), mirror.url()

			out, err := installCaptured(t, asset)
			if err != nil {
				t.Fatalf("探测不通应直连官方源并安装成功, 实际报错: %v\n输出:\n%s", err, out)
			}
			if want := fmt.Sprintf("镜像不可用 (%s), 直连官方源", c.wantWhy); !strings.Contains(out, want) {
				t.Errorf("输出应含 %q, 实际输出:\n%s", want, out)
			}
			if mirror.getCount() != 0 {
				t.Errorf("探测不通时不应向镜像发 GET, 实际 %d 次", mirror.getCount())
			}
			if official.getCount() != 1 {
				t.Errorf("官方 GET = %d, want 1", official.getCount())
			}
			assertFileBytes(t, filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip"), officialZip, "最终缓存文件 (应来自官方源)")
		})
	}
}

// TestInstallMirrorProbeOkUsesMirror: 探测通过就用镜像, 不去碰官方源。
func TestInstallMirrorProbeOkUsesMirror(t *testing.T) {
	const top = "jdk-21.0.8+15"
	zipBody, sum := sizeZip(t, top, "official-jdk")
	withTempJdkDirs(t)
	mirror := newFakeSource(t, zipBody, false)
	mirror.onHead = func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Length", strconv.Itoa(len(zipBody)))
	}
	official := newFakeSource(t, zipBody, false)
	asset := sizeAsset("21.0.8+15", int64(len(zipBody)), sum)
	asset.ZipURL, asset.MirrorURL = official.url(), mirror.url()

	out, err := installCaptured(t, asset)
	if err != nil {
		t.Fatalf("应安装成功, 实际: %v\n输出:\n%s", err, out)
	}
	if mirror.headCount() != 1 || mirror.getCount() != 1 {
		t.Errorf("镜像 HEAD = %d, GET = %d, want 1 / 1", mirror.headCount(), mirror.getCount())
	}
	if official.getCount() != 0 {
		t.Errorf("镜像可用时不应请求官方源, 实际 GET %d 次", official.getCount())
	}
	if strings.Contains(out, "镜像不可用") || strings.Contains(out, "回退") {
		t.Errorf("镜像可用时不应出现回退提示, 实际输出:\n%s", out)
	}
}
