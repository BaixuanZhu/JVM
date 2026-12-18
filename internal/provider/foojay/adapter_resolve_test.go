package foojay

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jvm/internal/app"
	"jvm/internal/checksum"
)

// 适配器 Resolve 侧的表测: 三条路径、Asset 的组装 (镜像、尺寸、校验和)、没有校验和的版本、官方索引。
// HTTP 走假网络 (fakenet_test.go), 全程离线。期望值有两个来源:
//   - 规则层在同一批夹具上算出的 entry 加来源链的离线求值 (与 TestParityOffline 同源, 见 wantAsset);
//   - legacy 的标准答案 (testdata/oracle): 镜像直链逐字相等, 各大版本最新的包与校验和一致。

// tunaMirror 是采集标准答案时 config.Load().Mirror 的值 (默认镜像), 与 oracle 的 mirror_url 对拍用。
const tunaMirror = "https://mirrors.tuna.tsinghua.edu.cn/Adoptium"

// entryByName 把一批 entry 按名字索引。
func entryByName(entries []entry) map[string]*entry {
	out := make(map[string]*entry, len(entries))
	for i := range entries {
		out[entries[i].Name] = &entries[i]
	}
	return out
}

// fixtureAccepted 是规则层过了归类的整批列表项 (Prepare 之后), 适配器记在 memo 里的那一份。
func fixtureAccepted(t *testing.T, p *profile, arch string) []Package {
	t.Helper()
	var pkgs []Package
	for _, file := range listFixturesOf(t, p, arch) {
		pkgs = append(pkgs, loadPackages(t, file)...)
	}
	accepted, err := acceptPackages(p, pkgs)
	if err != nil {
		t.Fatalf("%s/%s: %v", arch, p.Name, err)
	}
	return accepted
}

// allRecorded 报告这批候选的详情是否都录进了夹具。只录了每个大版本最新的那几家, 同名多包的另一个
// 候选常常没有详情, 适配器 (正确地) 会给每个候选取详情, 这种名字没法经夹具核对。
func allRecorded(details map[string]Detail, cands []entry) bool {
	for _, c := range cands {
		if _, ok := details[c.ID]; !ok {
			return false
		}
	}
	return true
}

// fileOf 取下载直链里的文件名 (去掉 URL 转义)。
func fileOf(zipURL string) string {
	u, err := url.Parse(zipURL)
	if err != nil {
		return zipURL
	}
	return path.Base(u.Path)
}

// wantAsset 按规则层的 entry 算出 Resolve 应当返回的 Asset: 直链与名字类字段取自 entry (详情已挂在
// 上面), 尺寸负数归零, 镜像按模板拼, 校验和取来源链的离线求值 (与 TestParityOffline 同一份依赖)。
func wantAsset(t *testing.T, p *profile, e *entry, arch, mirror string) app.Asset {
	t.Helper()
	want := app.Asset{
		Semver: e.JavaVersion, Major: e.Major, Distro: p.Name, ReleaseName: e.Name,
		ZipURL: e.Detail.DirectDownloadURI, Size: max(e.Size, 0),
	}
	if p.Mirror != nil && mirror != "" {
		want.MirrorURL = fmt.Sprintf("%s/%d/jdk/%s/windows/%s", mirror, e.Major, arch, e.Filename)
	}
	algo, hex, _, missing, err := resolveChecksum(p, e, e.Detail, arch, offlineChecksumDeps(e))
	if err != nil {
		t.Fatalf("%s/%s %s: 离线求校验和不该报错 (这个包的详情夹具里应该有): %v", arch, p.Name, e.Name, err)
	}
	if !missing {
		want.Checksum, want.ChecksumAlgo = hex, algo
	}
	return want
}

// captureOutput 跑 fn 期间截住标准输出与标准错误, 返回写出的全部内容 (用来断言适配器不打印)。
func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	func() {
		defer func() {
			os.Stdout, os.Stderr = oldOut, oldErr
			_ = w.Close()
		}()
		fn()
	}()
	data, _ := io.ReadAll(r)
	return string(data)
}

