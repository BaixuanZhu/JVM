# jvm — Windows 上的 JDK 版本管理器

[English](README.en.md) | 简体中文

jvm 用来在 Windows 上安装和管理多个 JDK，切换版本不需要管理员权限。支持 Temurin、Corretto、Microsoft、Zulu、Liberica、GraalVM、Dragonwell、Kona、Semeru。

各发行版的版本元数据来自 [foojay Disco API](https://github.com/foojayio/discoapi)，感谢 foojay。

<!-- 待补：`jvm use 21` 之后 `java -version` 变化的 GIF -->

## 和其他方式的对比

| 方式 | 说明 |
|---|---|
| 手动改 `JAVA_HOME` | 每次切换都要重开终端和 IDE |
| sdkman | 只能在 bash 里用；WSL 里装的 JDK，Windows 上的 IDE 用不了 |
| jabba | 已停止维护 |
| Chocolatey / Scoop | 可以装多个版本，切换要手动操作 |
| `setx` 改 `PATH` | `PATH` 超过 1024 字符的部分会被截断 |
| jvm | 切换只需改一个 junction；当前终端立即生效，新终端自动生效，不需要管理员权限 |

## 安装

```powershell
iwr -useb "https://raw.githubusercontent.com/BaixuanZhu/JVM/main/install.ps1" | iex
```

装完重开一次终端。要求 Windows 10 以上，不需要管理员权限，也不需要 Go 环境。

安装包和便携版在 [Releases](https://github.com/BaixuanZhu/JVM/releases) 下载。

## 用法

```bash
jvm install 21              # 安装 Temurin JDK 21 的最新版本
jvm install 21.0            # 也支持点分前缀或 lts / latest 关键字
jvm use 21                  # 切换到 21，当前终端立即生效
jvm install corretto@21     # 安装其他发行版，写成 distro@版本
```

不带前缀时默认是 Temurin。

在项目根目录放一个 `.jvmrc`，写上要用的版本号，之后执行不带参数的 `jvm use`，jvm 会从当前目录向上查找这个文件。也支持 `.java-version`、`.tool-versions`（asdf / mise）和 `.sdkmanrc`。

完整命令参考、`--json` 输出与配置项见 [docs/commands.zh-CN.md](docs/commands.zh-CN.md)，常见问题排查见 [docs/faq.zh-CN.md](docs/faq.zh-CN.md)。

## 工作原理

```
~/.jvm/
  versions/                 各个版本的安装目录
    temurin-21.0.12+8/
    corretto-21.0.12.8.1/
  current/                  junction，指向当前使用的版本
  config.toml
```

`PATH` 和 `JAVA_HOME` 在安装时写入，分别指向 `~/.jvm/current/bin` 和 `~/.jvm/current`，之后不再改动。切换版本就是把 `current` 重新指向另一个版本目录，所以新开的终端直接使用新版本。

已经打开的终端靠 shell 集成更新：jvm 会在 PowerShell 的 `$PROFILE` 和 `~/.bashrc` 里加一个包装函数，执行 `jvm use` 后在当前会话里刷新 `JAVA_HOME` 和 `PATH`。

> 注意：`jvm use` 与 `cd` 自动切换改的都是同一个**全局** `current` junction，因此会影响所有已打开终端以及已启动 IDE 后续新拉起的子进程。若只希望在**当前终端**临时切换，请用 `jvm use <版本> --session`（用 `jvm use --reset` 退出）；单条命令临时运行请用 `jvm exec <版本> -- <命令>`；需要禁用 `cd` 自动切换可在配置中设 `autoswitch = false` 或设环境变量 `JVM_AUTOSWITCH=0`。

## 支持的发行版

| 发行版 | 前缀 | Windows ARM64 |
|---|---|---|
| Eclipse Temurin | `temurin`（默认） | 部分 |
| Temurin 早期访问版 | `temurin-ea` | 部分 |
| Amazon Corretto | `corretto` | 无 |
| Microsoft Build of OpenJDK | `microsoft` | 有 |
| Azul Zulu | `zulu` | 有 |
| BellSoft Liberica | `liberica` | 有 |
| Oracle GraalVM | `graalvm` | 无 |
| Alibaba Dragonwell（Standard） | `dragonwell` | 无 |
| Tencent Kona | `kona` | 无 |
| IBM Semeru（OpenJ9） | `semeru` | 无 |

## 构建

需要 Go 1.26+ 和 GNU Make。

```bash
make build       # 生成 dist/<arch>/jvm.exe（开发构建，不改 PATH 和 profile）
make build-dist  # 发行构建，保留启动自举
make installer   # NSIS 安装包，需要 scoop install nsis
```

发版产物由 GoReleaser 生成。推一个 `v*` 标签会触发工作流。`vX.Y.Z-beta.N` 或 `-rc.N` 标签发出来的是 GitHub 的预发布版；`jvm upgrade` 只认正式版，预发布版请从 Releases 页手动下载安装。

## 许可

[MIT](LICENSE)
