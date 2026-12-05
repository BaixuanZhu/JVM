package foojay

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jvm/internal/app"
)

// temurin-ea 适配器的表测 (AC6): 探测有 EA 包的大版本、按大版本记忆列表、没注入 GA 大版本时的编程错误。
// 夹具是 2026-12-05 录的: GA 最大大版本 27, 探测 28 (x64 25 条、aarch64 24 条) 与 29 (空)。

// TestAdapterEAProbe 覆盖 AC6: Available 只回有包的大版本 (28 有包、29 为空); LatestPatch(28) 等于
// 夹具里该大版本的最新构建; 两份探测列表各请求一次, 之后的查询与 Resolve 不再请求; EA 不走镜像。
func TestAdapterEAProbe(t *testing.T) {
	net := newFakeNet(t)
	ea := profileOf("temurin-ea")
	for _, arch := range parityArches {
		t.Run(arch, func(t *testing.T) {
			entries := fixtureEntries(t, ea, arch)
			top := latest(entries, 28)
			if top == nil {
				t.Fatalf("夹具里 %s 的 temurin-ea 应有 28 的包", arch)
			}
			a := newAdapter(net, ea, WithGAMajors(gaMajorsOfX64(net)))
			a.Configure(arch, tunaMirror)
			beforeEA, beforeIDs := net.countOf("release_status=ea&"), net.countOf("/disco/v3.0/ids/")

			releases, err := a.Available()
			if err != nil {
				t.Fatalf("Available: %v", err)
			}
			if want := []app.Release{{Major: 28, LTS: false}}; !slices.Equal(releases, want) {
				t.Errorf("Available = %v, want %v (只回有包的大版本)", releases, want)
			}
			if got := net.countOf("release_status=ea&") - beforeEA; got != 2 {
				t.Errorf("Available 应各请求一次 28 与 29 的 EA 列表 (共 2 次), 实际 %d 次", got)
			}

			asset, err := a.LatestPatch(28)
			if err != nil || asset.ReleaseName != top.Name {
				t.Errorf("LatestPatch(28) = %+v (%v), want %s", asset, err, top.Name)
			}
			assets, err := a.ListVersions(28)
			if err != nil {
				t.Fatalf("ListVersions(28): %v", err)
			}
			var names []string
			for _, x := range assets {
				names = append(names, x.ReleaseName)
			}
			if want := namesOf(versions(entries, 28)); !slices.Equal(names, want) {
				t.Errorf("ListVersions(28) = %v, want %v", names, want)
			}
			// 29 探测过、没有包: 报"没有找到", 不再去请求。
			for name, call := range map[string]func() error{
				"LatestPatch": func() error { _, err := a.LatestPatch(29); return err },
				"ListVersions": func() error {
					_, err := a.ListVersions(29)
					return err
				},
			} {
				if err := call(); err == nil || err.Error() != "没有找到 temurin-ea 的 29 版本" {
					t.Errorf("%s(29) = %v, want 没有找到 temurin-ea 的 29 版本", name, err)
				}
			}
			if got := net.countOf("release_status=ea&") - beforeEA; got != 2 {
				t.Errorf("探测之后的查询不该再请求列表 (共 2 次), 实际 %d 次", got)
			}

			// Resolve: 大版本号与精确名字给出同一个包, 校验和取自 Adoptium 的 .sha256.txt 旁路 (夹具里录了)。
			byMajor, err := a.Resolve(app.VersionSpec{Version: "28"})
			if err != nil {
				t.Fatalf("Resolve(28): %v", err)
			}
			byName, err := a.Resolve(app.VersionSpec{Version: top.Name})
			if err != nil || *byMajor != *byName {
				t.Errorf("Resolve(28) = %+v (%v), Resolve(%s) = %+v (%v), 应是同一个包", byMajor, err, top.Name, byName, err)
			}
			if want := wantAsset(t, ea, top, arch, ""); *byMajor != want {
				t.Errorf("Resolve(28) = %+v\nwant %+v", *byMajor, want)
			}
			if byMajor.Checksum == "" || byMajor.Major != 28 || byMajor.Distro != "temurin-ea" {
				t.Errorf("EA 的 Asset = %+v, 应带校验和、大版本 28、Distro temurin-ea", *byMajor)
			}
			if got := net.countOf("/disco/v3.0/ids/") - beforeIDs; got != 2*len(candidates(fixtureAccepted(t, ea, arch), ea, top.Name)) {
				t.Errorf("两次 Resolve 各给每个同名候选取一次详情, 实际共 %d 次 /ids", got)
			}
			// 找不到: 附该大版本最新的安装提示; 镜像: EA 不走 (清华不同步 EA), 配了镜像也为空。
			_, err = a.Resolve(app.VersionSpec{Version: "28+99-ea-beta"})
			if want := "没有找到 temurin-ea 的 28+99-ea-beta 版本 (最新是 " + top.Name + ", 用 jvm install temurin-ea@28 装最新)"; err == nil || err.Error() != want {
				t.Errorf("Resolve(28+99-ea-beta) = %v, want %q", err, want)
			}
			if a.mirrorURL(top) != "" || byMajor.MirrorURL != "" {
				t.Errorf("EA 不该有镜像直链, 实际 %q / %q", a.mirrorURL(top), byMajor.MirrorURL)
			}
		})
	}
	net.assertRouted(t)
}