// TestAdapterResolvePaths 覆盖 AC3 的三条路径: 纯大版本号取最新; 精确名字 (一条候选只调一次 /ids,
// 同名多包把每个候选的详情都取回来再选, 选中的包与离线对拍一致); 找不到时的错误带安装提示。
func TestAdapterResolvePaths(t *testing.T) {
	net := newFakeNet(t)
	p := profileOf("temurin")
	entries := fixtureEntries(t, p, "x64")
	accepted := fixtureAccepted(t, p, "x64")
	a := newAdapter(net, p)
	a.Configure("x64", tunaMirror)

	t.Run("纯大版本号取最新", func(t *testing.T) {
		top := latest(entries, 21)
		before := net.countOf("/disco/v3.0/ids/")
		asset, err := a.Resolve(app.VersionSpec{Version: "21"})
		if err != nil {
			t.Fatalf("Resolve(21): %v", err)
		}
		if want := wantAsset(t, p, top, "x64", tunaMirror); *asset != want {
			t.Errorf("Resolve(21) = %+v\nwant %+v", *asset, want)
		}
		if got := net.countOf("/disco/v3.0/ids/") - before; got != len(candidates(accepted, p, top.Name)) {
			t.Errorf("Resolve(21) 调了 %d 次 /ids, want %d 次 (每个同名候选一次)", got, len(candidates(accepted, p, top.Name)))
		}
		// 与 legacy 标准答案一致: 版本名、文件名、校验和、镜像直链。
		legacy := loadOracle(t, "x64", "temurin").Majors["21"].Latest
		if asset.ReleaseName != legacy.Name || fileOf(asset.ZipURL) != legacyFile(legacy.File) || asset.Checksum != legacy.Checksum || asset.MirrorURL != legacy.MirrorURL {
			t.Errorf("Resolve(21) 与 legacy 标准答案不一致:\n got %+v\nlegacy %+v", *asset, legacy)
		}
	})

	t.Run("精确名字: 只调该调的 /ids", func(t *testing.T) {
		for _, name := range []string{"21.0.13+9", "jdk8u514-b01"} {
			e := entryByName(entries)[name]
			if e == nil {
				t.Fatalf("夹具里没有 %s", name)
			}
			wantCalls := len(candidates(accepted, p, name))
			before := net.countOf("/disco/v3.0/ids/")
			asset, err := a.Resolve(app.VersionSpec{Version: " " + name + " "}) // 首尾空白不算版本号的一部分
			if err != nil {
				t.Fatalf("Resolve(%q): %v", name, err)
			}
			if got := net.countOf("/disco/v3.0/ids/") - before; got != wantCalls {
				t.Errorf("Resolve(%q) 调了 %d 次 /ids, want %d 次", name, got, wantCalls)
			}
			if want := wantAsset(t, p, e, "x64", tunaMirror); *asset != want {
				t.Errorf("Resolve(%q) = %+v\nwant %+v", name, *asset, want)
			}
		}
	})

	t.Run("zulu 同名多包: 取回每个候选的详情再选", func(t *testing.T) {
		zulu := profileOf("zulu")
		want := entryByName(fixtureEntries(t, zulu, "x64"))["17.0.18+8"]
		listOnly := entryByName(fixtureListEntries(t, zulu, "x64"))["17.0.18+8"]
		if want == nil || want.Filename == listOnly.Filename {
			t.Fatalf("夹具里 zulu 的 17.0.18+8 应有两条件选且不带详情时选不到带校验和的那条: %s / %v", want.Filename, listOnly)
		}
		if n := len(candidates(fixtureAccepted(t, zulu, "x64"), zulu, "17.0.18+8")); n != 2 {
			t.Fatalf("zulu 17.0.18+8 的候选 = %d 条, want 2", n)
		}
		za := newAdapter(net, zulu)
		za.Configure("x64", "")
		before := net.countOf("/disco/v3.0/ids/")
		asset, err := za.Resolve(app.VersionSpec{Version: "17.0.18+8"})
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if got := net.countOf("/disco/v3.0/ids/") - before; got != 2 {
			t.Errorf("同名多包应给每个候选各调一次 /ids (共 2 次), 实际 %d 次", got)
		}
		if wantAsset0 := wantAsset(t, zulu, want, "x64", ""); *asset != wantAsset0 {
			t.Errorf("Resolve(17.0.18+8) = %+v\nwant %+v (选中的应是带内联校验和的那条, 与离线对拍一致)", *asset, wantAsset0)
		}
	})

	t.Run("graalvm 同名多包: profile 的偏好先于内联校验和", func(t *testing.T) {
		// 25.0.4 在 archive (download.oracle.com, 只有 .sha256 旁路) 与 gds (有内联校验和) 各挂一份,
		// 取 archive——与 legacy 的直链一致。夹具只给其中一个候选录了详情, 另一个由这里补上。
		const name = "25.0.4"
		g := profileOf("graalvm")
		cands := candidates(fixtureAccepted(t, g, "x64"), g, name)
		if len(cands) != 2 {
			t.Fatalf("夹具里 graalvm 的 %s 应有两条候选, 实际 %d 条", name, len(cands))
		}
		details := loadIDs(t, "x64")
		var archiveURL string
		for i := range cands {
			d, recorded := details[cands[i].ID]
			if !recorded {
				// 没录详情的是另一个托管方: 录了的是 archive 它就是 gds, 反之亦然。
				if strings.HasPrefix(d.DirectDownloadURI, "https://download.oracle.com/") {
					d = Detail{Filename: cands[i].Filename, DirectDownloadURI: "https://gds.oracle.com/graalvm/25/archive/" + cands[i].Filename, Checksum: sumA, ChecksumType: "sha256"}
				} else {
					// archive 托管的只有 Oracle 的 .sha256 旁路 (裸 hex)。
					u := "https://download.oracle.com/graalvm/25/archive/" + cands[i].Filename
					d = Detail{Filename: cands[i].Filename, DirectDownloadURI: u, ChecksumURI: u + ".sha256"}
					net.addSidecar(d.ChecksumURI, sumB)
				}
				net.addDetail(cands[i].ID, d)
			}
			if strings.HasPrefix(d.DirectDownloadURI, "https://download.oracle.com/") {
				archiveURL = d.DirectDownloadURI
			}
		}
		ga := newAdapter(net, g)
		ga.Configure("x64", "")
		before := net.countOf("/disco/v3.0/ids/")
		asset, err := ga.Resolve(app.VersionSpec{Version: name})
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		if got := net.countOf("/disco/v3.0/ids/") - before; got != 2 {
			t.Errorf("同名多包应给每个候选各调一次 /ids (共 2 次), 实际 %d 次", got)
		}
		if archiveURL == "" || asset.ZipURL != archiveURL {
			t.Errorf("应取 archive 托管的那条 (%s), 实际 %s", archiveURL, asset.ZipURL)
		}
	})

	t.Run("找不到", func(t *testing.T) {
		top := latest(entries, 21).Name
		cases := []struct{ input, want string }{
			{"21.99.1+1", fmt.Sprintf("没有找到 temurin 的 21.99.1+1 版本 (最新是 %s, 用 jvm install temurin@21 装最新)", top)},
			{"99.0.1+1", "没有找到 temurin 的 99.0.1+1 版本"}, // 该大版本没有包: 只留前半句
			{"99", "没有找到 temurin 的 99 版本"},
			{"abc", "无效的版本号: abc (请输入大版本号, 例如 21、17、11)"},
		}
		for _, c := range cases {
			if _, err := a.Resolve(app.VersionSpec{Version: c.input}); err == nil || err.Error() != c.want {
				t.Errorf("Resolve(%q) 的错误 = %v, want %q", c.input, err, c.want)
			}
		}
	})
	net.assertRouted(t)
}

