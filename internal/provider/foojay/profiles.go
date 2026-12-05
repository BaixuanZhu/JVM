package foojay

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// discoBase 是 Disco API 的根地址。
const discoBase = "https://api.foojay.io/disco/v3.0"

// 归类的拒绝原因。Classify 对不认识的文件名形态返回 reasonUnknown: 运行时丢弃该条目
// (不让上游新增一个变体就使所有人的 jvm install 21 整体失败), 夹具测试则判失败 (上游改
// 命名要在重录夹具时暴露在开发侧, 而不是留在用户侧)。其余原因是已知的变体与别名,
// 会出现在夹具测试的计数与对拍报告里。
const (
	reasonUnknown       = "unknown"        // 没见过的文件名形态
	reasonAlias         = "alias"          // corretto 的 latest 别名 (版本段是裸大版本号)
	reasonInnovation    = "innovation"     // graalvm 的创新线 (25iN-)
	reasonExtended      = "extended"       // dragonwell 的 Extended 风味
	reasonExperimental  = "experimental"   // dragonwell 的 Experimental 包
	reasonJmods         = "jmods"          // dragonwell 的 jmods 包
	reasonFix           = "fix"            // dragonwell 的 -fix 包
	reasonUnflavored    = "unflavored"     // dragonwell 无风味前缀的早期条目
	reasonAdoptOpenJDK  = "adoptopenjdk"   // dragonwell 早期挂在 OpenJDK… 名下的条目
	reasonMilestone     = "milestone"      // semeru 的 OpenJ9 milestone / rc
	reasonCertified     = "certified"      // semeru 的 certified 变体
	reasonFX            = "fx"             // 带 JavaFX 的变体 (zulu 的 -fx-jdk、liberica 的 -full)
	reasonCRAC          = "crac"           // zulu 的 CRAC 变体
	reasonOldNaming     = "old-naming"     // 早期命名: zulu 没有 -jdk 段; liberica 的 1.8.0
	reasonOtherPlatform = "other-platform" // x86-32 等非本工具支持的架构
	reasonJRE           = "jre"            // JRE 包
	reasonVariant       = "variant"        // kona 的 fiber / vector-api 变体
	reasonBareMajor     = "bare-major"     // kona 的 GA 首发包 (版本段是裸大版本号, 当不了版本名)
)

// profile 是单个发行版在 foojay 上的全部差异, 全部是纯数据加纯函数。
type profile struct {
	// Name 是 jvm 这边的发行版名 (目录前缀、distro@ 语法), Distribution 是 foojay 的
	// distro 参数。两者只在 EA 上不同: EA 包挂在 temurin 名下, 靠 ReleaseStatus 区分。
	Name, DisplayName string
	Distribution      string
	ReleaseStatus     string // "ga" / "ea"
	ExtraQuery        string // 列表请求的额外参数。变体过滤一律放在 Classify 里按文件名做:
	// 查询层的 javafx_bundled=false 会静默丢包——foojay 把 liberica 早期还没有 -full 后缀时的
	// 16 个单包和 corretto 8 线的 2 个包标成 javafx_bundled=true。16 个单包里 15 个是 legacy 能装的
	// 版本 (7 个在它的版本列表里, 8 个只按名字解析得到; 第 16 个 bellsoft-jdk1.8.0-… 名字接不上,
	// 归为 old-naming), 一个都不能丢 (2026-12-05 实测: 带该参数 liberica x64 只回 183 条, 不带是 379 条)。

	// Classify 给列表项归类: 返回空串表示接受, 否则返回拒绝原因。
	Classify func(Package) string
	// Rejects 是该 profile 已知的全部拒绝原因。夹具测试要求每个条目的归类结果都在
	// "接受" 或 Rejects 里, 落入 reasonUnknown 即失败。
	Rejects []string

	// Prepare 在归类之后、命名之前对通过归类的整批条目做一次预处理 (就地改写派生字段),
	// nil 表示不需要。只有名字依赖同批其他条目的发行版才用: zulu 缺 build 号的条目要从
	// 同一 Java 版本的兄弟条目借。报错即整批失败, 不猜。
	Prepare func(pkgs []Package) error

	// ReleaseName 由列表项推出目录命名用的版本号; 推不出时返回错误 (带文件名), 不猜。
	// 只读列表项自己的字段 (文件名、java_version), 不读 /ids 详情: 版本名以列表返回的为准,
	// 不为了沿用别的写法逐包去调 /ids (用户决定 2026-12-05, 父任务 design Q5)。由此 dragonwell
	// 的版本名是文件名里的点分形式 (21.0.13.1.14.2), 与 legacy 按 release tag 起的名字
	// (21.0.13.1.14+2) 不同, 是"目录命名不变" (D1) 的唯一例外。
	ReleaseName func(Package) (string, error)
	// OrderKey 是排序前的归一化, nil 表示原样。发行版特有的归一化放这里, 不进 app.CompareVersions。
	OrderKey func(name string) string
	// Prefer 是同名去重时的偏好: 返回应当保留 a 还是 b; 返回 nil 表示不表态, 交给默认——
	// 先留内联校验和非空的, 再留文件名自然序更大的 (后来的重建)。
	Prefer func(a, b *entry) *entry

	// Checksum 是校验和来源的先后顺序, 纯数据声明: 取数与解析在 internal/checksum,
	// 由通用适配器 (adapter.go 的 resolveChecksum) 把两边接起来。来源链全部落空时默认
	// 报错中止 (校验不可跳过); TolerateMissingChecksum 为 true 的发行版改为留空返回,
	// 提示由 internal/jdk 在校验那一步打。容忍只对「每一节都明确未命中」生效: 有一节
	// 来源取不到 (网络、非 2xx) 仍然报错。
	Checksum                []checksumSource
	TolerateMissingChecksum bool

	// Loose 是可选的宽松写法声明: Resolve 精确匹配落空后还接受哪些输入 (见 looseSpec),
	// nil 表示只认与版本名逐字相等的输入。
	Loose *looseSpec

	// Mirror 是可选的镜像规则, nil 表示直连官方。
	Mirror *mirrorRule
}

