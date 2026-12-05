package foojay

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"jvm/internal/app"
)

// listFixturesOf 返回某 profile 在某架构下的全部列表夹具文件名 (GA 一份; EA 是探测过的每个大版本一份)。
func listFixturesOf(t *testing.T, p *profile, arch string) []string {
	t.Helper()
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	var files []string
	if p.ReleaseStatus == "ga" {
		files = append(files, gaFixture(p.Name, arch))
	}
	for _, e := range entries {
		if p.ReleaseStatus == "ea" && strings.HasPrefix(e.File, p.Name+"-"+arch+"-ea-v") {
			files = append(files, e.File)
		}
	}
	if len(files) == 0 {
		t.Fatalf("%s 在 %s 下没有列表夹具", p.Name, arch)
	}
	return files
}

// classifyCounts 用 profile 归类一批列表项, 返回各原因的条数 (接受的原因记为空串)。
func classifyCounts(p *profile, pkgs []Package) map[string]int {
	counts := map[string]int{}
	for _, pkg := range pkgs {
		counts[p.Classify(pkg)]++
	}
	return counts
}

// TestClassifyFixtures 让每张 profile 过一遍录制的真实列表: 每个条目要么被接受, 要么落入
// 该 profile 声明过的拒绝原因。出现 reasonUnknown 或未声明的原因即失败——上游改了命名,
// 要在这里 (重录夹具时) 暴露, 而不是留在用户侧让 jvm install 21 整体失败。
// 各发行版的"接受数 / 各原因计数"以本测试的输出为准 (对拍报告引用)。
func TestClassifyFixtures(t *testing.T) {
	// 键是 "发行版/原因": 末尾逐张 profile 核对它声明的原因在夹具里是否出现过。
	seenReason := map[string]int{}
	for _, p := range profiles {
		for _, arch := range parityArches {
			total := map[string]int{}
			for _, file := range listFixturesOf(t, p, arch) {
				for reason, n := range classifyCounts(p, loadPackages(t, file)) {
					total[reason] += n
				}
			}
			if n := total[reasonUnknown]; n != 0 {
				t.Errorf("%s (%s): 有 %d 个条目落入未知形态 (%s), 上游命名可能变了, 请核实后补规则或重录夹具",
					p.Name, arch, n, reasonUnknown)
			}
			for reason, n := range total {
				if reason != "" && !slices.Contains(p.Rejects, reason) {
					t.Errorf("%s (%s): 原因 %q 没有在 profile 的 Rejects 里声明", p.Name, arch, reason)
				}
				seenReason[p.Name+"/"+reason] += n
			}
			t.Logf("%s/%s: 接受 %d; 拒绝 %v", p.Name, arch, total[""], rejectCounts(total))
		}
	}
	for _, p := range profiles {
		for _, reason := range p.Rejects {
			if seenReason[p.Name+"/"+reason] == 0 {
				t.Logf("%s 声明的原因 %q 在夹具里没有出现, 只由表测覆盖", p.Name, reason)
			}
		}
	}
}

