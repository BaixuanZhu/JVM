# go run 执行位置与自举污染取证

> 调研日期：2026-12-03 · 环境：Windows 11 26200（10.0.22631）、Go 1.27.4 windows/amd64、Git Bash

## 结论

`go run` 的执行位置有两种，现行守卫只拦住了第一种：

| 场景 | 可执行文件位置 | 现行守卫（仅比 `os.TempDir()`） |
|------|----------------|-------------------------------|
| 冷缓存（首次构建） | `{Temp}\go-build<N>\b001\exe\jvm.exe` | ✅ 拦截（`normalizePath` 会展开 8.3 短名） |
| 热缓存（缓存命中，直接复用构建产物） | `{UserCacheDir}\go-build\<2位hex>\<64位hash>-d\jvm.exe` | ❌ **漏判**，不在 Temp 下 |

热缓存场景下启动自举会把易失的构建缓存目录写进用户 `PATH`；若 shell 集成块缺失或版本 token 过期，`shell.EnsureIntegration` 还会把该路径硬编码写入 `$PROFILE` / `~/.bashrc`。构建缓存被 Trim/清理后，这些注册项即成为死条目。

## 实验复现

临时程序（放在 `%TEMP%\jvm-guard-experiment\main.go`）打印 `os.Executable()`、`GOCACHE`、`GOTMPDIR`、`os.UserCacheDir()`、`os.TempDir()`，连续执行两次 `go run main.go`：

```
=== run 1（冷缓存）===
exe=C:\Users\ZBXCOM~1\AppData\Local\Temp\go-build1938851768\b001\exe\main.exe
GOCACHE=""
GOTMPDIR=""
UserCacheDir=C:\Users\zbxComputer\AppData\Local
TempDir=C:\Users\ZBXCOM~1\AppData\Local\Temp

=== run 2（热缓存）===
exe=C:\Users\zbxComputer\AppData\Local\go-build\55\55a5bc15496639f5db103a47c533dacd66cfe6df1460e956bfe916c4b3b142e9-d\main.exe
GOCACHE=""
GOTMPDIR=""
UserCacheDir=C:\Users\zbxComputer\AppData\Local
TempDir=C:\Users\ZBXCOM~1\AppData\Local\Temp

=== go env ===
GOCACHE=C:\Users\zbxComputer\AppData\Local\go-build
go version go1.27.4 windows/amd64
```

关键点：

