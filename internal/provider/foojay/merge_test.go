package foojay

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"jvm/internal/app"
)

// mkPkg 造一个列表项: 只填规则层会读的字段。
func mkPkg(id, file, javaVersion string, major int, tos string) Package {
	return Package{ID: id, Filename: file, JavaVersion: javaVersion, MajorVersion: major, TermOfSupport: tos, Architecture: "x64", ReleaseStatus: "ga"}
}

// mkDetail 造一条 /ids 详情。
func mkDetail(uri, checksum string) Detail {
	return Detail{Filename: "", DirectDownloadURI: uri, Checksum: checksum, ChecksumType: map[bool]string{true: "sha256", false: ""}[checksum != ""]}
}

// namesOf 返回一批 entry 的名字, 按传入顺序。
func namesOf(entries []entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name)
	}
	return out
}

const temurinFile = "OpenJDK21U-jdk_x64_windows_hotspot_"

// TestIndexEntriesSort 覆盖排序: build 号不与版本段撞位, GA 首发的 21+35 垫底,
// 四段式补丁 (21.0.13.1+2) 排在三段式 (21.0.13+9) 之上。
func TestIndexEntriesSort(t *testing.T) {
	p := profileOf("temurin")
	pkgs := []Package{
		mkPkg("1", temurinFile+"21_35.zip", "21+35", 21, "lts"),
		mkPkg("2", temurinFile+"21.0.13_9.zip", "21.0.13+9", 21, "lts"),
		mkPkg("3", temurinFile+"21.0.13.1_2.zip", "21.0.13.1+2", 21, "lts"),
		mkPkg("4", temurinFile+"21.0.1_12.zip", "21.0.1+12", 21, "lts"),
		mkPkg("5", temurinFile+"17.0.21.1_2.zip", "17.0.21.1+2", 17, "lts"),
	}
	entries, err := indexEntries(p, pkgs, nil)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	want := []string{"21.0.13.1+2", "21.0.13+9", "21.0.1+12", "21+35"}
	if got := namesOf(versions(entries, 21)); !equalStrings(got, want) {
		t.Errorf("temurin 21 降序 = %v, want %v", got, want)
	}
	if e := latest(entries, 21); e == nil || e.Name != "21.0.13.1+2" {
		t.Errorf("latest(21) = %+v, want 21.0.13.1+2", e)
	}
	if e := latest(entries, 11); e != nil {
		t.Errorf("latest(11) 应为 nil, got %+v", e)
	}
}

// TestIndexEntriesDedupeFilename 覆盖"同一文件名出现多次只留一条" (temurin 有重复条目)。
func TestIndexEntriesDedupeFilename(t *testing.T) {
	p := profileOf("temurin")
	pkgs := []Package{
		mkPkg("a", temurinFile+"21.0.13.1_2.zip", "21.0.13.1+2", 21, "lts"),
		mkPkg("b", temurinFile+"21.0.13.1_2.zip", "21.0.13.1+2", 21, "lts"),
	}
	entries, err := indexEntries(p, pkgs, nil)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("重名文件应只留一条, got %d 条: %v", len(entries), namesOf(entries))
	}
}

