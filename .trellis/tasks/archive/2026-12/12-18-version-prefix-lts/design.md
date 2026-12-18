# 设计：版本前缀匹配与 lts / latest

> 前提：用户已在 prd.md 的「待决策」里选定方案（下文以 B + 关键字只限 install 为准；A 只做第 5 节的报错改进，C 只多文档与回归）。

## 现状（代码事实）

- `internal/provider/foojay/adapter.go` `Resolve`：`app.IsPureMajor(v)` 二分——纯大版本取 `latest(m.entries, major)`；否则 `candidates(m.accepted, a.p, v)` 与版本名逐字匹配，落空走 `looseCandidates`（`AliasPrefix` / `ShortTail`，`ShortTail` 多命中报错不替用户挑），再落空 `errNotFound`。
- `internal/junction/junction.go` `ResolveVersion`：本地目录集合，纯大版本取 `latestSemver`，其余精确匹配（带不带 `jdk-` 都行）。
- `cmd/rc.go` `resolveVersionLoose`：外来 rc 格式的降级（精确失败 → 退到大版本取最新）。
- `internal/app` `ParseVersionSpec`：拆 `distro@version`；`CompareVersions` 是唯一比较器；`IsPureMajor` / `MajorOfVersion` / `ParseMajorOfVersion` 是版本串判断的唯一出处（`version-parsing.md`）。
- LTS 数据：`app.Release.LTS`（`asset.go:63`），来自 foojay 的 `term_of_support`（`model.go:31`）；`Adapter.Available()` 已带出。

## 设计

### 1. 一个纯函数：`app.MatchVersionPrefix`

`internal/app/version.go` 新增（版本串语义只放这一个文件，遵守 `version-parsing.md` Contract）：

```go
// IsDottedPrefix 报告 s 是不是「点分数字前缀」: ^\d+(\.\d+)+$ (至少两段; 单段是纯大版本, 走原路径)。
func IsDottedPrefix(s string) bool

// HasVersionPrefix 报告 name (版本名, 可带 jdk- 前缀) 是否以 prefix 为段边界前缀。
// 段边界: name 以 prefix 开头, 且下一个字符不存在或是 '.' / '+' / '-' / '_' (非数字、非字母)。
func HasVersionPrefix(name, prefix string) bool
```

- 「段边界」排除 `21.0` 命中 `21.01`、`21.0.1` 命中 `21.0.13`；`+` 作边界使 `21.0.13` 命中 `21.0.13+9`；`.` 作边界命中 `21.0.13.1+2`。
- 比较与选最新：调用方用既有 `CompareVersions`，不在新函数里排序。
- 调用方一律先判 `IsDottedPrefix`，所以 dot-less（`8u512`）不会进入这条路径。

### 2. 远程：`Adapter.Resolve` 加第三档（精确与宽松都落空之后）

```text
Resolve(v):
  纯大版本        → 原路径
  精确 candidates → 原路径
  looseCandidates → 原路径
  IsDottedPrefix(v) 且 前缀命中 versions(m.entries, major) 非空
                  → 取 CompareVersions 最大者的名字 → candidates(m.accepted, a.p, 名字) → choose
  否则            → errNotFound
```

- 候选只在 `m.entries` 的该大版本里找（`listForMajor` 已按 major 取），不新增网络请求；前缀选中的只有一个名字，`choose` 取一次 `/ids`（与纯大版本路径一致）。
- 回显（需求 6）在 `cmd.installRemote` 里做：Resolve 返回的 `Asset.Version` 与输入不同且输入非纯大版本时打印「`21.0 → 21.0.13.1+2`」。`Asset` 已带最终版本名，不需要 provider 额外字段。
- `errNotFound` 的措辞不变。

### 3. 本地：`junction.ResolveVersion` 加同一档

精确匹配循环落空后，若 `app.IsDottedPrefix(input)`，在 `cands`（已按 distro 过滤）里用 `app.HasVersionPrefix` 过滤，非空则 `latestSemver`。**`uninstall` 走的不是这个函数的前缀档**：给 `ResolveVersion` 加一个选项（或拆成 `ResolveVersionExact` + 包装），`uninstall` 调精确版本；默认调用方（`use` / `exec` / `pin` 的未装提示）得到前缀行为。实现时 grep 所有 `ResolveVersion` 调用点逐个归类，写进提交说明。

> 注意 `latestSemver` 的目录名排序用的是 `junction.semverLess` → `CompareVersions` 的薄封装，不要再造比较器。

### 4. `lts` / `latest`（只限 install）

在 `cmd.installRemote` 里，`ParseVersionSpec` 之后、`provider.Get(...)` 之后：

```go
switch strings.ToLower(spec.Version) {
case "lts", "latest":
    releases, err := p.Available()      // 走既有缓存入口，见 query-cache.md
    spec.Version = pickKeyword(kw, releases)  // 纯函数: lts → 最大的 LTS 大版本; latest → 最大大版本
}
```

- `pickKeyword` 放 `cmd`（编排层）或 `app`，是纯函数、表驱动单测。Available 在 ARM64 下已只列有包的大版本，天然正确。
- **走缓存统一入口**：`.trellis/spec/backend/query-cache.md` 要求 LatestPatch / 大版本列表走 `cmd/available_cache.go` 的统一入口（`patchOf` 等）；`lts` 解析复用表格骨架的缓存，不另开直查。实现前先读该 spec 确认入口名。
- `ParseVersionSpec` / `IsPureMajor` 不改：关键字在更上层替换成大版本数字，下游全部沿用纯大版本路径。
- `use` / `exec` / `pin` 里出现关键字：在 `ParseVersionSpec` 之后统一报「`lts` 只能用于 jvm install」，与「无效的版本号」区分。
- 错误：`temurin-ea@lts`（无 LTS 概念）报明确错误；该发行版没有任何 LTS 线时报「没有找到 X 的 LTS 版本」。

### 5. 方案 A 的报错改进（无论选哪档都做）

`errNotFound` 在前缀命中多个候选但不接受前缀时（A 档），改成：

```
没有找到 temurin 的 21.0 版本。该大版本最近的几个版本:
  21.0.13.1+2
  21.0.13+9
  21.0.12+7
用 jvm install temurin@<上面任一个> 安装；jvm install temurin@21 装最新。
```

B / C 档下只在**真的没有任何前缀命中**时走这一条。

### 6. 兼容性与风险

| 风险 | 对策 |
|---|---|
| `.jvmrc` 里的前缀让不同成员装到不同 patch | 与纯大版本现状同构（`21` 本来就是浮动的）；文档明示「要可复现请写完整版本」 |
| 段边界误判（semeru `_openj9-` 尾巴、kona `.b2`） | 边界字符含 `_` `-` `.` `+`；版本形态注册表单测逐形态覆盖 |
| `.jvmrc` 旧行为：半截版本曾是确定报错 | 从报错变成成功是放宽，不会让既有可用输入失效 |
| 比较器：`21.0.13+9 < 21.0.13.1+2` | 沿用 `CompareVersions` 已有契约，测试里固定住 |
| `completion` | install 的补全只补 `distro@` 前缀，不受影响；`use` 补全读本地目录，不受影响 |

### 7. 回滚

三处增量（`app` 两个纯函数、`Adapter.Resolve` 第三档、`ResolveVersion` 末尾一档、`installRemote` 的关键字替换）互相独立，可逐个 revert；不涉及数据格式与磁盘布局。
