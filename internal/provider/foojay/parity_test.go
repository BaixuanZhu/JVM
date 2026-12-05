package foojay

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"jvm/internal/app"
	"jvm/internal/checksum"
)

// 离线对拍 (常驻测试, 不联网): 规则层在录制的 foojay 夹具上重算, 与 legacy 标准答案逐项比较。
// 口径 (design §6):
//
//	P1 大版本集合: legacy 能解析出最新版的大版本必须都出现在新结果里; 新结果多出的只记录。
//	P2 各大版本最新: 名字逐字相等; 差异只允许 whitelist 里的条目, 且新结果不能更旧。
//	P3 版本名: legacy 给得出包的每个名字 (版本列表给出的, 或按名字精确解析得到的) 都必须出现在
//	   新结果里, 逐字相等; 新结果多出的名字只记录。
//	P4 同名同包: legacy 给过文件名的同名条目, 新规则选的包必须与其中某个文件名相等 (按
//	   fileEquivalence 归一), 或者校验和相等 (同一个文件的两套名字)。此外, legacy 对这个名字
//	   做过精确解析时, 它选中的包必须与新规则的一致 (legacy 的列表会把同名多包都列出来,
//	   只看"新规则的文件在 legacy 的文件集合里"不够)。都不满足时只允许 fileWhitelist 里的
//	   条目, 命中时核实证据仍成立。
//	P5 校验和: 两边都有值且算法相同的条目, 值相等。新规则这边按 profile 的来源链取第一个离线有数据的
//	   来源 (内联值, 或录进夹具的旁路文件), 求值调的是运行时同一个 resolveChecksum; 官方索引 (corretto、
//	   kona) 没录进夹具, 轮到它才取得到的条目比不了, 只计数。
//	P6 回环: legacy 回环成功的名字, 返回的版本名等于输入, 包按 P4 的口径一致。版本名本身就是
//	   纯大版本号的 (GA 首发, 如 zulu 的 "12"、graalvm 的 "21") 不适用: 两边的 Resolve 对它
//	   都是"该大版本最新", 不是精确匹配。
//
// 版本名只由列表字段推出之后 (用户决定 2026-12-05, 见 renamedDistros 与 lostByNameDecision), 上面
// 的"逐字相等"对 dragonwell、kona 放宽为按包对应: P2 / P3 / P6 只要求 legacy 的每个名字按它对应
// 的文件在新结果里找得到唯一的新名字 (找不到、或两个 legacy 名字对到同一个新名字, 都是违规);
// semeru 的同 zip 别名进带证据的合并表, 命中时核实文件相同。
//
// 出现白名单之外的差异时测试失败, 不允许为了变绿直接放行: 先归因, 规则错就改规则,
// 属于 legacy 缺陷或上游数据问题的补证据后再加进白名单。白名单条目本次没有命中时测试同样
// 失败——差异已经不存在, 表要跟着清理。
// 设置 JVM_PARITY_REPORT=<路径> 时把 markdown 报告写到该路径 (默认不写任何文件);
// 再设 JVM_PARITY_REPORT_MANUAL=<路径> 时, 把那个文件的内容接在报告末尾的「人工核对与未决项」
// 标题下面 (手写部分单独存放, 重新导出时不丢)。

// whitelistEntry 是一条有据可查的"各大版本最新"差异: legacy 给出的最新与新规则算出的不同,
// 且原因已查明。arch 为空表示两个架构都适用。
type whitelistEntry struct {
	distro   string
	arch     string
	major    int
	legacy   string // legacy 的最新
	current  string // 新规则的最新
	evidence string // 厂商侧证据
	hits     int    // 本次对拍命中的次数
}

// libericaLatestStale 是 liberica 几条线共同的证据, 白名单条目引用它。
const libericaLatestStale = "BellSoft API 上这条线有两个条目同标 latestInFeatureVersion=true: 一个是 psu" +
	" (10 月计划内安全更新, 版本形如 21.0.13.0.3), 一个是 cspu (计划外关键补丁, 版本形如 21.0.13.1, 按定义在 psu 之后发布)。" +
	"现有适配器取了 psu 那条; 21 线的 GitHub 发布时间已核对 (21.0.13.1+5 为 2026-11-18, 21.0.13.0.3+5 为 2026-10-26, 父任务 design §9.2)"

// whitelist 是"各大版本最新"差异的全部允许项, 每一条都要有厂商侧证据。
var whitelist = []whitelistEntry{
	{distro: "liberica", major: 11, legacy: "11.0.33.0.3+7", current: "11.0.33.1+5", evidence: libericaLatestStale},
	{distro: "liberica", major: 17, legacy: "17.0.21.0.3+5", current: "17.0.21.1+5", evidence: libericaLatestStale},
	{distro: "liberica", major: 21, legacy: "21.0.13.0.3+5", current: "21.0.13.1+5", evidence: libericaLatestStale},
	{distro: "liberica", major: 25, legacy: "25.0.5.0.3+5", current: "25.0.5.1+5", evidence: libericaLatestStale},
	{distro: "graalvm", arch: "x64", major: 25, legacy: "25.0.4", current: "25.0.5.1",
		evidence: "25.0.5.1 托管在 gds.oracle.com, 现有适配器只在 download.oracle.com 的 archive 上顺序探测三段式版本号 (父任务 design §9.3)"},
}

// zuluRebuildStale 是 zulu 重建包那条证据, fileWhitelist 的每个条目引用它。命中时测试会核实
// "legacy 选的那个包在 foojay 里确实没有校验和" (见 fileWhitelistAllows)。
const zuluRebuildStale = "Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的" +
	"是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, " +
	"foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建"

// fileWhitelistEntry 是一条有据可查的"同名不同包": legacy 与新规则给同一个版本名选了不同的包。
type fileWhitelistEntry struct {
	distro   string
	arch     string // x64 / aarch64
	name     string
	legacy   string // legacy 精确解析选的文件名
	current  string // 新规则选的文件名
	evidence string
	hits     int
}

// fileWhitelist 是"同名不同包"差异的全部允许项 (zulu 的重建包, 2026-12-05 实测)。
var fileWhitelist = []fileWhitelistEntry{
	{distro: "zulu", arch: "x64", name: "8.0.482+8", legacy: "zulu8.92.0.21-ca-jdk8.0.482-win_x64.zip", current: "zulu8.92.0.19-ca-jdk8.0.482-win_x64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "x64", name: "11.0.30+7", legacy: "zulu11.86.21-ca-jdk11.0.30-win_x64.zip", current: "zulu11.86.19-ca-jdk11.0.30-win_x64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "x64", name: "17.0.18+8", legacy: "zulu17.64.17-ca-jdk17.0.18-win_x64.zip", current: "zulu17.64.15-ca-jdk17.0.18-win_x64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "x64", name: "21.0.10+7", legacy: "zulu21.48.17-ca-jdk21.0.10-win_x64.zip", current: "zulu21.48.15-ca-jdk21.0.10-win_x64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "x64", name: "25.0.2+10", legacy: "zulu25.32.21-ca-jdk25.0.2-win_x64.zip", current: "zulu25.32.17-ca-jdk25.0.2-win_x64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "aarch64", name: "17.0.18+8", legacy: "zulu17.64.17-ca-jdk17.0.18-win_aarch64.zip", current: "zulu17.64.15-ca-jdk17.0.18-win_aarch64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "aarch64", name: "21.0.10+7", legacy: "zulu21.48.17-ca-jdk21.0.10-win_aarch64.zip", current: "zulu21.48.15-ca-jdk21.0.10-win_aarch64.zip", evidence: zuluRebuildStale},
	{distro: "zulu", arch: "aarch64", name: "25.0.2+10", legacy: "zulu25.32.21-ca-jdk25.0.2-win_aarch64.zip", current: "zulu25.32.17-ca-jdk25.0.2-win_aarch64.zip", evidence: zuluRebuildStale},
}

// fileEquivalence 列出"文件名不同但确实是同一个包"的已知形态: P4 / P6 比较文件名之前, 先把
// 新规则这边的文件名归一成 legacy 的写法。
var fileEquivalence = map[string]struct {
	note      string
	normalize func(file string) string
}{
	"microsoft": {
		note: "foojay 的 filename 与直链是 aka.ms 的版本标签 (重发包带序号, 如 microsoft-jdk-21.0.13.1-1-windows-x64.zip); " +
			"legacy 的 ZipURL 是这个 aka.ms 链接 301 之后的 CDN 终址, 文件名不带序号。两个链接落到同一个 CDN 文件 " +
			"(实测 aka.ms/download-jdk/microsoft-jdk-21.0.13.1-1-windows-x64.zip 的终址与 legacy 标准答案逐字相同; " +
			"不带序号的标签是另一个 CDN 路径, 即重发前的原包)",
		normalize: microsoftCDNName,
	},
}

