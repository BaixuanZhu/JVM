# 技术设计：自举守卫的易失目录判定

## 1. 现状与目标

现状（`internal/app/bootstrap.go`）：

```
BootstrapEnabled()
  └─ bootstrapEnabled(exe, JVM_NO_BOOTSTRAP, os.TempDir())
       ├─ env / ldflags 两票否决
       └─ isUnderTemp(exe, tempDir) —— 唯一的位置判定
```

问题：位置判定只有 Temp 一个根，而 `go run` 的 exe 位置由 Go 工具链决定，至少有三层来源：

1. 冷缓存：`{Temp}\go-build<N>\b001\exe\`（或 `GOTMPDIR` 下）——环境变量可见；
2. 热缓存：`{GOCACHE}\<2位hex>\<64位hash>-d\`——`GOCACHE` 环境变量可能为空；
3. **持久化配置**：`go env -w GOCACHE=...` 写入 go env 文件，不进环境变量。

只查环境变量 + 默认缓存根会漏掉第 3 层（实测见 research）。污染有两条链路：

- `env.EnsureUserPath` 把 exe 目录写进用户 PATH；
- `shell.EnsureIntegration` 把 exe 路径硬编码进 `$PROFILE` / `~/.bashrc`。

第二条链路还有两个**绕过 bootstrap** 的入口：`doctor --fix` 的「shell 集成」「Tab 补全」修复项，以及 `jvm init <shell> --install`。

目标：易失根集合覆盖上述三层来源；判定暴露为 `app.ExeInVolatileDir()`，让 bootstrap 与 profile 写入入口共用。允许写入用户 PATH 的值仅限 `{Root}\current\bin` 与非易失的自身 exe 目录（见 PRD Goal）。

调用方范围已确认：`BootstrapEnabled` 只被 `main.go:58` 调用；`bootstrapEnabled` / `isUnderTemp` / `normalizePath` 均为包内未导出符号，仅 `bootstrap_test.go` 引用。`internal/shell` 与 `internal/doctor` 都已 import `jvm/internal/app`，复用共享判定不会产生循环依赖。

## 2. 判定契约

### 2.1 易失根集合（`volatileDirs`）

```go
// volatileDirs 汇总不应触发自举的易失目录:
// 系统 Temp、GOTMPDIR、自定义 GOCACHE 与默认构建缓存根 {UserCacheDir}\go-build。
// 收集规则:
//   - 去空白后为空 → 跳过
//   - GOCACHE 为 "off" (大小写不敏感) → 跳过, 它不是目录
//   - 相对路径经 filepath.Abs 按当前工作目录展开, 失败则跳过
//   - UserCacheDir 为空 (获取失败) → 不加入默认缓存根
// 返回顺序固定 (Temp → GOTMPDIR → GOCACHE → 默认缓存根), 允许重复, 判定不受影响。
func volatileDirs(tempDir, goTmpDir, goCache, userCacheDir string) []string
```

要点：

- **默认缓存根无条件加入**（只要 `UserCacheDir` 可用），即使 `GOCACHE` 已设置。理由：默认根就是历史污染源；缓存目录本就不该放可执行文件，保守覆盖没有实际误伤面。
- **GOCACHE 默认值不读环境变量判断**：实测 `go run` 子进程 `GOCACHE` 为空，必须自行拼 `{UserCacheDir}\go-build`。
- 不做去重：重复根只多一次前缀比较，无副作用；去重反而要额外归一化。

### 2.2 go env 文件解析（`goEnvFile` / `goEnvFileDirs`）

`go env -w` 把值写进 go env 文件，**不导出为环境变量**。文件位置与 Go 的 `cfg.EnvFile()` 一致：

```go
// goEnvFile 返回用户 go env 文件路径: GOENV 非空且不为 "off" 时用 GOENV,
// 否则 {os.UserConfigDir()}\go\env; GOENV=off / UserConfigDir 失败返回 ""。
func goEnvFile() string

