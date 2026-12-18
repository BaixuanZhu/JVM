# 执行计划：为 jvm.exe 与安装器添加图标

前置：`task.py start` 后进入实现。

## 1. 生成图标

- 用 Python Pillow 在临时目录绘制 256×256 原创图标（蓝色渐变圆角方块 + 白色 `>_` 终端提示符），导出含 16/24/32/48/256 多尺寸的 `installer/jvm.ico`。
- 检查 16×16 可读性（必要时简化小尺寸线条），确认 ICO 目录包含所需尺寸。

## 2. 生成 Go 资源对象

- 仓库根目录执行：
  `go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64,arm64 --out rsrc --icon installer/jvm.ico --manifest none`
- 确认生成 `rsrc_windows_amd64.syso`、`rsrc_windows_arm64.syso`；检查大小合理且 `go-winres extract` 能从构建产物读回图标。

## 3. 修改 NSIS 脚本

- `installer/jvm.nsi` 在 `!include "MUI2.nsh"` 之后、`MUI_PAGE_*` 之前加入：
  - `!define MUI_ICON "jvm.ico"`
  - `!define MUI_UNICON "jvm.ico"`
- 不改 `DisplayIcon`、卸载逻辑和既有快捷方式。

## 4. 测试与构建配置

- 新增 `icon_test.go`（package main）：校验 `installer/jvm.ico` 头与尺寸、两个 `.syso` 存在且 COFF machine 正确（amd64 0x8664 / arm64 0xaa64）。
- `Makefile` 新增 `winres` 目标（pin go-winres v0.3.3）并在 `help` 中说明；不改 `build`/`build-dist` 流程。
- `AGENTS.md` 增补图标资源说明与 `make winres` 重新生成方式。
- `CHANGELOG.md` `Unreleased` 下新增 `### 变更` 条目记录图标变化。

## 5. 验证

- `make fmt && make vet && make test`（含 `icon_test.go`）。
- `GOOS=windows GOARCH=amd64 go list -f '{{.SysoFiles}}' .`、arm64 各确认对应 `.syso`。
- `make build GOARCH=amd64`、`make build GOARCH=arm64`、`make build-dist GOARCH=amd64` 等；用 `go run github.com/tc-hib/go-winres@v0.3.3 extract --dir <临时目录> <exe>` 核对 `dist/*/jvm.exe` 的图标资源。
- `make installer GOARCH=amd64`、`make installer GOARCH=arm64`；`extract` 核对 `setup.exe` 图标资源非默认。
- `goreleaser release --snapshot --skip=publish --clean`（若环境可用）；检查 `release-dist/` 双架构 zip/checksums 结构未变、zip 内 jvm.exe 带图标；不裸跑任何发行风味 exe。
- 清理临时目录，确认 `git status` 只有预期改动（`dist/`、`release-dist/` 已 gitignore）。

## 6. 收尾

- `task.py finish` / 归档流程按 Trellis 3.3–3.4 要求更新 spec（如 release-pipeline 需要补充图标资源契约则在 spec 中加一条）并提交（Conventional Commits 中文描述）。
