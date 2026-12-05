# 下载源层重构：foojay 单一元数据源（父任务）

## Goal

把 10 个发行版（`temurin`、`temurin-ea`、`corretto`、`microsoft`、`zulu`、`liberica`、`graalvm`、`dragonwell`、`kona`、`semeru`）的元数据查询，从 9 套各自为政的 HTTP 适配器收敛为 foojay Disco API 上的一个通用适配器加 10 张 profile，并删除全部 legacy 适配器。

用户价值：

- 新增发行版的成本从"写一个 HTTP 适配器"降为"加一张 profile（纯函数加表测）"。
- 顺带修掉三个现存问题：`CompareVersions` 让装着 10 月 CPU 版本的用户收不到 11 月补丁提示；liberica 的"最新"落后一个安全更新；graalvm 25 线停在 `25.0.4`。
- 大版本列表"有包就列"，LTS 与 STS 不再被写死的清单截掉。

父任务持有需求源、子任务地图、跨子任务验收与最终集成收尾，本身不做实现。

## 已确认的事实与决定

设计全文见本任务 `design.md`（与桌面 `E:\Desktop\下载源层重构方案-v2-foojay单一元数据源.md` 同文）。实测结论 C1–C15 见其 §2，原始数字见附录 A。与需求直接相关的几条：

- foojay 对本项目 10 个发行版的数据齐全，EA 也有（C1），所以可以不留 legacy。
- foojay 的 `latest` 标记与版本字段都不可信，"最新"、命名、排序必须由客户端算（C3、C5）。
- 列表项没有直链与校验和，需要它们的路径每包多一次 `/ids`（C13）。
- 列表里混着变体与 latest 别名，必须按发行版过滤（C7、C15）。
- 只有 Corretto 历史版本在任何地方都没有官方校验值（C10）。
- `CompareVersions` 有现存 bug，装着 10 月 CPU 版本的用户收不到 11 月补丁提示（design §9.1）。

用户决定（2026-12-04，编号同 design.md 附录 B）：

| # | 事项 | 结论 |
| --- | --- | --- |
| D1 | 目录命名 | 不变。现有安装目录、`.jvmrc`、缓存 zip 全部兼容，不做迁移。（2026-12-05 修订：dragonwell / kona / semeru 的写法是唯一例外，见 Q5） |
| D2 | legacy 适配器 | 全部删除，避免双路径的复杂度 |
| D3 | 无校验和的版本 | 容忍并尽量补；只有 Corretto 历史版本确实无源。（M0 补充：zulu 另有 17 个版本名确实无源，同样"警告并继续"；Q3 已决定不补 Azul Metadata API） |
| D4 | EA | 并入迁移，走 `release_status=ea` |
| D5 | 镜像 | 最小改动，不做规则表、健康度、快照 |
| D6 | 缓存 | 沿用 `available-cache.json`，过期缓存降级为可选增强 |
| D8 | Corretto 历史版本 | 默认"警告并继续"，不加开关 |
| D9 | 大版本列表 | 有包就列：LTS 与 STS 一视同仁，不看维护状态、不设下限，每行显示最新 patch。JDK 6 / 7 照列（2026-12-04 晚确认） |
| D10 | `CompareVersions` 修复 | 随本次重构的版本发布，不单独出补丁版 |

已决定（2026-12-05）：Q2 关闭镜像的配置值是 `mirror = "none"`（随 M1 落定）；Q3 不给 zulu 补 Azul Metadata API，接受"警告并继续"（"不要平白增加复杂度"）；Q4（temurin 8u302 / 8u342）保持取原包；Q5 版本名只用列表返回的字段，不为取名调 `/ids`。截至 2026-12-05 没有待决项。

## 子任务地图

