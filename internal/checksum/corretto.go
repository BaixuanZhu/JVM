package checksum

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"jvm/internal/app"
)

// CorrettoIndexURL 是 Amazon Corretto 官方索引 indexmap_with_checksum.json 的地址 (corretto-downloads 仓库):
// 全平台每个大版本最新 patch 的下载链接与校验和。
const CorrettoIndexURL = "https://raw.githubusercontent.com/corretto/corretto-downloads/main/latest_links/indexmap_with_checksum.json"

// CorrettoEntry 是 Corretto 索引里一个 (架构, 大版本) 的条目。
type CorrettoEntry struct {
	// SHA256 是官方给的 SHA256, 小写十六进制。
	SHA256 string

	// File 是安装包在 CDN 上的文件名 (resource 路径的最后一段), 如 amazon-corretto-21.0.13.1.2-windows-x64-jdk.zip。
	// 索引只收录每个大版本的最新 patch: 调用方拿它与要安装的包的文件名比对, 不一致说明那个版本不在索引里。
	File string

	// Resource 是索引里的资源路径原样, 如 /downloads/resources/21.0.13.1.2/amazon-corretto-…-jdk.zip。
	Resource string
}

// CorrettoIndex 是解析后的 Corretto 官方索引。零值与 nil 的查找一律未命中。
type CorrettoIndex struct {
	entries map[string]map[string]correttoRaw // 架构名 → 大版本 → 条目
}

// correttoIndexDoc 是 indexmap_with_checksum.json 里本工具消费的部分。windows 下的架构名用 map 接
// (与现有 corretto 适配器的解码结构体一致), 官方新增架构分支时结构不必变; 其余顶层字段忽略。
type correttoIndexDoc struct {
	Windows map[string]struct {
		JDK map[string]struct {
			ZIP correttoRaw `json:"zip"`
		} `json:"jdk"`
	} `json:"windows"`
}

// correttoRaw 是索引里的单个资源条目。Checksum 是 MD5, 本工具取更强的 ChecksumSHA256。
type correttoRaw struct {
	Checksum       string `json:"checksum"`
	ChecksumSHA256 string `json:"checksum_sha256"`
	Resource       string `json:"resource"`
}

// ParseCorrettoIndex 解析 corretto-downloads 仓库的 indexmap_with_checksum.json。JSON 不合法、没有 windows 分支、
// 或没有任何一条带有效 checksum_sha256 的条目时报 ErrBadSource, 不返回半截索引: 逐条都查不到的索引会让
// 调用方把"未命中"当成正常降级。纯函数。
func ParseCorrettoIndex(body []byte) (*CorrettoIndex, error) {
	idx, err := parseCorretto(body)
	if err != nil {
		return nil, fmt.Errorf("%w: 解析 Corretto 索引失败: %w", ErrBadSource, err)
	}
	return idx, nil
}

// FetchCorrettoIndex 拉取并解析 Corretto 官方索引。请求走 app.HTTPGetJSON (app.HTTPClient, 60 秒超时)。
// 取不到报 ErrUnavailable, 索引不是预期的结构报 ErrBadSource; 错误信息带索引地址。
func FetchCorrettoIndex() (*CorrettoIndex, error) {
	body, err := app.HTTPGetJSON(CorrettoIndexURL)
	if err != nil {
		return nil, fmt.Errorf("%w: 获取 %s 失败: %w", ErrUnavailable, CorrettoIndexURL, err)
	}
	idx, err := parseCorretto(body)
	if err != nil {
		return nil, fmt.Errorf("%w: 解析 %s 失败: %w", ErrBadSource, CorrettoIndexURL, err)
	}
	return idx, nil
}

// parseCorretto 是 ParseCorrettoIndex 的实现: 返回的错误只描述原因, 由调用方加上类别 (FetchCorrettoIndex
// 再加上地址)。
func parseCorretto(body []byte) (*CorrettoIndex, error) {
	var doc correttoIndexDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	if len(doc.Windows) == 0 {
		return nil, errors.New("索引里没有 windows 分支")
	}
	idx := &CorrettoIndex{entries: make(map[string]map[string]correttoRaw, len(doc.Windows))}
	valid := 0
	for arch, branch := range doc.Windows {
		jdks := make(map[string]correttoRaw, len(branch.JDK))
		for major, e := range branch.JDK {
			jdks[major] = e.ZIP
			if isSHA256(e.ZIP.ChecksumSHA256) {
				valid++
			}
		}
		idx.entries[arch] = jdks
	}
	if valid == 0 {
		return nil, errors.New("索引里没有任何带有效 checksum_sha256 的条目 (结构可能变了)")
	}
	return idx, nil
}

// Lookup 按 (架构, 大版本) 取该大版本最新 patch 的条目, 架构用索引里的键原样匹配 (x64 / aarch64)。
// 三种结果:
//   - 未命中: ok 为 false, 不报错。索引里没有这个架构或大版本, 或条目没给 checksum_sha256。
//     Corretto 的历史版本走到这里 (索引只收最新 patch), 由调用方按"没有校验和"处理。
//   - 来源异常: 报 ErrBadSource。条目给了 checksum_sha256 却不是 64 位十六进制, 或没有 resource。
//     这不是"没有校验和", 而是来源本身有问题, 不该被当成未命中、降级成无校验安装。
//   - 命中: ok 为 true。
func (idx *CorrettoIndex) Lookup(arch string, major int) (CorrettoEntry, bool, error) {
	if idx == nil {
		return CorrettoEntry{}, false, nil
	}
	raw, ok := idx.entries[arch][strconv.Itoa(major)]
	if !ok || raw.ChecksumSHA256 == "" {
		return CorrettoEntry{}, false, nil
	}
	switch {
	case !isSHA256(raw.ChecksumSHA256):
		return CorrettoEntry{}, false, fmt.Errorf("%w: Corretto 索引里 windows/%s 的 jdk %d 条目的 checksum_sha256 不是 64 位十六进制",
			ErrBadSource, arch, major)
	case raw.Resource == "":
		return CorrettoEntry{}, false, fmt.Errorf("%w: Corretto 索引里 windows/%s 的 jdk %d 条目缺 resource (没法核对文件名)",
			ErrBadSource, arch, major)
	}
	return CorrettoEntry{
		SHA256:   strings.ToLower(raw.ChecksumSHA256),
		File:     path.Base(raw.Resource),
		Resource: raw.Resource,
	}, true, nil
}

// isSHA256 报告 s 是否是 64 位十六进制 (大小写都算)。
func isSHA256(s string) bool {
	return len(s) == sha256Len && isHex(s)
}
