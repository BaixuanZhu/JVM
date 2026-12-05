// Package foojay 基于 foojay Disco API 实现全部发行版的元数据查询: 一个通用适配器
// 加每发行版一张 profile。它是 provider 注册表里唯一的实现 (2026-12-05 起取代按厂商
// API 各写一套的 9 个适配器, 本包注释里的 legacy 指它们)。
//
// 分三层: 不过网的纯规则层——响应模型与解码 (model.go)、每张 profile 的归类 / 命名 /
// 排序键 (profiles.go)、列表归并 (merge.go); Disco API 客户端 (client.go, 本包唯一的
// 网络代码); 按 profile 参数化的通用适配器 (adapter.go, 实现 Provider 与 Configurable,
// 校验和来源链在这里对接 internal/checksum)。规则层在录制的真实响应上与 legacy 的
// 标准答案离线对拍 (parity_test.go)。
//
// register.go 的 init() 给每张 profile 建一个实例并注册, main 只空白导入本包。本包的
// 测试全程离线 (offline_test.go 有护栏): 取数一律回放夹具。
package foojay

import (
	"encoding/json"
	"fmt"
)

// Package 是 Disco API packages 列表项里本工具消费的字段。
// 列表项不含直链与校验和, 那些只在 /ids/{id} 的 Detail 里。
type Package struct {
	// ID 是 /ids/{id} 的键, 32 位十六进制字符串 (不是整数)。
	ID                   string `json:"id"`
	Distribution         string `json:"distribution"`
	Filename             string `json:"filename"`
	MajorVersion         int    `json:"major_version"`
	JavaVersion          string `json:"java_version"`         // 字符串; foojay 对 zulu 的一部分包不给 build 号, 也不保证段数与文件名一致
	DistributionVersion  string `json:"distribution_version"` // 规则不读它 (dragonwell 是点分形式 21.0.13.1.14.2, 与 release tag 的写法不同)
	ReleaseStatus        string `json:"release_status"`       // ga / ea
	TermOfSupport        string `json:"term_of_support"`      // lts / sts / mts
	Architecture         string `json:"architecture"`         // 同一发行版内 x64 与 amd64 混用, 规则不读它
	JavafxBundled        bool   `json:"javafx_bundled"`
	LatestBuildAvailable bool   `json:"latest_build_available"` // 不参与任何判断, 只供测试断言
	Size                 int64  `json:"size"`                   // 压缩包字节数, 下载尺寸护栏用; foojay 不知道时是 -1

	// JavaBuild 是 build 号连着加号 (如 "+8"), 没有时为空串。它不是 JSON 字段: 由 profile 的
	// Prepare 从 JavaVersion 拆出, 缺失时由同批的兄弟条目补全 (见 prepareZulu)。
	JavaBuild string `json:"-"`
}

// Detail 是 /ids/{id} 的返回: 只有链接类字段, 不含 Package 的其余字段, 调用方按 id 自行关联。
type Detail struct {
	Filename          string `json:"filename"`
	DirectDownloadURI string `json:"direct_download_uri"`
	Checksum          string `json:"checksum"` // 有无校验和只看它是否非空; ChecksumType 非空时它仍可能是空串。是 foojay 索引时的快照, 厂商重传包后可能过期
	ChecksumType      string `json:"checksum_type"`
	ChecksumURI       string `json:"checksum_uri"`

	// ChecksumFile 是校验和旁路文件的内容, 不是 JSON 字段: 只在夹具里有 (采集时取回),
	// 现网由 internal/checksum 按 profile 的来源链去取。
	ChecksumFile string `json:"-"`
}

// discoResponse 是 Disco API 响应的统一包装: 数据在 result, 说明在 message
// (空结果的 message 是 "No package(s) found")。
type discoResponse struct {
	Result  json.RawMessage `json:"result"`
	Message string          `json:"message"`
}

// decodePackages 解码 /packages 的响应体。空结果返回空切片, 不算错误;
// 上游多出的字段被忽略, 本工具消费的字段类型对不上才报错 (如 id 变成了整数)。
func decodePackages(body []byte) ([]Package, error) {
	var env discoResponse
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("解析 packages 响应: %w", err)
	}
	var pkgs []Package
	if len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, &pkgs); err != nil {
			return nil, fmt.Errorf("解析 packages 响应: %w", err)
		}
	}
	return pkgs, nil
}

// decodeDetail 解码 /ids/{id} 的响应体。result 必须恰好一个元素: 它既可能是空
// (id 不存在), 也可能因为上游数据异常出现多个, 两种情况都无法确定该用哪一条。
func decodeDetail(body []byte) (Detail, error) {
	var env discoResponse
	if err := json.Unmarshal(body, &env); err != nil {
		return Detail{}, fmt.Errorf("解析 ids 响应: %w", err)
	}
	var items []Detail
	if len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, &items); err != nil {
			return Detail{}, fmt.Errorf("解析 ids 响应: %w", err)
		}
	}
	if len(items) != 1 {
		return Detail{}, fmt.Errorf("解析 ids 响应: result 应恰好 1 个元素, 实际 %d", len(items))
	}
	return items[0], nil
}