// checksumKind 是校验和来源的种类。
type checksumKind string

const (
	checksumInline  checksumKind = "inline"  // /ids 的 checksum 字段, 无额外请求
	checksumURI     checksumKind = "uri"     // /ids 的 checksum_uri 指向的旁路文件
	checksumSidecar checksumKind = "sidecar" // 直链加固定后缀的旁路文件
	checksumIndex   checksumKind = "index"   // 厂商官方的静态索引
)

// checksumFormat 是旁路文件的格式。
type checksumFormat string

const (
	formatSHA256Sum checksumFormat = "sha256sum" // "<hex>  <文件名>", 取首列
	formatBSDMD5    checksumFormat = "bsd-md5"   // "MD5 (文件名) = <hex>"
	formatBareHex   checksumFormat = "bare-hex"  // 整个文件只有 hex
)

// indexName 是厂商官方静态索引的标识, 每个索引在 internal/checksum 里有对应的解析与查找。
type indexName string

const (
	indexCorretto indexName = "corretto-indexmap" // corretto-downloads 仓库的 indexmap_with_checksum.json
	indexKona     indexName = "kona-v1"           // tencent.github.io/konajdk 的 kona-v1.json
)

// checksumSource 是校验和来源链上的一节: 从哪里取、什么格式、什么算法。
type checksumSource struct {
	Kind   checksumKind
	Format checksumFormat // Kind 为 uri / sidecar 时有效
	Algo   string         // sha256 / sha1 / md5, 即 app.Asset.ChecksumAlgo
	Suffix string         // Kind 为 sidecar 时的后缀, 接在直链后面
	Index  indexName      // Kind 为 index 时有效
}

// mirrorRule 声明一个发行版在国内镜像上的文件路径模板; {mirror} 是镜像根地址,
// {filename} 取 foojay 的 filename 字段, 不从版本号推导。
type mirrorRule struct {
	Template string
}

// looseSpec 声明 Resolve 在精确匹配落空后还接受的输入写法, 与 legacy 接受过的一致 (用户的 .jvmrc
// 里可能写着它们)。两项互相独立, 留空表示没有这种写法; 匹配到的包仍按规则层的名字安装 (目录名不变)。
type looseSpec struct {
	// AliasPrefix 是版本名的别名前缀: 输入去掉它之后与某个版本名逐字相等即算命中
	// (temurin 的 "jdk-": jdk-21.0.13+9 等价于 21.0.13+9)。8 线的名字本来就带 jdk 前缀
	// (jdk8u514-b01), 精确匹配直接命中, 走不到这里。
	AliasPrefix string
	// ShortTail 是版本名里可以省略的尾巴的起始标记: 输入后面接上它, 作为前缀去匹配版本名
	// (semeru 的 "_openj9-": 21.0.5+11 对应 21.0.5+11_openj9-0.48.0)。唯一命中才接受。
	ShortTail string
}

// Accept 是 Classify 的派生: 归类为空串即接受。
func (p *profile) Accept(pkg Package) bool { return p.Classify(pkg) == "" }

// packagesURL 把根地址与 profile 在某架构下的 packages 查询拼成请求地址。version 非空时追加
// version 参数 (EA 按大版本列: 不带 version 的 EA 全量有一千多条, 不要拉)。
// 查询参数只在这里拼一份: Client 传自己的根地址 (测试换成 httptest 的地址), listURL 传正式根地址。
func packagesURL(base string, p *profile, arch, version string) string {
	q := url.Values{}
	q.Set("distro", p.Distribution)
	q.Set("architecture", arch)
	q.Set("operating_system", "windows")
	q.Set("archive_type", "zip")
	q.Set("package_type", "jdk")
	q.Set("release_status", p.ReleaseStatus)
	if version != "" {
		q.Set("version", version)
	}
	return base + "/packages?" + q.Encode() + p.ExtraQuery
}

// listURL 返回 profile 在某架构下的 packages 列表请求地址 (正式根地址 discoBase)。
func (p *profile) listURL(arch, version string) string {
	return packagesURL(discoBase, p, arch, version)
}