// microsoftRespinRe 匹配带重发序号的 aka.ms 标签名。
var microsoftRespinRe = regexp.MustCompile(`^(microsoft-jdk-(?:\d+\.)+\d+)-(\d+)-(windows-(?:x64|aarch64)\.zip)$`)

// microsoftCDNName 把 aka.ms 标签名换算成 CDN 上的文件名: 去掉重发序号。
func microsoftCDNName(file string) string {
	if m := microsoftRespinRe.FindStringSubmatch(file); m != nil {
		return m[1] + "-" + m[3]
	}
	return file
}

// normalizeFile 按发行版的已知形态归一文件名。
func normalizeFile(distro, file string) string {
	if eq, ok := fileEquivalence[distro]; ok {
		return eq.normalize(file)
	}
	return file
}

// renamedDistros 是版本名按列表返回的字段改写过的发行版。用户决定 (2026-12-05): 版本名只用列表
// 返回的字段, 不为了沿用 release tag 里的写法逐包去调 /ids (父任务 design Q5; 这是"目录命名
// 不变" (D1) 的唯一例外)。对它们 P2 / P3 / P6 不再要求名字与 legacy 逐字一致, 改为要求
// "包一个不少、一一对应": legacy 的每个名字, 按它对应的文件在新结果里找得到唯一的新名字。
var renamedDistros = map[string]bool{"dragonwell": true, "kona": true}

// byFileDistro 报告这个发行版的版本名是不是文件名的函数 (dragonwell、kona 按文件名原样取名; semeru 按
// 文件名加封闭表)。只有对它们, "文件 → 新名字"的反查才是单值的, 改名 / 合并的口径才成立。
func byFileDistro(distro string) bool {
	if renamedDistros[distro] {
		return true
	}
	return slices.ContainsFunc(lostByNameDecision, func(w lostEntry) bool { return w.distro == distro })
}

// renamedTo 按 legacy 名字对应的文件到新结果里找它的新名字。要求 legacy 给过文件, 且每个文件都
// 在新结果里、对应同一个名字; 对不上时返回原因。
func renamedTo(lp *legacyPkg, newNameOfFile map[string]string) (string, string) {
	if lp == nil || len(lp.files) == 0 {
		return "", "legacy 没有给出这个版本的文件"
	}
	got := ""
	for f := range lp.files {
		n, ok := newNameOfFile[f]
		if !ok {
			return "", fmt.Sprintf("文件 %s 不在新结果里", f)
		}
		if got != "" && got != n {
			return "", fmt.Sprintf("文件对应多个新名字 (%s 与 %s)", got, n)
		}
		got = n
	}
	return got, ""
}

// lostEntry 是一条"legacy 有、新结果没有"的名字及它的证据。
type lostEntry struct {
	distro, legacy, keeps string // keeps: 合并进去的那个名字
	evidence              string
	hits                  int
}

// lostByNameDecision 是按列表字段命名之后不再单列的 legacy 名字。semeru 的同一个 zip 挂在两个
// 写法不一的 tag 下 (连字符对下划线), legacy 按 tag 列成两个版本; 新规则按文件名命名, 只剩
// keeps 那个。命中时核实两个名字在 legacy 那边对应同一个文件。没命中的条目让测试失败。
var lostByNameDecision = []lostEntry{
	{distro: "semeru", legacy: "8u352-b08-openj9-0.35.0", keeps: "8u352-b08_openj9-0.35.0",
		evidence: "GitHub tag jdk8u352-b08-openj9-0.35.0 (连字符) 与 jdk8u352-b08_openj9-0.35.0 (下划线) 挂的是同一个资产; " +
			"legacy 按 tag 起名, 列成两个版本"},
}

// lostAllowed 判断一条"legacy 有、新结果没有"的名字是否在 lostByNameDecision 里, 并给命中的条目
// 计数。命中时核实证据: keeps 在新结果里, 且它的文件就是 legacy 给 lost 这个名字的文件。
// 核实不了或证据不成立都报错并视为不命中。
func lostAllowed(t *testing.T, distro, name string, lp *legacyPkg, byName map[string]*entry) bool {
	t.Helper()
	for i := range lostByNameDecision {
		w := &lostByNameDecision[i]
		if w.distro != distro || w.legacy != name {
			continue
		}
		kept, ok := byName[w.keeps]
		switch {
		case !ok:
			t.Errorf("%s: 合并白名单条目 %q 的证据核实不了: %s 不在新结果里", distro, name, w.keeps)
		case lp == nil || len(lp.files) == 0:
			t.Errorf("%s: 合并白名单条目 %q 的证据核实不了: legacy 没给出它的文件", distro, name)
		case !lp.files[kept.Filename]:
			t.Errorf("%s: 合并白名单条目 %q 的证据不成立: legacy 给它的文件是 %v, 与 %s 的 %q 不是同一个",
				distro, name, sortedKeys(lp.files), w.keeps, kept.Filename)
		default:
			w.hits++
			return true
		}
		return false
	}
	return false
}

// renameItem 是一条"按列表字段改名"的记录: legacy 名字 → 新名字, 两边是同一个包。
type renameItem struct {
	legacy, current string
}

// latestRow 是一个大版本"最新版本"的对照行: legacy 与新规则各自算出的最新。
type latestRow struct {
	major          int
	legacy, latest string // 新结果的最新; legacy 有而新结果没有时为空
	diff           int    // 在 parityResult.latestDiff 里的下标, 没有差异为 -1
	lts            string // LTS 标记不同时的说明, 相同为空
	renamed        bool   // 名字按列表字段改写过, 包与"它是最新"都没变 (见 renamedDistros)
}

// latestDiffItem 是一条"各大版本最新"的差异。
type latestDiffItem struct {
	major       int
	legacy, new string
	older       bool // 新结果比 legacy 更旧 (任何情况下都不允许)
	whitelisted bool // 落在白名单里 (只记录, 不算违规)
}

// lbaRow 是 foojay 的 latest_build_available 标记与新规则"最新"的交叉印证 (信息)。
type lbaRow struct {
	major   int
	latest  string
	flagged []string // 标了 latest_build_available 的版本名
	status  string   // 一致 / 不一致 / 没有标记
}

// parityResult 是一个 (架构, 发行版) 的对拍结果, 既是断言的依据也是报告的素材。
type parityResult struct {
	arch, distro string

	majorsLegacy, majorsNew []int
	majorsAdded             []int       // P1: 新结果多出的大版本 (允许, 记录)
	majorsLost              []int       // P1: legacy 有而新结果没有 (违规)
	legacyNoLatest          []string    // 信息: legacy 列出了大版本却解析不出最新
	patchMismatch           []string    // 信息: legacy 的 patch_name 与 latest.name 不一致的大版本
	latestRows              []latestRow // P2: 每个 legacyOK 大版本的对照
	latestDiff              []latestDiffItem
	lba                     []lbaRow     // 信息: foojay 自己对"最新"的标记
	namesLegacy             int          // P3: legacy 给得出包的名字数 (namesListed + namesResolved)
	namesListed             int          // P3: 其中 legacy 的版本列表 (含各大版本最新) 给出的个数
	namesResolved           int          // P3: 其中只在精确解析里拿得到的个数 (legacy 列表不展示, 但能装)
	namesLost               []string     // P3: legacy 有而新结果没有的名字 (违规)
	namesLostWhy            []string     // P3: 丢失的详细原因
	namesRenamed            []renameItem // P3: 按列表字段改了名的 legacy 名字 (见 renamedDistros), 包一一对应
	namesMerged             []string     // P3: 按列表字段命名后并入同文件另一个名字的 legacy 名字 (见 lostByNameDecision)
	namesNoFile             []string     // P3 信息: 改名发行版里 legacy 没给文件、只能按名字对上的名字 (无法按文件核实)
	namesAdded              int          // P3: 新结果多出的名字数 (legacy 既不列, 也解析不了)

	fileEqual          int            // P4: 两边文件名逐字相等的版本名数
	fileRenamed        []string       // P4: 归一后相等 (aka.ms 标签名对 CDN 文件名)
	fileAlias          []string       // P4: 文件名不同但校验和相等 (同一个文件的两套名字)
	fileWhitelisted    []string       // P4: 同名不同包, 在 fileWhitelist 里
	fileDiff           []string       // P4 违规
	checksumDiff       []string       // P5 违规
	checksumCount      int            // P5 比较过且相等的条数
	checksumBySource   map[string]int // P5: 相等的条数按来源种类计 (inline / uri / sidecar)
	checksumNoData     int            // P5: legacy 有校验和, 新规则这边离线没有数据 (官方索引没录进夹具)
	checksumNoCompare  int            // P5: 两边算法不同, 无法比较
	noChecksum         []string       // 信息: 详情已全量录制的发行版里, 新规则拿不到任何校验和的版本名
	noChecksumVerified int            // 信息: 这些版本名里 legacy 能给出校验和的个数
	staleInline        []string       // 信息: foojay 的内联校验和与旁路文件不一致 (厂商重传过包)

	roundtripOK, roundtripFail int      // P6
	pureMajor                  []string // P6: 版本名是纯大版本号, 回环不适用 (只记录)
	roundtripDiff              []string // P6 违规
	roundtripFailures          []string // P6: legacy 回环失败的名字与原因 (只记录)
	oracleAt                   string   // 标准答案基础部分的采集时间
	rejects                    map[string]int
}

