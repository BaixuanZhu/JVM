# 技术设计：M0 对拍门禁

## 1. 问题与思路

删除 legacy 之前要回答一个问题：新规则算出来的东西，与现有实现比有没有丢、有没有变。靠人读代码不可靠——v2 初稿就把 temurin 8 的名字写错了，corretto 的规则还会放过 13 条 latest 别名。M0 把这件事变成数据加一条测试：

```
                 现网（一次性，build tag parity）
 legacy 适配器 ── Available / LatestPatch / ListVersions / Resolve ──▶ testdata/oracle/<arch>/<distro>.json
 foojay API ──── /packages、/ids ────────────────────────────────────▶ testdata/disco/*.json.gz + manifest.json

                 离线（常驻测试，不联网）
 disco 夹具 ─解码─▶ []Package ─profile: Classify / ReleaseName / OrderKey─▶ []entry ─归并─▶ 候选快照
                                                                               │
 oracle/<arch>/<distro>.json ────────────────────────────────────────────────────────────────▶ 比较 ─▶ 通过 / 差异清单
```

对拍需要有被拍的对象，所以 profile 纯规则层（不过网的归类、命名、排序、归并）放进 M0；取数与 Provider 接口实现留给 M1。

## 2. `CompareVersions` 的新契约

### 2.1 规则

以第一个 `+` 为界把版本号拆成三部分：版本段、build 号（`+` 后的第一段数字）、余段（`+` 之后的其余数字段）。比较顺序：

1. 版本段：沿用现有的"按非数字字符切段、逐段 `Atoi`、短的补 0"；
2. build 号：没有 `+` 时视为 0；
3. 余段：同样补零比较，只在前两项相等时起作用。

没有 `+` 的输入，行为与现在完全相同。有 `+` 且两边版本段位数相同时，结果也与现在相同（build 本来就排在最后）。唯一的变化是两边版本段位数不同的时候：现在 build 号会与多出来的那个版本段撞位，新规则不会。

```go
// CompareVersions 按语义版本比较两个版本号, 返回 -1/0/1 (a<b / a==b / a>b)。
//
// 输入应是干净的版本号 (不含 v 前缀、distro 前缀), 如 "0.6.1" / "21.0.5+11" / "jdk8u514-b01"。
// 以第一个 "+" 为界分成版本段与 build 号: 先比版本段 (按非数字字符切段、逐段比较、短的补 0),
// 相等再比 build 号, 仍相等比 "+" 之后余下的数字段 (如 semeru 的 _openj9-0.48.0 尾巴)。
// 这样 build 号不会与版本段撞位: 21.0.13+9 小于 21.0.13.1+2, 21+35 小于 21.0.1+12。
// 发行版特有的归一化 (microsoft 17.35.1、semeru 旧式 8 线) 不在这里做, 由 provider 在比较前处理。
//
// 纯函数, 便于表驱动测试。
func CompareVersions(a, b string) int {
	coreA, buildA, restA := splitVersion(a)
	coreB, buildB, restB := splitVersion(b)
	if c := compareSegments(coreA, coreB); c != 0 {
		return c
	}
	if buildA != buildB {
		if buildA < buildB {
			return -1
		}
		return 1
	}
	return compareSegments(restA, restB)
}
```

`versionSegments` 保留为切段函数（名字不变），`compareSegments` 是从现有循环里抽出来的补零比较。

### 2.2 `junction.semverLess` 改为委托

```go
// semverLess 按语义版本比较两个版本目录名: 返回 a 是否严格小于 b。
// 比较规则全仓只有一份 (app.CompareVersions), 这里只负责剥掉 distro- / jdk- 前缀。
func semverLess(a, b string) bool {
	return app.CompareVersions(stripPrefix(a), stripPrefix(b)) < 0
}
```

- 删除 `versionParts`、`TestVersionParts`，以及只被它们使用的 `intSliceEqual`（实现时 grep 确认没有别的使用者）。
- `stripPrefix` 保留，`ResolveVersion` 还在用。
- junction 已经 import `jvm/internal/app`，不引入新的依赖方向。
- `CompareVersions` 文档注释里"junction 另有 semverLess、故保留独立实现"那段话随之改掉。

### 2.3 影响面

| 调用点 | 输入形态 | 影响 |
| --- | --- | --- |
| `cmd/outdated.go:85`、`:178`，`cmd/update.go:146`、`:233` | 本地版本对远端最新 | 修复目标：`21.0.13+9` 不再被判定大于 `21.0.13.1+2` |
| `junction.go:170`、`:253` | 已装目录名 | 同上；目录名带 distro 前缀，由 `stripPrefix` 处理 |
| `internal/updatecheck/updatecheck.go:70` | `0.18.2` 这类三段号 | 不变 |
| dragonwell、kona、liberica、semeru 内部的排序 | 各自版本名 | 点分形式不变；liberica、semeru 两边版本段位数相同，结果不变（**此说有误，见 §11.6**：两家的版本列表顺序会变，只有"各大版本最新"不变） |

发行版特例的归一化（microsoft `17.35.1` 视为 `17.0.0`，semeru 旧式 8 线归一为 `8.0.NNN+NN`）只出现在 profile 的 `OrderKey` 里，作用于远端"最新"的计算。本地已装目录之间的选择不带特例，与现状一致。

## 3. 包结构与文件布局