// profiles 是全部 profile, 顺序即各处列举发行版的顺序。
var profiles = []*profile{
	{
		Name: "temurin", Distribution: "temurin", DisplayName: "Temurin (Adoptium)", ReleaseStatus: "ga",
		Classify:    classifyTemurin,
		ReleaseName: nameTemurin,
		Prefer:      preferTemurin,
		// Adoptium 给每个包配 .sha256.txt 旁路, 以它为准: foojay 的内联 checksum 是它索引时的
		// 快照, Adoptium 重传过包之后不会跟着更新 (2026-12-05 实测 17.0.19+10 的内联值是过期的,
		// 旁路与 Adoptium API 一致), 内联值只在拿不到旁路时兜底。
		Checksum: []checksumSource{{Kind: checksumURI, Format: formatSHA256Sum, Algo: "sha256"}, {Kind: checksumInline, Algo: "sha256"}},
		Mirror:   &mirrorRule{Template: "{mirror}/{major}/jdk/{arch}/windows/{filename}"},
		// legacy 给完整版本号补 jdk- 前缀再去查 Adoptium 的 release_name, 所以 jdk-21.0.13+9 与
		// 21.0.13+9 一直是同一个包。
		Loose: &looseSpec{AliasPrefix: "jdk-"},
	},
	{
		Name: "temurin-ea", Distribution: "temurin", DisplayName: "Temurin (Adoptium) 早期访问", ReleaseStatus: "ea",
		Classify:    classifyTemurinEA,
		ReleaseName: nameTemurinEA,
		Prefer:      preferTemurin,
		// EA 包重传得更勤 (28+11 到 28+19 的内联值都已过期), 同样旁路优先。
		Checksum: []checksumSource{{Kind: checksumURI, Format: formatSHA256Sum, Algo: "sha256"}, {Kind: checksumInline, Algo: "sha256"}},
		// legacy 的 EA 同样接受 jdk- 前缀 (jdk-28+14-ea-beta)。
		Loose: &looseSpec{AliasPrefix: "jdk-"},
	},
	{
		Name: "corretto", Distribution: "corretto", DisplayName: "Amazon Corretto", ReleaseStatus: "ga",
		Classify:    classifyCorretto,
		Rejects:     []string{reasonAlias},
		ReleaseName: nameCorretto,
		// 官方索引只覆盖每个大版本的最新 patch; 历史版本确实无源 (用户决定 D8: 警告并继续)。
		Checksum:                []checksumSource{{Kind: checksumIndex, Index: indexCorretto, Algo: "sha256"}},
		TolerateMissingChecksum: true,
	},
	{
		Name: "microsoft", Distribution: "microsoft", DisplayName: "Microsoft Build of OpenJDK", ReleaseStatus: "ga",
		Classify:    classifyMicrosoft,
		ReleaseName: nameMicrosoft,
		OrderKey:    orderKeyMicrosoft,
		Checksum:    []checksumSource{{Kind: checksumURI, Format: formatSHA256Sum, Algo: "sha256"}},
	},
	{
		Name: "zulu", Distribution: "zulu", DisplayName: "Azul Zulu OpenJDK", ReleaseStatus: "ga",
		Classify:    classifyZulu,
		Rejects:     []string{reasonFX, reasonCRAC, reasonOldNaming},
		Prepare:     prepareZulu,
		ReleaseName: nameZulu,
		Prefer:      preferZulu,
		// foojay 对一部分包不给内联校验和: 去重后仍有 17 个版本名 (x64) 完全没有——JDK 9 的全部版本、
		// JDK 10 / 12–14 的 GA 首发包、JDK 6–8 的若干老版本; 另有若干同名重建包, 两个包里只有一个带。
		// 这些包也没有 checksum_uri, Azul CDN 上没有旁路文件。去重时优先留带校验和的条目, 绝大多数版本
		// 因此有校验; 实在没有的按 D3 警告并继续。不补 Azul Metadata API 这个来源 (用户决定 2026-12-05,
		// 父任务 design Q3: 不平白增加复杂度)。
		Checksum:                []checksumSource{{Kind: checksumInline, Algo: "sha256"}},
		TolerateMissingChecksum: true,
	},
	{
		Name: "liberica", Distribution: "liberica", DisplayName: "BellSoft Liberica JDK", ReleaseStatus: "ga",
		Classify:    classifyLiberica,
		Rejects:     []string{reasonFX, reasonOldNaming},
		ReleaseName: nameLiberica,
		Checksum:    []checksumSource{{Kind: checksumInline, Algo: "sha1"}}, // BellSoft 官方只提供 sha1
	},
	{
		Name: "graalvm", Distribution: "graalvm", DisplayName: "GraalVM (Oracle)", ReleaseStatus: "ga",
		Classify:    classifyGraalvm,
		Rejects:     []string{reasonInnovation},
		ReleaseName: nameGraalvm,
		Prefer:      preferGraalvm,
		// gds 托管的有内联值; archive 托管的只有 .sha256 旁路 (裸 hex)。重名文件两种来源已验证相等。
		Checksum: []checksumSource{{Kind: checksumInline, Algo: "sha256"}, {Kind: checksumURI, Format: formatBareHex, Algo: "sha256"}},
	},
	{
		Name: "dragonwell", Distribution: "dragonwell", DisplayName: "Alibaba Dragonwell (Standard)", ReleaseStatus: "ga",
		Classify: classifyDragonwell,
		Rejects:  []string{reasonExtended, reasonExperimental, reasonJmods, reasonFix, reasonUnflavored, reasonAdoptOpenJDK},
		// /ids 里没有校验和, 旁路是直链加 .sha256.txt。
		ReleaseName: nameDragonwell,
		Checksum:    []checksumSource{{Kind: checksumSidecar, Suffix: ".sha256.txt", Format: formatSHA256Sum, Algo: "sha256"}},
	},
	{
		Name: "kona", Distribution: "kona", DisplayName: "Tencent KonaJDK", ReleaseStatus: "ga",
		Classify:    classifyKona,
		Rejects:     []string{reasonVariant, reasonBareMajor},
		ReleaseName: nameKona,
		// 官方索引命中走 SHA256 (滞后一两个季度), 未命中走 release 的 .md5 旁路。
		Checksum: []checksumSource{{Kind: checksumIndex, Index: indexKona, Algo: "sha256"}, {Kind: checksumURI, Format: formatBSDMD5, Algo: "md5"}},
	},
	{
		Name: "semeru", Distribution: "semeru", DisplayName: "IBM Semeru (OpenJ9)", ReleaseStatus: "ga",
		Classify:    classifySemeru,
		Rejects:     []string{reasonMilestone, reasonCertified, reasonJRE, reasonOtherPlatform},
		ReleaseName: nameSemeru,
		OrderKey:    orderKeySemeru,
		// 正常条目带 checksum_uri; 与别的 tag 重复挂载的条目 (如 8u352-b08-openj9) 两个字段都是空的,
		// 旁路是直链加 .sha256.txt。
		Checksum: []checksumSource{{Kind: checksumURI, Format: formatSHA256Sum, Algo: "sha256"}, {Kind: checksumSidecar, Suffix: ".sha256.txt", Format: formatSHA256Sum, Algo: "sha256"}},
		// legacy 的 matchVersion 接受省略 _openj9-… 尾巴的短形 (21.0.5+11), 组内唯一命中才接受。
		Loose: &looseSpec{ShortTail: "_openj9-"},
	},
}

