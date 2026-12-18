---
title: 更新日志
description: jvm 各版本变更记录。
layout: docs
---

## [0.20.0] - 2026-12-18

### 新增
- **`jvm install --use` / `-u`**：安装完成（或目标版本已安装）后立即全局切换并刷新当前终端，远程与本地 zip 安装均可（Shell 集成升级至 v5，补全升级至 v14）。
- **`jvm list --size`**：表格新增各已装版本的磁盘占用与合计体积，`--json` 输出追加 `size_bytes` 字段（不传 `--size` 时输出不变）；`jvm uninstall` 删除确认同步提示预计释放的磁盘体积，组删除按行标注占用。
- **`jvm current --short` / `-s`**：快速模式不启动 `java.exe`，仅输出单行版本标识（如 `temurin-21.0.8+7`，会话覆盖时优先输出会话版本）；无当前版本时写 stderr 并以退出码 `1` 结束，适合提示符与脚本。
- **关闭启动更新检查**：`~/.jvm/config.toml` 新增 `update_check`（默认 `true`），或临时用环境变量 `JVM_NO_UPDATE_CHECK=1` 关闭；stderr 不是交互终端时以及 `version` / `help` / `home` / `exec` / `completion` / `init` / `use --auto` 自动跳过检查。
- **`jvm doctor --strict`**：存在未通过项时以退出码 `1` 结束，适合 CI / 脚本门禁；可与 `--json`（输出纯净 JSON 后退出 `1`）及 `--fix`（修复并复检后再判定）组合。
- **终端会话级切换**：`jvm use <版本> --session` 仅在当前 PowerShell / Git Bash 会话临时切换 `JAVA_HOME` / `PATH`（经 `JVM_SESSION_HOME` 传递，子进程可继承，不改全局 junction 与注册表）；`jvm use --reset` 退出覆盖恢复全局版本。`current`、`exec`（无参兜底按 `.jvmrc` > `JVM_SESSION_HOME` > `current`）与 `doctor` 均已适配，Shell 集成升级至 v4。
- **`jvm home <版本>`**：打印指定已安装版本的真实根目录，不动全局状态。
- **点分数字前缀匹配**：`jvm install` / `use` / `exec` 支持 `21.0`、`21.0.13` 等写法，精确与宽松匹配落空后按段边界取语义最新版本（`uninstall`、`update` 与本地 zip 安装仍要求精确或大版本）。
- **`lts` / `latest` 关键字**：`jvm install lts`、`jvm install corretto@lts` 基于 foojay `term_of_support` 选择版本，复用本地查询缓存并回显 `输入 → 最终版本（发行版）`；`use` / `exec` / `pin` 拒绝关键字并引导使用 `jvm install`。
- **逐命令帮助**：所有子命令支持 `-h` / `--help` 与 `jvm help <命令>`（`--` 之后的参数如 `jvm exec 17 -- java --help` 不拦截），帮助路径不触发网络请求与状态变更。
- **`remove` 别名与命令建议**：`jvm uninstall` 新增 `remove` 别名（与既有 `rm` 并列），`jvm help` 正式列出 `ls` / `rm` / `remove` 别名，Tab 补全命令列表与路由同源生成；未知子命令（如 `jvm instal`）按编辑距离与唯一前缀在 stderr 给出「你是不是想: jvm ...」建议。

### 变更
- **`jvm.exe` 与安装器嵌入自定义图标**：资源管理器、Windows 搜索与「设置 → 应用」的卸载项不再显示系统默认图标；升级后若图标未立即刷新，重启资源管理器或重建图标缓存即可。

### 修复
- **启动更新检查提示改到 stderr**：启动时的「有新版本」提示不再写进标准输出，不污染 `list` / `available` / `outdated` / `doctor` 的 `--json` 输出与 `jvm home`。

## [0.19.0] - 2026-12-06

