# M2+M3 切换与收尾：注册 foojay、删除 legacy、文档与 CHANGELOG

## Goal

把下载源切到 foojay：注册 M1 的通用适配器，删除 9 个 legacy 适配器包，处理版本名写法变化带来的已装目录迁移，文档与 CHANGELOG 定稿。另带一项与切换无关的新需求（R6）：支持预发布 tag，`jvm upgrade` 只认正式版。

前置都已满足：M0、P1、P2、M1 完成并归档，离线对拍与 live 对拍都是零违规（`.trellis/tasks/archive/2026-12/12-05-foojay-m1-infrastructure/research/live-parity-report.md`）。技术设计以父任务 `design.md` 为准（§5.5 镜像、§5.10 用户可见变化、§10.4 老写法的迁移），本任务不另写 design / implement，执行清单在本文末尾。由主会话直接写，不派子代理（用户 2026-12-05 决定）。

## Requirements

**R1 注册与删除（必须在同一个提交里）**

- foojay 包的 `init()` 里注册 10 张 profile，名字与现状一致（含 `temurin-ea`）；`main.go` 改为只空白导入 foojay。EA 探测要的 GA 大版本取自一个 x64 的 temurin 实例。
- 删除 `internal/provider/{temurin,corretto,microsoft,zulu,liberica,graalvm,dragonwell,kona,semeru}`（非测试 3457 行、测试 2823 行），以及只被它们用到的注册表代码（如 `Base`）和依赖它们的两个带 `parity` 标签的文件（`capture_test.go`、`parity_live_test.go`）。
- `TestParityOffline` 保留，继续在夹具上零违规——legacy 删除后它是对规则层唯一的回归。

**R2 镜像（设计 §5.5）**

- temurin 走镜像前先 HEAD 探测：状态码 2xx、`Content-Type` 不是 `text/html`、有 `Content-Length` 时等于 `Size`，三者都满足才用镜像，否则直接走官方。
- 从镜像下到的文件校验和或尺寸不符：删文件、回退官方源。现状是有校验和的包不回退、直接报错，这是 M1 记下的既有不对称。
- 其余发行版与 `mirror = "none"` 不走镜像（M1 已实现，不动）。

**R3 老写法的迁移（设计 §10.4）**

- 已装目录改名，接进现有的 `MigrateLegacyDirs`。对照用封闭表，不联网、不按前缀猜：dragonwell 55 个、kona 3 个、semeru 1 个，来源是 M0 对拍里带证据的改名表（例：`dragonwell-21.0.13.1.14+2` → `dragonwell-21.0.13.1.14.2`、`kona-17.0.4.1` → `kona-17.0.4.b2`、`semeru-8u352-b08-openj9-0.35.0` → `semeru-8u352-b08_openj9-0.35.0`）。
- 表里没有的老写法目录一律不动，`doctor` 提示重装。
- 装版本时输入老写法解析不到：报错里提示新写法（表里有的才提示）。

**R4 集成脚本**

- `scripts/integration-test.sh` 按设计 §5.10 更新断言（版本名写法、`available` 的行数）；新增「corretto 历史版本安装 + 无校验和提示」用例。

**R5 文档与 CHANGELOG（原 M3）**

- `AGENTS.md`：删掉 9 个 legacy 包的条目，foojay 条目改成现状；安全一节的网络白名单按新实现更新。
- `README.md`：大版本「有包就列」的说明、dragonwell / kona / semeru 的新老写法对照、`mirror = "none"`。
- `.trellis/spec/backend/version-parsing.md`、`query-cache.md`：与新实现一致。
- `CHANGELOG.md`：变更 / 新增 / 移除，覆盖设计 §5.10 的每一行。

**R6 预发布版与自更新只认正式版（用户 2026-12-05 新增；与切换无关，单独一个提交，排在切换之前）**

