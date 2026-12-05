package jdk

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"jvm/internal/app"
	"jvm/internal/paths"
)

// 本文件是 Asset.Size 尺寸护栏的用例: 没有校验和的包下载后的硬闸门 (R2)、有校验和的
// 包的提示 (R2)、cacheHit 的字节数核对 (R3)、Size 已知时省掉 HEAD (R4)、与断点续传的
// 关系 (R5)。全部离线: 下载源是 httptest 假服务器, 包是内存里构造的最小 zip; 落盘目录
// 与输出沿用 cache_test.go / install_test.go 的搭法 (withTempJdkDirs / captureStdout)。

// sizeZip 构造一个内含 {topFolder}/readme.txt (内容 content) 的 zip, 返回字节与
// sha256 (十六进制)。条目用 Store (不压缩) 落盘, zip 的字节数只取决于条目名与内容
// 长度, 所以内容等长的两个 zip 字节数必然相等, 可以造出"同尺寸、不同内容"的镜像包
// 与官方包。
func sizeZip(t *testing.T, topFolder, content string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: topFolder + "/readme.txt", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}

// fakeSource 是 httptest 假下载源 (镜像或官方): GET 回 body, 记录收到的 HEAD / GET
// 次数与每个 GET 的 Range 头。resume 为 true 时支持 Range 续传 (回 206)。
type fakeSource struct {
	srv    *httptest.Server
	body   []byte
	resume bool

	head int32
	gets int32

	// onHead 非 nil 时 HEAD 请求交给它应答 (镜像探测的用例要回 404 / 网页 / 指定大小); 为 nil 时回 200、不带响应头。
	onHead func(w http.ResponseWriter)

	mu     sync.Mutex
	ranges []string // 每个 GET 的 Range 头, 没带时记为空串
}

// newFakeSource 起一个假下载源, 测试结束自动关闭。
func newFakeSource(t *testing.T, body []byte, resume bool) *fakeSource {
	t.Helper()
	src := &fakeSource{body: body, resume: resume}
	src.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			atomic.AddInt32(&src.head, 1)
			if src.onHead != nil {
				src.onHead(w)
				return
			}
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			atomic.AddInt32(&src.gets, 1)
			rng := r.Header.Get("Range")
			src.mu.Lock()
			src.ranges = append(src.ranges, rng)
			src.mu.Unlock()
			if start, ok := rangeStart(rng); ok && src.resume && start > 0 && start < int64(len(src.body)) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, int64(len(src.body))-1, int64(len(src.body))))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(src.body[start:])
				return
			}
			_, _ = w.Write(src.body)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(src.srv.Close)
	return src
}

func (s *fakeSource) url() string { return s.srv.URL + "/jdk.zip" }

func (s *fakeSource) headCount() int32 { return atomic.LoadInt32(&s.head) }

func (s *fakeSource) getCount() int32 { return atomic.LoadInt32(&s.gets) }

// rangeHeaders 返回每个 GET 收到的 Range 头 (没带时为空串) 的副本。
func (s *fakeSource) rangeHeaders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ranges...)
}

// rangeStart 解析 "bytes=N-" 形式的 Range 头并返回 N; 不是这个形式时 ok 为 false。
func rangeStart(rng string) (int64, bool) {
	var n int64
	if _, err := fmt.Sscanf(rng, "bytes=%d-", &n); err != nil {
		return 0, false
	}
	return n, true
}

// sizeAsset 构造用例里的 Asset: 目录名 fake-{release}。ZipURL / MirrorURL 由调用方填。
func sizeAsset(release string, size int64, checksum string) *app.Asset {
	return &app.Asset{
		Semver: release, Major: 21, Distro: "fake", ReleaseName: release,
		Size: size, Checksum: checksum,
	}
}

// installCaptured 跑一次 Install 并捕获标准输出。数据目录的隔离由调用方负责
// (withTempJdkDirs), 同一个用例里要装多次时才能共用缓存。
func installCaptured(t *testing.T, asset *app.Asset) (string, error) {
	t.Helper()
	var err error
	out := captureStdout(t, func() { err = Install(asset, "fake") })
	return out, err
}

