# doctor --strict 失败时非零退出

## Goal

`jvm doctor --strict` 在存在失败项（✗）时以非零退出码结束，让 CI / 脚本不必解析 `--json` 的 `ok` 字段就能判断环境是否健康。

## Background

`doctor` 默认退出码恒为 0（`internal/doctor/doctor.go` 的注释与 `docs/commands.zh-CN.md` 都明确：诊断是报告不是断言）。这个契约保持不变。需求只是新增一个显式开关。

## Requirements

1. `jvm doctor --strict`：全部检查通过 → 退出 0；有任一失败项 → 打印报告后退出 1。
2. `--strict` 与 `--json` 可同时使用：stdout 仍是完整 JSON 报告（`ok:false` 时），随后退出 1。
3. `--strict` 与 `--fix`：按**修复后**的状态判定退出码（修复完重新跑一遍检查），修复成功且全绿 → 0。若实现上不便重跑检查，则 `--strict --fix` 明确互斥并报错，与 `--fix --json` 互斥同款（见 Open Questions）。
4. 默认（不带 `--strict`）行为与退出码不变。
5. 参数解析放进同一处（`main.go` 的 doctor 分支目前内联解析），新增 `--strict` 同时更新 `doctor --help`（`help-flag`）与补全脚本的选项列表。

## Open Questions

- `--strict --fix` 是互斥还是「修复后重检」？倾向重检，因为 `applyFixes` 之后环境确实变了；需要看 `Run` 的结构是否允许在不重复打印的前提下重跑 `checks`。
- 有些失败项在集成测试 / 关自举场景下是「预期内 ✗」（shell 集成、补全）；`--strict` 不为此豁免，脚本方自行取舍。

## Acceptance Criteria

- [ ] 单测：构造一组含 ✗ 的检查结果，`--strict` 返回非零、不带返回 0；`--json --strict` stdout 为合法 JSON 且 `ok=false`、退出非零。
- [ ] `scripts/integration-test.sh` 加用例：软检查步骤（关自举后 shell 集成必 ✗）下 `doctor` 退出 0、`doctor --strict` 退出非零。
- [ ] 文档：`docs/commands*.md` 的 doctor 一节与「`doctor` 在检查失败时退出码仍为 0」那段话更新；CHANGELOG `[Unreleased]` 新增。

## Out of Scope

- 改变默认退出码；按检查项分不同退出码。
