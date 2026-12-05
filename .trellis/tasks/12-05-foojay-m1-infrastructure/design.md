# M1 设计：disco 客户端、通用适配器与 live 对拍

总体设计以父任务 `design.md` 为准（§4、§5.1、§5.4–§5.9、§10.3），本文只写 M1 这一步怎么落地：边界、契约、数据流、错误策略、测试与 live 对拍的口径。实现与本文不符时回写「实施偏差」一节。

## 1. 边界与文件布局

```
internal/provider/foojay/
├── model.go / profiles.go        M0 规则层，不动（仍然不联网、不导入 internal/provider）
├── merge.go                      M0 规则层；本任务加 candidates（去重之前的同名候选），indexEntries 的行为不变
├── client.go                     新增：Disco API 客户端（唯一的网络代码所在）
├── adapter.go                    新增：通用适配器（唯一导入 internal/provider 与 internal/checksum 的文件）
├── parity_test.go 等             M0 的离线对拍；来源链求值改调 adapter.go 里的函数
└── parity_live_test.go           新增（build tag parity）：live 对拍
internal/checksum/                P1 的产出，原样使用
internal/app/asset.go             P2 的产出（Asset.Size），原样使用
```

不变量：

- `go list -deps .` 不含 `jvm/internal/provider/foojay` 与 `jvm/internal/checksum`。没有 `init()`，不调 `provider.Register`。
- 规则层三个文件对 `internal/provider`、`internal/checksum`、`net/http` 的导入数为零（用一条测试断言 `go list` 的结果，或至少在复核时核对）。
- `cmd`、legacy provider、`internal/app/asset.go` 一行不改；`internal/jdk` 只改校验那一步的输出文案（§6）。

## 2. 客户端（`client.go`）

```go
// Client 是 Disco API 的最小客户端: 只负责发请求与解码, 不缓存、不重试。
type Client struct {
    Base string       // 根地址, 默认 discoBase; 测试换成 httptest 的地址
    HTTP *http.Client // 为 nil 时用 app.HTTPClient
}

// List 拉某 profile 在某架构下的列表。version 非空时带上 (EA 按大版本列)。空结果返回空切片。
func (c *Client) List(p *profile, arch, version string) ([]Package, error)

// ByID 取 /ids/{id} 的详情。
func (c *Client) ByID(id string) (Detail, error)
```

- 地址由 M0 的 `listURL` 生成（测试要能把根地址换掉，所以 `listURL` 多收一个根地址参数，或由 `Client` 自己拼——二选一，别留两套）。
- 错误统一成两种：传输失败 `查询 foojay 失败 (<地址>): <底层错误>`；非 200 `foojay 返回 <状态码> (<地址>)`。`/ids` 的 400 单独写明「foojay 不认识包 id <id>」，M0 观察到过列表里有、详情端点却不认识的 id，偶发。
- 不做重试：元数据请求小而快，失败就让上层报出来（R7）。

## 3. 适配器（`adapter.go`）

```go
// Adapter 是按 profile 参数化的通用 provider: 一张 profile 一个实例。
type Adapter struct {
    provider.Base          // ShortSemver / ResolveReleaseName 用默认实现 (名字已经是干净形式)
    p       *profile
    client  *Client
    warn    func(string)   // Configure 收到非法 arch 时的提示出口, 默认打到 stderr
    gaMajors func() ([]app.Release, error) // 只有 temurin-ea 用: GA 的最大大版本从哪来
    fetchCorrettoIndex func() (*checksum.CorrettoIndex, error) // 默认 checksum.FetchCorrettoIndex, 测试替换
    fetchKonaIndex     func() (*checksum.KonaIndex, error)     // 默认 checksum.FetchKonaIndex, 测试替换

    arch, mirror string    // Configure 注入

    mu    sync.Mutex
    lists map[string]*listMemo // key: 列表的 version 参数 ("" = 不带); 首次访问时加载
}

type listMemo struct {
    once     sync.Once
    accepted []Package // 通过归类并过完 Prepare 的条目 (去重之前)
    entries  []entry   // indexEntries 的结果
    err      error
}
```

- `NewAdapter(p *profile, c *Client, opts ...Option) *Adapter`。temurin-ea 用选项注入 `gaMajors`（M2 注册时传 temurin 适配器的 `Available`）。
- 两份官方索引按适配器实例只取一次（取到后记住，取失败不记住）。P1 的 `FetchCorrettoIndex` / `FetchKonaIndex` 不收 client，所以索引取数做成 `Adapter` 上的函数字段，测试直接改（§4）。
- `Configure(arch, mirror)`：`arch` 经 `app.NormArch`，非法值 `warn` 一行后回退 x64；`mirror` 原样保存，R5 的规则在组装 Asset 时套用。
- 进程内记忆：`available` 表格的流程是 `Available()` 之后对每个大版本并发调 `LatestPatch`，`-a` 是并发调 `ListVersions`。每个 `listMemo` 用 `sync.Once` 保证同一键只发一次列表请求，后来的调用等它的结果（成功与失败都记住；失败的键下一次调用要不要重试，取「重试」——`sync.Once` 会把失败也固化，所以失败时把键从 map 里删掉即可）。