// rejectCounts 把归类计数整理成 "原因=条数" 的有序文本, 接受的不列。
func rejectCounts(total map[string]int) string {
	parts := make([]string, 0, len(total))
	for reason, n := range total {
		if reason != "" {
			parts = append(parts, reason+"="+strconv.Itoa(n))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, " ")
}

// TestClassifyKnownVariants 覆盖夹具里没出现的拒绝原因, 保证这些规则不是空话。
func TestClassifyKnownVariants(t *testing.T) {
	cases := []struct {
		distro, file, want string
	}{
		{"zulu", "zulu21.50.19-ca-crac-jdk21.0.11-win_x64.zip", reasonCRAC},
		{"semeru", "ibm-semeru-certified-jdk_x64_windows_11.0.12.0.zip", reasonCertified},
		{"semeru", "ibm-semeru-open-jre-jdk_x64_windows-21.0.5_11_openj9-0.48.0.zip", reasonJRE},
		{"semeru", "ibm-semeru-open-jdk_x86-32_windows_11.0.12_7_openj9-0.27.0.zip", reasonOtherPlatform},
		{"semeru", "ibm-semeru-open-jdk_x64_windows_21.0.13.0-rc1.zip", reasonMilestone},
		{"kona", "TencentKona-17.0.8-fiber_jdk_windows-x86_64_signed.zip", reasonVariant},
		{"kona", "TencentKona-21-ga_jdk_windows-x86_64_signed.zip", reasonUnknown},
		// GA 首发的另一种文件名形态: 版本段是裸大版本号, 当不了版本名, 在归类时就拒掉 (不是等到命名才整批报错)
		{"kona", "TencentKona-21.b1_jdk_windows-x86_64_signed.zip", reasonBareMajor},
		{"temurin", "OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.tar.gz", reasonUnknown},
		{"graalvm", "graalvm-jdk-25i6-25.0.5.1_windows-x64_bin.zip", reasonInnovation},
		{"liberica", "bellsoft-jdk1.8.0-windows-amd64.zip", reasonOldNaming},
		{"dragonwell", "Alibaba_Dragonwell_8.11.12_x64_windows.zip", reasonUnflavored},
		{"dragonwell", "OpenJDK11U-jdk_x64_windows_dragonwell_dragonwell-11.0.9.4_11.0.9_0.zip", reasonAdoptOpenJDK},
	}
	for _, c := range cases {
		pkg := Package{Filename: c.file, Architecture: "x64", MajorVersion: app.MajorOfVersion(c.file)}
		if got := profileOf(c.distro).Classify(pkg); got != c.want {
			t.Errorf("%s Classify(%q) = %q, want %q", c.distro, c.file, got, c.want)
		}
	}
}

// TestReleaseNameTraps 逐条覆盖调研列出的命名陷阱 (research §6) 与本轮新发现的几处,
// 输入都是线上真实的文件名。名字只由列表项自己推出, 不需要 /ids 详情。
func TestReleaseNameTraps(t *testing.T) {
	cases := []struct {
		distro, file, javaVersion, want string
	}{
		// 1. temurin 8 带 jdk 前缀
		{"temurin", "OpenJDK8U-jdk_x64_windows_hotspot_8u514b01.zip", "8.0.514+1", "jdk8u514-b01"},
		// 2. GA 首发的 N+B (一个没有 U、一个有)
		{"temurin", "OpenJDK17-jdk_x64_windows_hotspot_17_35.zip", "17+35", "17+35"},
		{"temurin", "OpenJDK21U-jdk_x64_windows_hotspot_21_35.zip", "21+35", "21+35"},
		// 3. 四段式与五段式补丁
		{"temurin", "OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1_2.zip", "21.0.13.1+2", "21.0.13.1+2"},
		{"temurin", "OpenJDK27U-jdk_x64_windows_hotspot_27.0.1.0.2_1.zip", "27.0.1", "27.0.1.0.2+1"},
		{"temurin", "OpenJDK21U-jdk_aarch64_windows_hotspot_21.0.12.1_1.zip", "21.0.12.1+1", "21.0.12.1+1"},
		{"temurin-ea", "OpenJDK-jdk_x64_windows_hotspot_28_26-ea.zip", "28-ea+26", "28+26-ea-beta"},
		// 10. corretto: 保留前导零; 三种后缀; 带 -1 的版本段
		{"corretto", "amazon-corretto-8.514.01.1-windows-x64-jdk.zip", "8.0.514", "8.514.01.1"},
		{"corretto", "amazon-corretto-11.0.5.10.1-windows-x64.zip", "11.0.5+10", "11.0.5.10.1"},
		{"corretto", "amazon-corretto-11.0.6.10.1-1-windows-x64-jdk.zip", "11.0.6+10", "11.0.6.10.1-1"},
		// 4. microsoft 的重发标签与带下划线的标签
		{"microsoft", "microsoft-jdk-21.0.13.1-1-windows-x64.zip", "21.0.13.1+1", "21.0.13.1-1"},
		{"microsoft", "microsoft-jdk-11.0.14.1_1-31205-windows-x64.zip", "11.0.14.1", "11.0.14.1_1-31205"},
		{"microsoft", "microsoft-jdk-25.0.5.1-1-windows-aarch64.zip", "25.0.5.1+1", "25.0.5.1-1"},
		// 14. temurin 重发包: 资产文件名与原包相同, 名字查例外表
		{"temurin", "OpenJDK17U-jdk_x64_windows_hotspot_17.0.9_9.zip", "17.0.9+9", "17.0.9+9.1"},
		// 13. zulu: 文件名里的版本 + build 号。java_version 不能直接当名字: 它压掉末尾的零、
		// 丢掉四段式的第四段
		{"zulu", "zulu21.54.109-ca-jdk21.0.13.0.3-win_x64.zip", "21.0.13+1", "21.0.13.0.3+1"},
		{"zulu", "zulu17.28.13-ca-jdk17.0.0-win_x64.zip", "17+35", "17.0.0+35"},
		{"zulu", "zulu14.27.1-ca-jdk14-win_x64.zip", "14", "14"},
		{"zulu", "zulu8.54.0-ca-jdk8.0.514-win_x64.zip", "8.0.514+9", "8.0.514+9"},
		{"zulu", "zulu10.2+3-jdk10.0.1-win_x64.zip", "10.0.1+9", "10.0.1+9"}, // 历史文件名, 没有 -ca-
		// 11. liberica: 文件名版本; 早期单包的 build 号从 java_version 补
		{"liberica", "bellsoft-jdk8u514+5-windows-amd64.zip", "8.0.514+5", "8u514+5"},
		{"liberica", "bellsoft-jdk11.0.5-windows-amd64.zip", "11.0.5+10", "11.0.5+10"},
		{"liberica", "bellsoft-jdk11-windows-amd64.zip", "11", "11"},
		{"liberica", "bellsoft-jdk11.0.33.0.3+7-windows-amd64.zip", "11.0.33+7", "11.0.33.0.3+7"},
		{"liberica", "bellsoft-jdk8u232-windows-amd64.zip", "8.0.232+9", "8u232+9"},
		{"liberica", "bellsoft-jdk27+36-windows-aarch64.zip", "27+36", "27+36"},
		// 12. graalvm
		{"graalvm", "graalvm-jdk-25.0.5.0.3_windows-x64_bin.zip", "25.0.5", "25.0.5.0.3"},
		{"graalvm", "graalvm-jdk-21_windows-x64_bin.zip", "21", "21"},
		// 6. kona: .b1 不进名字; 8 线没有连字符; 其余 build 保留在名字里
		{"kona", "TencentKona8.0.29.b1_jdk_windows-x86_64_8u514_signed.zip", "8.0.514", "8.0.29"},
		{"kona", "TencentKona-17.0.4.b2_jdk_windows-x86_64_signed.zip", "17.0.4+2", "17.0.4.b2"},
		{"kona", "TencentKona-11.0.16.b2_jdk_windows-x86_64_signed.zip", "11.0.16+2", "11.0.16.b2"},
		{"kona", "TencentKona8.0.11.b2_jdk_windows-x86_64_8u345_signed.zip", "8.0.345", "8.0.11.b2"},
		// 8. semeru 三代格式, 全部由文件名确定; 过渡期条目查封闭的对照表
		{"semeru", "ibm-semeru-open-jdk_x64_windows_11.0.12_7_openj9-0.27.0.zip", "11.0.12", "11.0.12+7_openj9-0.27.0"},
		{"semeru", "ibm-semeru-open-jdk_x64_windows_8u482b08_openj9-0.57.0.zip", "8.0.482+8", "8u482-b08_openj9-0.57.0"},
		{"semeru", "ibm-semeru-open-jdk_x64_windows_8.0.482.1.zip", "8.0.482.1", "8u482-b08.1_openj9-0.57.0"},
		{"semeru", "ibm-semeru-open-jdk_x64_windows_11.0.30.1.zip", "11.0.30.1", "11.0.30+7.1_openj9-0.57.0"},
		{"semeru", "ibm-semeru-open-jdk_x64_windows_25_36_openj9-0.55.0.zip", "25", "25+36_openj9-0.55.0"},
		{"semeru", "ibm-semeru-open-jdk_x64_windows_11.0.32.15.zip", "11.0.32", "11.0.32.15"},
		// 9. dragonwell: 文件名里的版本段原样。legacy 按 release tag 起的名字是 "21.0.13.1.14+2"
		// 这种带 build 的写法, 与这里不同 (用户决定以列表为准, 父任务 design Q5)
		{"dragonwell", "Alibaba_Dragonwell_Standard_21.0.13.1.14.2_x64_windows.zip", "21.0.13.1", "21.0.13.1.14.2"},
		{"dragonwell", "Alibaba_Dragonwell_Standard_11.0.32.28.9_x64_windows.zip", "11.0.32", "11.0.32.28.9"},
		{"dragonwell", "Alibaba_Dragonwell_Standard_8.31.30_x64_windows.zip", "8.0.514", "8.31.30"},
		{"dragonwell", "Alibaba_Dragonwell_Standard_17.0.4.0.4+8_x64_windows.zip", "17.0.4", "17.0.4.0.4+8"},
	}
	for _, c := range cases {
		p := profileOf(c.distro)
		arch := "x64"
		if strings.Contains(c.file, "-aarch64") || strings.Contains(c.file, "_aarch64") {
			arch = "aarch64"
		}
		pkg := Package{
			ID: "test", Distribution: p.Distribution, Filename: c.file, JavaVersion: c.javaVersion,
			MajorVersion: app.MajorOfVersion(c.want), Architecture: arch,
			ReleaseStatus: p.ReleaseStatus,
		}
		if reason := p.Classify(pkg); reason != "" {
			t.Errorf("%s %s: 应被接受, 实际被归为 %q", c.distro, c.file, reason)
			continue
		}
		// 名字依赖同批条目的发行版先过预处理 (单个条目就是它自己这一批), 预处理就地改写条目。
		batch := []Package{pkg}
		if p.Prepare != nil {
			if err := p.Prepare(batch); err != nil {
				t.Errorf("%s %s: Prepare 报错: %v", c.distro, c.file, err)
				continue
			}
		}
		got, err := p.ReleaseName(batch[0])
		if err != nil {
			t.Errorf("%s %s: ReleaseName 报错: %v", c.distro, c.file, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s %s: ReleaseName = %q, want %q", c.distro, c.file, got, c.want)
		}
	}
}

// TestNamesNeedNoDetails 核对"版本名只由列表项推出" (用户决定 2026-12-05): 每张 profile 带上
// /ids 详情与不带详情算出的名字集合必须完全相同。这样 available 这类只要名字的路径一次列表
// 请求就够, 不必逐包调 /ids。同名多包在没有详情时可能留下另一个条目 (zulu 的"先留带校验和的"
// 要靠详情), 所以比的是名字集合, 不是条目本身。
func TestNamesNeedNoDetails(t *testing.T) {
	for _, p := range profiles {
		for _, arch := range parityArches {
			var pkgs []Package
			for _, file := range listFixturesOf(t, p, arch) {
				pkgs = append(pkgs, loadPackages(t, file)...)
			}
			with, err := indexEntries(p, pkgs, loadIDs(t, arch))
			if err != nil {
				t.Errorf("%s/%s: 带详情 indexEntries 报错: %v", p.Name, arch, err)
				continue
			}
			without, err := indexEntries(p, pkgs, nil)
			if err != nil {
				t.Errorf("%s/%s: 不带详情 indexEntries 报错: %v", p.Name, arch, err)
				continue
			}
			if a, b := entryNames(with), entryNames(without); !slices.Equal(a, b) {
				t.Errorf("%s/%s: 带详情与不带详情算出的名字集合不同\n  带详情: %v\n  不带: %v", p.Name, arch, a, b)
			}
		}
	}
}

// entryNames 返回 entry 的名字集合 (升序), 供集合比较。
func entryNames(entries []entry) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}
	slices.Sort(names)
	return names
}

