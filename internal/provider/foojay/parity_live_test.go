//go:build parity

package foojay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jvm/internal/app"
	"jvm/internal/config"
	"jvm/internal/provider"

	// 空白导入 9 个 legacy 包完成注册 (与 main.go 相同): live 对拍要在同一个进程里背靠背跑 legacy 与
	// 新适配器, legacy 一侧经 provider.Get 取用。
	_ "jvm/internal/provider/corretto"
	_ "jvm/internal/provider/dragonwell"
	_ "jvm/internal/provider/graalvm"
	_ "jvm/internal/provider/kona"
	_ "jvm/internal/provider/liberica"
	_ "jvm/internal/provider/microsoft"
	_ "jvm/internal/provider/semeru"
	_ "jvm/internal/provider/temurin"
	_ "jvm/internal/provider/zulu"
)

// 本文件是 live 对拍: legacy 与新适配器在同一个进程里对着现网背靠背跑, 逐项比较 (design §10), 证明
// 「legacy 现网 = 新适配器现网」。必须同时带 parity 构建标签与 JVM_PARITY 环境变量才会发请求,
// 默认的 go test 与 CI 都不执行。
//
//	JVM_PARITY=live         go test -tags parity -run TestParityLive -count=1 -timeout 40m -v ./internal/provider/foojay/
//	JVM_PARITY=live-resolve go test -tags parity -run TestParityLive -count=1 -timeout 120m -v ./internal/provider/foojay/
//
// 可选的环境变量:
//
//	JVM_PARITY_ARCH=x64,aarch64      限定架构 (逗号分隔), 默认两个都跑
//	JVM_PARITY_DISTROS=temurin,zulu  限定发行版 (逗号分隔), 默认全部; resolve 档建议按发行版分批
//	JVM_PARITY_LIVE_REPORT=<路径>    导出 markdown 报告, 相对本包目录或绝对路径; 不设置则只打日志
//	JVM_PARITY_LIVE_SHARD=i/n        resolve 档只处理排序后名字序列里下标 mod n == i 的那些 (i 从 0 起):
//	                                 legacy 的 semeru 每个名字一次 GitHub API 调用, 未认证限额 60 次/时/IP,
//	                                 一轮跑不完时按分片隔窗口补齐
//
// 命令里的 -run TestParityLive 不能省: capture_test.go 的 TestParityCapture 只认它自己的四个阶段,
// 带上 JVM_PARITY=live 跑到它那里会按「未知的 JVM_PARITY 阶段」失败。
//
// 只调用 provider 方法, 不经过 cmd 层, 不碰注册表、PATH、shell profile、available-cache.json 与
// testdata/ (除报告外不写任何文件)。白名单与对拍的辅助函数直接复用 parity_test.go, 不另抄一份。
// legacy 一侧的 GitHub 额度约束同 capture_test.go: 超限时把该 (架构, 发行版) 记为「额度不足、未完成」,
// 不让整个测试 panic。M2 删除 legacy 时这个文件随之删除。

// live 对拍的两档 (JVM_PARITY) 与并发、退避参数。
const (
	liveStageLists   = "live"         // lists 档
	liveStageResolve = "live-resolve" // resolve 档 (先跑一遍 lists 档, 再逐名字 Resolve)

	liveWorkers          = 4                // resolve 档的并发数 (foojay 对高频 /ids 限流, 不开高)
	liveMaxAttempts      = 3                // 遇到 429、像网络瞬时失败时各最多试这么多次
	live429Backoff       = 30 * time.Second // 每次 429 退避「次数 × 这个时长」, 全体 worker 一起等
	liveTransientBackoff = 3 * time.Second  // 像网络瞬时失败时的重试间隔 (与 capture_test.go 相同)
	liveGiveUp           = 3                // 同一侧重试后仍像瞬时失败, 连续这么多次就停下这个 (架构, 发行版)
)

// lists 阶段的两种结局 (没有比出结果的情形)。
const (
	liveBothReject = "两边都拒绝" // 该架构下两边都没有包: legacy 报「暂未提供 Windows 构建」, 新结果列表为空
	liveUnfinished = "未完成"   // 限额, 或重试后仍像瞬时失败: 这个组合没有被对拍
)

// 判定 (design §10 的表)。
const (
	liveSame      = "一致"
	liveWhitelist = "白名单内不同包"
	liveViolation = "违规"
	liveAdded     = "新增能力"    // legacy 解析不了, 新适配器解析得出: 只记录
	liveNewOnly   = "新结果多出"   // 只有新结果才有的名字, 没有调 legacy (理由见 pairNames)
	liveBothFail  = "两边都失败"   // 只记录
	liveNewFail   = "仅新适配器失败" // legacy 没有调用而新适配器失败: 只记录
	livePending   = "未完成"
)

// liveOutcome 是一次 provider 调用失败后的归类, 决定对拍怎么走。
type liveOutcome int

const (
	liveOK       liveOutcome = iota // 成功
	liveReject                      // 确定性失败 (版本不存在、该架构没有包……): 原样参与比较
	liveQuota                       // legacy 一侧的 GitHub 未认证限额: 这个 (架构, 发行版) 剩下的名字不再调 legacy
	liveUnstable                    // 重试后仍像瞬时失败 (网络、foojay 的 429 / 5xx)
)

// liveAsset 是一次 Resolve 的结果: 成功时 asset 非空; 失败时 err 与 out 说明是哪一类。
type liveAsset struct {
	asset *app.Asset
	err   error
	out   liveOutcome
}

// ok 报告这次调用是否成功返回了 Asset (没有调用时为 false)。
func (a *liveAsset) ok() bool { return a != nil && a.out == liveOK && a.asset != nil }

// stable 报告这次调用的结果能不能拿来判定: 成功, 或确定性的失败。
func (a *liveAsset) stable() bool { return a != nil && (a.out == liveOK || a.out == liveReject) }

// why 给出失败的简述 (成功时为空)。
func (a *liveAsset) why() string {
	if a == nil {
		return "(没有调用)"
	}
	if a.ok() {
		return ""
	}
	if a.err != nil {
		return firstLine(a.err.Error())
	}
	return "(没有返回 Asset)"
}

// liveLists 是一侧的列表类查询结果。
type liveLists struct {
	releases []app.Release        // Available
	patch    map[int]*app.Asset   // 大版本 → LatestPatch 的 Asset
	patchErr map[int]string       // 大版本 → LatestPatch 的确定性失败 (只记录)
	names    map[int][]*app.Asset // 大版本 → ListVersions 的 Asset
	namesErr map[int]string       // 大版本 → ListVersions 的确定性失败 (只记录)
	relErr   error                // Available 的错误, nil 表示成功
	abort    *liveAsset           // 非 nil 表示这一侧没有取全 (限额, 或重试后仍像瞬时失败)
}

// livePair 是 resolve 档的一个工作项: 两边各用什么输入去调 Resolve。
type livePair struct {
	kind       string // exact / renamed / merged / legacy-only / new-only
	legacyName string // legacy 一侧的输入
	newName    string // 新适配器一侧的输入
	callLegacy bool
	callNew    bool
}

func (pr livePair) String() string {
	legacy := pr.legacyName
	if !pr.callLegacy {
		legacy = "(不调 legacy)"
	}
	return "[" + pr.kind + "] legacy " + legacy + " → 新 " + pr.newName
}

// liveResolveItem 是一个工作项的结果。verdict 初始是「未完成」: 没有跑到或中途停下的工作项保持这个判定。
type liveResolveItem struct {
	livePair
	la, na  *liveAsset // legacy / 新适配器的结果, 没有调用时为 nil
	verdict string
	notes   []string // 违规或差异的说明
}

// liveAliasItem 是别名 / 短形写法的一次比较。
type liveAliasItem struct {
	kind       string // alias (别名前缀) / short (短形尾巴)
	full       string // 规则层的名字
	input      string // 宽松写法的输入
	callLegacy bool
	la, na     *liveAsset
	verdict    string
	notes      []string
}

// liveSizeItem 是一次尺寸核对 (HEAD 的 Content-Length 对 Asset.Size)。
type liveSizeItem struct {
	name, url string
	size      int64  // Asset.Size (foojay 列表项的 size)
	got       int64  // HEAD 拿到的字节数
	state     string // 一致 / 不一致 / 取不到
	note      string // 取不到的原因
}

// liveDistro 是一个 (架构, 发行版) 的对拍结果, 既是断言的依据也是报告的素材。
type liveDistro struct {
	run     *liveRun
	stage   string
	arch    string
	p       *profile
	legacy  provider.Provider
	adapter *Adapter
	started time.Time

	lists       parityResult // lists 档: P1–P3, 口径同 TestParityOffline
	listsExtra  []string     // lists 档里 P1–P3 之外的违规 (Available 一边报错)
	listsStatus string       // 空 = 比较过; 其余见 liveBothReject / liveUnfinished
	listsSkip   string       // 没有比较时的说明
	unfinished  []string     // 没有比完的原因
	pureMajor   int          // resolve 档: 名字是纯大版本号、不适用的工作项数

	accepted   []Package // 新结果通过归类的条目 (去重之前), 同名多包的详情从这里找
	entries    []entry   // 新结果的条目 (不取详情)
	byName     map[string]*entry
	legacyPkgs map[string]*legacyPkg // legacy 的每个名字 (文件要调过 Resolve 才有)
	newNames   map[string]bool

	items []liveResolveItem
	alias []liveAliasItem
	sizes []liveSizeItem

	mu         sync.Mutex
	memo       map[string]*liveAsset // Resolve 的结果, 键是 "l:" 或 "n:" 加输入
	streak     map[string]int        // 每一侧连续几次重试后仍像瞬时失败
	haltReason string                // 非空: 这个组合已经停下, 剩下的工作项不再发请求
	details    map[string]Detail     // 同名不同包白名单要的 /ids 详情, 见 fetchFileDetails
}

// liveRun 是一整轮 live 对拍。
type liveRun struct {
	stage         string
	shard, shards int
	mirror        string
	started       time.Time
	results       []*liveDistro

	mu         sync.Mutex
	pauseUntil time.Time // 429 退避: 全体 worker 睡到这一刻
	backoffs   []string  // 每次退避一条记录
}

