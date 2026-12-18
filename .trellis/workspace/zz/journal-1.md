# Journal - zz (Part 1)

> AI development session journal
> Started: 2026-10-31

---

## 2026-11-01: GoReleaser 发版迁移实现 (10-31-goreleaser-migration)

- 父任务 release-automation 子任务 1/3：GoReleaser 混合模式接管发版产线，NSIS 留 Makefile。
- 实现两处相对 design 的偏差（实测驱动）：① `dist: release-dist` 独立输出目录（goreleaser 要求
  before hooks 后其 dist 为空，jvm.nsi 硬编码 dist/ 禁改）；② release.header 文件加载是 Pro 专属，
  body 改 CI 末步 `gh release edit --notes-file`。
- snapshot 矩阵全绿；trellis-check 无 CRITICAL。契约沉淀至 .trellis/spec/backend/release-pipeline.md。
- 坑：snapshot 自举验证裸跑一次会写用户 PATH（D:\code\jvm\dist\amd64），已用 internal/env
  .RemoveFromUserPath 一次性程序清理。后续跑发行风味二进制必须带 JVM_NO_BOOTSTRAP=1。
- 留给真实发版窗口：extra_files 上传、gh release edit、旧版 upgrade / install.ps1 全链路（父任务集成验收）。

## 2026-11-01 (续): CI 演练验证

- release.yml 加 workflow_dispatch 演练模式（snapshot + skip=publish，不建 Release）。
- CI run 41254509869 全绿：五条 before hooks 全跑（VERSION=0.15.0-SNAPSHOT-0a67c23 展开
  正确）、双架构、zip×2 + checksums、notes 覆盖步按条件跳过、gh release list 无新增。
- 剩余未验证项收窄为 publish 阶段专属行为：extra_files 上传、gh release edit 真实 tag、
  旧版 upgrade / install.ps1 消费链（父任务集成验收）。

## 2026-11-01 (续2): v0.16.0 首次真实发版 + 集成验收

- goreleaser-action v6 → v7（演练 run 41255176801 绿，Node20 弃用警告消失）。
- CHANGELOG 落段 → tag v0.16.0 → 新管线首次真实发版 run 41255649049 全绿
  （extra_files 上传 + gh release edit 两个 publish 阶段首验通过）。
- 验收通过：6 资产齐 + body 来自 CHANGELOG 段 + checksums 两行格式 + install.ps1
  隔离目录安装（SHA256 校验链路，注册表 InstallDir 用后已还原）。
- 唯一未闭环：旧版 jvm upgrade 自更新——本机 IP 匿名 API 配额被持续耗干（403），
  已挂 35 分钟后一次性重试（automation-5851c30f）。教训：jvm 的 updatecheck 与
  upgrade 都走匿名 API，开发机跑命令多了会把验收窗口挤掉；可考虑 CI runner 验。
- 2a/2b 已补 implement.md + jsonl 上下文，manifest 锚定 v0.16.0。

## 2026-11-01 (续3): 2a/2b 本地实现完成

- 2a winget：多文件 manifest（singleton 装不下双架构，schema maxItems=1）三件套落
  artifacts/winget-pkgs/，winget validate 绿，setup.exe sha256 本地实算（不在 checksums.txt）。
- 2b scoop：artifacts/jvm.json，hash regex $sha256\s+$basename 三重依据（scoop 源码/Extras
  先例/实测脚本），免 bucket 直装 0.16.0 + 卸载实测干净；自举 PATH 死链已清理。
- 均为外部仓库动作待用户批准：winget-pkgs New Package PR、Extras PR、WINGET_TOKEN 创建。
- jvm upgrade 验收移交用户本人。

## 2026-11-01 (续4): 两个外部提交的结局

- winget-pkgs New Package PR 已提: #467355（fork 新建 + 稀疏克隆 + 多文件 manifest，
  中文注释已剥离；CLA 待用户签、CI 安装验证待跑）。
- **Extras 挂起**：Package Request 有 required 知名度门槛（≥100 stars/50 forks），
  本仓库 4 stars 差一个数量级，如实提交必被拒。用户拍板挂起等知名度，不自建 bucket。
  2b 本地产物保留在 artifacts/，重启时从提 PR 步骤开始。