```
internal/provider/foojay/
├── model.go              Package / Detail 类型，decodePackages / decodeDetail
├── profiles.go           profile 结构、10 张 profile、校验和来源与镜像规则的声明类型
├── merge.go              entry、indexEntries、majors、latest、versions
├── model_test.go         解码表测（含 /ids 的单元素数组、空结果的 message）
├── profiles_test.go      归类表测（夹具逐条）与命名 / 排序表测（陷阱样本）
├── merge_test.go         归并与排序表测
├── fixtures_test.go      夹具装载辅助（gunzip + manifest 校验）
├── parity_test.go        离线对拍，常驻，不联网
├── capture_test.go       //go:build parity —— 现网采集，M0、M1 临时，M2 随 legacy 删除
└── testdata/
    ├── disco/
    │   ├── manifest.json
    │   ├── <distro>-<arch>-ga.json.gz              9 × 2 = 18 份
    │   ├── temurin-ea-<arch>-ea-v<major>.json.gz   28 与探测用的 29
    │   └── ids-<arch>.jsonl.gz                     每行一个原始 /ids 响应体
    └── oracle/
        └── <arch>/<distro>.json                    10 × 2 = 20 份
```

M0 结束时这个包没有被 `main` 导入，二进制里不会多出任何代码。包内不得出现 `provider.Register`、`init()` 自注册，也不得有网络代码。并行任务 P1 实现的 `internal/checksum` 在 M0 期间不被本包导入：来源链只是这里的纯数据声明，对接放在 M1 的适配器里。

## 4. 数据格式

### 4.1 夹具（`testdata/disco/`）

| 文件 | 内容 | 采集范围 |
| --- | --- | --- |
| `<distro>-<arch>-ga.json.gz` | `/packages` 的原始响应体，不解析、不重排 | 9 个发行版 × 2 架构；zulu、liberica、corretto 带 `javafx_bundled=false` |
| `temurin-ea-<arch>-ea-v28.json.gz`、`…-v29.json.gz` | 同上，`release_status=ea&version=…` | 28 有数据；29 为空也录，供 EA 大版本探测逻辑做离线测试 |
| `ids-<arch>.jsonl.gz` | NDJSON，每行一个 `/ids` 的原始响应体 | 全部合规的 dragonwell 包（约 83 条），加每个发行版每个大版本的最新包（约 100 条） |

原始响应 gzip 后约为原大的十分之一，预计总量 200 KB 左右。

`manifest.json` 是一个数组，每个文件一项：

```json
{"file": "temurin-x64-ga.json.gz", "url": "https://api.foojay.io/disco/v3.0/packages?...",
 "captured_at": "2026-12-05T10:00:00+08:00", "status": 200, "bytes": 107000, "sha256": "…", "count": 131}
```

`sha256` 是未压缩响应体的摘要，`count` 是 `result` 的长度（`ids` 文件是行数）。

### 4.2 标准答案（`testdata/oracle/<arch>/<distro>.json`）

键排序、两空格缩进，便于人工阅读与 diff。只存 provider 的返回值，不含任何本机状态。

```json
{
  "arch": "x64",
  "distro": "temurin",
  "captured_at": "2026-12-05T10:00:00+08:00",
  "releases": [{"major": 27, "lts": false}],
  "releases_err": "",
  "majors": {
    "27": {
      "patch_name": "27.0.1.1+4", "patch_err": "",
      "latest": {"name": "27.0.1.1+4", "semver": "27.0.1.1+4", "file": "OpenJDK27U-…_27.0.1.1_4.zip",
                 "url": "https://github.com/…", "mirror_url": "https://mirrors.tuna.tsinghua.edu.cn/…",
                 "checksum": "…", "algo": "sha256"},
      "latest_err": "",
      "versions": [{"name": "27.0.1.1+4", "file": "…", "url": "", "checksum": "", "algo": ""}],
      "versions_err": ""
    }
  },
  "roundtrip": {
    "jdk8u302-b08": {"asset": {"name": "", "file": ""}, "err": "…"},
    "16.0.2+7": {"asset": {"name": "16.0.2+7", "file": "OpenJDK16-jdk_…_16.0.2_7.zip", "url": "…", "checksum": "…", "algo": "sha256"}, "err": ""}
  }
}
```

- `file` 是 `path.Base(asset.ZipURL)`。轻量查询（dragonwell、kona、semeru 的 `ListVersions`）不填直链，`file` 为空是正常的，比较时跳过。
- `patch_name` 是 `LatestPatch(major)` 返回的 ReleaseName；`latest` 取自 `Resolve(<纯大版本>)`，这样带得上直链与校验和。对拍用 `latest`，并断言 `patch_name` 与 `latest.name` 相等——两者在 legacy 里不一致本身就是一条要写进报告的差异。
- `roundtrip` 是 legacy 回环：键是版本名，值是 legacy `Resolve` 的结果。

### 4.3 类型放在哪里

夹具与标准答案的结构体、装载函数、比较函数都定义在 `foojay` 包的测试文件里（`fixtures_test.go`、`parity_test.go`）。它们只需要被离线对拍与带 tag 的采集测试共用，放进同一包的测试文件就不必新增一个非测试包。M1 的 live 对拍在同一个包里扩展这些文件。

## 5. 规则层

### 5.1 类型

```go
// Package 是 Disco API packages 列表项里本工具消费的字段。列表项不含直链与校验和, 那些只在 /ids 里。
type Package struct {
	ID                   string `json:"id"` // 32 位十六进制字符串, 不是整数
	Distribution         string `json:"distribution"`
	Filename             string `json:"filename"`
	MajorVersion         int    `json:"major_version"`
	JavaVersion          string `json:"java_version"`
	DistributionVersion  string `json:"distribution_version"`
	ReleaseStatus        string `json:"release_status"`
	TermOfSupport        string `json:"term_of_support"` // lts / sts / mts
	Architecture         string `json:"architecture"`
	JavafxBundled        bool   `json:"javafx_bundled"`
	LatestBuildAvailable bool   `json:"latest_build_available"` // 不参与任何判断, 只供测试断言
	Size                 int64  `json:"size"`
}

// Detail 是 /ids/{id} 的返回: 只有链接类字段, 不含 Package 的其余字段。
type Detail struct {
	Filename         string `json:"filename"`
	DirectDownloadURI string `json:"direct_download_uri"`
	Checksum         string `json:"checksum"`
	ChecksumType     string `json:"checksum_type"`
	ChecksumURI      string `json:"checksum_uri"`
}
```

