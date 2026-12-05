# 执行计划：M0 对拍门禁

前置：任务评审通过、`task.py start` 之后才进入实现（本文件不构成开工许可）。规则以 `prd.md` 与 `design.md` 为准，事实以 `research/baseline-2026-12-04.md` 为准。

## 顺序与并行

先列不能变的先后，再列可以同时做的事。

**先后约束**

| 约束 | 原因 |
| --- | --- |
| 第 0 步跑完之前不能再 `make build` | 基线必须来自修复前的二进制。改源码、跑 `go test` 都不影响已构建的 `dist/amd64/jvm.exe` |
| 第 1 步先于第 7、9 步 | 归并与对拍用 `app.CompareVersions` 排序 |
| 第 3 步先于第 4 步 | 采集 harness 用 `decodePackages` 解码并计数 |
| 第 4 步先于第 5 步的 `TestClassifyFixtures` 与第 7 步的 `TestMergeFixtures` | 这两个测试读列表夹具 |
| 第 5–7 步先于第 8 步 | `ids` 阶段要用规则层算"各家大版本最新"；`oracle` 阶段的回环范围要用规则层算出新列表里多出的名字 |
| 第 1 步先于第 8 步的 `oracle` 阶段 | 标准答案要与 M1 live 对拍时树内的 legacy 用同一个比较器 |
| 第 5–8 步先于第 9 步，全部先于第 10、12 步 | 数据齐了才能对拍，全部落定才能复核基线 |

**GitHub 额度是唯一的硬等待**。未认证限额每 IP 每小时 60 次（research §7），M0 有三次采集要花它：第 0 步约 20 次，第 8 步的 dragonwell、kona、semeru 约 30–40 次，第 10 步约 20 次。第 0 步单独占一个小时的窗口；第 8 步与第 10 步尽量分开，确要合并先查 `curl -s https://api.github.com/rate_limit` 的剩余额度再定。foojay 的列表与 `/ids` 没有已知的限额。

**可以同时做的**

| 同时进行的两件事 | 为什么不冲突 |
| --- | --- |
| 第 0 步的基线采集（后台）与第 1、2 步写代码和文档 | 前者只跑已构建的二进制，后者只改源码和文档 |
| 第 5–6 步（`profiles.go`、`profiles_test.go`）与第 7 步（`merge.go`、`merge_test.go`） | 文件不重叠。前提是先落定 `profile` 结构、`entry` 与 `indexEntries` / `majors` / `latest` / `versions` 的签名（design §5.2、§5.3）；`merge_test.go` 用手写的 `Package` 切片加测试内的桩 profile，不依赖真实 profile |
| 第 8 步的采集（后台）与第 9 步写 `parity_test.go` | 对拍测试按 design §4.2 的标准答案结构、§6 的规则先写好，数据到了就跑 |
| M0 与并行的 P1、P2 | 见父任务 `prd.md` 的"执行顺序与并行" |

两条线同时改代码时的约定：提交只 `git add` 本任务的文件；每条线收尾时各跑一次全量 `make test`。

列表夹具在第 4 步采得早，标准答案在第 8 步采得晚。中间上游如果发了版（EA 线最活跃，两周一版），第 9 步会出现"新的一边更新"的差异，按 design §10 重采列表。

## 0. 开工前：存档基线（一次性）

第 10 步要用它证明"除修复外行为不变"。先 aarch64 后 x64，因为切换架构会让 `~/.jvm/available-cache.json` 整体失效，最后留在 x64 状态。采集只跑已构建的二进制，可以放后台，同时开始第 1 步；跑完之前不要再 `make build`。

```bash
make build
OUT=.trellis/tasks/12-04-foojay-m0-parity-gate/artifacts/baseline-before
mkdir -p "$OUT"
# GitHub 系三家约需 20 次未认证额度，不够就等额度重置再采这三家
curl -s https://api.github.com/rate_limit | grep -A3 '"core"'
for arch in aarch64 x64; do
  for d in temurin temurin-ea corretto microsoft zulu liberica graalvm dragonwell kona semeru; do
    JVM_NO_BOOTSTRAP=1 JVM_ARCH=$arch dist/amd64/jvm.exe available "$d" --refresh > "$OUT/$arch-$d.txt" 2>&1
  done
done
```

存完检查 dragonwell、kona、semeru 三份里没有 N/A 行；有就等额度重置后重采那三份。

## 1. 代码：`CompareVersions` 修复

`internal/app/app.go`：

