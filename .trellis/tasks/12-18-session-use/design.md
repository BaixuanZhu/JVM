# 设计：会话级版本切换

## 现状（代码事实）

- `cmd.Use`：解析版本 → `switchTo(target)`（重指 junction）→ `clearAutoState()`。
- shell 集成（`internal/shell/shell.go`）：
  - PowerShell `function jvm`：`& exe @args` 后若 `$args[0] -eq 'use'`，把 `$env:JAVA_HOME` 设为 `$env:USERPROFILE\.jvm\current`，PATH 里去掉并前插 `current\bin`。
  - bash `jvm()`：同构（`$HOME/.jvm/current`）。
  - prompt / `PROMPT_COMMAND` 钩子在 rc 文件变化时调 `jvm use --auto`（经同一个 wrapper）。
  - 脚本须保持纯 ASCII（PS 5.1 GBK 解码）；版本标记 `# jvm-integration: v3`，`EnsureIntegration` 发现旧块即替换。
- `doctor.checkPathConflict(os.Getenv("PATH"), paths.CurrentLink)`：扫描当前进程 PATH，发现 `current\bin` 之前有别的 `java.exe` 即报 ✗。会话级切换会触发它，必须适配。
- 环境变量约定：`JVM_MIRROR` / `JVM_ARCH` / `JVM_AUTOSWITCH` / `JVM_INSTALL_DIR` / `JVM_NO_BOOTSTRAP`。

## 核心问题：子进程怎么改父 shell 的环境？

二进制改不了父 shell。已有机制是 wrapper 函数在二进制返回后自己改环境。会话级切换沿用这个机制，需要一个**稳定的取路径协议**，而不是让 wrapper 去解析 `use` 的人类可读输出。

### 协议

1. 新增 `jvm home [<[distro@]版本>]`：带参数时用与 `use` 相同的解析（`resolveUseDir`）打印该版本目录的绝对路径（`{VersionsDir}\{dir}`，单行无装饰，失败 stderr + 退出 1）；无参行为不变。
2. wrapper 检测 `$args` 含 `--session`：
   ```powershell
   # 版本参数 = $args 中第一个不以 - 开头且不是 'use' 的元素 (无则退出, 由二进制报错)
   $env:JVM_WRAPPED = '1'
   & exe use @args                 # 二进制校验 (JVM_WRAPPED 存在才允许 --session), 不改 junction, 打印提示, 退出码 0/1
   Remove-Item Env:JVM_WRAPPED
   if ($LASTEXITCODE -eq 0) {
       $dir = & exe home $ver
       $env:JVM_SESSION_HOME = $dir
       $env:JAVA_HOME = $dir
       # PATH: 去掉旧的会话 bin 与 current\bin, 再前插 $dir\bin
   }
   ```
   wrapper 只在二进制成功后才改环境（顺带修正现有 wrapper「use 失败也照样刷新环境」的小毛病，仅限新分支，不动旧分支）。
3. `JVM_SESSION_HOME` 是会话覆盖的唯一标记：`current` / `doctor` / `exec` 读它即可知道有覆盖；子进程继承它，所以 IDE 在该终端启动时也能识别。
4. 清除覆盖：wrapper 的全局 `use`（无 `--session`）路径末尾 `Remove-Item Env:JVM_SESSION_HOME`，并保持现有「JAVA_HOME = current、前插 current\bin」；`use --reset`：只清覆盖并恢复 `JAVA_HOME` / PATH（`--reset` 无需二进制取路径）。
5. `JVM_WRAPPED` 守卫：二进制在 `--session` 缺该变量时报「`--session` 需要 shell 集成（PowerShell / Git Bash）；CMD 请用 jvm exec」并退出 1。变量由 wrapper 仅为单次调用设置，不持久。

### bash 版

同构：`JVM_WRAPPED=1 command exe use "$@"`（环境变量前缀只对该命令生效，无需清理）；成功后 `export JVM_SESSION_HOME="$(command exe home "$ver")"`；PATH 重排沿用现有的 `tr | grep -v | sed` 套路，去掉旧会话 bin 与 current/bin 再前插。路径用 MSYS 转换（`cygpath -u`），与现有 `toMSYSPath` 一致。

### 自动切换（`use --auto`）

不变：仍改全局 junction。会话覆盖存在时，自动切换改 junction 不会影响本会话（PATH 里会话 bin 在前）；wrapper 的 `use` 分支判断 `$args[1] -eq '--auto'` 时**不要**清除会话覆盖（`--auto` 是钩子触发，不是用户的显式全局切换）。这一条要写进脚本与单测。扩展点：将来 `autoswitch_scope = "session"` 时，钩子里把 `jvm use --auto` 换成 `jvm use --auto --session`，二进制侧 `UseAuto` 增加会话分支（本任务不做）。

## 二进制侧改动

| 位置 | 改动 |
|---|---|
| `main.go` use 分支 | 识别 `--session`、`--reset`（放进 `help-flag` / 命令表的选项说明）；`--session` 与 `--auto` 互斥 |
| `cmd.Use` | 抽出 `resolveUseTarget(arg)`（读 rc / 解析 / `resolveUseDir`）供 `Use` 与新 `UseSession` 与 `Home(spec)` 共用；`UseSession` 不 `switchTo`、不 `clearAutoState` |
| `cmd.Home` | 带参分支：`resolveUseTarget` → 打印目录；无参不变 |
| `cmd.Current` | 读 `JVM_SESSION_HOME`：设置且目录存在 → 先打印 `会话级: …`，再打印 `全局: …` |
| `doctor.checkPathConflict` | 传入 `os.Getenv("JVM_SESSION_HOME")`；若冲突的 `java.exe` 所在目录正是会话 bin，视为预期并忽略；单测覆盖 |
| `internal/shell/shell.go` | PowerShell / bash 脚本 v3 → v4；纯 ASCII；补全脚本给 `use` 补 `--session` / `--reset` |
| `exec` 无版本参数时的兜底 | 兜底顺序：`.jvmrc` → **会话覆盖** → current，会话覆盖优先于全局（符合「本终端用什么就用什么」的直觉） |

## 风险与取舍

| 风险 | 对策 |
|---|---|
| 会话指向的版本被 `uninstall` / `update` 删掉 | 会话 PATH 里的 java 消失，命令报找不到；`doctor` 加一条信息级提示（不新增 `checks` 项，复用 `current java` 检查的文案分支）。文档写明 |
| wrapper 复杂度上升、PS 5.1 的 GBK 解码 | 脚本保持纯 ASCII；`shell_test.go` 断言；PowerShell 脚本语法用 `[scriptblock]::Create` 解析一遍（现有测试方式确认后沿用） |
| 旧终端仍加载 v3 脚本 | v3 的 wrapper 会把 `use ... --session` 当作普通全局 use（`$args[0] -eq 'use'` 成立）→ 二进制 `--session` 缺 `JVM_WRAPPED` 报错退出，不会误切全局。这是安全的退化，文档提示「重开终端」 |
| `JVM_SESSION_HOME` 泄漏到 CI 等环境 | 仅 wrapper 设置；`doctor` 只读 |
| 与 `jvm exec` 的语义重叠 | 文档给对照表：exec=一次性子进程；session=本终端持续；use=全局 |

## 回滚

脚本版本回退到 v3 即可，`JVM_SESSION_HOME` 只是普通环境变量；二进制侧新增均为增量分支，不改既有 `use` / `use --auto` 路径。
