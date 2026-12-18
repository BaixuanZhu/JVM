---
title: 命令参考
description: jvm 全部子命令与用法示例。
---

每个命令都支持 `-h` / `--help` 或 `jvm help <命令>` 查看各自的语法、选项与示例（`--` 之后的参数如 `jvm exec 17 -- java --help` 不拦截）；帮助路径不触发网络请求与任何本地状态变更。

## 版本管理

```powershell
jvm install 21              # 安装 temurin JDK 21 最新版（默认发行版）
jvm install 21 --use        # 安装后立即全局切换到该版本（简写 -u）
jvm install 21.0            # 点分前缀匹配：安装 21.0.x 的最新 patch
jvm install lts             # 安装默认发行版最新 LTS 大版本（latest 取最新 GA）
jvm install corretto@21     # 安装 corretto JDK 21 最新版
jvm install microsoft@21    # 安装 microsoft JDK 21 最新版
jvm install zulu@21         # 安装 zulu JDK 21 最新版
jvm install liberica@21     # 安装 liberica JDK 21 最新版
jvm install graalvm@21      # 安装 Oracle GraalVM 21
jvm install dragonwell@21   # 安装 Alibaba Dragonwell（Standard）21
jvm install kona@21         # 安装 Tencent Kona 21
jvm install semeru@21       # 安装 IBM Semeru（OpenJ9 虚拟机）21
jvm install temurin-ea@28   # 安装 temurin 28 早期访问版（GA 前预览）
jvm install 21.0.12+8       # 安装 temurin 精确版本（完整版本号，含 build 号）
jvm install temurin@21.0.5+11 D:\jdk.zip   # 从本地 zip 安装（内网/手动下载，零网络）
jvm use 21                  # 切换到 21（大版本号取最新 patch；改动全局 current）
jvm use 21.0                # 点分前缀匹配：切到已安装的 21.0.x 最新版
jvm use corretto@21         # 切换到 corretto 21
jvm use                     # 无参数：读当前目录的 .jvmrc
jvm use 17 --session        # 仅在当前终端临时切换到 JDK 17（需 shell 集成，不动全局）
jvm use --reset             # 退出会话级切换，恢复使用全局版本
jvm uninstall 21            # 卸载（默认需确认，加 -y 跳过；别名 rm / remove；删在用版本后自动回退到剩余最新）
jvm uninstall corretto@21 --all   # 批量卸载 corretto 21 组的全部已装 patch
```

`install --use` / `-u` 在安装完成（或目标版本已安装）后立即全局切换并刷新当前终端，远程与本地 zip 安装均可。

`install` / `use` / `exec` 支持**点分数字前缀**（如 `21.0`、`21.0.13`）：精确与宽松写法落空后按段边界取语义最新版本；`uninstall`、`update` 与本地 zip 安装仍要求精确版本号或大版本号。`install` 另支持 `lts` 与 `latest` 关键字（基于 foojay `term_of_support`，复用本地查询缓存），命中前缀或关键字时回显 `输入 → 最终版本（发行版）`；`use` / `exec` / `pin` 拒绝关键字并引导使用 `jvm install`。

本地 zip 安装不访问网络、不做远程校验和校验（本地文件由你负责），安装后的目录命名与远程安装完全一致，`use` / `uninstall` / `outdated` 等命令照常工作。`--all` 只接受大版本号：先打印删除计划（标注在用版本）再一次确认，某目录被进程占用删不掉不阻断其余，末尾汇总、有失败时非零退出。

Corretto 现在也能安装历史版本（不再限于每个大版本的最新 patch）。官方只给最新 patch 提供校验和，历史版本安装时会明示「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」；Zulu 的少量老版本同理。

卸载删除版本目录后，若下载缓存里留有对应的安装包 zip，会**询问是否顺带删除**（单版本展示文件名与大小；`--all` 组卸载合并为一次询问，列出全部 zip 与合计大小）。答 N 或 `-y` 时保留，并提示缓存个数、大小与 `jvm cache clean` 清理出口。

## 升级

```powershell
jvm outdated                # 检查已装版本的 patch 更新，列出可升级行（10 分钟内复用缓存零网络）
jvm update 21               # 升级 temurin 21：装最新 patch → 条件切换 → 清理旧版
jvm update corretto@21 -y   # 升级指定发行版的大版本，跳过确认
jvm update --all            # 一条命令升级全部落后的 (发行版, 大版本) 组
```

