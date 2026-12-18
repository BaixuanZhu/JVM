# 子命令支持 -h/--help

## Goal

`jvm <命令> -h` / `--help` 与 `jvm help <命令>` 打印该命令自己的用法，不联网、不读本地状态、不产生任何副作用。

## Background

现状：只有顶层 `jvm help` / `-h` / `--help` 有效。子命令把 `--help` 当成普通参数：

- `jvm install --help` → 先打印「正在查询 Temurin (Adoptium) --help ...」联网，再报「无效的版本号: --help」。
- `jvm use --help` → 「还没有安装任何版本」+「先安装: jvm install temurin@--help」（误导）。
- `jvm exec`、`uninstall`、`completion`、`init` 缺参时有各自的用法文案，写在各自实现里，与 `jvm help` 的一行摘要是两份。

## Requirements

1. 路由层（`main.go`）在分发前判断：子命令的参数里出现 `-h` / `--help`，或形如 `jvm help <命令>`，即打印该命令的用法并以 0 退出，不执行命令逻辑。
2. **`--` 之后的参数不拦截**：`jvm exec 17 -- java --help` 的 `--help` 属于被执行的命令。
3. 每个命令的用法文本：语法行、选项表（含短名）、1–3 个示例、指向 `docs/commands.zh-CN.md` 的一句话。覆盖 `install / use / pin / list / cache / available / outdated / update / uninstall / current / home / exec / doctor / init / completion / upgrade / version`。
4. 用法文本单一出处：缺参时的错误用法（如 `install` 无参）改为引用同一份；顶层 `jvm help` 的一行摘要也出自同一张命令表（命令表由 `unknown-cmd-hint` 建立，本任务消费它）。
5. 输出走 stdout、退出码 0；`help <未知命令>` 走 `unknown-cmd-hint` 的建议路径、退出码 1。
6. 帮助路径保证零网络：不触发更新检查的网络请求（更新检查有 24h 节流，但帮助路径应旁路它）。

## Acceptance Criteria

- [ ] 上面 17 个命令的 `-h` 与 `--help` 都打印各自用法、退出码 0；单测遍历命令表断言非空且含命令名。
- [ ] `jvm install --help`、`jvm use --help` 零网络（单测断言路由层在任何 provider 调用前返回）。
- [ ] `jvm exec 17 -- java --help` 仍把 `--help` 交给 java（单测覆盖参数切分）。
- [ ] `jvm use --auto`、`doctor -j` 等既有标志不受影响（`-h` 没有被任何命令占作它用，实现前 grep 确认）。
- [ ] 补全脚本不需要变化；补全回归测试（`internal/shell` 的 `bash -n` 等）通过。
- [ ] CHANGELOG `[Unreleased]` 新增条目；`docs/commands*.md` 补一句「每个命令支持 `--help`」。

## Out of Scope

- 彩色 / 分页输出；man 页；英文帮助。
- 未知命令的建议逻辑（在 `unknown-cmd-hint`）。

## Notes

- 与 `unknown-cmd-hint` 共享命令表：先做 `unknown-cmd-hint` 建表，再做本任务；也可合并实现、分两次提交。
