package checksum

// Kona 官方索引 (kona-v1.json) 的解析与查找表测。夹具是 legacy kona 测试 realIndexFixture 的实测原文,
// 查找用例沿自 TestMatchIndexChecksum (含三个陷阱: 索引滞后的最新版、同版本的 .b2 重建资产、脏的 checksum)。

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// konaFixture 镜像 kona-v1.json 的真实结构: 大版本 → 版本条目列表 → files。条目为 2026-11-12 的实测原文
// (8.0.26 的 sha256 经真实下载逐字节验证一致)。
const konaFixture = `{
  "21": [{"version": "21.0.11", "files": [
    {"os": "linux", "filename": "TencentKona-21.0.11.b1-jdk_linux-x86_64.tar.gz", "checksum": "96f71aabef907853673f8d79189570d28eb668aea41904f40905f4b7e0619f51"},
    {"os": "windows", "filename": "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip", "checksum": "ca272ae1c7361c6a996264bc7c1c1080a719c8c062662fc6bd45c50cb4044309"}
  ]}],
  "8": [{"version": "8.0.26", "files": [
    {"os": "windows", "filename": "TencentKona8.0.26.b1_jdk_windows-x86_64_8u492_signed.zip", "checksum": "37d3a7bee43435ebe034a7d38813c35fd38f64979aa82f5c053872d9beb056dd"}
  ]}]
}`

// konaDirtyFixture 是 legacy 测试里的脏条目样本: checksum 只有 6 位。
const konaDirtyFixture = `{"21": [{"version": "21.0.10", "files": [
  {"os": "windows", "filename": "TencentKona-21.0.10.b1_jdk_windows-x86_64_signed.zip", "checksum": "abc123"}
]}]}`

func TestKonaLookup(t *testing.T) {
	var (
		nilIdx  *KonaIndex
		zeroIdx KonaIndex
	)
	realIdx, err := ParseKonaIndex([]byte(konaFixture))
	if err != nil {
		t.Fatalf("ParseKonaIndex 出错: %v", err)
	}
	dirtyIdx, err := ParseKonaIndex([]byte(konaDirtyFixture))
	if err != nil {
		t.Fatalf("ParseKonaIndex (脏条目) 出错: %v", err)
	}

	tests := []struct {
		name     string
		idx      *KonaIndex
		version  string
		filename string
		want     string // 命中的 sha256; 空串表示未命中
	}{
		{"命中: 21.0.11 windows zip (索引最新一期)", realIdx, "21.0.11", "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip", "ca272ae1c7361c6a996264bc7c1c1080a719c8c062662fc6bd45c50cb4044309"},
		{"命中: 8.0.26 windows zip (实测下载验证过的值)", realIdx, "8.0.26", "TencentKona8.0.26.b1_jdk_windows-x86_64_8u492_signed.zip", "37d3a7bee43435ebe034a7d38813c35fd38f64979aa82f5c053872d9beb056dd"},
		{"命中: 不看 os, linux 的文件名照样查得到", realIdx, "21.0.11", "TencentKona-21.0.11.b1-jdk_linux-x86_64.tar.gz", "96f71aabef907853673f8d79189570d28eb668aea41904f40905f4b7e0619f51"},

		// 陷阱一: 索引滞后的最新版 (真实滞后场景)
		{"未命中: 索引滞后的最新版", realIdx, "21.0.13.0.3", "TencentKona-21.0.13.0.3.b1_jdk_windows-x86_64_signed.zip", ""},
		// 陷阱二: 版本命中但文件名不同 (build 号不匹配)
		{"未命中: 版本命中但文件名不同 (.b2 重建资产)", realIdx, "21.0.11", "TencentKona-21.0.11.b2_jdk_windows-x86_64_signed.zip", ""},
		// 陷阱三: 索引不可用
		{"未命中: 索引不可用 (nil)", nilIdx, "21.0.11", "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip", ""},
		{"未命中: 零值索引", &zeroIdx, "21.0.11", "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip", ""},
		{"未命中: checksum 非 64 位 hex 视为脏条目", dirtyIdx, "21.0.10", "TencentKona-21.0.10.b1_jdk_windows-x86_64_signed.zip", ""},

		{"未命中: 文件名只差大小写", realIdx, "21.0.11", "tencentkona-21.0.11.b1_jdk_windows-x86_64_signed.zip", ""},
		{"未命中: 文件名多一个后缀", realIdx, "21.0.11", "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip.bak", ""},
		{"未命中: 文件名为空", realIdx, "21.0.11", "", ""},
		{"未命中: 版本只差前缀", realIdx, "21.0.1", "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.idx.Lookup(tt.version, tt.filename)
			if tt.want == "" {
				if ok {
					t.Errorf("Lookup = %q, 期望未命中", got)
				}
				return
			}
			if !ok || got != tt.want {
				t.Errorf("Lookup = %q (ok=%v), want %q", got, ok, tt.want)
			}
		})
	}
}

