package foojay

import (
	"cmp"
	"fmt"
	"sort"
	"strings"

	"jvm/internal/app"
)

// entry 是一个通过归类的列表项加上 profile 算出的名字, 是归并的输入。
type entry struct {
	Package
	Detail Detail // /ids 的详情; 没取详情时为零值
	Name   string // ReleaseName, 目录命名用的版本号
	Order  string // OrderKey(Name)
	Major  int    // app.MajorOfVersion(Name)
}

// indexEntries 用 profile 把列表变成 entry 切片: 只留通过归类的条目, 算出名字, 并按名字
// 去重 (同名多包只留一条, 规则见 preferEntry)。名字只由列表项自己推出, 不读 details——
// details (id → /ids 详情) 只用来给 entry 挂上详情 (同名去重与校验和要用), 没有详情时传 nil。
// zulu 缺 build 号的条目要在 Prepare 里向同批的兄弟条目借。推不出名字、或名字推出的大版本与
// foojay 的 major_version 不一致, 都报错——说明命名规则或上游数据有问题, 不猜。
//
// 三段依次是 acceptPackages → buildEntries → dedupeByName。适配器 (adapter.go) 分段调用:
// 它要留住去重之前的条目, Resolve 时才能把同名候选的详情都取回来再选 (见 candidates)。
func indexEntries(p *profile, pkgs []Package, details map[string]Detail) ([]entry, error) {
	accepted, err := acceptPackages(p, pkgs)
	if err != nil {
		return nil, err
	}
	entries, err := buildEntries(p, accepted, details)
	if err != nil {
		return nil, err
	}
	return dedupeByName(p, entries), nil
}

// acceptPackages 是 indexEntries 的第一段: 只留通过归类的条目, 再让 profile 整批预处理一遍
// (Prepare 就地改写派生字段, 如 zulu 的 JavaBuild)。返回的切片与入参不共享底层数组。
func acceptPackages(p *profile, pkgs []Package) ([]Package, error) {
	accepted := make([]Package, 0, len(pkgs))
	for _, pkg := range pkgs {
		if p.Accept(pkg) {
			accepted = append(accepted, pkg)
		}
	}
	if p.Prepare != nil {
		if err := p.Prepare(accepted); err != nil {
			return nil, err
		}
	}
	return accepted, nil
}

// buildEntries 是 indexEntries 的第二段: 给每个通过归类的条目算出名字与排序键, 按条目 id 从
// details 挂上详情 (没有就是零值), 并核对名字推出的大版本与 foojay 给的一致。
func buildEntries(p *profile, accepted []Package, details map[string]Detail) ([]entry, error) {
	out := make([]entry, 0, len(accepted))
	for _, pkg := range accepted {
		name, err := p.ReleaseName(pkg)
		if err != nil {
			return nil, err
		}
		major := app.MajorOfVersion(name)
		if major != pkg.MajorVersion {
			return nil, fmt.Errorf("%s 的版本名 %q 推出大版本 %d, 与 foojay 给的 major_version %d 不一致",
				pkg.Filename, name, major, pkg.MajorVersion)
		}
		out = append(out, namedEntry(p, pkg, name, details[pkg.ID]))
	}
	return out, nil
}

// namedEntry 由列表项与它已算出的名字拼出 entry; major 取自名字。
func namedEntry(p *profile, pkg Package, name string, d Detail) entry {
	return entry{Package: pkg, Detail: d, Name: name, Order: orderKey(p, name), Major: app.MajorOfVersion(name)}
}

// candidates 返回 accepted 里名字等于 name 的全部条目: 去重之前的集合, 不带详情, 先后同列表。
// Resolve 的精确匹配用它——同名多包时要把每个候选的详情都取回来再选 (见 preferEntry),
// 只拿去重之后的结果会漏掉带校验和的那个候选。accepted 必须是整批过了 Prepare 的条目
// (acceptPackages 的结果): 名字依赖同批兄弟条目的发行版 (zulu 借 build 号) 要靠它。
// 推不出名字的条目不在结果里: 那种错误在列表加载时 (buildEntries) 已经整批报过了。
func candidates(accepted []Package, p *profile, name string) []entry {
	var out []entry
	for _, pkg := range accepted {
		if got, err := p.ReleaseName(pkg); err == nil && got == name {
			out = append(out, namedEntry(p, pkg, got, Detail{}))
		}
	}
	return out
}

// orderKey 返回排序前的归一化结果; profile 没有特例时原样。
func orderKey(p *profile, name string) string {
	if p.OrderKey == nil {
		return name
	}
	return p.OrderKey(name)
}

// dedupeByName 让 entry 按名字唯一, 保持原有的先后无关紧要 (归并前都会排序)。
// 同一个文件挂在两个 tag 下 (semeru 的 8u352-b08 与 8u352-b08-openj9) 名字相同, 合成一条。
func dedupeByName(p *profile, entries []entry) []entry {
	kept := map[string]*entry{}
	var order []string
	for i := range entries {
		e := &entries[i]
		if prev, ok := kept[e.Name]; ok {
			kept[e.Name] = preferEntry(p, prev, e)
			continue
		}
		kept[e.Name] = e
		order = append(order, e.Name)
	}
	out := make([]entry, 0, len(order))
	for _, name := range order {
		out = append(out, *kept[name])
	}
	return out
}

