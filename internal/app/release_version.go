package app

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// releaseVersionRE 匹配 jvm 自身的发版号: 三段数字的主版本号, 可选的 "-" 与预发布后缀 (v 前缀可有可无)。
var releaseVersionRE = regexp.MustCompile(`^[vV]?(\d+)\.(\d+)\.(\d+)(?:-(.+))?$`)

// devDistanceRE 匹配 git describe 给开发构建的后缀: 提交距离-g短哈希, 可再带 -dirty (如 0.18.2-13-g9738b12-dirty)。
var devDistanceRE = regexp.MustCompile(`^(\d+)-g[0-9a-f]+(?:-dirty)?$`)

// releaseVersion 是解析后的发版号。
type releaseVersion struct {
	major, minor, patch int

	// pre 是 "-" 之后的预发布后缀; 空表示正式版。
	pre string

	// dev 是 git describe 后缀里的提交距离, > 0 表示这是某个 tag 之后的开发构建 (比那个 tag 的发版号新)。
	dev int
}

// rank 给出三类的先后: 预发布版 0 < 正式版 1 < tag 之后的开发构建 2。
func (v releaseVersion) rank() int {
	switch {
	case v.dev > 0:
		return 2
	case v.pre != "":
		return 0
	}
	return 1
}

// CompareReleaseVersions 按 SemVer 比较 jvm 自身的两个版本号, 返回 -1/0/1 (a<b / a==b / a>b)。
//
// 只给发版号用: ldflags 注入的 Version 与 GitHub 的 tag, 如 "0.19.0" / "0.19.0-beta.1" (v 前缀可有可无)。
// JDK 版本号的比较用 CompareVersions, 两者规则不同, 不要混用:
//   - 主版本号、次版本号、修订号三段按数字比; 相同时正式版大于预发布版;
//   - 两个预发布版按 SemVer 的规则逐个比较 "." 分隔的标识符 (纯数字的比大小, 其余比字典序, 数字小于字母;
//     都相同时标识符少的更小): alpha < beta < rc, beta.1 < beta.2;
//   - tag 之后的开发构建 (git describe 的 "0.18.2-13-g9738b12") 比那个 tag 的发版号新, 彼此按提交距离比。
//     这个后缀长得像预发布版, 但它是 tag 之后的东西, 开发构建不该被提示"升级"到更旧的 tag。
//
// 解析不了的输入 (不是三段数字开头) 退回 CompareVersions, 与引入本函数之前一致。纯函数。
func CompareReleaseVersions(a, b string) int {
	va, oka := parseReleaseVersion(a)
	vb, okb := parseReleaseVersion(b)
	if !oka || !okb {
		return CompareVersions(stripV(a), stripV(b))
	}
	for _, c := range []int{
		cmp.Compare(va.major, vb.major),
		cmp.Compare(va.minor, vb.minor),
		cmp.Compare(va.patch, vb.patch),
	} {
		if c != 0 {
			return c
		}
	}
	if ra, rb := va.rank(), vb.rank(); ra != rb {
		return cmp.Compare(ra, rb)
	}
	switch {
	case va.dev > 0:
		return cmp.Compare(va.dev, vb.dev)
	case va.pre != "":
		return comparePreRelease(va.pre, vb.pre)
	}
	return 0
}

// stripV 去掉开头的 v / V 前缀 (发版号的 tag 带它)。
func stripV(s string) string {
	return strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
}

// parseReleaseVersion 解析发版号; 不是三段数字开头时 ok 为 false。纯函数。
func parseReleaseVersion(s string) (releaseVersion, bool) {
	m := releaseVersionRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return releaseVersion{}, false
	}
	v := releaseVersion{pre: m[4]}
	v.major, _ = strconv.Atoi(m[1])
	v.minor, _ = strconv.Atoi(m[2])
	v.patch, _ = strconv.Atoi(m[3])
	if d := devDistanceRE.FindStringSubmatch(v.pre); d != nil {
		v.dev, _ = strconv.Atoi(d[1])
		v.pre = ""
	}
	return v, true
}

// comparePreRelease 按 SemVer 的规则比较两个预发布后缀 (都不为空), 返回 -1/0/1。纯函数。
func comparePreRelease(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		an, aErr := strconv.Atoi(as[i])
		bn, bErr := strconv.Atoi(bs[i])
		switch {
		case aErr == nil && bErr == nil:
			if an != bn {
				return cmp.Compare(an, bn)
			}
		case aErr == nil: // 数字标识符小于字母标识符
			return -1
		case bErr == nil:
			return 1
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	return cmp.Compare(len(as), len(bs)) // 前缀相同时标识符少的更小
}