// assertFileBytes 断言 path 的内容恰好是 want。
func assertFileBytes(t *testing.T, path string, want []byte, what string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s 读取失败: %v", what, err)
		return
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s 内容不符: 期望 %d 字节, 实际 %d 字节", what, len(want), len(got))
	}
}

// assertGone 断言 path 不存在。
func assertGone(t *testing.T, path, what string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("%s 应不存在: %s (stat err = %v)", what, path, err)
	}
}

// TestNeedsSizeGate 验证闸门的适用范围: 只有"没有校验和且 Size 已知"的包才以尺寸为
// 下载后的硬闸门。
func TestNeedsSizeGate(t *testing.T) {
	cases := []struct {
		name     string
		checksum string
		size     int64
		want     bool
	}{
		{"无校验和, Size 已知", "", 100, true},
		{"无校验和, Size 为 0", "", 0, false},
		{"无校验和, Size 为负", "", -1, false},
		{"有校验和, Size 已知", "abc123", 100, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := needsSizeGate(&app.Asset{Checksum: c.checksum, Size: c.size}); got != c.want {
				t.Errorf("needsSizeGate = %v, want %v", got, c.want)
			}
		})
	}
}

// TestSizeGate 直接验证闸门函数的契约 (不经 Install): 无需核对或尺寸相符时不动文件;
// 不符时最终文件与 .part 都被删除, 错误里带期望与实际字节数。经 Install 的用例里,
// 官方源随后下载成功会覆盖同名文件, 分不出"已删除"与"被覆盖", 所以删除动作在这里断言。
func TestSizeGate(t *testing.T) {
	cases := []struct {
		name    string
		asset   *app.Asset
		wantErr string // 期望出现在错误里的片段; 空表示应返回 nil
		keep    bool   // 闸门执行后最终文件与 .part 是否应保留
		missing bool   // 不创建最终文件, 模拟下载后文件不在
	}{
		{"无需核对: 有校验和", &app.Asset{Checksum: "abc123", Size: 100}, "", true, false},
		{"无需核对: Size 为 0", &app.Asset{Size: 0}, "", true, false},
		{"无需核对: Size 为负", &app.Asset{Size: -1}, "", true, false},
		{"尺寸相符", &app.Asset{Size: 5}, "", true, false},
		{"尺寸不符", &app.Asset{Size: 6}, "文件尺寸不符 (期望 6 字节, 实际 5 字节)", false, false},
		{"最终文件不存在则不放行", &app.Asset{Size: 6}, "读取下载文件大小失败", false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "jdk.zip")
			// .part 一并放着: 断言闸门的删除不依赖"改名后 .part 已不存在"这个前提。
			if err := os.WriteFile(dest+".part", []byte("123"), 0o644); err != nil {
				t.Fatal(err)
			}
			if !c.missing {
				if err := os.WriteFile(dest, []byte("12345"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			err := sizeGate(dest, c.asset)
			switch {
			case c.wantErr == "" && err != nil:
				t.Errorf("sizeGate 不应报错, 实际: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Errorf("sizeGate 错误应含 %q, 实际: %v", c.wantErr, err)
			}
			if c.missing {
				return
			}
			if c.keep {
				if info, statErr := os.Stat(dest); statErr != nil || info.Size() != 5 {
					t.Errorf("无需核对或尺寸相符时最终文件应原样保留, stat err = %v", statErr)
				}
				if _, statErr := os.Stat(dest + ".part"); statErr != nil {
					t.Errorf("无需核对或尺寸相符时 .part 不应被动, stat err = %v", statErr)
				}
				return
			}
			assertGone(t, dest, "尺寸不符的最终文件")
			assertGone(t, dest+".part", ".part")
		})
	}
}

// TestInstallSizeGateMirrorFallback 验证 R2 的镜像分支: 没有校验和、Size 已知的包,
// 镜像回的字节数与 Size 不符 (少于或多于) 时删除文件、提示一行、回退官方源, 最终文件
// 来自官方且尺寸正确。两个假包都是合法 zip, 没有这道闸门时镜像那份会被当成完整的装进去。
func TestInstallSizeGateMirrorFallback(t *testing.T) {
	const top = "jdk-21.0.8+15"
	shortZip, _ := sizeZip(t, top, "short")
	officialZip, _ := sizeZip(t, top, "official-jdk")
	longZip, _ := sizeZip(t, top, "a much longer payload inside the zip")
	cases := []struct {
		name      string
		mirrorZip []byte
	}{
		{"镜像少字节", shortZip},
		{"镜像多字节", longZip},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			mirror := newFakeSource(t, c.mirrorZip, false)
			official := newFakeSource(t, officialZip, false)
			asset := sizeAsset("21.0.8+15", int64(len(officialZip)), "") // 没有校验和: Size 是唯一的完整性依据
			asset.ZipURL, asset.MirrorURL = official.url(), mirror.url()

			out, err := installCaptured(t, asset)
			if err != nil {
				t.Fatalf("镜像尺寸不符应回退官方源并安装成功, 实际报错: %v\n输出:\n%s", err, out)
			}
			wantLine := fmt.Sprintf("镜像文件尺寸不符 (期望 %d 字节, 实际 %d 字节), 回退官方源", len(officialZip), len(c.mirrorZip))
			if !strings.Contains(out, wantLine) {
				t.Errorf("输出应含提示 %q, 实际输出:\n%s", wantLine, out)
			}
			// 官方源过了闸门: 不给"本地安装"的出路提示, 那一行只在官方源也没过闸门时才出现。
			if strings.Contains(out, "本地安装") {
				t.Errorf("官方源通过尺寸核对后不应提示本地安装, 实际输出:\n%s", out)
			}
			if mirror.getCount() != 1 || official.getCount() != 1 {
				t.Errorf("镜像 GET = %d, 官方 GET = %d, want 1 / 1", mirror.getCount(), official.getCount())
			}
			// 官方源从头下载: 镜像的可疑字节一个都不留, 不带着 Range 续传。
			if ranges := official.rangeHeaders(); len(ranges) != 1 || ranges[0] != "" {
				t.Errorf("回退官方源应从头下载, 实际 Range 头 = %q", ranges)
			}
			cacheFile := filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip")
			assertFileBytes(t, cacheFile, officialZip, "最终缓存文件 (应来自官方源)")
			assertGone(t, cacheFile+".part", ".part")
			assertFileBytes(t, filepath.Join(paths.VersionsDir, "fake-21.0.8+15", "readme.txt"), []byte("official-jdk"), "落位文件 (应来自官方源)")
		})
	}
}

