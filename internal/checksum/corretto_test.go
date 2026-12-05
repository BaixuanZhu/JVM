package checksum

// Corretto 官方索引 (indexmap_with_checksum.json) 的解析与查找表测。夹具的结构与 legacy corretto 测试的
// TestIndexMapArchBranches 一致, 条目值取自 legacy 标准答案 (oracle/x64/corretto.json) 里实测的 7 个大版本。

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"testing"
)

// correttoEntry 是索引里一个 (大版本, 架构) 的实测条目, 取自 legacy 标准答案的各大版本最新。
type correttoEntry struct {
	major    int
	resource string
	sha256   string
}

// correttoReal 是 2026-12-05 实测的 Windows x64 各大版本最新 patch。
var correttoReal = []correttoEntry{
	{8, "/downloads/resources/8.514.01.1/amazon-corretto-8.514.01.1-windows-x64-jdk.zip", "73aaa322a40c9a9786075618e16384e3cadd83ef9c264ae48cf1afbd4b5f549c"},
	{11, "/downloads/resources/11.0.33.1.1/amazon-corretto-11.0.33.1.1-windows-x64-jdk.zip", "a14687cfc240373b36277d354484ab36a45f7e604f345e7b977b21143c6e9775"},
	{17, "/downloads/resources/17.0.21.1.2/amazon-corretto-17.0.21.1.2-windows-x64-jdk.zip", "2c8f079d861a42574718085186dccd0a15376dd6922f6abd395b4be436d780c2"},
	{21, "/downloads/resources/21.0.13.1.2/amazon-corretto-21.0.13.1.2-windows-x64-jdk.zip", "e91d8d38fe7af1e13ddde5c65d6c0cdd62d68fe091e9003464f5b45c422fb683"},
	{25, "/downloads/resources/25.0.5.1.2/amazon-corretto-25.0.5.1.2-windows-x64-jdk.zip", "7536e55e8cd5f43ad2f91ece72255afb55cd1d467406c3019c49f518675ce24f"},
	{26, "/downloads/resources/26.0.2.11.1/amazon-corretto-26.0.2.11.1-windows-x64-jdk.zip", "06856f7aae1ae2f8b0c7c9eaac4ffa7e58e1bf8c5d3067791c0da93656fe4f7c"},
	{27, "/downloads/resources/27.0.1.1.4/amazon-corretto-27.0.1.1.4-windows-x64-jdk.zip", "9d3edd9e4ad1136bb2c18b4a23f073516e9c4308b2188787880e29693e958df2"},
}

// correttoZipJSON 是索引里单个资源条目的 JSON。Checksum (MD5) 是真实索引里就有的字段, 本工具不取。
const correttoZipJSON = `{"checksum": "%s", "checksum_sha256": "%s", "resource": "%s"}`

// correttoRealJSON 按真实结构拼出一份索引: 顶层有 linux / macos / windows 三个分支, 每个架构下有 jdk 与 jre,
// 每个大版本下有 zip 与别的包类型。aarch64 分支按同一结构补了一条 (官方目前没有 Windows ARM64 构建,
// 这里只用来验证架构键的匹配)。extra 是追加到 windows.x64.jdk 里的原始 JSON (形如 `, "15": {...}`)。
func correttoRealJSON(extra ...string) string {
	var b strings.Builder
	b.WriteString(`{"linux": {"x64": {"jdk": {"21": {"tar.gz": `)
	fmt.Fprintf(&b, correttoZipJSON, "md5-linux", sumA, "/downloads/resources/21.0.13.1.2/amazon-corretto-21.0.13.1.2-linux-x64.tar.gz")
	b.WriteString(`}}}}, "macos": {}, "windows": {"x64": {"jre": {"21": {"zip": `)
	fmt.Fprintf(&b, correttoZipJSON, "md5-jre", sumB, "/downloads/resources/21.0.13.1.2/amazon-corretto-21.0.13.1.2-windows-x64-jre.zip")
	b.WriteString(`}}, "jdk": {`)
	for i, e := range correttoReal {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, `%q: {"msi": `, strconv.Itoa(e.major))
		fmt.Fprintf(&b, correttoZipJSON, "md5-msi", sumC, "/downloads/resources/x/amazon-corretto-x-windows-x64-jdk.msi")
		b.WriteString(`, "zip": `)
		fmt.Fprintf(&b, correttoZipJSON, "md5-"+strings.ToLower(path.Base(e.resource)), e.sha256, e.resource)
		b.WriteString(`}`)
	}
	b.WriteString(strings.Join(extra, ""))
	b.WriteString(`}}, "aarch64": {"jdk": {"21": {"zip": `)
	fmt.Fprintf(&b, correttoZipJSON, "md5-arm", sumA, "/downloads/resources/21.0.13.1.2/amazon-corretto-21.0.13.1.2-windows-aarch64-jdk.zip")
	b.WriteString(`}}}}}`)
	return b.String()
}

// correttoOneJSON 拼出只有一条条目的最小索引: windows.{arch}.jdk.{major}.zip。
func correttoOneJSON(arch, major, md5sum, sha256, resource string) string {
	return fmt.Sprintf(`{"windows": {%q: {"jdk": {%q: {"zip": `+correttoZipJSON+`}}}}}`, arch, major, md5sum, sha256, resource)
}