// TestReleaseNameErrors 覆盖"推不出名字一律报错, 不猜": 错误信息必须带文件名,
// 提示上游命名可能变了。viaPrepare 为 true 的用例在预处理阶段就被拦下。
func TestReleaseNameErrors(t *testing.T) {
	cases := []struct {
		distro, file string
		viaPrepare   bool
	}{
		{"temurin", "OpenJDK21U-jdk_x64_windows_hotspot_21.0.13.1.zip", false}, // 没有 build 分隔符
		{"zulu", "zulu21.54.201-ca-jdk21.0.13.1-win_x64.zip", true},            // foojay 没给 java_version
		{"kona", "TencentKona-21.b1_jdk_windows-x86_64_signed.zip", false},     // 版本段没有点分的小版本
		{"dragonwell", "Alibaba_Dragonwell_Standard__x64_windows.zip", false},  // 版本段为空
	}
	for _, c := range cases {
		p := profileOf(c.distro)
		pkg := Package{Filename: c.file, Architecture: "x64"}
		var err error
		if c.viaPrepare {
			err = p.Prepare([]Package{pkg})
		} else {
			_, err = p.ReleaseName(pkg)
		}
		if err == nil {
			t.Errorf("%s %s: 应当报错", c.distro, c.file)
			continue
		}
		if !strings.Contains(err.Error(), c.file) || !strings.Contains(err.Error(), "升级 jvm") {
			t.Errorf("%s %s: 错误信息应带文件名并提示升级: %v", c.distro, c.file, err)
		}
	}
}