各方法的数据流：

| 方法 | 数据来源 | 是否调 `/ids` |
| --- | --- | --- |
| `Available()` | GA：`majors(entries)`；EA：见 §7 | 否 |
| `LatestPatch(major)` | `latest(entries, major)`，只填 `ReleaseName` / `Major` / `Semver`（轻量查询，与 legacy 同口径） | 否 |
| `ListVersions(major)` | `versions(entries, major)`，同上，新的在前 | 否 |
| `Resolve(spec)` | 见下 | 是（一次；同名多包时每个候选一次） |

`Resolve` 的流程：

1. 版本串是纯大版本号 → `latest(entries, major)`；该大版本没有包 → 报错。
2. 否则在 `accepted` 里找 `ReleaseName` 等于输入的全部条目（新增的 `candidates`，取的是去重之前的集合）。零条 → 报错并附该大版本最新的安装提示；一条 → 就是它；多条 → 对每个候选调 `ByID`，交给 `preferEntry` 选（与 M0 的 `dedupeByName` 同一规则，带详情时「先留带校验和的」才起作用）。
3. 取详情，组装 Asset（§5），按来源链求校验和（§4）。

## 4. 校验和来源链

求值写成规则层旁边的纯逻辑函数，取数与索引查找都由参数注入——运行时注入 P1 加 `Client.HTTP`，离线对拍注入「从夹具里读旁路原文」的假实现。这样 M0 的 `parity_test.go` 可以删掉自己那份最小实现（`parseChecksumFile` / `checksumOf`），离线对拍、live 对拍、运行时三处用同一份逻辑。

```go
// checksumDeps 是来源链要用的外部能力, 全部由调用方注入。
type checksumDeps struct {
    fetch    func(url string, format checksumFormat, filename string) (string, error) // uri / sidecar 用
    corretto func(arch string, major int) (checksum string, resource string, ok bool, err error)
    kona     func(version, filename string) (checksum string, ok bool, err error)
}

// resolveChecksum 按 profile 的声明逐节取, 取到第一个就停。missing 表示每一节都落空且没有异常。
func resolveChecksum(p *profile, e *entry, d Detail, deps checksumDeps) (algo, hexValue, source string, missing bool, err error)
```

P1 的三类错误（来源取不到 / 来源异常 / 未命中）在这里各归其位：

| 情况 | 处理 |
| --- | --- |
| 某一节「未命中」（索引里没有） | 试下一节 |
| 某一节「来源取不到」（网络、非 2xx） | 试下一节；记下来放进最终错误里 |
| 某一节「来源异常」（超上限、解析不了） | **立即报错**，不再试后面的节：内容不对说明上游或地址有问题，降级会把问题藏起来 |
| 每一节都落空，profile 声明了 `TolerateMissingChecksum` | `missing = true`：适配器打一行警告（§6），`Checksum` 留空 |
| 每一节都落空，其余 profile | 报错，列出试过的来源 |

各节的参数：

- `inline`：`d.Checksum`，算法取 profile 声明；`d.Checksum` 与 `d.ChecksumType` 对不上（声明 sha256、详情说是 sha1）按「来源异常」处理。
- `uri`：`d.ChecksumURI`；地址为空算「未命中」。
- `sidecar`：`d.DirectDownloadURI + Suffix`；文件名取 `e.Filename`（多行旁路靠它定位）。
- `index`（kona）：版本取名字去掉 `.bN`（`17.0.4.b2` → `17.0.4`），文件名取 `e.Filename`。
- `index`（corretto）：`Lookup(arch, major)`，返回的资源文件名与 `e.Filename` 不一致算「未命中」（索引只收每个大版本的最新 patch，历史版本走到这里就该落空）。

**与 P1 实际接口的对应**（P1 于 2026-12-05 交付，签名以 `internal/checksum` 为准；上面的结构体草图不变）：