func TestParseCorrettoIndex(t *testing.T) {
	idx, err := ParseCorrettoIndex([]byte(correttoRealJSON()))
	if err != nil {
		t.Fatalf("ParseCorrettoIndex 出错: %v", err)
	}
	for _, e := range correttoReal {
		t.Run(fmt.Sprintf("大版本 %d", e.major), func(t *testing.T) {
			got, ok, err := idx.Lookup("x64", e.major)
			if err != nil || !ok {
				t.Fatalf("Lookup(x64, %d) = %+v (ok=%v, err=%v), 期望命中", e.major, got, ok, err)
			}
			if got.SHA256 != e.sha256 {
				t.Errorf("SHA256 = %q, want %q", got.SHA256, e.sha256)
			}
			if want := path.Base(e.resource); got.File != want {
				t.Errorf("File = %q, want %q", got.File, want)
			}
			if got.Resource != e.resource {
				t.Errorf("Resource = %q, want %q", got.Resource, e.resource)
			}
		})
	}

	t.Run("架构键原样匹配: aarch64 分支", func(t *testing.T) {
		got, ok, err := idx.Lookup("aarch64", 21)
		if err != nil || !ok {
			t.Fatalf("Lookup(aarch64, 21) = %+v (ok=%v, err=%v), 期望命中", got, ok, err)
		}
		if want := "amazon-corretto-21.0.13.1.2-windows-aarch64-jdk.zip"; got.File != want {
			t.Errorf("File = %q, want %q", got.File, want)
		}
		if got.SHA256 != sumA {
			t.Errorf("SHA256 = %q, want %q", got.SHA256, sumA)
		}
	})

	// 未命中与错误是两种返回: 查不到一律 ok=false、不报错; 只有条目本身坏了才报错 (见 TestCorrettoLookupEntryShape)
	misses := []struct {
		name  string
		arch  string
		major int
	}{
		{"大版本缺失", "x64", 15},
		{"大版本不存在", "x64", 999},
		{"架构缺失", "arm64", 21}, // 别名不是索引里的键
		{"架构不存在", "riscv", 21},
	}
	for _, tt := range misses {
		t.Run("未命中: "+tt.name, func(t *testing.T) {
			got, ok, err := idx.Lookup(tt.arch, tt.major)
			if err != nil || ok {
				t.Errorf("Lookup(%s, %d) = %+v (ok=%v, err=%v), 期望未命中且不报错", tt.arch, tt.major, got, ok, err)
			}
		})
	}
}

// TestCorrettoLookupEntryShape 校验条目本身不完整时的三种返回: 调用方拿到 ok=true 就该能用; 条目没给
// 校验和算未命中 (由调用方按"没有校验和"处理); 条目给了校验和却是坏的、或没有 resource, 报 ErrBadSource——
// 这是来源异常, 不能被当成未命中、降级成无校验安装。
// 坏条目夹在一份正常索引里 (整份索引都没有有效条目是解析阶段的错误, 见 TestParseCorrettoIndexErrors)。
func TestCorrettoLookupEntryShape(t *testing.T) {
	const resource = "/downloads/resources/15.0.2.7/amazon-corretto-15.0.2.7-windows-x64-jdk.zip"
	tests := []struct {
		name    string
		entry   string // 追加到 windows.x64.jdk 下 "15" 的 zip 条目
		wantSHA string // 期望命中的 SHA256; 空表示未命中或来源异常
		wantErr error  // 非 nil 时期望的错误类别
		wantSub string // wantErr 非 nil 时期望错误信息里含的片段
	}{
		{"正常条目: 命中", fmt.Sprintf(correttoZipJSON, "m", sumA, resource), sumA, nil, ""},
		{"checksum_sha256 大写: 命中并转小写", fmt.Sprintf(correttoZipJSON, "m", strings.ToUpper(sumA), resource), sumA, nil, ""},
		{"checksum_sha256 不是 64 位 hex: 来源异常", fmt.Sprintf(correttoZipJSON, "m", "abc123", resource), "", ErrBadSource, "不是 64 位十六进制"},
		{"checksum_sha256 是 md5 的长度: 来源异常", fmt.Sprintf(correttoZipJSON, "m", md5A, resource), "", ErrBadSource, "不是 64 位十六进制"},
		{"resource 缺失: 来源异常", fmt.Sprintf(`{"checksum": "m", "checksum_sha256": "%s"}`, sumA), "", ErrBadSource, "缺 resource"},
		{"条目没给 checksum_sha256: 未命中", `{"checksum": "m", "resource": "` + resource + `"}`, "", nil, ""},
		{"条目里只有 MD5: 未命中", `{"checksum": "` + sumA + `"}`, "", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx, err := ParseCorrettoIndex([]byte(correttoRealJSON(`, "15": {"zip": ` + tt.entry + `}`)))
			if err != nil {
				t.Fatalf("ParseCorrettoIndex 出错: %v", err)
			}
			got, ok, err := idx.Lookup("x64", 15)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) || ok {
					t.Errorf("Lookup(x64, 15) = %+v (ok=%v, err=%v), 期望来源异常 %v", got, ok, err, tt.wantErr)
				} else if !strings.Contains(err.Error(), tt.wantSub) {
					t.Errorf("错误信息应含 %q, 实际: %v", tt.wantSub, err)
				}
			case tt.wantSHA == "":
				if err != nil || ok {
					t.Errorf("Lookup(x64, 15) = %+v (ok=%v, err=%v), 期望未命中且不报错", got, ok, err)
				}
			default:
				if err != nil || !ok || got.SHA256 != tt.wantSHA {
					t.Errorf("Lookup(x64, 15) = %+v (ok=%v, err=%v), want %q", got, ok, err, tt.wantSHA)
				}
			}
			// 坏条目不影响同一份索引里的别的条目
			if got, ok, err := idx.Lookup("x64", 21); err != nil || !ok || got.SHA256 != correttoReal[3].sha256 {
				t.Errorf("Lookup(x64, 21) = %+v (ok=%v, err=%v), 坏条目不该影响别的条目", got, ok, err)
			}
		})
	}
}