// TestPrepareZulu 覆盖 zulu 的预处理: build 号取自己的 java_version, 缺失时向同一 Java 版本的
// 兄弟条目借; 两边都没有就不带 build; 借不出来 (兄弟里有两个 build 号) 或 java_version 与
// 文件名对不上都报错。
func TestPrepareZulu(t *testing.T) {
	const old, full = "zulu11.86.21-ca-jdk11.0.30-win_x64.zip", "zulu11.86.19-ca-jdk11.0.30-win_x64.zip"
	cases := []struct {
		name    string
		pkgs    []Package
		want    map[string]string // 文件名 → JavaBuild
		wantErr string
	}{
		{
			name: "自己有 build 就用自己的",
			pkgs: []Package{mkPkg("a", old, "11.0.30+7", 11, "lts")},
			want: map[string]string{old: "+7"},
		},
		{
			name: "缺 build 的向兄弟条目借",
			pkgs: []Package{mkPkg("a", old, "11.0.30", 11, "lts"), mkPkg("b", full, "11.0.30+7", 11, "lts")},
			want: map[string]string{old: "+7", full: "+7"},
		},
		{
			name: "兄弟条目里有两个 build 号, 无法确定",
			pkgs: []Package{mkPkg("a", old, "11.0.30", 11, "lts"), mkPkg("b", full, "11.0.30+7", 11, "lts"),
				mkPkg("c", "zulu11.86.23-ca-jdk11.0.30-win_x64.zip", "11.0.30+9", 11, "lts")},
			wantErr: "2 个不同的 build 号",
		},
		{
			name: "谁都没有 build 号",
			pkgs: []Package{mkPkg("a", "zulu13.27.9-ca-jdk13-win_x64.zip", "13", 13, "mts")},
			want: map[string]string{"zulu13.27.9-ca-jdk13-win_x64.zip": ""},
		},
		{
			name: "java_version 压掉末尾的零是允许的",
			pkgs: []Package{mkPkg("a", "zulu17.28.13-ca-jdk17.0.0-win_x64.zip", "17+35", 17, "lts")},
			want: map[string]string{"zulu17.28.13-ca-jdk17.0.0-win_x64.zip": "+35"},
		},
		{
			name:    "java_version 与文件名对不上",
			pkgs:    []Package{mkPkg("a", old, "11.0.31+11", 11, "lts")},
			wantErr: "对不上",
		},
		{
			name:    "foojay 没给 java_version",
			pkgs:    []Package{mkPkg("a", old, "", 11, "lts")},
			wantErr: "对不上",
		},
		{
			name:    "文件名里认不出 Java 版本",
			pkgs:    []Package{mkPkg("a", "zulu1.8.0_66-8.11.0.1-win64.zip", "1.8.0_66", 8, "lts")},
			wantErr: "认不出 Java 版本",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := prepareZulu(c.pkgs)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("应报错含 %q, got %v", c.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("prepareZulu: %v", err)
			}
			for _, pkg := range c.pkgs {
				if pkg.JavaBuild != c.want[pkg.Filename] {
					t.Errorf("%s: JavaBuild = %q, want %q", pkg.Filename, pkg.JavaBuild, c.want[pkg.Filename])
				}
			}
		})
	}
}