// TestParityLive 是 live 对拍的入口。JVM_PARITY 选档, 不设置时直接跳过: 带 tag 也不会误发请求。
func TestParityLive(t *testing.T) {
	stage := os.Getenv("JVM_PARITY")
	switch stage {
	case "":
		t.Skip("未设置 JVM_PARITY: live 对拍必须显式选择档 (live / live-resolve)")
	case liveStageLists, liveStageResolve:
	default:
		t.Skipf("JVM_PARITY=%q 不是 live 对拍的档 (live / live-resolve), 本测试不执行", stage)
	}
	run := &liveRun{stage: stage, started: time.Now()}
	run.shard, run.shards = liveShard(t)
	arches := liveArches(t)
	want := parityDistroFilter(t)
	run.memoGitHub(t)
	run.mirror = config.Load().Mirror // 与用户实际配置一致 (默认清华); 只读
	t.Logf("live 对拍 (%s 档): 架构 %v, resolve 档分片 %d/%d, 镜像 %s", stage, arches, run.shard, run.shards, orEmpty(run.mirror))

	for _, arch := range arches {
		// legacy 的架构与镜像是包级状态, 按架构整体切换; 每个架构内各发行版串行。
		provider.ConfigureAll(arch, run.mirror)
		for _, p := range profiles {
			if !want[p.Name] {
				continue
			}
			legacy, err := provider.Get(p.Name)
			if err != nil {
				t.Fatalf("取 legacy 的 %s: %v", p.Name, err)
			}
			t.Logf("==== %s/%s 开始 (%s 档)", arch, p.Name, stage)
			r := &liveDistro{
				run: run, stage: stage, arch: arch, p: p, legacy: legacy, adapter: liveAdapter(p, arch, run.mirror),
				started: time.Now(), byName: map[string]*entry{}, legacyPkgs: map[string]*legacyPkg{},
				newNames: map[string]bool{}, memo: map[string]*liveAsset{}, streak: map[string]int{},
			}
			r.collectLists(t)
			if stage == liveStageResolve && r.listsStatus == "" {
				r.resolveAll(t)
				r.sizeCheck(t)
				r.aliasCheck(t)
			}
			run.results = append(run.results, r)
			t.Logf("==== %s/%s 结束, 用时 %s: %s", arch, p.Name, time.Since(r.started).Round(time.Second), r.summary())
		}
	}

	report := renderLiveReport(run)
	if path := strings.TrimSpace(os.Getenv("JVM_PARITY_LIVE_REPORT")); path != "" {
		if err := writeLiveReport(path, report); err != nil {
			t.Fatalf("写 live 对拍报告: %v", err)
		}
		t.Logf("live 对拍报告已写入 %s", path)
	}
	failOnProblems(t, run)
}

// liveAdapter 给一张 profile 建新适配器, 并按与 legacy 相同的架构与镜像 Configure。temurin-ea 要知道 GA 的
// 最大大版本: 注入 x64 的 temurin 适配器的 Available (不 Configure, 默认就是 x64; 理由见 WithGAMajors)。
func liveAdapter(p *profile, arch, mirror string) *Adapter {
	var opts []Option
	if p.ReleaseStatus == "ea" {
		opts = append(opts, WithGAMajors(NewAdapter(profileOf("temurin"), &Client{}).Available))
	}
	a := NewAdapter(p, &Client{}, opts...)
	a.Configure(arch, mirror)
	return a
}

// liveArches 解析 JVM_PARITY_ARCH (逗号分隔), 不设置时两个架构都跑。
func liveArches(t *testing.T) []string {
	t.Helper()
	s := strings.TrimSpace(os.Getenv("JVM_PARITY_ARCH"))
	if s == "" {
		return parityArches
	}
	var out []string
	for _, a := range strings.Split(s, ",") {
		a = strings.TrimSpace(a)
		if !slices.Contains(parityArches, a) {
			t.Fatalf("JVM_PARITY_ARCH 含无效的架构 %q (可选 x64 / aarch64, 逗号分隔)", a)
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}

// liveShard 解析 JVM_PARITY_LIVE_SHARD (形如 "2/5": 共 5 片, 本轮只跑第 2 片, 从 0 起算); 不设置时是 (0, 1)。
func liveShard(t *testing.T) (int, int) {
	t.Helper()
	s := strings.TrimSpace(os.Getenv("JVM_PARITY_LIVE_SHARD"))
	if s == "" {
		return 0, 1
	}
	i, n, ok := strings.Cut(s, "/")
	shard, err1 := strconv.Atoi(strings.TrimSpace(i))
	total, err2 := strconv.Atoi(strings.TrimSpace(n))
	if !ok || err1 != nil || err2 != nil || total <= 0 || shard < 0 || shard >= total {
		t.Fatalf("JVM_PARITY_LIVE_SHARD=%q 无效 (形如 2/5, 要求 0 <= 分片序号 < 分片数)", s)
	}
	return shard, total
}

// writeLiveReport 把报告写到 path: 相对路径按当前目录解释 (go test 的当前目录就是本包目录)。
// testdata/ 是离线对拍的夹具, 拒绝写进去。
func writeLiveReport(path, report string) error {
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("取当前目录: %w", err)
		}
		path = filepath.Join(wd, path)
	}
	if strings.Contains(filepath.ToSlash(path), "/testdata/") {
		return fmt.Errorf("报告不能写进 testdata/ (%s 是离线对拍的夹具目录)", path)
	}
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建报告目录: %w", err)
		}
	}
	if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
		return fmt.Errorf("写入 %s: %w", path, err)
	}
	return nil
}

// ---- 取数: 退避、重试与失败归类 ----

var liveFoojay5xx = regexp.MustCompile(`foojay 返回 5[0-9][0-9]`)

// liveIs429 报告一条错误是不是 429: legacy 的 GitHub (capture_test.go 的文案是「API 返回 429」) 或新适配器
// 的 foojay («foojay 返回 429»)。
func liveIs429(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "api 返回 429") || strings.Contains(lower, "foojay 返回 429")
}

// liveSlowBody 报告一条错误是不是「读响应体时超时」。对 legacy 这是确定性失败而不是网络抖动: kona 的 17.0.4 把
// 整个 JDK 安装包当 .md5 文件回, legacy 每次都要读到 60 秒超时 (design §10 的表里「两边都取不到校验和」的
// 那一个), 重试只是白等。新适配器读旁路文件有 64 KB 上限, 走不到这里, 所以这条只对 legacy 生效。
func liveSlowBody(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "while reading body")
}

// liveClassify 把一次失败的错误归类。GitHub 限额 (403 / 429 / rate limit, 按 capture_test.go 的 isQuotaError 认)
// 让这个 (架构, 发行版) 停下; 其余像瞬时失败的 (网络、foojay 的 429 / 5xx) 记为未完成; 剩下的是确定性失败,
// 原样参与比较。side 是 "legacy" 或 "新适配器" (列表类查询不知道是谁的失败时传空)。
func liveClassify(side, msg string) liveOutcome {
	switch {
	case isQuotaError(msg):
		return liveQuota
	case side == "legacy" && liveSlowBody(msg):
		return liveReject
	case liveIs429(msg) || liveFoojay5xx.MatchString(msg) || isTransientError(msg):
		return liveUnstable
	}
	return liveReject
}

// wait 如果此前有 429 退避, 睡到退避结束 (并发的其它调用一起等, 不各自去撞限流)。
func (run *liveRun) wait() {
	run.mu.Lock()
	d := time.Until(run.pauseUntil)
	run.mu.Unlock()
	if d > 0 {
		time.Sleep(d)
	}
}

// throttle 遇到 429 时把全体 worker 暂停到 d 之后, 并记一条退避记录 (进报告)。
func (run *liveRun) throttle(d time.Duration, what string) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if until := time.Now().Add(d); until.After(run.pauseUntil) {
		run.pauseUntil = until
	}
	run.backoffs = append(run.backoffs, fmt.Sprintf("%s %s: 退避 %s", time.Now().Format("15:04:05"), what, d))
}

// call 跑一次 provider 调用, 带退避与重试: 遇到 429 先退避再重试; 像网络瞬时失败的重试两次 (与
// capture_test.go 的 resolveWithRetry 相同; legacy 读响应体超时是确定性失败, 不重试, 见 liveSlowBody);
// GitHub 限额不重试, 交给调用方按 liveClassify 的结果处理。side 是 "legacy" 或 "新适配器"。返回最后一次的错误。
func (run *liveRun) call(t *testing.T, side, what string, fn func() error) error {
	t.Helper()
	for attempt := 1; ; attempt++ {
		run.wait()
		err := fn()
		if err == nil {
			return nil
		}
		msg := err.Error()
		switch {
		case liveIs429(msg) && attempt < liveMaxAttempts:
			d := time.Duration(attempt) * live429Backoff
			t.Logf("%s: 遇到 429, 全体退避 %s 后重试 (%d/%d): %s", what, d, attempt, liveMaxAttempts, firstLine(msg))
			run.throttle(d, what)
		case !isQuotaError(msg) && liveClassify(side, msg) == liveUnstable && attempt < liveMaxAttempts:
			t.Logf("%s: 像网络瞬时失败, %s 后重试 (%d/%d): %s", what, liveTransientBackoff, attempt, liveMaxAttempts, firstLine(msg))
			time.Sleep(liveTransientBackoff)
		default:
			return err
		}
	}
}

// liveParallel 用 liveWorkers 路并发跑 n 个任务。任务 panic 不拖垮整个测试: 打印原因, 该任务保持
// 「未完成」, 报告照样导出。
func liveParallel(n int, job func(i int)) {
	sem := make(chan struct{}, liveWorkers)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			defer func() {
				if p := recover(); p != nil {
					fmt.Fprintf(os.Stderr, "live 对拍: 第 %d 个工作项 panic: %v\n", i, p)
				}
			}()
			job(i)
		}(i)
	}
	wg.Wait()
}

// ---- lists 档 ----

// sideLists 调一侧的 Available, 以及它列出的每个大版本的 LatestPatch 与 ListVersions。确定性的失败
// (该架构没有包、某个大版本没有版本) 记下来照常返回; 只有限额与重试后仍像瞬时失败才算没取全 (abort)。
func (r *liveDistro) sideLists(t *testing.T, side string, pv provider.Provider) *liveLists {
	t.Helper()
	s := &liveLists{patch: map[int]*app.Asset{}, patchErr: map[int]string{}, names: map[int][]*app.Asset{}, namesErr: map[int]string{}}
	var rels []app.Release
	if err := r.run.call(t, side, side+" Available", func() (err error) { rels, err = pv.Available(); return err }); err != nil {
		s.relErr = err
		if out := liveClassify(side, err.Error()); out != liveReject {
			s.abort = &liveAsset{err: err, out: out}
		}
		return s
	}
	s.releases = rels
	for _, rel := range rels {
		major := rel.Major
		var top *app.Asset
		if err := r.run.call(t, side, fmt.Sprintf("%s LatestPatch(%d)", side, major), func() (err error) {
			top, err = pv.LatestPatch(major)
			return err
		}); err != nil {
			if out := liveClassify(side, err.Error()); out != liveReject {
				s.abort = &liveAsset{err: err, out: out}
				return s
			}
			s.patchErr[major] = err.Error()
			continue
		}
		if top == nil || top.ReleaseName == "" {
			s.patchErr[major] = "没有返回版本名"
			continue
		}
		s.patch[major] = top
		var list []*app.Asset
		if err := r.run.call(t, side, fmt.Sprintf("%s ListVersions(%d)", side, major), func() (err error) {
			list, err = pv.ListVersions(major)
			return err
		}); err != nil {
			if out := liveClassify(side, err.Error()); out != liveReject {
				s.abort = &liveAsset{err: err, out: out}
				return s
			}
			s.namesErr[major] = err.Error()
			continue
		}
		for _, a := range list {
			if a != nil && a.ReleaseName != "" {
				s.names[major] = append(s.names[major], a) // 整个 Asset 留着: 带直链的就有文件名, 不必再调 Resolve
			}
		}
	}
	return s
}