// TestInstallSizeGateOfficialMismatch 验证 R2 的官方分支: 没有校验和、Size 已知的包,
// 官方源回的字节数与 Size 不符 (少于或多于) 时报错, 缓存文件与 .part 都不存在, 没有
// 进入解压, 并给一行本地安装的出路提示 (默认发行版不带 distro@ 前缀)。覆盖直连, 以及
// "镜像也不符、回退到官方后仍不符"两条来路。
func TestInstallSizeGateOfficialMismatch(t *testing.T) {
	const top = "jdk-17.0.12+7"
	shortZip, _ := sizeZip(t, top, "short")
	midZip, _ := sizeZip(t, top, "medium-size")
	longZip, _ := sizeZip(t, top, "a much longer payload inside the zip")
	cases := []struct {
		name      string
		served    []byte // 官方源实际回的
		want      int64  // 元数据声称的 Size
		mirrorZip []byte // 非空时先走镜像 (同样不符)
		distro    string // 非空时替换 asset.Distro, 验证出路提示里 distro@ 前缀的有无
	}{
		{"直连, 官方少字节", shortZip, int64(len(longZip)), nil, ""},
		{"直连, 官方多字节", longZip, int64(len(shortZip)), nil, ""},
		{"镜像不符, 官方仍不符", midZip, int64(len(longZip)), shortZip, ""},
		{"直连, 默认发行版省略前缀", shortZip, int64(len(longZip)), nil, app.DefaultDistro},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			official := newFakeSource(t, c.served, false)
			asset := sizeAsset("17.0.12+7", c.want, "")
			if c.distro != "" {
				asset.Distro = c.distro
			}
			asset.ZipURL = official.url()
			if c.mirrorZip != nil {
				asset.MirrorURL = newFakeSource(t, c.mirrorZip, false).url()
			}

			out, err := installCaptured(t, asset)
			if err == nil {
				t.Fatalf("官方源尺寸不符应报错, 实际安装成功\n输出:\n%s", out)
			}
			wantMsg := fmt.Sprintf("文件尺寸不符 (期望 %d 字节, 实际 %d 字节)", c.want, len(c.served))
			if !strings.Contains(err.Error(), wantMsg) {
				t.Errorf("错误应含 %q, 实际: %v", wantMsg, err)
			}
			// 出路提示恰好一行: 镜像不符的那一行只说回退官方源, 不带本地安装的命令。
			wantTarget := "fake@17.0.12+7"
			if c.distro == app.DefaultDistro {
				wantTarget = "17.0.12+7"
			}
			wantHint := fmt.Sprintf("可手动下载安装包后本地安装: jvm install %s <zip文件>", wantTarget)
			if got := strings.Count(out, wantHint); got != 1 {
				t.Errorf("输出应恰好一次含出路提示 %q, 实际 %d 次, 输出:\n%s", wantHint, got, out)
			}
			cacheFile := filepath.Join(paths.CacheDir, "fake-17.0.12+7.zip")
			assertGone(t, cacheFile, "尺寸不符后的缓存文件")
			assertGone(t, cacheFile+".part", ".part")
			if strings.Contains(out, "解压中") {
				t.Errorf("尺寸不符不应进入解压, 实际输出:\n%s", out)
			}
			assertGone(t, filepath.Join(paths.VersionsDir, "fake-17.0.12+7"), "版本目录")
		})
	}
}

