---
title: 配置与原理
description: jvm 的配置文件、目录结构与切换原理。
---

## 工作原理

```
~/.jvm/
  versions/               ← 解压后的 JDK（{distro}-{版本} 命名；可用 install_dir 重定向）
    temurin-21.0.12+8/
    corretto-21.0.12.8.1/
  cache/                  ← 安装包 zip 缓存（重装免重下；jvm cache clean 清空）
  current/                ← junction，指向当前选中的版本
    bin/java.exe ...
  config.toml             ← 用户配置（可选，默认不存在）
  auto-state              ← 项目版本文件自动切换前的手动版本记录（可选存在）
```

- **PATH** 永远指向 `~/.jvm/current/bin`（只配置一次）
- **JAVA_HOME** 永远指向 `~/.jvm/current`
- 切换版本 = 重建 `current` 这个 junction 的指向
- 因为 PATH 没变，**任何新终端自动用新版本，无需刷新环境变量**

当前终端即时生效则靠 shell 集成函数：`jvm use` 调用真正的 `jvm.exe` 后，由 wrapper 函数在会话内刷新 `JAVA_HOME` 和 `PATH`（子进程改不了父 shell 环境，靠函数绕过）。

### 会话级切换

`jvm use <版本> --session` 不动全局 junction 与注册表，而是由 shell 集成函数（v4+）在当前会话设置 `JVM_SESSION_HOME` 并刷新 `JAVA_HOME` / `PATH`；子进程可继承，关闭终端自动失效，`jvm use --reset` 提前退出覆盖。`current`（优先反映并标注全局版本）、`exec`（无参兜底按 `.jvmrc` > `JVM_SESSION_HOME` > `current`）与 `doctor` 均识别会话覆盖；显式全局 `jvm use` 会清掉会话覆盖。

## 项目版本文件自动切换

shell 集成（当前 v5）在每次出提示符前检查当前目录链上的版本固定文件（双层缓存，目录与命中的 rc 文件未变时零开销）。除原生 `.jvmrc` 外，还兼容 `.java-version`、`.tool-versions`（asdf / mise）与 `.sdkmanrc`（sdkman）；同一目录多文件并存时按 `.jvmrc` > `.java-version` > `.tool-versions` > `.sdkmanrc` 优先级取用，不含 Java 版本信息的文件视为未命中：

- cd 进含上述任一版本文件的目录 → 自动执行 `jvm use --auto` 切到该版本，切换前的手动版本记入 `~/.jvm/auto-state`
- 在多个含版本文件的项目间移动 → 逐个切换，基线不变
- cd 到无版本文件的目录 → 自动恢复切换前的手动版本
- 显式 `jvm use <版本>` = 新的手动基线（清掉待恢复状态），不会被自动恢复覆盖
- 处于 `use --session` 会话级覆盖时，cd 自动切换不会覆盖当前终端的 `JAVA_HOME` / `PATH`
- 版本文件指向未安装版本 → 一行警告提示 `jvm install`，不刷屏

外来生态文件的版本号常不含 build 号，jvm 会先精确匹配，失败后降级为该大版本组内已安装的最新版；`.jvmrc` 自身与显式命令参数支持大版本、点分数字前缀与完整版本号，前缀未命中时不降级；`lts` / `latest` 关键字仅限 `jvm install` 使用。`jvm pin` 只写 `.jvmrc`。

仅 PowerShell 与 Git Bash 支持自动切换（CMD 用户用无参数 `jvm use` 显式读取）。

## 配置文件（可选）

jvm 默认用清华镜像源下载 Temurin 安装包（版本元数据统一取自 foojay Disco API，安装包与校验和仍来自各厂商官方来源），**目标架构跟随 jvm 二进制本身**（x64 版下 `x64` JDK，ARM64 版下 `aarch64` JDK），项目版本文件自动切换默认开启。如需更改，在 `~/.jvm/config.toml` 写：

```toml
# 下载镜像源（默认清华 TUNA，仅 Temurin 走镜像）。海外用户可改成官方或其他镜像，
# 或写 "none" 完全关闭镜像、直连官方源。
mirror = "https://mirrors.tuna.tsinghua.edu.cn/Adoptium"

# 目标架构（默认跟随 jvm 二进制架构；也接受别名 amd64 / arm64）。
arch = "aarch64"

# 项目版本文件自动切换（默认 true，关掉后 cd 不再自动切换）。
autoswitch = false

# 启动静默检查新版本（默认 true；设为 false 彻底关闭，不读写缓存也不请求 GitHub）。
update_check = true

# JDK 数据目录重定向（默认空 = ~/.jvm）。把 versions/ 与 cache/ 挪到其他盘，
# 适合 C 盘空间紧张的场景；控制面（本文件、current junction、注册表 PATH）
# 留在 ~/.jvm 不动。已装版本需手动搬到新目录，doctor 检测到旧目录有版本会提示。
install_dir = "D:\\jdks"
```

