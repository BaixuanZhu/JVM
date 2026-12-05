package foojay

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"jvm/internal/app"
	"jvm/internal/checksum"
)

// 适配器列表侧的表测 (Available / LatestPatch / ListVersions / Configure / 进程内记忆 / 失败文案)。
// HTTP 一律走 fakenet_test.go 的假网络: Disco API 回放 testdata/disco 的夹具, 全程离线。
// 期望值不手抄, 由规则层在同一批夹具上现算 (fixtureEntries), 与 TestParityOffline 的"新结果"同源。

// newAdapter 给一张 profile 建适配器, HTTP 走假网络; 架构默认 x64、不走镜像, Configure 的提示不打印。
// 两份官方索引默认"取到的是空索引" (与离线对拍同口径: 没录进夹具, 查找一律未命中), 免得用例经
// app.HTTPClient 去碰真实主机; 要索引内容的用例自己换这两个函数。
func newAdapter(net *fakeNet, p *profile, opts ...Option) *Adapter {
	a := NewAdapter(p, &Client{HTTP: net.client()}, opts...)
	a.warn = func(string) {}
	a.fetchCorrettoIndex = func() (*checksum.CorrettoIndex, error) { return nil, nil }
	a.fetchKonaIndex = func() (*checksum.KonaIndex, error) { return nil, nil }
	return a
}

// gaMajorsOfX64 给 EA 适配器注入"GA 有哪些大版本": 取 temurin 在 x64 下的列表。
// 必须是 x64——foojay 的 temurin GA 列表在 aarch64 下只有 21 / 23, 拿它当"GA 最大大版本"会去探测
// 24 / 25, 探不到 28 (采集夹具时同样从 x64 列表推导, 见 capture_test.go)。
func gaMajorsOfX64(net *fakeNet) func() ([]app.Release, error) {
	ga := newAdapter(net, profileOf("temurin"))
	ga.Configure("x64", "")
	return ga.Available
}

// fixtureEntries 用规则层在夹具上算出一个 (架构, 发行版) 的 entry: 离线对拍里"新结果"的一侧,
// 适配器的期望值都从它来。GA 取整份列表夹具, EA 取探测过的每个大版本的夹具。
func fixtureEntries(t *testing.T, p *profile, arch string) []entry {
	t.Helper()
	var pkgs []Package
	for _, file := range listFixturesOf(t, p, arch) {
		pkgs = append(pkgs, loadPackages(t, file)...)
	}
	entries, err := indexEntries(p, pkgs, loadIDs(t, arch))
	if err != nil {
		t.Fatalf("%s/%s: 规则层报错: %v", arch, p.Name, err)
	}
	return entries
}

// fixtureListEntries 是列表侧的期望: 规则层只过列表夹具、不带详情 (适配器的列表阶段同样不取详情)。
// 名字集合与带详情的 fixtureEntries 相同 (TestNamesNeedNoDetails), 但同名多包留下的可能是另一条——
// 没有详情时去重退到文件名自然序——所以 LatestPatch / ListVersions 的 Semver (取自 java_version) 要
// 跟它比。
func fixtureListEntries(t *testing.T, p *profile, arch string) []entry {
	t.Helper()
	var pkgs []Package
	for _, file := range listFixturesOf(t, p, arch) {
		pkgs = append(pkgs, loadPackages(t, file)...)
	}
	entries, err := indexEntries(p, pkgs, nil)
	if err != nil {
		t.Fatalf("%s/%s: 规则层报错: %v", arch, p.Name, err)
	}
	return entries
}

// listKey 返回某份列表请求在假网络日志里的样子 (路径加查询串), 用来按请求地址计数。
func listKey(p *profile, arch, version string) string {
	u, err := url.Parse(p.listURL(arch, version))
	if err != nil {
		panic(err)
	}
	return u.RequestURI()
}

// majorsOf 取大版本清单里的号。
func majorsOf(rs []app.Release) []int {
	out := make([]int, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Major)
	}
	return out
}

// runTogether 同时放出 n 个 goroutine 跑 fn(i), 等它们全部结束 (模拟并发查询)。
func runTogether(n int, fn func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			<-start
			fn(i)
		}(i)
	}
	close(start)
	wg.Wait()
}