| 里程碑 | 子任务 | 状态 | 交付物 | 关键风险 |
| --- | --- | --- | --- | --- |
| M0 对拍门禁 | `12-04-foojay-m0-parity-gate` | **已完成并归档**（2026-12-05）：离线对拍零违规；工作提交 `75c0016`（比较器修复）、`14cd259`（夹具与标准答案）、`34a7289`（规则层与离线对拍） | `CompareVersions` 修复；foojay 响应夹具；legacy 标准答案；profile 纯规则层；离线对拍 | 已闭环：命名差异全部由对拍拦下并修正（对拍报告在归档任务目录 `archive/2026-12/`）。M0 提出的三个待决项（Q3、Q4、Q5）均已决定 |
| P1 校验和解析（与 M0 并行） | `12-05-foojay-p1-checksum-parser` | **已完成并归档**（2026-12-05）：提交 `6ae94f1`；验收后收紧一处（Corretto 索引条目的校验和格式错误、或缺 `resource` 时报来源异常，不当成未命中） | `internal/checksum` 包：sha256sum 双列、BSD md5、裸 hex 三种旁路格式的纯函数解析器，corretto 与 kona 两个官方索引的查找，带上限的取数函数；全部有表测 | 与 legacy 里现有的解析代码短期并存，M2 删 legacy 时一并消失；以 M0 夹具里的 509 份旁路原文做回归样本。kona 的 `.md5` 旁路可能其实是整个 JDK zip，取数必须带上限 |
| P2 下载尺寸护栏（与 M0 并行） | `12-05-foojay-p2-size-guard` | **已完成并归档**（2026-12-05）：提交 `bb1c18d`；验收后补了官方源也没过尺寸核对时的本地安装出路提示 | `app.Asset.Size` 字段；下载后尺寸不符按"该源失败"处理：来自镜像则删文件回退官方，来自官方则删文件报错；httptest 表测 | 切换之前没有 provider 填 `Size`（0 表示未知，跳过核对），新逻辑只能靠单测覆盖，端到端要等 M2 |
| M1 基建 | `12-05-foojay-m1-infrastructure` | **已完成并归档**（2026-12-05）：提交 `9738b12`；live 对拍两档 10 张 profile × 2 个架构违规 0（报告在归档任务目录 `archive/2026-12/`） | disco 客户端；通用适配器（暂不进全局注册表），在适配器里对接 P1 的取数与 P2 的 `Size`；来源链三类错误的去向；live 对拍（lists 档 + resolve 档） | foojay 对高频 `/ids` 的限流（resolve 档并发压到 4 路）；legacy 一侧的 GitHub 额度；Q2（`mirror = "none"`）在此落定 |
| P3 CI 金丝雀与镜像健康（与 M1 并行） | 待创建，轻量 | 未创建；**2026-12-05 用户同意从本轮拿掉**，切换之后再考虑 | 每周一次的 workflow：temurin、microsoft、zulu 三家的厂商官方最新对 `jvm available <distro> --json`；清华镜像各文件的 HEAD 探测 | 切换前后 `available` 的大版本行数不同（zulu 4 行变 22 行），比对只取两边都列出的大版本 |
| M2 切换 |  `12-05-foojay-m2-switch` |  **已完成并归档**（2026-12-05）：分支 `feat/foojay-switch` 上 9 个提交，`--no-ff` 合并提交 `b40d09b`；集成 workflow 在合并后的 main 上实跑通过（run 47530306164；补上 ARM64 四家的下载链路后 run 47532801662 也全过）。另带一项用户新增的需求：预发布支持（预发布 tag 发成 Pre-release，`upgrade` 与更新检查只认正式版） | 注册 foojay provider、删除 9 个 legacy 包与现网采集、镜像探测校验、集成脚本；dragonwell / kona / semeru 老写法的已装目录迁移（Q5） | 已闭环：CHANGELOG 对照 design §5.10 逐行核过 |
| M3 收尾 |  并入 `12-05-foojay-m2-switch` |  不单独建（2026-12-05 用户同意）；随 M2 一并完成 | AGENTS.md、README、spec、CHANGELOG 定稿 | — |

### 执行顺序与并行

验收门禁是串行的：M0 → M1 → M2 → M3，每个里程碑验收之后才创建下一个里程碑的子任务，各自走规划与评审。与主线没有文件重叠、没有数据依赖的活拆成 P1、P2、P3，和主线同时做。