- 新增 `splitVersion(s string) (core []int, build int, rest []int)`：以第一个 `+` 为界，`+` 前用 `versionSegments` 切段，`+` 后的第一段是 build（缺省 0），其余是余段。
- 新增 `compareSegments(pa, pb []int) int`：把现有 `CompareVersions` 里的补零循环抽出来。
- `CompareVersions` 改为 design §2.1 的三段式比较，重写文档注释（去掉"junction 另有 semverLess、故保留独立实现"那段）。

`internal/app/app_test.go` 的 `TestCompareVersions` 新增：

- `21.0.13+9` < `21.0.13.1+2`，`21.0.13.1+2` > `21.0.13+9`；
- `21+35` < `21.0.1+12`，`17+35` < `17.0.0.1`；
- `25.0.4+1` < `25.0.4.1`，`25.0.5` < `25.0.5.0.3` < `25.0.5.1`；
- `jdk8u514-b01` < `jdk8u515-b08`，`8u504+1` > `8u504`；
- `21.0.5+11_openj9-0.48.0` < `21.0.5+11_openj9-0.48.1`（余段决胜），`= 21.0.5+11`（余段补零）；
- `28+26-ea-beta` > `28+9-ea-beta`；
- 既有 13 条用例原样保留。

`internal/junction/junction.go`：

- `semverLess` 改为 `app.CompareVersions(stripPrefix(a), stripPrefix(b)) < 0`，更新注释。
- 删除 `versionParts`；先 `grep -rn "versionParts\|intSliceEqual" internal/` 确认没有别的使用者。

`internal/junction/junction_test.go`：

- 删除 `TestVersionParts` 与 `intSliceEqual`。
- `TestSemverLess` 新增：`temurin-21.0.13+9` < `temurin-21.0.13.1+2`，`temurin-jdk8u514-b01` < `temurin-jdk8u515-b08`，`temurin-ea-28+9-ea-beta` < `temurin-ea-28+26-ea-beta`；既有用例结果不变。

验证：`go test ./internal/app/ ./internal/junction/`。

## 2. 文档：随修复一起走的三处

- `CHANGELOG.md` 的 `## [Unreleased]` 下新增 `### 修复`：

  > - 修复版本比较把 `+build` 与版本段混比的问题：装着三段式补丁版本（如 Temurin 的 `21.0.13+9`、`17.0.21+9`）时，`jvm outdated` 把之后的四段式补丁（`21.0.13.1+2`）误判为更旧，报"均为最新 patch"，`jvm update` 也因此不升级；`jvm use <大版本>` 在同组并存这两个版本时会选到旧的那个。现改为先比版本段、再比 build 号。

  最后半句要在第 1 步的 `semverLess` 用例通过之后再写，它此前只是读代码的推断。
- `.trellis/spec/backend/version-parsing.md` 新增 "Comparison contract" 一节（英文，与该文件一致）：`CompareVersions` 的三段式规则、唯一比较器、特例归一化放 profile 的 `OrderKey`、与 `junction.semverLess` 的委托关系。
- `AGENTS.md`：`internal/app/` 条目里 `CompareVersions` 的描述、`internal/junction/` 条目补一句委托关系。

## 3. 代码：`foojay` 包骨架

- `internal/provider/foojay/model.go`：`Package`、`Detail`、`decodePackages`、`decodeDetail`，字段见 design §5.1。
- `model_test.go`：用内联的 JSON 样本覆盖——正常列表、`{"result": [], "message": "No package(s) found"}`、`/ids` 的单元素数组、`id` 是字符串、`checksum` 为空而 `checksum_type` 非空、`result` 不是恰好一个元素时报错。
- 确认包内没有 `init()`、没有 `provider.Register`、没有网络代码；`go build ./...` 通过且 `main` 不导入它。

## 4. 采集 harness（一）：列表夹具

- `fixtures_test.go`：`loadFixture(t, name) []byte`（gunzip）、`loadManifest(t)`、`fixturePath(...)`。
- `capture_test.go`（`//go:build parity`，`package foojay`）：空白导入 9 个 legacy 包；`TestParityCapture` 按 `JVM_PARITY` 分阶段；本步只实现 `lists` 阶段——18 份 GA 列表与 EA 的 v28、v29，写文件与 manifest。
- 运行 `JVM_PARITY=lists go test -tags parity -run TestParityCapture -count=1 -timeout 30m -v ./internal/provider/foojay/`。
- 核对 manifest 的条数与 research §4 的"总数"列一致（如 temurin 131、zulu 421、corretto 188）；不一致就更新 research，以 harness 为准。