| `checksumDeps` 的字段 | `Adapter` 里的默认实现 | 备注 |
| --- | --- | --- |
| `fetch` | `checksum.Fetch(a.client.HTTP, url, checksum.Format(s.Format), e.Filename)` | `checksum.Format` 的三个常量与 `checksumFormat` 的取值逐字相同，直接转型；client 为 nil 时 P1 自己用 `app.HTTPClient` |
| `corretto` | 取索引，再 `idx.Lookup(arch, major)`——它返回 `(entry, ok, err)` 三个值：`err`（`ErrBadSource`，条目给了校验和却是坏的或缺 resource）原样交出去、立即报错；`ok=false` 是未命中；命中才返回 `CorrettoEntry.SHA256` 与 `.File` | `checksum.FetchCorrettoIndex()` 不收 client（内部走 `app.HTTPGetJSON`），所以索引的取数函数挂在 `Adapter` 上（`fetchCorrettoIndex` / `fetchKonaIndex`，默认是 P1 的函数），测试直接改这两个字段喂样本 |
| `kona` | 取索引，再 `idx.Lookup(version, filename)` | 同上 |

- 索引按适配器实例只取一次：取到后记住，取失败不记住（下一次调用重试）。单条命令只会 `Resolve` 一次，这条主要为了 live 对拍的 resolve 档与测试。
- 错误类别用 `errors.Is` 判：`checksum.ErrUnavailable` 才试下一节；`checksum.ErrBadSource` 立即报错；既不是两者之一的错误（P1 对 `format` 不是已知取值时不加类别标记，等于 profile 写错了）同样立即报错，原样带出——认不出的失败不降级。
- 离线对拍没有录两份官方索引：`parity_test.go` 注入的 `corretto` / `kona` 一律回「未命中」，所以 P5 的数字不变（corretto 仍记为「离线无数据」、kona 仍只有 `.md5` 旁路可比）。索引命中的分支由适配器的表测用小样本覆盖，并与 legacy 现网在 live 对拍的 resolve 档逐条比对。

## 5. Asset 的组装

| 字段 | 取值 |
| --- | --- |
| `Distro` / `Name()` / `DisplayName()` | profile 的 `Name` / `DisplayName` |
| `ReleaseName` | `e.Name` |
| `Semver` | `e.JavaVersion`（只用于展示） |
| `Major` | `e.Major` |
| `ZipURL` | `d.DirectDownloadURI` |
| `MirrorURL` | profile 有 `Mirror` 且 `mirror != "none"` 时按模板拼；否则空（§6） |
| `Checksum` / `ChecksumAlgo` | §4 的结果 |
| `Size` | `e.Size`；`< 0` 归一为 0 |

## 6. 镜像与无校验和的提示

- 模板 `{mirror}/{major}/jdk/{arch}/windows/{filename}`，`filename` 取 foojay 的 `filename` 字段。legacy 的 `MirrorDownloadURL` 取的是直链里的文件名，两者在已录的数据上相同（microsoft 那种「直链文件名 ≠ foojay 文件名」的情况只发生在没有镜像的发行版上）；live 对拍要比 `MirrorURL`。
- `mirror == "none"`（大小写不敏感、去首尾空白）→ 不走镜像。
- 适配器不打印无校验和的提示（`Checksum` 留空即返回，没有输出副作用）。提示由 `internal/jdk` 在校验那一步打印：`Checksum` 为空时输出「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」，替换掉现在误导性的「校验 SHA256... 通过」（那一行在无校验和时什么都没比对）。这是 M1 对 `internal/jdk` 的唯一改动。`warn` 只用于 `Configure` 收到非法 arch 时的回退提示。

## 7. EA

- `Available()`：`gaMajors()` 取 GA 的大版本，最大值交给 M0 的 `eaProbeMajors`（+1、+2），对每个候选 `List(p, arch, strconv.Itoa(major))`，过了归类还有条目的才算有包。
- `LatestPatch(major)` / `ListVersions(major)` / `Resolve`：用 `major` 对应的 EA 列表（键就是 `strconv.Itoa(major)`），不带 `version` 的全量 EA 列表（一千多条、1.5 MB）永远不拉。
- `gaMajors` 为 nil（没注入）时报清晰的编程错误，不猜。

## 8. 错误文案

| 场景 | 文案（要点） |
| --- | --- |
| foojay 不可达 / 非 200 | `查询 foojay 失败 (<地址>): ...` / `foojay 返回 503 (<地址>)`；经 `Available()` 出去后 `cmd` 会打印「查询失败: …」并以非零退出 |
| `/ids` 失败 | 同上，带包 id |
| 该架构列表为空 | `{DisplayName} 暂未提供 Windows {arch} 构建。\n   可改用 temurin 或 microsoft: jvm install 21  /  jvm install microsoft@21`（与 legacy 的 `errNoWindowsARM64` 同款） |
| 找不到版本 | `没有找到 {distro} 的 {输入} 版本 (最新是 {最新}, 用 jvm install {distro}@{大版本} 装最新)`；纯大版本号但没有包时只留前半句 |
| 校验和来源异常 / 全部落空 | `拿不到 {distro} {版本} 的校验和: <逐个来源的原因>`；来源异常时写明「旁路文件内容异常」，不降级 |
| 无校验和的包（profile 容忍） | 适配器不报错也不打印；`jdk.Install` 在校验那一步输出 `没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）` |

