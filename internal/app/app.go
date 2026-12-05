// Package app 提供跨包共享的基础设施: 版本号、错误处理、版本号解析、
// HTTP User-Agent 和复用的 HTTP 客户端。
//
// 这些符号被几乎所有业务包依赖 (adoptium/jdk/upgrade/cmd 等),
// 集中在此处可避免业务包之间的循环依赖。
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// Version 是 jvm 自身的版本号。
// 构建时通过 ldflags 注入 (见 Makefile: -X jvm/internal/app.Version=...);
// 本地 go run / go build 未注入时使用此默认值。
var Version = "0.1.0-dev"

// Fail 打印错误信息到 stderr 并以退出码 1 退出。
// 供各命令处理函数在遇到不可恢复错误时调用。
func Fail(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}

// PrintJSON 将 v 以紧凑 JSON 编码写到 stdout (供只读命令的 --json 机器消费),
// 尾随一个换行。放共享层是因 cmd 与 doctor 包都要输出 JSON, 避免后者依赖前者。
func PrintJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		Fail("JSON 输出失败: " + err.Error())
	}
}

// ParseMajorVersion 把用户输入解析为整数大版本号 (如 "21" -> 21)。
// 非正整数或非数字会返回错误。
func ParseMajorVersion(s string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("无效的版本号: %s (请输入大版本号, 例如 21、17、11)", s)
	}
	return v, nil
}

// UserAgent 返回统一的 HTTP User-Agent 字符串。
// 各处网络请求 (Adoptium API、GitHub API、文件下载) 都应引用它, 保持版本号一致。
func UserAgent() string {
	return fmt.Sprintf("jvm/%s (windows java version manager)", Version)
}

// HTTPClient 用于 API 查询 (轻量 JSON 请求, 60s 超时足够)。
// 复用连接, 避免每次查询都建立新连接。
var HTTPClient = &http.Client{Timeout: 60 * time.Second}

// DownloadClient 用于下载大文件 (JDK zip), 不设整体超时。
// 超时控制交给下载过程中的读超时, 避免大文件下载被误杀。
var DownloadClient = &http.Client{Timeout: 0}

// HTTPGetJSON 发 GET 请求并返回 body (供各 provider 查询轻量 JSON 元数据)。
// 统一 User-Agent 和 Accept 头, 非 200 报错。
func HTTPGetJSON(u string) ([]byte, error) {
	return httpGet(u, "application/json")
}

// HTTPGetText 发 GET 请求并返回 body (供各 provider 拉取纯文本元数据,
// 如 Microsoft 的 .sha256sum.txt 校验文件)。
func HTTPGetText(u string) ([]byte, error) {
	return httpGet(u, "text/plain")
}

// httpGet 是 HTTPGetJSON/HTTPGetText 的共享实现。
func httpGet(u, accept string) ([]byte, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent())
	req.Header.Set("Accept", accept)

	resp, err := HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("API 返回 %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// CompareVersions 按语义版本比较两个版本号, 返回 -1/0/1 (a<b / a==b / a>b)。
//
// 输入应是干净的版本号 (不含 v 前缀、distro 前缀), 如 "0.6.1" / "21.0.5+11" / "jdk8u514-b01";
// 调用方负责预处理 (剥 "v"/"V" 前缀)。以第一个 "+" 为界分成版本段与 build 号:
// 先比版本段 (按非数字字符切段、逐段比较、短的补 0), 相等再比 build 号,
// 仍相等比 "+" 之后余下的数字段 (如 semeru 的 _openj9-0.48.0 尾巴)。
// 这样 build 号不会与版本段撞位: 21.0.13+9 小于 21.0.13.1+2, 21+35 小于 21.0.1+12。
// 发行版特有的归一化 (microsoft 17.35.1、semeru 旧式 8 线) 不在这里做, 由 provider 在比较前处理。
//
// 纯函数, 便于表驱动测试。
func CompareVersions(a, b string) int {
	coreA, buildA, restA := splitVersion(a)
	coreB, buildB, restB := splitVersion(b)
	if c := compareSegments(coreA, coreB); c != 0 {
		return c
	}
	if buildA != buildB {
		if buildA < buildB {
			return -1
		}
		return 1
	}
	return compareSegments(restA, restB)
}

// splitVersion 以第一个 "+" 为界把版本号拆成三部分: 版本段、build 号 ("+" 后的第一段数字,
// 没有则视为 0)、余段 ("+" 之后其余的数字段)。没有 "+" 的输入只有版本段。纯函数。
func splitVersion(s string) (core []int, build int, rest []int) {
	head, tail, hasPlus := strings.Cut(s, "+")
	core = versionSegments(head)
	if !hasPlus {
		return core, 0, nil
	}
	segs := versionSegments(tail)
	if len(segs) == 0 {
		return core, 0, nil
	}
	return core, segs[0], segs[1:]
}

// compareSegments 逐段比较两组数字段, 短的一侧后续段视为 0, 返回 -1/0/1。纯函数。
func compareSegments(pa, pb []int) int {
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		va, vb := 0, 0
		if i < len(pa) {
			va = pa[i]
		}
		if i < len(pb) {
			vb = pb[i]
		}
		if va != vb {
			if va < vb {
				return -1
			}
			return 1
		}
	}
	return 0
}

// versionSegments 把版本号按非数字字符拆成数字段切片, 如 "0.6.1" → [0,6,1]。
// 非法段按 0 处理。纯函数。
func versionSegments(s string) []int {
	var parts []int
	for _, seg := range strings.FieldsFunc(s, func(r rune) bool {
		return r < '0' || r > '9'
	}) {
		if seg == "" {
			continue
		}
		n, err := strconv.Atoi(seg)
		if err != nil {
			n = 0
		}
		parts = append(parts, n)
	}
	return parts
}

// LatestGitHubTag 查询 GitHub 仓库的最新 release tag_name (如 "v0.6.1")。
// 用短超时 context (5s) 避免拖慢调用方 (如启动时的静默更新检查)。
// repo 是 "owner/repo" 格式。返回的 tag 保留 "v" 前缀, 由调用方决定是否剥离。
func LatestGitHubTag(repo string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u := fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repo)
	return fetchTag(ctx, u)
}

// fetchTag 是 LatestGitHubTag 的核心: GET 目标 URL, 解析 tag_name。
// 拆出来便于用 httptest 测试 (避免硬编码 api.github.com)。
func fetchTag(ctx context.Context, u string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", UserAgent())
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub API 返回 %d", resp.StatusCode)
	}

	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("解析 GitHub 响应失败: %w", err)
	}
	return body.TagName, nil
}