// liveNoBuild 报告一条错误是不是「该架构下没有 Windows 构建」的拒绝 (legacy 的 errNoWindowsARM64 与新适配器
// 的 errNoPackages 同款文案)。
// legacy graalvm 的措辞不同 (「官方未提供 Windows ARM64 … 构建」), 也算同一种拒绝。
func liveNoBuild(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "暂未提供 Windows") || strings.Contains(msg, "未提供 Windows ARM64")
}

// maxMemoBody 是 memoGitHubTransport 记住的一份正文的上限 (GitHub 的列表响应只有几百 KB)。
const maxMemoBody = 16 << 20

// memoGitHub 给 app.HTTPClient 挂上进程内记忆: legacy 的 semeru 每解析一个名字就重取一次同一大版本的 release 列表
// (dragonwell、kona 的 legacy 自带进程内缓存, semeru 没有), 6 个仓库只有 6 个不同的地址, 却要占 200 次 GitHub
// 额度——未认证只有 60 次/小时, 不记就得分片跨小时跑。只记 api.github.com 的 200 响应, 其余原样透传; 测试结束
// 还原。legacy 一侧经 app.HTTPGetJSON 取数, 新适配器用自己的客户端, 不经过这里。
func (run *liveRun) memoGitHub(t *testing.T) {
	t.Helper()
	base := app.HTTPClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	app.HTTPClient.Transport = &memoGitHubTransport{base: base, mem: map[string]memoGitHubResp{}}
	t.Cleanup(func() { app.HTTPClient.Transport = base })
}

// memoGitHubTransport 是只记 api.github.com 的 GET 200 响应的 RoundTripper (见 liveRun.memoGitHub)。
type memoGitHubTransport struct {
	base http.RoundTripper
	mu   sync.Mutex
	mem  map[string]memoGitHubResp
}

// memoGitHubResp 是记住的一份响应: 响应头与正文。
type memoGitHubResp struct {
	header http.Header
	body   []byte
}

// RoundTrip 对 api.github.com 的 GET 命中记忆时回一份新的响应 (正文可重复读), 否则转发给底层, 200 才记。
func (m *memoGitHubTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != "GET" || req.URL.Host != "api.github.com" {
		return m.base.RoundTrip(req)
	}
	key := req.URL.String()
	m.mu.Lock()
	cached, ok := m.mem[key]
	m.mu.Unlock()
	if !ok {
		resp, err := m.base.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return &http.Response{Status: resp.Status, StatusCode: resp.StatusCode, Proto: resp.Proto,
				ProtoMajor: resp.ProtoMajor, ProtoMinor: resp.ProtoMinor, Header: resp.Header,
				Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
		}
		cached = memoGitHubResp{header: resp.Header.Clone(), body: body}
		if len(body) <= maxMemoBody {
			m.mu.Lock()
			m.mem[key] = cached
			m.mu.Unlock()
		}
	}
	return &http.Response{
		Status:     http.StatusText(http.StatusOK),
		StatusCode: http.StatusOK,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     cached.header.Clone(),
		Body:       io.NopCloser(bytes.NewReader(cached.body)),
		Request:    req,
	}, nil
}

// liveLTS 给出 legacy 对某个大版本的 LTS 标记。
func liveLTS(releases []app.Release, major int) bool {
	for _, rel := range releases {
		if rel.Major == major {
			return rel.LTS
		}
	}
	return false
}

// liveMajors 给出一批大版本号 (升序、去重)。
func liveMajors(releases []app.Release) []int {
	seen := map[int]bool{}
	var out []int
	for _, rel := range releases {
		if !seen[rel.Major] {
			seen[rel.Major] = true
			out = append(out, rel.Major)
		}
	}
	sort.Ints(out)
	return out
}

// collectLists 跑 lists 档: 两边各调 Available、每个大版本的 LatestPatch 与 ListVersions, 再按
// TestParityOffline 的 P1–P3 比较。口径相同, 只是 legacy 一侧的数据来自现网而不是 testdata/oracle;
// 「按文件把 legacy 的名字对回去」要的文件, legacy 的列表没带的 (kona) 由 legacy 的 Resolve 现取
// (结果记进 memo, resolve 档不重调)。resolve 档也先跑它: 工作项的两份名字清单来自这里。
func (r *liveDistro) collectLists(t *testing.T) {
	t.Helper()
	p, arch := r.p, r.arch
	r.lists = parityResult{arch: arch, distro: p.Name, checksumBySource: map[string]int{}}

	t.Logf("-- %s/%s lists 阶段开始", arch, p.Name)
	l := r.sideLists(t, "legacy", r.legacy)
	n := r.sideLists(t, "新适配器", r.adapter)
	for _, s := range []struct {
		name string
		s    *liveLists
	}{{"legacy", l}, {"新适配器", n}} {
		if s.s.abort != nil {
			r.unfinished = append(r.unfinished, fmt.Sprintf("%s 一侧没有取全: %s", s.name, s.s.abort.why()))
		}
	}
	if len(r.unfinished) > 0 {
		r.listsStatus = liveUnfinished
		return
	}

	// Available: 两边都拒绝不算违规; 一边有一边没有才是。
	switch {
	case l.relErr != nil && n.relErr != nil:
		if !liveNoBuild(l.relErr) || !liveNoBuild(n.relErr) {
			r.unfinished = append(r.unfinished, fmt.Sprintf("两边的 Available 都报错, 且不都是「暂未提供 Windows 构建」的拒绝: legacy %s; 新适配器 %s",
				firstLine(l.relErr.Error()), firstLine(n.relErr.Error())))
			r.listsStatus = liveUnfinished
			return
		}
		r.listsStatus = liveBothReject
		r.listsSkip = fmt.Sprintf("两边都拒绝: legacy %s; 新适配器 %s", firstLine(l.relErr.Error()), firstLine(n.relErr.Error()))
		t.Logf("-- %s/%s lists 阶段结束: %s", arch, p.Name, r.listsSkip)
		return
	case l.relErr != nil:
		r.listsExtra = append(r.listsExtra, fmt.Sprintf("Available: legacy 报错 (%s), 新适配器列出了大版本 %s",
			firstLine(l.relErr.Error()), joinInts(liveMajors(n.releases))))
		t.Logf("-- %s/%s lists 阶段结束: %s", arch, p.Name, r.listsExtra[0])
		return
	case n.relErr != nil:
		r.listsExtra = append(r.listsExtra, fmt.Sprintf("Available: 新适配器报错 (%s), legacy 列出了大版本 %s",
			firstLine(n.relErr.Error()), joinInts(liveMajors(l.releases))))
		t.Logf("-- %s/%s lists 阶段结束: %s", arch, p.Name, r.listsExtra[0])
		return
	}

	// 新结果一侧: 规则层的条目 (名字、文件名、大版本), 不取详情。列表已在适配器的记忆里, 不再请求。
	// ga 的列表不分大版本 (listForMajor 对 ga 回整份列表), 只取一次; EA 才按大版本各取一次。
	listFor := n.releases
	if r.adapter.p.ReleaseStatus != "ea" && len(listFor) > 1 {
		listFor = listFor[:1]
	}
	for _, rel := range listFor {
		m, err := r.adapter.listForMajor(rel.Major)
		if err != nil {
			t.Fatalf("%s/%s: 读新结果的列表 (大版本 %d): %v", arch, p.Name, rel.Major, err)
		}
		r.entries = append(r.entries, m.entries...)
		r.accepted = append(r.accepted, m.accepted...)
	}
	r.byName = make(map[string]*entry, len(r.entries))
	for i := range r.entries {
		e := &r.entries[i]
		if prev, ok := r.byName[e.Name]; ok {
			t.Fatalf("%s/%s: 新结果里名字 %q 重复 (%s 与 %s)", arch, p.Name, e.Name, prev.Filename, e.Filename)
		}
		r.byName[e.Name] = e
		r.newNames[e.Name] = true
	}
	relByMajor := map[int]app.Release{}
	for _, rel := range majors(r.entries) {
		relByMajor[rel.Major] = rel
	}
	newNameOfFile := map[string]string{}
	if byFileDistro(p.Name) {
		for name, e := range r.byName {
			if other, dup := newNameOfFile[e.Filename]; dup {
				t.Fatalf("%s/%s: 新结果里文件 %s 同时叫 %s 与 %s, 没法按文件把 legacy 的名字对回去",
					arch, p.Name, e.Filename, other, name)
			}
			newNameOfFile[e.Filename] = name
		}
	}

	// legacy 一侧: 每个名字 (各大版本最新 + 版本列表) 归到一起, 与离线对拍的 note 相同——Asset 带直链的顺手
	// 记下文件名 (semeru、dragonwell 的列表就带); 没带的 (kona 的列表是轻量字段) 要调 Resolve 才有
	// (legacyPackage)。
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
	for _, major := range liveMajors(l.releases) {
		for _, a := range l.names[major] {
			note(oracleAssetOf(a), originListed)
		}
		if a := l.patch[major]; a != nil {
			note(oracleAssetOf(a), originLatest)
		}
	}

	// P1 / P2: 大版本集合与各大版本最新。
	for _, rel := range majors(r.entries) {
		r.lists.majorsNew = append(r.lists.majorsNew, rel.Major)
	}
	legacyOK := map[int]bool{}
	for _, major := range liveMajors(l.releases) {
		topLegacy, ok := l.patch[major]
		if !ok {
			// legacy 列出了大版本却解析不出最新 (如 temurin 在 aarch64 下没有包的大版本): 只记录。
			r.lists.legacyNoLatest = append(r.lists.legacyNoLatest, fmt.Sprintf("%d: %s", major, orDash(firstLine(l.patchErr[major]))))
			continue
		}
		legacyLatest := topLegacy.ReleaseName
		legacyOK[major] = true
		r.lists.majorsLegacy = append(r.lists.majorsLegacy, major)
		rel, ok := relByMajor[major]
		if !ok {
			r.lists.majorsLost = append(r.lists.majorsLost, major)
			r.lists.latestRows = append(r.lists.latestRows, latestRow{major: major, legacy: legacyLatest, diff: -1})
			continue
		}
		top := latest(r.entries, major)
		row := latestRow{major: major, legacy: legacyLatest, latest: top.Name, diff: -1}
		if lts := liveLTS(l.releases, major); lts != rel.LTS {
			row.lts = fmt.Sprintf("legacy %v, 新 %v", lts, rel.LTS)
		}
		if row.latest != row.legacy {
			// 名字按列表字段改写过的发行版: legacy 的最新包在新结果里以新名字出现, 且仍然是最新, 不算差异。
			row.renamed = renamedDistros[p.Name]
			if row.renamed {
				lp := r.legacyPackage(t, legacy, legacyLatest)
				if lp == nil {
					r.listsStatus = liveUnfinished
					return
				}
				current, why := renamedTo(lp, newNameOfFile)
				row.renamed = why == "" && current == row.latest
			}
			if !row.renamed {
				d := latestDiffItem{major: major, legacy: row.legacy, new: row.latest}
				d.older = app.CompareVersions(orderKey(p, row.latest), orderKey(p, row.legacy)) < 0
				d.whitelisted = !d.older && whitelistAllows(p.Name, arch, d)
				r.lists.latestDiff = append(r.lists.latestDiff, d)
				row.diff = len(r.lists.latestDiff) - 1
			}
		}
		r.lists.latestRows = append(r.lists.latestRows, row)
	}
	for _, major := range liveMajors(n.releases) {
		if !legacyOK[major] {
			r.lists.majorsAdded = append(r.lists.majorsAdded, major)
		}
	}

	// P3: legacy 给出的每个名字都必须在新结果里。dragonwell、kona 按 renamedDistros 用文件对回去, semeru 的
	// 同 zip 别名按 lostByNameDecision 对回去, 规则与证据核实都复用离线对拍的函数。
	claimedBy := map[string]string{}
	lost := func(name, why string) {
		r.lists.namesLost = append(r.lists.namesLost, name)
		r.lists.namesLostWhy = append(r.lists.namesLostWhy, name+": "+why)
	}
	for _, name := range sortedKeys(legacy) {
		r.lists.namesLegacy++
		r.lists.namesListed++ // 现网的 legacy 名字都来自版本列表或各大版本最新
		lp := legacy[name]
		if byFileDistro(p.Name) && len(lp.files) == 0 {
			// 按文件对回去要有 legacy 给这个版本的文件: 列表没带直链 (kona), 或者名字在新结果里找不到
			// (semeru 的同 zip 别名) 时调一次 legacy 的 Resolve 现取 (semeru 每个名字一次 GitHub API 调用,
			// 所以只在缺文件时调)。
			if lp = r.legacyPackage(t, legacy, name); lp == nil {
				r.listsStatus = liveUnfinished
				return
			}
		}
		_, ok := r.byName[name]
		if renamedDistros[p.Name] && len(lp.files) == 0 {
			// legacy 自己解析不出这个版本 (kona 的 17.0.4), 没法按文件对回去, 只能退到按名字找: 只记录。
			r.lists.namesNoFile = append(r.lists.namesNoFile, name)
		}
		if renamedDistros[p.Name] && len(lp.files) > 0 {
			// 不能只看名字: legacy 的名字在新结果里可能换了写法 (legacy 的 kona 8.0.11 指 b2 那个文件, 新结果里
			// 叫 8.0.11.b2), 同名也不保证是同一个包。有文件的都按文件对, 不只是名字对不上的。
			current, why := renamedTo(lp, newNameOfFile)
			switch {
			case why != "":
				lost(name, why)
				continue
			case current != name:
				if _, isLegacy := legacy[current]; isLegacy {
					lost(name, fmt.Sprintf("改名成 %q, 而 %q 本身也是 legacy 的名字, 两个版本会并成一个", current, current))
					continue
				}
				if other, dup := claimedBy[current]; dup {
					lost(name, fmt.Sprintf("与 %s 改名后都成了 %q, 两个版本会并成一个", other, current))
					continue
				}
				claimedBy[current] = name
				r.lists.namesRenamed = append(r.lists.namesRenamed, renameItem{legacy: name, current: current})
				_, ok = r.byName[current]
			}
		}
		if !ok {
			if lostAllowed(t, p.Name, name, lp, r.byName) {
				r.lists.namesMerged = append(r.lists.namesMerged, name)
				continue
			}
			lost(name, "新结果里没有, 也不是已知会合并的别名")
		}
	}
	r.lists.namesAdded = len(r.entries) - (r.lists.namesLegacy - len(r.lists.namesLost) - len(r.lists.namesMerged))
	r.legacyPkgs = legacy
	t.Logf("-- %s/%s lists 阶段结束 (%s): %s", arch, p.Name, time.Since(r.started).Round(time.Second), r.listsSummary())
}