## 9. 测试策略

- **客户端**（`client_test.go`）：httptest 服务器按查询参数回放录制的夹具（解压后原样返回），断言请求地址、解码结果条数、空结果、404 / 500 / 畸形 JSON / `/ids` 400 的错误文本。
- **适配器**（`adapter_test.go`）：一个按 URL 分发的 `http.RoundTripper`——`api.foojay.io` 走夹具；厂商旁路与索引的地址返回夹具里录下的 `checksum_file` 原文（或小样本）。在它之上跑 20 个（架构、发行版）组合：`Available` / `ListVersions` / `LatestPatch` 与 M0 离线对拍的新结果逐项一致；`Resolve` 的三条路径；请求计数证明列表只拉一次；`MirrorURL` 与 M0 标准答案里的 `mirror_url` 逐字相等。
- **`internal/jdk` 的提示**（加进 `size_test.go` 旁边的表测）：`Checksum` 为空时输出那一行提示、不再输出「校验 … 通过」；有校验和时输出与现在逐字一致。
- **离线对拍**：`parity_test.go` 改调 `resolveChecksum`（`checksumDeps` 用夹具），删掉自己那份最小实现；P5 的数字应当不变。
- **live 对拍**：见 §10。

## 10. live 对拍的口径

文件 `parity_live_test.go`，`//go:build parity`，必须同时设 `JVM_PARITY=live`（lists 档）或 `JVM_PARITY=live-resolve`（resolve 档）才发请求；`JVM_PARITY_ARCH` 限定架构；`JVM_PARITY_LIVE_REPORT` 导出报告。legacy 一侧靠测试文件空白导入 9 个 legacy 包（它们的 `init()` 自注册）并调 `provider.ConfigureAll(arch, <默认镜像>)`；新适配器用同样的 arch 与 mirror 调 `Configure`。M2 删除 legacy 时这个文件随之删除。

lists 档，每个（架构、发行版）：

1. `Available`：大版本集合与 LTS 标记。legacy 有而新结果没有的大版本是违规；新结果多出的（D9 有包就列）只记录。
2. 每个大版本的 `ListVersions`：legacy 给出的名字必须都在新结果里（dragonwell、kona 按 Q5 改名后的名字对，semeru 的那一个别名按合并表对）；新结果多出的只记录。
3. 每个大版本的 `LatestPatch`：名字相同，或落在 M0 的白名单里（liberica 11 / 17 / 21 / 25、graalvm 25）。

resolve 档：对两边版本列表的并集里每个名字各调一次 `Resolve`，比较 `ZipURL` 的文件名（microsoft 按 aka.ms 标签归一）、`Checksum` 与 `ChecksumAlgo`、`MirrorURL`。分类：

| legacy | 新适配器 | 判定 |
| --- | --- | --- |
| 成功 | 成功，字段相同 | 一致 |
| 成功 | 成功，文件不同 | 只有在 M0 的同名不同包白名单里（zulu 的重建包）才算允许，其余违规 |
| 成功 | 失败 | **违规** |
| 失败 | 成功 | 新增能力，只记录（legacy 明确拒绝的历史版本、写死大版本之外的名字） |
| 失败 | 失败 | 只记录（kona `17.0.4` 两边都取不到校验和） |

- **尺寸核对**（用户追问后补，2026-12-05）：对最终 `Checksum` 为空的包（corretto 的历史版本约 160 个、zulu 的 17 个老版本名）各对 `ZipURL` 发一次 HEAD，比较 `Content-Length` 与 `Asset.Size`。这不是 legacy 与新适配器的对拍（legacy 没有 `Size`），而是给 P2 的尺寸闸门验底：对不上说明 foojay 的 `size` 已过期，切换后这个版本会被闸门拦住、装不上。不一致的逐条列进报告，**有则停下交用户决定**（那是 D8 之外的又一个「没有校验和」场景）。这些直链在 corretto.aws 与 cdn.azul.com 上，不占 GitHub 额度。
- 白名单直接复用 M0 `parity_test.go` 里的三张表（`whitelist`、`fileWhitelist`、`lostByNameDecision`）与 `renamedDistros`，不另抄一份。
- 请求量：lists 档新适配器每个发行版 1–3 个列表请求（EA 三个），几分钟；resolve 档每个名字一次 `/ids` 加取校验和，并集约 1850 个，8 路并发约 10–15 分钟。legacy 一侧的 GitHub 额度与 M0 采集时相同（semeru / dragonwell / kona 受未认证限额 60 次/小时/IP 约束），必要时 `NO_PROXY=api.github.com` 直连，超限就隔一小时再跑。
- 报告落在本任务的 `research/live-parity-report.md`，手写的归因放在同目录的 `live-parity-report-manual.md`。