`update` 只接受大版本号（patch 全自动）：正在使用该组版本时自动切换到新版；被进程占用删不掉的旧目录会跳过并提示稍后手动 `uninstall`；删除旧目录时**顺带清理**旧版与旧 patch 的安装包缓存 zip（失败宽容，不影响升级结果）。`update --all` 与 `outdated` 同源检查，汇总各组计划后**一次确认**，某组失败不阻断其余组。`jvm upgrade` 是另一回事——它只更新 jvm 自身。

## 项目版本固定（.jvmrc）

在项目根目录放一个 `.jvmrc`（内容一行版本号，如 `21` 或 `corretto@21`），团队成员无需各自记版本号：

```powershell
jvm pin 21                  # 把版本号写入当前目录 .jvmrc
jvm pin corretto@21
jvm use                     # 无参数：从当前目录逐级向上找 .jvmrc 并切换
```

除原生 `.jvmrc` 外还**兼容读取**团队仓库常见的外来格式（同一目录按此优先级取用，逐级向上查找规则不变）：

| 文件 | 来源生态 | 示例 |
|------|---------|------|
| `.jvmrc` | jvm 原生 | `corretto@21` |
| `.java-version` | 通用 | `21.0.2` |
| `.tool-versions` | asdf / mise | `java temurin-21.0.2+11` |
| `.sdkmanrc` | sdkman | `java=21.0.2-tem` |

这些生态的版本号普遍不含 build 号，外来格式按"先精确、失败降级为大版本组内最新"宽松匹配已装版本；`.jvmrc` 自身与显式命令参数支持大版本、点分数字前缀与完整版本号，前缀未命中时不降级；`lts` / `latest` 关键字仅限 `jvm install` 使用，不用于 `use` / `exec` / `pin` 或 `.jvmrc`。`jvm pin` 仍只写 `.jvmrc`，固定未安装的版本时警告提示（不阻断写入，版本号可能是笔误）。

配合 shell 集成，cd 进含版本固定文件的目录会**自动切换**，cd 出去恢复原版本（详见[配置与原理]({{ '/docs/config/' | relative_url }})）。处于 `use --session` 会话级覆盖时，cd 自动切换不会覆盖当前终端的 `JAVA_HOME` / `PATH`。不支持自动切换的场景（如 CMD）用无参数 `jvm use` 即可。

## 会话级切换

需要在单个 PowerShell / Git Bash 终端里临时换用另一个 JDK，同时不动全局 `~/.jvm/current`（不影响其他终端与 IDE）：

```powershell
jvm use 17 --session   # 仅当前终端及从中启动的子进程使用 JDK 17
jvm use --reset        # 退出会话级覆盖，恢复全局版本
```

| 方式 | 作用范围 | 是否改全局 junction / 注册表 | 适用场景 |
|------|----------|------------------------------|----------|
| `jvm use <版本>` | 全局所有终端与 IDE | 是 | 日常主版本切换 |
| `jvm use <版本> --session` | 当前终端及子进程 | 否 | 某一个终端临时调试/构建（PowerShell / Git Bash） |
| `jvm exec <版本> -- <命令>` | 单条命令子进程 | 否 | 单条命令测试、CMD 或脚本调用 |

- 需使用 v4 或以上版本 shell 集成块（重开终端自动更新，或运行 `jvm init <shell> --install`）
- 显式全局切换（如再运行 `jvm use 21`）会自动清掉当前终端的会话级覆盖
- `cmd.exe` 没有可变的函数包装层，`--session` 会明确提示请改用 `jvm exec <版本> -- <命令>`

## 一次性执行（不动全局）

```powershell
jvm exec 17 -- mvn test         # 用 JDK 17 跑测试，不影响全局 current 版本
jvm exec corretto@21 -- java -version
jvm exec -- mvn test            # 无版本号：读 .jvmrc，再退到会话版本与当前版本
```

只解析本地已装版本（未装会提示 `jvm install`）；`java`/`javac` 优先在该版本 bin 内解析；mvn / gradlew 等批处理自动经 `cmd.exe` 分发；子进程退出码原样传播（`$LASTEXITCODE` / `$?` 可用）。

## 查询与诊断