// TestParityOffline 对全部 (架构, 发行版) 执行 P1–P6, 断言没有白名单之外的差异。
func TestParityOffline(t *testing.T) {
	var results []*parityResult
	for _, arch := range parityArches {
		for _, p := range profiles {
			results = append(results, parityOne(t, p, arch))
		}
	}
	for _, r := range results {
		for _, v := range r.violations() {
			t.Errorf("%s/%s: %s", r.arch, r.distro, v)
		}
		whitelisted := 0
		for _, d := range r.latestDiff {
			if d.whitelisted {
				whitelisted++
			}
		}
		t.Logf("%s/%s: 大版本 legacy %v → 新 %v; 最新差异 %d (白名单内 %d); 名字: legacy 列表 %d / 仅可解析 %d, 改名 %d, 合并 %d, 丢失 %d, 新增 %d; "+
			"文件: 相等 %d / 归一相等 %d / 校验和相等 %d / 白名单内不同包 %d / 违规 %d; 校验和核对 %d (差异 %d); 回环成功 %d / 失败 %d / 不一致 %d",
			r.arch, r.distro, r.majorsLegacy, r.majorsNew, len(r.latestDiff), whitelisted, r.namesListed, r.namesResolved,
			len(r.namesRenamed), len(r.namesMerged), len(r.namesLost), r.namesAdded,
			r.fileEqual, len(r.fileRenamed), len(r.fileAlias), len(r.fileWhitelisted), len(r.fileDiff), r.checksumCount, len(r.checksumDiff),
			r.roundtripOK, r.roundtripFail, len(r.roundtripDiff))
	}
	for i := range lostByNameDecision {
		if lostByNameDecision[i].hits == 0 {
			t.Errorf("合并白名单条目 %s %q 本次没有命中: 差异已不存在或名字变了, 请核实后删除或更新",
				lostByNameDecision[i].distro, lostByNameDecision[i].legacy)
		}
	}
	for i := range whitelist {
		if whitelist[i].hits == 0 {
			t.Errorf("白名单条目 %s/%s %d (%s → %s) 本次没有命中: 差异已不存在或名字变了, 请核实后删除或更新",
				whitelist[i].distro, whitelist[i].arch, whitelist[i].major, whitelist[i].legacy, whitelist[i].current)
		}
	}
	for i := range fileWhitelist {
		if fileWhitelist[i].hits == 0 {
			t.Errorf("同名不同包白名单条目 %s/%s %q (%s → %s) 本次没有命中, 请核实后删除或更新",
				fileWhitelist[i].distro, fileWhitelist[i].arch, fileWhitelist[i].name, fileWhitelist[i].legacy, fileWhitelist[i].current)
		}
	}
	// 报告始终渲染一遍, 让导出路径的代码在默认测试里也跑到 (只渲染, 不写任何文件);
	// 每个被检查过的 (架构, 发行版) 都要出现在报告里。
	report := renderParityReport(results)
	for _, r := range results {
		if !strings.Contains(report, r.arch+"/"+r.distro) {
			t.Errorf("对拍报告里没有 %s/%s", r.arch, r.distro)
		}
	}
	if path := os.Getenv("JVM_PARITY_REPORT"); path != "" {
		if manual := os.Getenv("JVM_PARITY_REPORT_MANUAL"); manual != "" {
			part, err := os.ReadFile(manual)
			if err != nil {
				t.Fatalf("读手写部分: %v", err)
			}
			report += string(part)
		}
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("创建报告目录: %v", err)
			}
		}
		if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
			t.Fatalf("写报告: %v", err)
		}
		t.Logf("对拍报告已写入 %s", path)
	}
}

// violations 汇总这个结果里所有不被允许的差异。
func (r *parityResult) violations() []string {
	var vs []string
	for _, m := range r.majorsLost {
		vs = append(vs, fmt.Sprintf("P1: legacy 有大版本 %d 的最新版本, 新结果里没有", m))
	}
	for _, d := range r.latestDiff {
		switch {
		case d.older:
			vs = append(vs, fmt.Sprintf("P2: 大版本 %d 的最新比 legacy 更旧: legacy %s, 新 %s", d.major, d.legacy, d.new))
		case !d.whitelisted:
			vs = append(vs, fmt.Sprintf("P2: 大版本 %d 的最新与 legacy 不同且不在白名单里: legacy %q, 新 %q", d.major, d.legacy, d.new))
		}
	}
	for _, n := range r.namesLost {
		vs = append(vs, fmt.Sprintf("P3: legacy 能安装的版本 %q 在新结果里没有", n))
	}
	vs = append(vs, r.fileDiff...)
	vs = append(vs, r.checksumDiff...)
	vs = append(vs, r.roundtripDiff...)
	return vs
}

// legacy 侧信息的来源标签: 各大版本最新的 Resolve、版本列表、对新名字的回环 Resolve。
const (
	originLatest    = "最新"
	originListed    = "列表"
	originRoundtrip = "回环"
)

// legacyPkg 是 legacy 对某个版本名给过的包信息 (任何来源: 大版本最新、版本列表、回环)。
type legacyPkg struct {
	files     map[string]bool // 去掉 URL 转义后的文件名
	checksums []string        // "算法:hex", 供与新规则的校验和比较
	origins   []string        // 来源标签
}

func (lp *legacyPkg) add(a oracleAsset, origin string) {
	if a.File != "" {
		lp.files[legacyFile(a.File)] = true
	}
	if a.Checksum != "" {
		key := checksumKey(a.Algo, a.Checksum)
		if !slices.Contains(lp.checksums, key) {
			lp.checksums = append(lp.checksums, key)
		}
	}
	lp.origins = append(lp.origins, origin)
}

// checksumKey 把算法名与十六进制值拼成可比较的键; 算法名大小写不敏感, legacy 的空串等价于 sha256。
func checksumKey(algo, hexValue string) string {
	return normalizeAlgo(algo) + ":" + strings.ToLower(hexValue)
}

// offlineChecksumDeps 是离线对拍给来源链注入的取数能力 (运行时注入的是 internal/checksum 加 HTTP
// 客户端, 见 Adapter.checksumDeps): 旁路原文从夹具里读 (采集时取回的 checksum_file), 两份官方索引
// 没有录进夹具, 一律回未命中。
func offlineChecksumDeps(e *entry) checksumDeps {
	return checksumDeps{
		fetch: func(_ string, format checksumFormat, filename string) (string, error) {
			if e.Detail.ChecksumFile == "" {
				// 夹具里没有这个包的旁路原文: 当作取不到。(kona 的 17.0.4 录的是"超过读取上限",
				// 现网那是一条来源异常, 两边都装不了, 见 design §10。)
				return "", fmt.Errorf("%w: 夹具里没有录这个包的旁路文件", checksum.ErrUnavailable)
			}
			return checksum.Parse(checksum.Format(format), e.Detail.ChecksumFile, filename)
		},
		corretto: func(string, int) (string, string, bool, error) { return "", "", false, nil },
		kona:     func(string, string) (string, bool, error) { return "", false, nil },
	}
}

// offlineChecksum 按 profile 的来源链在夹具上求校验和, 调的是运行时同一个 resolveChecksum (R3: 离线
// 对拍、live 对拍与运行时用同一份逻辑, 这里不再留一份最小实现)。
//
// 拿到值时 have 为 true、err 为 nil。拿不到有三种, 都是离线的预期结果而不是违规:
//   - missing: 每一节都落空, profile 容忍 (corretto、zulu 的版本名在离线对拍里算"没有校验和");
//   - errNoChecksum: 每一节都落空, profile 不容忍——多半是官方索引没录进夹具 (corretto、kona), 或这个
//     包的详情没有录 (只录了每个大版本最新的四家);
//   - errInlineChecksumAlgo: 内联算法与 profile 声明不符, 调用方按 P5 违规报出来。
//
// 其余错误 (旁路原文解析不了、profile 声明不合法) 说明夹具或规则有问题, 直接让测试失败。
func offlineChecksum(t *testing.T, p *profile, e *entry, arch string) (algo, hexValue, source string, have bool, err error) {
	t.Helper()
	algo, hexValue, source, missing, err := resolveChecksum(p, e, e.Detail, arch, offlineChecksumDeps(e))
	if err == nil {
		return algo, hexValue, source, !missing && hexValue != "", nil
	}
	if !errors.Is(err, errNoChecksum) && !errors.Is(err, errInlineChecksumAlgo) {
		t.Errorf("%s/%s: 版本 %q 的校验和来源异常 (离线对拍不该出现): %v", arch, p.Name, e.Name, err)
	}
	return "", "", "", false, err
}