### 新增
- **版本元数据统一走 foojay Disco API**：十家发行版的版本清单统一取自 foojay Disco API，取代按厂商 API 各写一套的 9 个下载源适配器；安装包与校验和仍来自各厂商官方来源，命令与已装目录命名不变。
- **Corretto 支持安装历史版本**：不再局限于每个大版本的最新 patch。
- **配置 `mirror = "none"`**：完全不走镜像，直连官方源。
- **预发布版**：tag 带 beta / rc 后缀时发成 GitHub 的 Pre-release；`jvm upgrade` 与启动时的更新检查只认正式版，不会把预发布版推给用户。

### 变更
- **`jvm available` 列出全部大版本**：LTS 与非 LTS 一视同仁（如 zulu 22 行、liberica 18 行、corretto 15 行），ARM64 下只列有包的大版本，「最新版本 N/A」的行不再出现。
- **dragonwell / kona / semeru 的版本名改写法**：统一取自发行包文件名（如 kona `17.0.4.1` → `17.0.4.b2`、dragonwell `21.0.13.1.14+2` → `21.0.13.1.14.2`）；已安装的旧写法目录在升级后首次运行时自动改名，`.jvmrc` 里留着旧写法会报错并提示新写法。
- **没有官方校验和的包明示提示**：Corretto 历史版本与 Zulu 少量老版本安装时提示「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」，不再显示会让人以为校验过的「校验通过」。
- **Temurin 镜像先探测再下载**：下载前探测镜像可用性，探测不通直接走官方源；镜像文件损坏或被换过时自动改从官方源重新下载，两边都不对才报错。

### 修复
- **版本比较修正**：先比版本段、再比 build 号。修复 `21.0.13+9` 与 `21.0.13.1+2` 混比导致 `jvm outdated` 误报「均为最新 patch」、`jvm update` 不升级、`jvm use <大版本>` 选到旧版本的问题；`available -a` / `--major` 的版本列表顺序同步归位。

## [0.18.2] - 2026-12-03

### 修复
- **启动自举守卫补漏**：覆盖 `go run` 热构建缓存（`%LocalAppData%\go-build\<hash>-d`）与 `go env -w` 持久化配置，不再把易失目录写进用户 PATH 或 `$PROFILE` / `~/.bashrc`；`doctor --fix` 与 `init --install` 复用同一判定。

## [0.18.1] - 2026-12-02

### 变更
- **`jvm list` 改为框线表格**：与 `available` 同款三列（发行版 / 版本 / 状态），在用版本在状态列标「当前」，取代行首 `→` 标记；`--json` 输出不变。
- **`jvm help` 精简**：移除两段原理说明，各命令压缩为一行（细节见命令参考文档）。

### 修复
- **Microsoft 全部大版本无法安装**：Microsoft 于 2026-11-27 重发了 11 月 CPU 的 LTS 包，aka.ms 标签带重发序号而 zip 文件名不变，按文件名取旁路校验拿到的是原包 SHA256，`jvm install microsoft@21` 等一律报 `校验失败 (sha256)`；现按 aka.ms 版本标签取校验。装过原包的用 `jvm update microsoft@21` 升级到重发包。
- **非默认发行版切换提示缺前缀**：装完 `microsoft@21` 后提示 `jvm use 21` 会切到 temurin，现提示 `jvm use microsoft@21`。

## [0.18.0] - 2026-11-12

### 新增
- **三个新发行版**：`dragonwell`（Alibaba Dragonwell Standard）、`kona`（腾讯 KonaJDK）、`semeru`（IBM Semeru，OpenJ9 虚拟机）；三家官方均无 Windows ARM64 构建，ARM64 下会提示改用 temurin / microsoft。
- **Kona 校验按官方供给取最强**：官方索引命中走 SHA256，索引滞后期的新版本走官方 `.md5` 旁路用 MD5。

## [0.17.0] - 2026-11-11