// TestInstallSizeGateMirrorUsed 验证镜像与官方都回正确尺寸时用镜像、不请求官方 (Size
// 已知, 连 HEAD 也不发), 且输出里没有任何尺寸相关的提示。
func TestInstallSizeGateMirrorUsed(t *testing.T) {
	withTempJdkDirs(t)
	const top = "jdk-21.0.8+15"
	mirrorZip, _ := sizeZip(t, top, "MIRROR")
	officialZip, _ := sizeZip(t, top, "OFFICI")
	if len(mirrorZip) != len(officialZip) {
		t.Fatalf("测试夹具要求两个包字节数相等, 实际 %d / %d", len(mirrorZip), len(officialZip))
	}
	mirror := newFakeSource(t, mirrorZip, false)
	official := newFakeSource(t, officialZip, false)
	asset := sizeAsset("21.0.8+15", int64(len(officialZip)), "")
	asset.ZipURL, asset.MirrorURL = official.url(), mirror.url()

	out, err := installCaptured(t, asset)
	if err != nil {
		t.Fatalf("Install 意外报错: %v\n输出:\n%s", err, out)
	}
	if official.headCount() != 0 || official.getCount() != 0 {
		t.Errorf("应直接用镜像, 官方源不应收到任何请求, 实际 HEAD = %d, GET = %d", official.headCount(), official.getCount())
	}
	if mirror.getCount() != 1 {
		t.Errorf("镜像 GET = %d, want 1", mirror.getCount())
	}
	assertFileBytes(t, filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip"), mirrorZip, "缓存文件 (应来自镜像)")
	assertFileBytes(t, filepath.Join(paths.VersionsDir, "fake-21.0.8+15", "readme.txt"), []byte("MIRROR"), "落位文件 (应来自镜像)")
	if hasSizeNotice(out) {
		t.Errorf("尺寸相符不应有尺寸提示, 实际输出:\n%s", out)
	}
}

// hasSizeNotice 报告输出里有没有尺寸相关的提示。按提示原文认, 不拿"尺寸"两个字当标记: 没有官方
// 校验和的包在校验那一步输出的提示 (noChecksumNotice) 里也有这两个字。
func hasSizeNotice(out string) bool {
	return strings.Contains(out, "尺寸不符") || strings.Contains(out, "尺寸与元数据不符")
}

// TestInstallSizeNoticeWithChecksum 验证 R2 的另一半: 有校验和的包以校验和为准。
// 尺寸不符但校验和一致时照常安装并提示一行; 校验和不符时仍走原来的校验失败路径
// (与尺寸是否相符无关), 且不会输出"校验和一致"的提示。顺带验证 R4: Size 已知时
// "大小约 X MB" 直接取 Size, 官方源收不到 HEAD。
func TestInstallSizeNoticeWithChecksum(t *testing.T) {
	const top = "jdk-21.0.8+15"
	body, sum := sizeZip(t, top, "checksummed-jdk")
	real := int64(len(body))
	badSum := strings.Repeat("0", 64)
	cases := []struct {
		name       string
		size       int64
		checksum   string
		wantErr    string // 期望出现在错误里的片段; 空表示应安装成功
		wantNotice bool   // 是否应输出"尺寸与元数据不符 ... 校验和一致"
	}{
		{"尺寸不符但校验和一致", real + 3<<20, sum, "", true},
		{"尺寸相符且校验和一致", real, sum, "", false},
		{"尺寸相符但校验和不符", real, badSum, "校验失败", false},
		{"尺寸不符且校验和不符", real + 3<<20, badSum, "校验失败", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			official := newFakeSource(t, body, false)
			asset := sizeAsset("21.0.8+15", c.size, c.checksum)
			asset.ZipURL = official.url()

			out, err := installCaptured(t, asset)
			versionDir := filepath.Join(paths.VersionsDir, "fake-21.0.8+15")
			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("校验和一致时应照常安装, 实际报错: %v\n输出:\n%s", err, out)
				}
				assertFileBytes(t, filepath.Join(versionDir, "readme.txt"), []byte("checksummed-jdk"), "落位文件")
			} else {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("校验和不符应走校验失败路径 (%q), 实际 err = %v", c.wantErr, err)
				}
				assertGone(t, filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip"), "校验失败后的缓存文件")
				assertGone(t, versionDir, "版本目录")
			}
			notice := fmt.Sprintf("尺寸与元数据不符 (期望 %d 字节, 实际 %d 字节), 校验和一致", c.size, real)
			if got := strings.Contains(out, notice); got != c.wantNotice {
				t.Errorf("输出含尺寸提示 = %v, want %v (提示 %q)\n实际输出:\n%s", got, c.wantNotice, notice, out)
			}
			if official.headCount() != 0 {
				t.Errorf("Size 已知时不应发 HEAD, 官方源收到 HEAD = %d", official.headCount())
			}
			if c.wantNotice {
				// "大小约 X MB" 取自 Size (3 MB 多)。若仍走 HEAD, 拿到的是文件的真实大小
				// (几百字节), 会显示 0.0 MB。
				wantLine := fmt.Sprintf("大小约 %.1f MB", float64(c.size)/1024/1024)
				if !strings.Contains(out, wantLine) {
					t.Errorf("大小应直接取 Size, 输出应含 %q, 实际输出:\n%s", wantLine, out)
				}
			}
		})
	}
}