// inlineAlgo 返回 profile 给内联校验和声明的算法, 没有内联来源时为空。
func inlineAlgo(p *profile) string {
	for _, s := range p.Checksum {
		if s.Kind == checksumInline {
			return s.Algo
		}
	}
	return ""
}

// parityOne 对一个 (架构, 发行版) 执行 P1–P6。
func parityOne(t *testing.T, p *profile, arch string) *parityResult {
	t.Helper()
	r := &parityResult{arch: arch, distro: p.Name, checksumBySource: map[string]int{}}

	var pkgs []Package
	for _, file := range listFixturesOf(t, p, arch) {
		pkgs = append(pkgs, loadPackages(t, file)...)
	}
	r.rejects = classifyCounts(p, pkgs)
	details := loadIDs(t, arch)
	// 每个文件名的详情 (包括去重时被合并掉的条目), 供核实"同名不同包"白名单里的证据。
	fileDetails := map[string]Detail{}
	for _, pkg := range pkgs {
		if d, ok := details[pkg.ID]; ok && p.Accept(pkg) {
			fileDetails[pkg.Filename] = d
		}
	}
	entries, err := indexEntries(p, pkgs, details)
	if err != nil {
		t.Fatalf("%s/%s: 规则层报错: %v", arch, p.Name, err)
	}
	byName := make(map[string]*entry, len(entries))
	for i := range entries {
		e := &entries[i]
		if prev, ok := byName[e.Name]; ok {
			t.Fatalf("%s/%s: 新结果里名字 %q 重复 (%s 与 %s)", arch, p.Name, e.Name, prev.Filename, e.Filename)
		}
		byName[e.Name] = e
	}
	rels := majors(entries)
	relByMajor := map[int]app.Release{}
	for _, rel := range rels {
		r.majorsNew = append(r.majorsNew, rel.Major)
		relByMajor[rel.Major] = rel
		top := latest(entries, rel.Major).Name
		var flagged []string
		for _, e := range entries {
			if e.Major == rel.Major && e.LatestBuildAvailable && !slices.Contains(flagged, e.Name) {
				flagged = append(flagged, e.Name)
			}
		}
		status := "一致"
		switch {
		case len(flagged) == 0:
			status = "没有标记"
		case !slices.Contains(flagged, top):
			status = "不一致"
		}
		r.lba = append(r.lba, lbaRow{major: rel.Major, latest: top, flagged: flagged, status: status})
	}

	of := loadOracle(t, arch, p.Name)
	if !of.Stable {
		t.Fatalf("%s/%s: 标准答案尚未稳定 (stable=false), 先重跑两次 oracle 阶段", arch, p.Name)
	}
	r.oracleAt = of.CapturedAt

	// legacy 侧: 每个大版本的最新、版本列表、回环结果, 按版本名归到一起。
	legacy := map[string]*legacyPkg{}
	note := func(a oracleAsset, origin string) {
		if a.Name == "" {
			return
		}
		if legacy[a.Name] == nil {
			legacy[a.Name] = &legacyPkg{files: map[string]bool{}}
		}
		legacy[a.Name].add(a, origin)
	}
	for _, major := range oracleMajors(of) {
		om := of.Majors[strconv.Itoa(major)]
		note(om.Latest, originLatest)
		for _, v := range om.Versions {
			note(v, originListed)
		}
	}
	for _, name := range sortedKeys(of.Roundtrip) {
		if a := of.Roundtrip[name].Asset; a != nil {
			note(*a, originRoundtrip)
		}
	}
	// 新结果里"文件 → 名字"的反查, 供版本名按列表字段改写过的发行版 (renamedDistros) 与并入别名的发行版
	// (lostByNameDecision) 把 legacy 的名字按包对回去。只给名字是文件名的函数的发行版建 (byFileDistro):
	// 同一个文件挂了两个名字, 说明这个前提不成立, 直接报错。
	newNameOfFile := make(map[string]string, len(byName))
	if byFileDistro(p.Name) {
		for name, e := range byName {
			if other, dup := newNameOfFile[e.Filename]; dup {
				t.Fatalf("%s/%s: 新结果里文件 %s 同时叫 %s 与 %s, 没法按文件把 legacy 的名字对回去",
					arch, p.Name, e.Filename, other, name)
			}
			newNameOfFile[e.Filename] = name
		}
	}

	// P1 / P2
	legacyOK := map[int]bool{}
	for _, major := range oracleMajors(of) {
		om := of.Majors[strconv.Itoa(major)]
		if om.PatchErr == "" && om.PatchName != "" && om.PatchName != om.Latest.Name {
			r.patchMismatch = append(r.patchMismatch, fmt.Sprintf("%d: patch_name %q ≠ latest.name %q", major, om.PatchName, om.Latest.Name))
		}
		if om.LatestErr != "" || om.Latest.Name == "" {
			if legacyLists(of.Releases, major) {
				r.legacyNoLatest = append(r.legacyNoLatest, fmt.Sprintf("%d: %s", major, orDash(firstLine(om.LatestErr))))
			}
			continue
		}
		legacyOK[major] = true
		r.majorsLegacy = append(r.majorsLegacy, major)
		rel, ok := relByMajor[major]
		if !ok {
			r.majorsLost = append(r.majorsLost, major)
			r.latestRows = append(r.latestRows, latestRow{major: major, legacy: om.Latest.Name, diff: -1})
			continue
		}
		row := latestRow{major: major, legacy: om.Latest.Name, latest: latest(entries, major).Name, diff: -1}
		if lts := legacyLTS(of.Releases, major); lts != rel.LTS {
			row.lts = fmt.Sprintf("legacy %v, 新 %v", lts, rel.LTS)
		}
		if row.latest != row.legacy {
			// 名字按列表字段改写过的发行版: legacy 的最新包在新结果里以新名字出现, 且仍然是最新,
			// 不算差异。
			if current, why := renamedTo(legacy[row.legacy], newNameOfFile); renamedDistros[p.Name] && why == "" && current == row.latest {
				row.renamed = true
			} else {
				d := latestDiffItem{major: major, legacy: row.legacy, new: row.latest}
				d.older = app.CompareVersions(orderKey(p, row.latest), orderKey(p, row.legacy)) < 0
				d.whitelisted = !d.older && whitelistAllows(p.Name, arch, d)
				r.latestDiff = append(r.latestDiff, d)
				row.diff = len(r.latestDiff) - 1
			}
		}
		r.latestRows = append(r.latestRows, row)
	}
	for _, major := range r.majorsNew {
		if !legacyOK[major] {
			r.majorsAdded = append(r.majorsAdded, major)
		}
	}

	// P3 / P4 / P5
	claimedBy := map[string]string{} // 改名之后的新名字 → 占用它的 legacy 名字, 防止两个版本并成一个
	for _, name := range sortedKeys(legacy) {
		r.namesLegacy++
		// legacy 的版本列表给出的名字与"只在精确解析里拿得到"的名字分开计: 后者 legacy 能装,
		// 但 available -a / --major 不展示, 迁移后会多出来。
		if lp := legacy[name]; slices.Contains(lp.origins, originListed) || slices.Contains(lp.origins, originLatest) {
			r.namesListed++
		} else {
			r.namesResolved++
		}
		e, ok := byName[name]
		lp := legacy[name]
		if renamedDistros[p.Name] && len(lp.files) == 0 {
			// legacy 没给这个版本的文件 (kona 的 17.0.4: legacy 自己解析不出这个版本), 没法按文件对回去,
			// 只能退到下面按名字找。记下来, 在报告里单列。
			r.namesNoFile = append(r.namesNoFile, name)
		}
		if renamedDistros[p.Name] && len(lp.files) > 0 {
			// 名字以列表字段为准的发行版按文件对回去, 不能只看名字: legacy 的名字在新结果里可能换了
			// 写法 (legacy 的 kona 8.0.11 指 b2 那个文件, 新结果里叫 8.0.11.b2), 同名也不保证是同一个包。
			current, why := renamedTo(lp, newNameOfFile)
			switch {
			case why != "":
				r.namesLost, r.namesLostWhy = append(r.namesLost, name), append(r.namesLostWhy, name+": "+why)
				continue
			case current != name:
				if _, isLegacy := legacy[current]; isLegacy {
					r.namesLost = append(r.namesLost, name)
					r.namesLostWhy = append(r.namesLostWhy, fmt.Sprintf("%s: 改名成 %q, 而 %q 本身也是 legacy 的名字, 两个版本会并成一个", name, current, current))
					continue
				}
				if other, dup := claimedBy[current]; dup {
					r.namesLost = append(r.namesLost, name)
					r.namesLostWhy = append(r.namesLostWhy, fmt.Sprintf("%s: 与 %s 改名后都成了 %q, 两个版本会并成一个", name, other, current))
					continue
				}
				claimedBy[current] = name
				r.namesRenamed = append(r.namesRenamed, renameItem{legacy: name, current: current})
				e, ok = byName[current]
			}
		}
		if !ok {
			if lostAllowed(t, p.Name, name, lp, byName) {
				r.namesMerged = append(r.namesMerged, name)
				continue
			}
			r.namesLost = append(r.namesLost, name)
			r.namesLostWhy = append(r.namesLostWhy, name+": 新结果里没有, 也不是已知会合并的别名")
			continue
		}
		if len(lp.files) == 0 && len(lp.checksums) == 0 {
			continue // legacy 只给了名字 (轻量查询), 包与校验和都无从比较
		}
		newFile := normalizeFile(p.Name, e.Filename)
		algo, hexValue, source, have, cerr := offlineChecksum(t, p, e, arch)
		key := ""
		if have {
			key = algo + ":" + hexValue
		}
		// 内联算法与 profile 声明不符: 来源链按来源异常处理 (运行时这个版本装不了), 这里按 P5 违规报出来。
		if errors.Is(cerr, errInlineChecksumAlgo) {
			r.checksumDiff = append(r.checksumDiff, fmt.Sprintf("P5: 版本 %q 的内联校验和算法是 %s, profile 声明的是 %s",
				name, e.Detail.ChecksumType, inlineAlgo(p)))
			continue
		}
		// foojay 的内联值是索引时的快照: 旁路里有更新的值且与之不同, 说明厂商重传过包 (信息)。
		if have && source != string(checksumInline) && e.Detail.Checksum != "" && !strings.EqualFold(e.Detail.Checksum, hexValue) {
			r.staleInline = append(r.staleInline, name)
		}
		// legacy 的版本列表会把同名多包都列出来, 所以"新规则的文件在 legacy 的文件集合里"不够:
		// legacy 精确解析 (回环) 实际选的包与新规则不同, 才是真正的"同名不同包"。
		rtFile := ""
		if rec, done := of.Roundtrip[name]; done && rec.Asset != nil && rec.Asset.Name == name && rec.Asset.File != "" {
			rtFile = legacyFile(rec.Asset.File)
		}
		inLegacySet := len(lp.files) > 0 && (lp.files[e.Filename] || lp.files[newFile] || (have && slices.Contains(lp.checksums, key)))
		exactMismatch := rtFile != "" && rtFile != e.Filename && rtFile != newFile && !(have && slices.Contains(lp.checksums, key))
		whitelisted := false
		switch {
		case exactMismatch || !inLegacySet:
			if fileWhitelistAllows(t, p.Name, arch, name, lp.files, e.Filename, fileDetails) != "" {
				r.fileWhitelisted = append(r.fileWhitelisted, name)
				whitelisted = true // 两侧本来就是不同的包, 校验和自然不同, 不比
			} else {
				r.fileDiff = append(r.fileDiff, fmt.Sprintf("P4: 版本 %q (%s) 的包不一致: legacy 精确解析选 %s (列表里有 %s), 新规则 %q",
					name, strings.Join(lp.origins, "/"), orDash(rtFile), strings.Join(quoted(sortedKeys(lp.files)), " / "), e.Filename))
			}
		case lp.files[e.Filename]:
			r.fileEqual++
		case lp.files[newFile]:
			r.fileRenamed = append(r.fileRenamed, name)
		default:
			r.fileAlias = append(r.fileAlias, name)
		}
		if len(lp.checksums) > 0 && !whitelisted {
			sameAlgo := false
			for _, c := range lp.checksums {
				if have && strings.HasPrefix(c, algo+":") {
					sameAlgo = true
				}
			}
			switch {
			case !have:
				r.checksumNoData++ // 新规则这边离线没有数据 (如 corretto 的官方索引没录进夹具)
			case !sameAlgo:
				r.checksumNoCompare++ // 算法不同, 无法比较 (如 kona: legacy 走官方索引的 sha256, 离线只有 .md5 旁路)
			case !slices.Contains(lp.checksums, key):
				r.checksumDiff = append(r.checksumDiff, fmt.Sprintf("P5: 版本 %q (%s) 的校验和不一致: legacy %s, 新规则 (%s) %s",
					name, strings.Join(lp.origins, "/"), strings.Join(lp.checksums, " / "), source, key))
			default:
				r.checksumCount++
				r.checksumBySource[source]++
			}
		}
	}
	r.namesAdded = len(entries) - (r.namesLegacy - len(r.namesLost) - len(r.namesMerged))

	// 信息: 详情已全量录制的发行版 (detailFull) 里, 新规则拿不到任何校验和的版本名。这些发行版的
	// 来源链只有内联值与旁路, 详情齐了还拿不到就是 foojay 确实没给。
	if detailFull[p.Name] && !slices.ContainsFunc(p.Checksum, func(s checksumSource) bool { return s.Kind == checksumIndex }) {
		for _, name := range sortedKeys(byName) {
			if _, _, _, have, _ := offlineChecksum(t, p, byName[name], arch); have {
				continue
			}
			r.noChecksum = append(r.noChecksum, name)
			if lp := legacy[name]; lp != nil && len(lp.checksums) > 0 {
				r.noChecksumVerified++
			}
		}
	}

	// P6
	for _, name := range sortedKeys(of.Roundtrip) {
		rec := of.Roundtrip[name]
		if rec.Err != "" {
			r.roundtripFail++
			r.roundtripFailures = append(r.roundtripFailures, name+": "+firstLine(rec.Err))
			continue
		}
		r.roundtripOK++
		switch {
		case rec.Asset == nil:
			r.roundtripDiff = append(r.roundtripDiff, fmt.Sprintf("P6: 版本 %q: legacy 既没报错也没返回 Asset", name))
		case isPureMajor(name):
			// 两边的 Resolve 对纯大版本号都是"该大版本最新", 不是精确匹配; 包的比较已在 P4 里做过。
			r.pureMajor = append(r.pureMajor, fmt.Sprintf("%s → legacy 解析出 %s", name, rec.Asset.Name))
		case rec.Asset.Name != name:
			r.roundtripDiff = append(r.roundtripDiff, fmt.Sprintf("P6: 版本 %q: legacy 解析出了别的版本 %q", name, rec.Asset.Name))
		default:
			// 名字是文件名的函数的发行版 (byFileDistro) 按文件对回去, 与 P3 同一口径: 名字按列表字段改写过
			// (renamedDistros)、或并入了同文件的另一个名字 (lostByNameDecision) 之后, legacy 解析出的那个
			// 文件在新结果里换了名字存在。其余发行版直接看名字在不在。
			inNew := false
			if byFileDistro(p.Name) {
				if current, why := renamedTo(legacy[name], newNameOfFile); why == "" && byName[current].Filename == legacyFile(rec.Asset.File) {
					inNew = true
				}
			} else {
				_, inNew = byName[name]
			}
			if !inNew {
				r.roundtripDiff = append(r.roundtripDiff, fmt.Sprintf("P6: 版本 %q: legacy 能解析, 但它 (的包) 不在新结果里", name))
			}
		}
	}
	return r
}