| 波次 | 主线 | 同时进行 |
| --- | --- | --- |
| 1 | M0 对拍门禁 | P1 校验和解析、P2 下载尺寸护栏 |
| 2 | M1 基建 | P3 CI 金丝雀与镜像健康 |
| 3 | M2 切换 | 无 |
| 4 | M3 收尾 | 无 |

能并行的依据，四条都成立：

1. **文件不重叠**。M0 改 `internal/app/app.go`、`internal/junction/`、`internal/provider/foojay/`；P1 只动 `internal/checksum/`；P2 只动 `internal/app/asset.go` 与 `internal/jdk/`；P3 只动 `.github/workflows/` 与 `scripts/`。
2. **互不导入**。校验和来源链是 M0 里 `profiles.go` 的纯数据声明；P1 的函数只收 URL、格式、算法这类原始参数。两者在 M1 的通用适配器里对接。
3. **不改变现有行为**。P2 在没有 provider 填 `Size` 时不触发任何新分支；P1 是新包，没有被导入；P3 只在 CI 的定时任务里运行。
4. **提交纪律**。并行期间只 `git add` 本任务的文件，不用 `git add -A`；提交前跑本任务涉及的包的测试，收尾时各跑一次全量 `make test`。`AGENTS.md`、`CHANGELOG.md` 这类共享文档不在"文件不重叠"之列，改之前重新读最新内容，只追加自己的条目。

不能提前的原因：

- M1 的通用适配器依赖 M0 的规则层和 P1、P2 的产出。
- M2 的注册 foojay 与删除 legacy 必须在 live 对拍通过之后，并且在同一个提交里完成。
- M0 内部步骤的先后、GitHub 额度带来的等待、可同时进行的环节，见 M0 `implement.md` 的"顺序与并行"。

"并行"不要求多个执行者同时跑。M0 有三次采集受 GitHub 未认证额度（每 IP 每小时 60 次）约束，窗口之间的空档正好做 P1、P2。

## 跨子任务共同约束

1. **命名不变（D1）**：每个版本目录名与现在逐字一致，包括 temurin 8 的 `jdk8u514-b01`、microsoft 的重发标签 `21.0.13.1-1`、semeru 的 `_openj9-` 尾巴、dragonwell 的 `+build` 形式。命名函数对不上就是缺陷，不允许"顺手规整"。唯一例外是用户 2026-12-05 的决定（Q5）：版本名只用列表返回的字段推出，不为取名调 `/ids`。dragonwell、kona、semeru 因此换了写法（dragonwell 55 个、kona 3 个改名，semeru 少一个同 zip 的别名），对拍对 dragonwell、kona 改为按包一一对应，semeru 的那一个别名进带证据的合并表；明细见 design §10.4。
2. **命令面不改**：`cmd` 层只依赖 `provider.Provider` 接口与 `patchOf`，`app.Asset` 契约不变（只新增可选字段 `Size`）。哪个子任务发现要改 `cmd` 层，回到父任务重新评估。
3. **比较器唯一**：版本比较只走 `app.CompareVersions`；`junction.semverLess` 委托它，不新增局部比较器（`.trellis/spec/backend/version-parsing.md`）。
4. **M0、M1 期间 foojay 包不进全局注册表**：`provider.Register` 同名即 panic，legacy 还在时新适配器只能由对拍 harness 直接构造。注册与删除 legacy 同属 M2。
5. **校验和来源按 profile 声明**，取厂商官方供给的最强算法；无校验和的例外只有两处，安装时明示（D3、D8、Q3）：Corretto 历史版本，zulu 在 foojay 里没有校验和的 17 个老版本。不为 zulu 另接数据源。
6. **对拍门禁先于删除**：legacy 代码被删除（M2）之前，离线对拍（M0）与 live 对拍（M1）都必须通过，报告留在 M0 任务目录。
7. **用户可见的每一处变化都进 CHANGELOG**（design §5.10 逐条），包括大版本列表的变化与三个现存问题的修复。
8. **项目硬约束不变**：仅 Windows；中文注释与文案；不引入新依赖；版本号只经 ldflags 注入；junction 用原生 syscall；PATH 走注册表。
9. **提交方式**：直接提交 `main`，Conventional Commits 中文描述，按可独立回滚的粒度分次提交；是否推送由用户决定。