// temurinTagDrift 是 Adoptium 重传过二进制的包: 列表里同一个文件名有两个条目, 一个 tag 与
// 名字相符 (jdk8u342-b07), 一个多出 ".1" (jdk8u342-b07.1), 两者字节数不同。Adoptium API 的
// release_name 没有跟着变 (legacy 标准答案: Resolve(jdk8u342-b07) 返回这个名字与原 tag 的包),
// 所以名字不用例外; 去重时 preferTemurin 留下 tag 相符的那条。
var temurinTagDrift = map[string]string{
	"OpenJDK8U-jdk_x64_windows_hotspot_8u302b08.zip": "jdk8u302-b08.1",
	"OpenJDK8U-jdk_x64_windows_hotspot_8u342b07.zip": "jdk8u342-b07.1",
}

// TestTemurinTagNames 用录下来的直链 tag 核对 temurin 的命名: 列表接口拿不到 tag, 名字是从
// 文件名推的, 这里逐条验证"文件名推出来的名字"与"直链 tag 里的名字"一致 (8 线的 tag 是
// jdk8u514-b01, 其余是 jdk-21.0.13.1+2)。允许的例外只有两类: temurinRespins 里的重发包
// (名字查表) 与 temurinTagDrift 里的重传条目 (tag 多 .1)。重传的条目去重时必须输给 tag 相符的
// 那条——legacy 装的是原包, 校验和也对得上原包。再出现别的不一致, 说明 Adoptium 又重发了包,
// 要补表; 表里的文件名不在夹具里了要删表。
func TestTemurinTagNames(t *testing.T) {
	p := profileOf("temurin")
	legacy := map[string]oracleAsset{}
	of := loadOracle(t, "x64", "temurin")
	for _, om := range of.Majors {
		if om.Latest.Name != "" {
			legacy[om.Latest.Name] = om.Latest
		}
		for _, v := range om.Versions {
			legacy[v.Name] = v
		}
	}
	for name, rec := range of.Roundtrip {
		if rec.Asset != nil {
			legacy[name] = *rec.Asset
		}
	}
	seen := map[string]bool{}
	for _, arch := range parityArches {
		pkgs := loadPackages(t, gaFixture("temurin", arch))
		details := loadIDs(t, arch)
		entries, err := indexEntries(p, pkgs, details)
		if err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
		nameOfFile, chosenTag := map[string]string{}, map[string]string{}
		for _, e := range entries {
			nameOfFile[e.Filename] = e.Name
			chosenTag[e.Filename] = tagOf(details[e.ID].DirectDownloadURI)
		}
		for _, pkg := range pkgs {
			d, ok := details[pkg.ID]
			if !ok {
				t.Errorf("temurin/%s: %s 没有录 /ids 详情", arch, pkg.Filename)
				continue
			}
			if _, respin := temurinRespins[pkg.Filename]; respin {
				continue // TestTemurinRespins 核对
			}
			name, ok := nameOfFile[pkg.Filename]
			if !ok {
				continue // 没通过归类的条目
			}
			want := temurinTagOf(name)
			tag := tagOf(d.DirectDownloadURI)
			if tag == want {
				continue
			}
			if drift, listed := temurinTagDrift[pkg.Filename]; !listed || drift != tag {
				t.Errorf("temurin/%s: %s 由文件名推出 %q (tag 应为 %s), 直链 tag 却是 %q",
					arch, pkg.Filename, name, want, tag)
				continue
			}
			// 重传的条目: 记下见过了, 并要求去重留下的是 tag 相符的原包。
			seen[pkg.Filename] = true
			if chosenTag[pkg.Filename] != want {
				t.Errorf("temurin/%s: %s 去重后留下的是 tag 为 %q 的条目, 应留 tag 与名字相符的 %q",
					arch, pkg.Filename, chosenTag[pkg.Filename], want)
			}
			got, ok := legacy[name]
			if !ok || legacyFile(got.File) != pkg.Filename {
				t.Errorf("temurin/%s: 重传包 %s 的名字 %q 应与 legacy 一致 (%s), legacy 标准答案里是 %+v",
					arch, pkg.Filename, name, pkg.Filename, got)
			}
		}
	}
	for file := range temurinTagDrift {
		if !seen[file] {
			t.Errorf("temurinTagDrift 里的 %s 不在夹具里, 请核实后删表", file)
		}
	}
}

