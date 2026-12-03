# Bootstrap Guard Guidelines

> `internal/app/bootstrap.go` 的启动自举易失位置守卫，以及 shell profile 写入侧
> （`shell.EnsureIntegration` / `doctor --fix` / `jvm init --install`）的共享判定契约。
> 2026-12-03 任务 `bootstrap-guard-volatile-dirs` 建立。

---

## Scenario: 易失 exe 不写用户 PATH / shell profile

### 1. Scope / Trigger

任何"把 exe 路径写进用户环境"的入口都必须先过 `app.ExeInVolatileDir()`：

- `main.go` 启动自举：`BootstrapEnabled()` → `env.EnsureUserPath()` + `shell.EnsureIntegration()`
- `shell.EnsureIntegration`（内部兜底，覆盖 `doctor --fix` 与未来调用方）
- `doctor.applyFixes` 的「shell 集成」「Tab 补全」修复项（`volatileFixSkip`）
- `jvm init <shell> --install`（`cmdInit`）

新增此类入口时不得自行拼路径判断，必须复用共享判定。

### 2. Signatures

```go
// internal/app/bootstrap.go
var Bootstrap = "on" // ldflags 注入; make build / make run 注入 off

func BootstrapEnabled() bool
func ExeInVolatileDir() bool
func bootstrapEnabled(exe, noBootEnv string, dirs []string) bool // 纯函数
func volatileDirs(tempDir, goTmpDir, goCache, userCacheDir string) []string
func goEnvFile() string
func goEnvFileDirs(file string) (goCache, goTmpDir string)
func exeInVolatileDir(exe string, dirs []string) bool
func isUnderDir(exe, dir string) bool
```

```go
// internal/shell/shell.go
func EnsureIntegration()                 // 易失 exe 时直接 return
func cmdInit(sh string, doInstall bool)  // --install + 易失 exe → app.Fail (退出 1)

// internal/doctor/doctor.go
func volatileFixSkip(name string, exeVolatile bool) bool
```

### 3. Contracts

**易失根集合**（`volatileDirs` 返回顺序固定，允许重复）：

1. `os.TempDir()`
2. `GOTMPDIR`（环境变量或 go env 文件）
3. `GOCACHE`（环境变量或 go env 文件；`off` 大小写不敏感跳过）
4. `{os.UserCacheDir()}\go-build`（默认构建缓存根；UserCacheDir 可用即无条件加入）

收集规则：TrimSpace、空跳过、相对路径 `filepath.Abs`（失败跳过）。

**取值优先级**（与 Go `cfg.Getenv` 一致）：环境变量（非空）> go env 文件 > 默认值。
`GOCACHE` / `GOTMPDIR` 在 `go run` 子进程里可能为空，不能只看环境变量。

**go env 文件**：`GOENV` 非空且不为 `off` 时用其值，否则
`{os.UserConfigDir()}\go\env`（Windows 为 `%AppData%\go\env`，注意与
`UserCacheDir` 的 `%LocalAppData%` 区分）。格式 `KEY=VALUE` 行，key 以 `A-Z`
开头，重复键末次生效，值原样（不展开变量/不去引号），行尾 `\r` 裁掉。

**路径比较**：8.3 短名展开（`GetLongPathName`）+ `filepath.Clean` + 小写；
包含判断为 `e == d || HasPrefix(e, d+"\\")`（防 `go-build2` 前缀误判）。

**判定顺序**（`bootstrapEnabled`）：
`JVM_NO_BOOTSTRAP` 非空 → 关；`Bootstrap == "off"` → 关；exe 为空 → 开；
exe 在任一易失根下 → 关；否则开。

**允许写入用户 PATH 的值**只有两类：`{Root}\current\bin`（Root 默认 `~/.jvm`，
`JVM_HOME` 为显式重定向）与非易失的自身 exe 目录（安装器 / 便携 zip / `go build`
产物的首次自注册）。`go build -o <任意目录>`、便携 zip、显式 `JVM_HOME` 属用户
主动选择，不是"未知/临时"，不在守卫范围（白名单模式未实现）。

**开关边界**：`ExeInVolatileDir` 只看位置，不看 `JVM_NO_BOOTSTRAP` /
`Bootstrap=off`——`make build` 产物不自动自举，但显式 `doctor --fix` /
`jvm init --install` 仍可写 profile。`BootstrapEnabled` 才包含 env/ldflags 两层开关。

### 4. Validation & Error Matrix

| 条件 | 行为 |
|------|------|
| `JVM_NO_BOOTSTRAP` 非空（含空白? 否，TrimSpace 后非空才命中） | 不自举（任何构建/位置） |
| `Bootstrap == "off"`（ldflags） | 不自举 |
| exe 为空（`os.Executable` 失败） | `BootstrapEnabled` 返回 true（不阻断）；`ExeInVolatileDir` 返回 false |
| exe 在易失根下 | 不自举；`EnsureIntegration` 直接返回；`doctor --fix` 打印「跳过 profile 写入」并 `continue`；`jvm init --install` 打印拒绝并退出 1 |
| `GOCACHE=off`（大小写） | 不作为根加入 |
| `GOTMPDIR` / `GOCACHE` 空值 | 跳过 |
| `os.UserCacheDir` / `os.UserConfigDir` 失败 | 跳过对应根，不 panic |
| `GOENV=off` | 不读 go env 文件 |
| go env 文件缺失/不可读 | 跳过，不报错 |
| 相对路径根 | `filepath.Abs` 展开；失败跳过 |
| exe 路径不存在 | `normalizePath` 回退 Clean+小写（可能漏判，属已知边界） |