// TestAdapterEANoGAMajors 覆盖"没注入 gaMajors 报清晰的编程错误": 不猜、不发包; 注入的函数报错或
// 给出空清单同样报错。
func TestAdapterEANoGAMajors(t *testing.T) {
	net := newFakeNet(t)
	ea := profileOf("temurin-ea")
	cases := []struct {
		name string
		ga   func() ([]app.Release, error)
		want string
	}{
		{"没注入", nil, "foojay: temurin-ea 的适配器没有注入 GA 大版本的来源 (NewAdapter 的 WithGAMajors), 没法确定该探测哪几个大版本"},
		{"注入的函数报错", func() ([]app.Release, error) { return nil, errors.New("查询失败") }, "取不到 GA 的大版本, 没法确定该给 Temurin (Adoptium) 早期访问 探测哪几个大版本: 查询失败"},
		{"GA 清单为空", func() ([]app.Release, error) { return nil, nil }, "GA 没有任何大版本, 没法确定该给 Temurin (Adoptium) 早期访问 探测哪几个大版本"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var opts []Option
			if c.ga != nil {
				opts = append(opts, WithGAMajors(c.ga))
			}
			before := len(net.requests())
			_, err := newAdapter(net, ea, opts...).Available()
			if err == nil || err.Error() != c.want {
				t.Errorf("Available 的错误 = %v, want %q", err, c.want)
			}
			if got := len(net.requests()) - before; got != 0 {
				t.Errorf("没有 GA 大版本时不该发包, 实际发了 %d 个", got)
			}
		})
	}
	// 适配器内部也不会去拉不带 version 的 EA 全量列表 (一千多条)。
	a := newAdapter(net, ea, WithGAMajors(gaMajorsOfX64(net)))
	if _, err := a.list(""); err == nil || !strings.Contains(err.Error(), "只能按大版本取") {
		t.Errorf("EA 适配器不该拉全量列表, 实际 err = %v", err)
	}
	for _, line := range net.requests() {
		if strings.Contains(line, "release_status=ea&") && !strings.Contains(line, "&version=") {
			t.Errorf("EA 的列表请求必须带 version: %s", line)
		}
	}
	net.assertRouted(t)
}

// TestAdapterEAProbeFollowsGAMajors 记下一个接线上的坑: 探测范围完全取决于注入的 GA 大版本。foojay 的
// temurin GA 列表在 aarch64 下只有 21 / 23, 把同架构的 temurin 适配器传进去, 探测的就是 24 / 25,
// 探不到 28。所以注册时必须注入 x64 的 GA 清单 (gaMajorsOfX64, 与采集夹具时同一个来源)。
func TestAdapterEAProbeFollowsGAMajors(t *testing.T) {
	net := newFakeNet(t)
	ea := profileOf("temurin-ea")
	aarch64 := newAdapter(net, profileOf("temurin"))
	aarch64.Configure("aarch64", "")
	if got := majorsOf(majors(fixtureEntries(t, profileOf("temurin"), "aarch64"))); !slices.Equal(got, []int{21, 23}) {
		t.Fatalf("夹具里 temurin 在 aarch64 下的大版本 = %v, 这条用例的前提 (只有 21 / 23) 不再成立, 请重新评估", got)
	}
	a := newAdapter(net, ea, WithGAMajors(aarch64.Available))
	a.Configure("aarch64", "")
	_, err := a.Available()
	if err == nil || !strings.HasPrefix(err.Error(), "Temurin (Adoptium) 早期访问 暂未提供 Windows ARM64 (aarch64) 构建。") {
		t.Errorf("GA 清单不全时探不到 28, Available 应报没有包, 实际: %v", err)
	}
	for _, major := range []int{24, 25} {
		if got := net.countOf(listKey(ea, "aarch64", strconv.Itoa(major))); got != 1 {
			t.Errorf("应去探测 %d (aarch64 的 GA 最大大版本 23 加一、加二), 实际请求 %d 次", major, got)
		}
	}
	// 探测请求失败了不吞掉: 报错, 不当成"没有包"。
	net.setFault(only("release_status=ea&", respond(http.StatusServiceUnavailable, "")))
	b := newAdapter(net, ea, WithGAMajors(aarch64.Available))
	b.Configure("aarch64", "")
	if _, err := b.Available(); err == nil || !strings.Contains(err.Error(), "foojay 返回 503 (") {
		t.Errorf("探测请求失败时应报错, 实际: %v", err)
	}
	net.setFault(nil)
}
