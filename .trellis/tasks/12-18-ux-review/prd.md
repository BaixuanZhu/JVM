# CLI 使用体验改进（用户视角审查）

## Goal

2026-12-18 从使用者角度把 jvm 跑了一遍（隔离 `JVM_HOME`，只跑只读命令，没真装 JDK），得出一组体验缺口。本父任务持有需求清单、任务地图与整体验收，具体实现分在 10 个可独立规划、实现、验收、归档的子任务里。

## Background：审查发现（原始证据）

| # | 现象（实测） | 对应子任务 |
|---|---|---|
| 1 | `jvm install --help` 先联网查询再报「无效的版本号: --help」；`jvm use --help` 报「还没有安装任何版本」并提示 `jvm install temurin@--help`；只有 `help`/`-h`/`--help` 顶层有效 | help-flag |
| 2 | `jvm instal 21` / `jvm i 21` / `jvm which` 都是「未知命令」后倒出约 30 行完整帮助，正确命令被挤出屏幕，没有建议；`ls`、`rm` 别名存在但帮助里没写 | unknown-cmd-hint |
| 3 | `install 21.0` 报「没有找到 21.0 版本」；`install lts` / `install latest` 报「无效的版本号」；用户必须知道 `21.0.13.1+2` 这类完整写法 | version-prefix-lts |
| 4 | `use` 与 cd 自动切换改的都是同一个全局 junction，会把其他终端、正在运行的 IDE / 构建一起切走；README 只写了「新终端自动生效」 | docs-faq（说明）+ session-use（能力） |
| 5 | `doctor` 有 ✗ 项时退出码仍是 0（文档已声明），CI / 脚本只能解析 `--json` | doctor-strict |
| 6 | 更新检查没有关闭开关；`jvm 有新版本…` 会出现在 `version` / `help` / `list` 等所有命令之前 | update-check-optout |
| 6a | **缺陷**：该提示用 `fmt.Printf` 写 **stdout**，实测 `jvm list --json` 在有新版本时输出首行是提示文字，`jq` 解析失败；与「`--json` 下 stdout 纯净」的契约矛盾（初次审查时误以为走 stderr，复核代码后更正） | update-notice-stderr |
| 7 | Temurin 默认镜像是清华 TUNA，海外用户可能更慢（镜像不通时已有探测回退到官方源） | 不做（见「明确不做」），FAQ 里补一条说明（docs-faq） |
| 8 | README 留着「待补：GIF」注释，没有 FAQ（杀软 / 代理 / IDE） | docs-faq |
| 9 | `jvm current` 总是实际执行 `java -version`（5 秒超时），多行输出不适合脚本与提示符 | current-fast |
| 10 | 装完还要再敲一条 `jvm use`；`list` / `uninstall` 看不到占用空间 | install-list-polish |

## 任务地图

| 子任务 | 优先级 | 规模 | 产物 |
|---|---|---|---|
| `12-18-update-notice-stderr` | **P1（缺陷）** | 轻量（PRD） | 更新提示改走 stderr，补回归测试 |
| `12-18-help-flag` | P1 | 轻量（PRD） | 每个子命令的 `-h/--help` 与 `jvm help <命令>` |
| `12-18-unknown-cmd-hint` | P1 | 轻量（PRD） | did-you-mean 建议、精简输出、别名入帮助、命令表单一出处 |
| `12-18-version-prefix-lts` | P1 | **复杂**（PRD + design + implement） | 版本前缀匹配、`lts` / `latest` 关键字 |
| `12-18-session-use` | P2 | **复杂**（PRD + design + implement） | `use --session` 会话级切换 |
| `12-18-doctor-strict` | P2 | 轻量（PRD） | `doctor --strict` |
| `12-18-update-check-optout` | P2 | 轻量（PRD） | 关闭开关 + 提示收窄 |
| `12-18-docs-faq` | P2 | 轻量（PRD） | README / commands 文档补强 |
| `12-18-current-fast` | P3 | 轻量（PRD） | `current --short` |
| `12-18-install-list-polish` | P3 | 轻量（PRD） | `install --use`、`list --size` |

建议顺序（不是依赖关系）：**`update-notice-stderr` 最先**（缺陷、改动极小，且是 `update-check-optout` 的前置）；`unknown-cmd-hint`（建命令表）→ `help-flag`（消费命令表）连做；然后 `version-prefix-lts`；`docs-faq` 的「全局切换」一节先于 `session-use` 落地，`session-use` 落地后回头更新那一节。`doctor-strict` / `update-check-optout` 都动 `main.go` 与配置层，注意先后合并冲突。

## 明确不做

- **改变 Temurin 默认镜像策略**（原子任务 `mirror-default`，已删除）：2026-12-18 用户决定默认 Temurin 继续走清华 TUNA 镜像，不做评估也不改默认值。已有的 HEAD 探测与官方源回退、`mirror = "none"` / `JVM_MIRROR` 关闭方式保持不变；`docs-faq` 的 FAQ 里只需如实写明这一默认与关闭方法。

- **统一各发行版的版本号格式**（审查时曾提出 Temurin 8 的 `jdk8u514-b01` 与其他行写法不同）：版本名来自上游，各发行版格式本就不同，AGENTS.md 已固化「版本名只由列表项自己的字段推出」，不做归一化。2026-12-18 用户确认。
- 不改 `--json` 的 DTO 与字段含义；不改退出码的既有契约（`doctor` 默认仍为 0）；不新增运行时依赖。

## 跨子任务的共同约束

1. 代码注释与用户可见文案一律中文；错误用 `fmt.Errorf("...: %w", err)` 包裹。
2. 只读命令的 `--json` 下 stdout 保持纯净；新增的提示 / 建议一律走 stderr。
3. 命令名、别名、选项只许有一份权威表（路由 / 帮助 / 补全 / 建议共用），不再各抄一份。
4. 涉及真实下载 / 安装 / 注册表的验证，一律加进 `scripts/integration-test.sh` 在 CI 跑；本机只做单测与不下载 JDK 的只读检查。
5. 用户可见变更记入 `CHANGELOG.md` 的 `[Unreleased]`，并同步 `README*.md` / `docs/commands*.md` 与 AGENTS.md 中对应的命令面描述。
6. 改动合入后按既有「先 rc 预发布、验证后再正式版」流程发版，不改发版流程本身。

## 整体验收

- [ ] 10 个子任务各自满足自己的验收标准并已归档。
- [ ] `go vet ./...`、`go test ./...`、`go test -race ./...` 通过；`make build` 产物手工走一遍审查里的各条现象，逐条确认已改善或已按决策保留。
- [ ] 回归审查脚本的输出里不再出现：子命令 `--help` 触发联网 / 误导提示；未知命令整屏帮助。
- [ ] CHANGELOG、README（中英）、`docs/commands*.md`、AGENTS.md 命令面描述一致。

回归审查脚本（隔离环境，只读；不要跑 `pin` / `use`，会写仓库或注册表）：

```powershell
$env:JVM_HOME="$env:TEMP\jvmtest\home"; $env:JVM_NO_BOOTSTRAP="1"
jvm install --help; jvm use --help; jvm instal 21; jvm install 21.0; jvm install lts
jvm doctor --strict; echo $LASTEXITCODE
```