// profileOf 按发行版名取 profile, 没有返回 nil。
func profileOf(name string) *profile {
	for _, p := range profiles {
		if p.Name == name {
			return p
		}
	}
	return nil
}

// eaProbeMajors 给出 EA 要按大版本探测的范围: GA 的最大大版本加一、加二。
// 依据是 JDK 大版本连续, 同一时刻至多两个未 GA 的大版本有 EA 构建。
func eaProbeMajors(maxGAMajor int) []int {
	return []int{maxGAMajor + 1, maxGAMajor + 2}
}

// ---- 命名与归类的公共辅助 ----

// nameErr 是"推不出名字"的统一错误: 带上文件名, 提示上游命名可能变了。
func nameErr(pkg Package, why string) error {
	return fmt.Errorf("推不出 %s 的版本名 (%s): 上游命名可能变了, 请升级 jvm", pkg.Filename, why)
}

// tagOf 从 GitHub release 的下载直链里取 tag (.../releases/download/{tag}/{文件})。
// 直链里的 %2B 等转义已由 url.Parse 还原。不是这个形态的直链返回空串。
func tagOf(directURL string) string {
	u, err := url.Parse(directURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 6 || parts[2] != "releases" || parts[3] != "download" || parts[4] == "" {
		return ""
	}
	return parts[4]
}

// ---- temurin ----

var (
	temurinFileRe = regexp.MustCompile(`^OpenJDK[0-9]+U?-jdk_[a-z0-9]+_windows_hotspot_(.+)\.zip$`)
	temurin8Re    = regexp.MustCompile(`^8u([0-9]+)b([0-9]+)$`)
	temurinEARe   = regexp.MustCompile(`^OpenJDK-jdk_[a-z0-9]+_windows_hotspot_([0-9]+)_([0-9]+)-ea\.zip$`)
)

// temurinRespins 是 Adoptium 重发包的例外表: 文件名 → release_name。Adoptium 重发某个平台的包时
// 沿用原包的资产文件名, 只把 release_name 里的 build 号加 ".1" (2023-10 的 jdk-17.0.9+9.1 只重发
// 了 Windows 包, 原包随之撤下, Adoptium API 里只剩重发的这一条)。文件名与 java_version 都看不出
// 重发, 只有直链里的 release tag 看得出, 而列表接口拿不到 tag, 所以按文件名写死;
// 夹具测试用录下来的直链 tag 与 legacy 标准答案核对这张表 (TestTemurinRespins)。
var temurinRespins = map[string]string{
	"OpenJDK17U-jdk_x64_windows_hotspot_17.0.9_9.zip": "17.0.9+9.1",
}

func classifyTemurin(pkg Package) string {
	if temurinFileRe.MatchString(pkg.Filename) {
		return ""
	}
	return reasonUnknown
}

// nameTemurin: 8 线 "8u514b01" → "jdk8u514-b01" (Adoptium 的 release_name 就带 jdk 前缀);
// 其余把最后一个 "_" 换成 "+": "21.0.13.1_2" → "21.0.13.1+2", "17_35" → "17+35"。
// 重发包查例外表 temurinRespins。
func nameTemurin(pkg Package) (string, error) {
	if name, ok := temurinRespins[pkg.Filename]; ok {
		return name, nil
	}
	m := temurinFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return "", nameErr(pkg, "不是 Temurin 的文件名形态")
	}
	v := m[1]
	if m8 := temurin8Re.FindStringSubmatch(v); m8 != nil {
		return "jdk8u" + m8[1] + "-b" + m8[2], nil
	}
	if i := strings.LastIndexByte(v, '_'); i > 0 {
		return v[:i] + "+" + v[i+1:], nil
	}
	return "", nameErr(pkg, "版本段里没有 build 分隔符")
}

func classifyTemurinEA(pkg Package) string {
	if temurinEARe.MatchString(pkg.Filename) {
		return ""
	}
	return reasonUnknown
}

// temurinTagOf 给出名字对应的 release tag: 8 线是 jdk8u514-b01, 其余是 jdk-21.0.13.1+2。
func temurinTagOf(name string) string {
	if strings.HasPrefix(name, "jdk8u") {
		return name
	}
	return "jdk-" + name
}

