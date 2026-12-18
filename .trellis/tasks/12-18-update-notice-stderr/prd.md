# 更新提示改走 stderr（修复污染 stdout）

## Goal

jvm 自身的「有新版本」提示不再写进 stdout，避免破坏 `--json` 与 `jvm home` 等供脚本消费的输出。

## Background（实测发现的缺陷）

`internal/updatecheck/updatecheck.go` 的 `Run()` 把 `fmt.Printf` 注入为提示输出，即写 **stdout**。2026-12-18 实测（隔离 `JVM_HOME`，更新检查在节流窗口外时）：

```
> jvm list --json 2>$null
jvm 有新版本 v0.19.0 (当前 0.1.0-dev), 运行 jvm upgrade 升级
{"installed":[]}
```

即 `jvm list --json | jq` 在每次有新版本发布后的首次运行会因这行文字解析失败。这与 AGENTS.md / `docs/commands.zh-CN.md` 声明的「`--json` 下 stdout 纯净」「`doctor --json` stdout 始终是纯 JSON 或空」直接矛盾，`jvm home`（供脚本 / IDE 引用）同理。24h 节流让它很难在测试里复现，所以一直没被发现。

## Requirements

1. 提示改写 stderr（`fmt.Fprintf(os.Stderr, …)`）；文案不变。
2. 提示的注入点保持可测（`printer` 参数），单测断言写入的是 stderr 通道：把 `Run` 的 printer 由 `fmt.Printf` 改为一个写 `os.Stderr` 的函数，`check` 签名不变。
3. 回归：在有新版本、节流窗口外的条件下，`list --json` / `outdated --json` / `doctor --json` / `available --json` / `home` 的 stdout 不含提示行。
4. 同步检查其他「启动期副作用」有没有写 stdout：`shell.EnsureIntegration`、`env.EnsureUserPath`、`junction.MigrateLegacyDirs`、`upgrade.CleanupStaleBak` 的提示输出通道（MigrateLegacyDirs 的失败已走 stderr；其余逐个核对，有写 stdout 的一并改）。

## Acceptance Criteria

- [ ] `updatecheck` 单测：断言提示经由 stderr 通道输出（可用注入 printer 或重定向 `os.Stderr` 的方式）。
- [ ] 一个集成级用例（`go test` 内起子进程，或 `scripts/integration-test.sh` 加一条）：伪造过期的 `update-check.json` 与可达的 tag 来源后，运行 `jvm list --json`，stdout 能被 JSON 解码。网络依赖的版本只放 CI 集成脚本，本机用 fake fetcher 的单测。
- [ ] 其他启动期副作用核对结果写进 PR / 提交说明；有改动的补单测。
- [ ] CHANGELOG `[Unreleased]` 的「修复」里记一条。

## Out of Scope

- 提示出现的命令范围与关闭开关（在 `update-check-optout`）。
- 更新检查的节流间隔与来源。