`decodePackages(body []byte) ([]Package, error)` 解 `{"result": [...]}`；`decodeDetail(body []byte) (Detail, error)` 要求 `result` 恰好一个元素。

### 5.2 profile

```go
// profile 是单个发行版在 foojay 上的全部差异, 全部是纯数据加纯函数。
type profile struct {
	Name, DisplayName string
	ReleaseStatus     string // "ga" / "ea"
	ExtraQuery        string // 如 "&javafx_bundled=false"

	// Classify 给列表项归类: 返回空串表示接受, 否则返回拒绝原因。
	Classify func(Package) string
	// Rejects 是该 profile 已知的全部拒绝原因。夹具测试要求每个条目的归类结果都在"接受"或 Rejects 里。
	Rejects []string

	// ReleaseName 由列表项与详情推出目录命名用的版本号; 推不出时返回错误, 不猜。
	ReleaseName func(Package, Detail) (string, error)
	// OrderKey 是排序前的归一化, 默认原样。
	OrderKey func(name string) string

	// Checksum 是校验和来源的先后顺序, Mirror 是可选的镜像规则。M0 只声明, 取数在 M1。
	Checksum []checksumSource
	Mirror   *mirrorRule
}

// Accept 是 Classify 的派生: 归类为空串即接受。
func (p *profile) Accept(pkg Package) bool { return p.Classify(pkg) == "" }
```

运行时与测试对"未知形态"的态度不同：

- **运行时**（M1 起）：`Classify` 对没见过的文件名返回 `reasonUnknown`，条目被丢弃。不报错，是为了不让上游新增一个变体就使所有人的 `jvm install 21` 整体失败。
- **夹具测试**：任何一个条目落入 `reasonUnknown` 都判失败。上游改命名会在重录夹具时暴露在开发侧，而不是留在用户侧。

### 5.3 归并

```go
// entry 是一个通过归类的列表项加上 profile 算出的名字, 是归并的输入。
type entry struct {
	Package
	Name  string // ReleaseName
	Order string // OrderKey(Name)
	Major int    // app.MajorOfVersion(Name)
}

// indexEntries 用 profile 把列表变成 entry 切片。dragonwell 需要 details (id → Detail) 才能取名。
func indexEntries(p *profile, pkgs []Package, details map[string]Detail) ([]entry, error)

// majors 返回有包的大版本 (升序) 与 LTS 标记。
func majors(entries []entry) []app.Release

// latest 返回某大版本里最新的 entry, 没有返回 nil。
func latest(entries []entry, major int) *entry

// versions 返回某大版本降序、去重后的 entry。
func versions(entries []entry, major int) []entry
```

规则：

- **大版本**：`app.MajorOfVersion(Name)`，与 `Package.MajorVersion` 必须一致，不一致即报错（说明命名规则或上游数据有问题）。
- **LTS**：取该大版本最新 entry 的 `term_of_support == "lts"`。
- **排序**：先比 `OrderKey` 归一后的名字，用 `app.CompareVersions`；归一后相等（如 kona `17.0.4.b1` 与 `.b2`）再比文件名字典序，后者更大的是后来的重建。
- **去重**：文件名相同只留一条（temurin、dragonwell 有重复条目）；名字相同也只留一条，留文件名字典序最大的那个。
- **同名多包的定型依据**：采集 harness 对这类名字向 legacy 做一次 `Resolve`，记录它选的是哪个文件。默认规则（文件名字典序最大）与 legacy 的选择一致就沿用；不一致则以 legacy 为准改规则，并写进表测。
- **需要名字但缺详情**：dragonwell 的条目没有对应 `Detail` 时报错，不猜。

## 6. 对拍规则

离线对拍对每个（架构, 发行版）执行下列比较。`legacyOK` 指 legacy 的 `Resolve(<纯大版本>)` 成功的大版本。

| # | 比较 | 通过条件 | 允许的差异 |
| --- | --- | --- | --- |
| P1 | 大版本集合 | legacyOK 全部出现在新结果里 | 新结果多出的大版本只记录（D9 的结果），进报告与 CHANGELOG |
| P2 | 各大版本最新 | 名字逐字相等 | 只允许白名单内的条目，且新结果必须不旧于 legacy |
| P3 | 版本名 | legacy `ListVersions` 的每个名字都出现在新结果里，逐字相等 | 新结果多出的名字只记录 |
| P4 | 同名同包 | 两边都有 `file` 的同名条目，文件名相等 | 无 |
| P5 | 校验和 | 两边 `checksum` 都非空的条目，算法与值相等（十六进制不分大小写） | 无 |
| P6 | 回环 | legacy 回环成功的名字：返回的 ReleaseName 与输入相同，`file` 与 foojay 的 `filename` 相同 | legacy 回环失败的只记录 |

白名单是测试代码里的一张表，每一项都要带证据注释。初始内容：

| 发行版 | 大版本 | legacy | 新规则 | 证据 |
| --- | --- | --- | --- | --- |
| liberica | 11、17、21、25（两个架构） | `21.0.13.0.3+5` 等 | `21.0.13.1+5` 等 | BellSoft API 同时有两个条目标 `latestInFeatureVersion`，现有适配器取了第一个；新的发布于 2026-11-18（父任务 design §9.2） |
| graalvm | 25（x64） | `25.0.4` | `25.0.5.1` | `25.0.5.1` 托管在 gds.oracle.com，legacy 只在 archive 上顺序探测（父任务 design §9.3） |