// goEnvFileDirs 解析 go env 文件中的 GOCACHE / GOTMPDIR (go env -w 持久化配置)。
// 格式与 Go 的 readEnvFile 一致: KEY=VALUE 行, 重复键最后一行为准,
// 值原样返回 (不做引号/变量展开); 文件缺失/不可读/无效行静默跳过。
// CRLF 行尾的 \r 会被裁掉, 避免手工编辑过的文件把 \r 带进路径。
func goEnvFileDirs(file string) (goCache, goTmpDir string)
```

实现规则：

- `strings.Cut(line, "=")`；key 必须以 `A-Z` 开头（与 Go 的 `readEnvFile` 一致，忽略注释/空行/非法行）。
- 只关心 `GOCACHE` / `GOTMPDIR` 两个键；最后一次出现生效。
- 不读 `$GOROOT/go.env`：解析它需要先定位 GOROOT（依赖 `go` 二进制），而该文件通常不设置 GOCACHE/GOTMPDIR。作为已知边界写入文档。
- 不处理引号：Go 的 `readEnvFile` 也不去引号，`go env -w` 写入的是裸 `key=val`；手工加引号会被两边同样当作字面字符。

### 2.3 纯判定核心与共享导出

```go
// exeInVolatileDir 判断 exe 是否位于任一易失目录 (exe 为空视为否)。
func exeInVolatileDir(exe string, volatileDirs []string) bool

// 任一条件命中即关闭: JVM_NO_BOOTSTRAP 非空、Bootstrap=="off"、
// exe 位于任一易失目录下。exe 定位失败 ("") 不阻断。
func bootstrapEnabled(exe, noBootEnv string, volatileDirs []string) bool

// currentExe / currentVolatileDirs 只在入口处读环境, 便于核心保持纯函数。
func currentExe() string
func currentVolatileDirs() []string
```

`currentVolatileDirs` 负责合并三层来源，优先级与 Go 的 `cfg.Getenv` 一致（环境变量 > go env 文件 > 默认）：

```go
func currentVolatileDirs() []string {
    goCache, goTmpDir := goEnvFileDirs(goEnvFile())
    if v := os.Getenv("GOCACHE"); v != "" {
        goCache = v
    }
    if v := os.Getenv("GOTMPDIR"); v != "" {
        goTmpDir = v
    }
    userCacheDir, err := os.UserCacheDir()
    if err != nil {
        userCacheDir = "" // 只在获取失败时跳过默认缓存根
    }
    return volatileDirs(os.TempDir(), goTmpDir, goCache, userCacheDir)
}
```

导出：

```go
// ExeInVolatileDir 报告当前进程 exe 是否位于易失目录。
// 供 bootstrap 与 shell 集成等"把 exe 路径写入用户配置"的入口复用。
// 只看位置, 不看 JVM_NO_BOOTSTRAP / Bootstrap=off。
func ExeInVolatileDir() bool {
    return exeInVolatileDir(currentExe(), currentVolatileDirs())
}
```

- `bootstrapEnabled` 保持三层判定顺序与纯函数形态；`exe == ""` → `true`（不阻断）。
- `ExeInVolatileDir` 在 exe 定位失败时返回 `false`（与"不阻断"一致）。
- `Bootstrap`/`JVM_NO_BOOTSTRAP` 只影响启动自举，不影响 profile 写入守卫：`make build` 的产物（Bootstrap=off）在显式 `doctor --fix` / `jvm init --install` 时仍应正常写 profile。

### 2.4 目录包含判断（`isUnderTemp` → `isUnderDir`）

```go
// isUnderDir 判断 exe 是否位于 dir 下 (dir 本身也算)。
// 两侧先 normalizePath (8.3 长名展开 + Clean + 小写), 再按
// e == d || HasPrefix(e, d+`\`) 判断, 避免 go-build2 之类前缀误判。
func isUnderDir(exe, dir string) bool
```

- 逻辑与原 `isUnderTemp` 完全相同，仅泛化命名与注释；`normalizePath` / `longPathName` 不动。
- 空 `dir`：`normalizePath("")` 为 `"."`，exe 绝对路径不可能命中，天然安全。

### 2.5 装配

```go
// BootstrapEnabled 报告本次运行是否应执行启动自举 (供 main 启动流程调用)。
func BootstrapEnabled() bool {
    return bootstrapEnabled(currentExe(), os.Getenv("JVM_NO_BOOTSTRAP"), currentVolatileDirs())
}
```

## 3. profile 写入侧复用

### 3.1 `shell.EnsureIntegration`

```go
// EnsureIntegration 静默确保 shell 集成与 Tab 补全已安装。
// 当前 exe 位于易失目录 (go run 的构建缓存/临时目录) 时直接返回:
// 把易失路径固化进 profile 会让用户的 shell 指向随时可能消失的 exe。
// 显式的 jvm init --install 另有一层拒绝 (见 cmdInit)。
func EnsureIntegration() {
    if app.ExeInVolatileDir() {
        return
    }
    ...现有逻辑不变...
}
```

- main 的自举调用已被 `BootstrapEnabled` 拦截，这里是防御性兜底，覆盖 `doctor --fix` 与未来新增调用方。
- 不改变 `EnsureIntegration` 的签名与幂等逻辑。

### 3.2 `doctor --fix`

`applyFixes` 的 `case "shell 集成", "Tab 补全"` 前增加易失判定。为了可表测，抽出纯函数：

```go
// volatileFixSkip 报告该修复项是否因 exe 位于易失目录而应跳过。
// 只有会写入 exe 路径的 profile 注入项受影响。
func volatileFixSkip(name string, exeVolatile bool) bool {
    return exeVolatile && (name == "shell 集成" || name == "Tab 补全")
}
```

```go
case "shell 集成", "Tab 补全":
    if volatileFixSkip(c.name, app.ExeInVolatileDir()) {
        fmt.Println("  " + c.name + ": 当前 jvm 从易失目录运行, 跳过 profile 写入")
        continue // 不计入 fixed, 不误报已修复
    }
    shell.EnsureIntegration()
    ...