// TestAdapterResolveMatchesRuleLayer 让适配器经假 HTTP 把夹具里录了详情的每个版本名都 Resolve 一遍
// (纯大版本号的名字除外: 两边对它都是"该大版本最新"), 与规则层的期望逐字段相等; 纯大版本号的路径
// 与按名字解析给出同一个包。
func TestAdapterResolveMatchesRuleLayer(t *testing.T) {
	net := newFakeNet(t)
	total, noSum := 0, 0
	for _, arch := range parityArches {
		details := loadIDs(t, arch)
		for _, p := range profiles {
			t.Run(arch+"/"+p.Name, func(t *testing.T) {
				entries := fixtureEntries(t, p, arch)
				if len(entries) == 0 {
					return // 该架构下没有包 (aarch64 的五家)
				}
				a := newAdapter(net, p)
				a.Configure(arch, tunaMirror)
				accepted := fixtureAccepted(t, p, arch)
				checked, skipped := 0, 0
				for i := range entries {
					e := &entries[i]
					if isPureMajor(e.Name) {
						continue // 两边对纯大版本号都是"该大版本最新", 按名字装不到首发包
					}
					if !allRecorded(details, candidates(accepted, p, e.Name)) {
						skipped++
						continue // 夹具没录这个包 (或它的同名候选) 的详情
					}
					asset, err := a.Resolve(app.VersionSpec{Version: e.Name})
					if _, _, _, _, cerr := resolveChecksum(p, e, e.Detail, arch, offlineChecksumDeps(e)); errors.Is(cerr, errNoChecksum) {
						// 离线拿不到 (kona 的 17.0.4: 索引没有, .md5 是整个 JDK): 运行时是来源异常, 这个版本装不了。
						if err == nil || !errors.Is(err, errChecksumSource) || !strings.Contains(err.Error(), "旁路文件内容异常") {
							t.Errorf("Resolve(%q) = %+v (%v), want 来源异常 (旁路文件内容异常)", e.Name, asset, err)
						}
						continue
					}
					if err != nil {
						t.Errorf("Resolve(%q): %v", e.Name, err)
						continue
					}
					want := wantAsset(t, p, e, arch, tunaMirror)
					if *asset != want {
						t.Errorf("Resolve(%q) = %+v\nwant %+v", e.Name, *asset, want)
					}
					if asset.Checksum == "" {
						noSum++
					}
					checked++
				}
				for _, rel := range majors(entries) {
					top := latest(entries, rel.Major)
					if !allRecorded(details, candidates(accepted, p, top.Name)) {
						continue
					}
					byName, err1 := a.Resolve(app.VersionSpec{Version: top.Name})
					byMajor, err2 := a.Resolve(app.VersionSpec{Version: strconv.Itoa(rel.Major)})
					if err1 != nil || err2 != nil || *byName != *byMajor {
						t.Errorf("大版本 %d: 按名字 %+v (%v) 与按大版本号 %+v (%v) 不是同一个包", rel.Major, byName, err1, byMajor, err2)
					}
				}
				if checked == 0 {
					t.Fatalf("%s/%s: 一个版本名都没核对到", arch, p.Name)
				}
				t.Logf("%s/%s: 核对 %d 个版本名, 跳过 %d 个 (候选的详情没录全)", arch, p.Name, checked, skipped)
				total += checked
			})
		}
	}
	t.Logf("经假 HTTP 核对了 %d 个版本名, 其中没有校验和的 %d 个", total, noSum)
	net.assertRouted(t)
}

// TestAdapterResolveMatchesLegacy 拿 legacy 的标准答案当第二份期望 (AC5 的镜像直链在内):
//   - temurin: 凡是标准答案里带 mirror_url 的包 (各大版本最新与回环解析), 适配器给出的镜像直链逐字相等;
//   - 各发行版每个大版本最新的包: 适配器 Resolve(<大版本>) 的文件名与"新结果"一致; legacy 的最新与
//     新结果同名时, 文件名 (microsoft 按 aka.ms 标签归一) 与算法相同的校验和都必须相等。
func TestAdapterResolveMatchesLegacy(t *testing.T) {
	net := newFakeNet(t)
	mirrorChecked, fileChecked, sumChecked := 0, 0, 0
	for _, arch := range parityArches {
		for _, p := range profiles {
			of := loadOracle(t, arch, p.Name)
			a := newAdapter(net, p)
			a.Configure(arch, tunaMirror)
			entries := fixtureEntries(t, p, arch)

			if p.Name == "temurin" {
				want := map[string]string{}
				for _, om := range of.Majors {
					if om.Latest.MirrorURL != "" {
						want[om.Latest.Name] = om.Latest.MirrorURL
					}
				}
				for _, rec := range of.Roundtrip {
					if rec.Asset != nil && rec.Asset.MirrorURL != "" {
						want[rec.Asset.Name] = rec.Asset.MirrorURL
					}
				}
				if arch == "x64" && len(want) < 25 {
					t.Fatalf("%s: 标准答案里带 mirror_url 的 temurin 包只有 %d 个, 标准答案是不是变了", arch, len(want))
				}
				for name, mirror := range want {
					asset, err := a.Resolve(app.VersionSpec{Version: name})
					if err != nil || asset.MirrorURL != mirror {
						t.Errorf("%s: Resolve(%q) 的镜像直链 = %q (%v), legacy 给的是 %q", arch, name, asset.MirrorURL, err, mirror)
						continue
					}
					mirrorChecked++
				}
			}

			details, accepted := loadIDs(t, arch), fixtureAccepted(t, p, arch)
			for _, major := range oracleMajors(of) {
				om := of.Majors[strconv.Itoa(major)]
				if om.Latest.Name == "" {
					continue // legacy 自己解析不出 (ARM64 下五家的守卫)
				}
				top := latest(entries, major)
				if top == nil || !allRecorded(details, candidates(accepted, p, top.Name)) {
					continue // 同名多包的详情没录全, 经夹具核对不了 (上面按名字的那一轮已覆盖)
				}
				asset, err := a.Resolve(app.VersionSpec{Version: strconv.Itoa(major)})
				if err != nil {
					t.Errorf("%s/%s: Resolve(%d): %v", arch, p.Name, major, err)
					continue
				}
				// 直链取详情里的原样 (gds 托管的 graalvm 直链以 /content 结尾, 不以文件名结尾)。
				if asset.ZipURL != top.Detail.DirectDownloadURI {
					t.Errorf("%s/%s: Resolve(%d) 的直链 = %s, 新结果的最新是 %s", arch, p.Name, major, asset.ZipURL, top.Detail.DirectDownloadURI)
					continue
				}
				fileChecked++
				if om.Latest.Name != asset.ReleaseName {
					continue // legacy 的最新与新结果不同名 (白名单内的 liberica / graalvm): 留给 TestParityOffline
				}
				if legacyFile(om.Latest.File) != normalizeFile(p.Name, fileOf(asset.ZipURL)) {
					t.Errorf("%s/%s: 大版本 %d 的文件: 新 %s, legacy %s", arch, p.Name, major, fileOf(asset.ZipURL), om.Latest.File)
				}
				if om.Latest.Checksum != "" && asset.Checksum != "" && normalizeAlgo(om.Latest.Algo) == normalizeAlgo(asset.ChecksumAlgo) {
					if om.Latest.Checksum != asset.Checksum {
						t.Errorf("%s/%s: 大版本 %d 的校验和: 新 %s, legacy %s", arch, p.Name, major, asset.Checksum, om.Latest.Checksum)
					}
					sumChecked++
				}
			}
		}
	}
	// 三个计数说明对拍真的比过 (不是条件没命中)。2026-12-05 的标准答案上实测: 镜像 34、文件 66、校验和 46。
	if mirrorChecked < 30 || fileChecked < 55 || sumChecked < 40 {
		t.Errorf("对拍的样本偏少: 镜像 %d、文件 %d、校验和 %d", mirrorChecked, fileChecked, sumChecked)
	}
	t.Logf("与 legacy 标准答案对拍: 镜像直链 %d 个, 文件名 %d 个, 校验和 %d 个", mirrorChecked, fileChecked, sumChecked)
	net.assertRouted(t)
}