### 新增
- **`jvm available` 标记本地已装版本**：表格新增「已装」列（该发行版+大版本下本地最新的已装版本号，未装显示 `-`）；`-a` / `--major` 分组形态的已装子版本行追加 `(已装)` 后缀；`--json` 表格行新增 `installed` 字段、分组新增 `installed` 数组。已装标记渲染时现算、不进查询缓存，安装/卸载后即时反映。
- **`jvm uninstall` 询问是否顺带清理下载缓存**：删除版本目录后，若缓存里留有对应的安装包 zip，询问是否同删（单版本内联展示文件名与大小；`--all` 组卸载合并为一次询问）；答 N 或 `-y` 时保留并提示 `jvm cache clean` 出口。无缓存 zip 时不询问，行为与从前一致。

### 变更
- **`jvm outdated` / `jvm update` 复用查询缓存**：最新 patch 查询走 `available` 同一份条目缓存，粒度从「表格整表」细化到 `distro@大版本` 逐条——10 分钟内二次检查**零网络请求**，全命中时输出标注缓存结果；此前 outdated / update 每次都直查各发行版 API。
- **`jvm update` 顺带清理旧缓存 zip**：升级删除旧目录时，旧版与旧 patch 的安装包缓存 zip 一并删除（失败宽容，不影响升级成败）。
- **未装版本的提示统一**：`jvm pin` 固定未装版本时警告（不阻断写入，可能是笔误）；`jvm use` / `exec` 指定未装版本时的错误统一附带 `jvm install` 安装命令，照着敲即可。

## [0.16.1] - 2026-11-10

### 修复
- **Temurin 8 系版本升级与精确安装报「无效的版本号」**：`jdk8u512-b09` 这类无小数点的版本形态触雷——`jvm update temurin@8` 确认后在安装步骤失败，`jvm install jdk8uXXX-bYY` 同样报错。根因是各 provider 自行维护的版本号路由按格式枚举分流，遇无点形态失配；本次将「是否纯大版本号」与「从版本串提取大版本」收敛到单一事实源，全部 provider 的版本解析统一为二元判据（纯大版本号取最新，其余走精确版本路径），后续新发行版、新命名形态无需再动路由。
- **Liberica 8 系（`8u504+1` 形态）同类问题且更隐蔽**：精确版本号除报错外，还会因「不含点即大版本号」的错误判据被误判为「取 8 系最新」而静默装错版本，随上述收敛一并修复。
- **`jvm uninstall` 删除失败提示无从下手**：原先裸报 `unlinkat ...: Access is denied.`，现提示目录可能被运行中的 java 进程（Gradle daemon / IDE / 应用）占用并建议停止后重试；`jvm update`（单组与 `--all`）的「未能删除」汇总同步改为该口径。

### 变更
- **`jvm outdated` 多组落后时提示批量升级**：存在两组及以上落后版本时，提示追加 `jvm update --all` 入口（单组时不追加）。
- **CLI 输出移除装饰性 emoji**（约 120 处）：传统 Windows 控制台（GBK 代码页）下 emoji 显示为方块，纯文本对所有终端一致友好；`jvm doctor` 的 `✓` / `✗` 逐项结果标记属功能性符号，保留。

## [0.16.0] - 2026-11-01

### 变更
- **发版管线迁移 GoReleaser**：tag 触发后统一执行测试、编译 Windows x64 / ARM64、生成便携 zip 与 checksums.txt，并上传安装器等 Release 资产；NSIS 安装器仍由既有 Makefile / 脚本产出。**资产命名、zip 内容和 checksums 格式保持不变**，`jvm upgrade`、一键安装脚本与官网下载链接不受影响。
- **GitHub 仓库名 `jvm` → `JVM`**：仅大小写调整，旧链接经 GitHub 重定向继续可用；官网内仓库链接、安装命令与 `baseurl` 已同步更新。

### 新增
- **Tab 补全支持 v0.15.0 新增的选项**：`available` / `doctor` 选项补全增加 `--json`，`list` / `outdated` 增加 `--json`，`cache clean` 增加 `--older-than`；升级 jvm 后补全脚本自动刷新。