### 5. Good / Base / Bad Cases

- **Good**：安装器/zip 装在 `Program Files` 或用户目录 → 首次运行自举，PATH 指向稳定目录。
- **Base**：仓库内 `go build` 产物（`D:\code\jvm\jvm.exe`）→ 仍自举（既定行为）；
  `make build`（Bootstrap=off）→ 不自动自举，但 `doctor --fix` / `jvm init --install`
  可写 profile（位置稳定）。
- **Bad（全部必须被拦截）**：
  - `go run` 冷缓存：`{Temp}\go-build<N>\b001\exe\jvm.exe`
  - `go run` 热缓存：`{UserCacheDir}\go-build\<2hex>\<64hex>-d\jvm.exe`
  - `go env -w GOCACHE=D:\cache` 后的热缓存：`D:\cache\<2hex>\<hash>-d\jvm.exe`
  - `GOTMPDIR=D:\tmp` 下的冷缓存
  - 把 jvm 解压/安装到系统 Temp（同样应拒绝写 PATH/profile）

### 6. Tests Required

单元（`internal/app/bootstrap_test.go`）：

- `TestIsUnderDir`：短/长名、大小写、正反斜杠、尾分隔符、前缀陷阱。
- `TestExeInVolatileDir`：热缓存默认根、自定义 GOCACHE、GOTMPDIR、安装目录、`go\bin`、空 exe。
- `TestBootstrapEnabled`：三层开关顺序 + 热/冷/自定义/持久化场景。
- `TestVolatileDirs`：顺序、`off`、空值、UserCacheDir 空、相对路径。
- `TestGoEnvFileDirs`：重复键、CRLF、注释/无效行/小写键、值原样、缺失文件、`off`。
- `TestCurrentVolatileDirs`：环境变量覆盖文件值、`GOENV=off`。

`internal/doctor/doctor_test.go`：

- `TestVolatileFixSkip`：仅「shell 集成」「Tab 补全」受易失 exe 影响。

集成（`scripts/integration-test.sh` 27g-27j）：

- 27g `go run` 冷/热缓存 ×2 → PATH/profile 不含 `go-build`。
- 27h `GOENV` 持久化 `GOCACHE` ×2 → PATH/profile 不含该缓存路径。
- 27i 易失副本 `init bash --install` → 非零退出 + 拒绝提示 + profile/PATH 未写。
- 27j 易失副本 `doctor --fix -y` → 输出「跳过 profile 写入」+ profile/PATH 未写。

验证命令：`make fmt && make vet && make test`、
`go test -race ./internal/app/ ./internal/doctor/`、`bash -n scripts/integration-test.sh`。

### 7. Wrong vs Correct

#### Wrong

```go
// 只看系统 Temp: go run 热缓存会漏判, 把构建缓存目录写进 PATH
func BootstrapEnabled() bool {
    exe, _ := os.Executable()
    return !strings.HasPrefix(strings.ToLower(exe), strings.ToLower(os.TempDir()))
}
```

#### Correct

```go
func BootstrapEnabled() bool {
    return bootstrapEnabled(currentExe(), os.Getenv("JVM_NO_BOOTSTRAP"), currentVolatileDirs())
}
// currentVolatileDirs = Temp + GOTMPDIR + GOCACHE + 默认 go-build
// (环境变量 > go env 文件 > 默认), profile 写入入口复用 ExeInVolatileDir()
```

---

## 常见坑

> **Warning**: `go run` 子进程里 `GOCACHE` 为空，即使热缓存 exe 就在
> `{UserCacheDir}\go-build` 下。必须自行拼默认根，不能只读环境变量。

> **Warning**: `go env -w GOCACHE=...` 写在 `%AppData%\go\env`，不进环境变量；
> 只查环境变量会漏掉这类持久化配置。`GOROOT/go.env` 不在本守卫解析范围
> （需要 go 安装路径，且通常不含这两个键）。

> **Warning**: 集成脚本的守卫用例必须先于首次 `doctor --fix`。第 29 步会先用稳定
> 路径的 dev 二进制写 profile 集成块；之后再跑 27j，`checkShellIntegration` /
> `checkCompletion` 已通过，`volatileFixSkip` 分支不会触发，断言必挂。

> **Warning**: `go test` 的测试二进制本身位于 Temp/构建缓存，`ExeInVolatileDir`
> 为真。测试不要依赖真实 `EnsureIntegration` 写 profile。

> **Warning**: 改自举跳过场景时同步 `main.go` 的跳过场景注释（系统 Temp /
> GOTMPDIR / GOCACHE / 构建缓存 / go env 持久化配置），避免注释过期。