## 5. 代码：profile 的归类

- `profiles.go`：`profile` 结构、`Accept`、`reasonUnknown`、校验和来源与镜像规则的声明类型；10 张 profile 先只填 `Classify` 与 `Rejects`，`ReleaseName` 与 `OrderKey` 暂时返回原样（下一步替换）。
- `profiles_test.go` 的 `TestClassifyFixtures`：逐条过 18 份 GA 列表与 EA 列表，断言每条要么接受、要么落入该 profile 的 `Rejects`；`t.Logf` 输出每个发行版"接受数 / 各原因计数"。
- 重点：corretto 的 13 条别名必须落入 `alias` 原因；graalvm 的 6 条创新线落入 `innovation`；semeru 的 `-m2` 落入 `milestone`。
- 把测试打印的计数与 research §4 对照，写回 research。

## 6. 代码：profile 的命名与排序键

- 逐张 profile 实现 `ReleaseName` 与 `OrderKey`（design §5.2、父任务 design §5.2 的表）。dragonwell 的 `ReleaseName` 需要 `Detail`，从 `DirectDownloadURI` 里取 tag。（2026-12-05 修订：`ReleaseName` 只收 `Package`，名字一律由列表项推出、不取 tag，见 design §11.8）
- `profiles_test.go` 的 `TestReleaseNameTraps`：research §6 的 13 条陷阱逐条落成表测用例，输入用真实的文件名样本；推不出名字的输入断言返回错误且错误信息带文件名。
- `TestOrderKey`：microsoft `17.35.1`、semeru 旧式 8 线、其余原样。
- 证据步骤：kona `17.0.4`、`11.0.16` 同名多包的选取规则，等第 8 步采到 legacy 的 `Resolve` 结果再定型（design §5.3）。（2026-12-05 定型：`.b1` 不进名字、其余 build 保留，不再同名，见 design §11.8）

## 7. 代码：归并

- `merge.go`：`entry`、`indexEntries`、`majors`、`latest`、`versions`（design §5.3）。
- `merge_test.go`：用小型的手写 `Package` 切片覆盖——排序（`21+35` 垫底、四段式居中）、文件名去重、同名多包取文件名字典序最大者、大版本交叉校验报错、dragonwell 缺详情报错（2026-12-05 改为：文件名里没有版本号的条目在归类时被拒掉，同一个文件的两个 tag 合成一条）、LTS 取最新条目。
- 再用夹具跑一遍：`TestMergeFixtures` 断言每个发行版的大版本集合与 research §4 一致。

## 8. 采集 harness（二）：`/ids` 夹具与 legacy 标准答案

- `capture_test.go` 补 `ids` 阶段：全部合规的 dragonwell 包加各家大版本最新，写 `ids-<arch>.jsonl.gz`。
- `capture_test.go` 补 `oracle` 阶段（design §7.2）：`ConfigureAll` → `Available` → 每个大版本的 `LatestPatch`、`ListVersions`、`Resolve(<纯大版本>)` → 回环 → 同名多包回环 → 完整才落盘。
- 执行顺序：

  ```bash
  curl -s https://api.github.com/rate_limit | grep -A3 '"core"'     # 先看额度
  JVM_PARITY=ids   go test -tags parity -run TestParityCapture -count=1 -timeout 30m -v ./internal/provider/foojay/
  JVM_PARITY=oracle JVM_PARITY_DISTROS=temurin,temurin-ea,corretto,microsoft,zulu,liberica,graalvm \
                   go test -tags parity -run TestParityCapture -count=1 -timeout 40m -v ./internal/provider/foojay/
  JVM_PARITY=oracle JVM_PARITY_DISTROS=dragonwell,kona,semeru \
                   go test -tags parity -run TestParityCapture -count=1 -timeout 40m -v ./internal/provider/foojay/
  ```

- aarch64 那一轮（`JVM_PARITY_ARCH=aarch64`）只有 temurin、microsoft、zulu、liberica 真有数据，其余五家记录守卫错误。
- 未完成的发行版按提示用 `JVM_PARITY_DISTROS` 补采，直到 20 份标准答案齐全。
- 同名多包：对照采到的 legacy `Resolve` 结果，按 design §5.3 定型规则，补进第 7 步的表测。

## 9. 离线对拍与报告