## [0.15.0] - 2026-10-07

### 新增
- **版本固定文件生态兼容读取**：`jvm use` 无参 / `jvm exec` 无版本号 / `.jvmrc` 自动切换钩子，除原生 `.jvmrc` 外现在兼容读取团队仓库里常见的外来格式——`.java-version`（纯版本号一行）、`.tool-versions`（asdf / mise，取 `java` 行，支持 `temurin-21.0.2+11` 发行版前缀写法）、`.sdkmanrc`（sdkman，取 `java=` 行，`-tem` / `-amzn` / `-ms` / `-zul` / `-librca` / `-graal` 标识自动映射为对应发行版）。同一目录多文件并存时按 `.jvmrc` > `.java-version` > `.tool-versions` > `.sdkmanrc` 优先级取用；外来格式的半截版本号（如 `21.0.2`）按"先精确、失败降级为大版本组内最新"宽松匹配，`.jvmrc` 自身与显式命令参数保持严格语义。shell 集成脚本升级 v3，老用户下次运行 jvm 自动重写。
- **`jvm uninstall <distro@大版本> --all`**：批量卸载该 (发行版, 大版本) 组的全部已装 patch——先打印删除计划再一次确认，某目录删除失败（Windows 进程占用）不阻断其余，存在失败时非零退出供脚本感知。
- **只读命令 `--json` 机器可读输出**：`jvm list / available / outdated / doctor` 支持 `--json`（短名 `-j`），输出紧凑 JSON 供脚本与 CI 消费。只改输出格式不改语义——退出码、缓存行为不变；字段携带结论（outdated 的 `upgradable`、doctor 的 `ok`），无需自己比对版本号。`doctor --json` 与 `--fix` 互斥。
- **`jvm cache clean --older-than <Nd>`**：按文件修改时间清理下载缓存，只删修改于 N 天前的安装包 zip 与中断残留的 `.zip.part`；`jvm cache` 列表新增最后修改日期列。

### 变更
- 卸载正在使用的版本后不再让 `current` 悬空：自动回退到剩余最新已装版本，自动切换的待恢复基线若指向被删目录则一并清除。`jvm uninstall` 参数解析同步支持 `-a/--all`、未知选项显式报错（原先静默忽略）。

## [0.14.0] - 2026-09-05

### 修复
- **下载停滞看门狗**：修复 JDK 下载在连接停滞（对端不断开但不再传数据）时无限挂起——距最后一次收到数据超 30 秒即中断本次尝试并自动重试（断点续传，已下载部分不丢），重试时显式打印提示。

### 新增
- **`jvm doctor` 3 项新检查（11 → 14 项）**：配置文件语法（config.toml 坏语法显式报 ✗）/ `.tmp-extract-*` 解压半成品残留（`--fix` 自动清理）/ 下载缓存占用汇报（附 `jvm cache clean` 释放提示）。
- **`jvm available` 查询结果本地缓存**（10 分钟有效）：二次查询不再实时打全部发行版 API，大幅提速；分组形态按 `distro@major` 增量复用；`-r` / `--refresh` 强制绕过缓存直查。
- **`jvm update --all`**：一条命令升级全部落后的（发行版, 大版本）组——与 `outdated` 同源检查，汇总计划后一次确认，某组失败不阻断其余，末尾给出汇总（有失败时非零退出）。
- **Tab 补全覆盖扩展**：`exec` 补本地已装版本（仅 `--` 之前的版本槽）、`available` 补 `-a` / `-m` 选项、`doctor` 补 `--fix` / `-y`、`init` / `completion` 补 `powershell` / `bash` 参数。

## [0.13.0] - 2026-09-05

