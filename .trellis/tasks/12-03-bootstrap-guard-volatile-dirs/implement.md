# 执行计划：自举守卫覆盖 Go 构建缓存等易失位置

前置：任务评审通过、`task.py start` 之后才进入实现（本文件不构成开工许可）。

## 0. 开工前快照（防手滑污染，一次性）

在 Git Bash 中执行（PowerShell 只读快照，不写环境）：

```bash
# PATH 原值（含 REG_EXPAND_SZ 未展开形式）
powershell -NoProfile -Command \
  "[IO.File]::WriteAllText('C:\Users\zbxComputer\AppData\Local\Temp\path-backup\HKCU-Path-before-bootstrap-guard.txt', (Get-Item 'HKCU:\Environment').GetValue('Path','', 'DoNotExpandEnvironmentNames'))"

# profile 内容哈希
powershell -NoProfile -Command \
  "Get-FileHash '$PROFILE','$HOME\.bashrc' -Algorithm SHA256 | Format-Table -AutoSize"
```

记录哈希与 PATH 条目数（当前 27 条，无 `go-build`）。手工回归若发现污染，用该备份回滚（保持 `REG_EXPAND_SZ`、禁用 `setx`）。

## 1. 代码：`internal/app/bootstrap.go`

- 新增 `volatileDirs(tempDir, goTmpDir, goCache, userCacheDir string) []string`：
  - 顺序：Temp → GOTMPDIR → GOCACHE（`off` 跳过，`EqualFold`）→ `{UserCacheDir}\go-build`（userCacheDir 为空则跳过）；
  - 逐项 `TrimSpace`、空跳过、非绝对路径 `filepath.Abs` 展开（失败跳过）；
  - 注释写清"为什么默认缓存根无条件加入"（热缓存 `go run` 实测位置，子进程 GOCACHE 为空）。
- 新增 `goEnvFile() string`：
  - `GOENV` 非空且为 `off` → `""`；非空 → 原样返回（与 Go 的 `cfg.EnvFile` 一致）；
  - 否则 `{os.UserConfigDir()}\go\env`（Windows 上是 `%AppData%`，注意与 `UserCacheDir` 的 `%LocalAppData%` 区分）；失败返回 `""`。
- 新增 `goEnvFileDirs(file string) (goCache, goTmpDir string)`：
  - 逐行 `KEY=VALUE`；key 以 `A-Z` 开头才接受（忽略注释/空行/非法行）；
  - 只取 `GOCACHE` / `GOTMPDIR`，重复键最后一行为准；值原样（不去引号/不展开变量）；
  - 裁掉行尾 `\r`；文件缺失/不可读静默返回空。
- 新增 `exeInVolatileDir(exe string, volatileDirs []string) bool`（纯函数，exe 为空返回 false）。
- 新增 `currentExe()` / `currentVolatileDirs()`：
  - `currentVolatileDirs` 先读 `goEnvFileDirs(goEnvFile())`，再用非空的 `GOCACHE` / `GOTMPDIR` 环境变量覆盖（优先级与 Go `cfg.Getenv` 一致），最后拼 `UserCacheDir/go-build`；
- 导出 `ExeInVolatileDir()`（只做位置判定，不含 env/ldflags 开关）。
- `bootstrapEnabled(exe, noBootEnv string, volatileDirs []string) bool`：
  - 保留原三层判定顺序：env → `Bootstrap=="off"` → exe 为空放行；
  - 位置判定改为 `exeInVolatileDir`。
- `BootstrapEnabled()`：改为 `bootstrapEnabled(currentExe(), os.Getenv("JVM_NO_BOOTSTRAP"), currentVolatileDirs())`。
- `isUnderTemp` 改名 `isUnderDir`（逻辑不变，注释泛化）；`normalizePath` / `longPathName` 不动。

## 2. 代码：`internal/shell/shell.go`

- `EnsureIntegration()` 开头：`if app.ExeInVolatileDir() { return }`；补文档注释说明「易失 exe 不固化进 profile」。
- `cmdInit` 的 `doInstall` 分支：写入前 `if app.ExeInVolatileDir() { app.Fail("当前 jvm 从易失目录运行, 拒绝写入 shell 集成; 请使用正式安装的 jvm 或 make build 产物") }`。
- 不带 `--install` 的打印路径保持原样；`jvm completion --install` 不加守卫（脚本不含 exe 路径）。

## 3. 代码：`internal/doctor/doctor.go`

- 新增纯函数 `volatileFixSkip(name string, exeVolatile bool) bool`（仅「shell 集成」「Tab 补全」受影响）。
- `applyFixes` 的 `case "shell 集成", "Tab 补全"`：先判 `volatileFixSkip(c.name, app.ExeInVolatileDir())`，命中则打印「当前 jvm 从易失目录运行, 跳过 profile 写入」并 `continue`（不计入 fixed）。
- `app` 包已在 doctor 的 import 中，无需新增依赖。

## 4. 测试

`internal/app/bootstrap_test.go`：