// TestIndexEntriesZuluSameName 覆盖 zulu 同名多包的三种真实形态 (数据取自 2026-12-05 的夹具):
//   - 同一个文件的两套名字: Azul 目录名 ("-ca-jdk", foojay 没给 build 号也没给校验和) 与历史
//     文件名 (有校验和), 大小相同;
//   - 同一 Java 版本的两次重建: 较新的那个 foojay 不给 build 号也不给校验和;
//   - 同一个 build 的两次打包: 两条都有校验和。
//
// 名字按"文件名里的版本 + build 号 (缺的向兄弟条目借)"归一后每组只剩一条: 有校验和的优先
// (前两种形态里恰好各只有一条有), 都有时留文件名自然序更大的。
func TestIndexEntriesZuluSameName(t *testing.T) {
	p := profileOf("zulu")
	const cdn = "https://cdn.azul.com/zulu/bin/"
	files := map[string]string{
		"cat":   "zulu8.17.0.3-ca-jdk8.0.102-win_x64.zip",
		"hist":  "zulu8.17.0.3-jdk8.0.102-win_x64.zip",
		"newer": "zulu17.64.17-ca-jdk17.0.18-win_x64.zip",
		"older": "zulu17.64.15-ca-jdk17.0.18-win_x64.zip",
		"r19":   "zulu17.66.19-ca-jdk17.0.19-win_x64.zip",
		"r15":   "zulu17.66.15-ca-jdk17.0.19-win_x64.zip",
	}
	pkgs := []Package{
		mkPkg("cat", files["cat"], "8.0.102", 8, "lts"),
		mkPkg("hist", files["hist"], "8.0.102+14", 8, "lts"),
		mkPkg("newer", files["newer"], "17.0.18", 17, "lts"),
		mkPkg("older", files["older"], "17.0.18+8", 17, "lts"),
		mkPkg("r19", files["r19"], "17.0.19+10", 17, "lts"),
		mkPkg("r15", files["r15"], "17.0.19+10", 17, "lts"),
	}
	details := map[string]Detail{
		"hist":  mkDetail(cdn+files["hist"], "aaaa"),
		"older": mkDetail(cdn+files["older"], "bbbb"),
		"r19":   mkDetail(cdn+files["r19"], "cccc"),
		"r15":   mkDetail(cdn+files["r15"], "dddd"),
	}
	entries, err := indexEntries(p, pkgs, details)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	want := map[string]string{
		"8.0.102+14": files["hist"],  // 历史文件名那条带校验和
		"17.0.18+8":  files["older"], // 较新的重建包没有校验和
		"17.0.19+10": files["r19"],   // 都有校验和, 留新的
	}
	if len(entries) != len(want) {
		t.Fatalf("应剩 %d 条, got %v", len(want), namesOf(entries))
	}
	for _, e := range entries {
		if want[e.Name] != e.Filename {
			t.Errorf("%s 留下了 %s, want %s", e.Name, e.Filename, want[e.Name])
		}
	}

	// 不取详情时三条都只按文件名比: 仍是确定的结果 (自然序大的), 只是可能选到没有校验和的那条。
	// 所以 Resolve 路径必须把同名条目的详情都取回来再选。
	entries, err = indexEntries(p, pkgs, nil)
	if err != nil {
		t.Fatalf("indexEntries (无详情): %v", err)
	}
	byName := map[string]string{}
	for _, e := range entries {
		byName[e.Name] = e.Filename
	}
	if byName["8.0.102+14"] != files["hist"] || byName["17.0.18+8"] != files["newer"] || byName["17.0.19+10"] != files["r19"] {
		t.Errorf("无详情时的选择 = %v", byName)
	}
}

// TestIndexEntriesGraalvmPreferArchive 覆盖 profile 的同名偏好: graalvm 同一个文件在
// archive 与 gds 各挂一份, 即使 gds 那条带内联校验和, 也取 archive (与现状直链一致)。
func TestIndexEntriesGraalvmPreferArchive(t *testing.T) {
	p := profileOf("graalvm")
	file := "graalvm-jdk-25.0.4_windows-x64_bin.zip"
	pkgs := []Package{
		mkPkg("gds", file, "25.0.4", 25, "lts"),
		mkPkg("archive", file, "25.0.4", 25, "lts"),
	}
	details := map[string]Detail{
		"gds":     mkDetail("https://gds.oracle.com/graalvm/25/archive/"+file, "aaaa"),
		"archive": mkDetail("https://download.oracle.com/graalvm/25/archive/"+file, ""),
	}
	entries, err := indexEntries(p, pkgs, details)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != "archive" {
		t.Fatalf("应只留 archive 那条, got %+v", entries)
	}
}