## 11. 本任务不做、留给 M2 的

- 注册、`main.go` 空白导入、删除 legacy 与 M0 的现网采集 harness、删除 `parity_live_test.go`。
- 镜像探测的「HEAD 加校验」；Q5 老写法的已装目录迁移；集成脚本的断言更新。
- `available` 在 foojay 不可达时使用过期缓存的降级（可选项，父任务 design §5.6）。
- 下载层的一处既有不对称（P2 复核发现，不是本次重构引入的）：有校验和的包从镜像下到坏文件时直接报「校验失败」、不回退官方（P2 的尺寸闸门会回退，校验失败不会）；镜像中途断开留下的 `.part` 会被官方源续传，「两源内容一致」只是假设。目前只有 temurin 有镜像且必有校验和，无校验和的包走不到镜像分支，暂不处理；M2 做镜像探测（HEAD 加校验）时一并评估。

## 12. 风险与回滚

| 风险 | 对策 |
| --- | --- |
| foojay 对高频 `/ids` 限流（resolve 档） | 并发压到 4 路；出现 429 就退避并记录；M0 采集时没见到限流响应头 |
| legacy 一侧 GitHub 额度不够 | lists 档先跑；resolve 档分发行版跑（`JVM_PARITY_DISTROS`），隔窗口补齐 |
| 上游在两次 live 对拍之间发了新版 | 两侧背靠背在同一个进程里取数，差异按 M0 的口径归因；归因不了的先重跑一次 |
| 适配器与离线对拍各写一份来源链逻辑 | `resolveChecksum` 是唯一的实现，离线对拍必须改调它（R3、AC4） |

回滚：新增的只有 `client.go`、`adapter.go`、`parity_live_test.go` 与 `merge.go` 里的 `candidates`；出问题整文件删除即可，`main` 不依赖它们。

## 13. 实施偏差与待决事项（第 1–5 步，2026-12-05）

第 1–5 步（全部 Go 代码与单测）已按本文落地：`gofmt -l` 为空，`go vet ./...`、`go test -count=1 ./...`、`go test -race ./...`、`go build ./...` 全部通过，`go list -deps .` 不含 `jvm/internal/provider/foojay` 与 `jvm/internal/checksum`。第 6 步（`parity_live_test.go`）与第 8 步（文档）不在这一轮。离线对拍的 P5 与切换前逐项相同：相等 476（内联 149、旁路 327），不一致 0。

### 13.1 与本文不一致的地方

| 位置 | 本文 | 实际 | 为什么 |
| --- | --- | --- | --- |
| §4 `resolveChecksum` 的签名 | `(p, e, d, deps)` | 多一个架构参数：`resolveChecksum(p *profile, e *entry, d Detail, arch string, deps checksumDeps) (algo, hexValue, source string, missing bool, err error)` | Corretto 索引按（架构, 大版本）查，`checksumDeps.corretto` 本来就收 `arch` |
| §2 地址生成 | 两选一 | `listURL` 多收根地址：拆出 `packagesURL(base, p, arch, version)`，`listURL(arch, version)` 是它套默认根地址的薄封装 | 查询串只拼一份；M0 的 `TestListURL` 与采集 harness 一行不改 |
| §4 表格末行 | 每一节都落空且容忍：适配器打一行警告 | 适配器不打印，提示由 `internal/jdk` 打 | §4 的表格与 §6、PRD R3 互相矛盾，按后两者 |
| §4 错误的区分 | 只分「落空」与「异常」 | 另加三个供 `errors.Is` 判别的哨兵：`errNoChecksum`（全部落空、不容忍）、`errChecksumSource`（某一节来源异常）、`errInlineChecksumAlgo`（内联算法与声明不符，是前者的特例，用 `%w (%w)` 并列） | 离线对拍要把「内联算法不符」记成夹具问题，不能混进「离线无数据」 |
| §6 `internal/jdk` 的改动 | 只改校验那一步的输出 | `Checksum` 为空时也不再计算摘要（原来算了，但没有可比对的东西） | 不必为一个不比对的结果把整个文件读一遍；有校验和时输出逐字不变（`TestInstallNoChecksumNotice`） |
| §9 提示的表测 | 「加进 `size_test.go` 旁边的表测」 | 放在新文件 `no_checksum_test.go`；P2 的 `size_test.go` 另改了两行断言 | 那两行拿「尺寸」两个字当“尺寸提示出现过”的标记，而新提示里也有这两个字；改成匹配完整的提示文案（`hasSizeNotice`） |
| §1 规则层导入数为零 | 「用一条测试断言，或至少在复核时核对」 | 用了测试（`layering_test.go`，解析 AST） | 进 `go test ./...`，不靠人工 |
| 测试基础设施 | — | 新增 `fakenet_test.go`（按 URL 分发的假网络，同一个 handler 既喂 `httptest` 服务器也实现 `http.RoundTripper`）与 `offline_test.go`（`TestMain` 把 `http.DefaultTransport` 换成只放行回环地址的版本，`TestOfflineGuard` 校验护栏本身） | `internal/checksum` 有离线护栏而本包没有；「测试不联网」要由机制守住 |