// TestInstallSizeUnknownIgnored 验证 Size <= 0 (未知) 时不核对尺寸, 行为与没有这个字段
// 时相同: 没有校验和的包照常安装, 卸载后重装命中缓存不再下载; 有校验和的包没有尺寸提示。
func TestInstallSizeUnknownIgnored(t *testing.T) {
	const top = "jdk-21.0.8+15"
	body, sum := sizeZip(t, top, "size-unknown")
	cases := []struct {
		name     string
		size     int64
		checksum string
	}{
		{"Size 为 0, 无校验和", 0, ""},
		{"Size 为 -1, 无校验和", -1, ""},
		{"Size 为 0, 有校验和", 0, sum},
		{"Size 为 -1, 有校验和", -1, sum},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			official := newFakeSource(t, body, false)
			asset := sizeAsset("21.0.8+15", c.size, c.checksum)
			asset.ZipURL = official.url()
			versionDir := filepath.Join(paths.VersionsDir, "fake-21.0.8+15")

			out, err := installCaptured(t, asset)
			if err != nil {
				t.Fatalf("Size 未知时不应因尺寸报错: %v\n输出:\n%s", err, out)
			}
			if hasSizeNotice(out) {
				t.Errorf("Size 未知时不应有尺寸提示, 实际输出:\n%s", out)
			}
			// 模拟卸载后重装: 缓存命中 (字节数核对不参与), 不再下载。
			if err := os.RemoveAll(versionDir); err != nil {
				t.Fatal(err)
			}
			out, err = installCaptured(t, asset)
			if err != nil {
				t.Fatalf("重装 (应命中缓存) 失败: %v\n输出:\n%s", err, out)
			}
			if !strings.Contains(out, "命中下载缓存") {
				t.Errorf("Size 未知时缓存应照旧命中, 实际输出:\n%s", out)
			}
			if official.getCount() != 1 {
				t.Errorf("重装应命中缓存不再下载, 官方源 GET = %d, want 1", official.getCount())
			}
		})
	}
}