- 教训记入：向第三方仓库提交前先查 PR **和 issue** 模板的 required 门槛，研究阶段
  只看了 PR 面。

- jvm upgrade 自更新验收通过（用户执行 + 主控复核 jvm 0.16.0、无 .bak 残留）。
  子任务 1 全部验收项闭环；父任务集成验收 4/6，余两项锁在外部事件
  （winget PR #467355 合并 + 下次发版、scoop 线挂起）。

## 2026-11-10 fix: 版本号收敛 + outdated 联动 + emoji 清理 (11-10-update-jdk8-fix-and-emoji-cleanup)

用户报三问题: (1) `update temurin@8` 确认后报「无效的版本号: jdk8u512-b09」;
(2) outdated 与 update --all 无联动提示; (3) 装饰性 emoji 冗余。过程中追加第
四项: 版本被运行中 java 进程占用时 uninstall 裸报错、update 善后建议误导。

**关键决策——收敛而非补丁**: 用户明确要求封装好、避免多点维护。盘点出
「从版本串提大版本」12 处、「是否纯大版本号」5 份两种语义的重复实现;
liberica 8 (`8u504+1`, 实测 BellSoft API) 同病且更阴 (isPureMajor「不含点」
把精确版本误判成取最新)。方案: `internal/app/version.go` 三助手
(IsPureMajor / MajorOfVersion / ParseMajorOfVersion) 单一事实源, 全 provider
Resolve 统一二元路由废除格式枚举, junction 内部委托。spec 沉淀见
`.trellis/spec/backend/version-parsing.md` (版本串形态注册表 = app 表测
fixture)。注意 ✓(U+2713)/✗(U+2717)/✅(U+2705) 同处 Dingbats 区段, emoji
清理必须按显式字符集处理。

诊断备忘: `17.0.20+8` 无前缀目录是**永久容忍**态 (MigrateLegacyDirs 把纯
semver 视为已是新规范, 不改 distro 前缀名); 「进程停止后自动改名」说法错误,
裸 jdk-*/jdk8u* 目录才会迁移。Access is denied on extnet.dll = 运行中 JVM
加载的 DLL 不可删 (rename 同样被锁, 暂存改名方案不成立)。

验证: app 表测全形态 fixture; JVM_HOME 隔离实测 install temurin@jdk8u504-b01
→ outdated → update temurin@8 闭环 + liberica@8u504+1 精确装; make
fmt/vet/test 全绿; emoji 复扫仅剩 doctor ✓/✗。提交三笔:
0db701a(fix provider) / ed29464(fix cmd) / 0e54f9b(style)。

遗留: 用户机器 (Administrator) 需 `jvm upgrade` 后自测 temurin@8 升级;
被占用的 17.0.20+8 停进程后 `jvm uninstall temurin-17.0.20+8` 即可。


## Session 1: M0 对拍门禁：foojay 夹具、legacy 标准答案、profile 规则层与离线对拍
<!-- trellis-session: v=2 fp=071b9059da8716b0 -->

**Date**: 2026-12-05
**Task**: M0 对拍门禁：foojay 夹具、legacy 标准答案、profile 规则层与离线对拍
**Branch**: `main`

### Summary

下载源层重构（foojay 单一元数据源）的 M0 完成并归档：CompareVersions 修复、foojay 响应夹具与 legacy 标准答案、10 张 profile 的纯规则层、离线对拍零违规。用户决定 Q3（zulu 不补 Azul 来源）、Q4（temurin 8u302/8u342 取原包）、Q5（版本名只用列表字段，不为取名调 /ids）。

### Main Changes

- fix(app): 版本比较把 +build 与版本段分开比较，junction.semverLess 委托 app.CompareVersions
- internal/provider/foojay：模型、10 张 profile、indexEntries 归并、离线对拍 TestParityOffline（P1–P6，带证据的白名单）、parity 标签的采集 harness
- testdata/disco（24 份 214 KB）与 testdata/oracle（20 份）录制数据，尚未接入 main
- Q5 落地：版本名只由列表项推出，dragonwell 55 个 / kona 3 个改名、semeru 并入 1 个同 zip 别名，对拍对它们按文件一一对应
- Disco API 参数全量对照（/parameters + OpenAPI，含 v4.0），结论继续用 v3 的列表 + /ids

### Git Commits

