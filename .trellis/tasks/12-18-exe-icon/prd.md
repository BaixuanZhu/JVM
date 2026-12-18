# 为 jvm.exe 与安装器添加图标

## Goal

给 `jvm.exe` 嵌入自定义 Windows 图标资源，并让 NSIS 安装器 `setup.exe` 与卸载程序 `uninstall.exe` 使用同款图标，使资源管理器、Windows 搜索（Win+S）与「设置 → 应用」不再显示系统默认的通用图标。

## Background

2026-12-18 用户反馈：装好 jvm 后，Windows 搜索「jvm」只显示灰色默认图标（「运行命令」），资源管理器里 `D:\Program Files\jvm\jvm.exe` 与 `uninstall.exe` 也都是默认图标，希望它们有自己的图标。

原因：`jvm.exe` 由 Go 直接编译，未嵌入 Windows 图标资源；`installer/jvm.nsi` 未设置 MUI 安装器/卸载器图标，使用 NSIS 默认图标。卸载项 `DisplayIcon` 已指向 `$INSTDIR\jvm.exe`，所以 exe 嵌入图标后应用列表也会跟着更新。

## Requirements

1. **图标资源**：新增一枚原创 `.ico` 图标（不直接使用 Java 咖啡杯等有商标风险的图形），按 Windows 图标规范包含多尺寸（至少 16/24/32/48/256），作为唯一图标源文件保存在仓库中（`installer/jvm.ico`）。
2. **jvm.exe 嵌入图标**：Go 编译产物（`make build` / `make build-dist` / GoReleaser 双架构构建）均内嵌该图标资源，资源按 `GOARCH` 正确选择（amd64 / arm64 的便携 zip 与安装器内 exe 都带图标）。构建流程不应因此新增运行时依赖或网络依赖。
3. **安装器与卸载程序图标**：NSIS 生成的 `setup.exe` 与安装出的 `uninstall.exe` 使用同款图标；开始菜单里已有的 `Uninstall jvm` 快捷方式随之显示该图标。不新增开始菜单应用快捷方式或桌面快捷方式。
4. **系统展示**：新安装或升级后，资源管理器中的 `jvm.exe`、Windows 搜索的 jvm 结果、卸载项（设置 → 应用）显示自定义图标。若系统图标缓存导致短暂未刷新，属系统行为，需在文档/说明中注明刷新方式。
5. **兼容既有契约**：不改变发布资产名、`checksums.txt` 内容、zip 只含单个 `jvm.exe` 的结构、`jvm upgrade` 自更新逻辑与 `install.ps1` 行为。
6. **文档与测试**：同步 `AGENTS.md`（图标资源与重新生成方式）和 `CHANGELOG.md` 的 `Unreleased`；增加轻量单测守卫图标资源存在且格式有效；构建产物图标资源经实际检查（双架构 + 安装器）。
7. **范围收敛**：只做图标资源与相关构建/文档改动；不改 CLI 行为、命令输出、版本号注入方式。

## Acceptance Criteria

- [ ] `installer/jvm.ico` 存在，是合法多尺寸 ICO（含 16/24/32/48/256 等尺寸），图案清晰可辨（终端风格原创图标）。
- [ ] 仓库根目录存在供 Go 链接的 amd64 / arm64 资源文件（`.syso`），`go list` 在对应 `GOOS/GOARCH` 下将其列为编译输入；`make build` 与 `make build-dist` 的 `dist/amd64/jvm.exe`、`dist/arm64/jvm.exe` 均包含图标资源。
- [ ] `make installer GOARCH=amd64` 与 `GOARCH=arm64` 成功产出 `setup.exe`；检查 `setup.exe` 与其中的 `uninstall.exe` 图标资源为自定义图标，而非 NSIS 默认图标。
- [ ] `goreleaser release --snapshot --skip=publish --clean` 通过（双架构 zip 内 `jvm.exe` 带图标；不运行产出的 exe，避免自举污染本机）。
- [ ] `go vet ./...` 与 `go test ./...` 通过；新增的图标资源单测通过。
- [ ] `CHANGELOG.md` 的 `Unreleased` 记录该用户可见变更；`AGENTS.md` 记录图标源文件、`.syso` 生成方式与修改图标后的重新生成步骤。
- [ ] 不新增运行时依赖，不改变版本号注入，不改动发布资产命名与 checksums 契约。

## Out of Scope

- 开始菜单/桌面「应用快捷方式」（用户本次诉求是让现有 exe/搜索结果有图标；且 jvm 是 CLI，快捷方式需额外设计打开终端的方式）。
- 用 `install.ps1` 创建快捷方式或写入卸载项。
- 已有安装目录里的文件自动替换：需用户重装新版安装器或等新版本发布后 `jvm upgrade`（便携 zip 内的新 exe 自带图标）；旧 `uninstall.exe` 需重跑新版安装器更新。
- 版本信息（PE VersionInfo）随发版动态注入：本次仅嵌入图标，不把静态版本号写进资源文件。
- 自定义安装器界面品牌图（header/welcome bitmap）等超出图标范围的改动。

## Notes

- 用户本机安装目录为 `D:\Program Files\jvm`（自定义目录）；图标嵌入 exe 本身，不依赖安装路径，任意 `InstallDir` 生效。
- Windows 会缓存资源管理器/搜索/应用列表图标；更新后若未立刻变化，可重启资源管理器、重建图标缓存或等待搜索索引刷新，属预期系统行为。