白名单之外出现差异时不允许直接放行：先归因，属于规则错误的改规则，属于 legacy 缺陷的补证据后再加进白名单。

P5 在离线对拍里只覆盖录了 `/ids` 的条目。新规则这边按 profile 的来源链取第一个离线有数据的来源：`/ids` 的内联值，或夹具连带录下的旁路文件内容。官方索引（corretto、kona）没有录进夹具，轮到它才取得到的条目比不了，只计数。实际覆盖范围与结果见 §11.3、§11.4；完整覆盖留给 M1 的 live 对拍。

## 7. 采集 harness

### 7.1 入口

`capture_test.go` 带 `//go:build parity`，放在 `foojay` 包内（包内测试），这样能用规则层的非导出函数，也不会和 legacy 包形成导入环。文件里空白导入 9 个 legacy 包完成注册。

```bash
# 列表夹具。不依赖规则层, 可以最先跑
JVM_PARITY=lists go test -tags parity -run TestParityCapture -count=1 -timeout 30m -v ./internal/provider/foojay/

# /ids 夹具。要用规则层算出"各大版本最新", 所以在规则层成形之后跑
JVM_PARITY=ids go test -tags parity -run TestParityCapture -count=1 -timeout 30m -v ./internal/provider/foojay/

# legacy 标准答案。可按发行版子集重跑
JVM_PARITY=oracle go test -tags parity -run TestParityCapture -count=1 -timeout 40m -v ./internal/provider/foojay/
JVM_PARITY=oracle JVM_PARITY_DISTROS=semeru,dragonwell,kona go test -tags parity -run TestParityCapture -count=1 -timeout 40m -v ./internal/provider/foojay/

# 离线对拍。无 tag、不联网, 默认 go test 就会跑
go test -run TestParityOffline -count=1 -v ./internal/provider/foojay/ > parity-report.txt
```

环境变量：`JVM_PARITY` 选择阶段；`JVM_PARITY_DISTROS` 限定发行版子集（逗号分隔）；`JVM_PARITY_ARCH` 限定架构（默认两个都跑）。不带 `JVM_PARITY` 时 `TestParityCapture` 直接跳过，带 tag 也不会误发请求。

### 7.2 legacy 标准答案的采集流程

对每个架构、每个发行版：

1. `provider.ConfigureAll(arch, mirror)`。`mirror` 取 `config.Load().Mirror`，与用户实际配置一致；只调用 provider 方法，不经过 `cmd` 层，不碰注册表、PATH、profile，也不读写 `available-cache.json`。
2. `p.Available()`。
3. 对每个大版本（并发上限 4）：`p.LatestPatch(major)`、`p.ListVersions(major)`、`p.Resolve({Distro, Version: "<纯大版本>"})`。第三步是为了拿到带直链与校验和的完整 Asset。
4. 回环：对新列表里"legacy 列表没有的名字"调 `p.Resolve({Distro, Version: name})`。范围见下。
5. 同名多包：对新列表里一个名字对应多个包的每个名字调一次 `p.Resolve`，记录它选的文件。
6. 该发行版的全部请求结束后才写文件；中途有任何瞬时失败则不写。

回环范围：

| 发行版 | 回环对象 | 理由 |
| --- | --- | --- |
| microsoft、corretto、graalvm、temurin | 新列表里 legacy 没列出的全部名字 | legacy 每个大版本只列一条或根本不列历史，这是唯一能拿到对照的办法 |
| zulu、liberica | 同上（预计很少） | legacy 列得全 |
| kona、dragonwell | 只有同名多包的名字 | legacy 列得全；有进程内缓存，代价小 |
| semeru | 不做 | 精确 `Resolve` 没有缓存，每个名字一次 GitHub API 调用 |

### 7.3 GitHub 限额

semeru、dragonwell、kona 走 GitHub API，未认证限额每 IP 每小时 60 次。一次完整采集约 30–40 次，只够一轮：

- 这三家排在最后，单独一次调用；它们的大版本串行处理（其他发行版并发上限 4），不给 GitHub 并发请求；
- 错误信息里带 `API 返回 403`、`429`、超时字样的，判为瞬时失败，该发行版不落盘，等额度重置后用 `JVM_PARITY_DISTROS` 补采；
- 其他错误（如 temurin 在 aarch64 下某个大版本没有包的 404、无包发行版的守卫报错）是预期内的，原样记录。

### 7.4 失败隔离

每个（架构, 发行版）一个文件，成功一个写一个。`TestParityCapture` 在结束时汇总未完成的发行版并让测试失败，已完成的文件保留。

## 8. 取舍

| 决定 | 选择 | 放弃的方案与原因 |
| --- | --- | --- |
| 采集代码的载体 | 包内测试文件加 build tag | 独立的 `cmd` 要加构建目标、改 Makefile，用完还得删；测试文件天然能访问规则层的非导出函数。代价是默认的 `go vet` 看不到它，所以验证清单里单列一条 `go vet -tags parity` |
| 夹具形态 | 原始响应体加 gzip | 裁剪字段后的 JSON 更易读，但不再是"录下来的真实响应"，以后解码新增字段时要重录。gzip 后体积只有十分之一；可读性由 manifest 与对拍报告补 |
| 标准答案形态 | 明文 JSON | 体积不大，需要人工审阅与 diff |
| 规则层放在 M0 | 放 | 对拍需要有被拍的对象；规则层不过网，正好在录制数据上先验证。M1 只剩取数 |
| 归类用原因而不是布尔 | 用原因 | 布尔 Accept 只能表达"留或丢"，测试无法发现"多了一种没见过的条目" |
| 未知形态的运行时行为 | 丢弃，不报错 | 报错会让上游一个新变体使全部用户 `jvm install 21` 失败；暴露问题的责任放在夹具测试 |
| 快照与比较的类型 | 放在测试文件里 | 新建非测试包会被编进二进制，而这些类型只在测试里用 |
| `CompareVersions` 的特例 | 只做通用规则，特例放 profile 的 `OrderKey` | 把发行版知识塞进比较器违反 `.trellis/spec/backend/version-parsing.md` 的单一来源约定，也会影响本地目录选择 |
| `junction.semverLess` | 委托 | 保留独立实现就是保留第二份比较逻辑，这次的 bug 正是两处同时存在 |