// TestCorrettoIndexZeroValue 校验 nil 与零值索引的查找一律未命中。
func TestCorrettoIndexZeroValue(t *testing.T) {
	var (
		nilIdx  *CorrettoIndex
		zeroIdx CorrettoIndex
	)
	for name, idx := range map[string]*CorrettoIndex{"nil": nilIdx, "零值": &zeroIdx} {
		if got, ok, err := idx.Lookup("x64", 21); err != nil || ok {
			t.Errorf("%s 索引的 Lookup = %+v (ok=%v, err=%v), 期望未命中且不报错", name, got, ok, err)
		}
	}
}

// TestParseCorrettoIndexErrors 校验解析失败一律报错 (ErrBadSource), 不返回半截索引。
func TestParseCorrettoIndexErrors(t *testing.T) {
	tests := []struct {
		name, body string
		wantSub    string
	}{
		{"不是 JSON", "not json", "解析 Corretto 索引失败"},
		{"HTML 错误页", htmlPage, "解析 Corretto 索引失败"},
		{"空正文", "", "解析 Corretto 索引失败"},
		{"null", "null", "没有 windows 分支"},
		{"空对象", "{}", "没有 windows 分支"},
		{"windows 分支是空的", `{"windows": {}}`, "没有 windows 分支"},
		{"只有别的平台", `{"linux": {"x64": {}}}`, "没有 windows 分支"},
		{"类型不对", `{"windows": []}`, "解析 Corretto 索引失败"},
		{"没有任何带有效 checksum_sha256 的条目", correttoOneJSON("x64", "21", "m", "abc123", "/r/x.zip"), "没有任何带有效 checksum_sha256 的条目"},
		{"条目里只有 MD5", `{"windows": {"x64": {"jdk": {"21": {"zip": {"checksum": "abc"}}}}}}`, "没有任何带有效 checksum_sha256 的条目"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx, err := ParseCorrettoIndex([]byte(tt.body))
			if err == nil {
				t.Fatalf("ParseCorrettoIndex = %+v, 期望报错", idx)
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

// TestFetchCorrettoIndex 离线验证 FetchCorrettoIndex: 请求的是官方地址 (路径原样), 取不到与索引异常是两类错误。
func TestFetchCorrettoIndex(t *testing.T) {
	const officialPath = "/corretto/corretto-downloads/main/latest_links/indexmap_with_checksum.json"
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr error
	}{
		{"正常", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, correttoRealJSON()) }, nil},
		{"HTTP 404", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "404", http.StatusNotFound) }, ErrUnavailable},
		{"HTML 错误页", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, htmlPage) }, ErrBadSource},
		{"没有任何有效条目", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, correttoOneJSON("x64", "21", "m", "abc123", "/r/x.zip"))
		}, ErrBadSource},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newPlainServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != officialPath {
					t.Errorf("请求路径 = %q, want 官方索引的路径 %q", r.URL.Path, officialPath)
				}
				if got := r.Header.Get("Accept"); !strings.HasPrefix(got, "application/json") {
					t.Errorf("Accept = %q, 应是 app.HTTPGetJSON 的约定", got)
				}
				tt.handler(w, r)
			})
			swapHTTPClient(t, srv)
			idx, err := FetchCorrettoIndex()
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("FetchCorrettoIndex 出错: %v", err)
				}
				if got, ok, lerr := idx.Lookup("x64", 21); lerr != nil || !ok || got.SHA256 != correttoReal[3].sha256 {
					t.Errorf("Lookup(x64, 21) = %q (ok=%v, err=%v), want %q", got.SHA256, ok, lerr, correttoReal[3].sha256)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("错误类别应为 %v, 实际: %v", tt.wantErr, err)
			}
			if !strings.Contains(err.Error(), CorrettoIndexURL) {
				t.Errorf("错误信息应带索引地址, 实际: %v", err)
			}
			if idx != nil {
				t.Errorf("出错时不该返回索引, 实际 %+v", idx)
			}
		})
	}
}