// TestAdapterListParity 覆盖 AC2: 20 个 (架构, 发行版) 组合上, 适配器的 Available / ListVersions /
// LatestPatch 与规则层在夹具上算出的逐项一致 (与 M0 离线对拍的新结果同源); 整轮查询里列表只拉一次
// (GA 一份, EA 每个探测的大版本一份), 之后的查询不再请求, 也不调 /ids; 该架构下没有包的五个组合
// 四个入口都报 errNoPackages, 不悄悄变成空表。
func TestAdapterListParity(t *testing.T) {
	net := newFakeNet(t)
	for _, arch := range parityArches {
		for _, p := range profiles {
			t.Run(arch+"/"+p.Name, func(t *testing.T) {
				entries := fixtureListEntries(t, p, arch)
				var opts []Option
				if p.ReleaseStatus == "ea" {
					// EA 的探测范围取 x64 的 GA 大版本 (与采集夹具时同一个来源, 见 capture_test.go)。
					opts = append(opts, WithGAMajors(gaMajorsOfX64(net)))
				}
				a := newAdapter(net, p, opts...)
				a.Configure(arch, "")
				before, beforeEA := net.countOf("/disco/v3.0/packages"), net.countOf("release_status=ea&")

				if len(entries) == 0 {
					for name, call := range map[string]func() error{
						"Available":    func() error { _, err := a.Available(); return err },
						"LatestPatch":  func() error { _, err := a.LatestPatch(21); return err },
						"ListVersions": func() error { _, err := a.ListVersions(21); return err },
						"Resolve":      func() error { _, err := a.Resolve(app.VersionSpec{Version: "21"}); return err },
					} {
						err := call()
						if err == nil || !strings.HasPrefix(err.Error(), p.DisplayName+" 暂未提供 Windows ARM64 (aarch64) 构建。") {
							t.Errorf("%s: 没有包时应报 errNoPackages, 实际: %v", name, err)
						}
					}
					if got := net.countOf("/disco/v3.0/packages") - before; got != 1 {
						t.Errorf("没有包的组合应只请求 1 次列表, 实际 %d 次", got)
					}
					return
				}

				wantMajors := majors(entries)
				releases, err := a.Available()
				if err != nil {
					t.Fatalf("Available: %v", err)
				}
				if !slices.Equal(releases, wantMajors) {
					t.Errorf("Available = %v, want %v", releases, wantMajors)
				}
				// 每次调用返回新切片: 调用方改动不影响进程内记忆。
				releases[0].Major = -1
				if again, err := a.Available(); err != nil || !slices.Equal(again, wantMajors) {
					t.Errorf("Available 二次调用 = %v (%v), want %v", again, err, wantMajors)
				}

				// 每个有包的大版本加一个没有包的 (GA 取不存在的 999, EA 取探测过但为空的 29): ListVersions
				// 给出该大版本全部版本 (新的在前), LatestPatch 给最新; 没有包的大版本报"没有找到"。
				empty := 999
				if p.ReleaseStatus == "ea" {
					empty = 29
				}
				for _, major := range append(majorsOf(wantMajors), empty) {
					wantVers := versions(entries, major)
					assets, err := a.ListVersions(major)
					if len(wantVers) == 0 {
						if err == nil || err.Error() != "没有找到 "+p.Name+" 的 "+strconv.Itoa(empty)+" 版本" {
							t.Errorf("ListVersions(%d) = %v, want 没有找到 %s 的 %d 版本", major, err, p.Name, empty)
						}
					} else {
						if err != nil {
							t.Fatalf("ListVersions(%d): %v", major, err)
						}
						var names []string
						for i, asset := range assets {
							names = append(names, asset.ReleaseName)
							// 轻量查询只填名字类字段, 不调 /ids: 没有直链、镜像、校验和、尺寸。
							want := app.Asset{Semver: wantVers[i].JavaVersion, Major: wantVers[i].Major, ReleaseName: wantVers[i].Name, Distro: p.Name}
							if asset == nil || *asset != want {
								t.Errorf("ListVersions(%d)[%d] = %+v, want %+v", major, i, asset, want)
							}
						}
						if !slices.Equal(names, namesOf(wantVers)) {
							t.Errorf("ListVersions(%d) = %v, want %v", major, names, namesOf(wantVers))
						}
					}

					asset, err := a.LatestPatch(major)
					top := latest(entries, major)
					if top == nil {
						if err == nil || err.Error() != "没有找到 "+p.Name+" 的 "+strconv.Itoa(empty)+" 版本" {
							t.Errorf("LatestPatch(%d) = %v, want 没有找到 %s 的 %d 版本", major, err, p.Name, empty)
						}
						continue
					}
					if err != nil {
						t.Fatalf("LatestPatch(%d): %v", major, err)
					}
					want := app.Asset{Semver: top.JavaVersion, Major: top.Major, ReleaseName: top.Name, Distro: p.Name}
					if asset == nil || *asset != want {
						t.Errorf("LatestPatch(%d) = %+v, want %+v", major, asset, want)
					}
				}

				// 列表请求数: GA 整份列表一次; EA 每个探测过的大版本一次 (28 有包、29 为空)。
				wantKeys := []string{listKey(p, arch, "")}
				if p.ReleaseStatus == "ea" {
					wantKeys = []string{listKey(p, arch, "28"), listKey(p, arch, "29")}
				}
				for _, key := range wantKeys {
					if got := net.countOf(key); got != 1 {
						t.Errorf("列表 %s 请求了 %d 次, want 1 次 (整轮查询只拉一次)", key, got)
					}
				}
				// 除上面这些, 本适配器没有再请求别的列表 (EA 的 GA 大版本那一次是 temurin 适配器发的)。
				if p.ReleaseStatus == "ea" {
					if got := net.countOf("release_status=ea&") - beforeEA; got != len(wantKeys) {
						t.Errorf("共请求 EA 列表 %d 次, want %d 次", got, len(wantKeys))
					}
				} else if got := net.countOf("/disco/v3.0/packages") - before; got != 1 {
					t.Errorf("共请求列表 %d 次, want 1 次", got)
				}
				if got := net.countOf("/disco/v3.0/ids/"); got != 0 {
					t.Errorf("列表侧不应调 /ids, 实际 %d 次", got)
				}
			})
		}
	}
	net.assertRouted(t)
}