// TestAdapterMirrorAndSize 覆盖 AC5: temurin 的镜像直链按 {mirror}/{大版本}/jdk/{arch}/windows/{filename}
// 拼 (与 legacy 的 MirrorDownloadURL 逐字一致的情形在 TestAdapterResolveMatchesLegacy 里); mirror 是
// "none" (大小写不敏感、去首尾空白) 或没配时不走镜像; 没有镜像规则的发行版恒为空。Asset.Size 取自
// 列表项, 负数 (foojay 的 -1) 归一为 0。
func TestAdapterMirrorAndSize(t *testing.T) {
	net := newFakeNet(t)
	p := profileOf("temurin")
	top := latest(fixtureEntries(t, p, "x64"), 21)
	want := fmt.Sprintf("%s/21/jdk/x64/windows/%s", tunaMirror, top.Filename)
	cases := []struct {
		name   string
		mirror string
		want   string
	}{
		{"配了镜像", tunaMirror, want},
		{"none", "none", ""},
		{"NONE (大小写不敏感)", "NONE", ""},
		{" 首尾空白 + none ", " none ", ""},
		{"空串 (未设置)", "", ""},
	}
	for _, c := range cases {
		a := newAdapter(net, p)
		a.Configure("x64", c.mirror)
		asset, err := a.Resolve(app.VersionSpec{Version: "21"})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if asset.MirrorURL != c.want {
			t.Errorf("%s: MirrorURL = %q, want %q", c.name, asset.MirrorURL, c.want)
		}
	}
	// 从没 Configure 过: 不走镜像。
	if asset, err := newAdapter(net, p).Resolve(app.VersionSpec{Version: "21"}); err != nil || asset.MirrorURL != "" {
		t.Errorf("没 Configure 过时不应走镜像, 实际 %q (%v)", asset.MirrorURL, err)
	}
	// 没有镜像规则的发行版恒为空 (temurin-ea 也不走: 清华不同步 EA)。
	for _, distro := range []string{"temurin-ea", "zulu", "microsoft", "dragonwell"} {
		q := profileOf(distro)
		a := newAdapter(net, q)
		a.Configure("x64", tunaMirror)
		es := fixtureEntries(t, q, "x64")
		name := latest(es, majors(es)[0].Major).Name
		asset, err := a.Resolve(app.VersionSpec{Version: name})
		if err != nil || asset.MirrorURL != "" {
			t.Errorf("%s 不该有镜像直链, 实际 %q (%v)", distro, asset.MirrorURL, err)
		}
	}

	// Size: 取列表项; 负数归零。直接走 choose (候选 → 取详情 → 组装), 详情用例自己补。
	zulu := profileOf("zulu")
	for _, c := range []struct {
		size int64
		want int64
	}{{-1, 0}, {-5, 0}, {0, 0}, {205447663, 205447663}} {
		e := mkEntry("17.0.18+8", "zulu17.64.15-ca-jdk17.0.18-win_x64.zip", 17)
		e.Size = c.size
		net.addDetail(e.ID, Detail{Filename: e.Filename, DirectDownloadURI: "https://cdn.azul.com/zulu/bin/" + e.Filename, Checksum: sumA, ChecksumType: "sha256"})
		asset, err := newAdapter(net, zulu).choose([]entry{e})
		if err != nil || asset.Size != c.want {
			t.Errorf("Size %d → %d (%v), want %d", c.size, asset.Size, err, c.want)
		}
	}
	net.assertRouted(t)
}

// wantZuluNoChecksum 是 2026-12-05 的夹具上 zulu 在 x64 下没有任何校验和的 17 个版本名 (父任务 design
// 的 Q3: 不补 Azul Metadata API, 警告并继续)。重录夹具后上游若补上了校验和, 这张表要跟着更新。
var wantZuluNoChecksum = []string{
	"10", "12", "13", "14", "6.0.49", "6.0.53", "7.0.51", "7.0.65", "7.0.76", "7.0.80", "7.0.85",
	"8.0.40", "8.0.60", "9.0.0", "9.0.1", "9.0.4", "9.0.7",
}

// TestAdapterNoChecksum 覆盖 AC4 的"警告并继续": profile 容忍的发行版 (corretto、zulu) 拿不到校验和时
// Checksum 留空照常返回, 适配器不打印 (提示由 internal/jdk 在校验那一步打); 其余发行版拿不到就报错。
func TestAdapterNoChecksum(t *testing.T) {
	net := newFakeNet(t)
	out := captureOutput(t, func() {
		// zulu x64: 完全没有校验和的恰好是那 17 个版本名; 其中名字不是纯大版本号的逐个经 Resolve 验证。
		zulu := profileOf("zulu")
		entries := fixtureEntries(t, zulu, "x64")
		a := newAdapter(net, zulu)
		a.Configure("x64", "")
		var missing []string
		for _, e := range entries {
			if _, _, _, miss, _ := resolveChecksum(zulu, &e, e.Detail, "x64", offlineChecksumDeps(&e)); miss {
				missing = append(missing, e.Name)
			}
		}
		slices.Sort(missing)
		if !slices.Equal(missing, wantZuluNoChecksum) {
			t.Errorf("zulu x64 没有校验和的版本名 = %v, want %v", missing, wantZuluNoChecksum)
		}
		checked := 0
		for _, name := range missing {
			if isPureMajor(name) {
				continue // 两边对纯大版本号都是"该大版本最新", 按名字装不到首发包
			}
			asset, err := a.Resolve(app.VersionSpec{Version: name})
			if err != nil || asset.Checksum != "" || asset.ChecksumAlgo != "" {
				t.Errorf("Resolve(%q) 应没有校验和照常返回, 实际 %+v (%v)", name, asset, err)
			}
			checked++
		}
		if checked != 13 {
			t.Errorf("经 Resolve 核对了 %d 个没有校验和的 zulu 版本, want 13 (17 个里去掉 4 个纯大版本号)", checked)
		}

		// corretto: 官方索引只收每个大版本的最新 patch。最新命中 (sha256), 历史版本落空, 留空照常返回。
		corretto := profileOf("corretto")
		centries := fixtureEntries(t, corretto, "x64")
		a = newAdapter(net, corretto)
		a.Configure("x64", "")
		a.fetchCorrettoIndex = func() (*checksum.CorrettoIndex, error) {
			return checksum.ParseCorrettoIndex([]byte(correttoIndexSample))
		}
		if asset, err := a.Resolve(app.VersionSpec{Version: "21"}); err != nil || asset.Checksum != sumC || asset.ChecksumAlgo != "sha256" {
			t.Errorf("corretto 最新版应从官方索引拿到校验和, 实际 %+v (%v)", asset, err)
		}
		vers := versions(centries, 21)
		hist := vers[len(vers)-1]
		net.addDetail(hist.ID, Detail{Filename: hist.Filename, DirectDownloadURI: "https://corretto.aws/tools/releases/java21/latest/" + hist.Filename})
		asset, err := a.Resolve(app.VersionSpec{Version: hist.Name})
		if err != nil || asset.Checksum != "" || asset.ChecksumAlgo != "" || asset.ReleaseName != hist.Name {
			t.Errorf("corretto 历史版本 %s 应没有校验和照常返回, 实际 %+v (%v)", hist.Name, asset, err)
		}
		// 其余发行版拿不到校验和就报错: microsoft 的旁路取不到 (404)。
		microsoft := profileOf("microsoft")
		net.setFault(only("aka.ms", respond(http.StatusNotFound, "")))
		ma := newAdapter(net, microsoft)
		ma.Configure("x64", "")
		_, err = ma.Resolve(app.VersionSpec{Version: "21"})
		if err == nil || !errors.Is(err, errNoChecksum) || !strings.Contains(err.Error(), "拿不到 microsoft ") || !strings.Contains(err.Error(), "取不到") {
			t.Errorf("microsoft 的旁路取不到时应报错并列出试过的来源, 实际: %v", err)
		}
		net.setFault(nil)
	})
	if out != "" {
		t.Errorf("适配器不该打印任何东西 (没有校验和的提示由 internal/jdk 打), 实际输出:\n%s", out)
	}
	net.assertRouted(t)
}