func TestTemurinRespins(t *testing.T) {
	const arch = "x64"
	details := loadIDs(t, arch)
	legacy := map[string]oracleAsset{}
	of := loadOracle(t, arch, "temurin")
	for _, om := range of.Majors {
		if om.Latest.Name != "" {
			legacy[om.Latest.Name] = om.Latest
		}
		for _, v := range om.Versions {
			legacy[v.Name] = v
		}
	}
	byFile := map[string]Package{}
	for _, pkg := range loadPackages(t, gaFixture("temurin", arch)) {
		byFile[pkg.Filename] = pkg
	}
	for file, name := range temurinRespins {
		pkg, ok := byFile[file]
		if !ok {
			t.Errorf("temurinRespins 里的 %s 不在夹具里, 请核实后删表", file)
			continue
		}
		d, ok := details[pkg.ID]
		if !ok {
			t.Fatalf("%s 没有录 /ids 详情", file)
		}
		if tag := tagOf(d.DirectDownloadURI); tag != "jdk-"+name {
			t.Errorf("%s 的直链 tag 是 %q, 表里的名字是 %q", file, tag, name)
		}
		got, ok := legacy[name]
		switch {
		case !ok:
			t.Errorf("legacy 标准答案里没有 %s, 例外表的依据不成立", name)
		case got.Checksum == "" || !strings.EqualFold(got.Checksum, d.Checksum):
			t.Errorf("%s 的校验和: legacy %q, foojay %q", name, got.Checksum, d.Checksum)
		}
		if original := strings.TrimSuffix(name, ".1"); strings.HasSuffix(name, ".1") && legacy[original].Name != "" {
			t.Errorf("原包 %s 还在 legacy 的列表里, %s 就不是重发包", original, name)
		}
	}
}