// listsSummary 给出 lists 档的一行摘要 (日志用)。
func (r *liveDistro) listsSummary() string {
	if r.listsStatus != "" {
		return r.listsStatus + ": " + strings.Join(liveNonEmpty(r.listsSkip, r.unfinished), "; ")
	}
	whitelisted, older := 0, 0
	for _, d := range r.lists.latestDiff {
		switch {
		case d.whitelisted:
			whitelisted++
		case d.older:
			older++
		}
	}
	return fmt.Sprintf("大版本 legacy %s → 新 %s (legacy 有新没有 %d, 新结果多出 %d); 最新差异 %d (白名单内 %d, 新结果更旧 %d); "+
		"名字: legacy %d, 改名 %d, 合并 %d, 丢失 %d, 新结果多出 %d; 违规 %d",
		joinInts(r.lists.majorsLegacy), joinInts(r.lists.majorsNew), len(r.lists.majorsLost), len(r.lists.majorsAdded),
		len(r.lists.latestDiff), whitelisted, older,
		r.lists.namesListed, len(r.lists.namesRenamed), len(r.lists.namesMerged), len(r.lists.namesLost), r.lists.namesAdded,
		len(r.lists.violations())+len(r.listsExtra))
}

// liveNonEmpty 把 first 与 rest 里非空的串拼成一个切片。
func liveNonEmpty(first string, rest []string) []string {
	out := make([]string, 0, 1+len(rest))
	if first != "" {
		out = append(out, first)
	}
	for _, s := range rest {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// legacyPackage 返回 legacy 对某个名字给过的包 (legacyPkg)。列表与各大版本最新给出的 Asset 已经带着直链的
// (semeru、dragonwell) 直接用; 没带的 (kona 的列表是轻量字段) 调一次 legacy 的 Resolve 拿文件 (结果记进
// memo, resolve 档不重调)。nil 表示这次调用没能给出确定的结果 (限额, 或重试后仍像瞬时失败): 本组合记为未完成。
func (r *liveDistro) legacyPackage(t *testing.T, legacy map[string]*legacyPkg, name string) *legacyPkg {
	t.Helper()
	lp := legacy[name]
	if lp == nil {
		lp = &legacyPkg{files: map[string]bool{}}
		legacy[name] = lp
	}
	if len(lp.files) > 0 {
		return lp
	}
	res := r.resolve(t, "l", name)
	if !res.stable() {
		return nil
	}
	if res.ok() {
		lp.add(oracleAssetOf(res.asset), originRoundtrip)
	}
	return lp
}

// ---- resolve 档 ----

// halted 报告这个组合是否已经停下 (限额, 或一侧连续几次重试后仍像瞬时失败)。
func (r *liveDistro) halted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.haltReason != ""
}

// haltWhy 给出停下的原因 (没有停下时为空)。
func (r *liveDistro) haltWhy() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.haltReason
}

// stopLocked 记下停下的原因, 只记第一条; 调用方持有 r.mu。
func (r *liveDistro) stopLocked(reason string) {
	if r.haltReason == "" {
		r.haltReason = reason
	}
}

// resolve 调一侧的 Resolve, 结果按 (侧, 输入) 记住: side 是 "l" (legacy, 经 provider.Provider) 或 "n" (新适配器)。
// 失败按 liveClassify 归类: legacy 一侧的 GitHub 限额, 或同一侧重试后仍像瞬时失败连续 liveGiveUp 次, 就停下
// 这个组合——剩下的工作项记为未完成, 不再发请求 (网络或上游已经不正常, 逐个重试只是拖时间)。
func (r *liveDistro) resolve(t *testing.T, side, input string) *liveAsset {
	t.Helper()
	key := side + ":" + input
	r.mu.Lock()
	res, memoized := r.memo[key]
	halted, haltReason := r.haltReason != "", r.haltReason
	r.mu.Unlock()
	if memoized {
		return res
	}
	if halted {
		return &liveAsset{out: liveUnstable, err: errors.New("这个组合已经停下, 没有再发请求: " + haltReason)}
	}

	var pv provider.Provider = r.adapter
	sideName := "新适配器"
	if side == "l" {
		pv, sideName = r.legacy, "legacy"
	}
	res = &liveAsset{}
	err := r.run.call(t, sideName, fmt.Sprintf("%s/%s %s Resolve(%q)", r.arch, r.p.Name, sideName, input), func() (err error) {
		res.asset, err = pv.Resolve(app.VersionSpec{Distro: r.p.Name, Version: input})
		return err
	})
	switch {
	case err != nil:
		res.err, res.out = err, liveClassify(sideName, err.Error())
	case res.asset == nil:
		res.err, res.out = errors.New("既没有返回 Asset 也没有报错"), liveReject
	default:
		res.out = liveOK
	}

	r.mu.Lock()
	switch res.out {
	case liveOK, liveReject:
		r.streak[side] = 0
	case liveQuota:
		r.stopLocked(fmt.Sprintf("%s 一侧 GitHub 未认证限额 (%s), 剩下的名字没有比", sideName, firstLine(err.Error())))
	default:
		r.streak[side]++
		if r.streak[side] >= liveGiveUp {
			r.stopLocked(fmt.Sprintf("%s 一侧每个名字重试 %d 次后仍失败, 又连续 %d 个名字 (%s), 剩下的名字没有比",
				sideName, liveMaxAttempts, r.streak[side], firstLine(err.Error())))
		}
	}
	r.memo[key] = res
	r.mu.Unlock()
	return res
}

// pairNames 把两边的版本名配成 resolve 档的工作项: 同名的成一对; 按列表字段改过名的 (dragonwell、kona) 与
// 并入别名的 (semeru) 在 lists 阶段已经按文件对回去, 各成一对 (两边输入不同); 其余 legacy 的名字与新结果的
// 名字各自单列。单列的新名字一般两边都调, 但「名字是文件名的函数」的发行版 (byFileDistro) 例外——legacy 的
// 名字是同一批文件的另一种写法, 解析不了是已知的, 不为它花 GitHub 额度 (semeru 每个名字一次 API 调用)。
// 版本名是纯大版本号的 (GA 首发, 如 zulu 的 12) 不适用: 两边的 Resolve 对它都是「该大版本最新」。
func (r *liveDistro) pairNames() (pairs []livePair, pure int) {
	paired := map[string]livePair{} // lists 阶段按文件对回去的 legacy 名字 → 工作项
	for _, it := range r.lists.namesRenamed {
		paired[it.legacy] = livePair{kind: "renamed", legacyName: it.legacy, newName: it.current, callLegacy: true, callNew: true}
	}
	for _, name := range r.lists.namesMerged {
		for _, w := range lostByNameDecision {
			if w.distro == r.p.Name && w.legacy == name {
				paired[name] = livePair{kind: "merged", legacyName: name, newName: w.keeps, callLegacy: true, callNew: true}
			}
		}
	}
	claimed := map[string]bool{} // 已经有 legacy 名字对过去的新名字
	for _, pr := range paired {
		claimed[pr.newName] = true
	}
	add := func(pr livePair) {
		if isPureMajor(pr.legacyName) || isPureMajor(pr.newName) {
			pure++
			return
		}
		pairs = append(pairs, pr)
	}
	for _, name := range sortedKeys(r.legacyPkgs) {
		if pr, ok := paired[name]; ok {
			add(pr)
			continue
		}
		kind := "legacy-only"
		if r.newNames[name] {
			kind = "exact"
		}
		add(livePair{kind: kind, legacyName: name, newName: name, callLegacy: true, callNew: true})
	}
	byFile := byFileDistro(r.p.Name)
	for _, name := range sortedKeys(r.newNames) {
		if claimed[name] || r.legacyPkgs[name] != nil {
			continue
		}
		pr := livePair{kind: "new-only", newName: name, callNew: true}
		if !byFile {
			pr.legacyName, pr.callLegacy = name, true
		}
		add(pr)
	}
	// 顺序确定 (分片按这个顺序取): 要调 legacy 的在前, 其余按名字排。
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].callLegacy != pairs[j].callLegacy {
			return pairs[i].callLegacy
		}
		if pairs[i].legacyName != pairs[j].legacyName {
			return pairs[i].legacyName < pairs[j].legacyName
		}
		return pairs[i].newName < pairs[j].newName
	})
	if r.run.shards > 1 {
		kept := pairs[:0]
		for i, pr := range pairs {
			if i%r.run.shards == r.run.shard {
				kept = append(kept, pr)
			}
		}
		pairs = kept
	}
	return pairs, pure
}

