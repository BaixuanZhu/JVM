# 执行计划：版本前缀匹配与 lts / latest

前置：prd.md「待决策」三项已由用户确认；`task.py start` 后进入实现。

## 1. 读规范与定位

- [ ] 读 `.trellis/spec/backend/version-parsing.md`（Contract 与回归注册表）、`query-cache.md`（大版本列表的缓存统一入口名）。
- [ ] `grep -rn "ResolveVersion(" --include=*.go`：列出全部调用点，标注「前缀 OK」/「必须精确」（`uninstall`、`update`、`outdated` 等）。
- [ ] 确认 `app.CompareVersions`、`IsPureMajor`、`ParseVersionSpec` 当前签名与测试位置（`internal/app/version_test.go`）。

## 2. `internal/app`：纯函数 + 单测

- [ ] `IsDottedPrefix`、`HasVersionPrefix`（`version.go`）。
- [ ] `version_test.go` 注册表驱动：各发行版真实版本名 × {精确、前缀命中、段边界不命中、dot-less 不进入}。

## 3. foojay 适配器

- [ ] `Resolve` 在 `looseCandidates` 落空之后加前缀档；单测用现有夹具（`ids-*.jsonl.gz` 与列表夹具，见 AGENTS.md Known gotchas），`TestParityOffline` 增加前缀用例；断言不多发 `/ids`。
- [ ] `errNotFound` 的候选提示（方案 A 的报错改进）。

## 4. junction + cmd

- [ ] `ResolveVersion` 前缀档；`uninstall` 走精确（加选项或拆函数）；调用点逐个改。
- [ ] `installRemote`：`lts` / `latest` 关键字解析 + 回显「输入 → 解析结果」；`pickKeyword` 纯函数 + 表驱动单测（含 ARM64 只剩部分大版本的场景、microsoft 只有 LTS 线）。
- [ ] `use` / `exec` / `pin` 的关键字拒绝文案。
- [ ] `cmd` 层单测：`resolveUseDir` 的前缀行为、`uninstall` 拒绝前缀。

## 5. 文档与脚本

- [ ] `version-parsing.md` 增补前缀匹配契约；AGENTS.md 里 `ResolveVersion` 与适配器 `Resolve` 的描述；`docs/commands*.md` 与 `README*.md` 示例；CHANGELOG `[Unreleased]`。
- [ ] `scripts/integration-test.sh`：加 `install temurin@<前缀>` / `lts` 用例，`bash -n scripts/integration-test.sh` 本机通过；**不在本机下 JDK**。

## 6. 验证

- `make fmt && make vet && make test && make test-race`。
- 本机只读冒烟（隔离 `JVM_HOME`、`JVM_NO_BOOTSTRAP=1`）：`jvm available temurin --json` 对照；`install 21.0` / `install lts` 在断网时的错误文案；`install lts --help`（依赖 `help-flag`）。
- 推送后 `gh workflow run ci.yml --ref main`，下载日志核对集成用例断言。

## 7. 收尾

- 提交：`feat(version): 支持点分前缀匹配与 lts/latest 关键字`（Conventional Commits，中文）。
- 回写 spec；`task.py finish` / `archive`。