## 9. 兼容性与回滚

- 用户可见的变化只有 §2 的修复。其余改动都不进二进制：`foojay` 包没有被 `main` 导入。
- 新增的离线对拍是普通测试，CI 无需配置。带 tag 的采集测试在 CI 里不会执行。
- 提交按可独立回滚的粒度分三步：
  1. `fix(app)`：`CompareVersions` 与 `junction` 委托，含测试、CHANGELOG、spec；
  2. `test(provider)`：夹具、标准答案与采集 harness；
  3. `feat(provider)`：规则层与离线对拍。
  任一步出问题单独 revert，不影响其余。第 1 步的 revert 会同时撤掉 §9.1 的修复。
- M2 删除 legacy 时，`capture_test.go` 随之删除；夹具、标准答案与离线对拍作为常驻回归测试保留。标准答案在 legacy 消失之后仍是有效的历史对照。

## 10. 风险与对策

| 风险 | 对策 |
| --- | --- |
| 夹具与标准答案不是同一时刻采的，中间上游发了新版 | 两个阶段背靠背执行；对拍出现"新的一边更新"的差异时整套重采 |
| GitHub 限额导致三家采不全 | §7.3 的顺序与补采机制；未完成不落盘，避免拿残缺数据当标准答案 |
| 夹具体积超过预算 | 先看实际数字。超了就把 `links` 字段之外的原始内容保留，评估后再决定是否放宽预算，不悄悄裁剪 |
| 同名多包的默认规则与 legacy 不一致 | §5.3 的证据步骤；不一致就以 legacy 为准 |
| legacy 没覆盖的大版本（zulu 6–10、12–16、18–20、22–24、26、27 等）没有对照 | 这部分只能靠规则本身的表测；其中 8 / 11 / 17 / 21 / 25 / 27 线逐个对厂商官方最新人工核对（PRD AC7） |
| dragonwell 的名字依赖直链里的 tag，离线对拍需要全部 83 条 `/ids` | 已不适用：名字只由列表项推出（11.8）。dragonwell 仍录全量 `/ids`，是为了让 P5 覆盖每个版本名的旁路校验和 |

## 11. 实施偏差与实测结论（2026-12-05）

实现与对拍做完后回写。前文保持规划时的原样，与实际不符的地方以本节为准；影响后续里程碑的结论已同步到父任务 `design.md` §10，原始数字见 `research/parity-report.md` 与 `research/parity-report-manual.md`。

### 11.1 规则层与 §5 的偏差

| §5 的设计 | 实际实现 | 为什么 |
| --- | --- | --- |
| profile 只有 `Classify` / `ReleaseName` / `OrderKey` / `Checksum` / `Mirror` | 新增 `Distribution`、`Prepare`、`Prefer`、`TolerateMissingChecksum` | 见下面各行 |
| `Name` 既是 jvm 的发行版名，也是 foojay 的 distro 参数 | 两者分开：EA 包挂在 temurin 名下，靠 `ReleaseStatus` 区分 | 录 EA 列表时确定 |
| zulu 用 `java_version` 命名（父任务 design C3 的例外） | 名字 = 文件名里的 Java 版本 + build 号。build 号取条目自己的 `java_version`，没有的向同一 Java 版本的兄弟条目借（`Prepare` 钩子，`prepareZulu`） | `java_version` 有损（11.2）。按原名规则对拍，zulu 丢 6 个版本名（x64）、5 个（aarch64），另有一批文件名对不上 |
| 同名多包"留文件名字典序最大的" | `Prefer` 钩子优先；否则先留内联校验和非空的，再比文件名**自然序**（`zulu8.44.0.11` 大于 `zulu8.44.0.9`），最后比直链 | 字典序会把 `…0.11` 判得比 `…0.9` 小。"先留带校验和的"是 zulu 同名多包的实际形态决定的（11.2） |
| 只有 dragonwell 的名字要详情，缺详情报错 | 名字一律只由列表项推出（文件名、`java_version`），不读 `/ids` 详情（用户决定，见 11.8）。semeru 过渡期的 6 个条目用封闭表 `semeruTransitional` 由文件名映射到 legacy 写法的名字；kona 的重建包按文件名取 `17.0.4.b2` | 为沿用 release tag 里的写法要给 dragonwell 的全部条目调 `/ids`，不值得（11.8） |
| 文件名相同只留一条 | 照此。semeru 的 `8u352b08` 挂在两个写法不一的 tag 下，legacy 按 tag 列成两个名字，新规则合成一个 | 名字不读 tag（11.8） |
| temurin 的名字由文件名推出 | 加例外表 `temurinRespins`（文件名 → 名字，当前 1 条：`17.0.9+9.1`）与 `Prefer`（`preferTemurin`：release tag 与名字逐字相符的优先） | Adoptium 重发包沿用原文件名，只有直链 tag 看得出重发（11.2） |
| 校验和来源链"foojay 有值用 foojay" | temurin、temurin-ea 改成旁路（`checksum_uri`）优先、内联值兜底；semeru 加一条旁路兜底（直链 + `.sha256.txt`） | foojay 的内联值会过期（11.2）；semeru 与别的 tag 重复挂载的条目两个字段都是空的 |
| 校验和来源链全部落空 = 报错 | 加 `TolerateMissingChecksum`：corretto（D8）与 zulu（Q3，2026-12-05 用户决定不补 Azul Metadata API） | zulu 有 17 个版本名在 foojay 里没有任何校验和（11.2） |
| 归类原因：javafx、crac、Extended、创新线、milestone、别名等 | 共 18 个常量。夹具里实际出现的：corretto `alias` 13；zulu `fx` 184、`old-naming` 61；liberica `fx` 307、`old-naming` 1；graalvm `innovation` 6；dragonwell `extended` 61、`unflavored` 32、`experimental` 12、`jmods` 2、`adoptopenjdk` 2、`fix` 1；semeru `milestone` 1。`unknown` 为 0。只由表测覆盖的：kona 的 `variant`、`bare-major`（GA 首发包的版本段是裸大版本号，在归类时拒掉，不让整张列表失败） | 每个条目都能归类是夹具测试的要求 |
| 列表夹具带 `javafx_bundled=false`（§4.1） | 不带，录全量列表；变体过滤全部在 `Classify` 里按文件名做。**M1 的运行时请求同样不带** | 带了以后 `fx` 原因没有样本可测；更主要的是它会静默丢包：foojay 把 liberica 早期还没有 `-full` 后缀时的 16 个单包、corretto 8 线的 2 个包标成 `javafx_bundled=true`，其中 15 个 liberica 版本 legacy 能装（7 个在它的版本列表里，8 个只按名字解析得到；第 16 个 `bellsoft-jdk1.8.0-…` 名字接不上，被规则拒绝）。实测带参数 liberica x64 回 183 条，不带是 379 条 |