// correttoIndexSample 是 Corretto 官方索引 (indexmap_with_checksum.json) 的最小样本, 条目是 2026-12-05 的
// 实测值 (与 internal/checksum 的表测同一份): 每个大版本只收最新的 patch。
const correttoIndexSample = `{"windows": {"x64": {"jdk": {
  "21": {"zip": {"checksum": "md5-21", "checksum_sha256": "e91d8d38fe7af1e13ddde5c65d6c0cdd62d68fe091e9003464f5b45c422fb683", "resource": "/downloads/resources/21.0.13.1.2/amazon-corretto-21.0.13.1.2-windows-x64-jdk.zip"}},
  "17": {"zip": {"checksum": "md5-17", "checksum_sha256": "2c8f079d861a42574718085186dccd0a15376dd6922f6abd395b4be436d780c2", "resource": "/downloads/resources/17.0.21.1.2/amazon-corretto-17.0.21.1.2-windows-x64-jdk.zip"}}
}}}}`

// correttoIndexBadSample 同上, 但 jdk 21 的条目是坏的 (checksum_sha256 不是 64 位十六进制)。
const correttoIndexBadSample = `{"windows": {"x64": {"jdk": {
  "21": {"zip": {"checksum": "md5-21", "checksum_sha256": "not-hex", "resource": "/downloads/resources/21.0.13.1.2/amazon-corretto-21.0.13.1.2-windows-x64-jdk.zip"}},
  "17": {"zip": {"checksum": "md5-17", "checksum_sha256": "2c8f079d861a42574718085186dccd0a15376dd6922f6abd395b4be436d780c2", "resource": "/downloads/resources/17.0.21.1.2/amazon-corretto-17.0.21.1.2-windows-x64-jdk.zip"}}
}}}}`

// konaIndexSample 镜像 kona-v1.json 的真实结构, 条目是 2026-11-12 的实测原文 (与 internal/checksum 的
// 表测同一份)。索引滞后一两个季度, 夹具里的最新版 (21.0.13.1) 不在里面。
const konaIndexSample = `{
  "21": [{"version": "21.0.11", "files": [
    {"os": "windows", "filename": "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip", "checksum": "ca272ae1c7361c6a996264bc7c1c1080a719c8c062662fc6bd45c50cb4044309"}
  ]}],
  "8": [{"version": "8.0.26", "files": [
    {"os": "windows", "filename": "TencentKona8.0.26.b1_jdk_windows-x86_64_8u492_signed.zip", "checksum": "37d3a7bee43435ebe034a7d38813c35fd38f64979aa82f5c053872d9beb056dd"}
  ]}]
}`