// preferTemurin 让同名条目里"release tag 与名字逐字相符"的那条优先 (名字就是 Adoptium 的
// release_name, tag 与之相符的是正主)。tag 多出 ".1" 的是 Adoptium 后来重传的构建: 8u342-b07.1
// 的字节数与原包不同, 现有适配器从 Adoptium API 取到的是原包, 这里保持一致。两条都不相符
// (或都相符) 时不表态, 交给默认规则。
func preferTemurin(a, b *entry) *entry {
	want := temurinTagOf(a.Name)
	ma, mb := tagOf(a.Detail.DirectDownloadURI) == want, tagOf(b.Detail.DirectDownloadURI) == want
	switch {
	case ma && !mb:
		return a
	case mb && !ma:
		return b
	}
	return nil
}

// nameTemurinEA: "OpenJDK-jdk_x64_windows_hotspot_28_26-ea.zip" → "28+26-ea-beta"。
func nameTemurinEA(pkg Package) (string, error) {
	m := temurinEARe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return "", nameErr(pkg, "不是 Temurin EA 的文件名形态")
	}
	return m[1] + "+" + m[2] + "-ea-beta", nil
}

// ---- corretto ----

// correttoFileRe 匹配版本化的 Corretto 包: "amazon-corretto-{v}-" 加三种已知后缀之一。
// 架构段同时接受 x64 与 amd64: foojay 的 architecture 字段在同一发行版内混用两种写法,
// 不能拿来拼模式, 只能从文件名本身认。
var correttoFileRe = regexp.MustCompile(`^amazon-corretto-(.+?)-(windows-(?:x64|amd64|aarch64|arm64)-jdk|(?:x64|amd64|aarch64|arm64)-windows-jdk|windows-(?:x64|amd64|aarch64|arm64))\.zip$`)

// nameCorretto: 版本段原样 (保留前导零, 如 "8.514.01.1")。
func nameCorretto(pkg Package) (string, error) {
	v, ok := correttoVersion(pkg)
	if !ok {
		return "", nameErr(pkg, "不是 Corretto 的文件名形态")
	}
	return v, nil
}

// classifyCorretto 拒绝 13 条 latest 别名: 它们的版本段是裸大版本号 ("amazon-corretto-25-x64-…"),
// 内容是过期快照。真实的版本段一定带点。
func classifyCorretto(pkg Package) string {
	v, ok := correttoVersion(pkg)
	if !ok {
		return reasonUnknown
	}
	if !strings.Contains(v, ".") {
		return reasonAlias
	}
	return ""
}

// correttoVersion 取出 "amazon-corretto-" 与三种已知后缀之间的版本段。
func correttoVersion(pkg Package) (string, bool) {
	m := correttoFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil || m[1] == "" {
		return "", false
	}
	return m[1], true
}

// ---- microsoft ----

var microsoftFileRe = regexp.MustCompile(`^microsoft-jdk-(.+)-windows-(x64|aarch64)\.zip$`)

// nameMicrosoft 取文件名里的版本标签, 重发标签 (21.0.13.1-1) 与带下划线的标签
// (11.0.14.1_1-31205) 都原样保留: aka.ms 的标签就是这个写法。
func nameMicrosoft(pkg Package) (string, error) {
	m := microsoftFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return "", nameErr(pkg, "不是 Microsoft Build of OpenJDK 的文件名形态")
	}
	return m[1], nil
}

func classifyMicrosoft(pkg Package) string {
	if microsoftFileRe.MatchString(pkg.Filename) {
		return ""
	}
	return reasonUnknown
}

// orderKeyMicrosoft 把 JDK 17 GA 首发的历史记法 17.35.1 视为 17.0.0, 否则它会排在
// 17.0.35 之后一样的高位。
func orderKeyMicrosoft(name string) string {
	if name == "17.35.1" {
		return "17.0.0"
	}
	return name
}

// ---- zulu ----

// classifyZulu 只认纯 JDK: 文件名含 "-jdk", 且不是 fx / crac 变体。
// 早期命名 (zulu1.8.0_66-8.11.0.1-win64.zip) 没有 -jdk 段。
func classifyZulu(pkg Package) string {
	f := pkg.Filename
	switch {
	case !strings.Contains(f, "-jdk"):
		return reasonOldNaming
	case strings.Contains(f, "fx"):
		return reasonFX
	case strings.Contains(f, "crac"):
		return reasonCRAC
	}
	return ""
}

// zuluFileRe 抓文件名里的 Java 版本: "zulu17.64.17-ca-jdk17.0.18-win_x64.zip" → "17.0.18"。
// 带不带 "-ca-" 都匹配: 老包在列表里有目录名 ("-ca-jdk") 与历史文件名两套。
var zuluFileRe = regexp.MustCompile(`-jdk((?:\d+)(?:\.\d+)*)-win_`)

// zuluFileVersion 返回文件名里的 Java 版本, 认不出返回空串。
func zuluFileVersion(filename string) string {
	if m := zuluFileRe.FindStringSubmatch(filename); m != nil {
		return m[1]
	}
	return ""
}