归类后的接受数（x64 / aarch64）：temurin 131 / 11，temurin-ea 25 / 24，corretto 177 / 0，microsoft 84 / 83，zulu 360 / 66，liberica 198 / 127，graalvm 47 / 0，dragonwell 83 / 0，kona 88 / 0，semeru 132 / 0。有包的大版本集合与父任务 design §5.7 逐项一致。

### 11.2 上游数据事实（规则层要防的）

- **foojay 的内联 `checksum` 会过期**（17 条：temurin 的 `17.0.19+10`；temurin-ea 的 `28+11` 到 `28+16`、`28+18`、`28+19`，两个架构都有）。厂商重传包后 foojay 不更新。逐个取 Adoptium 的 `.sha256.txt` 核对，旁路与 legacy（Adoptium API）一致。只有内联值的 zulu、liberica 本次核对 149 条全部与厂商 API 一致。
- **zulu 的 `java_version` 有损**：压掉版本段末尾的零（`17+35` 对 `17.0.0+35`）、丢掉四段式的第四段（`21.0.13+1` 对 `21.0.13.0.3+1`）、46 个纯 JDK 条目没有 build 号。同一个版本名下的多个包有三类：同一个文件的两套名字（Azul 目录名带 `-ca-jdk`，历史文件名不带，大小相等）、同一 OpenJDK 版本的两次构建（只有一次带校验和）、同一个 build 打包两次（都带校验和）。
- **zulu 有 17 个版本名完全没有校验和**（x64：10、12、13、14、6.0.49、6.0.53、7.0.51、7.0.65、7.0.76、7.0.80、7.0.85、8.0.40、8.0.60、9.0.0、9.0.1、9.0.4、9.0.7），Azul CDN 上也没有旁路文件。其中 9.0.0、9.0.1、9.0.4 三个 legacy 能校验而新规则不能，是校验强度上的退步；10、12、13、14 是按名字装不到的 GA 首发包；其余 10 个 legacy 本来就解析不了。
- **Adoptium 重发包沿用原文件名**：`jdk-17.0.9+9.1`（2023-10 只重发了 Windows 包，原包在 Adoptium API 里已是 404）；8 线的 `8u302-b08`、`8u342-b07` 在 foojay 里各有两条同名条目，直链 tag 一条是原名、一条多 `.1`（8u342 的字节数不同）。legacy 取的是 tag 与名字相符的那条，新规则保持一致。
- **microsoft 的 filename 与直链是 aka.ms 标签**（重发包带序号 `21.0.13.1-1`），不是 CDN 上的文件名；实测标签的终址与 legacy 的 ZipURL 逐字相同。迁移后 `Asset.ZipURL` 会从 CDN 直链变成 aka.ms 链接。
- `architecture` 字段在同一发行版内混用 `x64` 与 `amd64`，规则不读它；`latest_build_available` 不可靠（semeru 8 指向 `8u482-b08.1_openj9-0.57.0`，实际最新是 `8.0.512.0`）；偶发 `/ids` 对列表里存在的 id 返回 400（观察到一次，几分钟后不再复现）。
- 若干 GA 首发构建的名字是纯大版本号（zulu 的 `10`、`12`、`13`、`14`；graalvm 的 `21` 到 `25`）：两边的 `Resolve` 对它都是"该大版本最新"，按名字装不到首发包。graalvm 的 `25` 与 `25.0.0`、zulu 的 `10` 与 `10.0.0` 还是同一个文件的两个条目。

### 11.3 夹具与标准答案（§4.1 的估算对实测）

| 项 | 估算 | 实测 |
| --- | --- | --- |
| 列表夹具 | 18 + 2 份 | 22 份，127 KB（未压缩 2.0 MB） |
| `/ids` 夹具 | 约 83 + 100 条 | x64 864 条、aarch64 119 条，87 KB；其中 509 条连带录了旁路文件内容 |
| 合计 | 约 200 KB | 24 份 214 KB，预算 300 KB |
| 标准答案 | 20 份 | 20 份，明文 JSON 共 698 KB；全部 `stable=true`（连续两次采集逐项一致） |