// TestAdapterChecksumIndex 覆盖官方索引经适配器的那条路: 索引按实例只取一次 (取到后记住); 取失败
// 不记住, 来源链按"取不到"落空到下一节 (kona: 下一节命中就照常安装; corretto 没有下一节, 容忍也不适用,
// 报错); 索引条目坏了只拒那一个版本。
func TestAdapterChecksumIndex(t *testing.T) {
	net := newFakeNet(t)
	kona := profileOf("kona")
	entries := entryByName(fixtureEntries(t, kona, "x64"))
	if entries["21.0.11"] == nil || entries["21.0.11"].Filename != "TencentKona-21.0.11.b1_jdk_windows-x86_64_signed.zip" {
		t.Fatalf("夹具里没有 kona 21.0.11, 没法核对官方索引命中")
	}
	a := newAdapter(net, kona)
	a.Configure("x64", "")
	fetches := 0
	a.fetchKonaIndex = func() (*checksum.KonaIndex, error) {
		fetches++
		return checksum.ParseKonaIndex([]byte(konaIndexSample))
	}
	for i := 0; i < 2; i++ {
		asset, err := a.Resolve(app.VersionSpec{Version: "21.0.11"})
		if err != nil || asset.Checksum != sumA || asset.ChecksumAlgo != "sha256" {
			t.Errorf("kona 21.0.11 应从官方索引拿到 sha256, 实际 %+v (%v)", asset, err)
		}
	}
	if net.countOf(entries["21.0.11"].Detail.ChecksumURI) != 0 {
		t.Errorf("索引命中后不该再去取 .md5 旁路")
	}
	// 不在索引里的版本 (夹具里的最新 21.0.13.1): 走 release 的 .md5 旁路, 与离线求值一致。
	latestKona := latest(fixtureEntries(t, kona, "x64"), 21)
	asset, err := a.Resolve(app.VersionSpec{Version: "21"})
	if err != nil || *asset != wantAsset(t, kona, latestKona, "x64", "") {
		t.Errorf("kona 21 线最新应走 .md5 旁路, 实际 %+v (%v)", asset, err)
	}
	if fetches != 1 {
		t.Errorf("官方索引应只取一次, 实际 %d 次", fetches)
	}

	// 索引取不到 (网络): 落空到下一节 (.md5 旁路), 这次仍然装得上; 取失败不记住, 下一次重试。
	b := newAdapter(net, kona)
	b.Configure("x64", "")
	calls := 0
	b.fetchKonaIndex = func() (*checksum.KonaIndex, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("%w: 获取索引失败: HTTP 503", checksum.ErrUnavailable)
		}
		return checksum.ParseKonaIndex([]byte(konaIndexSample))
	}
	// wantAsset 的离线求值里索引一律未命中、取的是夹具录下的 .md5 原文, 与这里"索引取不到"是同一条路。
	wantMD5 := wantAsset(t, kona, entries["21.0.11"], "x64", "")
	if asset, err := b.Resolve(app.VersionSpec{Version: "21.0.11"}); err != nil || asset.ChecksumAlgo != "md5" || asset.Checksum != wantMD5.Checksum {
		t.Errorf("索引取不到时应落到 .md5 旁路, 实际 %+v (%v), want 校验和 %s", asset, err, wantMD5.Checksum)
	}
	if asset, err := b.Resolve(app.VersionSpec{Version: "21.0.11"}); err != nil || asset.Checksum != sumA {
		t.Errorf("索引取失败不该记住: 第二次应重新取并命中, 实际 %+v (%v)", asset, err)
	}
	if calls != 2 {
		t.Errorf("索引取了一次失败、一次成功, 实际取了 %d 次", calls)
	}

	// 索引条目坏了: 只拒这一个版本。
	corretto := profileOf("corretto")
	c := newAdapter(net, corretto)
	c.Configure("x64", "")
	c.fetchCorrettoIndex = func() (*checksum.CorrettoIndex, error) {
		return checksum.ParseCorrettoIndex([]byte(correttoIndexBadSample))
	}
	if _, err := c.Resolve(app.VersionSpec{Version: "21"}); err == nil || !errors.Is(err, errChecksumSource) || !strings.Contains(err.Error(), "Corretto 官方索引") {
		t.Errorf("索引条目坏了应立即报错 (不降级成无校验安装), 实际: %v", err)
	}
	if asset, err := c.Resolve(app.VersionSpec{Version: "17"}); err != nil || asset.Checksum != "2c8f079d861a42574718085186dccd0a15376dd6922f6abd395b4be436d780c2" {
		t.Errorf("别的版本的索引条目是好的, 应照常拿到校验和, 实际 %+v (%v)", asset, err)
	}
	// 索引本身解析不了 (来源异常): 同样立即报错。
	d := newAdapter(net, corretto)
	d.Configure("x64", "")
	d.fetchCorrettoIndex = func() (*checksum.CorrettoIndex, error) {
		return checksum.ParseCorrettoIndex([]byte("<html>not json</html>"))
	}
	if _, err := d.Resolve(app.VersionSpec{Version: "17"}); err == nil || !errors.Is(err, errChecksumSource) {
		t.Errorf("索引不是预期的结构应立即报错, 实际: %v", err)
	}
	// 索引取不到 (网络): 容忍不适用。corretto 声明了 TolerateMissingChecksum, 但那只对"索引里确实没有"
	// 生效; 索引取不到时报错, 不降级成无校验安装 (legacy 在这里也是报错的)。取失败不记住, 下一次重试。
	e := newAdapter(net, corretto)
	e.Configure("x64", "")
	ecalls := 0
	e.fetchCorrettoIndex = func() (*checksum.CorrettoIndex, error) {
		ecalls++
		if ecalls == 1 {
			return nil, fmt.Errorf("%w: 获取索引失败: HTTP 503", checksum.ErrUnavailable)
		}
		return checksum.ParseCorrettoIndex([]byte(correttoIndexSample))
	}
	if asset, err := e.Resolve(app.VersionSpec{Version: "21"}); err == nil || !errors.Is(err, errNoChecksum) ||
		!strings.Contains(err.Error(), "取不到") || !strings.Contains(err.Error(), "不能当作「没有校验和」放行") || asset != nil {
		t.Errorf("索引取不到时不应降级成无校验安装, 实际 %+v (%v)", asset, err)
	}
	if asset, err := e.Resolve(app.VersionSpec{Version: "21"}); err != nil || asset.Checksum != sumC {
		t.Errorf("索引取失败不该记住: 第二次应重新取并命中, 实际 %+v (%v)", asset, err)
	}
	if ecalls != 2 {
		t.Errorf("索引取了一次失败、一次成功, 实际取了 %d 次", ecalls)
	}
	net.assertRouted(t)
}