// prepareZulu 给每个条目补出 JavaBuild ("+8"; 没有 build 时为空串)。build 号取条目自己的
// java_version; foojay 对一部分包不给 (java_version 只有 "11.0.30"), 这类条目从文件名里同一
// Java 版本的兄弟条目借: Azul 对同一个 OpenJDK 版本发过的几次构建, 文件名里的版本号是同一个,
// 而 foojay 只给其中一部分留了 build 号 (zulu11.86.19 是 "11.0.30+7", zulu11.86.21 只有 "11.0.30"),
// 不借就会同一个 Java 版本拆成两个名字。兄弟条目里也没有的 (JDK 6 / 7 / 9 这些老线) 按
// 没有 build 处理。同一个版本号下出现两个 build 号只可能是多次真实的 GA 构建 (8.0.262 的
// +17 / +18 / +19), 它们各自带自己的 build; 缺 build 号的条目遇到这种情况无从判断, 报错。
// 同时核对 java_version 与文件名的版本段是同一个版本 (短的那个是长的前缀): foojay 会把
// "17.0.0" 压成 "17", 对不上就是上游数据有问题, 不能拿来命名。
func prepareZulu(pkgs []Package) error {
	builds := map[string]map[string]bool{} // 文件名里的 Java 版本 → 这一批里出现过的 build 号
	for i := range pkgs {
		if build, ok := zuluBuild(pkgs[i].JavaVersion); ok {
			v := zuluFileVersion(pkgs[i].Filename)
			if builds[v] == nil {
				builds[v] = map[string]bool{}
			}
			builds[v][build] = true
		}
	}
	for i := range pkgs {
		pkg := &pkgs[i]
		fileVersion := zuluFileVersion(pkg.Filename)
		if fileVersion == "" {
			return nameErr(*pkg, "文件名里认不出 Java 版本")
		}
		core, _, _ := strings.Cut(pkg.JavaVersion, "+")
		if !versionPrefix(core, fileVersion) && !versionPrefix(fileVersion, core) {
			return nameErr(*pkg, fmt.Sprintf("java_version %q 与文件名里的版本 %s 对不上", pkg.JavaVersion, fileVersion))
		}
		if build, ok := zuluBuild(pkg.JavaVersion); ok {
			pkg.JavaBuild = "+" + build
			continue
		}
		siblings := builds[fileVersion]
		switch len(siblings) {
		case 0: // 谁都没有 build 号 (JDK 6 / 7 / 9 这些老线): 名字就是版本本身
		case 1:
			for b := range siblings {
				pkg.JavaBuild = "+" + b
			}
		default:
			return nameErr(*pkg, fmt.Sprintf("java_version %q 没给 build 号, 而同一 Java 版本的兄弟条目里有 %d 个不同的 build 号",
				pkg.JavaVersion, len(siblings)))
		}
	}
	return nil
}

// zuluBuild 取 java_version 里 "+" 后面的 build 号; 没有或为空返回 false。
func zuluBuild(javaVersion string) (string, bool) {
	if _, build, found := strings.Cut(javaVersion, "+"); found && build != "" {
		return build, true
	}
	return "", false
}

// versionPrefix 报告点分版本 short 的每一段是否与 long 的前几段逐一相等。
func versionPrefix(short, long string) bool {
	s, l := strings.Split(short, "."), strings.Split(long, ".")
	if len(s) > len(l) {
		return false
	}
	for i := range s {
		if s[i] != l[i] {
			return false
		}
	}
	return true
}

// nameZulu: 文件名里的 Java 版本 + build 号, "17.0.18" + "+8" → "17.0.18+8", 没有 build 时
// 就是版本本身 ("14")。与现有适配器从 Azul API 的 java_version 数组拼出的结果逐字一致。
// 不能直接用 java_version: 它会压掉版本段末尾的零 ("17+35" 对 "17.0.0+35"), 四段式的版本
// 还会丢掉第四段 ("21.0.13+1" 对 "21.0.13.0.3+1"), 另有一部分包干脆没有 build 号。
// JavaBuild 由 prepareZulu 补好, 调用方要先过它。
func nameZulu(pkg Package) (string, error) {
	v := zuluFileVersion(pkg.Filename)
	if v == "" {
		return "", nameErr(pkg, "文件名里认不出 Java 版本")
	}
	return v + pkg.JavaBuild, nil
}

// preferZulu 处理 zulu 同名多包里"两条都没有内联校验和"的形态: 大小相同即同一个文件的两套
// 名字 (Azul 目录名带 "-ca-", 历史文件名不带), 取目录名那条——现有适配器从 Azul API 取到的
// 就是它 (zulu9.0.1.3-ca-jdk9.0.1 对 zulu9.0.1.3-jdk9.0.1)。其余情况不表态, 交给默认规则。
func preferZulu(a, b *entry) *entry {
	if a.Detail.Checksum != "" || b.Detail.Checksum != "" || a.Size <= 0 || a.Size != b.Size {
		return nil
	}
	ca, cb := strings.Contains(a.Filename, "-ca-jdk"), strings.Contains(b.Filename, "-ca-jdk")
	switch {
	case ca && !cb:
		return a
	case cb && !ca:
		return b
	}
	return nil
}

// ---- liberica ----

var libericaFileRe = regexp.MustCompile(`^bellsoft-jdk(.+?)-windows-(amd64|aarch64)(-full)?\.zip$`)

func classifyLiberica(pkg Package) string {
	m := libericaFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return reasonUnknown
	}
	if m[3] != "" {
		return reasonFX // -full 是带 JavaFX 的包
	}
	if strings.HasPrefix(m[1], "1.") {
		return reasonOldNaming // 首个版本的记法 "1.8.0", 与后来的 8uNNN / 8.0.NNN 都接不上
	}
	return ""
}

