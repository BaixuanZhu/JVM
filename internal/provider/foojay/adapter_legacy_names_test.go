package foojay

import (
	"strings"
	"testing"

	"jvm/internal/app"
)

// TestResolveLegacyNameHint: 输入切换到 foojay 之前的老写法 (对照表里有) 时, 错误里直接给出新写法与安装命令——
// .jvmrc 里留着老写法的人靠这一句知道该改成什么。
func TestResolveLegacyNameHint(t *testing.T) {
	tests := []struct {
		distro, old, want string
	}{
		{"kona", "8.0.11", "8.0.11.b2"},
		{"dragonwell", "21.0.13.1.14+2", "21.0.13.1.14.2"},
	}
	for _, tt := range tests {
		t.Run(tt.distro+"@"+tt.old, func(t *testing.T) {
			a := newAdapter(newFakeNet(t), profileOf(tt.distro))
			_, err := a.Resolve(app.VersionSpec{Distro: tt.distro, Version: tt.old})
			if err == nil {
				t.Fatalf("老写法 %s@%s 不该再解析成功", tt.distro, tt.old)
			}
			for _, want := range []string{tt.want, "jvm install " + tt.distro + "@" + tt.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("错误应提示 %q, 实际: %v", want, err)
				}
			}
		})
	}
}

// TestLegacyReleaseNames 守住 internal/app 的老写法对照表与夹具一致: 从夹具按文件重新算一遍 legacy 的名字在新结果里
// 叫什么, 与表逐条比对——多一条、少一条、写错一条都失败。表是 2026-12-05 从同一批夹具生成的, 这条测试防止之后
// 两边各自改动。
func TestLegacyReleaseNames(t *testing.T) {
	// parityOne 会给白名单条目累加命中次数, TestParityOffline 靠它核实"每条白名单这次都命中了"; 这里多跑一遍
	// parityOne 不能替它把计数抬高, 所以进出时都清零。
	resetHits := func() {
		for i := range whitelist {
			whitelist[i].hits = 0
		}
		for i := range fileWhitelist {
			fileWhitelist[i].hits = 0
		}
		for i := range lostByNameDecision {
			lostByNameDecision[i].hits = 0
		}
	}
	resetHits()
	defer resetHits()

	got := map[string]map[string]string{}
	for _, arch := range parityArches {
		for _, p := range profiles {
			for _, it := range parityOne(t, p, arch).namesRenamed {
				m := got[p.Name]
				if m == nil {
					m = map[string]string{}
					got[p.Name] = m
				}
				if other, ok := m[it.legacy]; ok && other != it.current {
					t.Fatalf("%s %s: 两个架构的改名不一致: %s 与 %s", p.Name, it.legacy, other, it.current)
				}
				m[it.legacy] = it.current
			}
		}
	}
	for _, w := range lostByNameDecision {
		if got[w.distro] == nil {
			got[w.distro] = map[string]string{}
		}
		got[w.distro][w.legacy] = w.keeps
	}

	want := app.LegacyReleaseNames()
	if len(got) != len(want) {
		t.Fatalf("对照表里的发行版 = %v, 夹具算出来的是 %v", sortedKeys(want), sortedKeys(got))
	}
	for distro, m := range got {
		w := want[distro]
		if w == nil {
			t.Fatalf("对照表里没有 %s, 夹具算出来 %d 条", distro, len(m))
		}
		for old, renamed := range m {
			if w[old] != renamed {
				t.Errorf("对照表: %s %s → %q, 夹具算出来是 %q", distro, old, w[old], renamed)
			}
		}
		for old := range w {
			if _, ok := m[old]; !ok {
				t.Errorf("对照表里的 %s %s 在夹具里对不上 (多出来的一条)", distro, old)
			}
		}
	}
}