// TestAdapterResolveLoose 覆盖 Resolve 的宽松写法 (AC3): 精确匹配落空后按 profile 的声明再试一次, 与
// legacy 接受过的输入一致——temurin / temurin-ea 的 jdk- 前缀别名, semeru 省略 _openj9- 尾巴的短形
// (唯一命中才接受)。返回的 Asset 与按规则层名字解析出的逐字段相等: 装出来的目录名始终是规则层的名字。
// 没有声明的发行版不受影响。
func TestAdapterResolveLoose(t *testing.T) {
	net := newFakeNet(t)
	const tail = "_openj9-"

	// 声明本身: 只有 temurin / temurin-ea (别名前缀) 与 semeru (短形尾巴) 有。
	for _, p := range profiles {
		var want *looseSpec
		switch p.Name {
		case "temurin", "temurin-ea":
			want = &looseSpec{AliasPrefix: "jdk-"}
		case "semeru":
			want = &looseSpec{ShortTail: tail}
		}
		switch {
		case (want == nil) != (p.Loose == nil):
			t.Errorf("%s 的宽松写法声明 = %v, want %v", p.Name, p.Loose, want)
		case want != nil && *p.Loose != *want:
			t.Errorf("%s 的宽松写法声明 = %+v, want %+v", p.Name, *p.Loose, *want)
		}
	}

	// temurin: jdk-<版本名> 与 <版本名> 是同一个包 (Asset 逐字段相等, ReleaseName 不带前缀)。
	temurin := profileOf("temurin")
	tEntries := fixtureEntries(t, temurin, "x64")
	const name = "21.0.13+9"
	e := entryByName(tEntries)[name]
	if e == nil {
		t.Fatalf("夹具里没有 temurin 的 %s", name)
	}
	a := newAdapter(net, temurin)
	a.Configure("x64", tunaMirror)
	before := net.countOf("/disco/v3.0/ids/")
	asset, err := a.Resolve(app.VersionSpec{Version: "jdk-" + name})
	if err != nil {
		t.Fatalf("Resolve(jdk-%s): %v", name, err)
	}
	if want := wantAsset(t, temurin, e, "x64", tunaMirror); *asset != want || asset.ReleaseName != name {
		t.Errorf("Resolve(jdk-%s) = %+v\nwant %+v (规则层的名字 %s)", name, *asset, want, name)
	}
	if got := net.countOf("/disco/v3.0/ids/") - before; got != len(candidates(fixtureAccepted(t, temurin, "x64"), temurin, name)) {
		t.Errorf("别名应与精确名字取同一批候选的详情, 实际调了 %d 次 /ids", got)
	}
	// 8 线的名字本来就带 jdk 前缀: 精确匹配直接命中, 不走别名。
	if asset, err := a.Resolve(app.VersionSpec{Version: "jdk8u514-b01"}); err != nil || asset.ReleaseName != "jdk8u514-b01" {
		t.Errorf("Resolve(jdk8u514-b01) = %+v (%v), want ReleaseName jdk8u514-b01", asset, err)
	}
	// 别名对不上: 回到"没有找到", 附安装提示 (输入原样出现在错误里)。
	top := latest(tEntries, 21).Name
	_, err = a.Resolve(app.VersionSpec{Version: "jdk-21.99.1+1"})
	if want := fmt.Sprintf("没有找到 temurin 的 jdk-21.99.1+1 版本 (最新是 %s, 用 jvm install temurin@21 装最新)", top); err == nil || err.Error() != want {
		t.Errorf("Resolve(jdk-21.99.1+1) = %v, want %q", err, want)
	}

	// temurin-ea: legacy 的 EA 同样接受 jdk- 前缀 (jdk-28+14-ea-beta)。
	ea := profileOf("temurin-ea")
	eaTop := latest(fixtureEntries(t, ea, "x64"), 28)
	eaA := newAdapter(net, ea)
	eaA.Configure("x64", "")
	asset, err = eaA.Resolve(app.VersionSpec{Version: "jdk-" + eaTop.Name})
	if err != nil {
		t.Fatalf("Resolve(jdk-%s): %v", eaTop.Name, err)
	}
	if want := wantAsset(t, ea, eaTop, "x64", ""); *asset != want || asset.ReleaseName != eaTop.Name {
		t.Errorf("Resolve(jdk-%s) = %+v\nwant %+v (规则层的名字 %s)", eaTop.Name, *asset, want, eaTop.Name)
	}

	// semeru: 短形 21.0.5+11 唯一对应 21.0.5+11_openj9-0.48.0。夹具里每个短形唯一命中的名字都核对一遍
	// (同一个 zip 挂在两个 tag 下的 8u352-b08 也算唯一: 两条候选同名)。
	semeru := profileOf("semeru")
	sEntries := fixtureEntries(t, semeru, "x64")
	sByName := entryByName(sEntries)
	sAccepted, sDetails := fixtureAccepted(t, semeru, "x64"), loadIDs(t, "x64")
	var unique []string
	for _, e := range sEntries {
		if !strings.Contains(e.Name, tail) {
			continue
		}
		short, _, _ := strings.Cut(e.Name, tail)
		n := 0
		for _, o := range sEntries {
			if strings.HasPrefix(o.Name, short+tail) {
				n++
			}
		}
		if n == 1 && allRecorded(sDetails, candidates(sAccepted, semeru, e.Name)) {
			unique = append(unique, e.Name)
		}
	}
	slices.Sort(unique)
	if len(unique) < 20 {
		t.Fatalf("夹具里短形唯一命中的 semeru 版本名只有 %d 个, 少于 20: 夹具变了, 请重新评估这条用例", len(unique))
	}
	sA := newAdapter(net, semeru)
	sA.Configure("x64", "")
	for _, full := range unique {
		short, _, _ := strings.Cut(full, tail)
		asset, err := sA.Resolve(app.VersionSpec{Version: short})
		if err != nil {
			t.Errorf("Resolve(%q): %v", short, err)
			continue
		}
		if want := wantAsset(t, semeru, sByName[full], "x64", ""); *asset != want || asset.ReleaseName != full {
			t.Errorf("Resolve(%q) = %+v\nwant %+v (规则层的名字 %s)", short, *asset, want, full)
		}
	}
	t.Logf("semeru 短形唯一命中: 核对了 %d 个版本名", len(unique))

	// 多个命中: 报错并列出候选 (新的在前), 不替用户挑, 也不取详情。夹具里没有这种形态, 用一份合成的
	// 小列表 (同一个 21.0.5+11 配两个 OpenJ9 版本)。
	synthetic := mustJSON(discoResponse{Result: mustJSON([]Package{
		mkPkg("s1", "ibm-semeru-open-jdk_x64_windows_21.0.5_11_openj9-0.46.0.zip", "21.0.5+11", 21, "lts"),
		mkPkg("s2", "ibm-semeru-open-jdk_x64_windows_21.0.5_11_openj9-0.48.0.zip", "21.0.5+11", 21, "lts"),
	})})
	net.setFault(only(listKey(semeru, "x64", ""), respond(http.StatusOK, string(synthetic))))
	m := newAdapter(net, semeru)
	m.Configure("x64", "")
	before = net.countOf("/disco/v3.0/ids/")
	_, err = m.Resolve(app.VersionSpec{Version: "21.0.5+11"})
	if want := `"21.0.5+11" 匹配到多个 semeru 版本 (21.0.5+11_openj9-0.48.0, 21.0.5+11_openj9-0.46.0), 请输入完整版本号`; err == nil || err.Error() != want {
		t.Errorf("多个命中的错误 = %v, want %q", err, want)
	}
	// 零个命中: 回到"没有找到", 附安装提示。
	_, err = m.Resolve(app.VersionSpec{Version: "21.0.6+11"})
	if want := "没有找到 semeru 的 21.0.6+11 版本 (最新是 21.0.5+11_openj9-0.48.0, 用 jvm install semeru@21 装最新)"; err == nil || err.Error() != want {
		t.Errorf("零个命中的错误 = %v, want %q", err, want)
	}
	if got := net.countOf("/disco/v3.0/ids/") - before; got != 0 {
		t.Errorf("没有唯一命中时不应取详情, 实际调了 %d 次 /ids", got)
	}
	net.setFault(nil)

	// 没有声明的发行版不受影响: 带 jdk- 前缀、非点分数字前缀的截短形式, 都仍是"没有找到", 附安装提示。
	for _, p := range profiles {
		if p.Loose != nil {
			continue
		}
		x := newAdapter(net, p)
		x.Configure("x64", "")
		es := fixtureEntries(t, p, "x64")
		if len(es) == 0 {
			continue
		}
		by := entryByName(es)
		checked := 0
		for _, e := range es {
			if isPureMajor(e.Name) {
				continue
			}
			top := latest(es, e.Major)
			inputs := []string{"jdk-" + e.Name}
			if i := strings.IndexAny(e.Name, "+-_"); i > 0 {
				trunc := e.Name[:i]
				if !app.IsPureMajor(trunc) && !app.IsDottedPrefix(trunc) {
					inputs = append(inputs, trunc)
				}
			}
			for _, input := range inputs {
				if by[input] != nil {
					continue // 截短之后正好是另一个真实的版本名: 那本来就该精确命中
				}
				_, err := x.Resolve(app.VersionSpec{Version: input})
				want := fmt.Sprintf("没有找到 %s 的 %s 版本 (最新是 %s, 用 jvm install %s@%d 装最新)", p.Name, input, top.Name, p.Name, e.Major)
				if renamed, ok := app.LegacyReleaseName(p.Name, input); ok {
					// 截短之后正好是切换之前的老写法 (dragonwell 11 线的四段、kona 的 8.0.11): 报错改为提示新写法,
					// 见 TestResolveLegacyNameHint。
					want = fmt.Sprintf("没有找到 %s 的 %s 版本: 版本名的写法已改为 %s, 请用 jvm install %s@%s", p.Name, input, renamed, p.Name, renamed)
				}
				if err == nil || err.Error() != want {
					t.Errorf("%s: Resolve(%q) = %v, want %q", p.Name, input, err, want)
				}
				checked++
			}
		}
		if checked == 0 {
			t.Errorf("%s: 一个宽松写法的反例都没核对到", p.Name)
		}
	}
	net.assertRouted(t)
}

