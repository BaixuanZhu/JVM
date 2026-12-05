# M1 实施清单

按步骤执行，每步末尾跑该步的验证命令；带 ★ 的是评审门禁，停下等用户看结果。设计与本文不符时在 `design.md` 末尾回写「实施偏差」，不要悄悄改口径。

## 0. 开工前置 ★（`task.py start` 之前）

- [x] 本 PRD、`design.md`、本清单已由用户评审（2026-12-05，「通过，按默认做法开工」）；提请确认的三处（Q2 的落地、提示打在哪、live 对拍分两档）有结论。其中「提示打在哪」在评审后做了小修订（改由 `internal/jdk` 打印，见 PRD 的 R3 与 Notes），已告知用户，未提异议即按修订执行。
[x] ] P1、P2 已完成、通过复核、改动已在工作区（`internal/checksum` 可编译；`app.Asset` 已有 `Size`）。记下 P1 实际交付的接口，`design.md` §4 的 `checksumDeps` 按它对齐。
[x] ] `make test` 是绿的；`TestParityOffline` 零违规（M0 的基线还在）。
[x] ] `implement.jsonl`、`check.jsonl` 有真实条目。

## 1. 规则层的小改（`merge.go`）

- [x] `indexEntries` 拆成「归类 + Prepare」「建 entry」「去重」三段，对外行为与签名不变（M0 的表测一行不改）。
- [x] 新增 `candidates(accepted []Package, p *profile, name string) []entry`：去重之前、名字相同的全部条目。表测覆盖 zulu 同名多包（一条带内联校验和、一条不带）与 semeru 同文件两 tag。
- 验证：`go test -count=1 ./internal/provider/foojay/`

## 2. 客户端（`client.go` + `client_test.go`）

- [x] `Client`（`Base`、`HTTP`）、`List`、`ByID`；地址由 `listURL` 生成，根地址可换。
- [x] 错误：传输失败与非 200 两种文案，`/ids` 的 400 点名包 id；空结果返回空切片。
- [x] httptest 回放夹具的表测：20 个组合的请求地址逐项正确（EA 带 `version`）、解码条数等于 manifest 的 `count`、404 / 500 / 畸形 JSON / `/ids` 400。
- 验证：`go test -count=1 -run 'TestClient' ./internal/provider/foojay/`

## 3. 适配器的列表侧（`adapter.go` + `adapter_test.go`）

- [x] `Adapter`、`NewAdapter`、选项 `WithGAMajors`、`Configure`（arch 规范化与回退、mirror 保存）、`warn` 注入。
- [x] 进程内记忆 `listMemo`：同键只发一次列表请求，失败不固化。
- [x] `Name` / `DisplayName` / `Available` / `LatestPatch` / `ListVersions`。
- [x] 表测：按 URL 分发的假 `RoundTripper`（foojay 走夹具，厂商地址回录下的旁路原文）；20 个组合的 `Available` / `ListVersions` / `LatestPatch` 与 `TestParityOffline` 的新结果逐项一致（期望值直接由夹具算出，不手抄）；并发 `LatestPatch` 只触发一次列表请求；该架构列表为空的文案与 legacy 一致。
- 验证：`go test -count=1 -run 'TestAdapter' ./internal/provider/foojay/`

## 4. 来源链与 `Resolve`（`adapter.go`，`parity_test.go`）

- [x] `checksumDeps` 与 `resolveChecksum`（§4 的表逐条落成代码）。
- [x] `parity_test.go` 改调 `resolveChecksum`（`checksumDeps` 用夹具），删掉 `parseChecksumFile` / `checksumOf` 里的最小实现；P5 的数字不变（相等 476、内联 149、旁路 327）。
- [x] `Resolve`：纯大版本号、精确名字（零条 / 一条 / 多条候选带详情选择）；Asset 组装（§5）；`MirrorURL` 与 `mirror = "none"`；`Size` 归一。来源链全部落空且 profile 容忍时 `Checksum` 留空返回，适配器不打印。
- [x] `internal/jdk`（本任务对它的唯一改动）：`Checksum` 为空时把「校验 … 通过」换成一行「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」；表测放进 `internal/jdk`（有校验和时输出逐字不变）。
- [x] 表测：三条路径；zulu 同名多包选中的包与离线对拍一致；四种来源的命中与未命中（索引来源经 `fetchCorrettoIndex` / `fetchKonaIndex` 喂从 legacy 测试里搬来的小样本；`format` 非法这类不带类别标记的错误同样立即报错；corretto 索引的坏条目——`Lookup` 报 `ErrBadSource`——同样立即报错，只拒这一个版本）；P1 三类错误各自的去向；corretto 历史版本与 zulu 的 17 个老版本走警告并继续；`MirrorURL` 与 M0 标准答案里的 `mirror_url` 逐字相等。
- 验证：`go test -count=1 ./internal/provider/foojay/`、`go test -race -count=1 ./internal/provider/foojay/`

## 5. EA（`adapter.go`）

- [x] `gaMajors` 注入；`Available` 用 `eaProbeMajors` 探测；按大版本记忆 EA 列表；没注入 `gaMajors` 时报清晰的编程错误。
- [x] 表测：夹具 v28 有包、v29 为空 → 只回 28；`temurin-ea` 的 `LatestPatch(28)` 等于夹具里的最新构建。
- 验证：`go test -count=1 -run 'TestAdapterEA' ./internal/provider/foojay/`

## 5b. 第 1–5 步之后的补充（实施后决定，2026-12-05，见 `design.md` §13.4）