- `TestIsUnderTemp` → `TestIsUnderDir`：用例保留，函数名/错误信息同步。
- 新增 `TestExeInVolatileDir`：热缓存根、自定义 GOCACHE、GOTMPDIR、安装目录、`go\bin`、空 exe。
- `TestBootstrapEnabled`：签名改为传 `[]string` 易失根；新增热缓存、自定义 GOCACHE、GOTMPDIR、`~\go\bin`、`go-build2` 前缀陷阱、根自身边界。
- 新增 `TestVolatileDirs`：默认根、GOTMPDIR、GOCACHE、`GOCACHE=off`（大小写）、空值、UserCacheDir 为空、相对路径展开。
- 新增 `TestGoEnvFileDirs`：临时文件写入 `GOCACHE=...` / `GOTMPDIR=...`、重复键后者生效、CRLF、注释/无效行、空值；文件不存在与空路径返回空。
- 新增 `TestCurrentVolatileDirs`：`t.Setenv("GOENV", 临时文件)`，文件里 `GOCACHE=A`、环境变量 `GOCACHE=B` → 根集合含 `B` 不含 `A`；`GOENV=off` 时不含文件值。

`internal/doctor/doctor_test.go`：

- 新增 `TestVolatileFixSkip`：易失 exe 下仅「shell 集成」「Tab 补全」为 true；非易失全 false。

`internal/shell`：

- 不新增写 profile 的测试（`go test` 测试二进制本身位于易失目录，`EnsureIntegration` 只会走跳过分支）。

## 4.5 集成测试：`scripts/integration-test.sh`（GitHub Actions integration job）

在 27f 之后、首次 `doctor --fix`（第 29 步会写入 profile 集成块）与 `jvm upgrade`（会下载并替换 `dist/` 下的二进制）之前新增守卫用例（编号 27g-27j）。必须先于首次 `doctor --fix`：否则 profile 已有集成块，「shell 集成」「Tab 补全」检查通过，`volatileFixSkip` 分支不会触发，27j 无从断言：

- 辅助函数：`user_path_raw()` 读 `HKCU\Environment\PATH` 原值（`DoNotExpandEnvironmentNames`）；`assert_path_absent` 断言 PATH 无指定子串；`assert_profile_absent` 覆盖 PS5（`Documents\WindowsPowerShell`）、PS7（`Documents\PowerShell`）与 `~/.bashrc`。
- 用例 27g（默认构建缓存）：`JVM_NO_BOOTSTRAP= go run . version` 连续两次（第二次热缓存）；断言 PATH 与 profile 不含 `go-build`。
- 用例 27h（GOENV 持久化）：临时 `GOENV` 文件写 `GOCACHE=<临时缓存>`，`GOENV=... JVM_NO_BOOTSTRAP= go run . version` 两次；断言 PATH 与 profile 不含该缓存路径；结束清理临时目录。
- 用例 27i（`jvm init --install` 拒绝）：复制 dev 二进制到 `dist/guard-cache/aa/<64hex>-d/jvm.exe`，`GOCACHE` 指向该根，运行 `init bash --install`；断言非零退出、输出含「拒绝写入 shell 集成」、profile 未写入。
- 用例 27j（`doctor --fix` 跳过）：同一易失副本运行 `doctor --fix -y`；断言输出含「跳过 profile 写入」、profile 未写入。
- 脚本头注释补充：守卫用例在源码构建（默认 `Bootstrap=on`）下运行，若守卫回归会先污染本机；手跑前按第 0 步快照。
- 不改 `.github/workflows/ci.yml`：integration job 已有 Go 与 `make build`，脚本内 `go run` 可直接使用。

## 5. 验证命令（每步跑完记录结果）

```bash
cd /d/code/jvm
make fmt
make vet
make test
go test -race ./internal/app/ ./internal/doctor/
```

全绿后进入手工回归。

## 6. 手工回归（验收关键项）

### 6.1 PATH 侧