// nameLiberica 取文件名里的版本串。早期单包的文件名不带 build 号 (bellsoft-jdk11.0.5-…),
// build 号在 java_version 里 ("11.0.5+10"), 补上去才等于现有适配器从 BellSoft API 取的
// 版本号。java_version 不能整个拿来当名字: ".0.3" 这类 Liberica 自己的补丁计数不在里面
// (bellsoft-jdk11.0.33.0.3+7 的 java_version 是 11.0.33+7)。
func nameLiberica(pkg Package) (string, error) {
	m := libericaFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return "", nameErr(pkg, "不是 Liberica 的文件名形态")
	}
	v := m[1]
	if !strings.Contains(v, "+") {
		if _, build, ok := strings.Cut(pkg.JavaVersion, "+"); ok && build != "" {
			v += "+" + build
		}
	}
	return v, nil
}

// graalvmFileRe 匹配 CPU 线的 GA 包: 版本段只含数字和点, 创新线 (25i6-) 天然不匹配。
// 架构段同时接受 x64 / amd64 / x86_64 (foojay 的 architecture 字段不可靠, 从文件名认)。
var (
	graalvmInnovRe = regexp.MustCompile(`^graalvm-jdk-[0-9]+i[0-9]+-`)
	graalvmFileRe  = regexp.MustCompile(`^graalvm-jdk-([0-9.]+)_windows-(?:x64|amd64|x86_64)_bin\.zip$`)
)

func classifyGraalvm(pkg Package) string {
	if graalvmInnovRe.MatchString(pkg.Filename) {
		return reasonInnovation
	}
	if graalvmFileRe.MatchString(pkg.Filename) {
		return ""
	}
	return reasonUnknown
}

func nameGraalvm(pkg Package) (string, error) {
	m := graalvmFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return "", nameErr(pkg, "不是 GraalVM CPU 线的文件名形态")
	}
	return m[1], nil
}

// preferGraalvm 是同名去重的偏好: 同一个文件在 archive (download.oracle.com) 与 gds 各挂
// 一份时取 archive, 与现有适配器的直链一致。
func preferGraalvm(a, b *entry) *entry {
	const archive = "https://download.oracle.com/"
	onArchive := func(e *entry) bool { return strings.HasPrefix(e.Detail.DirectDownloadURI, archive) }
	switch {
	case onArchive(a) && !onArchive(b):
		return a
	case onArchive(b) && !onArchive(a):
		return b
	}
	return nil // 交给默认规则
}

// ---- dragonwell ----

const dragonwellPrefix = "Alibaba_Dragonwell_Standard_"

var dragonwellFileRe = regexp.MustCompile(`^Alibaba_Dragonwell_Standard_(.+)_(?:x64|amd64|x86_64)_windows\.zip$`)

func classifyDragonwell(pkg Package) string {
	f := pkg.Filename
	switch {
	case strings.Contains(f, "_Extended_"):
		return reasonExtended
	case strings.Contains(f, "Experimental"):
		return reasonExperimental
	case strings.HasSuffix(f, "-jmods.zip"):
		return reasonJmods
	case strings.HasSuffix(f, "-fix.zip"):
		return reasonFix
	case !strings.HasPrefix(f, dragonwellPrefix):
		if strings.HasPrefix(f, "Alibaba_Dragonwell_") {
			return reasonUnflavored
		}
		return reasonAdoptOpenJDK
	case dragonwellFileRe.MatchString(f):
		return ""
	}
	return reasonUnknown
}

// nameDragonwell 取文件名里的版本段, 原样: "Alibaba_Dragonwell_Standard_21.0.13.1.14.2_x64_windows.zip"
// → "21.0.13.1.14.2", "…_8.31.30_…" → "8.31.30"。不读 release tag——tag 只在 /ids 的直链里,
// 为取名逐包调 /ids 不值得 (用户决定 2026-12-05, 父任务 design Q5)。legacy 按 tag 起的名字是
// "21.0.13.1.14+2" 这种带 build 的写法, 与这里不同; 点分写法里 build 号就是多出来的一段, 排序不受影响。
func nameDragonwell(pkg Package) (string, error) {
	m := dragonwellFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil || m[1] == "" {
		return "", nameErr(pkg, "不是 Dragonwell Standard 的文件名形态")
	}
	return m[1], nil
}

// ---- kona ----

var konaFileRe = regexp.MustCompile(`^TencentKona-?(.+)\.b([0-9]+)_jdk_windows-x86_64(_8u[0-9]+)?_signed\.zip$`)

// classifyKona 只认 TencentKona-?{v}.bN_jdk_windows-x86_64(_8uNNN)?_signed.zip, 版本段还必须
// 带点分的小版本 (konaVersionRe)。GA 首发的 tag "TencentKona-21-ga" 对应的文件名版本段 "21" 是裸
// 大版本号, 在这里就拒掉: 留到命名才报错的话, 整张列表都会失败, 而不是只丢这一个包。
func classifyKona(pkg Package) string {
	f := strings.ToLower(pkg.Filename)
	if strings.Contains(f, "fiber") || strings.Contains(f, "vector") {
		return reasonVariant
	}
	m := konaFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil {
		return reasonUnknown
	}
	if !konaVersionRe.MatchString(m[1]) {
		return reasonBareMajor
	}
	return ""
}

