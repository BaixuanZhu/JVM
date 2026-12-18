# jvm 自身更新检查的关闭开关与提示收窄

## Goal

内网 / 离线 / 不想被打扰的用户能关掉 jvm 自身的更新检查；提示只出现在有意义的命令之后。

## Background

- `updatecheck.Run()` 在 `main.go` 每次启动无条件调用（24h 节流，读写 `~/.jvm/update-check.json`，请求 GitHub API）。
- 配置层只有 `mirror` / `arch` / `autoswitch` / `install_dir` 四项，环境变量只有对应四个 `JVM_*`（外加 `JVM_NO_BOOTSTRAP`）。更新检查没有任何开关。
- 提示出现在任何命令之前，含 `version` / `help` / `home` / `exec`。
- 提示的输出通道缺陷由 `update-notice-stderr` 单独修；本任务假定它已先落地（提示在 stderr）。

## Requirements

1. 新增配置项 `update_check`（bool，默认 `true`）与环境变量 `JVM_NO_UPDATE_CHECK`（非空且不是 `0` / `false` 即关闭）。优先级沿用既有约定：环境变量 > 配置文件 > 默认。非法值打一行 stderr 警告并忽略（与 `JVM_AUTOSWITCH` 同款）。
2. 关闭时 **既不发网络请求、也不读写 `update-check.json`**。
3. 收窄范围：这些命令不触发检查也不显示提示——`version`、`help` 与 `-h/--help`、`home`、`exec`、`completion`、`init`、`use --auto`（shell 钩子频繁调用）。保留：`install` / `use` / `list` / `available` / `outdated` / `update` / `doctor` / `upgrade` 等人手敲的命令。
4. stderr 不是终端（被重定向 / 管道）时不显示提示，也不发请求：避免脚本场景里的隐形网络访问。检测方式用 `golang.org/x/sys` 已有依赖（先确认 go.mod 里是否已有），否则用 `os.Stderr.Stat()` 的 `ModeCharDevice` 判断，不新增依赖。
5. `doctor` 增加一项非失败的信息行或在配置检查里显示 `update_check` 的当前状态（可选，见 Open Questions）。

## Open Questions

- 要不要把 `exec` 也列入保留：`exec` 的 stdout / stderr 属于被执行的命令，不应有 jvm 的提示 —— 倾向不检查。
- 第 5 条是否值得：多一项诊断会改变 `doctor --json` 的 `checks` 数量（DTO 契约）；倾向不加，只在 `docs` 说明。

## Acceptance Criteria

- [ ] 单测：`Config` 解析 `update_check`、环境变量优先级、非法值警告；`Run` 在关闭时不调用 fetcher、不写时间戳文件（注入假 fetcher 断言）。
- [ ] 单测：命令白名单 / 黑名单表驱动断言（哪些命令触发检查）；stderr 非 TTY 时跳过。
- [ ] `docs/commands*.md` 的「配置」「环境变量」节、README 配置说明补上新项；CHANGELOG `[Unreleased]` 新增。
- [ ] `jvm help` 的 `--json` 输出、`list --json` 等不受影响。

## Out of Scope

- 更新检查的节流间隔、来源（GitHub Releases）与预发布版处理（已有 `CompareReleaseVersions` 契约）。
- 自动下载 / 自动升级。