// TestOrderKey 覆盖发行版特有的排序归一化。
func TestOrderKey(t *testing.T) {
	cases := []struct{ distro, name, want string }{
		{"microsoft", "17.35.1", "17.0.0"},
		{"microsoft", "17.0.21.1-1", "17.0.21.1-1"},
		{"semeru", "8u482-b08_openj9-0.57.0", "8.0.482+08_openj9-0.57.0"},
		{"semeru", "8u482-b08.1_openj9-0.57.0", "8.0.482+08.1_openj9-0.57.0"},
		{"semeru", "8.0.512.0", "8.0.512.0"},
		{"semeru", "21.0.13.0", "21.0.13.0"},
		{"temurin", "jdk8u514-b01", "jdk8u514-b01"},
	}
	for _, c := range cases {
		if got := orderKey(profileOf(c.distro), c.name); got != c.want {
			t.Errorf("%s OrderKey(%q) = %q, want %q", c.distro, c.name, got, c.want)
		}
	}
}

func TestTagOf(t *testing.T) {
	cases := []struct{ uri, want string }{
		{"https://github.com/ibmruntimes/semeru11-binaries/releases/download/jdk-11.0.30%2B7.1_openj9-0.57.0/ibm-semeru-open-jdk_x64_windows_11.0.30.1.zip", "jdk-11.0.30+7.1_openj9-0.57.0"},
		{"https://github.com/Tencent/TencentKona-8/releases/download/8.0.11-GA/TencentKona8.0.11.b2_jdk_windows-x86_64_8u345_signed.zip", "8.0.11-GA"},
		{"https://download.oracle.com/graalvm/21/archive/graalvm-jdk-21.0.12_windows-x64_bin.zip", ""},
		{"https://github.com/adoptium/temurin21-binaries/releases/download/only-three/parts/file.zip", ""},
		{"", ""},
		{"::not a url", ""},
	}
	for _, c := range cases {
		if got := tagOf(c.uri); got != c.want {
			t.Errorf("tagOf(%q) = %q, want %q", c.uri, got, c.want)
		}
	}
}