```

### 3.3 `jvm init --install`

`cmdInit` 在 `doInstall` 分支写入前拒绝：

```go
if doInstall {
    if app.ExeInVolatileDir() {
        app.Fail("当前 jvm 从易失目录运行, 拒绝写入 shell 集成; 请使用正式安装的 jvm 或 make build 产物")
    }
    ...
}
```

- 不带 `--install` 的打印行为不变（用户可能就是想看脚本）。
- `jvm completion --install` 不含 exe 路径，不加守卫。

### 3.4 为什么不用 `BootstrapEnabled`

`BootstrapEnabled` 混合了「易失位置」与「显式关闭自举」两类语义。`make build` 的开发产物 `Bootstrap=off`，但用户显式跑 `doctor --fix` / `jvm init --install` 时仍应写 profile。因此 profile 侧只复用位置判定 `ExeInVolatileDir`。

## 4. 数据流

```
main.go
  └─ app.BootstrapEnabled()
       ├─ JVM_NO_BOOTSTRAP / Bootstrap=off → 直接关
       └─ !ExeInVolatileDir()
            ├─ os.Executable()
            ├─ os.TempDir()                     ┐
            ├─ GOCACHE / GOTMPDIR (环境变量)     │
            ├─ go env 文件 (GOENV 或 %AppData%\go\env) ├→ volatileDirs → exeInVolatileDir
            └─ UserCacheDir()\go-build          ┘
  └─ true 时 → env.EnsureUserPath() + shell.EnsureIntegration()

doctor --fix ──「shell 集成 / Tab 补全」──→ volatileFixSkip(app.ExeInVolatileDir())
                                             ├─ true  → 跳过并提示
                                             └─ false → shell.EnsureIntegration()

jvm init --install ──→ app.ExeInVolatileDir()
                        ├─ true  → app.Fail (拒绝写入)
                        └─ false → installToProfile
