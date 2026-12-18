---
title: 常见问题
description: jvm 使用中的常见问题与解答。
---

## 需要管理员权限吗？

**不需要。** junction 通过原生 syscall 创建（普通用户权限足够），注册表只写 `HKCU`（用户级），安装目录在 `%LOCALAPPDATA%` 下。

## IDE（IntelliJ / VS Code / Eclipse）怎么接入 jvm？

把 IDE 的 JDK / Java Home 指到全局 `current` junction，这样以后用 `jvm use` 切换版本，IDE 不用跟着改路径。用 `jvm home` 可直接打印完整路径：

```powershell
jvm home
# 示例输出: C:\Users\<你的用户名>\.jvm\current
```

- **IntelliJ IDEA / Android Studio**：在 Project Structure → SDKs 添加该路径作为 JDK；需要同时跑多个老项目且不想受全局切换影响时，把项目固定在各自精确目录（`%USERPROFILE%\.jvm\versions\<目录>`）即可，可用 `jvm list` 查看目录名
- **VS Code（Java 扩展）**：在 `settings.json` 里把 `java.jdt.ls.java.home` 指到 `jvm home` 输出的路径，或对多版本配置 `java.configuration.runtimes` 指向 `~/.jvm/versions/` 下对应子目录
- **Eclipse**：Window → Preferences → Java → Installed JREs → Add → Standard VM，Directory 填入 `jvm home` 打印出的路径

## 为什么 `jvm use` 或自动切换会影响其他终端与 IDE？

`jvm use` 和 `cd` 自动切换修改的是全局的 `~/.jvm/current` junction，所有终端和已启动 IDE **新拉起的构建/子进程** 都会读到切过去后的版本。

如果你只想在单个终端或单条命令里临时用某个版本，不影响别的窗口与 IDE：

```bash
jvm use 17 --session             # 仅在当前 PowerShell / Git Bash 会话生效，不动全局（jvm use --reset 退出）
jvm exec 17 -- mvn test          # 只在当前子进程注入 JDK 17，同样适合 CMD
```

若不想 `cd` 进目录时自动切换全局版本，可以关闭自动切换：

```powershell
$env:JVM_AUTOSWITCH = "0"        # 当前终端禁用
# 或在 ~/.jvm/config.toml 中设置 autoswitch = false 永久关闭
```

## 支持 CMD（cmd.exe）吗？

CMD **不支持** shell 自动集成（doskey 体验差）。jvm 本身在 CMD 里可用，但 `jvm use` 后当前 CMD 窗口的 `java` 不会立刻变——新开窗口即可。推荐用 PowerShell 或 Git Bash。

## 已装的 JDK 怎么升级？

```powershell
jvm outdated          # 先看哪些版本有新 patch
jvm update 21         # 升级 temurin 21：装最新 patch → 自动切换 → 清理旧目录
jvm update --all      # 或者一次升级全部落后的 (发行版, 大版本) 组
```

正在使用该组版本时升级会自动切换到新版；被进程占用删不掉的旧目录会跳过并提示稍后手动 `uninstall`。

## `jvm use` 后 java 没变？

1. 确认你重开过至少一次终端（让 PATH 和 shell 集成生效）
2. 跑 `jvm doctor` 做 14 项诊断，或直接 `jvm doctor --fix` 自动修复
3. 确认使用的是 PowerShell 或 bash（CMD 见上一条）

## 装好了但 `java -version` 还是旧版本怎么办？

通常是旧 JDK（如 Oracle / AdoptOpenJDK 安装包写入的系统目录或 `javapath`）在 `PATH` 里排在了 `~/.jvm/current/bin` 前面。按下面三步排查：

1. 运行诊断查看 `PATH 冲突` 与 `注册表 PATH 残留`：`jvm doctor`
2. 用 `--fix` 自动清理用户 PATH 里的旧 JDK 残留（如需确认会逐条提示）：`jvm doctor --fix`
3. 查看当前命令最终解析到了哪个 `java.exe`：

   ```bat
   where.exe java
   ```

   若最前面一行不是 `%USERPROFILE%\.jvm\current\bin\java.exe`，说明系统级（`HKLM`）`PATH` 里还有别的 JDK 目录，请在「系统环境变量」中把旧条目删除或移到后面，然后重开终端。

## 装了多个 JDK 时怎么确认当前正在用哪个？

三条命令分别对应不同视角：

```bash
jvm current        # 打印当前激活目录名并实际执行一次 java -version（另有 --short 快速模式）
jvm home           # 打印当前 JAVA_HOME 路径（单行，便于脚本引用）
jvm list           # 表格列出全部已安装版本，「状态」列标出当前版本
```

## 如何在 CI / 脚本里判断环境是否就绪？

用 `jvm doctor --strict`：存在未通过检查项时以退出码 `1` 结束，适合门禁。搭配 `--json` 时仍输出纯净 JSON 后再退出 `1`；搭配 `--fix` 时先修复并静默复检，再按复检结果判定退出码。

```powershell
jvm doctor --strict
jvm doctor --strict --json | jq -e '.ok'
```

不加 `--strict` 时检查失败退出码仍为 `0`，脚本请读 JSON 的 `ok` 字段。

## 国内下载慢 / 失败？

