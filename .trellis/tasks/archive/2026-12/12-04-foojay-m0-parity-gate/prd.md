# M0 对拍门禁：录制夹具、固化 legacy 标准答案、profile 纯规则层对拍

## Goal

在删除任何 legacy 代码之前，把"现有实现到底产出什么"变成一份可重跑、可比较的标准答案，并让新方案里不过网的那一半（profile 的归类、命名、排序、列表归并）在录制数据上与之逐项对上。M0 之后，"迁移零丢失"不再靠人读代码，而是靠一条离线测试。

同时修复 `app.CompareVersions`（`+build` 与版本段混比）。它是新排序规则的地基，随本次重构的版本发布（父任务 D10）。

## Background

- 父任务与总体设计：`.trellis/tasks/archive/2026-12/12-04-foojay-single-source/`（`prd.md`、`design.md`）。design §5.2、§5.3 是本任务要实现的规则，§6 第一行是验收口径，§9.1 是要修的 bug。
- 已知事实集中在 `research/baseline-2026-12-04.md`。与验收直接相关的几条：
  - foojay 的列表项没有直链与校验和，两者只在 `/ids/{id}` 里；`id` 是字符串；`/ids` 的 `result` 是单元素数组。
  - 列表里混着变体与 latest 别名。corretto 有 13 条别名，按 v2 初稿的规则会变成叫 `8`、`21`、`25` 的假版本。
  - v2 初稿把 temurin 8 的名字写成了 `8u514-b01`，实际是 `jdk8u514-b01`（本机已装目录是 `temurin-jdk8u514-b01`）。"命名不变"必须由机械对拍保证。
  - legacy 的 semeru、dragonwell、kona 走 GitHub API，未认证限额每 IP 每小时 60 次；超限时 `available` 只显示 N/A，退出码 0、stderr 为空。
  - 现有的 `CompareVersions` 测试有 12 条用例（原稿误记为 13），`junction.semverLess` 是同款逻辑的独立实现。

## Requirements

**R1 修复 `CompareVersions`**（`internal/app/app.go:109`）

- 以第一个 `+` 为界分成版本段与 build 号：先比版本段（按非数字切段、逐段比较、短的补 0），再比 build 号，`+` 之后余下的数字段作为平手决胜。
- `21.0.13+9` 小于 `21.0.13.1+2`，`21+35` 小于 `21.0.1+12`，`25.0.4+1` 小于 `25.0.4.1`。
- 现有全部用例的结果不变，包括 Microsoft 重发标签 `21.0.13.1` 与 `21.0.13.1-1` 的比较。
- `junction.semverLess`（`internal/junction/junction.go:535`）改为委托 `app.CompareVersions`，删除重复的 `versionParts`；junction 对目录名的比较行为除上述修复外不变。
- 发行版特有的归一化（microsoft `17.35.1`、semeru 旧式 8 线）不进比较器。

**R2 录制 foojay 夹具**

- 9 个发行版在 x64 与 aarch64 下的 GA 全量列表（按各自 profile 的额外参数），EA 大版本列表（28，以及用于探测的 29），`/ids` 详情：全部合规的 dragonwell 包，加上每个发行版每个大版本的最新包。
- 原始响应体原样保存（gzip 压缩），附一份 manifest，记录 URL、采集时间、字节数、sha256 与条数。
- 每份夹具都能被规则层的解码函数无错解析，条数与 manifest 一致。

**R3 采集 legacy 标准答案**

- 用现有的 legacy 适配器现网跑：每个 provider 在每个架构下的 `Available`，每个大版本的 `LatestPatch` 与 `ListVersions`，记录 ReleaseName、包文件名、直链、镜像直链、校验和与算法，失败记录错误信息。
- 对 legacy 列不全的发行版（corretto、microsoft、graalvm），把新列表里有而 legacy 列表里没有的名字交给 legacy `Resolve` 回环并记录结果。semeru 不做逐版本回环（每次调用消耗一次 GitHub API 配额）。
- 采集可按（架构, 发行版）单独重跑；某个发行版失败不影响其他，未完成的不落盘。

**R4 profile 纯规则层**（`internal/provider/foojay`，不过网）

- 模型：`Package`、`Detail` 两个类型与对应的解码函数。
- 10 张 profile：`Classify`（接受，或返回一个已知的拒绝原因）、`ReleaseName`、`OrderKey`。校验和来源与镜像规则只做声明，不取数。
- 列表归并：有包的大版本与 LTS 标记、各大版本最新、降序去重的子版本列表、同名多包的确定性选取。
- 通过归类的条目如果推不出名字，报错并带上文件名，不猜。

**R5 离线对拍**（常驻测试，不联网）