// TestIndexEntriesDefaultPrefer 覆盖默认的同名偏好: 先留内联校验和非空的。
func TestIndexEntriesDefaultPrefer(t *testing.T) {
	p := profileOf("temurin")
	file := temurinFile + "21.0.13.1_2.zip"
	pkgs := []Package{
		mkPkg("plain", file, "21.0.13.1+2", 21, "lts"),
		mkPkg("withsum", file, "21.0.13.1+2", 21, "lts"),
	}
	details := map[string]Detail{"withsum": mkDetail("https://github.com/x/y.zip", "bbbb")}
	entries, err := indexEntries(p, pkgs, details)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != "withsum" {
		t.Fatalf("应留带内联校验和的那条, got %+v", entries)
	}
}

// TestIndexEntriesErrors 覆盖归并前就该拦下的情况: 名字推出的大版本与 foojay 的 major_version
// 不一致时报错, 不猜; 文件名不是该发行版形态的条目在归类时被拒掉。
func TestIndexEntriesErrors(t *testing.T) {
	if _, err := indexEntries(profileOf("temurin"), []Package{mkPkg("x", temurinFile+"21.0.13_9.zip", "21.0.13+9", 17, "lts")}, nil); err == nil {
		t.Error("大版本不一致应当报错")
	}
	p := profileOf("dragonwell")
	// 文件名里没有版本号的条目在归类时就被拒掉, 走不到命名。
	if entries, err := indexEntries(p, []Package{mkPkg("d", "Alibaba_Dragonwell_Standard__x64_windows.zip", "21.0.13.1", 21, "lts")}, nil); err != nil || len(entries) != 0 {
		t.Errorf("dragonwell 的文件名里没有版本号应当被拒掉, got %v (%v)", namesOf(entries), err)
	}
	entries, err := indexEntries(p, []Package{mkPkg("d", "Alibaba_Dragonwell_Standard_21.0.13.1.14.2_x64_windows.zip", "21.0.13.1", 21, "lts")}, nil)
	if err != nil || len(entries) != 1 || entries[0].Name != "21.0.13.1.14.2" {
		t.Errorf("不带详情的 dragonwell 应按文件名得到 21.0.13.1.14.2, got %v (%v)", namesOf(entries), err)
	}
	// kona 的 GA 首发包 (版本段是裸大版本号) 也一样: 只丢它自己, 不让整批失败。
	k := profileOf("kona")
	pkgs := []Package{
		mkPkg("ga", "TencentKona-21.b1_jdk_windows-x86_64_signed.zip", "21+1", 21, "lts"),
		mkPkg("ok", "TencentKona-21.0.13.1.b1_jdk_windows-x86_64_signed.zip", "21.0.13.1+1", 21, "lts"),
	}
	if entries, err := indexEntries(k, pkgs, nil); err != nil || len(entries) != 1 || entries[0].Name != "21.0.13.1" {
		t.Errorf("kona 的裸大版本号条目应当被拒掉、其余照常, got %v (%v)", namesOf(entries), err)
	}
}

// TestIndexEntriesSameFileTwoTags 覆盖同一个文件挂在两个 tag 下的情况 (semeru 的 8u352-b08 与
// 8u352-b08-openj9): 名字只由文件名推出, 带不带详情都只有一条。
func TestIndexEntriesSameFileTwoTags(t *testing.T) {
	p := profileOf("semeru")
	file := "ibm-semeru-open-jdk_x64_windows_8u352b08_openj9-0.35.0.zip"
	pkgs := []Package{
		mkPkg("u", file, "8.0.352+8", 8, "lts"),
		mkPkg("h", file, "8.0.352+8", 8, "lts"),
	}
	details := map[string]Detail{
		"u": mkDetail("https://github.com/ibmruntimes/semeru8-binaries/releases/download/jdk8u352-b08_openj9-0.35.0/"+file, "aaaa"),
		"h": mkDetail("https://github.com/ibmruntimes/semeru8-binaries/releases/download/jdk8u352-b08-openj9-0.35.0/"+file, ""),
	}
	for _, tc := range []struct {
		what    string
		details map[string]Detail
	}{
		{"带详情", details},
		{"不带详情", nil},
	} {
		entries, err := indexEntries(p, pkgs, tc.details)
		if err != nil {
			t.Fatalf("%s: indexEntries: %v", tc.what, err)
		}
		want := []string{"8u352-b08_openj9-0.35.0"}
		if got := namesOf(entries); !equalStrings(got, want) {
			t.Errorf("%s: 同一个文件的两个 tag 应合成一条 %v, got %v", tc.what, want, got)
		}
	}
}