// preferEntry 决定同名多包留哪一条。profile 有偏好 (Prefer) 时以它为先 (graalvm 取 archive
// 托管的那条); 否则先留内联校验和非空的, 再留文件名自然序更大的 (后来的重建, 如
// zulu11.86.21 对 zulu11.86.19), 仍相等留直链字典序小的, 保证结果确定。
// "先留带校验和的"对 zulu 是有意为之: 它同一个版本名下的多个包里, foojay 没给校验和的那条要么是
// 同一 Java 版本的另一次构建, 要么是同一文件的另一个名字。没有详情时 (ListVersions 这类只要名字的
// 路径) 退到文件名自然序, 所以 Resolve 路径必须把同名条目的详情都取回来再选。
func preferEntry(p *profile, a, b *entry) *entry {
	if p.Prefer != nil {
		if got := p.Prefer(a, b); got != nil {
			return got
		}
	}
	if (a.Detail.Checksum != "") != (b.Detail.Checksum != "") {
		if a.Detail.Checksum != "" {
			return a
		}
		return b
	}
	if c := compareNatural(a.Filename, b.Filename); c != 0 {
		if c > 0 {
			return a
		}
		return b
	}
	if a.Detail.DirectDownloadURI <= b.Detail.DirectDownloadURI {
		return a
	}
	return b
}

// majors 返回有包的大版本 (升序) 与 LTS 标记。LTS 取该大版本最新那个包的 term_of_support
// (foojay 的取值是 lts / sts / mts), 不看维护状态, 不设下限 (用户决定 D9: 有包就列)。
func majors(entries []entry) []app.Release {
	byMajor := map[int]bool{}
	for _, e := range entries {
		byMajor[e.Major] = true
	}
	out := make([]app.Release, 0, len(byMajor))
	for major := range byMajor {
		top := latest(entries, major)
		out = append(out, app.Release{Major: major, LTS: top != nil && top.TermOfSupport == "lts"})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Major < out[j].Major })
	return out
}

// latest 返回某大版本里最新的 entry, 没有返回 nil。
func latest(entries []entry, major int) *entry {
	vers := versions(entries, major)
	if len(vers) == 0 {
		return nil
	}
	return &vers[0]
}

// latestPrefix 返回某大版本里以 prefix 为段边界前缀的最新 entry, 没有返回 nil。
// 沿用 versions 的排序键与 app.CompareVersions 口径, 保证与纯大版本路径选最新的规则一致。
func latestPrefix(entries []entry, major int, prefix string) *entry {
	for _, e := range versions(entries, major) {
		if app.HasVersionPrefix(e.Name, prefix) {
			hit := e
			return &hit
		}
	}
	return nil
}

// versions 返回某大版本降序排列的 entry (新的在前)。
func versions(entries []entry, major int) []entry {
	out := make([]entry, 0, len(entries))
	for _, e := range entries {
		if e.Major == major {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return compareEntry(&out[i], &out[j]) > 0 })
	return out
}

// compareEntry 比较两个 entry 的新旧, 返回正数表示 a 更新。先比排序键 (app.CompareVersions),
// 相等再比文件名的自然序 (同名多包里文件名更大的通常是后来的重建), 仍相等比名字的降序,
// 最后比直链, 保证排序结果确定。
func compareEntry(a, b *entry) int {
	if c := app.CompareVersions(a.Order, b.Order); c != 0 {
		return c
	}
	if c := compareNatural(a.Filename, b.Filename); c != 0 {
		return c
	}
	if c := strings.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return strings.Compare(b.Detail.DirectDownloadURI, a.Detail.DirectDownloadURI)
}

// compareNatural 按自然序比较两个字符串: 连续的数字按数值比较, 其余按字节比较。
// 用于同名多包的决胜——"zulu8.44.0.11" 大于 "zulu8.44.0.9", 纯字典序会判反。
func compareNatural(a, b string) int {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		ca, cb := a[i], b[j]
		if isDigit(ca) && isDigit(cb) {
			si, sj := i, j
			for i < len(a) && isDigit(a[i]) {
				i++
			}
			for j < len(b) && isDigit(b[j]) {
				j++
			}
			na := strings.TrimLeft(a[si:i], "0")
			nb := strings.TrimLeft(b[sj:j], "0")
			if len(na) != len(nb) {
				return cmp.Compare(len(na), len(nb))
			}
			if c := strings.Compare(na, nb); c != 0 {
				return c
			}
			continue
		}
		if ca != cb {
			return cmp.Compare(ca, cb)
		}
		i++
		j++
	}
	return cmp.Compare(len(a)-i, len(b)-j)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