```

`shell.EnsureIntegration` 自身也做一次 `ExeInVolatileDir` 判断，防御未来新增调用方。

## 5. 备选方案与取舍

| 方案 | 结论 | 理由 |
|------|------|------|
| 子进程 `go env GOCACHE GOTMPDIR` 取实际值 | 否 | 需 PATH 里有 go、每次启动多一个进程；失败时静默漏判。go env 文件解析可覆盖 `go env -w` 的持久化场景，成本仅一次读文件 |
| 只查环境变量 + 默认缓存根，不读 go env 文件 | 否 | 实测 `go env -w GOCACHE=...` 时热缓存 exe 落在该目录且子进程 GOCACHE 为空，会漏判（用户目标要求覆盖） |
| 路径含 `\go-build\` 模糊匹配 | 否 | 误伤真实目录；识别不了自定义 `GOCACHE`/`GOTMPDIR`；热缓存还有 `-d` 布局差异 |
| 检查父目录是否为 64 位 hex / `-d` 结尾 | 否 | 依赖 Go 内部布局（`cache.go` 的 `-a`/`-d` 是实现细节，非契约），版本升级易失效 |
| 只在 `env.EnsureUserPath` / `shell.EnsureIntegration` 侧过滤 | 否 | 两处都要改且逻辑重复；入口判定可同时覆盖两条链路并有表测 |
| 只在 main 守卫，不管 doctor/init | 否 | `doctor --fix` / `jvm init --install` 不经 bootstrap，用户已确认纳入本任务 |
| 白名单模式（只允许安装器目录） | 否 | 会破坏便携 zip / `go build` 的首次自注册；用户选择保留这些显式场景 |
| 易失根集合 + go env 文件 + 共享 `ExeInVolatileDir`（本设计） | 采用 | 覆盖环境变量、默认值与持久化配置三层来源；可表驱动测试；不新增进程/依赖 |

## 6. 测试设计

`internal/app/bootstrap_test.go`：

1. `TestIsUnderDir`：原 `TestIsUnderTemp` 改名，用例保留（冷缓存、根自身、大小写、正斜杠、尾分隔符、安装目录、`Temp2` 前缀陷阱、开发目录）。
2. `TestExeInVolatileDir`：纯核心表测，覆盖热缓存根、自定义 GOCACHE、GOTMPDIR、安装目录、`go\bin`、空 exe。
3. `TestBootstrapEnabled`：改为传易失根列表。新增行：
   - 热缓存默认根 → `false`；
   - 自定义 GOCACHE 根 → `false`；
   - `GOTMPDIR` 冷缓存路径 → `false`；
   - `~\go\bin\jvm.exe` → `true`；
   - `go-build2` 前缀陷阱 → `true`；
   - 根自身（边界）→ `false`。
4. `TestVolatileDirs`：默认根、GOTMPDIR、GOCACHE、`GOCACHE=off`（大小写）、空值、UserCacheDir 为空、相对路径展开。
5. `TestGoEnvFileDirs`：临时文件写入 `GOCACHE=...` / `GOTMPDIR=...`（含重复键后者生效、CRLF、注释/无效行、空值）；文件缺失、`file==""` 返回空。
6. `TestCurrentVolatileDirs`：`t.Setenv` 设置 `GOENV` 指向临时文件、文件里 `GOCACHE=A`、环境变量 `GOCACHE=B`，断言根集合含 `B` 不含 `A`（环境变量优先）；`GOENV=off` 时不含文件值。

`internal/doctor/doctor_test.go`：

7. `TestVolatileFixSkip`：`exeVolatile=true` 时「shell 集成」「Tab 补全」为 true，其它检查项为 false；`exeVolatile=false` 时全部 false。

`internal/shell`：

- 不新增写 profile 的测试（`go test` 的测试二进制本身位于 Temp/构建缓存，`ExeInVolatileDir` 为真，调用 `EnsureIntegration` 只会走跳过分支，无法验证写入）。
- 守卫为三行入口判断，由 `TestExeInVolatileDir` + 代码评审覆盖。

### 6.1 集成测试（`scripts/integration-test.sh`，GitHub Actions integration job）

CI 的 integration job 已 `setup-go` + `make build`（dev 产物 `Bootstrap=off`），脚本可直接用源码构建，无需改 workflow。新增用例编号 27g-27j，排在 27f 之后、首次 `doctor --fix`（第 29 步，会写入 profile 集成块）之前，同时也早于 `jvm upgrade`（会下载并替换 `dist/` 下的二进制）——必须先于首次 `doctor --fix`，否则「shell 集成」「Tab 补全」检查已通过，`volatileFixSkip` 分支不会触发：

1. **27g 默认构建缓存**：`JVM_NO_BOOTSTRAP= go run . version` 连续两次（第二次热缓存，exe 位于 `{UserCacheDir}\go-build\...-d`）；断言 `HKCU\Environment\PATH` 原值不含 `go-build`，PS5 / PS7 / `.bashrc` 不含 `go-build` 路径。
2. **27h GOENV 持久化**：`GOENV=<临时文件>`（内容 `GOCACHE=<临时缓存>`）下 `go run` 两次；断言 PATH / profile 不含该缓存路径。
3. **27i `jvm init --install` 拒绝**：把 dev 二进制复制到 `dist/guard-cache/aa/<64hex>-d/jvm.exe`，`GOCACHE` 指向该根，运行 `init bash --install`；断言非零退出、输出含「拒绝写入 shell 集成」、profile 未被写入。
4. **27j `doctor --fix` 跳过**：同一易失副本运行 `doctor --fix -y`；断言输出含「跳过 profile 写入」、profile 未被写入。

说明：

- integration job 的 `JVM_NO_BOOTSTRAP=1` 是 job 级环境变量，用例内用 `JVM_NO_BOOTSTRAP=` 置空覆盖（`strings.TrimSpace` 后为空 → 视为未设置）。
- CI 上 `go run` 的 exe 一定落在易失目录；若守卫回归，断言会在写坏 runner 后失败，runner 一次性可接受。本地跑脚本同样会先污染本机——脚本头注释补充警告，手跑前按 implement.md 第 0 步快照。
- PATH 断言读注册表原值（`GetValue(..., 'DoNotExpandEnvironmentNames')`），profile 断言覆盖 `KnownFolderPath(Documents)` 下的 PS5 / PS7 路径与 `~/.bashrc`。

## 7. 兼容性与影响

- **无 CLI/JSON/退出码变化**（除 `jvm init --install` 在易失 exe 下新增明确拒绝，退出非零）。
- **发行构建不变**：installer/zip 安装在 `Program Files` 或用户目录，不在任何易失根下；`go install` 的 `~/go/bin` 也不在。
- **源码 `go build` 产物不变**：仓库内 `D:\code\jvm\jvm.exe` 仍自举；`make build` 仍由 ldflags 关闭自举，但 `doctor --fix` / `jvm init --install` 仍可正常写 profile（不在易失位置）。
- **显式覆盖保留**：`JVM_HOME=<任意目录>` 时 `jvm use` 仍写 `{Root}\current\bin`（CI 隔离语义）；便携 zip / `go build -o` 的用户选定目录仍首次自注册（白名单模式不在本任务）。
- **行为收紧的唯一边界**：把可执行文件放进系统 Temp、`GOTMPDIR`、`GOCACHE`（含 go env 持久化配置）或默认构建缓存根的"正式"用法不再自举/写 profile——这些位置本就是易失的，符合安全目标。
- **多出来的启动开销**：一次 `os.UserCacheDir()` + 一次 go env 文件读取（通常几十字节，微秒级），无网络、无子进程。

## 8. 风险与回滚

| 风险 | 缓解 |
|------|------|
| 自行解析 go env 文件与 Go 内部格式漂移 | 只复用最简规则（`KEY=VALUE`、末次生效、不展开），与 Go `readEnvFile` 一致；格式若变化最多回到"漏判持久化配置"，不引入误判 |
| `$GOROOT/go.env` 设置 GOCACHE/GOTMPDIR 未覆盖 | 文档注明；该文件通常不含这两个键，且需先定位 GOROOT（依赖 go 二进制） |
| 用户把 jvm 装在 `%LOCALAPPDATA%\go-build` 下被误判 | 极端不合理路径，接受；文档注明判定范围 |
| `GOCACHE` 指向网络盘，jvm 恰在其中 | 缓存目录放可执行文件属非常规用法，接受 |
| `LOCALAPPDATA` / `UserCacheDir` / `UserConfigDir` 异常 | 只损失对应来源；Temp/GOTMPDIR/GOCACHE 仍在；错误不 panic |
| 相对 `GOTMPDIR` / `GOENV` 展开失败 | 跳过该来源；冷缓存通常仍落 Temp 或绝对路径 |
| `doctor --fix` 在易失 exe 下跳过被用户当成故障 | 输出明确提示「当前 jvm 从易失目录运行, 跳过 profile 写入」，不误报已修复 |
| `jvm init --install` 拒绝影响正常安装流程 | 仅当 exe 位于易失目录时触发；正式安装/`make build` 产物不受影响 |
| 回归 | 单 commit，`git revert <sha>` 即恢复旧判定；无数据迁移、无注册表写入 |

## 9. 交付物边界

- 代码：`internal/app/bootstrap.go`、`internal/app/bootstrap_test.go`、`internal/shell/shell.go`、`internal/doctor/doctor.go`（新增 `volatileFixSkip` 与表测）、`main.go`（仅同步自举跳过场景注释）
- 测试脚本：`scripts/integration-test.sh`（新增易失守卫集成用例 27g-27j，排在 27f 之后、首次 `doctor --fix` 与 `jvm upgrade` 之前）
- 文档：`AGENTS.md`（三层关闭机制段落）、`CHANGELOG.md`（Unreleased → 修复）
- 不触碰：`internal/env`、`internal/junction` 等；`main.go` 的 `shell.EnsureIntegration()` 调用语句保持有效