- 规则层在夹具上重算，与 R3 的标准答案比较五项：大版本、各大版本最新、版本名、同名条目的包文件名、校验和（两边都有值的）。
- 对拍报告写在 `.trellis/tasks/12-04-foojay-m0-parity-gate/research/parity-report.md`。

**R6 行为不变**：除 R1 的修复外，CLI 输出与现状一致。

**R7 文档同步**：`CHANGELOG.md` 的 `Unreleased → 修复` 增加一条；`.trellis/spec/backend/version-parsing.md` 记录新的比较契约；`AGENTS.md` 里涉及 `CompareVersions` 与 `junction.semverLess` 的描述同步，并说明对拍夹具与 `parity` build tag。

## 约束

- 默认的 `go test ./...` 里不能有联网测试；现网采集必须同时带 build tag 与环境变量才会执行。
- foojay 包在本任务内不得调用 `provider.Register`（同名即 panic，legacy 还在）。
- 不修改任何 legacy provider 的行为，只读取它们的结果。
- 夹具是原始响应，gzip 后总量控制在 300 KB 以内；标准答案用可读的 JSON。
- 采集只调用 provider 方法，不经过 `cmd` 层，不写注册表、PATH 或 shell profile。
- 不引入新依赖。注释与文案用中文，导出符号有文档注释。

## Acceptance Criteria

- [x] AC1（R1）`internal/app` 的表测新增并通过：`21.0.13+9` 对 `21.0.13.1+2`、`21+35` 对 `21.0.1+12`、`25.0.4+1` 对 `25.0.4.1`、`25.0.5` 对 `25.0.5.0.3` 对 `25.0.5.1`、`8u514-b01` 对 `8u515-b08`、semeru 的 `_openj9` 尾巴做平手决胜；既有 12 条用例（原稿误记为 13）结果不变。`junction.TestSemverLess` 新增 `temurin-21.0.13+9` 小于 `temurin-21.0.13.1+2` 等用例并通过。
- [x] AC2（R1、R6）`make build` 后重跑 10 个 provider 在两个架构下的 `available <distro> --refresh`，输出与开工前存档的基线逐字一致。
- [x] AC3（R2）manifest 列出全部夹具：18 份 GA 列表、至少 2 份 EA 列表、至少 180 条 `/ids` 详情；每份夹具可被解码且条数与 manifest 相符；gzip 后总量不超过 300 KB。
- [x] AC4（R3）标准答案覆盖 10 个 provider 在两个架构下的结果；aarch64 下 5 个无包发行版记录的错误信息与现有文案一致；microsoft 的新增版本名全部尝试过回环，成功与失败的个数写进报告，成功的结果必须同名同文件。
- [x] AC5（R4）每张 profile 的表测覆盖夹具里的每一个条目：要么接受并得到名字，要么落入该 profile 声明过的拒绝原因；出现未归类的条目即失败。命名表测至少覆盖 `research` §6 列出的全部陷阱样本。
- [x] AC6（R4、R5）离线对拍通过，口径如下：
  - legacy 有最新版本的大版本，在新结果里全部存在；
  - legacy 能枚举到的版本名，在新结果里全部存在且逐字一致；
  - 同名条目的包文件名两边一致；
  - 两边都有校验和的条目，算法与值一致；
  - "各大版本最新"的差异只出现在白名单里，白名单每一项都有厂商侧证据，白名单之外零差异。
- [x] AC7（R5）对拍报告包含：每个发行版的大版本集合变化、各大版本最新的对照、版本名的增减、被拒条目按原因的计数；legacy 没覆盖的 zulu 8 / 27、semeru 27、liberica 8 / 26 / 27、graalvm 17 已对厂商官方最新逐个核对并记入报告。
- [x] AC8 `make fmt`、`make vet`、`make test`、`make test-race` 通过；`go vet -tags parity ./internal/provider/foojay/` 通过。
- [x] AC9（R7）`CHANGELOG.md`、`.trellis/spec/backend/version-parsing.md`、`AGENTS.md` 已更新。

## Out of Scope

- 任何取数代码：disco 客户端、Provider 接口实现、注册进全局注册表。属于 M1。
- `internal/checksum` 包。属于并行任务 P1：校验和来源链在本任务里只是 `profiles.go` 的纯数据声明，两边互不导入（父任务 `prd.md` 的"执行顺序与并行"）。
- `Asset.Size` 与下载后的尺寸核对。属于并行任务 P2。
- 删除 legacy、集成脚本、镜像探测校验。属于 M2。
- 用户可见行为的变化（R1 的修复除外）。
- 修复 legacy 的缺陷（liberica 的"最新"落后、graalvm 25 线停在 `25.0.4`）。本任务只在白名单里归因，不改 legacy 代码。
- 上游失败时 `available` 静默显示 N/A 的问题。记给 M1。
- 发版。

## Notes