// TestAdapterListMemo 验证进程内记忆: 不经 Available、各大版本的查询同时发起时, 列表仍只拉一次;
// 失败不被固化——一起等的调用拿到同一个错误, 之后的调用重新拉。
func TestAdapterListMemo(t *testing.T) {
	net := newFakeNet(t)
	zulu := profileOf("zulu")
	majorsList := majorsOf(majors(fixtureEntries(t, zulu, "x64")))

	// 并发的首次调用合并成一次请求。
	a := newAdapter(net, zulu)
	a.Configure("x64", "")
	runTogether(4*len(majorsList), func(i int) {
		major := majorsList[i/4]
		var err error
		if i%2 == 0 {
			_, err = a.LatestPatch(major)
		} else {
			_, err = a.ListVersions(major)
		}
		if err != nil {
			t.Errorf("并发查询大版本 %d 报错: %v", major, err)
		}
	})
	if got := net.countOf(listKey(zulu, "x64", "")); got != 1 {
		t.Errorf("并发的首次调用应合并成 1 次列表请求, 实际 %d 次", got)
	}

	// 失败不固化 (逐个调用, 次数是确定的): 列表 503 时每次调用都报错并重新请求, 不把失败记住;
	// 故障消除后的下一次调用成功。
	temurin := profileOf("temurin")
	key := listKey(temurin, "x64", "")
	net.setFault(only(key, respond(http.StatusServiceUnavailable, "")))
	b := newAdapter(net, temurin)
	b.Configure("x64", "")
	for i := 0; i < 2; i++ {
		if _, err := b.LatestPatch(21); err == nil || !strings.Contains(err.Error(), "foojay 返回 503 (") {
			t.Fatalf("列表 503 时第 %d 次调用应报错, 实际: %v", i+1, err)
		}
	}
	if got := net.countOf(key); got != 2 {
		t.Errorf("失败不应固化: 两次失败的调用应各请求一次, 实际 %d 次", got)
	}
	net.setFault(nil)
	asset, err := b.LatestPatch(21)
	want := latest(fixtureEntries(t, temurin, "x64"), 21).Name
	if err != nil || asset == nil || asset.ReleaseName != want {
		t.Errorf("故障消除后应重新拉取并成功, 实际 %+v (%v), want %s", asset, err, want)
	}
	if got := net.countOf(key); got != 3 {
		t.Errorf("故障消除后应再请求 1 次 (共 3 次), 实际 %d 次", got)
	}

	// 故障期间的并发调用: 每个调用都拿到错误; 早到的等同一个结果, 迟到的 (上一次失败已经结束) 会
	// 重新请求, 所以请求数在 1 到调用数之间, 但不会比调用数多 (没有重试风暴)。
	net.setFault(only(key, respond(http.StatusServiceUnavailable, "")))
	c := newAdapter(net, temurin)
	c.Configure("x64", "")
	runTogether(16, func(int) {
		if _, err := c.LatestPatch(21); err == nil || !strings.Contains(err.Error(), "foojay 返回 503 (") {
			t.Errorf("列表 503 时每个并发调用都应拿到错误, 实际: %v", err)
		}
	})
	if got := net.countOf(key) - 3; got < 1 || got > 16 {
		t.Errorf("16 个并发调用的列表请求 = %d 次, 应在 1 到 16 之间", got)
	}
	net.setFault(nil)
	net.assertRouted(t)
}