// resolveAll 跑 resolve 档的主体: 两边版本名单的并集里每个名字各调一次 Resolve (liveWorkers 路并发),
// 按 design §10 的表判定。
func (r *liveDistro) resolveAll(t *testing.T) {
	t.Helper()
	pairs, pure := r.pairNames()
	r.pureMajor = pure
	items := make([]liveResolveItem, len(pairs))
	for i := range pairs {
		items[i].livePair, items[i].verdict = pairs[i], livePending
	}
	r.fetchFileDetails(t) // 并发开始之前取好, 工作项里只读
	t.Logf("-- %s/%s resolve 阶段开始: %d 个工作项, 另有 %d 个名字是纯大版本号 (不适用)", r.arch, r.p.Name, len(pairs), pure)
	var done atomic.Int64
	liveParallel(len(pairs), func(i int) {
		it := &items[i]
		r.resolveOne(t, it)
		if it.verdict != liveSame && it.verdict != liveNewOnly {
			t.Logf("%s/%s %s → %s: %s", r.arch, r.p.Name, it, it.verdict, strings.Join(it.notes, "; "))
		}
		if n := done.Add(1); n%40 == 0 || n == int64(len(pairs)) {
			t.Logf("-- %s/%s resolve 进度 %d/%d", r.arch, r.p.Name, n, len(pairs))
		}
	})
	r.items = items
	t.Logf("-- %s/%s resolve 阶段结束: %s", r.arch, r.p.Name, liveTally(items, func(it liveResolveItem) string { return it.verdict }))
}

// resolveOne 跑一个工作项: 先调 legacy、再调新适配器, 任何一侧的结果不够确定 (限额, 或重试后仍像瞬时失败)
// 就停在「未完成」; 两边都有确定的结果才判定。
func (r *liveDistro) resolveOne(t *testing.T, it *liveResolveItem) {
	t.Helper()
	if r.halted() {
		it.notes = append(it.notes, r.haltWhy())
		return
	}
	if it.callLegacy {
		if it.la = r.resolve(t, "l", it.legacyName); !it.la.stable() {
			it.notes = append(it.notes, "legacy 一侧: "+it.la.why())
			return
		}
	}
	if it.na = r.resolve(t, "n", it.newName); !it.na.stable() {
		it.notes = append(it.notes, "新适配器一侧: "+it.na.why())
		return
	}
	it.notes, it.verdict = nil, ""
	r.judge(t, it)
}

// judge 按 design §10 的表判定: legacy 成功而新适配器失败是违规; 成功但文件不同, 只有在 M0 的同名不同包
// 白名单里才允许; legacy 失败而新适配器成功是新增能力 (只记录); 两边都失败只记录。
func (r *liveDistro) judge(t *testing.T, it *liveResolveItem) {
	t.Helper()
	switch {
	case it.la.ok() && it.na.ok():
		r.compare(t, it)
	case it.la.ok():
		it.verdict = liveViolation
		it.notes = append(it.notes, "legacy 能解析, 新适配器解析不了: "+it.na.why())
	case it.na.ok():
		if !it.callLegacy {
			it.verdict = liveNewOnly
			it.notes = append(it.notes, "legacy 的名字是同一批文件的另一种写法, 没有调 legacy")
			return
		}
		it.verdict = liveAdded
		it.notes = append(it.notes, "legacy 解析不了: "+it.la.why())
	default:
		it.verdict = liveBothFail
		if !it.callLegacy {
			it.verdict = liveNewFail
		} else {
			it.notes = append(it.notes, "legacy: "+it.la.why())
		}
		it.notes = append(it.notes, "新适配器: "+it.na.why())
	}
}

// compare 比较两边都解析成功的一个工作项: 版本名 (目录名不变)、包 (文件名; microsoft 按 aka.ms 标签归一,
// 同一个文件的两套名字按校验和相等认)、校验和与算法、镜像直链。说明进 notes, 其中有违规时判定为违规。
func (r *liveDistro) compare(t *testing.T, it *liveResolveItem) {
	t.Helper()
	la, na := it.la.asset, it.na.asset
	it.verdict = liveSame
	bad := func(format string, args ...any) {
		it.verdict = liveViolation
		it.notes = append(it.notes, fmt.Sprintf(format, args...))
	}
	info := func(format string, args ...any) { it.notes = append(it.notes, fmt.Sprintf(format, args...)) }

	if it.kind == "exact" && la.ReleaseName != na.ReleaseName {
		bad("版本名不同, 装出来的目录名会变: legacy %q, 新 %q", la.ReleaseName, na.ReleaseName)
	}
	lf, nf := legacyFile(fileOf(la.ZipURL)), r.newFile(na)
	sameFile := lf == nf || lf == normalizeFile(r.p.Name, nf) ||
		(la.Checksum != "" && checksumKey(la.ChecksumAlgo, la.Checksum) == checksumKey(na.ChecksumAlgo, na.Checksum))
	if !sameFile {
		if ev := fileWhitelistAllows(t, r.p.Name, r.arch, it.newName, map[string]bool{lf: true}, nf, r.details); ev != "" {
			if it.verdict == liveSame {
				it.verdict = liveWhitelist
			}
			info("包不同, 在白名单内 (zulu 的重建包): legacy %s, 新 %s", lf, nf)
		} else {
			bad("包不一致: legacy %s, 新 %s", lf, nf)
		}
	}
	// 校验和只在两边是同一个包时才比: 白名单内的不同包 (zulu 的重建包) 是两个不同的文件, 校验和必然不同。
	if sameFile {
		switch {
		case la.Checksum != "" && na.Checksum != "":
			if normalizeAlgo(la.ChecksumAlgo) != normalizeAlgo(na.ChecksumAlgo) {
				info("算法不同, 校验和不可比: legacy %s, 新 %s", normalizeAlgo(la.ChecksumAlgo), normalizeAlgo(na.ChecksumAlgo))
			} else if checksumKey(la.ChecksumAlgo, la.Checksum) != checksumKey(na.ChecksumAlgo, na.Checksum) {
				bad("校验和不一致 (%s): legacy %s, 新 %s", normalizeAlgo(la.ChecksumAlgo), la.Checksum, na.Checksum)
			}
		case la.Checksum != "":
			info("legacy 有校验和 (%s), 新结果没有: profile 容忍的版本", normalizeAlgo(la.ChecksumAlgo))
		case na.Checksum != "":
			info("legacy 没有校验和, 新结果有 (%s)", normalizeAlgo(na.ChecksumAlgo))
		}
	}
	if la.MirrorURL != na.MirrorURL {
		bad("镜像直链不一致: legacy %q, 新 %q", la.MirrorURL, na.MirrorURL)
	}
}

// newFile 给出新适配器这一侧的文件名: 直链的最后一段 (URL 转义已还原); 直链不以 .zip 结尾时 (gds 托管的
// graalvm 以 /content 结尾) 改用列表项的 filename。microsoft 得到的是 aka.ms 标签, 比较前经 normalizeFile 归一。
func (r *liveDistro) newFile(a *app.Asset) string {
	if f := fileOf(a.ZipURL); strings.HasSuffix(f, ".zip") {
		return f
	}
	if e := r.byName[a.ReleaseName]; e != nil {
		return e.Filename
	}
	return fileOf(a.ZipURL)
}

// fetchFileDetails 给「同名不同包」白名单核实证据用 (见 fileWhitelistAllows): 新结果列表里的文件名 → 它的
// /ids 详情。只为白名单条目里记下的 legacy 文件名取 (zulu 的重建包, 每个架构 4 个), 在并发的工作项开始之前
// 取一次, 之后只读。取不到的文件名不在结果里, fileWhitelistAllows 会按「证据核实不了」报错。
func (r *liveDistro) fetchFileDetails(t *testing.T) {
	t.Helper()
	r.details = map[string]Detail{}
	for _, w := range fileWhitelist {
		if w.distro != r.p.Name || w.arch != r.arch {
			continue
		}
		for _, pkg := range r.accepted {
			if pkg.Filename != w.legacy {
				continue
			}
			var d Detail
			if err := r.run.call(t, "新适配器", fmt.Sprintf("%s/%s /ids/%s", r.arch, r.p.Name, pkg.ID), func() (err error) {
				d, err = r.adapter.client.ByID(pkg.ID)
				return err
			}); err != nil {
				t.Logf("%s/%s: 取 %s 的详情失败, 白名单条目 %q 的证据核实不了: %v", r.arch, r.p.Name, w.legacy, w.name, err)
				continue
			}
			r.details[pkg.Filename] = d
		}
	}
}

// ---- 尺寸核对 ----

// sizeCheck 给 P2 的尺寸闸门验底: 新适配器解析出、最终没有校验和且 Size 已知的包, 各对直链发一次 HEAD
// (跟随重定向), 比较 Content-Length 与 Size。这不是 legacy 与新适配器的对拍 (legacy 没有 Size)——foojay 的
// size 过期的话, 切换后这个版本会被闸门拦住、装不上, 必须在 M2 之前发现。
func (r *liveDistro) sizeCheck(t *testing.T) {
	t.Helper()
	type job struct {
		name string
		url  string
		size int64
	}
	seen := map[string]bool{}
	var jobs []job
	for i := range r.items {
		na := r.items[i].na
		if !na.ok() || na.asset.Checksum != "" || na.asset.Size <= 0 || seen[na.asset.ZipURL] {
			continue
		}
		seen[na.asset.ZipURL] = true
		jobs = append(jobs, job{name: r.items[i].newName, url: na.asset.ZipURL, size: na.asset.Size})
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].url < jobs[j].url })
	t.Logf("-- %s/%s 尺寸核对开始: %d 个没有校验和的包 (直链去重后)", r.arch, r.p.Name, len(jobs))
	items := make([]liveSizeItem, len(jobs))
	liveParallel(len(jobs), func(i int) { items[i] = liveHeadSize(jobs[i].name, jobs[i].url, jobs[i].size) })
	r.sizes = items
	same, diff, unknown := 0, 0, 0
	for _, it := range items {
		switch it.state {
		case "一致":
			same++
		case "不一致":
			diff++
		default:
			unknown++
		}
	}
	t.Logf("-- %s/%s 尺寸核对结束: 一致 %d, 不一致 %d, 取不到 %d", r.arch, r.p.Name, same, diff, unknown)
}