- 同名多包的选取规则以 legacy `Resolve` 的实际行为为准，对拍时定型并写进表测：kona 的 `17.0.4.b1` / `.b2`、`11.0.16.b1` / `.b2` 起初会得到同一个名字。**2026-12-05 定型（用户决定 Q5）**：名字只由文件名推出，`.b1` 不进名字、其余 build 保留，四者分别是 `17.0.4`、`17.0.4.b2`、`11.0.16`、`11.0.16.b2`，不再同名；legacy 给重建包起的名字（`17.0.4.1`、`11.0.16.1`）随之为 `17.0.4.b2`、`11.0.16.b2`。zulu 确实存在同一个 `java_version` 对应多个包（录制数据确认）：同一个版本名下的多个包分三类——同一个文件的两套名字、同一 OpenJDK 版本的两次构建（只有一次带校验和）、同一个 build 打包两次——由 profile 的 `Prefer` 与"先留带校验和的"处理（design §11.1、§11.2）。
- 白名单的初始内容（证据见父任务 design §9.2、§9.3）：liberica 的 11 / 17 / 21 / 25 线，graalvm 的 25 线。执行中如果出现新的差异，先归因再决定是改规则还是进白名单，不允许直接放行。
- 采集时机与比较器的关系。dragonwell、liberica、kona、semeru 四个 legacy 适配器内部用 `CompareVersions` 排序（design §2.3）。第 0 步的 CLI 基线在修复之前采，第 10 步据此确认修复没有经这四个适配器传导到 `available` 的输出；标准答案在修复之后采，与 M1 live 对拍时树内的 legacy 用的是同一个比较器。
- 步骤的先后、GitHub 额度窗口、可同时进行的环节见 `implement.md` 的"顺序与并行"。

## 验收记录（2026-12-05）

| AC | 结论 | 证据 |
| --- | --- | --- |
| AC1 | 满足 | `internal/app/app_test.go` 的 `TestCompareVersions`（原 12 条加新增 15 条，含畸形输入）；`junction.TestSemverLess` 的新增用例 |
| AC2 | 满足，范围限于 `available <发行版>` 表格 | `artifacts/baseline-before` 与 `baseline-after` 的 20 份输出 `diff -r` 为空。表格只取各大版本最新，所以修复对 liberica / semeru 版本列表**展示顺序**的影响不在基线里：用新旧两种规则对标准答案的版本列表重排核对过，12 个（架构, 大版本）组的顺序会变（GA 首发包回到列表底部、四段式补丁排到对应三段式之后），已记入 CHANGELOG |
| AC3 | 满足 | manifest 24 项（18 份 GA、4 份 EA、2 份 `/ids`）；`/ids` 共 983 条；装载时核对 sha256 与条数；gzip 后 214 KB |
| AC4 | 满足 | 标准答案 20 份；aarch64 下五家的守卫报错与基线输出逐字一致；microsoft 回环 x64 成功 78 / 失败 2，aarch64 成功 77 / 失败 2，成功的全部同名同文件 |
| AC5 | 满足 | `TestClassifyFixtures` 覆盖夹具里每个条目并断言 `unknown` 为 0；`research` §6 的 13 条陷阱在 `TestReleaseNameTraps` 都有对应用例 |
| AC6 | 满足 | `TestParityOffline` 零违规；两张白名单每条带证据，没命中即失败 |
| AC7 | 满足 | `research/parity-report.md`（P1–P6、被拒条目计数、人工核对 7 条线） |
| AC8 | 满足 | `make fmt` / `vet` / `test` / `test-race`、`go vet -tags parity`、`go build ./...` 全部通过 |
| AC9 | 满足 | 三份文档已更新 |

与原计划的偏差（细节见 `design.md` §11）：P3 的覆盖面从"legacy 列出的名字"扩大到"legacy 给得出包的名字"；P4 以 legacy 精确解析选的包为准并加了一张"同名不同包"白名单；`/ids` 的录制范围比 R2 写的大；列表夹具不带 `javafx_bundled=false`。

AC6 的"版本名逐字一致"有一处经用户决定的例外（Q5，2026-12-05，`design.md` §11.8）：版本名只由列表返回的字段推出，不为取名调 `/ids`。dragonwell 55 个、kona 3 个版本名换了写法（如 `21.0.13.1.14+2` → `21.0.13.1.14.2`、`17.0.4.1` → `17.0.4.b2`），semeru 的 `8u352-b08-openj9-0.35.0` 并入同 zip 的 `8u352-b08_openj9-0.35.0`。对拍对 dragonwell、kona 两家改为按包一一对应（legacy 的每个名字，按它对应的文件在新结果里找得到唯一的新名字），semeru 只有这一个别名进带证据的合并表（命中时核实文件相同），这三家的其余名字与另外七个发行版仍逐字一致；legacy 给得出包的 1217 个名字一个不少。