| Hash | Message |
|------|---------|
| `75c0016` | fix(app): 版本比较把 +build 与版本段分开比较 |
| `14cd259` | test(provider): 录制 foojay 夹具与 legacy 标准答案 |
| `34a7289` | feat(provider): foojay profile 纯规则层与离线对拍 |
| `874e5a5` | chore(task): foojay 下载源层重构任务树 (父任务、M0、P1/P2 规划工件) |

### Testing

- [OK] make vet / make test / make test-race / go vet -tags parity / go build ./... 全绿
- [OK] TestParityOffline 零违规；CompareVersions 修复前后 20 份 available 基线逐字一致
- [OK] 中间提交 75c0016 / 14cd259 在临时 worktree 各自编译并通过全部单测

### Status

[OK] **Completed**

### Next Steps

- P1（internal/checksum）与 P2（Asset.Size）：等用户评审 PRD 后 task.py start
- M1 基建（disco 客户端 + 通用适配器 + live 对拍）：待创建任务并规划


## Session 2: foojay 重构：P1、P2、M1 完成并归档（live 对拍违规 0）
<!-- trellis-session: v=2 fp=f2193dacf4837179 -->

**Date**: 2026-12-05
**Task**: foojay 重构：P1、P2、M1 完成并归档（live 对拍违规 0）
**Branch**: `main`

### Summary

P1（internal/checksum）、P2（Asset.Size 尺寸护栏）、M1（disco 客户端 + 通用适配器 + live 对拍）完成、提交并归档。live 对拍两档 10 张 profile × 2 个架构违规 0，175 个无校验和包的尺寸与直链逐个一致。用户因当天 token 超额要求收敛：后续不派子代理，M2 与 M3 合成一个任务由主会话直接写，P3（CI 金丝雀）从本轮拿掉。

### Main Changes

- internal/checksum：旁路解析、带上限取数、corretto / kona 官方索引查找（P1）
- internal/jdk：Asset.Size 尺寸护栏与无校验和提示（P2、M1）
- internal/provider/foojay：client.go、adapter.go、parity_live_test.go，已实现未注册（M1）

### Git Commits

| Hash | Message |
|------|---------|
| `6ae94f1` | feat(checksum): 校验和来源的解析、带上限的取数与官方索引查找 |
| `bb1c18d` | feat(jdk): 下载尺寸护栏 Asset.Size |
| `9738b12` | feat(foojay): disco 客户端、通用适配器与 live 对拍 |
| `23a0945` | chore(task): 归档 P1、P2、M1 并同步任务路径引用 |

### Testing

- [OK] gofmt、go vet（含 -tags parity）、go test ./...、go test -race、go list -deps . 不含 foojay 与 checksum；TestParityLive 两档全过

### Status

[OK] **Completed**

### Next Steps

- M2+M3 合并任务：短 PRD 给用户评审，通过后主会话直接写（注册 foojay、删 9 个 legacy 包、老目录名迁移、文档与 CHANGELOG），CI 集成验证


## Session 3: foojay 重构：M2+M3 切换完成、合并到 main、预发布 v0.19.0-beta.1
<!-- trellis-session: v=2 fp=b3d5a7c34029ff30 -->

**Date**: 2026-12-05
**Task**: foojay 重构：M2+M3 切换完成、合并到 main、预发布 v0.19.0-beta.1
**Branch**: `main`

### Summary

M2+M3 合并任务由主会话直接写完（不派子代理）：注册 foojay 通用适配器、删除 9 个 legacy 适配器，老写法版本目录自动改名，镜像先探测再用、坏文件回退官方源，文档与 CHANGELOG 定稿；另带预发布支持（预发布 tag 发成 Pre-release，upgrade 与更新检查只认正式版）。用户选择直接合并回 main 再推 main，集成 workflow 在 main 上实跑全过。按用户要求把 ARM64 四家的下载链路补进集成脚本并在 CI 上验证（真实下载不在本机做），随后打了预发布 tag v0.19.0-beta.1 供试用。M2+M3 与父任务归档，foojay 重构收尾。

### Main Changes