// TestAdapterNoPackages 覆盖 AC3 的最后一条: 该架构列表为空时的文案与 legacy 一致——第二行 (替代建议)
// 与五家 legacy 的 errNoWindowsARM64 逐字相同, 第一行用 profile 的 DisplayName; 其中 corretto 与
// semeru 的 DisplayName 与 legacy 相同, 整条文案逐字一致。任意架构都是同一条规则。
func TestAdapterNoPackages(t *testing.T) {
	net := newFakeNet(t)
	const alt = "\n   可改用 temurin 或 microsoft: jvm install 21  /  jvm install microsoft@21"
	// legacy 的 errNoWindowsARM64 原文 (corretto.go / semeru.go), 迁移后随 legacy 删除。
	legacy := map[string]string{
		"corretto": "Amazon Corretto 暂未提供 Windows ARM64 (aarch64) 构建。" + alt,
		"semeru":   "IBM Semeru (OpenJ9) 暂未提供 Windows ARM64 (aarch64) 构建。" + alt,
	}
	for _, distro := range []string{"corretto", "graalvm", "dragonwell", "kona", "semeru"} {
		a := newAdapter(net, profileOf(distro))
		a.Configure("aarch64", "")
		_, err := a.Available()
		want := profileOf(distro).DisplayName + " 暂未提供 Windows ARM64 (aarch64) 构建。" + alt
		if err == nil || err.Error() != want {
			t.Errorf("%s/aarch64 的文案 = %q, want %q", distro, err, want)
		}
		if lw, ok := legacy[distro]; !ok {
			continue
		} else if err == nil || err.Error() != lw {
			t.Errorf("%s 的文案与 legacy 不一致: %q, want %q", distro, err, lw)
		}
	}
	// x64 下现在没有"列表为空"的发行版, 用注入的空响应覆盖同一条规则。
	net.setFault(only("/packages?", respond(http.StatusOK, `{"result":[],"message":"No package(s) found"}`)))
	a := newAdapter(net, profileOf("zulu"))
	_, err := a.LatestPatch(21)
	if want := "Azul Zulu OpenJDK 暂未提供 Windows x64 构建。" + alt; err == nil || err.Error() != want {
		t.Errorf("x64 下的文案 = %q, want %q", err, want)
	}
	net.assertRouted(t)
}

// TestAdapterConfigure 覆盖 Configure: arch 经 app.NormArch 规范化, 非法值提示后回退 x64, 空值保持
// 现状; mirror 原样保存; 注入的架构确实体现在列表请求上。顺带守住 Name / DisplayName 取自 profile。
func TestAdapterConfigure(t *testing.T) {
	net := newFakeNet(t)
	for _, p := range profiles {
		a := newAdapter(net, p)
		if a.Name() != p.Name || a.DisplayName() != p.DisplayName {
			t.Errorf("Name / DisplayName = %q / %q, want %q / %q", a.Name(), a.DisplayName(), p.Name, p.DisplayName)
		}
		var warned []string
		a.warn = func(msg string) { warned = append(warned, msg) }
		cases := []struct {
			arch, mirror string
			wantArch     string
		}{
			{"aarch64", "https://mirror.invalid/", "aarch64"},
			{"x64", "m1", "x64"},
			{" ARM64 ", "m2", "aarch64"}, // 别名, 去首尾空白, 大小写不敏感
			{"amd64", "m3", "x64"},
			{"riscv64", "m4", "x64"}, // 非法: 提示并回退 x64
			{"", "m5", "x64"},        // 空值保持现状 (上一步回退后的 x64)
		}
		for _, c := range cases {
			a.Configure(c.arch, c.mirror)
			if a.arch != c.wantArch || a.mirror != c.mirror {
				t.Errorf("Configure(%q, %q) → arch %q, mirror %q; want %q, %q", c.arch, c.mirror, a.arch, a.mirror, c.wantArch, c.mirror)
			}
		}
		if len(warned) != 1 || !strings.Contains(warned[0], `不支持的架构 "riscv64" (仅支持 x64 / aarch64), 回退 x64`) {
			t.Errorf("非法 arch 应恰好提示一次, 实际 %v", warned)
		}
	}
	if a := NewAdapter(profileOf("temurin"), nil); a.warn == nil || a.client == nil {
		t.Errorf("NewAdapter 应给出默认的提示出口与客户端")
	}
	a := newAdapter(net, profileOf("temurin"))
	a.Configure("arm64", "none")
	if _, err := a.Available(); err != nil {
		t.Fatalf("Available: %v", err)
	}
	if got := net.countOf(listKey(profileOf("temurin"), "aarch64", "")); got != 1 {
		t.Errorf("Configure 注入的架构应体现在列表请求上, aarch64 的列表请求 %d 次, want 1 次", got)
	}
	net.assertRouted(t)
}

