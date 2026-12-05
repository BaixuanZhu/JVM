package foojay

import (
	"jvm/internal/app"
	"jvm/internal/provider"
)

// init 给每张 profile 建一个适配器并注册: 发行版名与切换之前的 legacy 适配器一致 (目录前缀、distro@ 语法、
// provider.Get 的键都不变)。只建实例、不发请求, 列表在各适配器第一次被查询时才取。
//
// temurin-ea 探测 EA 大版本要的 GA 清单取自一个固定成 x64 的 temurin 实例 (见 WithGAMajors): 它不注册,
// provider.ConfigureAll 改不到它的架构。
func init() {
	gaProfile := profileOf("temurin")
	if gaProfile == nil {
		panic("foojay: profiles 里没有 temurin (EA 探测要的 GA 清单取自它)")
	}
	ga := NewAdapter(gaProfile, nil)
	ga.Configure(app.ArchX64, "")
	for _, p := range profiles {
		if p.ReleaseStatus == "ea" {
			provider.Register(NewAdapter(p, nil, WithGAMajors(ga.Available)))
			continue
		}
		provider.Register(NewAdapter(p, nil))
	}
}