### 新增
- **新发行版 `temurin-ea`（Temurin 早期访问版）**：跟踪尚未 GA 的大版本预览构建（如 `jvm install temurin-ea@28`），EA 大版本列表实时从 Adoptium API 归并、随上游滚动；下载直连 GitHub release 资产（镜像不同步 EA 构建）。
- **新发行版 `graalvm`（Oracle GraalVM，CPU LTS 线 21/25）**：`jvm install graalvm@21`；直连 Oracle 官方 CDN，SHA256 走官方 `.sha256` 旁路校验；官方无 Windows ARM64 构建，`arch=aarch64` 下会明确提示并建议改用 temurin / microsoft。
- **本地 zip 包安装**：`jvm install <distro@版本> <zip文件路径>`——内网/代理环境手动下载后纳管，不访问网络、不做远程校验，安装后目录命名与远程安装一致，各命令照常工作。
- **下载缓存**：安装包 zip 以 `{distro}-{版本}.zip` 留存 `~/.jvm/cache/`，卸载后重装同版本直接复用（命中前先校验完整性，损坏自动删除重下）；新命令 `jvm cache` 查看条目与占用、`jvm cache clean` 清空。
- **配置 `install_dir` 键**（环境变量 `JVM_INSTALL_DIR` 同效）：把 JDK 数据目录（`versions/`）重定向到其他盘；控制面（config.toml、current junction、注册表）留在 `~/.jvm` 不动。

## [0.12.0] - 2026-09-05

### 新增
- **`jvm update <[distro@]大版本> [-y]`**：patch 升级一步到位——安装该大版本最新 patch →（正在使用该组版本时）自动切换 current → 清理组内全部旧 patch 目录（被占用的跳过并提示）。`jvm upgrade` 仍只负责 jvm 自身更新，两者语义分离。
- **`jvm home`**：打印当前 JAVA_HOME 路径（单行无装饰），供 CI 脚本 / IDE 配置直接引用。

### 修复
- Tab 补全的子命令列表补齐 `outdated` / `exec`（引入补全时即遗漏），并新增 `update` / `home` 补全；`jvm update <TAB>` 补本地已装版本的 `distro@大版本` 形式。

### 变更
- 补全块引入版本 token 并纳入启动自举的版本化重写：补全内容变更后老用户下次运行 jvm 自动刷新 profile，无需手动 `jvm completion --install`。

## [0.11.0] - 2026-08-16

### 新增
- **`jvm exec <[distro@]版本> -- <命令>`**：用指定版本在子进程环境里执行命令，不动全局 current junction（如 `jvm exec 17 -- mvn test`）。无版本号时读 `.jvmrc` 再退到当前版本；批处理（mvn / gradlew 等 `.cmd`/`.bat`）自动经 `cmd.exe` 分发，子进程退出码原样传播。
- **`jvm outdated`**：检查已装版本 patch 更新，按（发行版, 大版本）分组并发查询，列出可升级行与升级命令。
- **`jvm doctor --fix`**：诊断报告后自动修复失败项——目录 / current 链接重建 / JAVA_HOME / shell 集成 / 用户 PATH 补全；注册表 PATH 里的旧 JDK 残留逐条确认后移除（`-y` 跳过）。新增第 10 项检查「用户 PATH」。
- **`.jvmrc` 目录自动切换**：shell 集成 v2 在 `.jvmrc` 变化时自动执行 `jvm use --auto`——cd 进含 `.jvmrc` 的目录自动切到该版本，cd 出去恢复切换前的手动版本。默认开启，`autoswitch = false`（或 `JVM_AUTOSWITCH=0`）关闭；老用户升级 jvm 后自动获得新钩子。

## [0.10.0] - 2026-08-13

### 新增
- **项目级版本固定 `.jvmrc`**：`jvm pin [版本]` 写入当前目录的 `.jvmrc`，`jvm use` 无参数时从当前目录逐级向上查找并读取（与 .nvmrc / .ruby-version 一致，支持 monorepo 子目录），团队成员无需各自记版本号。
- 新增 `make test-race` 竞态检测，CI 每次 push / PR 额外跑 `go test -race`。