- internal/provider/foojay：register.go 注册 10 张 profile，9 个 legacy 包与 parity 标签文件删除
- internal/app、internal/junction、internal/doctor：老写法对照表、已装目录自动改名、报错提示新写法、doctor 提示
- internal/jdk：镜像先 HEAD 探测再用，镜像文件内容不对就删掉、回退官方源重下
- internal/app、internal/upgrade、internal/updatecheck 与发版配置：预发布支持，upgrade 与更新检查只认正式版
- scripts/integration-test.sh：按切换后的现实更新并新增三个用例，补齐 ARM64 四家的下载链路
- AGENTS.md、README、spec、CHANGELOG 同步；CHANGELOG 补回被截掉的文件头

### Git Commits

| Hash | Message |
|------|---------|
| `d5cee02` | feat(release): 支持预发布 tag，upgrade 与更新检查只认正式版 |
| `a3c882c` | feat(foojay)!: 切换到 foojay 单一数据源，删除 9 个 legacy 适配器 |
| `ceee305` | feat(junction): 切换前的老写法版本目录自动改名，报错里提示新写法 |
| `e1be135` | feat(jdk): 镜像先探测再用，镜像文件内容不对就回退官方源重下 |
| `afe440b` | test(scripts): 集成脚本按 foojay 切换后的现实更新，新增两个用例 |
| `c60ac69` | docs: 下载源切换后的文档与 CHANGELOG 定稿 |
| `fce4681` | refactor: 清掉切换后失效的构建标签与注释 |
| `b40d09b` | Merge feat/foojay-switch: 切换到 foojay 单一元数据源 + 预发布支持 |
| `ce9be00` | test(scripts): 集成脚本补齐 ARM64 四个发行版的下载链路 |
| `0f4e6c5` | docs: CHANGELOG 定稿 v0.19.0-beta.1 (Unreleased 落段 + compare 链接) |

### Testing

- [OK] 本机 make fmt / vet / test-race 全过，CI 单元测试 job 全过
- [OK] 集成 workflow：run 47530306164（b40d09b，110 步）与 run 47532801662（0f4e6c5，113 步、157 处断言、0 失败）全过
- [OK] 发版流水线 run 47532750867：v0.19.0-beta.1 发成 Pre-release，资产齐全，/releases/latest 仍是 v0.18.2

### Status

[OK] **Completed**

### Next Steps

- 用户试用 v0.19.0-beta.1；反馈的问题修完后打正式版 v0.19.0（CHANGELOG 的 beta 段落并入正式段落）
- 本地分支 feat/foojay-switch 已合并，可删


## Session 4: 为 jvm.exe 与安装器嵌入自定义图标
<!-- trellis-session: v=2 fp=1bae1b44e6a5bd13 -->

**Date**: 2026-12-18
**Task**: 为 jvm.exe 与安装器嵌入自定义图标
**Branch**: `main`

### Summary

用户反馈 Windows 搜索与资源管理器中 jvm.exe/uninstall.exe 无自定义图标。新增原创多尺寸 installer/jvm.ico（蓝色玻璃渐变 + 白色终端提示符），用 go-winres v0.3.3 生成 amd64/arm64 资源对象提交入库由 Go 自动链接，NSIS 安装器与卸载程序复用同一图标；按用户选择最终采用方案 A 玻璃渐变风格，并同步测试、文档与发布规范。

### Main Changes

- installer/jvm.ico 与根目录 rsrc_windows_{amd64,arm64}.syso：嵌入图标资源，make winres 可重新生成
- installer/jvm.nsi：MUI_ICON/MUI_UNICON 指向同款图标，setup.exe 与 uninstall.exe 生效
- icon_test.go 校验图标结构与资源对象；Makefile、AGENTS.md、CHANGELOG.md、release-pipeline spec 同步

### Git Commits

| Hash | Message |
|------|---------|
| `1fb7345` | feat(build): 为 jvm.exe 与安装器嵌入自定义图标 |
| `6964bab` | docs(task): 记录 exe-icon 任务的规划与复核材料 |
| `3d6d88b` | feat(build): 图标改为玻璃渐变风格 |

### Testing

- [OK] go fmt / go vet / go test ./... 全过
- [OK] 双架构 make build/build-dist、make installer 与 GoReleaser snapshot 全过；go-winres extract 校验 jvm.exe/setup.exe 图标与源 ICO 一致

### Status

[OK] **Completed**

### Next Steps

- 新版本发布后重装新版安装器或 jvm upgrade 即可看到新图标
