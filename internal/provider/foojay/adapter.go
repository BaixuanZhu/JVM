package foojay

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"jvm/internal/app"
	"jvm/internal/checksum"
	"jvm/internal/provider"
)

// Adapter 实现 Provider 与 Configurable; 注册在 register.go (每张 profile 一个实例, init 里完成)。
var (
	_ provider.Provider     = (*Adapter)(nil)
	_ provider.Configurable = (*Adapter)(nil)
)

// Adapter 是按 profile 参数化的通用 provider: 一张 profile 一个实例, 实现 provider.Provider 与
// provider.Configurable。列表与详情经 Client 取 (client.go), 归并、命名、同名去重用规则层
// (merge.go / profiles.go), 校验和按 profile 的来源链对接 internal/checksum。
//
// 列表在进程内按 (架构, release_status, version 参数) 记住: 同一条命令里 available 先调 Available
// 再并发调每个大版本的 LatestPatch / ListVersions, 列表只拉一次 (见 list)。
type Adapter struct {
	provider.Base // ShortSemver / ResolveReleaseName 用默认实现 (名字已经是干净形式)

	p      *profile
	client *Client

	// warn 是 Configure 收到非法 arch 时的提示出口, 默认打到 stderr。
	warn func(string)
	// gaMajors 给出 GA 有哪些大版本, 只有 temurin-ea 用 (EA 的探测范围是 GA 最大大版本加一、加二),
	// 经 WithGAMajors 注入; 没注入时 EA 的 Available 报编程错误, 不猜。
	gaMajors func() ([]app.Release, error)
	// 两个官方索引的取数函数, 默认是 internal/checksum 的实现 (它们不收 client), 测试替换。
	fetchCorrettoIndex func() (*checksum.CorrettoIndex, error)
	fetchKonaIndex     func() (*checksum.KonaIndex, error)

	arch, mirror string // Configure 注入; 没配置过时架构是 x64、不走镜像

	mu    sync.Mutex
	lists map[string]*listMemo // 键是列表请求的 version 参数 (空串 = 不带)

	// 官方索引按实例只取一次: 取到后记住, 取失败不记住 (下一次调用重试)。
	indexMu     sync.Mutex
	correttoIdx *checksum.CorrettoIndex
	konaIdx     *checksum.KonaIndex
}

// Option 是 NewAdapter 的可选项。
type Option func(*Adapter)

// WithGAMajors 注入"GA 有哪些大版本"的来源, 只有 temurin-ea 需要: EA 适配器靠 GA 的最大大版本
// 决定探测哪两个大版本 (eaProbeMajors)。注入的必须是完整的 GA 清单: 注册时传 temurin 适配器在
// x64 下的 Available (另建一个 Configure 成 x64 的实例), 不能传同架构的那个——foojay 的 temurin GA
// 列表在 aarch64 下只有 21 / 23, 拿它当"GA 最大大版本"会去探测 24 / 25, 探不到 28 (采集夹具时
// 同样从 x64 列表推导)。
func WithGAMajors(f func() ([]app.Release, error)) Option {
	return func(a *Adapter) { a.gaMajors = f }
}