// TestAdapterResolvePrefix 验证点分数字前缀在真实列表夹具上的 Resolve 行为:
// 精确与宽松写法落空后才按段边界前缀匹配取语义最新, 只为命中的那个版本名调 /ids,
// 且 8 线 dot-less 与未命中前缀仍按既有报错返回。
func TestAdapterResolvePrefix(t *testing.T) {
	net := newFakeNet(t)
	details := loadIDs(t, "x64")

	// 全发行版 21 线: 取各自录了 /ids 的最新包做两段 ("21.0") 与三段前缀解析, 与按完整名解析结果逐字段一致。
	for _, p := range profiles {
		if p.ReleaseStatus == "ea" {
			continue
		}
		t.Run("all21/"+p.Name, func(t *testing.T) {
			entries := fixtureEntries(t, p, "x64")
			accepted := fixtureAccepted(t, p, "x64")
			top := latest(entries, 21)
			if top == nil || !allRecorded(details, candidates(accepted, p, top.Name)) {
				t.Skipf("%s 21 线详情未录全", p.Name)
			}
			a := newAdapter(net, p)
			a.Configure("x64", "")
			if _, err := a.Available(); err != nil {
				t.Fatal(err)
			}
			before := net.countOf("/disco/v3.0/ids/")
			asset, err := a.Resolve(app.VersionSpec{Distro: p.Name, Version: "21.0"})
			if err != nil {
				t.Fatalf("Resolve(%s@21.0): %v", p.Name, err)
			}
			if asset.ReleaseName != top.Name {
				t.Errorf("ReleaseName = %q, want %q", asset.ReleaseName, top.Name)
			}
			wantIDCalls := len(candidates(accepted, p, top.Name))
			if got := net.countOf("/disco/v3.0/ids/") - before; got != wantIDCalls {
				t.Errorf("Resolve(%s@21.0) 调了 %d 次 /ids, want %d 次 (不得额外请求落选候选)",
					p.Name, got, wantIDCalls)
			}
		})
	}

	cases := []struct {
		distro, input, wantName string
	}{
		{"temurin", "21.0", "21.0.13.1+2"},
		{"temurin", "21.0.13", "21.0.13.1+2"},
		{"corretto", "21.0.13", "21.0.13.1.2"},
		{"microsoft", "21.0.13", "21.0.13.1-1"},
		{"zulu", "21.0", "21.0.13.1+2"},
		{"liberica", "21.0", "21.0.13.1+5"},
		{"dragonwell", "21.0.13", "21.0.13.1.14.2"},
		{"kona", "21.0.13", "21.0.13.1"},
		{"semeru", "21.0.5", "21.0.5+11_openj9-0.48.0"},
	}
	for _, tc := range cases {
		t.Run(tc.distro+"@"+tc.input, func(t *testing.T) {
			p := profileOf(tc.distro)
			entries := fixtureEntries(t, p, "x64")
			accepted := fixtureAccepted(t, p, "x64")
			if e := entryByName(entries)[tc.wantName]; e == nil || !allRecorded(details, candidates(accepted, p, tc.wantName)) {
				t.Fatalf("夹具里缺少或未录 %s 详情", tc.wantName)
			}
			a := newAdapter(net, p)
			a.Configure("x64", "")
			asset, err := a.Resolve(app.VersionSpec{Distro: tc.distro, Version: tc.input})
			if err != nil {
				t.Fatalf("Resolve(%s@%s): %v", tc.distro, tc.input, err)
			}
			if asset.ReleaseName != tc.wantName {
				t.Errorf("ReleaseName = %q, want %q", asset.ReleaseName, tc.wantName)
			}
		})
	}

	t.Run("前缀精确段边界与 dot-less 反例", func(t *testing.T) {
		p := profileOf("temurin")
		a := newAdapter(net, p)
		a.Configure("x64", "")

		// 21.0.1 不能误命中 21.0.13+9 (若列表里恰好无 21.0.1.x 则报 "没有找到")
		entries := fixtureEntries(t, p, "x64")
		has2101 := latestPrefix(entries, 21, "21.0.1") != nil
		if !has2101 {
			if _, err := a.Resolve(app.VersionSpec{Version: "21.0.1"}); err == nil || !strings.Contains(err.Error(), "没有找到 temurin 的 21.0.1 版本") {
				t.Errorf("21.0.1 不应命中 21.0.13+9: err=%v", err)
			}
		}

		// 8.0 不应吞并 temurin 8 线的 jdk8u514-b01
		if _, err := a.Resolve(app.VersionSpec{Version: "8.0"}); err == nil || !strings.Contains(err.Error(), "没有找到 temurin 的 8.0 版本") {
			t.Errorf("8.0 不应命中 dot-less 的 jdk8u 版本: err=%v", err)
		}
	})
}