## 父任务收尾职责（全部子任务归档后）

- [x] 跨子任务验收逐条闭环，确认 M0 的对拍报告与 M1 的 live 对拍结论仍然成立（各子任务 PRD 的验收项全部勾选；`TestParityOffline` 在合并后的代码上仍是零违规；切换后的现网验证见 M2 的执行记录与 CI run 47530306164）
- [x] `AGENTS.md` 全面同步：架构（provider 目录列表）、Security considerations（校验和模型与 Corretto 历史版本例外）、网络端点清单（去掉不再访问的域名，加上 `api.foojay.io`）、Known gotchas（对拍夹具；`parity` build tag 已随采集 harness 一起删除，文中写的是现状）
- [x] `.trellis/spec/backend/` 同步：`version-parsing.md` 的比较契约与 profile 命名约定；`query-cache.md` 的契约与下载源实现无关，无需改。另新增 `release-pipeline.md` 的预发布约定
- [x] `CHANGELOG.md` 按 design §5.10 定稿
- [x] 发版前在待发布提交上实跑集成 workflow（沿用既有发版门禁）：2026-12-05 在 `b40d09b` 上实跑通过；预发布版 `v0.19.0-beta.1`（tag 在 `0f4e6c5`，Go 代码与 `b40d09b` 相同）已发布为 Pre-release 供试用，正式版何时打由用户决定

## Acceptance Criteria（父任务）

- [x] M0–M3 与并行任务 P1、P2 全部完成并归档（P3 经用户同意于 2026-12-05 从本轮拿掉，不再创建）
- [x] `internal/provider/` 下 9 个 legacy 包及其测试全部删除，`main.go` 只空白导入 `jvm/internal/provider/foojay`
- [x] 对拍门禁在删除 legacy 之前通过，报告可查（M0 的离线对拍报告与 M1 的 live 对拍报告在 `archive/2026-12/` 的对应任务目录）
- [x] 10 个发行版在 x64 下的 install / use / list / doctor / uninstall / available / outdated / update 链路，以及 ARM64 支持的 4 个发行版的下载链路，集成测试全绿（x64 全链路与 ARM64 四家的下载链路：CI run 47532801662，`0f4e6c5`，113 步、157 处断言、0 失败；此前在 `b40d09b` 上的 run 47530306164 也全过）
- [x] `make fmt` / `make vet` / `make test` / `make test-race` 全绿（本机与 CI 的单元测试 job）
- [x] design §5.10 列出的每一处用户可见变化都出现在 `CHANGELOG.md`
- [x] `AGENTS.md` 与 `.trellis/spec/` 同步完成

## Out of Scope

- design §3 的非目标 N1–N4：镜像规则表 / 健康度 / 内嵌快照 / `metadata.json`，接入新发行版，JRE / JavaFX 包与其他架构，对 foojay 数据做本地纠错
- 发版（打 tag、版本号、推送）由用户决定
- 过期缓存降级、`doctor` 的元数据源检查：两项都是可选增强，各自在所属里程碑评估，不承诺

## Notes

- M0 把 `CompareVersions` 修复与 profile 纯规则层放了进去（v2 初稿把它们排在 M1）。理由是对拍需要有被拍的对象，而规则层不过网，正好可以在录制数据上先验证。这是提请用户确认的规划决定之一。
- "有包就列"的具体后果（zulu 列出 JDK 6 / 7，共 22 行；graalvm 7 行；ARM64 下不再有 N/A 行）见 design §5.7、§5.10。用户已于 2026-12-04 晚确认：JDK 6 / 7 有包就列，不设下限。
- P1、P2、P3 是 2026-12-04 晚规划执行顺序时拆出来的。后续：P1、P2 已于 2026-12-05 完成归档；P3 经用户同意于 2026-12-05 从本轮拿掉。
