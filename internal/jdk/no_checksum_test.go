package jdk

import (
	"crypto/sha1"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jvm/internal/paths"
)

// TestInstallNoChecksumNotice 验证 M1 对本包的改动: Asset 没有校验和时, 校验那一步输出一行
// 提示, 不再输出"校验 ... 通过" (无校验和时什么都没比对, 那一行等于谎报校验过); 有校验和时输出
// 逐字不变。提示括号里的内容按实际情况写: Size 已知 (走过尺寸闸门) 是"只核对了尺寸与 zip 结构",
// Size 未知是"只核对了 zip 结构"。搭法沿用 size_test.go (假下载源 + 内存里构造的最小 zip + captureStdout)。
func TestInstallNoChecksumNotice(t *testing.T) {
	const top = "jdk-21.0.8+15"
	body, sum256 := sizeZip(t, top, "no-checksum-notice")
	s1 := sha1.Sum(body)
	sumsha1 := hex.EncodeToString(s1[:])
	bad := strings.Repeat("0", 64)
	cases := []struct {
		name       string
		size       int64 // Asset.Size; 有校验和的用例都是 0 (未知), 与改动前相同
		checksum   string
		algo       string
		wantLine   string // 校验那一步应输出的整行 (成功时)
		wantPrefix string // 校验失败时: 原有的行为是先打出这一段、不换行, 然后报错返回
		wantErr    string // 期望出现在错误里的片段; 空表示应安装成功
	}{
		{"没有校验和, Size 未知: 只核对过 zip 结构", 0, "", "", noChecksumNoticeBare, "", ""},
		{"没有校验和, Size 已知: 走过尺寸闸门", int64(len(body)), "", "", noChecksumNoticeWithSize, "", ""},
		{"有校验和 (默认算法)", 0, sum256, "", "校验 SHA256... 通过", "", ""},
		{"有校验和 (sha1)", 0, sumsha1, "sha1", "校验 SHA1... 通过", "", ""},
		{"有校验和但不符", 0, bad, "", "", "校验 SHA256... ", "校验失败 (sha256)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withTempJdkDirs(t)
			official := newFakeSource(t, body, false)
			asset := sizeAsset("21.0.8+15", c.size, c.checksum)
			asset.ChecksumAlgo = c.algo
			asset.ZipURL = official.url()

			out, err := installCaptured(t, asset)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("校验和不符应走校验失败路径 (%q), 实际 err = %v", c.wantErr, err)
				}
				assertChecksumStep(t, out, c.wantPrefix, "")
				assertGone(t, filepath.Join(paths.CacheDir, "fake-21.0.8+15.zip"), "校验失败后的缓存文件")
				return
			}
			if err != nil {
				t.Fatalf("Install 意外报错: %v\n输出:\n%s", err, out)
			}
			assertChecksumStep(t, out, c.wantPrefix, c.wantLine)

			// 卸载后重装命中缓存: 校验这一步同样会走, 输出相同 (Size 已知时缓存路径上核对的是字节数)。
			versionDir := filepath.Join(paths.VersionsDir, "fake-21.0.8+15")
			if err := os.RemoveAll(versionDir); err != nil {
				t.Fatal(err)
			}
			out, err = installCaptured(t, asset)
			if err != nil {
				t.Fatalf("重装 (应命中缓存) 失败: %v\n输出:\n%s", err, out)
			}
			if !strings.Contains(out, "命中下载缓存") {
				t.Errorf("重装应命中下载缓存, 实际输出:\n%s", out)
			}
			assertChecksumStep(t, out, c.wantPrefix, c.wantLine)
		})
	}

	// Size 已知但与下载到的字节数不符: 尺寸闸门就拦下了, 走不到校验这一步, 也就不能打出
	// "只核对了尺寸与 zip 结构" (尺寸恰恰没对上)。
	t.Run("没有校验和, Size 与实际不符", func(t *testing.T) {
		withTempJdkDirs(t)
		official := newFakeSource(t, body, false)
		asset := sizeAsset("21.0.8+15", int64(len(body))+1, "")
		asset.ZipURL = official.url()

		out, err := installCaptured(t, asset)
		if err == nil || !strings.Contains(err.Error(), "文件尺寸不符") {
			t.Fatalf("尺寸不符应由尺寸闸门报错, 实际 err = %v\n输出:\n%s", err, out)
		}
		if strings.Contains(out, noChecksumNoticeWithSize) || strings.Contains(out, noChecksumNoticeBare) {
			t.Errorf("没走到校验这一步, 不该输出无校验和的提示, 实际输出:\n%s", out)
		}
	})
}

// assertChecksumStep 断言校验那一步的输出恰好是 expected: 成功时是 wantLine 一整行 (没有校验和的提示,
// 或"校验 ... 通过"), 至多出现其一、恰好一次; 校验失败时只有 wantPrefix 那一段、没有"通过"。
// 除此之外不该再有任何与校验相关的输出。
func assertChecksumStep(t *testing.T, out, wantPrefix, wantLine string) {
	t.Helper()
	rest := out
	if wantPrefix != "" {
		if strings.Count(out, wantPrefix) != 1 {
			t.Errorf("输出应恰好一次含 %q, 实际输出:\n%s", wantPrefix, out)
		}
		rest = strings.Replace(out, wantPrefix, "", 1)
	}
	if wantLine != "" {
		if strings.Count(out, wantLine+"\n") != 1 {
			t.Errorf("输出应恰好一次含 %q, 实际输出:\n%s", wantLine, out)
		}
		rest = strings.Replace(rest, wantLine+"\n", "", 1)
	}
	for _, fragment := range []string{noChecksumNoticeWithSize, noChecksumNoticeBare, "校验 ", "通过"} {
		if strings.Contains(rest, fragment) {
			t.Errorf("输出不该含 %q (期望的校验输出是 %q %q), 实际输出:\n%s", fragment, wantPrefix, wantLine, out)
		}
	}
}