// isPureMajor 报告版本名是否就是一个裸的大版本号 ("12")。
func isPureMajor(name string) bool {
	_, err := strconv.Atoi(name)
	return err == nil
}

// whitelistAllows 判断一条"最新版本"差异是否落在白名单里, 并给命中的条目计数。
func whitelistAllows(distro, arch string, d latestDiffItem) bool {
	for i := range whitelist {
		w := &whitelist[i]
		if w.distro == distro && (w.arch == "" || w.arch == arch) && w.major == d.major && w.legacy == d.legacy && w.current == d.new {
			w.hits++
			return true
		}
	}
	return false
}

// fileWhitelistAllows 判断一条"同名不同包"是否落在 fileWhitelist 里 (legacy 的文件集合里要有表里
// 记的那个文件, 新规则的文件要逐字相等), 返回证据并给命中的条目计数。命中时顺带核实证据成立:
// legacy 选的那个包在 foojay 里既没有内联校验和也没有 checksum_uri。详情没录进夹具 (核实不了)
// 或证据不成立都报错并视为不命中——证据不成立说明 foojay 已经补上了校验和, 该改回去用 legacy 的包。
func fileWhitelistAllows(t *testing.T, distro, arch, name string, legacyFiles map[string]bool, current string, fileDetails map[string]Detail) string {
	t.Helper()
	for i := range fileWhitelist {
		w := &fileWhitelist[i]
		if !(w.distro == distro && (w.arch == "" || w.arch == arch) && w.name == name && legacyFiles[w.legacy] && w.current == current) {
			continue
		}
		d, ok := fileDetails[w.legacy]
		switch {
		case !ok || d.DirectDownloadURI == "":
			t.Errorf("%s/%s: 白名单条目 %q 的证据核实不了: %s 的 /ids 详情没有录进夹具", distro, arch, name, w.legacy)
		case d.Checksum != "" || d.ChecksumURI != "":
			t.Errorf("%s/%s: 白名单条目 %q 的证据不成立: %s 在 foojay 里有校验和 (内联 %q, checksum_uri %q), 应该改规则去用它",
				distro, arch, name, w.legacy, d.Checksum, d.ChecksumURI)
		default:
			w.hits++
			return w.evidence
		}
		return ""
	}
	return ""
}