// NewAdapter 给一张 profile 建适配器。c 为 nil 时用默认客户端 (正式根地址与 app.HTTPClient)。
func NewAdapter(p *profile, c *Client, opts ...Option) *Adapter {
	if p == nil {
		panic("foojay: NewAdapter 收到 nil profile")
	}
	if c == nil {
		c = &Client{}
	}
	a := &Adapter{
		p:                  p,
		client:             c,
		warn:               func(msg string) { fmt.Fprintln(os.Stderr, msg) },
		fetchCorrettoIndex: checksum.FetchCorrettoIndex,
		fetchKonaIndex:     checksum.FetchKonaIndex,
		arch:               app.ArchX64,
		lists:              map[string]*listMemo{},
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Name 返回发行版标识 (目录前缀、distro@ 语法、provider.Get 的键)。
func (a *Adapter) Name() string { return a.p.Name }

// DisplayName 返回用户可见的发行版名。
func (a *Adapter) DisplayName() string { return a.p.DisplayName }

// Configure 实现 provider.Configurable: 程序启动时 (provider.ConfigureAll) 注入目标架构与下载镜像。
// arch 经 app.NormArch 规范化 (x64 / aarch64 及其别名); 非法值提示一行并回退 x64, 空值保持现状。
// mirror 原样保存, 走不走镜像在组装 Asset 时按 profile 的镜像规则决定 (mirrorURL), "none" 表示
// 不走镜像。只在查询开始前调用, 不与查询并发。
func (a *Adapter) Configure(cfgArch, cfgMirror string) {
	if v := strings.TrimSpace(cfgArch); v != "" {
		if norm, ok := app.NormArch(v); ok {
			a.arch = norm
		} else {
			a.warn(fmt.Sprintf("不支持的架构 %q (仅支持 x64 / aarch64), 回退 x64", v))
			a.arch = app.ArchX64
		}
	}
	a.mirror = cfgMirror
}

// ---- 列表的进程内记忆 ----

// listMemo 是一份列表在进程内的记忆。同一个键只发一次列表请求: 并发的首次调用在 once 上等
// 同一个结果, 成功与失败都会被等到。
type listMemo struct {
	once     sync.Once
	accepted []Package // 通过归类并过完 Prepare 的条目 (去重之前), Resolve 按名字找候选用
	entries  []entry   // 按名字去重之后的条目
	err      error
}

// list 取某键的列表 memo, 首次访问时加载。失败不固化: 加载失败的键从表里删掉, 已经在等这次
// 结果的调用拿到同一个错误, 之后的调用重新拉 (sync.Once 会把失败也记住, 所以要删)。
// 键是列表请求的 version 参数: GA 整份列表的键是空串, EA 按大版本一份 (键是大版本号)。
func (a *Adapter) list(version string) (*listMemo, error) {
	if a.p.ReleaseStatus == "ea" && version == "" {
		// 不带 version 的 EA 全量有一千多条, 永远不拉: EA 只按大版本列。
		return nil, fmt.Errorf("foojay: %s 的列表只能按大版本取 (适配器内部错误)", a.p.Name)
	}
	a.mu.Lock()
	m, ok := a.lists[version]
	if !ok {
		m = &listMemo{}
		a.lists[version] = m
	}
	a.mu.Unlock()

	m.once.Do(func() {
		m.accepted, m.entries, m.err = a.loadList(version)
		if m.err != nil {
			a.mu.Lock()
			if a.lists[version] == m {
				delete(a.lists, version)
			}
			a.mu.Unlock()
		}
	})
	return m, m.err
}

// loadList 拉一份列表并过规则层 (归类、Prepare、命名、去重)。列表阶段不取详情: 版本名只由
// 列表项推出, 详情留给 Resolve。
func (a *Adapter) loadList(version string) ([]Package, []entry, error) {
	pkgs, err := a.client.List(a.p, a.arch, version)
	if err != nil {
		return nil, nil, err
	}
	accepted, err := acceptPackages(a.p, pkgs)
	if err != nil {
		return nil, nil, fmt.Errorf("处理 foojay 的 %s 列表失败 (windows/%s): %w", a.p.DisplayName, a.arch, err)
	}
	entries, err := buildEntries(a.p, accepted, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("处理 foojay 的 %s 列表失败 (windows/%s): %w", a.p.DisplayName, a.arch, err)
	}
	return accepted, dedupeByName(a.p, entries), nil
}

// gaList 取 GA 的整份列表。该架构下一个包都没有时返回 errNoPackages: available 与 install 都走
// 这条, 不悄悄变成空表。
func (a *Adapter) gaList() (*listMemo, error) {
	m, err := a.list("")
	if err != nil {
		return nil, err
	}
	if len(m.entries) == 0 {
		return nil, a.errNoPackages()
	}
	return m, nil
}

// listForMajor 取某个大版本所在的列表: GA 的整份列表, EA 该大版本的那一份。
func (a *Adapter) listForMajor(major int) (*listMemo, error) {
	if a.p.ReleaseStatus == "ea" {
		return a.list(strconv.Itoa(major))
	}
	return a.gaList()
}

// errNoPackages 是该架构下一个包都没有时的错误, 与 legacy 各适配器的 errNoWindowsARM64 同款:
// 说清楚是哪个发行版、哪个架构, 并给出能装的两个替代。
func (a *Adapter) errNoPackages() error {
	return fmt.Errorf("%s 暂未提供 Windows %s 构建。\n   可改用 temurin 或 microsoft: jvm install 21  /  jvm install microsoft@21",
		a.p.DisplayName, archLabel(a.arch))
}

// archLabel 给出错误文案里的架构写法: ARM64 带上规范值 (与 legacy 的文案逐字一致), 其余原样。
func archLabel(arch string) string {
	if arch == app.ArchARM64 {
		return "ARM64 (" + arch + ")"
	}
	return arch
}

// errNoVersion 是"这个大版本 (或版本串) 在该发行版里没有包"的错误: 只留前半句, 不附安装提示
// (没有可装的版本可提示)。
func errNoVersion(distro, input string) error {
	return fmt.Errorf("没有找到 %s 的 %s 版本", distro, input)
}

// ---- Provider: 只读列表的三个方法 ----

// Available 列出该发行版在当前架构下有包的全部大版本 (升序)。LTS 取该大版本最新那个包的
// term_of_support, 不看维护状态, 不设下限 (用户决定 D9: 有包就列)。EA 走探测, 见 availableEA。
func (a *Adapter) Available() ([]app.Release, error) {
	if a.p.ReleaseStatus == "ea" {
		return a.availableEA()
	}
	m, err := a.gaList()
	if err != nil {
		return nil, err
	}
	return majors(m.entries), nil
}

// LatestPatch 返回指定大版本的最新版本, 供 available 表格用。比 Resolve 轻: 名字从列表归并而来,
// 不调 /ids, 只填 ReleaseName / Semver / Major / Distro。
func (a *Adapter) LatestPatch(major int) (*app.Asset, error) {
	m, err := a.listForMajor(major)
	if err != nil {
		return nil, err
	}
	e := latest(m.entries, major)
	if e == nil {
		return nil, errNoVersion(a.p.Name, strconv.Itoa(major))
	}
	return a.lightAsset(e), nil
}

// ListVersions 返回指定大版本的全部版本 (新的在前), 同样不调 /ids。
func (a *Adapter) ListVersions(major int) ([]*app.Asset, error) {
	m, err := a.listForMajor(major)
	if err != nil {
		return nil, err
	}
	vers := versions(m.entries, major)
	if len(vers) == 0 {
		return nil, errNoVersion(a.p.Name, strconv.Itoa(major))
	}
	out := make([]*app.Asset, 0, len(vers))
	for i := range vers {
		out = append(out, a.lightAsset(&vers[i]))
	}
	return out, nil
}

// lightAsset 由列表项拼出只要名字的 Asset (LatestPatch / ListVersions 用), 不带直链与校验和。
func (a *Adapter) lightAsset(e *entry) *app.Asset {
	return &app.Asset{Semver: e.JavaVersion, Major: e.Major, ReleaseName: e.Name, Distro: a.p.Name}
}

// availableEA 探测有 EA 包的大版本: GA 的最大大版本加一、加二各请求一份该大版本的 EA 列表
// (eaProbeMajors), 过了归类还有条目的才算有包。GA 的大版本来自 gaMajors, 没注入是编程错误。
// 两份列表按大版本记住, 随后的 LatestPatch / ListVersions / Resolve 不再请求。
func (a *Adapter) availableEA() ([]app.Release, error) {
	if a.gaMajors == nil {
		return nil, fmt.Errorf("foojay: %s 的适配器没有注入 GA 大版本的来源 (NewAdapter 的 WithGAMajors), 没法确定该探测哪几个大版本",
			a.p.Name)
	}
	rels, err := a.gaMajors()
	if err != nil {
		return nil, fmt.Errorf("取不到 GA 的大版本, 没法确定该给 %s 探测哪几个大版本: %w", a.p.DisplayName, err)
	}
	maxGA := 0
	for _, r := range rels {
		if r.Major > maxGA {
			maxGA = r.Major
		}
	}
	if maxGA == 0 {
		return nil, fmt.Errorf("GA 没有任何大版本, 没法确定该给 %s 探测哪几个大版本", a.p.DisplayName)
	}
	var out []app.Release
	for _, major := range eaProbeMajors(maxGA) {
		m, err := a.list(strconv.Itoa(major))
		if err != nil {
			return nil, err
		}
		out = append(out, majors(m.entries)...)
	}
	if len(out) == 0 {
		return nil, a.errNoPackages()
	}
	return out, nil
}

// ---- Provider: Resolve ----

// Resolve 按 VersionSpec 查单个版本, 返回带直链、镜像与校验和的 Asset。依次尝试:
//   - 纯大版本号: 该大版本最新 (与 legacy 相同的语义);
//   - 其余: 与列表里的版本名逐字匹配。同名多包时把每个候选的 /ids 都取回来再选 (preferEntry)。
//     精确匹配落空后, 按 profile 的宽松写法声明再试一次 (looseSpec: temurin 的 jdk- 前缀别名、
//     semeru 省略 _openj9- 尾巴的短形); 仍落空且输入为点分数字前缀 (如 21.0 / 21.0.13)
//     且不属于切换老写法对照表时, 按段边界前缀取语义最新。装出来的始终是规则层的名字。
//
// 找不到时报中文错误: 该大版本有别的版本时附"装最新"的提示。该架构下没有包时报 errNoPackages。
func (a *Adapter) Resolve(spec app.VersionSpec) (*app.Asset, error) {
	v := strings.TrimSpace(spec.Version)
	if app.IsPureMajor(v) {
		major, _ := strconv.Atoi(v)
		m, err := a.listForMajor(major)
		if err != nil {
			return nil, err
		}
		e := latest(m.entries, major)
		if e == nil {
			return nil, errNoVersion(a.p.Name, v)
		}
		return a.choose(candidates(m.accepted, a.p, e.Name))
	}
	major, err := app.ParseMajorOfVersion(v)
	if err != nil {
		return nil, err
	}
	m, err := a.listForMajor(major)
	if err != nil {
		return nil, err
	}
	cands := candidates(m.accepted, a.p, v)
	if len(cands) == 0 {
		if cands, err = a.looseCandidates(m, major, v); err != nil {
			return nil, err
		}
	}
	if len(cands) == 0 && app.IsDottedPrefix(v) {
		// 切换到 foojay 之前的部分老写法 (dragonwell 11.0.32.28 / kona 8.0.11) 形似点分前缀,
		// 须留在老写法提示分支里, 不被前缀档吞掉 (见 TestResolveLegacyNameHint)。
		if _, legacy := app.LegacyReleaseName(a.p.Name, v); !legacy {
			if match := latestPrefix(m.entries, major, v); match != nil {
				cands = candidates(m.accepted, a.p, match.Name)
			}
		}
	}
	if len(cands) == 0 {
		return nil, a.errNotFound(m, major, v)
	}
	return a.choose(cands)
}

// errNotFound 是"列表里没有这个版本名"的错误。输入是切换到 foojay 之前的老写法且对照表里有它时直接告知新写法
// (dragonwell / kona / semeru 的部分版本名换了写法, 见 app.LegacyReleaseName; .jvmrc 里留着老写法的人会走到
// 这里); 否则该大版本有别的版本时附"装最新"的提示, 没有可装的版本时只留前半句 (见 errNoVersion)。
func (a *Adapter) errNotFound(m *listMemo, major int, v string) error {
	if renamed, ok := app.LegacyReleaseName(a.p.Name, v); ok {
		return fmt.Errorf("没有找到 %s 的 %s 版本: 版本名的写法已改为 %s, 请用 jvm install %s@%s",
			a.p.Name, v, renamed, a.p.Name, renamed)
	}
	if top := latest(m.entries, major); top != nil {
		return fmt.Errorf("没有找到 %s 的 %s 版本 (最新是 %s, 用 jvm install %s@%d 装最新)",
			a.p.Name, v, top.Name, a.p.Name, major)
	}
	return errNoVersion(a.p.Name, v)
}

// looseCandidates 按 profile 的宽松写法声明 (looseSpec) 找精确匹配落空之后的候选, 只在该大版本里找
// (与 legacy 一致: 它的匹配也只在该大版本的版本列表里做)。profile 没有声明、或声明了但对不上时返回空,
// 由调用方按"没有找到"处理。短形必须唯一命中: 多个命中报错并列出候选 (新的在前), 不替用户挑。
func (a *Adapter) looseCandidates(m *listMemo, major int, v string) ([]entry, error) {
	spec := a.p.Loose
	if spec == nil {
		return nil, nil
	}
	if spec.AliasPrefix != "" && strings.HasPrefix(v, spec.AliasPrefix) {
		if name := strings.TrimPrefix(v, spec.AliasPrefix); name != "" {
			if cands := candidates(m.accepted, a.p, name); len(cands) > 0 {
				return cands, nil
			}
		}
	}
	if spec.ShortTail != "" {
		var names []string
		for _, e := range versions(m.entries, major) {
			if strings.HasPrefix(e.Name, v+spec.ShortTail) {
				names = append(names, e.Name)
			}
		}
		switch len(names) {
		case 0:
			return nil, nil
		case 1:
			return candidates(m.accepted, a.p, names[0]), nil
		}
		return nil, fmt.Errorf("%q 匹配到多个 %s 版本 (%s), 请输入完整版本号", v, a.p.Name, strings.Join(names, ", "))
	}
	return nil, nil
}

// choose 给同名候选逐个取详情 (每个候选一次 /ids), 按 indexEntries 同一规则选出一条并组装 Asset。
// 候选的条数就是列表里这个名字的条数, 所以只取该取的, 不多调 /ids。
func (a *Adapter) choose(cands []entry) (*app.Asset, error) {
	if len(cands) == 0 {
		return nil, errors.New("foojay: 没有可取详情的候选 (适配器内部错误)")
	}
	for i := range cands {
		d, err := a.client.ByID(cands[i].ID)
		if err != nil {
			return nil, fmt.Errorf("取 %s %s 的下载信息失败: %w", a.p.DisplayName, cands[i].Name, err)
		}
		cands[i].Detail = d
	}
	chosen := dedupeByName(a.p, cands)[0]
	if chosen.Detail.DirectDownloadURI == "" {
		return nil, fmt.Errorf("foojay 没有给 %s %s 的下载直链, 装不了 (稍后重试; 一直如此请升级 jvm)",
			a.p.DisplayName, chosen.Name)
	}
	algo, sum, _, missing, err := resolveChecksum(a.p, &chosen, chosen.Detail, a.arch, a.checksumDeps())
	if err != nil {
		return nil, err
	}
	if missing {
		// profile 容忍没有校验和的版本 (corretto 的历史版本、zulu 的部分老版本), 且来源链每一节都明确
		// 未命中 (有来源取不到时 resolveChecksum 已经报错): Checksum 留空照常返回, 提示由 internal/jdk
		// 在校验那一步打。适配器自己不打印。
		algo = ""
	}
	size := chosen.Size
	if size < 0 {
		size = 0 // foojay 不知道尺寸时给 -1: 归一为"未知"
	}
	return &app.Asset{
		Semver:       chosen.JavaVersion, // 只用于展示
		Major:        chosen.Major,
		Distro:       a.p.Name,
		ReleaseName:  chosen.Name,
		ZipURL:       chosen.Detail.DirectDownloadURI,
		MirrorURL:    a.mirrorURL(&chosen),
		Checksum:     sum,
		ChecksumAlgo: algo,
		Size:         size,
	}, nil
}

// mirrorURL 按 profile 的镜像规则拼镜像直链; 没有镜像规则、没配镜像、或 mirror 是 "none" (大小写
// 不敏感) 时为空, 表示直连官方。filename 取 foojay 的 filename 字段, 不从版本号推导。
func (a *Adapter) mirrorURL(e *entry) string {
	rule := a.p.Mirror
	m := strings.TrimSpace(a.mirror)
	if rule == nil || m == "" || strings.EqualFold(m, "none") {
		return ""
	}
	return strings.NewReplacer(
		"{mirror}", m,
		"{major}", strconv.Itoa(e.Major),
		"{arch}", a.arch,
		"{filename}", e.Filename,
	).Replace(rule.Template)
}

// ---- 校验和来源链 ----

// checksumDeps 是来源链要用的外部能力, 全部由调用方注入, resolveChecksum 自己不取数:
//   - 运行时 (Adapter.checksumDeps) 注入 internal/checksum 加适配器的 HTTP 客户端;
//   - 离线对拍注入"从夹具里读旁路原文"的假实现 (parity_test.go)。
//
// 这样离线对拍、live 对拍与运行时用的是同一份来源链逻辑。
type checksumDeps struct {
	fetch    func(url string, format checksumFormat, filename string) (string, error) // uri / sidecar 用
	corretto func(arch string, major int) (checksum string, resource string, ok bool, err error)
	kona     func(version, filename string) (checksum string, ok bool, err error)
}

// 来源链上的错误类别, 供调用方用 errors.Is 区分。
var (
	// errNoChecksum: 来源链上没有取到校验和, 也没有来源异常——profile 不容忍没有校验和; 或者容忍,
	// 但有来源取不到 (容忍只对「每一节都明确未命中」生效)。
	errNoChecksum = errors.New("来源链上都没有")
	// errChecksumSource: 某一节来源异常 (旁路内容不对、索引条目坏了、声明了不认识的来源), 立即中止不降级。
	errChecksumSource = errors.New("校验和来源异常")
	// errInlineChecksumAlgo: foojay 给的内联校验和算法与 profile 声明的不符, 是 errChecksumSource 的一种。
	errInlineChecksumAlgo = errors.New("内联校验和的算法与声明不符")
)

// resolveChecksum 按 profile 声明的来源链逐节取校验和, 取到第一个就停。返回算法 (profile 声明的)、
// 小写十六进制值与命中的来源种类; missing 为 true 表示每一节都明确未命中, 只有声明了
// TolerateMissingChecksum 的 profile 才走到这里 (调用方把 Checksum 留空)。
//
// 三类失败各归其位:
//   - 未命中 (索引里没有、字段缺失): 试下一节;
//   - 来源取不到 (checksum.ErrUnavailable: 网络、非 2xx): 也试下一节——后面的节取到了就没事;
//     全部落空时它让容忍失效 (见下);
//   - 来源异常 (checksum.ErrBadSource: 超上限、解析不了) 与不带类别的错误 (profile 声明的格式
//     不对这类编程错误): 立即报错, 不再试后面的节。内容不对说明上游或地址有问题, 降级会把问题藏起来。
//
// 全部落空时, TolerateMissingChecksum 只对「每一节都明确未命中」生效 (corretto 的历史版本、zulu 的老版本:
// 上游确实没有校验和)。只要有一节是取不到, 即使 profile 声明了容忍也报错并列出取不到的来源: 取不到
// 不等于没有, 容忍它等于把一次网络故障降级成无校验安装——corretto 的来源链只有官方索引一节, 索引
// 暂时不可达时连最新 patch 也会被放行, 而 legacy 在这里是报错的。
func resolveChecksum(p *profile, e *entry, d Detail, arch string, deps checksumDeps) (algo, hexValue, source string, missing bool, err error) {
	var misses []string
	unreachable := 0 // 落空的节里有几个是「取不到」
	for _, s := range p.Checksum {
		sum, miss, gone, err := checksumFrom(s, p, e, d, arch, deps)
		if err != nil {
			return "", "", "", false, err
		}
		if miss == "" {
			return s.Algo, sum, string(s.Kind), false, nil
		}
		misses = append(misses, string(s.Kind)+": "+miss)
		if gone {
			unreachable++
		}
	}
	if p.TolerateMissingChecksum {
		if unreachable == 0 {
			return "", "", "", true, nil
		}
		return "", "", "", false, fmt.Errorf("拿不到 %s %s 的校验和: %w (有来源取不到, 不能当作「没有校验和」放行: %s)",
			p.Name, e.Name, errNoChecksum, strings.Join(misses, "; "))
	}
	return "", "", "", false, fmt.Errorf("拿不到 %s %s 的校验和: %w (%s)", p.Name, e.Name, errNoChecksum, strings.Join(misses, "; "))
}

// checksumFrom 求来源链上的一节。三种结果: 取到 (sum 非空); 落空 (miss 说明原因, err 为 nil,
// 调用方试下一节; gone 表示这一节是「来源取不到」而不是「未命中」); 异常 (err 非 nil, 调用方立即报错)。
func checksumFrom(s checksumSource, p *profile, e *entry, d Detail, arch string, deps checksumDeps) (sum, miss string, gone bool, err error) {
	switch s.Kind {
	case checksumInline:
		if d.Checksum == "" {
			return "", "foojay 没给内联校验和", false, nil
		}
		if d.ChecksumType != "" && !strings.EqualFold(d.ChecksumType, s.Algo) {
			return "", "", false, fmt.Errorf("拿不到 %s %s 的校验和: %w (%w): foojay 给的内联校验和算法是 %s, profile 声明的是 %s",
				p.Name, e.Name, errChecksumSource, errInlineChecksumAlgo, d.ChecksumType, s.Algo)
		}
		return strings.ToLower(d.Checksum), "", false, nil

	case checksumURI, checksumSidecar:
		u := ""
		switch s.Kind {
		case checksumURI:
			u = d.ChecksumURI
			if u == "" {
				return "", "checksum_uri 缺失", false, nil
			}
		case checksumSidecar:
			if d.DirectDownloadURI == "" {
				return "", "直链缺失, 拼不出旁路地址", false, nil
			}
			u = d.DirectDownloadURI + s.Suffix
		}
		sum, err := deps.fetch(u, s.Format, e.Filename)
		if err != nil {
			miss, gone, anomaly := classifyFailure(p, e, s.Kind, "旁路文件", u, err)
			return "", miss, gone, anomaly
		}
		return sum, "", false, nil

	case checksumIndex:
		switch s.Index {
		case indexCorretto:
			sum, resource, ok, err := deps.corretto(arch, e.Major)
			if err != nil {
				miss, gone, anomaly := classifyFailure(p, e, s.Kind, "Corretto 官方索引",
					fmt.Sprintf("windows/%s 的 jdk %d", arch, e.Major), err)
				return "", miss, gone, anomaly
			}
			switch {
			case !ok:
				return "", fmt.Sprintf("官方索引里没有 windows/%s 的 jdk %d 条目", arch, e.Major), false, nil
			case resource != e.Filename:
				// 索引只收每个大版本的最新 patch: 历史版本走到这里就该落空。
				return "", fmt.Sprintf("官方索引里 jdk %d 的最新包是 %s, 不是 %s", e.Major, resource, e.Filename), false, nil
			}
			return sum, "", false, nil
		case indexKona:
			version := indexVersion(e.Name)
			sum, ok, err := deps.kona(version, e.Filename)
			if err != nil {
				miss, gone, anomaly := classifyFailure(p, e, s.Kind, "Kona 官方索引", version+" 的 "+e.Filename, err)
				return "", miss, gone, anomaly
			}
			if !ok {
				return "", fmt.Sprintf("官方索引里没有 %s 的 %s", version, e.Filename), false, nil
			}
			return sum, "", false, nil
		}
	}
	return "", "", false, fmt.Errorf("拿不到 %s %s 的校验和: %w: profile 声明了不认识的校验和来源 (种类 %q, 索引 %q)",
		p.Name, e.Name, errChecksumSource, s.Kind, s.Index)
}

// classifyFailure 把一节取数失败的错误归位, 二者必居其一: 来源取不到 (checksum.ErrUnavailable: 网络、
// 非 2xx) 算落空, 返回落空原因 (gone 为 true), 由调用方试下一节; 其余 (来源异常, 或不带类别的错误——
// profile 声明的格式不对这类编程错误) 返回立即报错的错误, 不降级。what 是这一节取的东西, where 是从哪儿取。
func classifyFailure(p *profile, e *entry, kind checksumKind, what, where string, err error) (miss string, gone bool, anomaly error) {
	switch {
	case errors.Is(err, checksum.ErrUnavailable):
		return fmt.Sprintf("%s %s 取不到: %v", what, where, err), true, nil
	case errors.Is(err, checksum.ErrBadSource):
		return "", false, fmt.Errorf("拿不到 %s %s 的校验和: %w: %s内容异常, 不降级到别的来源 (%s: %s): %w",
			p.Name, e.Name, errChecksumSource, what, kind, where, err)
	default:
		return "", false, fmt.Errorf("拿不到 %s %s 的校验和: %w: %s取数出错, 不降级到别的来源 (%s: %s): %w",
			p.Name, e.Name, errChecksumSource, what, kind, where, err)
	}
}

// indexVersion 给出 Kona 官方索引里的版本键: 名字去掉尾部的 build 后缀 (".b2"), "17.0.4.b2" → "17.0.4"。
func indexVersion(name string) string {
	return konaBuildSuffix.ReplaceAllString(name, "")
}

// konaBuildSuffix 匹配 kona 版本名尾部的 build 后缀; b1 不进名字, 带后缀的都是重建包。
var konaBuildSuffix = regexp.MustCompile(`\.b[0-9]+$`)

// checksumDeps 给来源链注入运行时的取数能力: 旁路经 internal/checksum.Fetch 用适配器的 HTTP 客户端取
// (client 为 nil 时 P1 自己用 app.HTTPClient), 两个官方索引按实例只取一次。
func (a *Adapter) checksumDeps() checksumDeps {
	return checksumDeps{
		fetch: func(u string, format checksumFormat, filename string) (string, error) {
			// checksum.Format 的三个常量与 checksumFormat 的取值逐字相同, 直接转型。
			return checksum.Fetch(a.client.HTTP, u, checksum.Format(format), filename)
		},
		corretto: a.correttoChecksum,
		kona:     a.konaChecksum,
	}
}

// correttoChecksum 在 Corretto 官方索引里按 (架构, 大版本) 取该大版本最新 patch 的校验和与资源
// 文件名。索引取不到时把 P1 的错误原样交出去 (带类别, 由来源链归位); 条目本身坏了 (Lookup 报
// ErrBadSource) 同样原样交出去: 只拒这一个版本, 不当成未命中。
func (a *Adapter) correttoChecksum(arch string, major int) (string, string, bool, error) {
	idx, err := a.correttoIndex()
	if err != nil {
		return "", "", false, err
	}
	entry, ok, err := idx.Lookup(arch, major)
	if err != nil {
		return "", "", false, err
	}
	if !ok {
		return "", "", false, nil
	}
	return entry.SHA256, entry.File, true, nil
}

// konaChecksum 在 Kona 官方索引里按 (版本, 文件名) 取 SHA256; 索引滞后一两个季度, 未命中是常态。
func (a *Adapter) konaChecksum(version, filename string) (string, bool, error) {
	idx, err := a.konaIndex()
	if err != nil {
		return "", false, err
	}
	sum, ok := idx.Lookup(version, filename)
	return sum, ok, nil
}

// correttoIndex 取 Corretto 官方索引: 适配器实例里只取一次, 取到后记住, 取失败不记住。
func (a *Adapter) correttoIndex() (*checksum.CorrettoIndex, error) {
	a.indexMu.Lock()
	defer a.indexMu.Unlock()
	if a.correttoIdx == nil {
		idx, err := a.fetchCorrettoIndex() // 错误原样交出去: P1 的错误已带类别与索引地址, 由来源链归位
		if err != nil {
			return nil, err
		}
		a.correttoIdx = idx
	}
	return a.correttoIdx, nil
}

// konaIndex 取 Kona 官方索引: 同 correttoIndex, 只取一次, 取失败不记住。
func (a *Adapter) konaIndex() (*checksum.KonaIndex, error) {
	a.indexMu.Lock()
	defer a.indexMu.Unlock()
	if a.konaIdx == nil {
		idx, err := a.fetchKonaIndex()
		if err != nil {
			return nil, err
		}
		a.konaIdx = idx
	}
	return a.konaIdx, nil
}
