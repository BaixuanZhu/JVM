package checksum

import (
	"encoding/json"
	"fmt"
	"strings"

	"jvm/internal/app"
)

// KonaIndexURL 是腾讯 Kona 官方 SHA256 索引 kona-v1.json 的地址 (腾讯 GitHub Pages)。
const KonaIndexURL = "https://tencent.github.io/konajdk/releases/kona-v1.json"

// konaKey 是 Kona 索引的查找键: 版本加文件名, 两者都精确相等。
type konaKey struct {
	version, file string
}

// KonaIndex 是解析后的 Kona 官方索引。零值与 nil 的查找一律未命中。
type KonaIndex struct {
	// sums 是 (版本, 文件名) → 小写 SHA256。空串表示这个键在索引里带着互相矛盾的校验和出现了多次:
	// 说不清哪个对, Lookup 按未命中处理 (理由见 Lookup)。
	sums map[konaKey]string
}

// konaIndexDoc 是 kona-v1.json 的结构: 大版本字符串 → 版本条目列表, 每个条目列出各平台的文件与校验和。
// 大版本只是分组, 查找不靠它: 现有 kona 适配器的 matchIndexChecksum 先按版本号取大版本分组, 再在组内精确比对
// 版本与文件名, 结果与直接按 (版本, 文件名) 建表相同——除非同一个键带着不同的校验和重复出现, 那时见 Lookup。
type konaIndexDoc map[string][]struct {
	Version string `json:"version"`
	Files   []struct {
		OS       string `json:"os"`
		Filename string `json:"filename"`
		Checksum string `json:"checksum"`
	} `json:"files"`
}

// ParseKonaIndex 解析 kona-v1.json。两类情况在查找时表现为未命中, 都不算索引异常: checksum 不是 64 位
// 十六进制的条目不进索引; 同一个 (版本, 文件名) 带着不一致的校验和出现多次的键算歧义 (见 Lookup)。
// 只有 JSON 不合法时报 ErrBadSource, 不返回半截索引。纯函数。
func ParseKonaIndex(body []byte) (*KonaIndex, error) {
	idx, err := parseKona(body)
	if err != nil {
		return nil, fmt.Errorf("%w: 解析 Kona 索引失败: %w", ErrBadSource, err)
	}
	return idx, nil
}

// FetchKonaIndex 拉取并解析 Kona 官方索引。请求走 app.HTTPGetJSON (app.HTTPClient, 60 秒超时)。
// 取不到报 ErrUnavailable, 索引不是预期的结构报 ErrBadSource; 错误信息带索引地址。
func FetchKonaIndex() (*KonaIndex, error) {
	body, err := app.HTTPGetJSON(KonaIndexURL)
	if err != nil {
		return nil, fmt.Errorf("%w: 获取 %s 失败: %w", ErrUnavailable, KonaIndexURL, err)
	}
	idx, err := parseKona(body)
	if err != nil {
		return nil, fmt.Errorf("%w: 解析 %s 失败: %w", ErrBadSource, KonaIndexURL, err)
	}
	return idx, nil
}

// parseKona 是 ParseKonaIndex 的实现: 返回的错误只描述原因, 由调用方加上类别 (FetchKonaIndex 再加上地址)。
func parseKona(body []byte) (*KonaIndex, error) {
	var doc konaIndexDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	idx := &KonaIndex{sums: make(map[konaKey]string)}
	for _, rels := range doc {
		for _, rel := range rels {
			for _, f := range rel.Files {
				if f.Filename == "" || !isSHA256(f.Checksum) {
					continue
				}
				key := konaKey{version: rel.Version, file: f.Filename}
				sum := strings.ToLower(f.Checksum)
				prev, dup := idx.sums[key]
				switch {
				case !dup:
					idx.sums[key] = sum
				case prev != sum:
					// 前后不一致 (或此前已记为歧义): 记成空串。之后再出现与第一条相同的条目也翻不回来——
					// 歧义与否不该取决于索引里条目的先后。
					idx.sums[key] = ""
				}
			}
		}
	}
	return idx, nil
}

// Lookup 按 (版本, 文件名) 取 SHA256: 版本与文件名都精确相等, 不看条目的 os。索引滞后一两个季度, 新发布的
// 版本通常不在里面, 查不到时 ok 为 false: 这是未命中, 不是错误。
//
// 同一个 (版本, 文件名) 在索引里带着不一致的校验和出现多次时同样未命中: 说不清哪个对。只让这一个键落空,
// 不判整份索引异常, 理由有两条: 调用方落空之后降级到的是该 release 的官方 .md5 旁路, 校验并不丢;
// 而整份报 ErrBadSource 会让调用方立即中止, 索引里一旦出现这样一对条目, 所有 kona 安装都跟着失败,
// 直到上游改索引。(legacy 的 matchIndexChecksum 在这种情况下取第一条命中, 等于任意挑一个去比对。)
func (idx *KonaIndex) Lookup(version, filename string) (string, bool) {
	if idx == nil {
		return "", false
	}
	sum, ok := idx.sums[konaKey{version: version, file: filename}]
	if !ok || sum == "" {
		return "", false
	}
	return sum, true
}
