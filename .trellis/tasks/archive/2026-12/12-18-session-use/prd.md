# 会话级版本切换（use --session）

## Goal

让用户能「只在当前终端」换 JDK：`jvm use 17 --session` 只改当前 shell 的 `JAVA_HOME` / `PATH`，不动全局 `current` junction，因此不影响其他终端、正在运行的 IDE 与构建。

## Background

`jvm use` 与 cd 自动切换（`use --auto`）改的都是同一个全局 junction（`~/.jvm/current`）：

- 终端 A `jvm use 8` 之后，终端 B、IDE 里新起的构建、后台服务重启都会拿到 8。
- 在项目目录 `cd` 进去触发自动切换，同样会把别的窗口切走。
- README 只写了「新终端自动生效」，没提这一点（`docs-faq` 先补说明）。
- 现有的无副作用方案是 `jvm exec <版本> -- <命令>`（子进程注入），但不能让「这个终端之后所有命令」都用某版本。

shell 集成脚本（`internal/shell/shell.go`，PowerShell / bash 各一份，当前 `# jvm-integration: v3`）在 `jvm use` 之后把会话的 `JAVA_HOME` 写回 `~/.jvm/current`、把 `current\bin` 提到 PATH 最前。

## 待决策

1. 选项名：`--session`（倾向）、`-s`、`--local`、`--shell`？
2. 是否要把自动切换也改成会话级（配置 `autoswitch_scope = "session"`，默认仍 `global` 以保持现状）？首版**不做**，只在 design 里留扩展点——同意吗？
3. CMD 没有 shell 集成，`--session` 在 CMD 下必然无法生效；报错并指向 `jvm exec`，同意吗？

## Requirements

1. `jvm use [distro@]版本 --session`：解析版本（与普通 `use` 同一规则），**不改 junction、不写注册表、不清自动切换状态**；仅当前会话生效，子进程（IDE / 构建 / 另开的子 shell）继承。
2. 没有 shell 集成（CMD、或没装集成）时 `--session` 明确失败并提示 `jvm exec` 或安装集成，**不静默成功**。
3. 会话级状态可观察：`jvm current` 与 `jvm doctor` 识别会话覆盖，显示「会话级: temurin-17.0.x（全局: temurin-21.0.x）」；`doctor` 的「PATH 冲突」检查不得把会话 bin 排在 current/bin 之前当成问题。
4. 退出会话覆盖：普通 `jvm use <版本>`（全局）会清除会话覆盖并回到 junction 语义；另提供 `jvm use --reset`（或 `--session --reset`）只清除会话覆盖。
5. `jvm home <版本>`（新增一个可选参数）打印该版本的真实目录——shell 集成脚本靠它拿路径，也方便用户脚本；无参仍打印 `JAVA_HOME`（junction）。
6. 补全：`use` 的补全加上 `--session`；`help-flag` 的用法文本同步。
7. 不改既有 `use` / `use --auto` 的行为；集成脚本版本号升到 v4，旧脚本无需用户手动操作（`EnsureIntegration` 已有「已注入则替换为新版本」）。

## Acceptance Criteria

- [ ] 单测：`jvm home <版本>` 的解析与错误；`--session` 在无 shell 集成标记（`JVM_WRAPPED` 未设）时报错；`--session` 不调用 `switchTo`（junction 不变）。
- [ ] shell 脚本单测（`internal/shell/shell_test.go` 同类）：PowerShell / bash 脚本含新分支、仍纯 ASCII、`bash -n` 通过。
- [ ] `doctor` 单测：设置 `JVM_SESSION_HOME` 时 PATH 冲突检查不误报；`doctor --json` 的 `checks` 数量与名称不变（DTO 契约）。
- [ ] `scripts/integration-test.sh`（Git Bash，CI 跑）：`use 17 --session` 之后会话内 `java -version` 是 17、`~/.jvm/current` 仍指向原版本；子 shell 继承；`use 21` 清除覆盖。
- [ ] 文档：`docs/commands*.md` 新增「会话级切换」一节并与「cd 自动切换」一节互相引用；README「工作原理」补一句；`docs-faq` 的「全局切换」说明更新；CHANGELOG `[Unreleased]`；AGENTS.md 命令面描述。

## Out of Scope

- 自动切换的会话级模式（见待决策 2）。
- CMD 支持。
- 持久化会话状态（关掉终端即消失，这是特性）。
