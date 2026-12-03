# 自举守卫覆盖 Go 构建缓存等易失位置

## Goal

保证 jvm 不把**未知、临时、可被回收**的路径写进用户 PATH（`HKCU\Environment\PATH`）或 shell 集成块（`$PROFILE` / `~/.bashrc`）。允许写入的只有两类用户可控的稳定位置：

1. `{Root}\current\bin`——控制面路径，Root 默认 `~/.jvm`；`JVM_HOME` 是显式重定向（CI 隔离用）。
2. **非易失**的自身 exe 目录——安装器 / 便携 zip / `go build` 产物的首次运行自注册（路径由用户选择）。

任何运行时生成或 Go 工具链选定的易失目录——系统 Temp、`GOTMPDIR`、`GOCACHE`、默认构建缓存根，以及 **`go env -w` 持久化配置**指向的目录——一律拒绝写入。正式发行版与源码 `go build` 产物的既有行为不变。

## Background

2026-12-02 清理用户 PATH 时发现 5 条 `%LOCALAPPDATA%\go-build\<2位hex>\<64位hash>-d` 死条目。根因：Go 1.27 热缓存下 `go run` 直接从构建缓存目录执行产物（不在 `os.TempDir()` 下），而自举守卫只比较 Temp，于是 `env.EnsureUserPath` 把缓存目录写进 PATH；同一条链路上 `shell.EnsureIntegration` 还会把该易失 exe 路径硬编码进 `$PROFILE` / `~/.bashrc`。证据与全量写入点清点见 `research/go-run-exec-location.md`。

补充清点与实验：

- PATH 侧唯一写「exe 自身目录」的是 `env.EnsureUserPath`；但 profile 侧 `doctor --fix`（「shell 集成」「Tab 补全」失败项）与 `jvm init <shell> --install` 不经过 `BootstrapEnabled`，热缓存下同样可能把缓存 exe 路径固化进 profile。
- `go env -w GOCACHE=...` 的值保存在 go env 文件（`GOENV` 或 `%APPDATA%\go\env`），**不进子进程环境变量**；实测热缓存 exe 会落在该目录，仅查环境变量的判定会漏。

## Requirements

1. **易失位置判定扩展**：守卫除系统 Temp 外，还要覆盖
   - 默认 Go 构建缓存根 `{os.UserCacheDir()}\go-build`（热缓存 `go run` 的实际执行位置）；
   - 环境变量 `GOCACHE` 指定的缓存目录（非空且不为 `off`）；
   - 环境变量 `GOTMPDIR` 指定的临时根（冷缓存 `go run` 的 `go-build<N>` 位于其下）；
   - **go env 文件**（`go env -w` 持久化配置）中的 `GOCACHE` / `GOTMPDIR`：文件位置遵循 `GOENV`（`off` 关闭），默认 `{os.UserConfigDir()}\go\env`；取值优先级与 Go 一致：环境变量 > go env 文件 > 默认值；格式为 `KEY=VALUE` 行，重复键以最后一行为准，值原样取用（Go 的 `readEnvFile` 同样不做引号/变量展开）。