### 13.2 需要主会话或用户决定

1. **Corretto 的索引取不到时，会无校验安装。** 按 §4 的表：「来源取不到」算落空，落空加上 `TolerateMissingChecksum` 就留空返回。corretto 的来源链只有官方索引一节（`raw.githubusercontent.com/corretto/corretto-downloads`），所以索引取不到（断网、非 2xx）时 `jvm install corretto@21` 会带着空的 `Checksum` 走下去，只剩尺寸闸门与 zip 结构检查——包括每个大版本的最新 patch，不只是 D8 说的历史版本。legacy 在这里是报错的（索引拉不到就 `查询 Corretto 版本列表失败`）。zulu 不受影响：它唯一的来源是 foojay 给的内联值，不涉及取数。
   把现状固定下来的测试是 `TestAdapterChecksumChain` 的「corretto 索引取不到: 落空, 容忍」。收紧成「有过『取不到』就不放行」只动 `resolveChecksum` 末尾的一个判断和这一条子测试；我倾向收紧——它与 AGENTS.md「校验旁路缺失时报错中止」一致，D8 的范围也只到「索引里确实没有」。本轮没有改，等定。
2. **EA 的探测范围取决于注入的 GA 清单完不完整。** §3 说 M2 注册时「传 temurin 适配器的 `Available`」。同架构地传在 aarch64 上会探错：foojay 的 temurin GA 列表在 aarch64 下只有 21 / 23（上游 ARM64 覆盖不全），拿它当「GA 最大大版本」会去探测 24 / 25，探不到 28。必须注入 temurin 适配器在 **x64** 下的 `Available`（另建一个 `Configure` 成 x64 的实例），采集夹具时同样从 x64 列表推导。已写进 `WithGAMajors` 的注释与 `TestAdapterEAProbeFollowsGAMajors`；M2 接线时要照此。
3. **包外没有构造入口。** `NewAdapter(p *profile, …)` 与 `Client.List(p *profile, …)` 收的是包内的 `*profile`，`profiles` 表也是包内变量。M2 注册时需要一个导出的入口（按发行版名取 profile，或包内自己写 `Register`），本文 §3、§11 都没有定。本轮按本文的签名实现，没有擅自加。
4. **P1 留给 M1 的一项没有做。** P1 的 PRD 记着 `internal/checksum/fixture_test.go` 的 `sidecarChains` 是 `profiles.go` 的手抄副本，「由 M1 加断言对齐」。本轮的约束是不动 `internal/checksum/`，而 `sidecarChains` 是那个包的测试内变量，本包的测试读不到，所以只在 `TestAdapterFormatConstants` 里对齐了 `Format` 的三个常量；来源链的顺序、后缀、格式仍是两份手抄。要对齐得挪动其中一份（比如把它提成 `internal/checksum` 的导出表，或把断言写成 `checksum_test` 外部测试包再加一个导出的 profile 访问入口），属于另一个任务。

### 13.3 按本文实现、但与 legacy 行为不同的地方

§10 的 live 对拍比的是两边版本列表里的名字，下面几条它碰不到，列在这里免得切换时当成回归：

- **两种输入形态不再认。** `Resolve` 按名字逐字匹配：temurin 的 `jdk-21.0.13+9`（legacy 的 `ResolveReleaseName` 补 `jdk-` 前缀，新适配器只认 `21.0.13+9`；8 线的名字本来就带前缀，`jdk8u514-b01` 不变）、semeru 省略 `_openj9-…` 尾巴的短形（`21.0.5+11`，legacy 组内唯一命中才接受）都会报「没有找到」。已装目录的名字不变（D1），`use` / `uninstall` / `list` 不受影响。
- **EA 的 `Available`** 是升序、LTS 取 `term_of_support`；legacy 是降序、LTS 恒 false。现在只有 28 一行，看不出区别。
- **没有 `Configure` 过的适配器不走镜像**（`mirror` 为空）；legacy temurin 的包级默认值是清华。`main.go` 启动时总会经 `provider.ConfigureAll` 传入配置解析后的值（默认就是清华），接线后用户看不出区别；只有直接构造适配器又不 `Configure` 的调用方会遇到。
- **空列表的文案**按 §8 取 profile 的 `DisplayName`，与 legacy 逐字相同的只有 corretto 与 semeru；kona（`Tencent KonaJDK` 对 `Tencent Kona`）、dragonwell（多了 `(Standard)`）、graalvm（`GraalVM (Oracle)` 对 `Oracle GraalVM 官方…(仅 Linux/macOS 有 AArch64)`）措辞不同，第二句的替代建议相同。集成脚本若断言过这些句子，M2 要跟着改。
- **列表侧的 `Semver`**（`LatestPatch` / `ListVersions`）取 `java_version`，同名多包时不过详情去重、留下的是哪一条与带详情的离线对拍可能不同；只用于展示。
- **故障期间的并发调用**：失败的列表键会从记忆里删掉，迟到的调用各自重试一次（一次命令里对同一键最多每个调用者一次请求），不会把失败固化。
- **无校验和的提示**在 `Size` 未知时也写「只核对了尺寸与 zip 结构」（文案是 PRD 定的）。夹具里两者不重叠：过了归类的条目里 `Size` 未知的有 8 个（zulu 6 个、liberica 2 个），都有校验和；没有校验和的那批（zulu 的 17 个版本名、corretto 的历史版本）尺寸都已知。所以现在走不到这一步，上游数据变了就可能走到，那时这句提示不准确。

