# M1 基建：disco 客户端、通用适配器与 live 对拍

## Goal

把 M0 的纯规则层接到网络上：实现 foojay Disco API 客户端，以及一个按 profile 参数化的通用适配器（实现 `provider.Provider` 与 `Configurable`），在适配器里对接 P1 的校验和取数与 P2 的 `Asset.Size`；最后用 live 对拍证明「legacy 现网 = 新适配器现网」。

本任务**不注册、不切换**：`main` 仍然只用 legacy，二进制里没有 foojay 的代码。注册、切换、删除 legacy 属于 M2。

## Background

- M0 已归档（`.trellis/tasks/archive/2026-12/12-04-foojay-m0-parity-gate/`）：`internal/provider/foojay` 的规则层（`model.go`、`profiles.go`、`merge.go`）在录制的真实响应上与 legacy 标准答案离线对拍，零违规。M0 给规则层定的约束是「不过网、不注册」；本任务只对新增的两个文件解除「不过网」，规则层本身与「不注册」都不变。
- P1（`internal/checksum`）与 P2（`app.Asset.Size` 与下载后的尺寸核对）和本任务串行：第 3、4 步依赖它们的产出，开工前它们必须已经做完并通过复核。接口以 P1 实际交付的为准，本 PRD 只引用它 PRD 里的建议命名。
- 总体设计在父任务 `design.md`：§4 架构、§5.1 Disco API 用法、§5.4 校验和、§5.5 镜像、§5.6 缓存、§5.7 大版本展示、§5.8 EA、§5.9 配置、§10.3 留给 M1 的约束。接口参数的全表与实测结论在 M0 research §1.5。
- `cmd` 只依赖 `provider.Provider` 的 `Available` / `LatestPatch` / `ListVersions`（经 `provider.Get`），`jdk.InstallVersion` 只调 `Resolve`。`available-cache.json` 按发行版名分键，新适配器沿用同一批发行版名，缓存层不用改。
- 相关的用户决定（父任务 design 附录 B）：D3（无校验和的版本容忍并尽量补）、D8（Corretto 历史版本默认警告并继续）、Q3（zulu 不补 Azul 来源，同样警告并继续）、Q5（版本名只用列表字段）、Q2（关闭镜像的配置值，在本任务落定，见下）。

## Requirements

**R1 Disco 客户端**

- 两个方法：按（发行版、架构、release_status、可选的 version）拉列表；按 id 取 `/ids` 详情。解码复用 M0 的 `decodePackages` / `decodeDetail`。
- `*http.Client` 由调用方传入（默认用 `app.HTTPClient`），便于用 httptest 测。
- 请求地址沿用 M0 的 `listURL`：不带 `javafx_bundled`；EA 带 `version={大版本}`。
- 空结果返回空切片，不是错误。失败一律返回中文错误，带请求地址与 HTTP 状态（或底层错误），让用户看得出是 foojay 不可达还是单个 id 有问题。不做重试与缓存（进程内的列表记忆属于 R2）。

**R2 通用适配器**

- 一个类型，按 profile 参数化，对 10 张 profile 各建一个实例；实现 `provider.Provider`（`Name` / `DisplayName` / `Available` / `LatestPatch` / `Resolve` / `ListVersions`）与 `Configurable`。
- `Configure(arch, mirror)`：arch 经 `app.NormArch` 规范化，非法值警告后回退 x64（与 `Configurable` 的约定一致）；mirror 见 R5。
- 进程内按（发行版、架构、release_status）记住列表：同一条命令里 `available` 先调 `Available` 再并发调每个大版本的 `LatestPatch` / `ListVersions`，只能发一次列表请求（并发的首次调用要合并成一个请求）。
- `Available` / `LatestPatch` / `ListVersions` 全部由 M0 的 `majors` / `latest` / `versions` 从列表归并而来，不调 `/ids`。
- `Resolve(spec)`：
  - 输入是纯大版本号 → 该大版本最新（与 legacy 相同的语义）；
  - 精确匹配列表里的版本名；同名多包时把每个同名条目的 `/ids` 都取回来再按 M0 的 `preferEntry` 选（没有详情时会退到文件名自然序，可能选到没有校验和的那个）；
  - 精确匹配落空后，按 profile 声明的宽松写法再试一次，与 legacy 接受过的输入形态一致：temurin 的 `jdk-<版本名>` 等价于 `<版本名>`；semeru 省略 `_openj9-…` 尾巴的短形（`21.0.5+11`）按前缀匹配，组内唯一命中才接受，多个命中报错并列出候选。装出来的目录名始终是规则层的名字。（实施后补，2026-12-05：按字面实现会丢掉这两种输入，用户的 `.jvmrc` 可能写着它们。）
  - 找不到时报中文错误，带该大版本最新的安装提示（`jvm install <distro>@<大版本>`），风格与 legacy 一致。