- `/ids` 的实际范围：dragonwell、semeru、kona（校验和都在旁路文件里，录全量连带旁路内容让 P5 覆盖到每个版本名）与 zulu、temurin、temurin-ea 录全量，其余四家录每个大版本的最新包。zulu、temurin、EA 录全量是为了让 P5 覆盖内联值与旁路的逐条比较，并找出过期的内联值。
- `ids-<arch>.jsonl.gz` 每行四个字段：`id`、`body`（原始响应体）、`checksum_file`（旁路文件内容，按 profile 的来源链取 `checksum_uri` 或直链加后缀，上限 64 KB）、`checksum_file_status`（200 / 206 / 其余 HTTP 状态码 / −1 超限）。服务器对带 Range 的请求回 206，按成功处理。
- 标准答案多了 `stable`、`roundtrip_captured_at` 两个字段；回环范围在 §7.2 之上加了两类：legacy 的列表对同一个名字列出多个文件的（`multiFile`），以及 semeru 过渡期的名字。dragonwell、kona 按列表字段改名后的新名字 legacy 解析不了，不补采（11.8）；规则层再改名时必须重跑 `roundtrip` 阶段：其余发行版它会补采新名字并清掉旧名字的回环记录，dragonwell、kona 只保留 legacy 列出的旧名字的记录（对拍靠它把新旧名字按文件对回去），其余清掉。

### 11.4 对拍结果（P1–P6）

| 口径 | 结果 |
| --- | --- |
| P1 大版本集合 | legacy 能解析出最新版的 66 个（架构, 发行版, 大版本）组合全部在新结果里；新结果多出 68 个大版本（D9）。LTS 标记在 legacy 覆盖的大版本上零差异 |
| P2 各大版本最新 | 9 处不同，全部在白名单内（liberica 11 / 17 / 21 / 25 × 2 架构、graalvm 25），0 处新结果更旧 |
| P3 版本名 | legacy 版本列表给出的 787 个名字一个不少：其中 58 个按列表字段改了名（dragonwell 55、kona 3）、1 个并入同文件的另一个名字（semeru），都按包一一对应（11.8）；legacy 列表不展示、但按名字能装的 430 个，新结果里也都有；新结果另有 333 个名字（legacy 既不列、也解析不了，含 kona 的 `21.0.0`）。合计 1549 个 |
| P4 同名同包 | 1194 个文件名逐字相等，8 个归一后相等（microsoft），5 个校验和相等（zulu 同一个文件的两套名字），8 个是不同的包且在 `fileWhitelist` 内（zulu 的重建包） |
| P5 校验和 | 可比 476 条全部相等（内联 149、旁路 327）；离线无法核对 482 条；算法不同不可比 34 条（kona：legacy 用官方索引的 sha256，夹具里录的是 `.md5` 旁路） |
| P6 回环 | legacy 回环成功的 607 个名字，返回的名字与包全部对得上（dragonwell、kona 的按文件对到新名字） |
| 违规 | 0 |

AC7（legacy 没覆盖的 7 条线对厂商官方来源人工核对）全部一致：zulu 8、zulu 27、semeru 27、liberica 8 / 26 / 27、graalvm 17。

"430 个 legacy 能装但不展示"的构成：microsoft 155、liberica 121、zulu 114、temurin 18、graalvm 14、corretto 8。迁移后它们会出现在 `available -a` / `--major` 里，是用户可见的变化。

### 11.5 对拍口径相对 §6 的修正

| §6 | 实际 | 原因 |
| --- | --- | --- |
| P3 的"legacy `ListVersions` 的每个名字" | 覆盖面扩大到"legacy 给得出包的每个名字"（列表给出的，加精确解析成功的），并分开计数 | legacy 的列表被上游截断，只比列表会漏掉"legacy 能装、新结果没有"的回归 |
| P4"两边都有 `file` 的同名条目，文件名相等" | 先按 `fileEquivalence` 归一（microsoft 的 aka.ms 标签名换成 CDN 文件名）；文件名不同但校验和相等算同一个包；以 legacy **精确解析**选的包为准——legacy 的列表会把同名多包都列出来，只看"新规则的文件在 legacy 的文件集合里"不够；真正不同的包只允许 `fileWhitelist` | 第一轮对拍里 P4 出现假通过与假失败各一批 |
| P5"两边 `checksum` 都非空的条目" | 新规则这边按来源链取第一个离线有数据的来源；只比算法相同的；内联值与旁路不一致时记为"内联已过期"（信息） | 内联值会过期，不能拿它当真值 |
| P6 回环 | 版本名本身是纯大版本号的（GA 首发）不适用 | 两边的 `Resolve` 对它都是"该大版本最新" |
| P3、P2、P6 要求名字逐字一致 | dragonwell、kona（`renamedDistros`）改为按文件对应：legacy 的每个名字，按它对应的文件在新结果里找得到唯一的新名字；找不到、或两个 legacy 名字对到同一个新名字，都是违规 | 名字只由列表字段推出后写法变了（11.8），包没有变 |
| P3"legacy 有、新结果没有"即违规 | 另有一张带证据的合并表 `lostByNameDecision`（当前 1 条：semeru 的 `8u352-b08-openj9-0.35.0`），命中时核实"并入的那个名字的文件就是 legacy 给这个名字的文件"，本次没命中即失败 | 同一个 zip 挂在两个 tag 下，按文件名命名只剩一个名字 |
| 白名单"每一项都要带证据注释" | 两张表（`whitelist`、`fileWhitelist`）都带命中计数，本次没命中的条目让测试失败；`fileWhitelist` 命中时还核实"legacy 选的那个包在 foojay 里确实没有校验和" | 差异消失后表要跟着清理，证据不成立时要改回规则 |

第一轮对拍报出 5 类、80 多处差异，逐类归因后的处理（规则错 / legacy 缺陷 / 上游数据问题）记在 `research/parity-report-manual.md` 的"归因记录"。

### 11.6 第 10 步：行为不变

