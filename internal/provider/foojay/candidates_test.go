package foojay

import (
	"slices"
	"testing"
)

// TestCandidates 覆盖去重之前的同名候选 (Resolve 精确匹配的输入)。数据取自
// TestIndexEntriesZuluSameName 与 TestIndexEntriesSameFileTwoTags 的真实形态: zulu 的同一个
// Java 版本有两次构建, 只有较早那次带内联校验和; semeru 的同一个 zip 挂在两个 tag 下。
func TestCandidates(t *testing.T) {
	const cdn = "https://cdn.azul.com/zulu/bin/"
	files := map[string]string{
		"newer": "zulu17.64.17-ca-jdk17.0.18-win_x64.zip",
		"older": "zulu17.64.15-ca-jdk17.0.18-win_x64.zip",
		"r19":   "zulu17.66.19-ca-jdk17.0.19-win_x64.zip",
		"fx":    "zulu17.64.17-ca-fx-jdk17.0.18-win_x64.zip",
	}
	zulu := profileOf("zulu")
	pkgs := []Package{
		mkPkg("newer", files["newer"], "17.0.18", 17, "lts"),
		mkPkg("older", files["older"], "17.0.18+8", 17, "lts"),
		mkPkg("r19", files["r19"], "17.0.19+10", 17, "lts"),
		mkPkg("fx", files["fx"], "17.0.18+8", 17, "lts"),
	}
	accepted, err := acceptPackages(zulu, pkgs)
	if err != nil {
		t.Fatalf("acceptPackages: %v", err)
	}

	got := candidates(accepted, zulu, "17.0.18+8")
	// 两条同名候选都在 (一条带内联校验和、一条不带), 先后同列表; fx 变体已被归类拒掉。
	if ids := entryIDs(got); !slices.Equal(ids, []string{"newer", "older"}) {
		t.Errorf("zulu 17.0.18+8 的候选 = %v, want [newer older]", ids)
	}
	for _, e := range got {
		if e.Name != "17.0.18+8" || e.Major != 17 || e.Detail != (Detail{}) {
			t.Errorf("候选应带名字与大版本、不带详情, got %+v", e)
		}
	}
	// 只有一条同名条目时就是它自己; 没有时为空。
	if ids := entryIDs(candidates(accepted, zulu, "17.0.19+10")); !slices.Equal(ids, []string{"r19"}) {
		t.Errorf("zulu 17.0.19+10 的候选 = %v, want [r19]", ids)
	}
	if ids := entryIDs(candidates(accepted, zulu, "17.0.20+9")); len(ids) != 0 {
		t.Errorf("没有同名条目时应为空, got %v", ids)
	}

	// 候选补上详情后按 indexEntries 的同一规则去重, 选中的包必须与 indexEntries(带详情) 一致。
	details := map[string]Detail{
		"older": mkDetail(cdn+files["older"], "bbbb"),
		"r19":   mkDetail(cdn+files["r19"], "cccc"),
	}
	whole, err := indexEntries(zulu, pkgs, details)
	if err != nil {
		t.Fatalf("indexEntries: %v", err)
	}
	for _, name := range []string{"17.0.18+8", "17.0.19+10"} {
		cands := candidates(accepted, zulu, name)
		for i := range cands {
			cands[i].Detail = details[cands[i].ID]
		}
		chosen := dedupeByName(zulu, cands)
		var want *entry
		for i := range whole {
			if whole[i].Name == name {
				want = &whole[i]
			}
		}
		if len(chosen) != 1 || want == nil || chosen[0].ID != want.ID {
			t.Errorf("%s: 候选去重选 %v, indexEntries 选 %v", name, entryIDs(chosen), entryIDs(whole))
		}
	}
	if chosen := dedupeByName(zulu, got); len(chosen) != 1 || chosen[0].ID != "newer" {
		t.Errorf("不带详情时按文件名自然序选, got %v", entryIDs(chosen))
	}

	// semeru: 同一个文件挂在两个 tag 下, 名字相同。
	semeru := profileOf("semeru")
	file := "ibm-semeru-open-jdk_x64_windows_8u352b08_openj9-0.35.0.zip"
	accepted, err = acceptPackages(semeru, []Package{
		mkPkg("u", file, "8.0.352+8", 8, "lts"),
		mkPkg("h", file, "8.0.352+8", 8, "lts"),
	})
	if err != nil {
		t.Fatalf("acceptPackages: %v", err)
	}
	if ids := entryIDs(candidates(accepted, semeru, "8u352-b08_openj9-0.35.0")); !slices.Equal(ids, []string{"u", "h"}) {
		t.Errorf("semeru 同文件两 tag 的候选 = %v, want [u h]", ids)
	}
}

// entryIDs 返回一批 entry 的 id, 按传入顺序。
func entryIDs(entries []entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}