- `app.Asset` 的填法：`ZipURL` = 详情里的直链；`MirrorURL` 见 R5；`ReleaseName` = 规则层的名字；`Semver` = `java_version`（只用于展示）；`Major`、`Distro` 照填；`Checksum` / `ChecksumAlgo` 见 R3；`Size` 见 R4。
- 该架构下列表为空时：报「{发行版} 暂未提供 Windows {arch} 构建，可改用 temurin 或 microsoft」，与现在的文案一致（`available` 与 `install` 都走这条，不悄悄变成空表）。

**R3 校验和来源链（对接 P1）与无校验和的策略**

- 按 profile 的 `Checksum` 声明逐节取，取到第一个就停。四种来源分别调 P1：`inline` 读详情里的 `checksum`；`uri` 用 `checksum.Fetch` 取 `checksum_uri`；`sidecar` 用 `checksum.Fetch` 取直链加后缀；`index` 用 P1 的两个索引（kona 按去掉 `.bN` 的版本加文件名查，corretto 按架构与大版本查并核对资源文件名）。
- P1 的三类错误对应三种处理：「未命中」→ 试下一节；「来源取不到」（网络、非 2xx）→ 试下一节；「来源异常」（超上限、解析不了）→ 立即报错，不降级（旁路文件内容不对说明上游或地址有问题，不能当成没有校验和）。
- 全部落空时：profile 声明了 `TolerateMissingChecksum`（corretto、zulu）→ `Checksum` 留空照常返回，适配器自己不打印任何东西；其余发行版 → 报错中止。**只要有一节是「取不到」，就不适用「警告并继续」**，一律报错并列出取不到的来源——容忍只针对「每一节都明确未命中」（索引里确实没有）。（实施后修订，2026-12-05：否则 corretto 的官方索引暂时不可达时，连最新 patch 也会被降级成无校验安装，而 legacy 在这里是报错的；D8 的范围也只到「索引里确实没有」。）
- 无校验和的提示由 `internal/jdk` 在校验那一步打印：`Checksum` 为空时，把现在误导性的「校验 SHA256... 通过」（实际什么都没比对）换成一行「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」；`Size` 未知、没有走尺寸闸门时括号里写作「只核对了 zip 结构」。有校验和时输出不变。（**评审后的小修订，2026-12-05**：原定由适配器在 `Resolve` 时打到 stderr；P2 复核时发现 jdk 这行误导性输出无论如何要处理，两处都改不如放在一处。用户未提异议则按此执行。）
- 来源链的求值写成非测试代码里的一个函数，取数函数作为参数注入。M0 的离线对拍改为调它（替掉 `parity_test.go` 里那份最小实现），这样离线对拍、live 对拍、运行时用的是同一份逻辑。

**R4 `Asset.Size`（对接 P2）**

- 取 foojay 列表项的 `size`；`-1` 或缺失归一为 0（未知，jdk 不核对）。

**R5 镜像与 Q2**

- 只有 temurin 有镜像：`{mirror}/{大版本}/jdk/{arch}/windows/{filename}`，`filename` 取 foojay 的 `filename` 字段。与 legacy 的 `MirrorDownloadURL` 逐字一致（live 对拍要比）。temurin-ea 不走镜像。
- **Q2 在此落定**：`mirror = "none"`（或 `JVM_MIRROR=none`）表示不走镜像、直连官方，`MirrorURL` 留空；其余值照旧当镜像根地址。

**R6 EA（temurin-ea）**

- 展示的大版本 = 对「GA 最大大版本 +1、+2」各请求一次 `release_status=ea&version={大版本}` 里有包的那些。GA 最大大版本取自 temurin 适配器的 `Available()`（EA 适配器持有一个取 GA 大版本的函数，M2 注册时把 temurin 的传进去）。
- `LatestPatch` / `ListVersions` / `Resolve` 用该大版本的 EA 列表，不发带 `version` 的全量 EA 请求（有一千多条）。

**R7 失败要看得见**