// TestKonaLookupNormalizesAndIgnoresExtras 校验 checksum 转小写、同一 (版本, 文件名) 的重复条目与多余字段。
func TestKonaLookupNormalizesAndIgnoresExtras(t *testing.T) {
	body := `{"21": [
  {"version": "21.0.11", "scm_url": "https://example", "files": [
    {"os": "windows", "filename": "x.zip", "checksum": "` + strings.ToUpper(sumA) + `", "size": 1},
    {"os": "linux", "filename": "x.zip", "checksum": "` + sumA + `"}
  ]},
  {"version": "21.0.11", "files": [{"os": "windows", "filename": "x.zip", "checksum": "` + sumA + `"}]}
], "25": [{"version": "25.0.1", "files": [{"filename": "y.zip", "checksum": "` + sumB + `"}]}]}`
	idx, err := ParseKonaIndex([]byte(body))
	if err != nil {
		t.Fatalf("ParseKonaIndex 出错: %v", err)
	}
	if got, ok := idx.Lookup("21.0.11", "x.zip"); !ok || got != sumA {
		t.Errorf("Lookup(21.0.11, x.zip) = %q (ok=%v), want %q (大写转小写, 同值重复条目无碍)", got, ok, sumA)
	}
	if got, ok := idx.Lookup("25.0.1", "y.zip"); !ok || got != sumB {
		t.Errorf("Lookup(25.0.1, y.zip) = %q (ok=%v), want %q (没有 os 字段也算)", got, ok, sumB)
	}
}

// TestKonaAmbiguousKey 校验同一个 (版本, 文件名) 带着不一致的校验和出现多次时, 只有这一个键落空: 不判整份
// 索引异常 (那会让调用方立即中止, 所有 kona 安装一起失败), 落空之后调用方降级到的是官方 .md5 旁路。
// 同值重复 (大小写不同也算同值) 仍是命中。entries 依次追加在 "21.0.11" 的 files 之后, 顺序可变, 用来确认
// 结果不取决于条目的先后。
func TestKonaAmbiguousKey(t *testing.T) {
	// fileA / fileB 是同一个文件 (x.zip) 的两个不同校验和; fileAUpper 与 fileA 是同一个值, 只是大小写不同、
	// 挂在别的平台下; fileDirty 是校验和不是 64 位十六进制的脏条目; other 是同一版本下的另一个文件。
	var (
		fileA      = `{"os": "windows", "filename": "x.zip", "checksum": "` + sumA + `"}`
		fileAUpper = `{"os": "linux", "filename": "x.zip", "checksum": "` + strings.ToUpper(sumA) + `"}`
		fileB      = `{"os": "windows", "filename": "x.zip", "checksum": "` + sumB + `"}`
		fileDirty  = `{"os": "windows", "filename": "x.zip", "checksum": "abc123"}`
		other      = `{"os": "linux", "filename": "x.tar.gz", "checksum": "` + sumC + `"}`
	)
	tests := []struct {
		name    string
		entries []string
		wantHit bool
	}{
		{"单条", []string{fileA}, true},
		{"同值重复", []string{fileA, fileA, fileA}, true},
		{"同值重复, 大小写不同", []string{fileA, fileAUpper}, true},
		{"两条不一致", []string{fileA, fileB}, false},
		{"两条不一致, 顺序反过来", []string{fileB, fileA}, false},
		{"不一致之后又来一条与第一条相同", []string{fileA, fileB, fileA}, false},
		{"第三条才不一致", []string{fileA, fileA, fileB}, false},
		{"脏条目不参与歧义", []string{fileA, fileDirty}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			b.WriteString(`{"21": [{"version": "21.0.11", "files": [` + other)
			for _, e := range tt.entries {
				b.WriteString(`, ` + e)
			}
			// 别的版本条目里也有 x.zip (校验和是 sumB), 证明键含版本、互不干扰
			b.WriteString(`]}, {"version": "21.0.10", "files": [` + fileB + `]}]}`)
			idx, err := ParseKonaIndex([]byte(b.String()))
			if err != nil {
				t.Fatalf("ParseKonaIndex 出错: %v (键的歧义不该判整份索引异常)", err)
			}
			got, ok := idx.Lookup("21.0.11", "x.zip")
			if !tt.wantHit {
				if ok {
					t.Fatalf("Lookup(21.0.11, x.zip) = %q, 互相矛盾的键应当未命中", got)
				}
			} else if !ok || got != sumA {
				t.Fatalf("Lookup(21.0.11, x.zip) = %q (ok=%v), want %q", got, ok, sumA)
			}
			// 同一份索引里的其他键照常
			if got, ok := idx.Lookup("21.0.11", "x.tar.gz"); !ok || got != sumC {
				t.Errorf("Lookup(21.0.11, x.tar.gz) = %q (ok=%v), want %q: 一个键落空不该影响别的条目", got, ok, sumC)
			}
			if got, ok := idx.Lookup("21.0.10", "x.zip"); !ok || got != sumB {
				t.Errorf("Lookup(21.0.10, x.zip) = %q (ok=%v), want %q: 同名文件的另一个版本不该受牵连", got, ok, sumB)
			}
		})
	}
}