// liveHeadSize 对直链发一次 HEAD (跟随重定向), 比较 Content-Length 与 foojay 给的尺寸。
func liveHeadSize(name, zipURL string, size int64) liveSizeItem {
	it := liveSizeItem{name: name, url: zipURL, size: size, state: "取不到"}
	req, err := http.NewRequest(http.MethodHead, zipURL, nil)
	if err != nil {
		it.note = err.Error()
		return it
	}
	req.Header.Set("User-Agent", app.UserAgent())
	resp, err := app.HTTPClient.Do(req)
	if err != nil {
		it.note = firstLine(err.Error())
		return it
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		it.note = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return it
	}
	if resp.ContentLength < 0 {
		it.note = "响应没有 Content-Length"
		return it
	}
	it.got, it.state = resp.ContentLength, "一致"
	if it.got != size {
		it.state = "不一致"
	}
	return it
}

// ---- 别名与短形 ----

// aliasCheck 覆盖别名与短形 (PRD R8): 两边各按 profile 声明的宽松写法再调一次 Resolve——temurin / temurin-ea
// 的 jdk- 前缀, semeru 省略 _openj9- 尾巴的短形。legacy 能解析而新适配器解析不了是违规; 新适配器解析出来的
// 必须是规则层名字对应的那个包 (装出来的目录名不变)。
func (r *liveDistro) aliasCheck(t *testing.T) {
	t.Helper()
	spec := r.p.Loose
	if spec == nil {
		return
	}
	names := make([]string, 0, len(r.legacyPkgs)+len(r.newNames))
	for name := range r.legacyPkgs {
		names = append(names, name)
	}
	for name := range r.newNames {
		if r.legacyPkgs[name] == nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	var all []*liveAliasItem
	for _, name := range names {
		if isPureMajor(name) {
			continue
		}
		if spec.AliasPrefix != "" && !strings.HasPrefix(name, "jdk") {
			// 8 线的名字本来就带前缀 (jdk8u514-b01): jdk-jdk8u… 不是 legacy 接受过的写法。
			all = append(all, &liveAliasItem{kind: "alias", full: name, input: spec.AliasPrefix + name, callLegacy: true})
		}
		if short, _, found := strings.Cut(name, spec.ShortTail); spec.ShortTail != "" && found && short != "" && !isPureMajor(short) {
			// legacy 一侧只对它自己列出的名字调: 短形能在 legacy 命中, 这个名字一定在 legacy 的版本列表里
			// (两边都在该大版本的版本列表里匹配); 新结果多出的名字不为它花 GitHub 额度 (semeru 每次调用都计入)。
			all = append(all, &liveAliasItem{kind: "short", full: name, input: short, callLegacy: r.legacyPkgs[name] != nil})
		}
	}
	items := all
	if r.run.shards > 1 {
		items = nil
		for i, it := range all {
			if i%r.run.shards == r.run.shard {
				items = append(items, it)
			}
		}
	}
	for _, it := range items {
		it.verdict = livePending
	}
	t.Logf("-- %s/%s 别名核对开始: %d 项%s", r.arch, r.p.Name, len(items), liveShardNote(len(all), r.run))
	liveParallel(len(items), func(i int) { r.aliasOne(t, items[i]) })
	r.alias = make([]liveAliasItem, len(items))
	for i, it := range items {
		r.alias[i] = *it
		if it.verdict != liveSame && it.verdict != liveNewOnly {
			t.Logf("%s/%s 别名 [%s] %q (名字 %q) → %s: %s", r.arch, r.p.Name, it.kind, it.input, it.full, it.verdict, strings.Join(it.notes, "; "))
		}
	}
	t.Logf("-- %s/%s 别名核对结束: %s", r.arch, r.p.Name,
		liveTally(r.alias, func(it liveAliasItem) string { return it.verdict }))
}

// liveShardNote 给出分片说明 (没有分片时为空)。
func liveShardNote(total int, run *liveRun) string {
	if run.shards <= 1 {
		return ""
	}
	return fmt.Sprintf(" (分片 %d/%d, 共 %d 项)", run.shard, run.shards, total)
}

// aliasOne 跑一项别名核对。规则见 aliasCheck: 任何一侧的结果不够确定就停在「未完成」。
func (r *liveDistro) aliasOne(t *testing.T, it *liveAliasItem) {
	t.Helper()
	if r.halted() {
		it.notes = append(it.notes, r.haltWhy())
		return
	}
	if it.callLegacy {
		if it.la = r.resolve(t, "l", it.input); !it.la.stable() {
			it.notes = append(it.notes, "legacy 一侧: "+it.la.why())
			return
		}
	}
	if it.na = r.resolve(t, "n", it.input); !it.na.stable() {
		it.notes = append(it.notes, "新适配器一侧: "+it.na.why())
		return
	}
	it.notes = nil
	switch {
	case it.la.ok() && !it.na.ok():
		it.verdict = liveViolation
		it.notes = append(it.notes, "legacy 能解析, 新适配器解析不了: "+it.na.why())
		return
	case !it.na.ok():
		if !it.callLegacy {
			it.verdict = liveNewFail
		} else {
			it.verdict = liveBothFail
			it.notes = append(it.notes, "legacy: "+it.la.why())
		}
		it.notes = append(it.notes, "新适配器: "+it.na.why())
		return
	}
	// 新适配器按宽松写法解析出来了: 必须就是规则层名字对应的那个包。
	na := it.na.asset
	plain := r.resolve(t, "n", it.full)
	switch {
	case na.ReleaseName != it.full:
		it.verdict = liveViolation
		it.notes = append(it.notes, fmt.Sprintf("按 %q 解析出的版本名是 %q, 不是 %q, 装出来的目录名会变", it.input, na.ReleaseName, it.full))
	case plain.ok() && plain.asset.ZipURL != na.ZipURL:
		it.verdict = liveViolation
		it.notes = append(it.notes, fmt.Sprintf("按 %q 解析出的包 (%s) 与按名字 %q 解析出的 (%s) 不同",
			it.input, fileOf(na.ZipURL), it.full, fileOf(plain.asset.ZipURL)))
	case it.la.ok() && legacyFile(fileOf(it.la.asset.ZipURL)) != normalizeFile(r.p.Name, r.newFile(na)):
		it.verdict = liveViolation
		it.notes = append(it.notes, fmt.Sprintf("两边的包不同: legacy %s, 新 %s", fileOf(it.la.asset.ZipURL), r.newFile(na)))
	case it.callLegacy && !it.la.ok():
		it.verdict = liveAdded
		it.notes = append(it.notes, "legacy 解析不了: "+it.la.why())
	case !it.callLegacy:
		it.verdict = liveNewOnly
	default:
		it.verdict = liveSame
	}
}

// ---- 汇总、报告与断言 ----

// liveVerdicts 是报告与摘要里判定出现的顺序。
var liveVerdicts = []string{liveSame, liveWhitelist, liveViolation, liveAdded, liveNewOnly, liveBothFail, liveNewFail, livePending}

// liveVerdictOf 把没来得及判定的空串归为「未完成」。
func liveVerdictOf(v string) string {
	if v == "" {
		return livePending
	}
	return v
}

// liveTally 按判定的固定顺序数出一份「判定 数量 / …」的摘要。
func liveTally[T any](items []T, verdictOf func(T) string) string {
	count := map[string]int{}
	for _, it := range items {
		count[liveVerdictOf(verdictOf(it))]++
	}
	parts := make([]string, 0, len(liveVerdicts))
	for _, v := range liveVerdicts {
		parts = append(parts, v+" "+strconv.Itoa(count[v]))
	}
	return strings.Join(parts, " / ")
}

// summary 给出这个 (架构, 发行版) 的一行摘要 (日志用)。
func (r *liveDistro) summary() string {
	s := r.listsSummary()
	if r.stage == liveStageResolve && r.listsStatus == "" {
		s += fmt.Sprintf("; resolve: %s; 别名: %s; 尺寸核对 %d 个", r.resolveTally(), r.aliasTally(), len(r.sizes))
	}
	if why := r.haltWhy(); why != "" {
		s += "; 已停下: " + why
	}
	return s
}

func (r *liveDistro) resolveTally() string {
	return liveTally(r.items, func(it liveResolveItem) string { return it.verdict })
}

func (r *liveDistro) aliasTally() string {
	return liveTally(r.alias, func(it liveAliasItem) string { return it.verdict })
}

// isUnfinished 报告这个组合有没有没比完的部分: lists 阶段就没比成, 或者 resolve 档里有「未完成」的工作项。
func (r *liveDistro) isUnfinished() bool {
	if r.listsStatus == liveUnfinished {
		return true
	}
	for _, it := range r.items {
		if liveVerdictOf(it.verdict) == livePending {
			return true
		}
	}
	for _, it := range r.alias {
		if liveVerdictOf(it.verdict) == livePending {
			return true
		}
	}
	return false
}

// problems 列出这个组合所有不被允许或没有比完的事 (违规、尺寸不符、未完成), 每条自带 (架构, 发行版) 前缀。
// failOnProblems 与报告共用, 两处列的是同一批。
func (r *liveDistro) problems() []string {
	key := r.arch + "/" + r.p.Name
	var out []string
	for _, v := range r.lists.violations() {
		out = append(out, key+": lists: "+v)
	}
	for _, v := range r.listsExtra {
		out = append(out, key+": lists: "+v)
	}
	for _, it := range r.items {
		if liveVerdictOf(it.verdict) == liveViolation {
			out = append(out, fmt.Sprintf("%s: resolve %s: %s", key, it, strings.Join(it.notes, "; ")))
		}
	}
	for _, it := range r.alias {
		if liveVerdictOf(it.verdict) == liveViolation {
			out = append(out, fmt.Sprintf("%s: 别名 [%s] %q (名字 %q): %s", key, it.kind, it.input, it.full, strings.Join(it.notes, "; ")))
		}
	}
	for _, s := range r.sizes {
		if s.state == "不一致" {
			out = append(out, fmt.Sprintf("%s: 尺寸不符: %s (%s): foojay 记 %d 字节, 直链实际 %d 字节", key, s.name, s.url, s.size, s.got))
		}
	}
	if r.isUnfinished() {
		why := append(append([]string{}, r.unfinished...), r.haltWhy())
		out = append(out, key+": 未完成: "+strings.Join(liveNonEmpty(r.listsSkip, why), "; "))
	}
	return out
}

// failOnProblems 有违规、尺寸不符或没比完的组合时让测试失败: 报告是给人看的, 退出码是给脚本看的, 两者不能一个
// 说有问题、一个说通过。
func failOnProblems(t *testing.T, run *liveRun) {
	t.Helper()
	for _, r := range run.results {
		for _, p := range r.problems() {
			t.Errorf("%s", p)
		}
	}
}

// renderLiveReport 把一轮 live 对拍渲染成 markdown 报告。
func renderLiveReport(run *liveRun) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	md := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "|", "\\|"), "\n", " ") }
	each := func(fn func(r *liveDistro)) {
		for _, r := range run.results {
			fn(r)
		}
	}

	whitelistHits, fileWhitelistHits, lostHits := 0, 0, 0
	for _, e := range whitelist {
		whitelistHits += e.hits
	}
	for _, e := range fileWhitelist {
		fileWhitelistHits += e.hits
	}
	for _, e := range lostByNameDecision {
		lostHits += e.hits
	}
	var keys []string
	nLists, nResolve, nAlias, nSize, nRejected, nUnfinished := 0, 0, 0, 0, 0, 0
	each(func(r *liveDistro) {
		keys = append(keys, r.arch+"/"+r.p.Name)
		nLists += len(r.lists.violations()) + len(r.listsExtra)
		for _, it := range r.items {
			if liveVerdictOf(it.verdict) == liveViolation {
				nResolve++
			}
		}
		for _, it := range r.alias {
			if liveVerdictOf(it.verdict) == liveViolation {
				nAlias++
			}
		}
		for _, s := range r.sizes {
			if s.state == "不一致" {
				nSize++
			}
		}
		switch {
		case r.listsStatus == liveBothReject:
			nRejected++
		case r.isUnfinished():
			nUnfinished++
		}
	})

	w("# live 对拍报告: legacy 现网 × 新适配器现网\n\n")
	w("由 `TestParityLive` 联网算出 (`JVM_PARITY=%s`), 生成于 %s, 用时约 %s。legacy 与新适配器在同一个进程里"+
		"背靠背取数; 口径沿用离线对拍 (`TestParityOffline`) 的 P1–P3, 差异只允许带证据的白名单。"+
		"各项数字怎么来的见文末「口径」。\n\n", run.stage, run.started.Format("2006-01-02 15:04"), time.Since(run.started).Round(time.Minute))
	w("- 本轮跑过的 (架构, 发行版): %s。\n", strings.Join(keys, "、"))
	shard := "不分片 (全部)"
	if run.shards > 1 {
		shard = fmt.Sprintf("第 %d/%d 片", run.shard, run.shards)
	}
	w("- resolve 档: %s; 429 退避 %d 次 (每次都全体 worker 一起等待); legacy 与新适配器用同一个镜像 `%s`。\n\n",
		shard, len(run.backoffs), run.mirror)

	w("## 结论\n\n")
	w("- 违规: **%d** 处 (lists 档 %d, resolve 档 %d, 别名 %d)。\n", nLists+nResolve+nAlias, nLists, nResolve, nAlias)
	w("- 尺寸不符: **%d** 个——没有校验和的包, foojay 的 `size` 与直链实际字节数不一致; 有则要交用户决定处理办法"+
		"(切换后这个版本会被尺寸闸门拦住)。\n", nSize)
	w("- 没有比完的 (架构, 发行版): %d 个; 两边都拒绝 (该架构下都没有包, 不算违规): %d 个。\n", nUnfinished, nRejected)
	w("- 白名单命中: 各大版本最新 %d 处, 同名不同包 %d 处, 并入别名 %d 处 (条目与证据见各节)。\n\n",
		whitelistHits, fileWhitelistHits, lostHits)
	w("违规与没有比完的明细:\n\n")
	n := 0
	each(func(r *liveDistro) {
		for _, p := range r.problems() {
			n++
			w("%d. %s\n", n, md(p))
		}
	})
	if n == 0 {
		w("无。\n")
	}

	// ---- lists 档 ----
	w("\n## lists 档明细\n\n")
	w("每个 (架构, 发行版) 先调两边的 `Available`, 再对各自列出的每个大版本调 `LatestPatch` 与 `ListVersions`, " +
		"按 P1–P3 比较。\n\n")
	w("| 架构/发行版 | 状态 | 大版本 legacy → 新 | legacy 有、新没有 (违规) | 新结果多出 | 最新差异 (白名单内) | " +
		"名字: legacy / 改名 / 合并 / 丢失 / 新结果多出 |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	each(func(r *liveDistro) {
		status := "比较过"
		if r.listsStatus != "" {
			status = r.listsStatus
		}
		whitelisted := 0
		for _, d := range r.lists.latestDiff {
			if d.whitelisted {
				whitelisted++
			}
		}
		w("| %s/%s | %s | %s → %s | %s | %s | %d | %d / %d / %d / %d / %d |\n", r.arch, r.p.Name, status,
			joinInts(r.lists.majorsLegacy), joinInts(r.lists.majorsNew), joinLoss(r.lists.majorsLost), joinInts(r.lists.majorsAdded),
			whitelisted, r.lists.namesListed, len(r.lists.namesRenamed), len(r.lists.namesMerged), len(r.lists.namesLost), r.lists.namesAdded)
	})
	w("\n「大版本 legacy」只数 legacy 解析得出最新版的大版本; legacy 列出了却解析不出最新的、LTS 标记不同的大版本" +
		"都只记录 (见下)。新结果多出的大版本是「有包就列」(决定 D9) 的结果, 不是丢失。\n")
	each(func(r *liveDistro) {
		if r.listsStatus != "" {
			why := append(append([]string{}, r.unfinished...), r.haltWhy())
			w("\n- **%s/%s**: %s: %s\n", r.arch, r.p.Name, r.listsStatus, md(strings.Join(liveNonEmpty(r.listsSkip, why), "; ")))
		}
	})
	w("\nlegacy 列出了大版本却解析不出最新版 (只记录):\n\n")
	count := 0
	each(func(r *liveDistro) {
		for _, s := range r.lists.legacyNoLatest {
			count++
			w("- %s/%s %s\n", r.arch, r.p.Name, md(s))
		}
	})
	if count == 0 {
		w("- 无。\n")
	}
	w("\nLTS 标记不同的大版本 (只记录; 新结果取该大版本最新包的 `term_of_support`):\n\n")
	count = 0
	each(func(r *liveDistro) {
		for _, row := range r.lists.latestRows {
			if row.lts != "" {
				count++
				w("- %s/%s %d: %s\n", r.arch, r.p.Name, row.major, row.lts)
			}
		}
	})
	if count == 0 {
		w("- 无。\n")
	}
	w("\n各大版本最新的差异 (一致的行不列):\n\n")
	w("| 架构/发行版 | 大版本 | legacy | 新结果 | 说明 |\n| --- | --- | --- | --- | --- |\n")
	count = 0
	each(func(r *liveDistro) {
		for _, row := range r.lists.latestRows {
			why := ""
			switch {
			case row.renamed:
				why = "改名 (按列表字段), 包相同"
			case row.diff < 0 && row.latest == "":
				why = "**违规: 新结果没有这个大版本**"
			case row.diff < 0:
				why = "一致"
			case r.lists.latestDiff[row.diff].older:
				why = "**违规: 新结果更旧**"
			case r.lists.latestDiff[row.diff].whitelisted:
				why = "白名单内: " + whitelistEvidence(r.p.Name, r.arch, r.lists.latestDiff[row.diff])
			default:
				why = "**违规: 未归因**"
			}
			if why == "一致" {
				continue
			}
			count++
			w("| %s/%s | %d | %s | %s | %s |\n", r.arch, r.p.Name, row.major, row.legacy, orEmpty(row.latest), md(why))
		}
	})
	if count == 0 {
		w("| (无) | | | | |\n")
	}
	w("\n版本名: legacy 给出的每个名字都必须在新结果里。dragonwell、kona 的名字按列表字段改过写法, 按文件对回去; " +
		"semeru 的同 zip 别名按带证据的合并表对回去 (都是用户决定 Q5, 包一个不少、一一对应)。\n")
	each(func(r *liveDistro) {
		if len(r.lists.namesLost) > 0 {
			w("\n- **%s/%s** 新结果缺的名字 (%d, 违规): %s\n", r.arch, r.p.Name, len(r.lists.namesLost),
				md(strings.Join(r.lists.namesLostWhy, "; ")))
		}
	})
	each(func(r *liveDistro) {
		if len(r.lists.namesRenamed) == 0 {
			return
		}
		pairs := make([]string, 0, len(r.lists.namesRenamed))
		for _, it := range r.lists.namesRenamed {
			pairs = append(pairs, it.legacy+" → "+it.current)
		}
		w("\n- **%s/%s** 改名 %d 个 (legacy 名字 → 新名字): %s。\n", r.arch, r.p.Name, len(pairs), strings.Join(pairs, "、"))
	})
	each(func(r *liveDistro) {
		if len(r.lists.namesMerged) > 0 {
			w("- **%s/%s** 并入别名: %s (同一个 zip 挂在两个写法不一的 tag 下, legacy 列成两个版本)。\n",
				r.arch, r.p.Name, strings.Join(r.lists.namesMerged, "、"))
		}
	})
	each(func(r *liveDistro) {
		if len(r.lists.namesNoFile) > 0 {
			w("- **%s/%s** 无法按文件核实: %s (legacy 自己解析不出这个版本, 没给文件)。\n",
				r.arch, r.p.Name, strings.Join(r.lists.namesNoFile, "、"))
		}
	})
	w("\n")

	// ---- resolve 档 ----
	w("\n## resolve 档\n\n")
	if run.stage != liveStageResolve {
		w("本轮是 lists 档 (`JVM_PARITY=live`), 没有跑。\n")
	} else {
		w("对两边版本名单的并集里每个名字各调一次 `Resolve` (%d 路并发), 比较: 直链的文件名 (microsoft 按 aka.ms "+
			"标签归一, 同一个文件的两套名字按校验和相等认)、校验和与算法、镜像直链, 以及版本名 (同一个输入两边返回的"+
			"版本名必须相同, 目录名才不变)。判定按 design §10 的表。\n\n", liveWorkers)
		w("| 架构/发行版 | %s | 名字是纯大版本号 (不适用) |\n", strings.Join(liveVerdicts, " | "))
		w("|%s|\n", strings.Repeat(" --- |", len(liveVerdicts)+2))
		pick := func(r *liveDistro, verdict string, noted bool) []liveResolveItem {
			var out []liveResolveItem
			for _, it := range r.items {
				if liveVerdictOf(it.verdict) == verdict && (!noted || len(it.notes) > 0) {
					out = append(out, it)
				}
			}
			return out
		}
		names := func(items []liveResolveItem) []string {
			out := make([]string, 0, len(items))
			for _, it := range items {
				out = append(out, it.newName)
			}
			return out
		}
		each(func(r *liveDistro) {
			if r.listsStatus != "" {
				return
			}
			counts := map[string]int{}
			for _, it := range r.items {
				counts[liveVerdictOf(it.verdict)]++
			}
			cells := make([]string, 0, len(liveVerdicts))
			for _, v := range liveVerdicts {
				cells = append(cells, strconv.Itoa(counts[v]))
			}
			w("| %s/%s | %s | %d |\n", r.arch, r.p.Name, strings.Join(cells, " | "), r.pureMajor)
		})

		listItems := func(title, verdict string, noted bool) {
			count := 0
			each(func(r *liveDistro) {
				for _, it := range pick(r, verdict, noted) {
					if count == 0 {
						w("\n### %s\n\n", title)
					}
					count++
					w("- %s/%s %s: %s\n", r.arch, r.p.Name, it, md(strings.Join(it.notes, "; ")))
				}
			})
			if count > 0 {
				w("\n共 %d 条。\n", count)
			} else {
				w("\n%s: 无。\n", title)
			}
		}
		listItems("违规: legacy 能解析而新适配器解析不了, 或两边解析出的不是同一个包", liveViolation, false)
		listItems("白名单内的不同包 (zulu 的重建包; 证据已核实: legacy 选的那个包在 foojay 里没有校验和)", liveWhitelist, false)
		listItems("一致, 但有要留意的差别 (校验和算法不同、不可比; 一边有校验和另一边没有)", liveSame, true)

		count = 0
		w("\n### 两边都失败 (只记录)\n\n")
		each(func(r *liveDistro) {
			items := append(pick(r, liveBothFail, false), pick(r, liveNewFail, false)...)
			if len(items) == 0 {
				return
			}
			count += len(items)
			w("- **%s/%s** (%d 个): %s\n", r.arch, r.p.Name, len(items), strings.Join(names(items), "、"))
			var legacyFails, newFails []string
			for _, it := range items {
				if it.callLegacy && !it.la.ok() {
					legacyFails = append(legacyFails, it.newName+": "+it.la.why())
				}
				newFails = append(newFails, it.newName+": "+it.na.why())
			}
			for _, g := range groupFailures(legacyFails) {
				w("  - legacy %d 个 `%s`, 如 %s\n", g.n, md(g.template), md(strings.Join(g.examples, ", ")))
			}
			for _, g := range groupFailures(newFails) {
				w("  - 新适配器 %d 个 `%s`, 如 %s\n", g.n, md(g.template), md(strings.Join(g.examples, ", ")))
			}
		})
		if count == 0 {
			w("无。\n")
		}

		count = 0
		w("\n### 新增能力: legacy 解析不了, 新适配器解析得出 (只记录)\n\n")
		each(func(r *liveDistro) {
			items := append(pick(r, liveAdded, false), pick(r, liveNewOnly, false)...)
			if len(items) == 0 {
				return
			}
			count += len(items)
			w("- **%s/%s** (%d 个): %s\n", r.arch, r.p.Name, len(items), strings.Join(names(items), "、"))
		})
		if count == 0 {
			w("无。\n")
		}

		count = 0
		w("\n### 没有比完的工作项 (未完成)\n\n")
		each(func(r *liveDistro) {
			items := pick(r, livePending, false)
			if len(items) == 0 {
				return
			}
			count += len(items)
			w("- **%s/%s** (%d 个): %s\n", r.arch, r.p.Name, len(items), strings.Join(names(items), "、"))
			why := map[string]int{}
			for _, it := range items {
				text := strings.Join(it.notes, "; ")
				if text == "" {
					text = "(工作项没有跑完)"
				}
				why[text]++
			}
			for _, k := range sortedKeys(why) {
				w("  - %d 个: %s\n", why[k], md(k))
			}
		})
		if count == 0 {
			w("无。\n")
		}

		// ---- 尺寸核对 ----
		w("\n## 尺寸核对\n\n")
		w("新适配器解析出、最终没有校验和且 `Size` 已知的包, 各对直链发一次 HEAD (跟随重定向), 比较 " +
			"`Content-Length` 与 `Size`。这不是 legacy 与新适配器的对拍 (legacy 没有 `Size`), 是给 P2 的尺寸闸门验底。\n\n")
		w("| 架构/发行版 | 核对 (直链去重) | 一致 | 不一致 | 取不到 |\n| --- | --- | --- | --- | --- |\n")
		each(func(r *liveDistro) {
			if r.listsStatus != "" {
				return
			}
			same, differ := 0, 0
			for _, s := range r.sizes {
				switch s.state {
				case "一致":
					same++
				case "不一致":
					differ++
				}
			}
			w("| %s/%s | %d | %d | %d | %d |\n", r.arch, r.p.Name, len(r.sizes), same, differ, len(r.sizes)-same-differ)
		})
		w("\n不一致的包 (有则要停下交用户决定处理办法):\n\n")
		count = 0
		each(func(r *liveDistro) {
			for _, s := range r.sizes {
				if s.state == "不一致" {
					count++
					w("- %s/%s %s: foojay 记 %d 字节, 直链实际 %d 字节 (%s)\n", r.arch, r.p.Name, s.name, s.size, s.got, s.url)
				}
			}
		})
		if count == 0 {
			w("无。\n")
		}
		w("\n取不到的 (HEAD 没成功, 或响应没有 Content-Length; 没法下结论):\n\n")
		count = 0
		each(func(r *liveDistro) {
			for _, s := range r.sizes {
				if s.state != "一致" && s.state != "不一致" {
					count++
					w("- %s/%s %s (%s): %s\n", r.arch, r.p.Name, s.name, s.url, md(s.note))
				}
			}
		})
		if count == 0 {
			w("无。\n")
		}

		// ---- 别名与短形 ----
		w("\n## 别名与短形\n\n")
		w("两边各按 profile 声明的宽松写法再调一次 `Resolve`: temurin / temurin-ea 的 `jdk-` 前缀, semeru 省略 " +
			"`_openj9-` 尾巴的短形 (legacy 接受过的输入, 用户的 .jvmrc 里可能写着)。legacy 能解析而新适配器解析不了" +
			"是违规; 新适配器解析出来的必须是规则层名字对应的那个包。semeru 的 legacy 一侧只对它自己列出的名字调" +
			"(每个名字一次 GitHub API 调用); 没有声明宽松写法的发行版不跑这一项。\n\n")
		w("| 架构/发行版 | %s |\n", strings.Join(liveVerdicts, " | "))
		w("|%s|\n", strings.Repeat(" --- |", len(liveVerdicts)+1))
		each(func(r *liveDistro) {
			if r.p.Loose == nil || r.listsStatus != "" {
				return
			}
			counts := map[string]int{}
			for _, it := range r.alias {
				counts[liveVerdictOf(it.verdict)]++
			}
			cells := make([]string, 0, len(liveVerdicts))
			for _, v := range liveVerdicts {
				cells = append(cells, strconv.Itoa(counts[v]))
			}
			w("| %s/%s | %s |\n", r.arch, r.p.Name, strings.Join(cells, " | "))
		})
		w("\n")
		count = 0
		each(func(r *liveDistro) {
			for _, it := range r.alias {
				switch liveVerdictOf(it.verdict) {
				case liveViolation, liveAdded, liveBothFail, liveNewFail, livePending:
					count++
					w("- %s/%s [%s] %q (名字 %q) → %s: %s\n", r.arch, r.p.Name, it.kind, it.input, it.full,
						it.verdict, md(strings.Join(it.notes, "; ")))
				}
			}
		})
		if count == 0 {
			w("除「一致」「新结果多出」外没有别的判定。\n")
		}
	}

	// ---- 白名单与退避记录 ----
	w("\n## 白名单 (直接复用离线对拍的表)\n\n")
	w("「本轮命中」是这一轮 live 对拍里落到该条目上的次数; 本轮没有跑的发行版自然是 0。\n\n")
	w("| 类别 | 发行版 | 架构 | 键 | legacy | 新规则 | 本轮命中 | 证据 |\n| --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, e := range whitelist {
		w("| 各大版本最新 | %s | %s | 大版本 %d | %s | %s | %d | %s |\n",
			e.distro, allArches(e.arch), e.major, e.legacy, e.current, e.hits, md(e.evidence))
	}
	for _, e := range fileWhitelist {
		w("| 同名不同包 | %s | %s | 版本 %s | %s | %s | %d | %s |\n",
			e.distro, allArches(e.arch), e.name, e.legacy, e.current, e.hits, md(e.evidence))
	}
	for _, e := range lostByNameDecision {
		w("| 并入别名 | %s | 全部 | %s | (并入) | %s | %d | %s |\n", e.distro, e.legacy, e.keeps, e.hits, md(e.evidence))
	}
	w("\n## 429 退避记录\n\n")
	if len(run.backoffs) == 0 {
		w("无。\n")
	}
	for _, s := range run.backoffs {
		w("- %s\n", md(s))
	}

	// ---- 口径 ----
	w("\n## 口径: 每个数字怎么来的\n\n")
	w("- **违规 (lists 档)**: 与离线对拍同一个 `parityResult.violations()` 汇总的三类——P1: legacy 解析得出最新版的" +
		"大版本, 新结果里没有; P2: 各大版本最新与 legacy 不同且不在白名单里, 或新结果比 legacy 更旧; " +
		"P3: legacy 给出的版本名新结果里没有 (改名、合并之外)。外加 `Available` 一边报错而另一边成功。" +
		"两边都报「暂未提供 Windows 构建」是两边都拒绝, 不算。\n")
	w("- **一致 / 白名单内不同包 / 违规 (resolve 档)**: 两边都解析成功时, 文件名相等 (或按 aka.ms 标签归一后相等、" +
		"或校验和相等)、校验和 (算法相同时) 与镜像直链相等、同一个输入返回的版本名相同, 才是一致; " +
		"文件不同只有在 `fileWhitelist` 里 (并核实证据) 才算白名单内不同包; 其余任一处不同都是违规。\n")
	w("- **违规 (resolve 档) 还包括**: legacy 解析成功而新适配器失败。**新增能力**: legacy 解析不了而新适配器成功。" +
		"**两边都失败**: 只记录 (如 kona 的 17.0.4, 两边都取不到校验和)。\n")
	w("- **新结果多出**: 只在新结果里有的名字, 且该发行版的名字是文件名的函数 (dragonwell、kona、semeru)——" +
		"legacy 的名字是同一批文件的另一种写法, 解析不了是已知的, 没有调 legacy。其余发行版新结果多出的名字两边都调了, " +
		"按上面的规则判定 (多数是 legacy 列表不展示、但按名字能装的版本, 落在「一致」)。\n")
	w("- **未完成**: 限额 (legacy 的 GitHub 未认证限额 60 次/时/IP)、重试后仍像瞬时失败、或该组合因此停下而没跑的" +
		"工作项。未完成的组合让测试失败, 但不算违规。\n")
	w("- **尺寸不符**: 没有校验和、`Size` 已知的包, HEAD 的 `Content-Length` 与 `Size` 不相等的个数。\n")
	w("- **别名**: 按 profile 的宽松写法 (`looseSpec`) 另调一次 `Resolve` 的比较, 判定规则同 resolve 档。\n")
	return b.String()
}