// TestInstallHeadRequestBySize 验证 R4 / AC5: Size 已知时不对官方直链发 HEAD, Size 未知
// (0 或负数) 时照旧发一次。
func TestInstallHeadRequestBySize(t *testing.T) {
	const top = "jdk-21.0.8+15"
	body, sum := sizeZip(t, top, "head-probe")
	cases := []struct {
		name     string
		size     int64
		wantHead int32
	}{
		{"Size 已知, 不发 HEAD", int64(len(body)), 0},
		{"Size 为 0, 照旧发 HEAD", 0, 1},
		{"Size 为 -1, 照旧发 HEAD", -1, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			official := newFakeSource(t, body, false)
			asset := sizeAsset("21.0.8+15", c.size, sum)
			asset.ZipURL = official.url()

			out, err := installCaptured(t, asset)
			if err != nil {
				t.Fatalf("Install 意外报错: %v\n输出:\n%s", err, out)
			}
			if official.headCount() != c.wantHead {
				t.Errorf("官方源收到 HEAD = %d, want %d", official.headCount(), c.wantHead)
			}
			if official.getCount() != 1 {
				t.Errorf("官方源 GET = %d, want 1", official.getCount())
			}
		})
	}
}

// TestCacheHitSizeGate 验证 R3 / AC4: 没有校验和且 Size 已知时缓存文件的字节数必须等于
// Size (不符未命中、相符命中); Size 未知时保持原行为 (存在非空即命中); 有校验和时只看
// 校验和, Size 不参与。
func TestCacheHitSizeGate(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "a.zip")
	body, sum := sizeZip(t, "jdk-21", "cache-hit")
	if err := os.WriteFile(zipPath, body, 0o644); err != nil {
		t.Fatal(err)
	}
	size := int64(len(body))
	badSum := strings.Repeat("0", 64)
	cases := []struct {
		name  string
		asset *app.Asset
		want  bool
	}{
		{"无校验和, Size 不符 (偏小)", &app.Asset{Size: size - 1}, false},
		{"无校验和, Size 不符 (偏大)", &app.Asset{Size: size + 1}, false},
		{"无校验和, Size 相符", &app.Asset{Size: size}, true},
		{"无校验和, Size 为 0", &app.Asset{}, true},
		{"无校验和, Size 为 -1", &app.Asset{Size: -1}, true},
		{"有校验和, 校验和相符但 Size 不符", &app.Asset{Checksum: sum, Size: size + 1}, true},
		{"有校验和, Size 相符但校验和不符", &app.Asset{Checksum: badSum, Size: size}, false},
		{"有校验和, 校验和与 Size 都不符", &app.Asset{Checksum: badSum, Size: size + 1}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cacheHit(zipPath, c.asset); got != c.want {
				t.Errorf("cacheHit = %v, want %v", got, c.want)
			}
		})
	}
}

