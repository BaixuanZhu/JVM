package app

import (
	"regexp"
	"strings"
)

// legacyDragonwell11Re 匹配切换到 foojay 之前 dragonwell 11 线的老写法: 恰好四段 (11.a.b.c), 没有 build 段。
// 新写法是五段 (11.a.b.c.build), 见 legacyReleaseNames 里 dragonwell 的 11 线条目。
var legacyDragonwell11Re = regexp.MustCompile(`^11\.\d+\.\d+\.\d+$`)

// LegacyReleaseNames 返回老写法对照表的副本 (发行版 → 老写法 → 新写法), 供测试与要遍历它的调用方用。纯函数。
func LegacyReleaseNames() map[string]map[string]string {
	out := make(map[string]map[string]string, len(legacyReleaseNames))
	for distro, m := range legacyReleaseNames {
		c := make(map[string]string, len(m))
		for old, renamed := range m {
			c[old] = renamed
		}
		out[distro] = c
	}
	return out
}

// UnmappedLegacyReleaseName 报告某发行版的某个版本名是不是「看起来是切换到 foojay 之前的老写法, 却不在对照表里」。
//
// 只认形状上一眼可辨的两种: semeru 的名字里带 "-openj9-" (新写法一律是 "_openj9-"), dragonwell 11 线恰好四段
// (新写法五段)。dragonwell 其余线与 kona 的老写法和新写法形状相同, 认不出来, 只能靠对照表。
//
// 用途: 对照表里的老写法由 junction.MigrateLegacyDirs 在启动时自动改名; 这里认出的是表里没有的 (切换之后又用
// 旧版 jvm 装的), 不动它们, 由 doctor 提示重装。纯函数。
func UnmappedLegacyReleaseName(distro, version string) bool {
	if _, ok := LegacyReleaseName(distro, version); ok {
		return false
	}
	switch distro {
	case "semeru":
		return strings.Contains(version, "-openj9-")
	case "dragonwell":
		return legacyDragonwell11Re.MatchString(version)
	}
	return false
}