1. 确认完成第 0 步快照（PATH 原值文件 + profile 哈希）。
2. 在仓库根目录连续执行两次：

   ```bash
   go run . version
   go run . version
   ```

   第二次应命中热构建缓存（exe 位于 `{UserCacheDir}\go-build\...-d\`）。输出版本号正常，无自举报错。
3. 复核无污染：

   ```bash
   powershell -NoProfile -Command \
     "$v=(Get-Item 'HKCU:\Environment').GetValue('Path','', 'DoNotExpandEnvironmentNames'); ($v -split ';') | Where-Object { $_ -match 'go-build' }"
   powershell -NoProfile -Command \
     "Get-FileHash '$PROFILE','$HOME\.bashrc' -Algorithm SHA256 | Format-Table -AutoSize"
   ```

   期望：无 `go-build` 条目；profile 哈希与第 0 步一致（未被 `EnsureIntegration` 改写）。
4. 若出现污染（说明守卫仍有洞）：先按备份恢复 PATH 原值并复核，再回第 1 步修判定，不带污染提交。

### 6.2 GOENV 持久化配置侧

```bash
EXP="$LOCALAPPDATA/Temp/jvm-guard-e2e"; rm -rf "$EXP"; mkdir -p "$EXP/cache"
printf 'GOCACHE=%s\n' "$(cygpath -w "$EXP/cache")" > "$EXP/goenv"
cd /d/code/jvm
GOENV="$EXP/goenv" go run . version
GOENV="$EXP/goenv" go run . version
```

第二次的 exe 应位于 `.../jvm-guard-e2e/cache/<2位hex>/<hash>-d/`（可用 `go run -x` 观察，或看 PATH 快照）。期望：PATH 无新增条目、profile 哈希不变。结束后删除 `$EXP`。

### 6.3 profile 侧

1. 热缓存下执行 `go run . init bash --install`，期望：非零退出，stderr 提示「当前 jvm 从易失目录运行, 拒绝写入 shell 集成」，`~/.bashrc` 哈希不变。
2. 执行 `go run . init bash`（不带 `--install`），期望：正常打印集成脚本，不写 profile。
3. `go run . doctor` 只读检查不受影响（不因易失 exe 报错）。
4. `doctor --fix` 的易失跳过分支无法在不改动真实 profile 的前提下触发；由 `TestVolatileFixSkip` + 代码评审覆盖，不人为删除 profile 块。

## 7. 文档

- `AGENTS.md`「jvm 启动自举…三层关闭机制」段落：把 Temp 一条改为易失目录集合（Temp / GOTMPDIR / GOCACHE / 默认构建缓存根 / go env 文件的持久化配置），说明覆盖 `go run` 冷缓存、热缓存与 `go env -w` 三种来源；注明 profile 写入入口（`doctor --fix` / `jvm init --install`）复用同一判定；「历史污染清理」提示同步提到 `%LOCALAPPDATA%\go-build\*-d` 条目。
- `CHANGELOG.md` `## [Unreleased]` → `### 修复`：新增一条（中文）：
  - 修复热构建缓存下 `go run` 把易失路径写入用户环境的问题：产物位于默认构建缓存、`GOCACHE`/`GOTMPDIR`（含 `go env -w` 持久化配置）或系统 Temp 时，不再写用户 PATH / shell 集成；`doctor --fix` 与 `jvm init --install` 在易失 exe 下跳过/拒绝写 profile。
- 不新增版本字面量。

## 8. 复核与提交

复核 gate：

- [ ] `git diff --stat` 仅涉及 8 个文件：`internal/app/bootstrap.go`、`internal/app/bootstrap_test.go`、`internal/shell/shell.go`、`internal/doctor/doctor.go`、`scripts/integration-test.sh`、`main.go`（仅注释）、`AGENTS.md`、`CHANGELOG.md`（若 doctor 测试新增 `TestVolatileFixSkip`，则含 `internal/doctor/doctor_test.go`）。
- [ ] `go vet` / `go test` / `-race` 全绿；新增表测覆盖第 4 节全部场景。
- [ ] 集成脚本新增用例通过：本地手跑前先做第 0 步快照（脚本会改本机注册表；守卫回归时会先污染再断言失败），CI 由 integration job 覆盖。
- [ ] 手工回归快照 diff 为零（无 PATH / profile 变化）；GOENV 持久化场景与 `jvm init --install` 拒绝均验证。
- [ ] 注释中文、无新增英文用户文案、无版本字面量。
- [ ] `internal/env`、`internal/junction` 无改动；`main.go` 仅同步自举跳过场景注释；`EnsureIntegration` 签名未变。

提交（Conventional Commits 中文，直接 `main`）：

```
fix(app): 自举守卫覆盖 Go 构建缓存等易失目录

Go 1.27 热缓存下 go run 直接执行构建缓存中的二进制（不在系统 Temp 下），
守卫漏判导致易失目录被写入用户 PATH 与 shell profile。判定改为易失根集合：
系统 Temp、GOTMPDIR、GOCACHE（含 go env -w 持久化配置）与默认构建缓存根
{UserCacheDir}\go-build；doctor --fix 与 jvm init --install 复用同一判定，
避免把缓存路径固化进 profile。
```

## 9. 回滚点

| 时点 | 回滚方式 |
|------|----------|
| 提交前 | `git restore internal/app/bootstrap.go internal/app/bootstrap_test.go internal/shell/shell.go internal/doctor/doctor.go scripts/integration-test.sh main.go AGENTS.md CHANGELOG.md`（含 doctor_test 时一并） |
| 提交后 | `git revert <sha>`（单 commit，无数据迁移） |
| 手工回归误污染 | 用第 0 步 PATH 原值备份恢复（保持 `REG_EXPAND_SZ`、逐条读回核对、广播 `WM_SETTINGCHANGE`）；profile 用哈希对比确认无需恢复 |

## 10. 后续（本任务不包含）

- 发版（CHANGELOG 定稿、tag、集成门禁）由用户决定后另行执行。
- civitai-cli 同款守卫、doctor 历史缓存残留清理，另行立项。