- `parity_test.go` 的 `TestParityOffline`：装载夹具与标准答案，按 design §6 执行 P1–P6，白名单带证据注释；输出每个（架构, 发行版）的对照表。
- `go test -run TestParityOffline -count=1 -v ./internal/provider/foojay/ > /tmp/parity.txt`。出现差异先归因：规则错就改规则；legacy 缺陷就补证据后进白名单；两边时间不一致就重采。不允许为了变绿直接放行。
- 报告写到 `.trellis/tasks/12-04-foojay-m0-parity-gate/research/parity-report.md`：采集时间、每个发行版的大版本集合变化、各大版本最新的对照、版本名的增减、被拒条目按原因的计数、白名单、未决项。
- 人工核对 legacy 没覆盖的 7 条线的最新版本（PRD AC7）：zulu 8 / 27、semeru 27、liberica 8 / 26 / 27、graalvm 17，对厂商官方来源各查一次，结果记入报告。

## 10. 验证"行为不变"

```bash
make build
OUT=.trellis/tasks/12-04-foojay-m0-parity-gate/artifacts
mkdir -p "$OUT/baseline-after"
for arch in aarch64 x64; do
  for d in temurin temurin-ea corretto microsoft zulu liberica graalvm dragonwell kona semeru; do
    JVM_NO_BOOTSTRAP=1 JVM_ARCH=$arch dist/amd64/jvm.exe available "$d" --refresh > "$OUT/baseline-after/$arch-$d.txt" 2>&1
  done
done
diff -r "$OUT/baseline-before" "$OUT/baseline-after"
```

`diff` 必须为空。采之前同样先看 GitHub 额度。不为空时先查 dragonwell、liberica、kona、semeru 四家的行：它们的适配器内部用 `CompareVersions` 排序（design §2.3），是修复可能传导到 `available` 输出的唯一途径；这四家之外或无法用修复解释的差异，一律按缺陷处理。

## 11. 收尾文档

- `AGENTS.md`：Known gotchas 增补——`internal/provider/foojay/testdata/` 是录制的真实响应与 legacy 标准答案、重录的命令、带 `parity` tag 的采集测试不会在 CI 执行；架构一节给 `internal/provider/foojay/` 一条 M0 状态的描述（规则层，未接入）。
- research 与 design 里的估算数字，按实测结果回填。

## 12. 质量检查

```bash
make fmt
make vet
make test
make test-race
go vet -tags parity ./internal/provider/foojay/
go build ./...
```

带 tag 的文件默认不被 `make vet` 覆盖，所以单列一条。再跑一遍 `trellis-check` 做全量核对。

## 13. Phase 3

- 规范沉淀（3.3）：第 2 步已写的比较契约之外，评估是否要把"夹具里每个条目必须可归类"这条约定写进 spec。
- 提交（3.4），三步，按 design §9：
  1. `fix(app): 版本比较把 +build 与版本段分开比较`（第 1、2 步）
  2. `test(provider): 录制 foojay 夹具与 legacy 标准答案`（第 3 步的模型、第 4 步、第 8 步的夹具与标准答案、采集 harness）
  3. `feat(provider): foojay profile 纯规则层与离线对拍`（第 5–7、9 步，第 11 步的 AGENTS.md）
- 是否推送由用户决定。

## 验证命令汇总

| 目的 | 命令 |
| --- | --- |
| 比较器与 junction | `go test ./internal/app/ ./internal/junction/` |
| 规则层与离线对拍 | `go test ./internal/provider/foojay/` |
| 全量 | `make fmt && make vet && make test && make test-race` |
| 带 tag 的采集文件 | `go vet -tags parity ./internal/provider/foojay/` |
| 二进制未被污染 | `go build ./...`，并确认 `main.go` 没有导入 `foojay` |

## 风险文件与回滚点

| 位置 | 风险 | 回滚 |
| --- | --- | --- |
| `internal/app/app.go` 的 `CompareVersions` | 本任务唯一的用户可见行为变化 | 连同 junction 的委托一起 revert 第 1 个提交 |
| `internal/junction/junction.go` | 删除 `versionParts` 后若还有别的使用者，编译期就会暴露 | 同上 |
| `internal/provider/foojay/testdata/` | 体积、GitHub 限额导致采不全 | 不进二进制；按发行版重采；体积问题按 design §10 处理 |
| 采集 harness | 会发真实网络请求 | 必须同时带 tag 与环境变量才执行；只调 provider 方法，不碰注册表与 PATH |

## `task.py start` 之前的检查

- [x] `prd.md`、`design.md`、`implement.md` 已由用户评审
- [x] `implement.jsonl`、`check.jsonl` 有真实条目
- [x] 用户在规划摘要之后明确批准开工
