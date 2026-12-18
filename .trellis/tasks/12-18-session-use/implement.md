# 执行计划：会话级版本切换

前置：prd.md「待决策」三项已确认；`help-flag` / `unknown-cmd-hint` 的命令表已落地（本任务给 `use` 加选项要登记在表里）；`docs-faq` 的「全局切换」说明已落地。`task.py start` 后进入实现。

## 1. 读与定位

- [ ] 读 `internal/shell/shell.go`（两份脚本与 `EnsureIntegration` 的替换逻辑）、`shell_test.go`（脚本断言方式）、`cmd.Use` / `UseAuto` / `Home` / `Current`、`doctor.checkPathConflict` 与其单测。
- [ ] 读 `.trellis/spec/backend/bootstrap-guard.md`（profile 写入侧契约，脚本改动不能破坏易失目录守卫）。

## 2. 二进制侧

- [ ] 抽 `resolveUseTarget`，`Use` 改为调用它，行为不变（先跑全量单测确认无回归，单独一个提交）。
- [ ] `jvm home <版本>`：带参分支 + 单测（成功、未装、版本无效、无参不变）。
- [ ] `UseSession`：`JVM_WRAPPED` 守卫、不 `switchTo`；`main.go` 解析 `--session` / `--reset`，与 `--auto` 互斥；单测（用临时 `JVM_HOME` + 假版本目录）。
- [ ] `Current` 的会话行；`exec` 无版本兜底顺序；`doctor.checkPathConflict` 适配 + 单测（含 `--json` 的 checks 数量不变）。

## 3. shell 集成脚本 v4

- [ ] PowerShell 与 bash 脚本新增 `--session` / `--reset` 分支；`--auto` 不清覆盖；版本标记 v3 → v4；纯 ASCII。
- [ ] 补全脚本：`use` 的选项补全。
- [ ] `shell_test.go`：新增断言（含 v4 标记、`JVM_WRAPPED`、`--auto` 守卫）；`bash -n` 校验。

## 4. 集成测试与文档

- [ ] `scripts/integration-test.sh` 加会话级用例（Git Bash：先 `use A` 全局，再 `use B --session`，断言会话内 java 版本为 B、`current` 链接仍指向 A、子 shell 继承、`use A` 清除覆盖）。**注意 Git Bash 下传 flag 不必转义 `--session`（只有单个 `/c` 这类需要 `//c`）**。本机只 `bash -n`，不下 JDK。
- [ ] 文档：`docs/commands*.md`（新增会话级一节、对照表）、README 工作原理、`docs-faq`、CHANGELOG、AGENTS.md 命令面与 shell 集成版本号描述。

## 5. 验证

- `make fmt && make vet && make test && make test-race`。
- 本机不改注册表：隔离 `JVM_HOME` + `JVM_NO_BOOTSTRAP=1` 下 `jvm home <版本>` 的单测级验证；wrapper 行为靠 CI 集成脚本。
- 推送后 `gh workflow run ci.yml --ref main` 核对日志。

## 6. 收尾

- 提交拆分：`refactor(cmd): 抽出 resolveUseTarget` → `feat(cmd): home 支持指定版本` → `feat(shell): 会话级切换 use --session`。
- 回写 spec（shell 集成 v4 契约）；`task.py finish` / `archive`。