- [x] `resolveChecksum`：来源链里有一节「取不到」时不适用 `TolerateMissingChecksum`，报错并列出取不到的来源。
- [x] `Resolve` 的宽松匹配：profile 可选声明别名（temurin 的 `jdk-` 前缀）与短形前缀（semeru 的 `_openj9-…`），精确匹配落空后走它；唯一命中才接受，多个命中报错并列出候选。表测覆盖命中、多命中、不命中。（落地为 `Loose *looseSpec{AliasPrefix, ShortTail}`；temurin-ea 也声明了 `jdk-` 别名，见 `design.md` §13.5。）
- [x] `internal/jdk` 的无校验和提示按实际情况写括号里的内容（走了尺寸闸门 / 没走）。
- 验证：`go test -count=1 ./internal/provider/foojay/ ./internal/jdk/`

## 6. live 对拍（`parity_live_test.go`，build tag `parity`）

- [x] lists 档：`JVM_PARITY=live`。先只跑 `JVM_PARITY_DISTROS=temurin,microsoft,zulu,liberica,graalvm,corretto`（不占 GitHub 额度），再跑三家 GitHub 发行版。
- [x] resolve 档：`JVM_PARITY=live-resolve`，并发 4 路，出现 429 退避并记录。
- [x] 没有校验和的包逐个对直链发 HEAD，核对实际字节数与 `Asset.Size`（约 177 个，直连厂商 CDN）；对不上的逐条列进报告，有则停下交用户决定处理办法。
- [x] 两档的报告导出到 `research/live-parity-report.md`（由主会话联网跑，子代理只写文件并保证 `go vet -tags parity` 通过）；别名比较：两边各按宽松写法再调一次 `Resolve`（temurin 的 `jdk-` 前缀、semeru 的短形），legacy 能解析而新适配器解析不了算违规；逐条差异归因，手写部分放 `research/live-parity-report-manual.md`。归因不了的先重跑一次，仍有就是规则或适配器的缺陷，回到第 1–5 步修。 实跑结论在 `research/live-parity-report.md`；首次真跑对 `parity_live_test.go` 修了四处（都在测试文件，适配器未动），见 `research/live-parity-report-manual.md` §1。
- [x] 跑完把默认测试再跑一遍，确认 live 对拍没有留下任何副作用（不写注册表、不碰 PATH、不往 `testdata/` 写文件）。
- ★ **停下，把 live 对拍报告交给用户看。** 用户认可之后才创建 M2 的任务。
- 验证：`go vet -tags parity ./internal/provider/foojay/`

## 7. 错误文案复核

- [x] 对照 `design.md` §8 的五种场景，用假 `RoundTripper` 制造故障逐个看输出（断网、503、`/ids` 400、来源异常、找不到版本、架构无包）。文案用中文、不用 emoji、带可操作的下一步。 做法见 `research/live-parity-report-manual.md` §4。

## 8. 文档

- [x] `AGENTS.md` 的 foojay 条目：改成「客户端与适配器已实现、未注册」，补 `client.go` / `adapter.go` 两句职责与「`cmd` 仍只用 legacy」的现状；改之前重读最新内容，只动这一条。
- [x] `.trellis/spec/backend/version-parsing.md` 的 profile 契约补三条运行时约定：来源链三类错误的去向、同名多包必须带详情选、该架构列表为空的文案。（另按派发补了 `Resolve` 的宽松写法一节。）
- [x] `design.md` 末尾回写「实施偏差」。（§13.5。）

## 9. 全量核对

- [x] `trellis-check` 全范围复核（重点：规则层三个文件仍然不联网；`go list -deps .` 不含 foojay 与 checksum；离线对拍的数字与 M0 一致；live 对拍的每一处允许差异都对得上 M0 的归因）。 **2026-12-05 用户同意改为命令核对、不派复核代理**（做法与结果见 `research/live-parity-report-manual.md` §4）。
- [x] `prd.md` 的 AC1–AC9 逐条写验收记录。

## 验证命令汇总

| 目的 | 命令 |
| --- | --- |
| 客户端 / 适配器 / 规则层 | `go test -count=1 ./internal/provider/foojay/` |
| 离线对拍仍零违规 | `go test -count=1 -run TestParityOffline ./internal/provider/foojay/` |
| 带 tag 的文件能编译 | `go vet -tags parity ./internal/provider/foojay/` |
| 二进制未被污染 | `go build ./...`；`go list -deps . \| grep -c -e foojay -e internal/checksum` 为 0 |
| 全量 | `make fmt`、`make vet`、`make test`、`make test-race` |
| live 对拍（手动，联网） | `JVM_PARITY=live go test -tags parity -run TestParityLive -count=1 -timeout 40m -v ./internal/provider/foojay/`；resolve 档换成 `JVM_PARITY=live-resolve` |

## 顺序与并行

- 第 1 步 → 第 2 步 → 第 3 步 → 第 4 步 → 第 5 步串行（后一步用前一步的产物）。第 7、8 步可以和第 6 步的等待窗口并行。
- 第 6 步受 GitHub 额度约束（每 IP 每小时 60 次），窗口之间做第 7、8 步。
- 本任务开工时 P1、P2 已经做完，不再有并行改同一批文件的两条线；提交时 `git add` 本任务的文件即可。

## 风险文件与回滚点

| 位置 | 风险 | 回滚 |
| --- | --- | --- |
| `merge.go` 的拆分与 `candidates` | 改动了 M0 已对拍的归并入口 | 对外行为与签名不变，M0 表测是回归网；出问题整体还原该文件 |
| `parity_test.go` 改调 `resolveChecksum` | 离线对拍失去独立的第二份实现 | P5 数字不变是验收条件；两份实现在同一批夹具上必须逐条相等 |
| `parity_live_test.go` | 会发真实网络请求、占用 GitHub 额度 | 必须同时带 tag 与环境变量才执行；只调 provider 方法，不碰注册表与 PATH |
| 新增的三个文件 | 无（`main` 不依赖） | 整文件删除 |