// legacyFile 还原 legacy 直链文件名里的 URL 转义 (dragonwell 的文件名里 %2B 是 +)。
func legacyFile(f string) string {
	if u, err := url.PathUnescape(f); err == nil {
		return u
	}
	return f
}

// normalizeAlgo 把算法名归一: legacy 的空串等价于 sha256。
func normalizeAlgo(algo string) string {
	if algo == "" {
		return "sha256"
	}
	return strings.ToLower(algo)
}

// oracleMajors 返回标准答案里有记录的大版本号 (升序)。
func oracleMajors(of *oracleFile) []int {
	majors := make([]int, 0, len(of.Majors))
	for k := range of.Majors {
		if n, err := strconv.Atoi(k); err == nil {
			majors = append(majors, n)
		}
	}
	sort.Ints(majors)
	return majors
}

// legacyLists 报告 legacy 的 Available 是否列出了某个大版本 (不看 LTS 标记)。
func legacyLists(releases []oracleRelease, major int) bool {
	for _, rel := range releases {
		if rel.Major == major {
			return true
		}
	}
	return false
}

// legacyLTS 返回 legacy 对某个大版本的 LTS 标记; 没有列出该大版本时为 false。
func legacyLTS(releases []oracleRelease, major int) bool {
	for _, rel := range releases {
		if rel.Major == major {
			return rel.LTS
		}
	}
	return false
}

func sortedKeys[M ~map[string]V, V any](m M) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func quoted(xs []string) []string {
	out := make([]string, 0, len(xs))
	for _, x := range xs {
		out = append(out, strconv.Quote(x))
	}
	return out
}

func orDash(s string) string {
	if s == "" {
		return "(没有返回)"
	}
	return s
}

func orEmpty(s string) string {
	if s == "" {
		return "(无)"
	}
	return s
}