// TestParseKonaIndexErrors 校验解析失败报 ErrBadSource, 不返回半截索引。
func TestParseKonaIndexErrors(t *testing.T) {
	tests := []struct {
		name, body string
		wantSub    string
	}{
		{"不是 JSON", "not json", "解析 Kona 索引失败"},
		{"HTML 错误页", htmlPage, "解析 Kona 索引失败"},
		{"空正文", "", "解析 Kona 索引失败"},
		{"顶层不是对象", `[]`, "解析 Kona 索引失败"},
		{"大版本下不是数组", `{"21": "x"}`, "解析 Kona 索引失败"},
		{"版本条目不是对象", `{"21": ["x"]}`, "解析 Kona 索引失败"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx, err := ParseKonaIndex([]byte(tt.body))
			if err == nil {
				t.Fatalf("ParseKonaIndex = %+v, 期望报错", idx)
			}
			if !errors.Is(err, ErrBadSource) {
				t.Errorf("错误类别应为 ErrBadSource, 实际: %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("错误信息应包含 %q, 实际: %v", tt.wantSub, err)
			}
			if idx != nil {
				t.Errorf("解析失败时不该返回索引, 实际 %+v", idx)
			}
		})
	}
}

// TestParseKonaIndexEmpty 校验空索引可解析且一律未命中: Kona 未命中会退到 release 的 .md5 旁路, 校验不丢,
// 所以空索引不算异常 (与现有适配器"索引拉取失败静默降级"的后果一致)。
func TestParseKonaIndexEmpty(t *testing.T) {
	for _, body := range []string{"null", "{}"} {
		idx, err := ParseKonaIndex([]byte(body))
		if err != nil {
			t.Errorf("ParseKonaIndex(%s) 出错: %v", body, err)
			continue
		}
		if got, ok := idx.Lookup("21.0.11", "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip"); ok {
			t.Errorf("ParseKonaIndex(%s).Lookup = %q, 期望未命中", body, got)
		}
	}
}

// TestFetchKonaIndex 离线验证 FetchKonaIndex: 请求的是官方地址 (路径原样), 取不到与索引异常是两类错误。
func TestFetchKonaIndex(t *testing.T) {
	const officialPath = "/konajdk/releases/kona-v1.json"
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr error
	}{
		{"正常", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, konaFixture) }, nil},
		{"HTTP 404", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "404", http.StatusNotFound) }, ErrUnavailable},
		{"HTML 错误页", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, htmlPage) }, ErrBadSource},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newPlainServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != officialPath {
					t.Errorf("请求路径 = %q, want 官方索引的路径 %q", r.URL.Path, officialPath)
				}
				tt.handler(w, r)
			})
			swapHTTPClient(t, srv)
			idx, err := FetchKonaIndex()
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("FetchKonaIndex 出错: %v", err)
				}
				if got, ok := idx.Lookup("8.0.26", "TencentKona8.0.26.b1_jdk_windows-x86_64_8u492_signed.zip"); !ok || got != "37d3a7bee43435ebe034a7d38813c35fd38f64979aa82f5c053872d9beb056dd" {
					t.Errorf("Lookup(8.0.26) = %q (ok=%v)", got, ok)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("错误类别应为 %v, 实际: %v", tt.wantErr, err)
			}
			if !strings.Contains(err.Error(), KonaIndexURL) {
				t.Errorf("错误信息应带索引地址, 实际: %v", err)
			}
			if idx != nil {
				t.Errorf("出错时不该返回索引, 实际 %+v", idx)
			}
		})
	}
}