### 13.4 主会话对 13.2、13.3 的决定（2026-12-05）

- **13.2 第 1 条：收紧。** `resolveChecksum` 末尾加一个判断——来源链里有任何一节是「取不到」（`ErrUnavailable`）时，即使 profile 声明了 `TolerateMissingChecksum` 也报错，错误里列出取不到的来源。容忍只留给「每一节都明确未命中」。PRD R3、AC4 已同步修订。
- **13.3「两种输入形态不再认」：补回来。** profile 加一个可选的宽松匹配声明（temurin：`jdk-` 前缀的别名；semeru：省略 `_openj9-…` 的短形按前缀匹配、唯一命中才接受），`Resolve` 在精确匹配落空后走它。装出来的目录名始终是规则层的名字。PRD R2、AC3 已同步；live 对拍的 resolve 档加一项别名比较（PRD R8）。
- **13.3「无校验和的提示」：按实际情况写。** `Size > 0` 时括号里是「只核对了尺寸与 zip 结构」，否则是「只核对了 zip 结构」。
- **13.2 第 2 条（EA 的 GA 清单要用 x64 的）：留给 M2 接线。** 注册时另建一个不 `Configure`（默认 x64）的 temurin 实例，把它的 `Available` 交给 temurin-ea。
- **13.2 第 3 条（包外没有构造入口）：不需要。** M2 的注册写在 foojay 包自己的 `init()` 里（父任务 design：`main.go` 只空白导入），不经过包外构造。
- **13.2 第 4 条（`sidecarChains` 的手抄副本）：不处理。** 它只是测试里的一份对照表，漂移的后果是测试失真，不是产品缺陷；M2 删除 legacy 与采集 harness 时再决定它的去留。
- **13.3 其余几条**（EA 列表的顺序与 LTS 标记、未 `Configure` 时不走镜像、空列表文案的措辞、列表侧 `Semver` 的取值）：接受，属于用户可见的进 M3 的 CHANGELOG。

### 13.5 第二轮（5b、第 6 步的文件、第 8 步文档）的实施偏差（2026-12-05）

这一轮按 13.4 落地了 5b 的三处，写出了 `parity_live_test.go`（**只做了 `go vet -tags parity` 与人工走查，没有联网跑过**），改了第 8 步的文档。与本文、与 13.4 的决定不一致或需要主会话知道的地方：

**5b 的三处**

| 位置 | 做成了什么 | 说明 |
| --- | --- | --- |
| 13.4 第 1 条（取不到不适用容忍） | `checksumFrom` / `classifyFailure` 多返回一个「取不到」布尔值；`resolveChecksum` 数落空的节里有几节是取不到，有一节以上就报包着 `errNoChecksum` 的错误，括号里逐节列出落空原因 | 按决定实现，无偏差。子测试改成「corretto 索引取不到: 容忍不适用, 报错并列出取不到的来源」，另加一个容忍且有两节来源的 profile 的四个用例（索引未命中旁路取不到 → 报错；两节都明确未命中 → 留空） |
| 13.4 第 2 条（宽松写法） | profile 加可选字段 `Loose *looseSpec{AliasPrefix, ShortTail}`；`Resolve` 在精确匹配落空后调 `looseCandidates`，只在该大版本里找（与 legacy 一致） | **temurin-ea 也声明了 `jdk-` 别名**——决定只提了 temurin 与 semeru，但 legacy 的 EA 适配器同样接受带前缀的输入，不补的话 live 对拍的别名一项会把 EA 记成违规。请主会话确认 |
| 13.4 第 3 条（提示按实际情况写） | `internal/jdk` 的提示拆成两个常量，`noChecksumNotice(asset)` 按 `needsSizeGate` 选；`Size` 已知但与下载到的字节数不符时尺寸闸门先拦下，不打提示 | 按决定实现，无偏差。13.3 最后一条（提示不准确）随之消失 |