- foojay 不可达、`/ids` 失败、校验和来源异常、找不到版本、该架构无包，五种情况各有明确的中文错误。列表拉不到时 `Available()` 直接报错（`cmd` 已经会以非零退出码打印），不再出现「整表 N/A 但退出码是 0」的静默失败。
- 不改 `cmd`。

**R8 live 对拍（build tag `parity`，环境变量 `JVM_PARITY=live`）**

- legacy 与新适配器在同一个进程里背靠背跑，逐项比较，口径沿用 M0 的 P1–P6，分两档：
  - **lists 档**（默认）：每个（架构、发行版）比 `Available` 的大版本与 LTS 标记、每个大版本的 `ListVersions` 名字集合、`LatestPatch` 的名字。新适配器侧每个发行版只发 1–3 个列表请求，几分钟跑完。
  - **resolve 档**（`JVM_PARITY=live-resolve`）：对两边版本列表的并集里每个名字各调一次 `Resolve`，比文件名（microsoft 按 aka.ms 标签归一）、校验和与算法、镜像直链。没有校验和的包（corretto 历史版本、zulu 老版本）再对直链发一次 HEAD，核对实际字节数与 `Asset.Size`——对不上的版本切换后会被尺寸闸门拦住、装不上，必须在 M2 之前发现。两边各按 legacy 接受过的宽松写法再调一次 `Resolve`（temurin 的 `jdk-` 前缀、semeru 的短形），legacy 能解析而新适配器解析不了算违规。
- 允许的差异只有 M0 已归因的那几类（各大版本最新的白名单、zulu 重建包的白名单、Q5 的改名与合并、legacy 列表被上游截断导致的多出来的名字、legacy 解析不了而新结果能解析的历史版本）；其余一律算违规。
- 报告可导出到本任务的 `research/live-parity-report.md`。默认 `go test ./...` 与 CI 都不执行。

**R9 文档**

- `AGENTS.md` 的 foojay 条目改成本任务之后的实际状态（客户端与适配器已存在、未注册）；`.trellis/spec/backend/version-parsing.md` 的 profile 契约补上运行时行为（来源链求值、同名多包、空列表）。README 与 CHANGELOG 属于 M3。

## 约束

- 不调 `provider.Register`、没有 `init()`：`go list -deps .` 的结果里既不能有 `jvm/internal/provider/foojay`，也不能有 `jvm/internal/checksum`。注册与删除 legacy 同属 M2。
- 不改 `cmd`、不改任何 legacy provider 的行为。`internal/jdk` 只改校验那一步的输出文案（R3 的那一行），其余是 P2 的产出，原样使用；`internal/app/asset.go` 不动。
- 规则层三个文件（`model.go`、`profiles.go`、`merge.go`）仍然不联网、不导入 `internal/provider`；网络代码只出现在新增的 `client.go`，对 `internal/provider` 与 `internal/checksum` 的导入只出现在新增的 `adapter.go`。
- 默认的 `go test ./...` 不联网；live 对拍必须同时带 build tag 与环境变量才执行。
- 不引入新依赖；注释与文案用中文；新增的公共类型、函数有文档注释；错误用 `fmt.Errorf("...: %w", err)` 包裹。
- 改 `AGENTS.md` 前重新读最新内容，只改自己的条目。
- 开工前置：P1、P2 已完成并通过复核。

## Acceptance Criteria