// TestAdapterErrors 覆盖 design §8 里列表与详情的失败文案: 每种失败都是带地址 (或包 id) 的中文错误;
// 列表拉不到时 Available 直接报错 (cmd 会以非零退出码打印), 不再静默成空表。
func TestAdapterErrors(t *testing.T) {
	net := newFakeNet(t)
	p := profileOf("temurin")
	entries := fixtureEntries(t, p, "x64")
	top := latest(entries, 21)
	listURL := p.listURL("x64", "")
	idURL := discoBase + "/ids/" + top.ID
	resolve := func(a *Adapter) error {
		_, err := a.Resolve(app.VersionSpec{Version: "21"})
		return err
	}
	cases := []struct {
		name  string
		fault fault
		call  func(a *Adapter) error
		want  []string // 都应出现在错误里
	}{
		{"列表 503", only("/packages?", respond(http.StatusServiceUnavailable, "")),
			func(a *Adapter) error { _, err := a.Available(); return err },
			[]string{"foojay 返回 503 (" + listURL + ")"}},
		{"列表断网", only("/packages?", drop),
			func(a *Adapter) error { _, err := a.LatestPatch(21); return err },
			[]string{"查询 foojay 失败 (" + listURL + "): ", "connection refused"}},
		{"/ids 400 点名包 id", only("/ids/"+top.ID, respond(http.StatusBadRequest, `{"result":[],"message":"Package id not found"}`)),
			resolve,
			[]string{"取 Temurin (Adoptium) " + top.Name + " 的下载信息失败: foojay 不认识包 id " + top.ID + ": foojay 返回 400 (" + idURL + ")"}},
		{"/ids 500", only("/ids/"+top.ID, respond(http.StatusInternalServerError, "")),
			resolve,
			[]string{"取 Temurin (Adoptium) " + top.Name + " 的下载信息失败: foojay 返回 500 (" + idURL + ")"}},
		{"/ids 断网", only("/ids/"+top.ID, drop),
			resolve,
			[]string{"取 Temurin (Adoptium) " + top.Name + " 的下载信息失败: 查询 foojay 失败 (" + idURL + "): "}},
		{"/ids 的 result 为空", only("/ids/"+top.ID, respond(http.StatusOK, `{"result":[],"message":"No package(s) found"}`)),
			resolve,
			[]string{"取 Temurin (Adoptium) " + top.Name + " 的下载信息失败: 解析 foojay 响应失败 (" + idURL + "): ", "result 应恰好 1 个元素, 实际 0"}},
		{"/ids 没给直链", only("/ids/"+top.ID, respond(http.StatusOK, `{"result":[{"filename":"x.zip","checksum":"aa","checksum_type":"sha256"}],"message":""}`)),
			resolve,
			[]string{"foojay 没有给 Temurin (Adoptium) " + top.Name + " 的下载直链"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			net.setFault(tc.fault)
			t.Cleanup(func() { net.setFault(nil) })
			err := tc.call(newAdapter(net, p))
			if err == nil {
				t.Fatalf("应报错")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("错误应含 %q, 实际: %v", want, err)
				}
			}
		})
	}
	// 列表拉不到时两个只读入口与 Resolve 都报错: 失败看得见。
	net.setFault(only("/packages?", respond(http.StatusServiceUnavailable, "")))
	a := newAdapter(net, p)
	for name, call := range map[string]func() error{
		"Available":    func() error { _, err := a.Available(); return err },
		"ListVersions": func() error { _, err := a.ListVersions(21); return err },
		"Resolve":      func() error { return resolve(a) },
	} {
		if err := call(); err == nil || !strings.Contains(err.Error(), "foojay 返回 503 (") {
			t.Errorf("%s: 列表 503 时应报错, 实际: %v", name, err)
		}
	}
	net.assertRouted(t)
}