```powershell
jvm list                    # 已安装版本（ASCII 表格，状态列标「当前」；别名 ls）
jvm list --size             # 统计并列出各已安装版本的磁盘占用与合计体积
jvm available               # 全部可安装的大版本（LTS / 非 LTS 都列，标记类型与本地已装；缓存 10 分钟）
jvm available corretto      # 查看 corretto 可安装版本
jvm available -a            # 列出每个大版本的全部子版本
jvm available --major 21    # 只看 JDK 21 的全部子版本
jvm available --refresh     # 强制绕过缓存直查（-r 同效）
jvm current                 # 当前版本（会实际执行 java -version；有会话覆盖时优先反映并标注全局版本）
jvm current --short         # 快速模式：仅打印单行版本标识（不启动 java.exe，适合提示符与脚本）
jvm home                    # 打印当前 JAVA_HOME 路径（单行，供 CI/IDE 引用）
jvm home 17                 # 打印已安装 JDK 17 的真实安装目录（不动全局）
jvm outdated                # 检查已装版本 patch 更新，提示升级命令
jvm doctor                  # 诊断环境配置（14 项检查，附修复建议）
jvm doctor --fix            # 自动修复失败项（残留清理逐条确认，-y 跳过）
jvm doctor --strict         # 存在未通过项时以退出码 1 结束（可配 --json / --fix，适合 CI）
jvm cache                   # 查看下载缓存条目与磁盘占用（附文件日期）
jvm cache clean             # 清空下载缓存（含中断残留的 .part 分片）
jvm cache clean --older-than 30d   # 只清修改于 30 天前的缓存文件
```

`current --short`（短名 `-s`）不启动 `java.exe`，输出如 `temurin-21.0.8+7`；未选中版本时写 stderr 并以退出码 `1` 结束。`doctor --strict` 配合 `--json` 时仍输出纯净 JSON 后退出 `1`，配合 `--fix` 时先修复并静默复检、再按复检结果判定退出码。

`available` 的查询结果按条目本地缓存 10 分钟（`~/.jvm/available-cache.json`），二次查询不再实时查询各发行版元数据；命中时输出会标注「N 分钟内的缓存结果」。`outdated` / `update` 的最新 patch 查询复用**同一份缓存**（粒度细化到 `distro@大版本` 逐条），10 分钟内二次检查零网络请求。目标架构（`arch` 配置）变化时缓存自动整体失效；「已装」标记渲染时现算、不进缓存，安装/卸载后即时反映。

### 机器可读输出（--json）

`list` / `available` / `outdated` / `doctor` 四个只读命令支持 `--json`（短名 `-j`），输出紧凑 JSON 供脚本与 CI 消费——只改输出格式，退出码与缓存行为和人类模式完全一致：

```powershell
jvm list --json | jq '.installed[].version'          # 所有已装版本号
jvm list --size --json | jq '.installed[].size_bytes'   # 已装版本磁盘占用（未传 --size 时无此字段）
jvm outdated --json | jq '.groups[] | select(.upgradable)'   # 落后的组（upgradable 是现成结论）
jvm doctor --strict --json | jq -e '.ok'              # CI 门禁：失败时退出码为 1
```

`doctor --json` 与 `--fix` 互斥；不加 `--strict` 时检查失败退出码仍为 0，脚本里请读 `ok` 字段或直接加 `--strict`。

## Shell 集成

首次运行已自动安装（当前集成块 v5，`--session` 需 v4+，升级 jvm 后自动重写），以下命令供手动管理 / 诊断：

```powershell
jvm init powershell             # 打印 PowerShell 集成脚本
jvm init powershell --install   # 自动写入 $PROFILE
jvm init bash --install         # 自动写入 ~/.bashrc
jvm completion powershell --install   # 重装 Tab 补全
```

## 其他

```powershell
jvm upgrade                 # 检查并更新 jvm 自身
jvm version                 # 显示 jvm 版本号
jvm help                    # 帮助（列出全部命令与 ls / rm / remove 别名）
jvm help install            # 查看单个命令的语法、选项与示例（-h / --help 同效）
```

拼错的子命令（如 `jvm instal`）不再打印整屏帮助，而是在 stderr 按编辑距离与唯一前缀给出「你是不是想: jvm ...」建议并提示运行 `jvm help`。

## Tab 补全

PowerShell 5.1/7+ 与 Git Bash 均支持智能补全：`jvm <TAB>` 补子命令（含 `ls` / `rm` / `remove` 别名）、`jvm use <TAB>` 补本地已装版本与 `--session` / `--reset`、`jvm install <TAB>` 补发行版前缀与 `--use` / `-u`（本地 zip 安装时路径槽让给 shell 默认文件补全）、`jvm exec <TAB>` 补已装版本（`--` 之后让位给要执行的命令）、`jvm update <TAB>` 补 `distro@大版本`、`jvm available <TAB>` 补 `-a` / `-m` / `-r` / `--json` 选项、`jvm list <TAB>` 补 `--json` / `--size`、`jvm current <TAB>` 补 `-s` / `--short`、`jvm outdated <TAB>` 补 `--json`、`jvm doctor <TAB>` 补 `--json` / `--fix` / `-y` / `--strict`、`jvm cache clean <TAB>` 补 `--older-than`。静默自举注入，零配置；补全内容有版本 token（当前 v14），升级 jvm 后自动刷新。