- Temurin 默认走清华镜像：下载前先探测镜像可用性，探测不通直接走官方源；镜像下来的文件损坏或被换过时，会自动改从官方源重新下载，两边都不对才报错。海外用户可在 config.toml 写 `mirror = "none"` 完全关闭镜像
- 下载支持断点续传（3 次指数退避重试 + HTTP Range），中断后重跑 `jvm install` 会接着下；连接停滞（对端不再传数据）30 秒自动中断重试，不会无限挂起
- 内网 / 代理环境可用本地包安装：`jvm install temurin@21.0.5+11 D:\jdk.zip`（手动下载后纳管，零网络）；也支持 `jvm install 21 --use` 安装后立即切换
- 安装脚本本身拉不动 GitHub 时，设置 `$env:JVM_INSTALLER_MIRROR` 指向镜像前缀，或改用安装包 / 便携版

## 公司代理下 `HTTPS_PROXY` 是否有效？

**有效**。jvm 的全部 HTTP 请求（foojay 版本查询、JDK 下载与校验和、自更新）均复用 Go 标准库的 `http.DefaultTransport`（即 `http.ProxyFromEnvironment`）：

- **读取环境变量**：`HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY`（Windows 下不区分大小写）
- **不自动读取 Windows 系统代理设置**（Internet 选项 / WinHTTP 代理不会生效）

在终端显式设置代理环境变量即可：

```powershell
$env:HTTPS_PROXY = "http://127.0.0.1:7890"
$env:NO_PROXY = "localhost,127.0.0.1"
jvm install 21
```

如果公司内网对某些仓库仍有限制或需先走浏览器鉴权下载，可直接把安装包下到本地再用双参数离线安装（全程零网络）。

## 杀软或 Windows Defender 拦截 `jvm.exe` / junction 怎么办？

`jvm` 由 Go 直接编译且不含签名，部分安全软件会对未签名新可执行文件或 NTFS junction 操作误报拦截。

1. 把 `jvm.exe` 所在目录与 `%USERPROFILE%\.jvm` 加入 Windows 安全中心排除项（以管理员 PowerShell 运行，注意替换实际目录）：
   ```powershell
   Add-MpPreference -ExclusionPath "$env:USERPROFILE\.jvm", (Split-Path (Get-Command jvm).Source)
   ```
2. 切换之后用诊断命令确认 junction 与 `java.exe` 可正常访问：`jvm doctor`

若企业安全策略彻底禁止普通用户创建 reparse point / junction，`jvm use` 会失败；此时只能联系 IT 放行或先用下载后的目录手动配环境变量。

## 安装时提示「没有官方校验和」是什么情况？

个别包官方确实没有提供校验和：Corretto 的历史版本（Amazon 的校验和索引只收每个大版本的最新 patch）与 Zulu 的少量老版本（JDK 9 全部、6–8 的部分版本等）。这类包仍会安装，但会明示「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」——以字节数与 zip 结构防截断、防损坏，防不了篡改。其余发行版 / 版本一律强制校验，校验和来源取不到（网络故障等）会直接报错，不会降级安装。

## 和 nvm-windows / jabba 有什么区别？

定位类似，jvm 的差异点：多发行版支持（`distro@` 语法）、当前终端即时生效、免管理员、国内镜像加速、项目级 `.jvmrc` 固定与自动切换、`jvm exec` 不动全局的一次性执行、`jvm outdated` / `jvm update` 升级检查与 patch 一键升级、`jvm doctor` 环境诊断与一键修复、下载缓存与本地包安装、Tab 智能补全。

## 不想让 cd 自动切版本，怎么关？

`~/.jvm/config.toml` 里写 `autoswitch = false`，或临时 `$env:JVM_AUTOSWITCH = "0"`。关掉后 `.jvmrc` 仍可用无参数 `jvm use` 显式读取。

## 会污染系统环境吗？

不会。只写 `HKCU\Environment`（用户级 PATH / JAVA_HOME），不碰 `HKLM`；JDK 全部放在 `~/.jvm/versions/` 下；shell 集成是 profile 里一段有标记的脚本块，可整段删除。

## 支持 Windows on ARM 吗？

**支持，且有 ARM64 原生版本。** ARM64 设备请下载 `jvm-windows-arm64-setup.exe`（或便携 zip；一键安装脚本会自动识别架构）。ARM64 版 jvm 默认下载 ARM64 原生 JDK：Microsoft 覆盖 11 / 16 / 17 / 21 / 25，Liberica 覆盖 13 个大版本，Zulu 覆盖 16–19 / 21 / 25 / 27，Temurin / Temurin EA 部分版本有（以实际查询为准）；Corretto、GraalVM、Dragonwell、Kona、Semeru 官方未发布 Windows ARM64 构建（选择时会明确报错并给出替代建议）。

也可以在 `~/.jvm/config.toml` 里设 `arch = "aarch64"`，或用 `$env:JVM_ARCH` 临时指定。

## 如何更新 jvm 自身？

```powershell
jvm upgrade
```

从 GitHub Release 拉取最新便携包，替换自身前做 SHA256 校验。jvm 启动时也会静默检查新版本（24h 节流），有更新会提示（输出到 stderr，不污染脚本的 stdout）。两者都只认正式版：预发布版（beta / rc）不会推送给用户，需要尝鲜请从 [Releases]({{ site.github_releases }}) 页手动下载。

不想启动时检查更新：在 `~/.jvm/config.toml` 写 `update_check = false`，或临时设置 `$env:JVM_NO_UPDATE_CHECK = "1"`；非交互终端及 `version` / `help` / `home` / `exec` 等命令会自动跳过检查。