// firstLine 取错误信息的第一行并限制长度, 供报告引用。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// renderParityReport 把对拍结果渲染成 markdown 报告 (内容清单见 implement.md 第 9 步)。
func renderParityReport(results []*parityResult) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	md := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ") }
	sum := func(f func(r *parityResult) int) int {
		n := 0
		for _, r := range results {
			n += f(r)
		}
		return n
	}
	latestDiffs := func(keep func(d latestDiffItem) bool) int {
		n := 0
		for _, r := range results {
			for _, d := range r.latestDiff {
				if keep(d) {
					n++
				}
			}
		}
		return n
	}

	w("# 对拍报告: foojay 规则层 × legacy 标准答案\n\n")
	w("由 `TestParityOffline` 在录制的夹具上离线算出 (设置 `JVM_PARITY_REPORT` 导出), 生成于 %s, 不联网。"+
		"文末「人工核对与未决项」一节是手写的 (单独存放在 parity-report-manual.md, 设置 `JVM_PARITY_REPORT_MANUAL` 时自动接在末尾)。\n\n",
		time.Now().Format("2006-01-02 15:04"))

	w("## 结论\n\n")
	violations := sum(func(r *parityResult) int { return len(r.violations()) })
	w("- 不被允许的差异 (违规): **%d** 处", violations)
	if violations > 0 {
		w(" — 见文末「违规明细」")
	}
	w("。\n")
	w("- 大版本: legacy 能解析出最新版的 %d 个 (架构, 发行版, 大版本) 组合里, 新结果缺 %d 个; 新结果多出 %d 个大版本 (有包就列)。\n",
		sum(func(r *parityResult) int { return len(r.majorsLegacy) }),
		sum(func(r *parityResult) int { return len(r.majorsLost) }),
		sum(func(r *parityResult) int { return len(r.majorsAdded) }))
	nOlder := latestDiffs(func(d latestDiffItem) bool { return d.older })
	nWhitelisted := latestDiffs(func(d latestDiffItem) bool { return d.whitelisted })
	nUnattributed := latestDiffs(func(d latestDiffItem) bool { return !d.older && !d.whitelisted })
	w("- 各大版本最新: %d 处与 legacy 不同, 其中 %d 处在白名单内 (全部有厂商侧证据), %d 处新结果比 legacy 更旧, %d 处未归因。\n",
		nWhitelisted+nOlder+nUnattributed, nWhitelisted, nOlder, nUnattributed)
	w("- 版本名: legacy 版本列表给出的 %d 个名字里, 新结果缺 %d 个",
		sum(func(r *parityResult) int { return r.namesListed }),
		sum(func(r *parityResult) int { return len(r.namesLost) }))
	nRenamed := sum(func(r *parityResult) int { return len(r.namesRenamed) })
	nMerged := sum(func(r *parityResult) int { return len(r.namesMerged) })
	if nRenamed+nMerged > 0 {
		w(", %d 个按列表字段改了名、%d 个并入了同文件的另一个名字 (包一个不少、一一对应, 明细见 P3)", nRenamed, nMerged)
	}
	w("; legacy 列表不展示、但按名字能装的 %d 个, 新结果里也都有; "+
		"新结果另有 %d 个名字 (legacy 既不列, 也解析不了)。\n",
		sum(func(r *parityResult) int { return r.namesResolved }),
		sum(func(r *parityResult) int { return r.namesAdded }))
	w("- 同名同包 (P4): %d 个版本名两边文件名逐字相等, %d 个归一后相等 (aka.ms 标签名对 CDN 文件名), "+
		"%d 个文件名不同但校验和相等 (同一个文件的两套名字), %d 个是真正不同的包且在白名单内 (zulu 的重建包), %d 个违规。\n",
		sum(func(r *parityResult) int { return r.fileEqual }),
		sum(func(r *parityResult) int { return len(r.fileRenamed) }),
		sum(func(r *parityResult) int { return len(r.fileAlias) }),
		sum(func(r *parityResult) int { return len(r.fileWhitelisted) }),
		sum(func(r *parityResult) int { return len(r.fileDiff) }))
	w("- 校验和 (P5): 离线可比且相等 %d 条 (内联 %d、旁路 %d), 不一致 %d 条; 离线无法核对的 %d 条, "+
		"两边算法不同无法比较的 %d 条。foojay 内联值与厂商旁路不一致 (内联已过期) 的有 %d 条。\n",
		sum(func(r *parityResult) int { return r.checksumCount }),
		sum(func(r *parityResult) int { return r.checksumBySource[string(checksumInline)] }),
		sum(func(r *parityResult) int {
			return r.checksumBySource[string(checksumURI)] + r.checksumBySource[string(checksumSidecar)]
		}),
		sum(func(r *parityResult) int { return len(r.checksumDiff) }),
		sum(func(r *parityResult) int { return r.checksumNoData }),
		sum(func(r *parityResult) int { return r.checksumNoCompare }),
		sum(func(r *parityResult) int { return len(r.staleInline) }))
	w("- 回环 (P6): legacy 回环成功 %d 个名字, 与新结果不一致 %d 处。\n\n",
		sum(func(r *parityResult) int { return r.roundtripOK }),
		sum(func(r *parityResult) int { return len(r.roundtripDiff) }))

	w("## 采集与稳定性\n\n")
	if entries, err := readManifest(); err == nil && len(entries) > 0 {
		minAt, maxAt := "", ""
		for _, e := range entries {
			if minAt == "" || e.CapturedAt < minAt {
				minAt = e.CapturedAt
			}
			if e.CapturedAt > maxAt {
				maxAt = e.CapturedAt
			}
		}
		w("- foojay 夹具 (`testdata/disco`): %d 份, 采集于 %s 至 %s。\n", len(entries), minAt, maxAt)
	}
	times := map[string]bool{}
	for _, r := range results {
		times[r.oracleAt] = true
	}
	w("- legacy 标准答案 (`testdata/oracle`): %d 份, 基础部分采集于 %s; 全部与上一次采集逐项一致 (`stable=true`)。\n",
		len(results), timeSpan(sortedKeys(times)))
	w("- 上游挂在 CDN 后面, 各边缘节点缓存的新鲜度不同, legacy 的返回会随命中的节点变化 (实测 zulu 的 LatestPatch 两次采集相差一个版本), 所以标准答案以连续两次一致为准。\n\n")

	w("## 各 (架构, 发行版) 概览\n\n")
	w("| 架构/发行版 | 大版本 legacy → 新 | 最新差异 (白名单内) | 未归因 | 新增名字 | 改名 | 丢失名字 | 校验和核对 | 回环成功 / 失败 |\n| --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range results {
		inList, unattributed := 0, 0
		for _, d := range r.latestDiff {
			switch {
			case d.whitelisted:
				inList++
			case !d.older:
				unattributed++
			}
		}
		w("| %s/%s | %s → %s | %d | %d | %d | %d | %d | %d | %d / %d |\n",
			r.arch, r.distro, joinInts(r.majorsLegacy), joinInts(r.majorsNew), inList, unattributed, r.namesAdded,
			len(r.namesRenamed)+len(r.namesMerged), len(r.namesLost), r.checksumCount, r.roundtripOK, r.roundtripFail)
	}
	w("\n新结果多出的大版本是「有包就列」(决定 D9) 的结果, 不是丢失。\n\n")

	w("## P1: 大版本集合的变化\n\n")
	w("| 架构/发行版 | legacy 有、新结果没有 (违规) | 新结果多出 |\n| --- | --- | --- |\n")
	for _, r := range results {
		w("| %s/%s | %s | %s |\n", r.arch, r.distro, joinLoss(r.majorsLost), joinInts(r.majorsAdded))
	}
	w("\nlegacy 列出了大版本却解析不出最新版的 (只记录):\n\n")
	nNoLatest := 0
	for _, r := range results {
		for _, s := range r.legacyNoLatest {
			nNoLatest++
			w("- %s/%s %s\n", r.arch, r.distro, md(s))
		}
	}
	if nNoLatest == 0 {
		w("- 无。\n")
	}
	w("\nLTS 标记不同的大版本 (信息; 新结果取该大版本最新包的 `term_of_support`):\n\n")
	nLTS := 0
	for _, r := range results {
		for _, row := range r.latestRows {
			if row.lts != "" {
				nLTS++
				w("- %s/%s %d: %s\n", r.arch, r.distro, row.major, row.lts)
			}
		}
	}
	if nLTS == 0 {
		w("- 无。\n")
	}

	w("\n## P2: 各大版本最新的对照\n\n")
	w("只列 legacy 能解析出最新版的大版本。`归因` 一列非空的行是差异及其厂商侧证据。\n\n")
	w("| 架构/发行版 | 大版本 | legacy | 新规则 | 归因 |\n| --- | --- | --- | --- | --- |\n")
	for _, r := range results {
		for _, row := range r.latestRows {
			why := ""
			switch {
			case row.renamed:
				why = "改名 (按列表字段), 包相同"
			case row.diff < 0 && row.latest == "":
				why = "**违规: 新结果没有这个大版本**"
			case row.diff < 0:
				// 一致
			case r.latestDiff[row.diff].older:
				why = "**违规: 新结果更旧**"
			case r.latestDiff[row.diff].whitelisted:
				why = whitelistEvidence(r.distro, r.arch, r.latestDiff[row.diff])
			default:
				why = "**违规: 未归因**"
			}
			w("| %s/%s | %d | %s | %s | %s |\n", r.arch, r.distro, row.major, row.legacy, orEmpty(row.latest), md(why))
		}
	}
	w("\nlegacy 自身的 `patch_name` 与 `latest.name` 不一致的大版本 (只记录): ")
	nPM := 0
	for _, r := range results {
		for _, s := range r.patchMismatch {
			nPM++
			if nPM == 1 {
				w("\n")
			}
			w("- %s/%s %s\n", r.arch, r.distro, s)
		}
	}
	if nPM == 0 {
		w("无。\n")
	}

	w("\n### foojay 的 `latest_build_available` 标记 (交叉印证, 信息)\n\n")
	w("foojay 给一部分包标了 `latest_build_available`。把它指向的版本与新规则算出的最新对照, 只作旁证, 不参与判断: ")
	nSame, nNone, nDiff := 0, 0, 0
	for _, r := range results {
		for _, row := range r.lba {
			switch row.status {
			case "一致":
				nSame++
			case "没有标记":
				nNone++
			default:
				nDiff++
			}
		}
	}
	w("%d 个大版本一致, %d 个 foojay 没有标记, %d 个不一致。\n", nSame, nNone, nDiff)
	if nDiff > 0 {
		w("\n不一致的大版本 (legacy 也没覆盖的线, 以本表的对照为准人工核对):\n\n")
		for _, r := range results {
			for _, row := range r.lba {
				if row.status == "不一致" {
					w("- %s/%s %d: 标记指向 %s, 新规则的最新是 %s\n", r.arch, r.distro, row.major, strings.Join(row.flagged, "、"), row.latest)
				}
			}
		}
	}

	w("\n## P3: 版本名\n\n")
	w("| 架构/发行版 | legacy 列表给出 | 仅精确解析可得 | 改名 | 并入别名 | 新结果缺 (违规) | 新结果多出 |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range results {
		w("| %s/%s | %d | %d | %d | %d | %d | %d |\n", r.arch, r.distro, r.namesListed, r.namesResolved,
			len(r.namesRenamed), len(r.namesMerged), len(r.namesLost), r.namesAdded)
	}
	for _, r := range results {
		if len(r.namesLost) > 0 {
			w("\n%s/%s 缺失的名字: %s", r.arch, r.distro, md(strings.Join(quoted(r.namesLost), " ")))
		}
	}
	w("\n\n「改名」与「并入别名」是版本名改为只由列表项推出 (不读 `/ids` 详情里的 release tag) 的结果, 包一个不少、一一对应:\n\n")
	for _, r := range results {
		if len(r.namesRenamed) == 0 {
			continue
		}
		pairs := make([]string, 0, len(r.namesRenamed))
		for _, it := range r.namesRenamed {
			pairs = append(pairs, it.legacy+" → "+it.current)
		}
		w("- **%s/%s** 改名 %d 个 (legacy 名字 → 新名字): %s。\n", r.arch, r.distro, len(pairs), strings.Join(pairs, "、"))
	}
	for _, r := range results {
		if len(r.namesMerged) > 0 {
			w("- **%s/%s** 并入别名: %s (同一个 zip 挂在两个写法不一的 tag 下, legacy 列成两个版本)。\n", r.arch, r.distro, strings.Join(r.namesMerged, "、"))
		}
	}
	for _, r := range results {
		if len(r.namesNoFile) > 0 {
			w("- **%s/%s** 无法按文件核实: %s (legacy 自己解析不出这个版本, 没给文件, 只按名字对上了)。\n", r.arch, r.distro, strings.Join(r.namesNoFile, "、"))
		}
	}
	w("\n其余三类名字的含义:\n\n")
	w("- 「legacy 列表给出」: legacy 的 `ListVersions` 与各大版本最新给出的名字, 即现在 `available -a` / `--major` 展示的全部。\n")
	w("- 「仅精确解析可得」: legacy 的版本列表不展示、但按名字 `Resolve` 能装的版本。legacy 的列表被上游截断 " +
		"(temurin 每个大版本只回最新 20 条, zulu 每个大版本缺最新的几条; microsoft、corretto、graalvm 只回每个大版本最新一条)。迁移后它们会出现在版本列表里。\n")
	w("- 「新结果多出」: legacy 既不列、也解析不了的名字。主要是 legacy 的 `Resolve` 明确拒绝的历史版本 (corretto、zulu、graalvm 等, 见 P6 的回环失败清单) 与写死大版本之外的名字 (semeru)。\n")

	w("\n## P4: 同名同包\n\n")
	w("| 架构/发行版 | 文件名相等 | 归一后相等 | 校验和相等 | 白名单内的不同包 | 违规 |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, r := range results {
		w("| %s/%s | %d | %d | %d | %d | %d |\n", r.arch, r.distro, r.fileEqual, len(r.fileRenamed), len(r.fileAlias), len(r.fileWhitelisted), len(r.fileDiff))
	}
	w("\n「归一后相等」的已知形态 (每条带证据):\n\n")
	for _, distro := range sortedKeys(fileEquivalence) {
		w("- **%s**: %s。涉及 %s。\n", distro, fileEquivalence[distro].note, renamedNames(results, distro))
	}
	w("\n「校验和相等」的版本名 (文件名不同, 字节相同):\n\n")
	for _, r := range results {
		if len(r.fileAlias) > 0 {
			w("- %s/%s: %s。\n", r.arch, r.distro, strings.Join(r.fileAlias, "、"))
		}
	}
	w("\n### 白名单内的不同包\n\n")
	w("| 架构/发行版 | 版本名 | legacy 的包 | 新规则的包 | 本次命中 | 证据 |\n| --- | --- | --- | --- | --- | --- |\n")
	for _, e := range fileWhitelist {
		w("| %s/%s | %s | %s | %s | %d | %s |\n", allArches(e.arch), e.distro, e.name, e.legacy, e.current, e.hits, md(e.evidence))
	}

	w("\n## P5: 校验和\n\n")
	w("新规则这边的校验和按 profile 声明的来源链取第一个离线有数据的来源: 内联值 (`/ids` 的 `checksum`)、旁路文件 (`checksum_uri` 或直链加后缀, 内容已录进夹具)。官方索引 (corretto、kona) 没有录进夹具。\n\n")
	w("| 架构/发行版 | 相等: 内联 / 旁路 | 不一致 | 离线无法核对 | 算法不同不可比 |\n| --- | --- | --- | --- | --- |\n")
	for _, r := range results {
		w("| %s/%s | %d / %d | %d | %d | %d |\n", r.arch, r.distro,
			r.checksumBySource[string(checksumInline)], r.checksumBySource[string(checksumURI)]+r.checksumBySource[string(checksumSidecar)],
			len(r.checksumDiff), r.checksumNoData, r.checksumNoCompare)
	}
	w("\n「离线无法核对」多数是夹具没有为这个发行版录全量详情或旁路 (只录了每个大版本的最新包), 以及官方索引没有录进夹具; " +
		"foojay 确实没给校验和的版本名单列在下面。\n")
	noCS, noCSV := 0, 0
	for _, r := range results {
		if len(r.noChecksum) > 0 {
			noCS += len(r.noChecksum)
			noCSV += r.noChecksumVerified
			w("\n- **%s/%s**: foojay 没给任何校验和的版本名 %d 个 (其中 legacy 能给出校验和的 %d 个): %s。\n",
				r.arch, r.distro, len(r.noChecksum), r.noChecksumVerified, strings.Join(r.noChecksum, "、"))
		}
	}
	if noCS > 0 {
		w("\n共 %d 个版本名 (legacy 能校验的 %d 个)。这些包按 profile 的声明走「警告并继续」(决定 D3); "+
			"不给 zulu 补 Azul Metadata API 这个校验和来源 (用户决定 2026-12-05, 父任务 design Q3: 不平白增加复杂度)。\n", noCS, noCSV)
	}
	w("\n**foojay 的内联校验和会过期。** 下面这些版本名上, foojay 的内联 `checksum` 与厂商旁路文件里的值不同, " +
		"逐个核对过旁路与 legacy (厂商 API) 一致, 是 Adoptium 重传过包、foojay 的索引没有跟着更新: ")
	nStale := 0
	for _, r := range results {
		for _, name := range r.staleInline {
			nStale++
			if nStale == 1 {
				w("\n")
			}
			w("- %s/%s %s\n", r.arch, r.distro, name)
		}
	}
	if nStale == 0 {
		w("无。\n")
	}
	w("\n所以 temurin 与 temurin-ea 的来源链是旁路优先、内联兜底; 全量核对放在并行任务 P1 (`internal/checksum`, 以本报告的标准答案为对照)。\n")

	w("\n## P6: 回环\n\n")
	w("| 架构/发行版 | legacy 回环成功 / 失败 / 不一致 | 纯大版本号的版本名 (不适用) |\n| --- | --- | --- |\n")
	for _, r := range results {
		w("| %s/%s | %d / %d / %d | %s |\n", r.arch, r.distro, r.roundtripOK, r.roundtripFail, len(r.roundtripDiff), strings.Join(r.pureMajor, "; "))
	}
	w("\n### legacy 回环失败的名字 (只记录)\n\n")
	w("这些名字新结果里有, legacy 的 `Resolve` 解析不出来。按错误信息的模板归类 (数字抹掉后的文本), 每类列前几个例子:\n\n")
	for _, r := range results {
		if r.roundtripFail == 0 {
			continue
		}
		w("- **%s/%s** (%d 个):\n", r.arch, r.distro, r.roundtripFail)
		for _, g := range groupFailures(r.roundtripFailures) {
			w("  - %d 个 `%s`, 如 %s\n", g.n, md(g.template), md(strings.Join(g.examples, ", ")))
		}
	}

	w("\n## 被拒条目按原因计数\n\n")
	w("| 架构/发行版 | 接受 | 拒绝 |\n| --- | --- | --- |\n")
	for _, r := range results {
		w("| %s/%s | %d | %s |\n", r.arch, r.distro, r.rejects[""], rejectCounts(r.rejects))
	}

	w("\n## 白名单: 各大版本最新\n\n")
	w("| 发行版 | 架构 | 大版本 | legacy | 新规则 | 本次命中 | 证据 |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, e := range whitelist {
		w("| %s | %s | %d | %s | %s | %d | %s |\n", e.distro, allArches(e.arch), e.major, e.legacy, e.current, e.hits, md(e.evidence))
	}

	w("\n## 违规明细\n\n")
	n := 0
	for _, r := range results {
		for _, v := range r.violations() {
			n++
			w("%d. %s/%s: %s\n", n, r.arch, r.distro, md(v))
		}
	}
	if n == 0 {
		w("无。\n")
	}

	w("\n## 人工核对与未决项 (手写)\n\n")
	return b.String()
}