## [0.9.0] - 2026-08-11

### 新增
- **新增 Azul Zulu (`zulu@`) 与 BellSoft Liberica (`liberica@`) 两个发行版 provider**：两者均支持 Windows x64 / ARM64。Zulu 走 Azul Metadata API 两步查询取官方 SHA256；Liberica 走 BellSoft Product Discovery API + 官方 SHA1。至此 jvm 覆盖五大主流 OpenJDK 发行版。
- 下载校验层支持多算法：`Asset` 契约由 `SHA256` 改为 `Checksum` + `ChecksumAlgo`（默认 sha256），各 provider 按发行版官方提供的哈希校验（Liberica 用 SHA1，其余 SHA256）。

## [0.8.0] - 2026-08-10

### 新增
- **jvm 自身发行 Windows ARM64 版本**：`jvm-windows-arm64-setup.exe` 与 `jvm-windows-arm64.zip`（安装向导界面为 x86 模拟运行，释放出的 jvm.exe 是 ARM64 原生）；一键安装脚本自动识别 x64 / ARM64。
- ARM64 版 jvm 默认下载 ARM64 (aarch64) 版 JDK（此前默认 x64，需手动配置）。
- Microsoft Build of OpenJDK 支持下载 Windows ARM64 构建（11/17/21/25 全部 LTS）。
- `arch` 配置接受别名：`amd64`→`x64`、`arm64`→`aarch64`。

### 变更
- Provider 层新增 `Configurable` 可选接口与统一配置分发：新增发行版适配器实现接口即自动接入目标架构/镜像配置。
- `arch=aarch64` 时使用 Corretto 会明确报错并建议改用 Temurin / Microsoft（Corretto 官方没有 Windows ARM64 构建；此前会静默下载 x64 版靠系统模拟运行）。

## [0.7.0] - 2026-08-08

### 新增
- 启动时静默检查 jvm 新版本（24 小时节流）：距上次检查超 24h 才查 GitHub Release，落后时提示运行 `jvm upgrade`，网络失败永不阻断主命令。
- JDK 下载支持瞬时错误重试（3 次指数退避）与 HTTP Range 断点续传：下载中断后下次 `jvm install` 从断点继续，无需重下完整 zip。
- `jvm doctor` 新增三项诊断：
  - `java 版本`：实跑 `java -version`，排除"文件存在但二进制损坏/缺 DLL"。
  - `版本目录完整性`：扫描 `~/.jvm/versions/` 各目录是否均有 `bin/java.exe`，标记解压中断的半成品。
  - `注册表 PATH 残留`：检查用户 PATH 里是否有非 current/bin 的旧 JDK 路径。

### 变更
- 导出 `junction.MajorOf` 供 doctor 复用，避免版本目录名解析逻辑重复。
- `app` 包新增 `CompareVersions` / `LatestGitHubTag` 共享基础设施，供更新检查使用（不引入新依赖）。

## [0.6.1] - 2026-08-08

### 修复
- shell 集成与 Tab 补全在 Documents 目录被重定向时完全不生效：profile 路径改用 `KnownFolderPath(FOLDERID_Documents)`，与 PowerShell 实际查找的 `$PROFILE` 永远一致。

## [0.6.0] - 2026-08-08

### 新增
- PowerShell 5.1/7+ 与 Git Bash 的 Tab 智能补全（`jvm <TAB>` 子命令、`jvm use <TAB>` 本地已装版本等），静默自举注入，零配置。
- `jvm doctor` 新增 Tab 补全状态检测项。

### 修复
- profile 标记块替换只替换首个标记的问题；重复块循环移除；profile 脚本改为纯 ASCII，避免 PowerShell 5.1 中文系统上 GBK 解码损坏。

---

更早版本请见仓库 [CHANGELOG.md]({{ site.github_repo }}/blob/main/CHANGELOG.md) 与 [Releases]({{ site.github_repo }}/releases) 页面。