func TestListURL(t *testing.T) {
	got := profileOf("temurin").listURL("x64", "")
	want := discoBase + "/packages?architecture=x64&archive_type=zip&distro=temurin&operating_system=windows&package_type=jdk&release_status=ga"
	if got != want {
		t.Errorf("temurin listURL = %q, want %q", got, want)
	}
	// EA 挂在 temurin 名下, 按大版本列
	got = profileOf("temurin-ea").listURL("aarch64", "28")
	want = discoBase + "/packages?architecture=aarch64&archive_type=zip&distro=temurin&operating_system=windows&package_type=jdk&release_status=ea&version=28"
	if got != want {
		t.Errorf("temurin-ea listURL = %q, want %q", got, want)
	}
}

func TestEaProbeMajors(t *testing.T) {
	if got := eaProbeMajors(27); !slices.Equal(got, []int{28, 29}) {
		t.Errorf("eaProbeMajors(27) = %v, want [28 29]", got)
	}
}

// TestProfileDecls 核对 profile 表本身的几条不变量: 发行版名与顺序 (即各处列举发行版的顺序,
// 名字与 legacy 的目录前缀逐字一致); 每张 profile 都声明了归类与命名; 校验和来源的必填项。
func TestProfileDecls(t *testing.T) {
	want := []string{"temurin", "temurin-ea", "corretto", "microsoft", "zulu", "liberica", "graalvm", "dragonwell", "kona", "semeru"}
	names := make([]string, 0, len(profiles))
	for _, p := range profiles {
		names = append(names, p.Name)
		if p.Classify == nil || p.ReleaseName == nil {
			t.Errorf("%s: 缺 Classify 或 ReleaseName", p.Name)
		}
		if p.Distribution == "" || p.DisplayName == "" || (p.ReleaseStatus != "ga" && p.ReleaseStatus != "ea") {
			t.Errorf("%s: 声明不完整: %+v", p.Name, p)
		}
		for _, s := range p.Checksum {
			switch s.Kind {
			case checksumURI:
				if s.Format == "" {
					t.Errorf("%s: 来源 %v 缺格式", p.Name, s)
				}
			case checksumSidecar:
				if s.Format == "" || s.Suffix == "" {
					t.Errorf("%s: 来源 %v 缺格式或后缀", p.Name, s)
				}
			case checksumIndex:
				if s.Index == "" {
					t.Errorf("%s: 来源 %v 缺索引名", p.Name, s)
				}
			}
			if s.Algo != "sha256" && s.Algo != "sha1" && s.Algo != "md5" {
				t.Errorf("%s: 来源 %v 的算法 %q 不合法", p.Name, s, s.Algo)
			}
		}
	}
	if !slices.Equal(names, want) {
		t.Errorf("profiles 的发行版 = %v, want %v", names, want)
	}
}