各发行版的 Windows ARM64 构建支持：

| 发行版 | Windows ARM64 | 说明 |
|--------|---------------|------|
| Temurin | ⚠️ 部分版本 | 官方覆盖不全（当前如 21 / 23 有，17 / 25 暂无），以实际查询为准 |
| Temurin EA | ⚠️ 同 Temurin | 早期访问版覆盖随上游滚动 |
| Microsoft | ✅ 11 / 16 / 17 / 21 / 25 | 均有 ARM64 构建 |
| Zulu | ✅ 部分版本 | 当前覆盖 16–19 / 21 / 25 / 27 |
| Liberica | ✅ 覆盖 13 个大版本 | 含非 LTS，覆盖面最广 |
| Corretto | ❌ 没有 | 官方未发布；`arch=aarch64` 时会明确报错并建议改用 Temurin / Microsoft |
| GraalVM | ❌ 没有 | Oracle 官方无 Windows ARM64 构建；会明确报错并建议改用 Temurin / Microsoft |
| Dragonwell | ❌ 没有 | 官方无 Windows ARM64 构建；会明确报错并建议改用 Temurin / Microsoft |
| Kona | ❌ 没有 | 官方无 Windows ARM64 构建；会明确报错并建议改用 Temurin / Microsoft |
| Semeru | ❌ 没有 | 官方无 Windows ARM64 构建；会明确报错并建议改用 Temurin / Microsoft |

也可用环境变量临时覆盖（优先级高于配置文件）：

```powershell
$env:JVM_MIRROR = "https://your.mirror/Adoptium"
$env:JVM_ARCH = "aarch64"
$env:JVM_AUTOSWITCH = "0"       # 临时关闭项目版本文件自动切换
$env:JVM_NO_UPDATE_CHECK = "1"  # 临时关闭启动更新检查
$env:JVM_INSTALL_DIR = "D:\jdks"
jvm install 21
```

优先级：**环境变量 > 配置文件 > 默认值**。不配置则全部用默认值，无需创建文件。

启动更新检查只认正式版；stderr 不是交互终端（重定向、管道、CI）以及 `version` / `help` / `-h` / `home` / `exec` / `completion` / `init` / `use --auto` 自动跳过（不请求 GitHub 也不读写 `update-check.json`）。

## 设计决策

| 问题 | 选择 | 原因 |
|------|------|------|
| 切换机制 | Windows junction (reparse point) | 免管理员权限、新终端也生效 |
| junction 创建 | 原生 `FSCTL_SET_REPARSE_POINT` (syscall) | 不调用 cmd.exe，无注入面 |
| 当前终端生效 | 启动时自动注入 shell wrapper 函数 | 子进程改不了父 shell 环境 |
| 会话级切换 | shell 集成函数设置 `JVM_SESSION_HOME` 并刷新本会话 `JAVA_HOME` / `PATH` | 不改全局 junction / 注册表，子进程可继承 |
| 项目版本文件自动切换 | 包装 `prompt` (PS) / 挂 `PROMPT_COMMAND` (bash) + 双层缓存 | 出提示符前自然触发，目录与 rc 未变时零开销 |
| 启动更新检查 | 24h 节流静默查询 GitHub，可 `update_check = false` 关闭 | 落后才提示且只认正式版，离线环境可关 |
| PATH 持久化 | 注册表 `HKCU\Environment` + 广播 `WM_SETTINGCHANGE` | 不用 setx（会截断长 PATH） |
| 版本元数据 | foojay Disco API 单一数据源 | 各发行版统一查询层，减少厂商 API 差异 |
| 下载源 | Temurin 清华镜像优先 → 官方 CDN 回退（先探测镜像，`mirror = "none"` 可关闭） | 国内快，且官方兜底 |
| 安全校验 | 下载强制按官方哈希校验（SHA256 / SHA1 / MD5），无校验和的包明示警告 | 损坏/篡改即报错中止 |
| 下载稳健性 | 断点续传 + 读停滞看门狗（30 秒无数据自动中断重试） | 半死连接不会无限挂起 |
| JDK 存储 | `~/.jvm`（数据面可经 `install_dir` 重定向到其他盘） | 控制面与数据面分离，重定向不动注册表 |
| 安装包缓存 | zip 留存 `cache/`，命中校验后复用 | 卸载重装免重新下载 |