// TestIndexEntriesSemeru8OrderKey 覆盖旧式 8 线的排序归一化: 8u482-b08_… 不得排在新式
// 8.0.512.0 之上, 子构建 (b08.1) 紧挨着排在 b08 之后。
func TestIndexEntriesSemeru8OrderKey(t *testing.T) {
	p := profileOf("semeru")
	pkgs := []Package{
		mkPkg("old", "ibm-semeru-open-jdk_x64_windows_8u482b08_openj9-0.57.0.zip", "8.0.482+8", 8, "lts"),
		mkPkg("sub", "ibm-semeru-open-jdk_x64_windows_8.0.482.1.zip", "8.0.482.1", 8, "lts"),
		mkPkg("new", "ibm-semeru-open-jdk_x64_windows_8.0.512.0.zip", "8.0.512", 8, "lts"),
		mkPkg("older", "ibm-semeru-open-jdk_x64_windows_8u302b08_openj9-0.27.0.zip", "8.0.302+8", 8, "lts"),
	}
	entries, err := indexEntries(p, pkgs, nil)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	want := []string{"8.0.512.0", "8u482-b08_openj9-0.57.0", "8u482-b08.1_openj9-0.57.0", "8u302-b08_openj9-0.27.0"}
	if got := namesOf(versions(entries, 8)); !equalStrings(got, want) {
		t.Errorf("semeru 8 降序 = %v, want %v", got, want)
	}
}