2. **暴露共享判定**：导出 `app.ExeInVolatileDir()`（复用同一易失根集合），供「把 exe 路径固化到用户配置」的入口复用；判定核心保持纯函数、显式参数、表驱动可测。
3. **路径比较沿用现有归一化**：8.3 短名展开 + `filepath.Clean` + 小写；目录包含判断按「等于根或以 `根\` 开头」，避免 `go-build2` 之类前缀误判。
4. **不改变既有语义与优先级**：`JVM_NO_BOOTSTRAP` 非空 → 关；`Bootstrap=off`（ldflags）→ 关；`os.Executable()` 失败 → 不阻断。真实安装目录、`go install` 的 `~/go/bin`、源码 `go build` 产物仍自举。
5. **无效值安全降级**：`GOCACHE=off` 不当作目录；相对路径按当前工作目录展开；`os.UserCacheDir()` / os.UserConfigDir() 失败或文件缺失时跳过对应来源；空值跳过。
6. **profile 写入侧复用同一判定**：
   - `shell.EnsureIntegration` 在易失 exe 下跳过写入（bootstrap 已整体跳过，doctor --fix 与未来调用方仍需自保）；
   - `doctor --fix` 的「shell 集成」「Tab 补全」项在易失 exe 下跳过并明确提示，不误报已修复；
   - `jvm init <shell> --install` 在易失 exe 下拒绝写 profile（不带 `--install` 的打印行为不变）。
7. **文档同步**：`AGENTS.md` 的「三层关闭机制」段落更新为覆盖构建缓存等易失目录，并注明 profile 写入入口复用；`CHANGELOG.md` 的 `Unreleased → 修复` 增加一条。
8. **范围收敛**：改 `internal/app/bootstrap.go`、`internal/app/bootstrap_test.go`、`internal/shell/shell.go`、`internal/doctor/doctor.go`（含对应测试）、`scripts/integration-test.sh`、`main.go`（仅同步自举跳过场景注释）、`AGENTS.md`、`CHANGELOG.md`；不改变 `env` 的写入内容/策略与现有命令语义。
9. **PATH 写入值不变量**：白名单模式（禁止任意目录首次自注册）不在本任务；`go build -o <用户选定目录>`、便携 zip 解压目录、显式 `JVM_HOME` 属于用户主动选择，保留现状。

## 约束

- 仅 Windows（项目硬约束不变）；路径比较需兼容短/长名、大小写、正反斜杠。
- 版本号仍只经 ldflags 注入，本改动不新增任何版本字面量。
- 注释与用户可见文案用中文，遵循项目现有风格。
- 不引入子进程（`go env`）、不引入新依赖、不做路径字符串模糊匹配（理由见 research 文档）。
- 守卫只决定「是否自举 / 是否允许写 profile」，不得影响任何命令的正常执行与退出码（唯一新增退出路径是 `jvm init --install` 在易失 exe 下明确拒绝，退出非零）。
- `ExeInVolatileDir` 只看位置，不看 `JVM_NO_BOOTSTRAP` / `Bootstrap=off`：`make build` 的开发产物（Bootstrap=off）在显式 `doctor --fix` / `jvm init --install` 时仍应正常写 profile。

## Acceptance Criteria

- [ ] 表驱动单测覆盖并通过：
  - 冷缓存 `{Temp}\go-build123\b001\exe\jvm.exe` → 不自举；
  - 热缓存 `{UserCacheDir}\go-build\55\<hash>-d\jvm.exe`（默认缓存根）→ 不自举；
  - 自定义 `GOCACHE` 下的 `-d` 目录 exe → 不自举；
  - `GOTMPDIR` 下的 `go-build<N>\b001\exe` → 不自举；
  - 安装目录、`go\bin`、源码构建目录 → 自举；
  - 前缀陷阱（`go-build2`）、大小写、正反斜杠、根自身边界 → 符合预期；
  - `GOCACHE=off` / 空值 / `UserCacheDir` 失败 → 跳过对应根且不 panic。
- [ ] `go env` 文件解析单测：`GOENV` 指向临时文件（含 `GOCACHE`/`GOTMPDIR`、重复键后者生效、`GOCACHE=off`、空值/无效行、文件缺失、`GOENV=off`、CRLF）；环境变量存在时覆盖文件值。
- [ ] 共享判定与 doctor 决策单测：`exeInVolatileDir` 纯核心覆盖热缓存/安装目录；`volatileFixSkip` 覆盖「shell 集成」「Tab 补全」在易失 exe 下跳过、其它检查项不受影响。
- [ ] 手工回归（PATH 侧，仓库根目录）：快照注册表 PATH 原值与 profile 内容 → 连续两次 `go run . version`（第二次命中热构建缓存）→ 复核 PATH 无新增 `go-build` 条目、`$PROFILE` / `~/.bashrc` 未被改写；若出现意外污染，按 PATH 清理规范（备份、保持 `REG_EXPAND_SZ`、不用 `setx`）回滚。
- [ ] 手工回归（GOENV 持久化）：`GOENV` 指向临时文件、`GOCACHE` 指向临时缓存目录 → 连续两次 `go run . version`（第二次命中该缓存）→ PATH / profile 无变化。
- [ ] 手工回归（profile 侧）：热缓存下 `go run . init bash --install` 报错退出且 `~/.bashrc` 哈希不变；`go run . init bash`（不带 `--install`）仍正常打印脚本；`jvm doctor` 只读检查不受影响。
- [ ] GitHub Actions 集成测试新增守卫用例（`scripts/integration-test.sh`，排在 `jvm upgrade` 之前）：`go run` 冷/热缓存、`GOENV` 持久化 `GOCACHE`、易失 exe 的 `jvm init --install` 拒绝、易失 exe 的 `doctor --fix` 跳过；断言注册表 PATH 与 profile 无新增。integration job 已有 Go + `make build`，无需改 workflow。
- [ ] `make fmt && make vet && make test` 通过；`go test -race ./internal/app/` 通过。
- [ ] `go run . version` 输出正常（守卫只跳过自举/写入，不影响命令本身）。
- [ ] 文档：`AGENTS.md` 对应段落已更新；`CHANGELOG.md` `Unreleased` 有该修复条目；diff 仅涉及需求 8 列出的文件。

## Out of Scope

- civitai-cli 仓库的同款守卫缺陷（独立仓库，另行处理）。
- `doctor` 对历史构建缓存残留的自动发现/清理（本机历史条目已清理完毕）。
- 发版（tag / 版本号）由用户另行决定，本任务只交付代码与文档。
- 白名单模式：不禁止 `go build -o <任意目录>` / 便携 zip 首次运行自注册；不改 `JVM_HOME` 显式重定向语义。
- 修改 `env.EnsureUserPath` / `shell.EnsureIntegration` 的写入内容与策略（本次只增加易失入口拦截，不改块格式、幂等逻辑与 PATH 拼装方式）。
- 解析 `$GOROOT/go.env`（需要 go 安装路径；该文件通常不含 GOCACHE/GOTMPDIR）。

## Notes

- 关键取舍：判定放在自举入口 + profile 写入入口，而不是 PATH/profile 的具体拼装处；`BootstrapEnabled` 与 `ExeInVolatileDir` 共用易失根集合，但前者保留 env/ldflags 两层开关。
- 集成测试可行性：integration job 已 `setup-go` + `make build`（`Bootstrap=off`），脚本内用 `JVM_NO_BOOTSTRAP= go run . version` 覆盖 job 级开关即可触发源码默认 `Bootstrap=on`；`jvm upgrade` 会下载并替换 `dist/` 下的二进制，故守卫用例必须排在它之前。
- 最重要的实测事实：`go run` 子进程里 `GOCACHE` 为空，必须自行计算默认缓存根；`go env -w` 的持久化值也不在环境变量里，必须读 go env 文件。详见 research。
- `go test` 的测试二进制本身位于 Temp/构建缓存下，`ExeInVolatileDir` 为真——测试不得依赖真实 `EnsureIntegration` 写入 profile。