修复后的二进制重采 20 份 `available --refresh`，与修复前逐字一致（`diff -r` 为空；基线在 `artifacts/baseline-before` 与 `artifacts/baseline-after`）。采集要把 stderr 一并重定向，否则 aarch64 下五家的守卫报错只出现在一边。

**基线只覆盖"各大版本最新"，不等于修复对 liberica、semeru 的适配器没有影响**（2026-12-05 评审更正；§2.3 表里"liberica、semeru 两边版本段位数相同，结果不变"的说法不对）。两家的版本名里都有版本段位数不同的形态，正是 §2.1 要修的撞位：

- GA 首发的 `N+B`：liberica `17+35`、`21+37`、`25+37`，semeru `25+36_openj9-0.55.0`、`26+35_openj9-0.58.0`；
- "三段式 + build"对四段式补丁：liberica `11.0.33+11` 对 `11.0.33.1+5`，semeru `11.0.14+9_openj9-0.30.0` 对 `11.0.14.1+1_openj9-0.30.1`。

所以 `available liberica` / `semeru` 的 `-a`、`--major` 版本列表顺序会变，共 12 个（架构, 大版本）组（liberica 的 11 / 17 / 21 / 25 × 两个架构，semeru 的 11 / 17 / 25 / 26，仅 x64 有包）：四段式补丁升到对应的三段式之前，GA 首发包从列表顶部落到底部。核对办法是用新旧两种比较规则对标准答案里的 `ListVersions` 记录分别排序；dragonwell、kona 两种规则的结果相同。两家的 `LatestPatch` 不走排序（liberica 取 BellSoft API 的 `latestInFeatureVersion`，semeru 走 `/releases/latest`），所以这两家提供给 `available` 表格与 `outdated` / `update` 的"最新版本"不变。标准答案在修复之后采集，其中 `ListVersions` 的记录顺序已经是修复后的顺序，新规则对拍时只比名字集合、不比顺序。

### 11.7 留给 M1 的约束

1. 列表请求不带 `javafx_bundled=false`（11.1）。
2. `Resolve` 遇到同名多包时，必须把每个同名条目的 `/ids` 都取回来再选。没有详情时去重退到文件名自然序，选中的可能不是带校验和的那个。
3. 所有发行版的 `ListVersions` 都不需要 `/ids`：名字只由列表项推出（11.8）。`/ids` 只在 `Resolve` 与安装路径上取直链与校验和。
4. microsoft 的 `Asset.ZipURL` 会变成 aka.ms 链接（下载多一次重定向），`available` 缓存与集成脚本的断言里如果有 CDN 文件名，要跟着看。
5. M1 的 live 对拍里 P5 仍按来源链比较；temurin、temurin-ea 的真值取旁路，不取内联值。
6. foojay 不可达时 `available` 的失败行只显示 N/A、退出码 0（与 legacy 相同的静默），错误文案在 M1 一并设计（research §7 的顺带发现）。

### 11.8 版本名只由列表字段推出（用户决定，2026-12-05）

**决定**：版本名用列表接口返回的字段（文件名、`java_version`）推出，不为取名去调 `/ids`。起因是 dragonwell：release tag 只在 `/ids` 的直链里，要沿用 legacy 按 tag 起的名字就得给全部 83 个条目各调一次 `/ids`（本机实测：单次 1.2–1.8 秒，8 路并发约 19 秒，16 路约 7.6 秒），只为换一种写法不值得。这是父任务「目录命名不变」（D1）的唯一例外。

**变化**（包一个不少、与新结果一一对应，`TestParityOffline` 的 P3 按文件核实）：

| 发行版 | legacy 的写法 | 现在的写法 | 数量 |
| --- | --- | --- | --- |
| dragonwell | 按 release tag：`21.0.13.1.14+2`；11 线的老条目没有 build 段：`11.0.32.28` | 文件名里的点分形式：`21.0.13.1.14.2`、`11.0.32.28.9` | 55 个改名；8 线的三段式、`17.0.4.0.4+8`（文件名里就带 `+`）等 19 个不变 |
| kona | 重建包用 tag 的 `.1` 后缀：`17.0.4.1` | 文件名里的 `.bN`：`17.0.4.b2` | 3 个改名（`8.0.11`、`11.0.16.1`、`17.0.4.1`）。`8.0.11` 在 foojay 列表里只有 b2 一个包（没有 b1），所以这个名字不再存在；kona 新结果多出的那一个名字是 `21.0.0`（legacy 既不列、也解析不了） |
| semeru | 按 tag：同一个 zip 的两个 tag 列成两个版本 | 按文件名只有一个 | `8u352-b08-openj9-0.35.0` 并入 `8u352-b08_openj9-0.35.0` |

semeru 过渡期的 6 个条目（文件名 `21.0.10.1`，tag `21.0.10+7.1_openj9-0.57.0`）由封闭表 `semeruTransitional` 映射，沿用 legacy 的名字，不发请求。其余 7 家本来就只靠列表字段命名（temurin 的重发例外表 `temurinRespins`、zulu 向兄弟条目借 build 号也都不需要详情）。

**对用户的影响**：dragonwell 的版本名换了写法，`jvm install dragonwell@21.0.13.1.14+2` 这类老写法迁移后不再匹配；kona 的重建包要写 `17.0.4.b2`、`11.0.16.b2`，`kona@8.0.11` 这个老写法迁移后不再匹配（要写 `8.0.11.b2`；列表里没有 b1 那个包）。已装目录的迁移与 CHANGELOG 记在父任务 `design.md`。

**实现**：`ReleaseName` 的签名收回 `func(Package) (string, error)`；`indexEntries` 给 entry 挂的详情只用于同名去重与校验和。`TestNamesNeedNoDetails` 对每个 profile、每个架构断言带不带详情算出的名字集合相同。对拍口径见 11.5。
