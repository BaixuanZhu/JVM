# 设计：为 jvm.exe 与安装器添加图标

## 方案概览

三层独立但共用一个图标源文件：

1. **图标源**：`installer/jvm.ico`（多尺寸 ICO，16/24/32/48/256）。由原创设计生成，使用蓝色渐变圆角方块 + 白色终端提示符 `>_`，小尺寸保持清晰。
2. **exe 资源**：用 `go-winres`（pin v0.3.3）从 `.ico` 生成 `rsrc_windows_amd64.syso` 与 `rsrc_windows_arm64.syso`，提交在仓库根目录（package main 目录）。Go 编译时按文件名 `_windows_<arch>` 自动只链接匹配当前 `GOOS/GOARCH` 的 `.syso`，因此 Makefile `build`/`build-dist` 与 GoReleaser 的 amd64/arm64 构建都无需改动即可带上图标。`.syso` 是二进制提交物，正常构建无需安装 go-winres、无需联网；仅在换图标时需要重新生成。
3. **安装器资源**：`installer/jvm.nsi` 定义 `MUI_ICON` / `MUI_UNICON` 指向同一 `jvm.ico`（相对脚本目录），NSIS 把图标编进 `setup.exe`，并在写入 `uninstall.exe` 时带上同款图标。已有 `DisplayIcon` 指向 `$INSTDIR\jvm.exe`，exe 带图标后「设置 → 应用」自动生效，无需安装额外 `.ico` 到 `$INSTDIR`，也不改卸载清理列表。

## 关键决策与理由

- **为什么提交 `.syso` 而不是构建时生成**：Go 的图标嵌入只能在链接期通过资源对象完成；在 Makefile / goreleaser hook 里调用 `go run go-winres` 会让每次构建依赖网络与工具版本，并把改动散到 `.goreleaser.yaml` 和 CI。提交两个 `.syso`（每个几 KB 到几十 KB）使构建离线、确定，所有现有构建入口自动生效。
- **为什么只生成图标资源**：`go-winres simply --manifest none` 只写 `RT_GROUP_ICON`/`RT_ICON`，不写静态 VersionInfo；项目版本号由 ldflags 单一注入，静态版本资源会与真实版本不一致且容易过期。也不改 manifest（保持 Go 默认行为）。
- **为什么不动 `install.ps1` / `jvm upgrade`**：便携 zip 内的 `jvm.exe` 由同一构建产出，天然带图标；`jvm upgrade` 替换 exe 后图标随之更新。`uninstall.exe` 由安装器生成，下次重装新版安装器即更新。
- **为什么不加开始菜单应用快捷方式**：用户诉求是 Windows 搜索（显示「运行命令」的 `jvm.exe`）与资源管理器图标；内嵌 exe 图标即可解决。CLI 快捷方式需要 `cmd /k` 包装，属额外 UX 决策，不在本次范围。

## 文件清单

- 新增 `installer/jvm.ico`（图标源）
- 新增 `rsrc_windows_amd64.syso`、`rsrc_windows_arm64.syso`（go-winres 生成，提交）
- 修改 `installer/jvm.nsi`：在 MUI 页面定义前加 `MUI_ICON` / `MUI_UNICON`
- 新增根目录 `icon_test.go`：校验 ICO 头/尺寸、两个 `.syso` 存在、COFF machine 分别匹配 amd64（0x8664）/ arm64（0xaa64）
- 修改 `Makefile`：新增可选目标 `winres`（`go run github.com/tc-hib/go-winres@v0.3.3 simply ...`）用于重新生成 `.syso`，正常 build 目标不变；help 补充一行
- 修改 `AGENTS.md`：Setup/Architecture 合适位置说明图标资源与重新生成命令
- 修改 `CHANGELOG.md`：`Unreleased → 变更` 增加图标条目

## 图标生成与资源生成

- 图标用 Python Pillow（本机已有）绘制并打包多尺寸 ICO；生成脚本不常驻仓库（图标二进制即源资产）。设计需检查 16×16 下笔画仍可辨。
- `.syso` 生成命令（Makefile `winres` 目标）：
  ```bash
  go run github.com/tc-hib/go-winres@v0.3.3 simply \
    --arch amd64,arm64 --out rsrc \
    --icon installer/jvm.ico --manifest none
  ```
  产出 `rsrc_windows_amd64.syso` / `rsrc_windows_arm64.syso`。
- NSIS 脚本相对路径按脚本目录（`installer/`）解析，`MUI_ICON "jvm.ico"` 有效；需放在 `!include "MUI2.nsh"` 之后、页面宏之前。

## 验证方式

- `go test ./...` / `go vet ./...`（根目录新增 `icon_test.go` 读取图标与 `.syso` 做结构断言）。
- `GOOS=windows GOARCH=amd64 go list -f '{{.SysoFiles}}' .` 与 arm64 确认匹配的 `.syso` 进入编译。
- `make build GOARCH=amd64` / `make build GOARCH=arm64`、`make build-dist` 两架构；用 `go run github.com/tc-hib/go-winres@v0.3.3 extract --dir <tmp> <exe>` 确认 exe 内含图标资源（同时验证 amd64 与 arm64，无需执行 exe）。也可用 PowerShell `[System.Drawing.Icon]::ExtractAssociatedIcon` 辅助核对 amd64。
- `make installer GOARCH=amd64` / `arm64`；对 `setup.exe` 做同样 resource 检查；如需核对 uninstall.exe 图标可静默解包/查看 NSIS 收据或信任 MUI_UNICON 编译路径（不向本机执行安装器，避免改写 PATH/注册表）。
- `goreleaser release --snapshot --skip=publish --clean`（只检查产物，不裸跑任何发行风味 exe，遵守 release-pipeline spec 的防自举污染约定）。
- `git status` 核对未产生 `dist/`/`release-dist/` 入库或无关改动。

## 风险与回滚

- `.syso` 文件名/架构必须与 Go 目标匹配；`icon_test.go` + `go list` 双重确认。
- 图标在 Windows 搜索/资源管理器中有缓存，验收以 exe 内嵌资源为准，UI 刷新用重启资源管理器/重建图标缓存确认。
- 回滚直接删除 `.syso`、还原 `jvm.nsi` 两行宏定义与文档条目即可，无数据/兼容性影响。