**`parity_live_test.go` 与 §10 的出入**

1. **命令必须带 `-run TestParityLive`。** `capture_test.go` 的 `TestParityCapture` 只认它自己的四个阶段，对未知的 `JVM_PARITY` 是 `t.Fatalf`，`JVM_PARITY=live` 跑到它会失败。命令清单在文件头。
2. **多了 `JVM_PARITY_LIVE_SHARD=i/n`**（resolve 档按排序后工作项的下标取模分片，lists 阶段不分片）。原因：legacy 的 semeru 每个名字一次 GitHub API 调用。按 M0 的标准答案（x64）有 115 个名字、其中 86 个带 `_openj9-`（短形一项也要各调一次 legacy），加上 lists 阶段的 12 次，一轮 213 次，远超 60 次/小时/IP。semeru 单独跑（`JVM_PARITY_DISTROS=semeru`）建议 `i/5`（每个窗口约 12 + 201/5 ≈ 52 次）；与 dragonwell、kona 同一个窗口跑时要 `i/8` 以上。隔小时窗口补齐，报告按窗口各出一份。
3. **LTS 标记不同只记录，不计违规。** §10 第 1 条把 LTS 标记与大版本集合并列；实现上大版本集合是违规，LTS 只进报告，与离线对拍的 P1 和 13.4 接受的「EA 的 LTS 取 `term_of_support`」一致。请主会话确认。
4. **两边 `Available` 都报错**时：都是「暂未提供 Windows 构建」记「两边都拒绝」；否则记未完成（不让一次网络故障被当成两边都没有包）。
5. **「名字是文件名的函数」的发行版**（dragonwell、kona、semeru）里只在新结果中有的名字不调 legacy：legacy 的名字是同一批文件的另一种写法，解析不了是已知的（Q5），不为它花 GitHub 额度；新适配器对这些名字解析失败只记录（`仅新适配器失败`），不按违规算。其余发行版新结果多出的名字两边都调。
6. **lists 阶段尽量不调 legacy 的 `Resolve`**：legacy 的列表给出的 Asset 带直链的（semeru、dragonwell）直接当作文件用；kona 的列表是轻量字段，每个名字调一次 `Resolve` 拿文件（发布列表按大版本缓存，占的是旁路下载不是 API 额度）。`17.0.4` 那次要读满 60 秒超时，按确定性失败处理、不重试，结果记进 memo，resolve 档不重等。
7. **并发 4 路**（§12 的风险表已压到 4，§10 请求量一段还写着 8 路）；429 退避 30 秒 × 次数、全体 worker 一起等，最多 3 次；同一侧重试后仍像瞬时失败、连续 3 个名字就停下这个（架构, 发行版），剩下的记未完成。resolve 档的 `-timeout` 建议 120m（implement.md 写的是 40m）。
8. **没比完也让测试失败**（§10 只说违规与尺寸不符要停下）：报告与退出码说同一件事。尺寸核对只对 HEAD 返回 200 且带 `Content-Length` 的下结论，其余记「取不到」。

**已知没覆盖到的**：只比 `Resolve` 当场返回的字段，不下载 zip；legacy 的 `ListVersions` 不做逐名字的文件与校验和比较（离线对拍的 P4 / P5 在夹具上守着，live 由 resolve 档的逐名字比较替代）；microsoft 的 aka.ms 短链、graalvm 的 HEAD 探测都跟着两边的 `Resolve` 走，不单独验。

**留给主会话**：联网跑 lists 档，再按分片跑 resolve 档，报告落到 `research/live-parity-report.md`；第一次真跑大概率还要改这个文件。

### 13.6 第二轮之后：live 对拍实跑（主会话，2026-12-05）

- 13.5 留给主会话确认的两条都同意：temurin-ea 也声明 `jdk-` 别名（与 legacy 对齐）；LTS 标记不同只记录、不计违规。
- `parity_live_test.go` 首次联网跑时修了四处，都在测试文件、适配器未动：GA 的列表只收一次；graalvm 的 legacy 报错措辞也算「暂未提供 Windows 构建」；校验和只在两边是同一个包时才比（白名单内的不同包是两个文件）；给 `api.github.com` 的重复 GET 挂进程内记忆（`memoGitHubTransport`）——legacy 的 semeru 每个名字重取一次 release 列表，不记就要分片跨小时窗口，记了之后一轮 13 次 GitHub 调用。`JVM_PARITY_LIVE_SHARD` 保留，但不再需要。
- 结果：两档 10 张 profile × 2 个架构违规 0、未完成 0，报告在 `research/live-parity-report.md`。