// allArches 把"两个架构都适用"的白名单条目显示成「全部」。
func allArches(arch string) string {
	if arch == "" {
		return "全部"
	}
	return arch
}

// timeSpan 把一组已排序的时间戳压成 "最早 至 最晚"。
func timeSpan(times []string) string {
	switch len(times) {
	case 0:
		return "(无)"
	case 1:
		return times[0]
	}
	return times[0] + " 至 " + times[len(times)-1]
}

// renamedNames 列出某个发行版里"归一后相等"的版本名。
func renamedNames(results []*parityResult, distro string) string {
	var names []string
	for _, r := range results {
		if r.distro == distro && len(r.fileRenamed) > 0 {
			names = append(names, r.arch+": "+strings.Join(r.fileRenamed, "、"))
		}
	}
	return strings.Join(names, "; ")
}

func whitelistEvidence(distro, arch string, d latestDiffItem) string {
	for _, e := range whitelist {
		if e.distro == distro && (e.arch == "" || e.arch == arch) && e.major == d.major && e.legacy == d.legacy && e.current == d.new {
			return e.evidence
		}
	}
	return ""
}

// failureGroup 是一类回环失败: 同一个错误模板下的条数与例子。
type failureGroup struct {
	template string
	n        int
	examples []string
}

// groupFailures 把「名字: 错误」按错误信息的模板归类 (数字抹掉), 每类最多留 4 个例子。
func groupFailures(failures []string) []failureGroup {
	order := []string{}
	byTemplate := map[string]*failureGroup{}
	for _, f := range failures {
		name, msg, _ := strings.Cut(f, ": ")
		template := stripDigits(msg)
		g := byTemplate[template]
		if g == nil {
			g = &failureGroup{template: template}
			byTemplate[template] = g
			order = append(order, template)
		}
		g.n++
		if len(g.examples) < 4 {
			g.examples = append(g.examples, name)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		if byTemplate[order[i]].n != byTemplate[order[j]].n {
			return byTemplate[order[i]].n > byTemplate[order[j]].n
		}
		return order[i] < order[j]
	})
	out := make([]failureGroup, 0, len(order))
	for _, template := range order {
		out = append(out, *byTemplate[template])
	}
	return out
}

func stripDigits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return -1
		}
		return r
	}, s)
}

func joinLoss(xs []int) string {
	if len(xs) == 0 {
		return "无"
	}
	return "**" + joinInts(xs) + "**"
}

func joinInts(xs []int) string {
	parts := make([]string, 0, len(xs))
	for _, x := range xs {
		parts = append(parts, strconv.Itoa(x))
	}
	return strings.Join(parts, " ")
}