// konaVersionRe 是合法的 Kona 版本号形态 (与现有适配器一致: 至少一个点分的小版本段)。
var konaVersionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`)

// nameKona 取文件名里的版本: "TencentKona-21.0.13.1.b1_…_signed.zip" → "21.0.13.1"。build 后缀
// .b1 不进名字 (绝大多数包都是它); 其余 build 保留 ("TencentKona-17.0.4.b2_…" → "17.0.4.b2"),
// 否则重建包与首 build 同名, 有一个装不到。不读 release tag (理由同 dragonwell): legacy 按 tag
// 把重建包叫做 "17.0.4.1", 这里是 "17.0.4.b2"。版本段不合法的条目已由 classifyKona 拒掉,
// 这里的判断只是兜底。
func nameKona(pkg Package) (string, error) {
	m := konaFileRe.FindStringSubmatch(pkg.Filename)
	if m == nil || !konaVersionRe.MatchString(m[1]) {
		return "", nameErr(pkg, "不是 Kona 的文件名形态")
	}
	if m[2] == "1" {
		return m[1], nil
	}
	return m[1] + ".b" + m[2], nil
}

// ---- semeru ----

var (
	semeruMilestoneRe = regexp.MustCompile(`-(m[0-9][0-9a-z]*|rc[0-9]*)\.zip$`)
	semeruX86Re       = regexp.MustCompile(`_(x86-32|x86|i[3-6]86)_`) // 32 位 x86 的 Windows 包
	semeruOld8Re      = regexp.MustCompile(`^ibm-semeru-open-jdk_x64_windows_8u([0-9]+)b([0-9]+)_openj9-([0-9.]+)\.zip$`)
	semeruOldRe       = regexp.MustCompile(`^ibm-semeru-open-jdk_x64_windows_(.+)_openj9-([0-9.]+)\.zip$`)
	semeruNewRe       = regexp.MustCompile(`^ibm-semeru-open-jdk_x64_windows_([0-9]+)\.([0-9]+)\.([0-9]+)\.([0-9]+)\.zip$`)
)

// semeruTransitional 是 semeru 过渡期 (2025 年中到 2026 年初) 的条目: release tag 仍是旧格式,
// 资产名已切新格式, 由文件名推出来的名字 (21.0.10.1) 与 legacy 按 tag 起的名字对不上 (IBM 的
// 21.0.10+7.1 对应的资产写作 21.0.10.1, 26 线首发的 tag 是 jdk-26+35_openj9-0.58.0 而资产写作
// 26.0.0.0)。为了目录命名不变 (D1), 这几条查表沿用 legacy 的写法, 不发请求。过渡期已结束, 这是
// 封闭集合; 值取自 /ids 直链里的 tag, 离线对拍用 legacy 标准答案的精确解析结果逐条核对 (P6)。
var semeruTransitional = map[string]string{
	"8.0.482.1": "8u482-b08.1_openj9-0.57.0",
	"11.0.30.1": "11.0.30+7.1_openj9-0.57.0",
	"17.0.18.1": "17.0.18+8.1_openj9-0.57.0",
	"21.0.10.1": "21.0.10+7.1_openj9-0.57.0",
	"25.0.2.1":  "25.0.2+10.1_openj9-0.57.0",
	"26.0.0.0":  "26+35_openj9-0.58.0",
}

func classifySemeru(pkg Package) string {
	f := pkg.Filename
	switch {
	case strings.Contains(f, "certified"):
		return reasonCertified
	case semeruX86Re.MatchString(f):
		return reasonOtherPlatform
	case strings.Contains(f, "-jre"):
		return reasonJRE
	case semeruMilestoneRe.MatchString(f):
		return reasonMilestone
	case semeruOld8Re.MatchString(f), semeruOldRe.MatchString(f), semeruNewRe.MatchString(f):
		return ""
	}
	return reasonUnknown
}

// nameSemeru 按文件名命名, 不读 release tag (理由同 dragonwell)。与 legacy 按 tag 起的名字一致:
// 旧式的三种形态都能由文件名确定; 新式四段里只有上表的过渡期条目例外。唯一的差别是同一个 zip
// 挂在两个写法不一的 tag 下时 (jdk8u352-b08_openj9-0.35.0 与 jdk8u352-b08-openj9-0.35.0, 连字符对
// 下划线), legacy 按 tag 列成两个版本, 这里按文件名合成一个。
func nameSemeru(pkg Package) (string, error) {
	f := pkg.Filename
	if m := semeruOld8Re.FindStringSubmatch(f); m != nil {
		return "8u" + m[1] + "-b" + m[2] + "_openj9-" + m[3], nil
	}
	if m := semeruOldRe.FindStringSubmatch(f); m != nil {
		i := strings.LastIndexByte(m[1], '_')
		if i <= 0 {
			return "", nameErr(pkg, "旧式文件名里没有 build 分隔符")
		}
		return m[1][:i] + "+" + m[1][i+1:] + "_openj9-" + m[2], nil
	}
	if m := semeruNewRe.FindStringSubmatch(f); m != nil {
		v := m[1] + "." + m[2] + "." + m[3] + "." + m[4]
		if name, ok := semeruTransitional[v]; ok {
			return name, nil
		}
		return v, nil
	}
	return "", nameErr(pkg, "不是 Semeru 的文件名形态")
}

var semeru8Re = regexp.MustCompile(`^8u([0-9]+)-b([0-9]+)(.*)$`)

// orderKeySemeru 把旧式 8 线 (8u482-b08_…) 归一为 8.0.482+08_…, 否则 "8u" 的 482 会被当成
// 次版本号, 整条旧式 8 线都排在新式 8.0.512.0 之上。
func orderKeySemeru(name string) string {
	m := semeru8Re.FindStringSubmatch(name)
	if m == nil {
		return name
	}
	return "8.0." + m[1] + "+" + m[2] + m[3]
}
