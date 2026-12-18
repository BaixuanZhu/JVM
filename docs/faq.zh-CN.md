# 常见问题 (FAQ)

[English](faq.md) | 简体中文

返回 [README](../README.md) · 查看 [命令参考](commands.zh-CN.md)

## IDE（IntelliJ / VS Code / Eclipse）怎么接入 jvm？

把 IDE 的 JDK / Java Home 指到全局 `current` junction，这样以后用 `jvm use` 切换版本，IDE 不用跟着改路径。用 `jvm home` 可直接打印完整路径：

```powershell
jvm home
# 示例输出: C:\Users\<你的用户名>\.jvm\current
```

- **IntelliJ IDEA / Android Studio**：在 Project Structure → SDKs 添加该路径作为 JDK；需要同时跑多个老项目且不想受全局切换影响时，把项目固定在各自精确目录（`%USERPROFILE%\.jvm\versions\<目录>`）即可，可用 `jvm list` 查看目录名：
  ```bash
  jvm list
  ```
- **VS Code（Java 扩展）**：在 `settings.json` 里把 `java.jdt.ls.java.home` 指到 `jvm home` 输出的路径，或对多版本配置 `java.configuration.runtimes` 指向 `~/.jvm/versions/` 下对应子目录。
- **Eclipse**：Window → Preferences → Java → Installed JREs → Add → Standard VM，Directory 填入 `jvm home` 打印出的路径。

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

## 杀软或 Windows Defender 拦截 `jvm.exe` / junction 怎么办？

`jvm` 本身由 Go 直接编译且不含签名，部分安全软件会对未签名新可执行文件或 NTFS junction 操作误报拦截。

1. 把 `jvm.exe` 所在目录与 `%USERPROFILE%\.jvm` 加入 Windows 安全中心排除项（以管理员 PowerShell 运行，注意替换实际目录）：
   ```powershell
   Add-MpPreference -ExclusionPath "$env:USERPROFILE\.jvm", (Split-Path (Get-Command jvm).Source)
   ```
2. 切换之后用诊断命令确认 junction 与 `java.exe` 可正常访问：
   ```bash
   jvm doctor
   ```

若企业安全策略彻底禁止普通用户创建 reparse point / junction，`jvm use` 会失败；此时只能联系 IT 放行或先用下载后的目录手动配环境变量。

## 公司代理下 `HTTPS_PROXY` 是否有效？

**有效**。经代码核实，jvm 的全部 HTTP 请求（foojay 版本查询、JDK 下载与校验和、自更新）均复用 Go 标准库的 `http.DefaultTransport`（即 `http.ProxyFromEnvironment`）：

- **读取环境变量**：`HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY`（Windows 下不区分大小写）。
- **不自动读取 Windows 系统代理设置**（Internet 选项 / WinHTTP 代理不会生效）。

在终端显式设置代理环境变量即可：

```powershell
$env:HTTPS_PROXY = "http://127.0.0.1:7890"
$env:NO_PROXY = "localhost,127.0.0.1"
jvm install 21
```

如果公司内网对某些仓库仍有限制或需先走浏览器鉴权下载，可直接把安装包下到本地再用双参数离线安装（全程零网络）：

```powershell
jvm install temurin@21.0.5+11 D:\downloads\OpenJDK21U-jdk_x64_windows_hotspot.zip
```

## 为什么 Temurin 默认走清华镜像？怎么关闭？

为加快国内下载速度，Temurin 默认使用清华大学 TUNA 开源镜像站（仅 Temurin 走镜像，其余发行版直连厂商官方源）。动手下载前 jvm 会先做一次 HEAD 探测，下载后还会做 zip 与校验和核对；镜像不通或文件内容异常时会自动回退到官方源。

如果你在海外或公司网络直连官方源更快，可随时关闭镜像：

```toml
# 编辑 ~/.jvm/config.toml
mirror = "none"
```

或在单次会话临时绕过镜像：

```powershell
$env:JVM_MIRROR = "none"
jvm install 21
```

## 为什么 CMD（命令提示符）里执行 `jvm use` 不会在当前窗口生效？

`cmd.exe` 没有类似 PowerShell `$PROFILE` 或 bash `~/.bashrc` 的启动脚本挂钩机制，doskey 宏也无法可靠地在命令返回后改写当前窗口的 `PATH` 与 `JAVA_HOME`。因此 `jvm` 只为 PowerShell 和 Git Bash 注入 shell 集成。

在 CMD 中有两个选择：

```bat
jvm use 21
:: 之后新开一个 CMD 窗口即可生效

:: 或不切全局、单次执行：
jvm exec 21 -- java -version
```

## 装好了但 `java -version` 还是旧版本怎么办？

通常是旧 JDK（如 Oracle / AdoptOpenJDK 安装包写入的系统目录或 `javapath`）在 `PATH` 里排在了 `~/.jvm/current/bin` 前面。按下面三步排查：

1. 运行诊断查看 `PATH 冲突` 与 `注册表 PATH 残留`：
   ```bash
   jvm doctor
   ```
2. 用 `--fix` 自动清理用户 PATH 里的旧 JDK 残留（如需确认会逐条提示）：
   ```bash
   jvm doctor --fix
   ```
3. 查看当前命令最终解析到了哪个 `java.exe`：
   ```bat
   where.exe java
   ```
   若最前面一行不是 `%USERPROFILE%\.jvm\current\bin\java.exe`，说明系统级（`HKLM`）`PATH` 里还有别的 JDK 目录，请在「系统环境变量」中把旧条目删除或移到后面，然后重开终端。

## 装了多个 JDK 时怎么确认当前正在用哪个？

三条命令分别对应不同视角：

```bash
jvm current   # 打印当前激活目录名并实际执行一次 java -version
jvm home      # 打印当前 JAVA_HOME 路径 (单行，便于脚本引用)
jvm list      # 表格列出全部已安装版本，「状态」列标出当前版本
```
