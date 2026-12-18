# 未知命令的 did-you-mean 建议与精简输出

## Goal

用户敲错命令时，给一条「你是不是想: jvm install」式的建议，而不是倒出整屏帮助；并把已存在但没写进帮助的别名正式列出来。

## Background

现状（`main.go` 的 `default` 分支）：`jvm instal 21` 先打印「未知命令: instal」，紧接着输出完整 `usage()`（约 30 行），真正有用的那行被挤出屏幕。别名 `ls`（= list）、`rm`（= uninstall）已在路由里，但 `jvm help` 没写，用户不知道；`remove`、`i`、`which` 等常见写法一概报未知命令。

命令名目前在三处各抄一份：`main.go` 的 switch、`usage()` 的帮助文本、`internal/shell/completion.go` 的补全。

## Requirements

1. 建立**命令表**（单一出处）：命令名、别名、一行摘要、是否出现在帮助里。`main.go` 路由、`usage()`、补全脚本的命令列表、本任务的建议、`help-flag` 的用法查找全部从这张表派生。
2. 未知命令输出（stderr，退出码 1）：
   ```
   未知命令: instal
   你是不是想: jvm install
   运行 jvm help 查看全部命令
   ```
   无近似命令时省略中间一行；**不再打印整屏帮助**。
3. 建议算法：对命令名与别名做编辑距离（Damerau-Levenshtein，阈值 ≤2；或输入是某命令的前缀且唯一），取最近的一个，平手取表中靠前者。不引入第三方依赖。
4. 别名：把 `ls`、`rm` 写进帮助（`list, ls` / `uninstall, rm`）。是否新增 `remove`、`i`（见 Open Questions）。
5. `jvm`（无参）与 `jvm help` 仍输出完整帮助，只改未知命令路径。

## Open Questions

- 新增别名要不要：`remove`（= uninstall）、`i`（= install）、`which`（新命令，打印 java 实际路径）。倾向：加 `remove`；`i` 太短、与未来命令冲突风险大，不加；`which` 不在本任务范围，另行评估。

## Acceptance Criteria

- [ ] `jvm instal`、`jvm unistall`、`jvm lst`、`jvm updat` 各给出正确建议；`jvm zzzz` 无建议、也不整屏帮助；退出码均为 1。
- [ ] 命令表是唯一出处：新增一个命令只改一处，单测断言路由 switch、帮助文本、补全命令列表三者与命令表一致（防漂移，参照 `TestRegisteredNames` 的做法）。
- [ ] 帮助里能看到 `ls` / `rm`；补全脚本包含别名（或明确决定不补全别名并写进注释）。
- [ ] CHANGELOG `[Unreleased]` 新增条目。

## Out of Scope

- 子命令级别的参数拼写建议（如 `--forc`）。
- 新命令（`which` 等）。