- [x] AC1（R1）客户端有用 httptest 回放夹具的表测：请求地址逐项正确（含 EA 的 `version`）、解码、空结果、404 / 500 / 畸形 JSON / `/ids` 返回 400 各有断言，错误信息带地址与状态。
- [x] AC2（R2）适配器的 `Available` / `ListVersions` / `LatestPatch` 在 20 个（架构、发行版）组合上的输出，与 M0 离线对拍里「新结果」一侧逐项一致（断言直接复用夹具算出的期望值）；并发的 `LatestPatch` 只触发一次列表请求（httptest 计数）。
- [x] AC3（R2）`Resolve` 的三条路径各有表测：纯大版本号取最新；zulu 同名多包带详情时选中的包与 M0 离线对拍一致；找不到时的错误带安装提示。temurin 的 `jdk-<版本名>` 与 semeru 的短形各有表测（唯一命中、多个命中报错、不命中回安装提示）。该架构列表为空时的文案与 legacy 一致。
- [x] AC4（R3）四种来源各有命中与未命中的用例；P1 的三类错误分别导向「试下一节」「落空后按 profile 处理」「立即报错」；corretto 历史版本与 zulu 的 17 个老版本走警告并继续，适配器不打印；有一节来源「取不到」时不适用容忍、报错；`internal/jdk` 在 `Checksum` 为空时输出那一行提示、不再输出「校验 … 通过」。M0 的离线对拍改调同一个来源链函数后仍然零违规。
- [x] AC5（R4、R5）`Asset.Size` 取自列表项（`-1` 归一为 0）；temurin 的 `MirrorURL` 与 M0 标准答案里记录的 `mirror_url` 逐字相等；`mirror = "none"` 时 `MirrorURL` 为空；非 temurin 发行版恒为空。
- [x] AC6（R6）EA 探测有用夹具的表测（28 有包、29 为空）；`temurin-ea` 的 `Available` 只回有包的大版本。
- [x] AC7（R8）live 对拍两档都跑过，报告在 `research/live-parity-report.md`；违规为 0，每一处允许的差异都能对上 M0 已归因的类别。没有校验和的包的 `Size` 与实际字节数逐个核对过；对不上的（如有）已交用户决定处理办法。
- [x] AC8 `make fmt`、`make vet`、`make test`、`make test-race`、`go vet -tags parity ./internal/provider/foojay/`、`go build ./...` 通过；`go list -deps .` 不含 foojay 与 checksum。
- [x] AC9（R9）`AGENTS.md` 与 backend spec 已同步。

## Out of Scope

- 注册进全局注册表、`main.go` 改为空白导入 foojay、删除 9 个 legacy 包与 M0 的现网采集 harness：M2（同一个提交里完成）。
- 镜像探测的「HEAD 加校验」与老写法已装目录的迁移：M2。
- 过期缓存降级、CI 金丝雀：P3 与可选项。
- README、CHANGELOG、AGENTS.md 的全面同步（安全模型、网络端点清单）：M3。

## Notes

- 提请评审时确认的三处（用户已于 2026-12-05 选「按默认做法」）：
  1. **Q2**：`mirror = "none"` 在本任务落地（适配器识别这个值），文档与 CHANGELOG 在 M3。
  2. **无校验和的提示打在哪**：评审时的默认做法是适配器在 `Resolve` 时打到 stderr。随后做了小修订（见 R3）：改由 `internal/jdk` 在校验那一步打印，替换掉误导性的「校验 … 通过」——P2 的实现子代理指出这一行在无校验和时会原样打印，等于谎报校验通过，无论如何要处理；放在一处比两处简单。适配器因此没有输出副作用。
  3. **live 对拍的 resolve 档很重**：两边版本名的并集约 1850 个，每个一次 `/ids` 加取校验和，8 路并发约 10–15 分钟，legacy 一侧还要占 GitHub 未认证额度（每 IP 每小时 60 次）。所以拆成两档，lists 档每次验证都跑，resolve 档在 M2 之前跑一次。
- 文件命名：父任务 design §4 把适配器写在 `provider.go`，本任务改叫 `adapter.go`，免得和 `internal/provider` 包混在一起。
- 粗估 2–3 天（父任务 design §7）。第 6 步的 live 对拍结果需要用户过目，之后才创建 M2。

## 验收记录（2026-12-05）

- AC1–AC6、AC8：子代理两轮实现（第 1–5 步；5b、live 对拍的测试文件与第 8 步文档），主会话用命令独立验证：`gofmt -l .` 为空、`go vet ./...`、`go vet -tags parity ./internal/provider/foojay/`、`go test -count=1 ./...`、`go test -race`（foojay / jdk / checksum）、`go build ./...`、`go list -deps .` 不含 foojay 与 internal/checksum（0）。离线对拍改调同一个来源链函数后数字不变（相等 476、内联 149、旁路 327）。
- AC7：主会话联网实跑两档，10 张 profile × 2 个架构违规 0、未完成 0；175 个没有校验和的包（corretto 162、zulu 13）尺寸与直链逐个一致，没有要交用户决定的情况。结论与归因见 `research/live-parity-report.md`，过程里对测试文件的四处修正见 `research/live-parity-report-manual.md`。首次真跑暴露的都是测试文件自身的缺陷，适配器与规则层没有因此改动。
- AC9：`AGENTS.md` 的 foojay 条目与 `.trellis/spec/backend/version-parsing.md` 由第二轮实现同步；主会话在 `AGENTS.md` 的夹具与对拍一段补了 live 对拍的命令与额度注意事项。
- 按用户 2026-12-05 的决定，本任务不派复核代理（第 9 步改为命令核对）。