1. **子进程里 `GOCACHE` 环境变量为空**，与 cmd/go 源码注释（"cmd/go/main.go explicitly sets GOCACHE so that subprocesses will inherit it"）容易误读的方向相反——被继承的是构建子进程，`go run` 启动的目标程序拿不到。所以不能只靠读环境变量判断，必须自行计算默认构建缓存根 `os.UserCacheDir()\go-build`。
2. 热缓存路径形如 `{缓存根}\<2位hex>\<64位hash>-d\<name>.exe`，与本次清理掉的 5 条历史死条目完全同构（见下）。
3. 冷缓存路径含 8.3 短名（`ZBXCOM~1`），`normalizePath` 经 `GetLongPathName` 展开后与 `os.Executable()` 的长名一致，现行守卫因此对冷缓存有效。
4. 前序实验（本会话较早时）另验证：设置 `GOTMPDIR` 后，冷缓存 exe 落在 `{GOTMPDIR}\go-build<N>\b001\exe\`，且 `GOTMPDIR` 会被子进程继承。

## Go 源码依据（Go 1.27.4，`GOROOT=G:\Scoop\apps\go\current`）

- `src/cmd/go/internal/cache/default.go:74-94` — `DefaultDir()`：`GOCACHE` 未设置时默认 `filepath.Join(os.UserCacheDir(), "go-build")`；`GOCACHE` 非空时改用该值（`"off"` 在 `initDefaultCache` 另有语义，不是目录）。
- `src/cmd/go/internal/work/action.go:298` — 冷构建临时根：`os.MkdirTemp(cfg.Getenv("GOTMPDIR"), "go-build")`，未设 `GOTMPDIR` 时落到系统 Temp。
- `src/cmd/go/internal/cache/cache.go:454` — 只把 `-a` / `-d` 结尾的目录当作合法缓存条目；`-d` 目录即 `go run` 直接执行的产物目录。

## 历史污染证据

2026-12-02 清理用户 PATH 时删除的 5 条死条目（备份：`%TEMP%\path-backup\HKCU-Path-20261202-234834.txt`），全部为热缓存布局：

```
C:\Users\zbxComputer\AppData\Local\go-build\69\69ab40c2...-d
C:\Users\zbxComputer\AppData\Local\go-build\4c\4c9c3290...-d
C:\Users\zbxComputer\AppData\Local\go-build\3b\3b71feb5...-d
C:\Users\zbxComputer\AppData\Local\go-build\a5\a5ed591b...-d
C:\Users\zbxComputer\AppData\Local\go-build\7a\7a8adb05...-d
```

清理后 PATH 32 → 27 条，当前已无 `go-build` 条目（2026-12-03 复查）。

## 影响面（为什么必须在自举入口修）

`main.go` 的自举链路在 `app.BootstrapEnabled()` 为真时执行：

1. `env.EnsureUserPath()`（`internal/env/env.go:228`）：把 `filepath.Dir(os.Executable())` 追加进 `HKCU\Environment\PATH`。热缓存 → PATH 死条目。
2. `shell.EnsureIntegration()`（`internal/shell/shell.go:42`）：把 `os.Executable()` 硬编码进 PowerShell / bash 集成脚本（`psScript`/`bashScript` 的 wrapper），在 profile 缺块或 token 过期时由 `ensureBlockVersioned` 重写。热缓存 → profile 指向易失 exe，且比 PATH 更难清理（用户无感）。

当前本机 profile 指向 `D:\Program Files\jvm\jvm.exe`（正式安装位置），未被污染；这属于"还没踩到"，不是不会踩到。

## 现行守卫实现（`internal/app/bootstrap.go`）

- `BootstrapEnabled()`：取 `os.Executable()` + `JVM_NO_BOOTSTRAP` + `os.TempDir()`，交给纯函数 `bootstrapEnabled(exe, noBootEnv, tempDir)`。
- 判定顺序：`JVM_NO_BOOTSTRAP` 非空 → 关；`Bootstrap == "off"`（ldflags）→ 关；exe 为空 → 开；exe 在 Temp 下 → 关。
- 路径比较：`normalizePath`（8.3 短名展开 + `filepath.Clean` + 小写）+ `isUnderTemp`（根相同或以 `根\` 开头）。
- 现有测试：`bootstrap_test.go` 的 `TestIsUnderTemp` / `TestBootstrapEnabled` 已覆盖冷缓存、大小写、正斜杠、前缀陷阱（`Temp2`）、安装目录、开发目录；**没有热缓存行**。

## 约束与边界（实现时必须保持）

- 判定是纯函数、显式参数、表驱动可测；`Bootstrap` var 例外与 `Version` 同惯例。
- 真实安装目录（`D:\Program Files\jvm`）、`go install` 的 `~\go\bin`、源码 `go build` 产物（`D:\code\jvm\jvm.exe`）必须保持自举。
- `make build`/`make run` 的开发产物仍由 ldflags `Bootstrap=off` 关闭，本改动不改变该层。
- 不做路径字符串模糊匹配（如"包含 `\go-build\`"）：会误伤真实目录，且识别不了自定义 `GOCACHE`/`GOTMPDIR`。
- 不用子进程 `go env GOCACHE`：依赖 PATH 中的 go、有启动开销，且本问题的关键正是子进程拿不到 GOCACHE。
- 范围外：civitai-cli 仓库的同款守卫（独立仓库）；doctor 对历史缓存残留的自动清理（历史条目已人工清完，可另开任务）；发版节奏由用户另行决定。

## 附：持久化 PATH / profile 写入点全量清点（2026-12-03）

为回答「还有哪些地方可能把易失路径写进 PATH」，对 Go 代码、安装脚本、shell 集成逐处排查：

| 写入点 | 写入值 | 能否写入易失路径 |
|--------|--------|------------------|
| `env.EnsureUserPath`（仅 main 自举调用） | `filepath.Dir(os.Executable())` | **能**——本次修复对象；热缓存 `go run` 时 exe 目录即构建缓存 `-d` 目录 |
| `env.EnsureCurrentInPath`（`jvm use` / `use --auto` / `doctor --fix` 的「用户 PATH」） | `{paths.Root}\current\bin`，Root = `JVM_HOME` 或 `~/.jvm` | 正常使用不能；仅当显式 `JVM_HOME` 指向 Temp/缓存目录时（CI 隔离用法，一次性 runner；AGENTS.md 已注明集成测试 `use` 会写 runner 注册表） |
| `env.RemoveFromUserPath`（`doctor --fix` 残留清理） | 只删不加 | 不能 |
| `env.Persist("JAVA_HOME", paths.CurrentLink)`（`use` / `doctor --fix`） | `{Root}\current` | 同上受 `JVM_HOME` 影响；写的是 JAVA_HOME，不是 PATH |
| `install.ps1` / `installer/jvm.nsi` | 不直接写 PATH；执行 `{InstallDir}\jvm.exe version` 触发 bootstrap | 默认安装目录固定（`%LOCALAPPDATA%\Programs\jvm`，NSIS 另可复用历史 InstallDir）；仅当用户显式把 `-InstallDir` 指向 Temp |
| `shell.EnsureIntegration`（profile 集成块） | 把 `os.Executable()` 硬编码进 PS / bash 脚本 | **能**——bootstrap 链路已被守卫拦住，但 `doctor --fix`（shell 集成 / Tab 补全失败项）与 `jvm init <shell> --install` **不经过** `BootstrapEnabled`，热缓存 `go run` 下会把缓存 exe 路径写进 `$PROFILE` / `~/.bashrc` |
| `jvm completion <shell> --install` | 纯补全脚本，不含 exe 路径 | 不能 |
| `jvm exec` | 只改子进程环境，不落盘 | 不能 |

结论：

- **PATH 侧**：唯一会写入「exe 自身目录」的是 `EnsureUserPath`，本任务的守卫修复可完全覆盖（冷/热缓存、`GOTMPDIR`、`GOCACHE`）。`EnsureCurrentInPath` 写的是控制面 `current/bin`，不设 `JVM_HOME` 时不是易失位置。
- **profile 侧（相邻风险，不属于 PATH）**：`doctor --fix` 与 `jvm init --install` 仍可能把 go-build 缓存路径固化进 shell 配置。当前本机 profile 指向正式安装路径，未触发。2026-12-03 已确认**纳入本任务**：新增共享 `app.ExeInVolatileDir()`，`shell.EnsureIntegration` / `doctor --fix` / `jvm init --install` 复用同一判定。

## 补充实验：go env 持久化配置可绕过环境变量检查（2026-12-03）

`go env -w GOCACHE=...` 的值保存在 go env 文件（默认 `%APPDATA%\go\env`，可用 `GOENV` 重定向，`GOENV=off` 关闭），**不会**出现在子进程的环境变量里。用 `GOENV` 指向临时文件复现（不改本机 go 配置）：

```
GOENV=...\goenv   # 内容: GOCACHE=...\jvm-guard-experiment\cache
run 1: exe=...\Temp\go-build3841815046\b001\exe\main.exe
run 2: exe=...\jvm-guard-experiment\cache\55\55a5...-d\main.exe
GOCACHE=""   （两次子进程均为空）
```

结论：只查环境变量会漏掉 go env 文件里的 `GOCACHE` / `GOTMPDIR`，热缓存 exe 可以落在任意持久化配置的目录下。Go 的取值优先级是 `os.Getenv` > go env 文件 > 默认值（`src/cmd/go/internal/cfg/cfg.go` 的 `Getenv`）；文件为 `KEY=VALUE` 行，重复键后者生效（`readEnvFile`），`go env -w` 直接写 `key=val` 不加引号（`envcmd.updateEnvFile`）。本机默认 GOENV 为 `C:\Users\zbxComputer\AppData\Roaming\go\env`，当前内容只有 `GO111MODULE/GOPROXY/GOSUMDB`，未持久化 GOCACHE/GOTMPDIR。

边界说明：

- `go build -o <任意目录>`、便携 zip 解压到用户选定目录、`JVM_HOME=<任意目录>`（CI 隔离）属于**用户显式选择**的稳定位置，不属于"未知/临时"；其中 `JVM_HOME` 由 `EnsureCurrentInPath` 写入 `{Root}\current\bin`，是显式重定向语义。
- "系统 PATH" 在本项目中指 `HKCU\Environment\PATH`（用户级）；项目从不写 `HKLM` 机器级 PATH。

**决策（2026-12-03，用户确认）**：采用推荐方案——把 go env 文件中的 `GOCACHE` / `GOTMPDIR` 并入易失根集合（优先级：环境变量 > 文件 > 默认），保留便携 zip / `go build -o` 的用户选定目录首次自注册与 `JVM_HOME` 显式重定向；不采用白名单模式。

## 集成测试可行性（2026-12-03）

- integration job（`.github/workflows/ci.yml`）在 windows-latest 上 `setup-go` + `make build`，脚本可直接 `go run .`；源码默认 `Bootstrap=on`，用 `JVM_NO_BOOTSTRAP=`（空串）覆盖 job 级 `JVM_NO_BOOTSTRAP=1` 即可测第三层守卫。
- `JVM_HOME` 指向 `runner.temp`，`go run` 的 exe 落在 runner 的 Temp（冷缓存）与 `%LocalAppData%\go-build`（热缓存）——正是要测的易失位置。
- `jvm upgrade` 会下载并替换 `dist/<arch>/jvm.exe`，守卫用例必须排在升级用例之前。
- `run_fail` 辅助函数只作用于全局 `$JVM`；易失副本用例需内联捕获退出码（脚本已有 graalvm 38a 先例）。
- 不改 `ci.yml`：Go 与 `make build` 已就绪，新增用例纯脚本内实现。
