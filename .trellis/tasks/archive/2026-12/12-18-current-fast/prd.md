# jvm current --short 脚本友好输出

## Goal

给 `jvm current` 一个只读 junction、单行输出的模式，供脚本、提示符（prompt）与状态栏使用；默认输出保持不变。

## Background

`cmd.Current`：打印「当前版本: <目录名>」，然后实际执行 `java -version`（5 秒超时）并缩进输出，共多行。对脚本不友好（要解析多行、且每次拉起一次 JVM，冷启动几百毫秒），审查时曾倾向「默认改成快速模式」，但这是行为变化；`jvm current` 的帮助与文档明确写着「会实际执行 java -version」，用户可能依赖它做验证。**因此做成可选开关，默认不动。**

## Requirements

1. `jvm current --short`（`-s`）：只读 `junction.ReadTarget()`，打印单行 `<distro>-<version>`（与 `junction.DisplayName` 同形），不执行 java。无选中版本时：stdout 为空、退出码 1、stderr 给提示（脚本里 `if jvm current -s` 可直接判断）。
2. `jvm current --verify`（可选别名，等同现有默认）不必新增；文档只描述默认行为 = 验证。
3. 会话级覆盖（若 `session-use` 已落地）：`--short` 输出会话覆盖的版本；与 `session-use` 的 Current 行为保持一致（读 `JVM_SESSION_HOME`）。
4. `current` 的 `-h` 用法（`help-flag`）与补全同步。

## Acceptance Criteria

- [ ] 单测：有 / 无选中版本两种情形的输出与退出码；`--short` 不触发 `exec.Command`（注入或结构上保证）。
- [ ] 默认 `jvm current` 输出逐字不变（单测固定住）。
- [ ] `docs/commands*.md` 的 `jvm current` 条目补 `--short`；CHANGELOG `[Unreleased]` 新增。

## Out of Scope

- `current --json`；改变默认行为。