// TestInstallCacheRedownloadOnSizeMismatch 端到端验证 R3: 没有校验和的包, 缓存里的 zip
// 字节数与 Size 不符 (比如早先被截断过) 时不复用, 重新下载后落位的是完整文件。
func TestInstallCacheRedownloadOnSizeMismatch(t *testing.T) {
	withTempJdkDirs(t)
	const top = "jdk-21.0.8+15"
	body, _ := sizeZip(t, top, "cache-redownload")
	official := newFakeSource(t, body, false)
	asset := sizeAsset("21.0.8+15", int64(len(body)), "")
	asset.ZipURL = official.url()
	versionDir := filepath.Join(paths.VersionsDir, "fake-21.0.8+15")
	cacheFile := filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip")

	if out, err := installCaptured(t, asset); err != nil {
		t.Fatalf("第一次安装失败: %v\n输出:\n%s", err, out)
	}
	// 模拟卸载, 再把缓存截成半截: 没有校验和的包只能靠字节数发现它坏了。
	if err := os.RemoveAll(versionDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, body[:len(body)/2], 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := installCaptured(t, asset)
	if err != nil {
		t.Fatalf("重装失败: %v\n输出:\n%s", err, out)
	}
	if strings.Contains(out, "命中下载缓存") {
		t.Errorf("截断的缓存不应命中, 实际输出:\n%s", out)
	}
	if official.getCount() != 2 {
		t.Errorf("截断的缓存应触发重新下载, 官方源 GET = %d, want 2", official.getCount())
	}
	assertFileBytes(t, cacheFile, body, "重新下载后的缓存文件")
	assertFileBytes(t, filepath.Join(versionDir, "readme.txt"), []byte("cache-redownload"), "落位文件")
}

// TestInstallSizeGateAfterResume 验证 R5: .part 不核对 (它本来就是半截), 续传完成、改名成
// 最终文件之后才核对。续传后尺寸相符则照常安装; 不符则报错, 最终文件与 .part 都不存在。
func TestInstallSizeGateAfterResume(t *testing.T) {
	const top = "jdk-21.0.8+15"
	body, _ := sizeZip(t, top, "resumed-jdk")
	half := len(body) / 2
	cases := []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{"续传完成后尺寸相符", int64(len(body)), false},
		{"续传完成后尺寸不符", int64(len(body)) + 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			official := newFakeSource(t, body, true)
			cacheFile := filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip")
			// 模拟上次下载中断: .part 留着前一半。它的字节数与哪个 Size 都不相等, 不该被核对。
			if err := os.MkdirAll(paths.CacheDir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(cacheFile+".part", body[:half], 0o644); err != nil {
				t.Fatal(err)
			}
			asset := sizeAsset("21.0.8+15", c.size, "")
			asset.ZipURL = official.url()

			out, err := installCaptured(t, asset)
			if ranges := official.rangeHeaders(); len(ranges) != 1 || ranges[0] != fmt.Sprintf("bytes=%d-", half) {
				t.Errorf("应从 .part 的断点续传, 实际 Range 头 = %q", ranges)
			}
			if !c.wantErr {
				if err != nil {
					t.Fatalf("续传完成后尺寸相符应安装成功, 实际报错: %v\n输出:\n%s", err, out)
				}
				assertFileBytes(t, cacheFile, body, "续传后的缓存文件")
				assertGone(t, cacheFile+".part", ".part")
				return
			}
			if err == nil {
				t.Fatalf("续传完成后尺寸不符应报错, 实际安装成功\n输出:\n%s", out)
			}
			// 报的是完整文件的字节数, 不是 .part 的。
			wantMsg := fmt.Sprintf("文件尺寸不符 (期望 %d 字节, 实际 %d 字节)", c.size, len(body))
			if !strings.Contains(err.Error(), wantMsg) {
				t.Errorf("错误应含 %q, 实际: %v", wantMsg, err)
			}
			assertGone(t, cacheFile, "尺寸不符的最终文件")
			assertGone(t, cacheFile+".part", ".part")
			assertGone(t, filepath.Join(paths.VersionsDir, "fake-21.0.8+15"), "版本目录")
		})
	}
}