- Tag 约定：`vX.Y.Z-beta.N` / `vX.Y.Z-rc.N` / `vX.Y.Z-alpha.N`，核心版本号之后带 `-后缀` 的都算预发布。发版 workflow 在跑之前校验 tag 的形状。
- 带 `-后缀` 的 tag 发出去的 GitHub Release 必须标成 Pre-release：`.goreleaser.yaml` 里显式写 `prerelease: auto`，并核实当前钉住的版本对 `-beta.N` 的判定。
- `jvm upgrade` 与启动时的更新检查只认正式版。现状：两者都调 `/releases/latest`，这个接口本身不返回预发布版；但 `upgrade` 只比较「版本号是否相同」，装了预发布版的用户执行它会退回旧的正式版；更新检查用的比较器把 `0.19.0-beta.1` 排在 `0.19.0` 之后，正式版出来后不会提示。要改：按语义版本的规则比较（预发布版小于同号的正式版、大于更早的正式版），正式版不比当前新就报「已是最新」；响应里带 `prerelease` / `draft` 的一律不当成正式版。
- 预发布版只从 Releases 页手动下载安装，不提供 `jvm upgrade --pre` 之类的入口；不向 winget / scoop 提交预发布版。
- 文档：`AGENTS.md` 的发版一节与 `.trellis/spec/backend/release-pipeline.md` 补预发布约定；CHANGELOG 段落的标题写 `## [0.19.0-beta.1] - 日期`（发版头脚本按它抽取）。
## 约束

- 在分支 `feat/foojay-switch` 上做（删 9 个包属于破坏性较大的改动），合回 main 用 `git merge --no-ff`。
- 分支上的本地提交按执行清单做；推送、合并等用户明说。默认测试不联网的约束不变。

## Acceptance Criteria

- [ ] AC1（R1）9 个 legacy 包目录不存在；`main.go` 只空白导入 foojay；`TestParityOffline` 零违规；`go list -deps .` 含 foojay 与 internal/checksum。
- [ ] AC2（R1）本机 `available <distro> --json --refresh` 对 10 张 profile × 2 个架构的大版本集合，与 M1 live 对拍的 lists 档逐个相同。
- [ ] AC3（R2）镜像探测的三个条件各有单测；镜像文件校验失败、尺寸失败都回退官方，各有单测。
- [ ] AC4（R3）三类改名的迁移各有单测；表里没有的目录不动且 `doctor` 有提示；老写法报错带新写法。
- [ ] AC5（R4）集成脚本在 CI 上实跑通过（新增用例包含在内）。
- [ ] AC6（R5）AGENTS.md、README、两份 spec、CHANGELOG 定稿，CHANGELOG 覆盖设计 §5.10 的每一行。
- [ ] AC7 `make fmt`、`make vet`、`make test`、`make test-race` 通过。
- [ ] AC8（R6）版本比较的表测覆盖「beta < 同号正式版」「beta > 更早的正式版」「rc > beta」「alpha < beta」；当前是更新的预发布版时 `upgrade` 不降级；响应带 `prerelease: true` 时拒绝当成正式版；`.goreleaser.yaml` 过 `goreleaser check`。

## 评审记录（2026-12-05）

- **镜像文件校验失败回退官方源（R2 第二条）：做。** 用户原话：“校验和对不上就删掉镜像下来的文件，自动改从官方源下一次，这个没问题。”
- foojay 不可达时用过期缓存：用户决定“目前先不考虑”，记在 Out of Scope。
- R6 的两个默认做法（放进本任务、单独一个提交；预发布版只从 Releases 页手动下载，不提供 `upgrade --pre`）用户未提异议，按默认执行。
- 用户确认了上面第一条、对 PRD 其余内容未提异议，据此开工。
- **推送仍需单独授权**：集成脚本只能在 CI 上跑（本机跑会改注册表和 PATH），做完要把分支推到 origin 再触发 CI，main 上积压的 13 个提交会随分支一起上去。
## Out of Scope

- P3（CI 金丝雀与镜像健康）：用户同意从本轮拿掉。
- foojay 不可达时用过期缓存（父任务 design §5.6 的可选增强）：用户 2026-12-05 决定目前先不考虑。
- `doctor` 的镜像状态页、元数据源可达性检查。
- 发版与打 tag。

## 执行清单

1. 开分支 `feat/foojay-switch`。
2. R6：预发布支持（单独一个提交）。
3. R1：`init()` 注册、`main.go` 换导入、删 9 个包与两个 `parity` 文件 → 编译、vet、全量测试、`TestParityOffline`。
4. R3：迁移的封闭表与报错提示。
5. R2：镜像探测与回退。
6. R4：集成脚本。
7. R5：文档与 CHANGELOG。
8. 本机验证（AC2–AC4、AC7、AC8）→ 请用户授权推送 → CI 集成（AC5）→ 请用户授权合并。