// TestMajors 覆盖大版本集合与 LTS 标记: 升序、只含有包的大版本、LTS 取该大版本最新包的值。
func TestMajors(t *testing.T) {
	p := profileOf("temurin")
	pkgs := []Package{
		mkPkg("1", temurinFile+"8u514b01.zip", "8.0.514+1", 8, "lts"),
		mkPkg("2", temurinFile+"27.0.1.1_4.zip", "27.0.1.1+4", 27, "sts"),
		mkPkg("3", temurinFile+"21.0.13_9.zip", "21.0.13+9", 21, "lts"),
		mkPkg("4", temurinFile+"21.0.13.1_2.zip", "21.0.13.1+2", 21, "lts"),
		mkPkg("5", temurinFile+"22.0.2_9.zip", "22.0.2+9", 22, "sts"),
	}
	entries, err := indexEntries(p, pkgs, nil)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	got := majors(entries)
	want := []app.Release{{Major: 8, LTS: true}, {Major: 21, LTS: true}, {Major: 22, LTS: false}, {Major: 27, LTS: false}}
	if len(got) != len(want) {
		t.Fatalf("majors = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("majors[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestCompareNatural 覆盖自然序: 数字段按数值比较, 其余按字节。
func TestCompareNatural(t *testing.T) {
	cases := []struct {
		a, b string
		want int // a 比 b: -1 / 0 / 1
	}{
		{"zulu8.44.0.11", "zulu8.44.0.9", 1},
		{"zulu11.86.21", "zulu11.86.19", 1},
		{"a9", "a10", -1},
		{"a007", "a7", 0},
		{"a007", "a10", -1}, // 前导零去掉之后再比位数
		{"a0", "a", 1},      // 一方先结束, 多出来的算更大
		{"a1b2", "a1b10", -1},
		{"abc", "abd", -1},
		{"abc", "abcd", -1},
		{"", "a", -1},
		{"same", "same", 0},
	}
	for _, c := range cases {
		got := compareNatural(c.a, c.b)
		if c.want == 0 && got != 0 || c.want < 0 && got >= 0 || c.want > 0 && got <= 0 {
			t.Errorf("compareNatural(%q, %q) = %d, want 符号 %d", c.a, c.b, got, c.want)
		}
	}
}

// wantMajors 是录制夹具 (2026-12-05) 上"有包的大版本"的实测集合 (对拍报告引用)。
// 写法: 空格分隔, "16-27" 表示闭区间。
var wantMajors = map[string]string{
	"temurin/x64":        "8 11 16-27",
	"temurin/aarch64":    "21 23",
	"temurin-ea/x64":     "28",
	"temurin-ea/aarch64": "28",
	"corretto/x64":       "8 11 15-27",
	"microsoft/x64":      "11 16-17 21 25",
	"microsoft/aarch64":  "11 16-17 21 25",
	"zulu/x64":           "6-27",
	"zulu/aarch64":       "16-19 21 25 27",
	"liberica/x64":       "8 11-27",
	"liberica/aarch64":   "11 16-27",
	"graalvm/x64":        "17 20-25",
	"dragonwell/x64":     "8 11 17 21 25",
	"kona/x64":           "8 11 17 21 25",
	"semeru/x64":         "8 11 16-27",
}

// TestMergeFixtures 让规则层跑一遍全部夹具: 每个发行版算出的大版本集合必须与实测一致。
// 上游发版会让集合变大 (重录夹具后更新本表); 变小或 LTS 标记变化都说明规则出了问题。
func TestMergeFixtures(t *testing.T) {
	for _, p := range profiles {
		for _, arch := range parityArches {
			var pkgs []Package
			for _, file := range listFixturesOf(t, p, arch) {
				pkgs = append(pkgs, loadPackages(t, file)...)
			}
			details := map[string]Detail{}
			if _, err := os.Stat(filepath.Join(fixtureDir, idsFixture(arch))); err == nil {
				details = loadIDs(t, arch)
			}
			entries, err := indexEntries(p, pkgs, details)
			if err != nil {
				t.Errorf("%s/%s: indexEntries 报错: %v", p.Name, arch, err)
				continue
			}
			got := majors(entries)
			if key := p.Name + "/" + arch; majorsString(got) != wantMajors[key] {
				t.Errorf("%s: 有包的大版本 = %s (LTS %s), want %s", key, majorsString(got), ltsString(got), wantMajors[key])
			}
			// 每个大版本都取得到最新, 且名字互不重复
			seen := map[string]bool{}
			for _, e := range entries {
				if seen[e.Name] {
					t.Errorf("%s/%s: 名字 %q 重复", p.Name, arch, e.Name)
				}
				seen[e.Name] = true
			}
			for _, rel := range got {
				if latest(entries, rel.Major) == nil {
					t.Errorf("%s/%s: 大版本 %d 取不到最新", p.Name, arch, rel.Major)
				}
			}
		}
	}
}

// majorsString 把大版本列表压成 "8 11 16-27" 的形式。
func majorsString(rs []app.Release) string {
	var parts []string
	for i := 0; i < len(rs); i++ {
		j := i
		for j+1 < len(rs) && rs[j+1].Major == rs[j].Major+1 {
			j++
		}
		if j > i {
			parts = append(parts, strconv.Itoa(rs[i].Major)+"-"+strconv.Itoa(rs[j].Major))
		} else {
			parts = append(parts, strconv.Itoa(rs[i].Major))
		}
		i = j
	}
	return strings.Join(parts, " ")
}

// ltsString 列出标了 LTS 的大版本。
func ltsString(rs []app.Release) string {
	var parts []string
	for _, r := range rs {
		if r.LTS {
			parts = append(parts, strconv.Itoa(r.Major))
		}
	}
	return strings.Join(parts, " ")
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
