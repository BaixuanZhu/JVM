# install --use 与 list --size

## Goal

减少「装完还要再敲一条 use」与「看不到磁盘占用」两处小摩擦。均为**显式开启**的选项，默认行为不变。

## Background

- `jvm install X` 装完只打印提示「jvm use X 切换」，用户需再敲一次（首装用户尤其容易困惑）。
- `jvm list` 没有占用空间信息；`uninstall` 确认时也不说会释放多少。每个 JDK 约 300 MB 以上，多版本并存时用户想知道清理收益。

## Requirements

1. `jvm install <版本> --use`（短名 `-u`）：安装成功（含「已安装」的幂等命中）后紧接着执行与 `jvm use <同一版本>` 相同的切换。要点：
   - **不能**在二进制里改父 shell 环境，当前终端的刷新依赖 shell wrapper（wrapper 只在 `$args[0] -eq 'use'` 时刷新）。所以 wrapper 也要认 `install ... --use`，或者让 `--use` 在输出里提示「当前终端请再执行 jvm use X」。**实施前先决策**：倾向让 wrapper 识别（需 shell 集成版本号 +1，与 `session-use` 的 v4 合并成一次升级，避免连升两个版本）。
   - 本地 zip 安装（双参数形式）也支持 `--use`。
2. `jvm list --size`：新增「大小」列（`123.4 MB` / `1.2 GB`）。计算目录总大小要遍历文件，多版本可能慢，所以**默认不算**。`list --json --size` 加字段 `size_bytes`；不带 `--size` 的 JSON 与表格字节级不变。
3. `jvm uninstall` 的确认文案加「将释放约 N MB」（单个目录遍历，成本可接受）；`-y` 路径不受影响；`--all` 汇总释放总量。
4. `jvm cache` 已有大小显示，沿用同一个字节格式化函数（找到并复用，不新写一份）。

## Acceptance Criteria

- [ ] 单测：大小格式化边界（0、1023 B、1 MB、1.5 GB）；目录大小计算用临时目录造文件；`list --size` 表格与 JSON 快照；不带 `--size` 输出逐字不变。
- [ ] `install --use` 的解析与「安装成功 → 切换」的编排单测（provider 用假实现）；wrapper 脚本改动（若选择让 wrapper 识别）有脚本断言；`scripts/integration-test.sh` 增加 `install --use` 用例（CI 跑，不在本机下 JDK）。
- [ ] 帮助 / 补全 / `docs/commands*.md` / CHANGELOG 同步。

## Open Questions

- 是否值得：`install --use` 要动 wrapper，收益是少敲一条命令；若觉得不值，降级为「装完后若当前没选版本，提示语更醒目」，本任务缩小为文案。
- `list --size` 的 Windows 目录大小：junction / 符号链接要跳过，避免重复计算 `current`。

## Out of Scope

- 安装后自动询问（交互式 Y/n）；磁盘配额管理；缓存 zip 的大小（`cache` 已有）。
