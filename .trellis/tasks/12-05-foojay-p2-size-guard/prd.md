# P2 下载尺寸护栏：Asset.Size 与下载后尺寸核对

## Goal

`app.Asset` 新增可选字段 `Size`（压缩包字节数，`<= 0` 表示未知），`internal/jdk` 据此在下载完成后核对实际字节数。它是"没有校验和的包"（Corretto 历史版本，用户决定 D8；zulu 的 17 个老版本，父任务 design 的 Q3 已决定不补校验和来源）唯一的主动护栏：防截断与损坏，防不了篡改，文案里不说满。切换之前没有 provider 填 `Size`，新分支一次都不会触发。

## Background

- 现状（`internal/jdk/jdk.go` 的 `Install`）：缓存未命中 → `remoteSizeMB(asset.ZipURL)` 对官方直链发一次 HEAD，只为显示"大小约 X MB" → 下载到缓存路径（`MirrorURL` 非空走 `downloadWithFallback`，否则直连）→ `readTopFolder` → 校验和（`Checksum` 为空则跳过）→ 解压。`cacheHit` 对没有校验和的 Asset 只要文件存在且非空就复用。
- 没有校验和的包现在只有两道被动检查：`.part` 改名的原子性（下载完整才有最终文件）和解压时的 zip 结构。服务器提前断开但状态码是 200、或镜像上的文件被换过，截断的包会被当成完整的装进去。
- foojay 的列表项带 `size`（压缩包字节数），不知道时是 **-1**（`foojay.Package.Size` 的注释）。父任务 design §5.4（D8 的护栏）与 §5.5（`Asset` 新增 `Size`）。
- `DownloadFile` 也被 `internal/upgrade` 复用，签名与默认行为不能变。

## Requirements

**R1 `app.Asset.Size int64`**

- 语义写进注释：压缩包字节数；`<= 0` 表示未知，jdk 包不核对。M1 起由适配器从 foojay 的 `size` 填，-1 归一为 0。其余字段语义不变。

**R2 下载后核对，只对没有校验和的包是硬闸门**

- `Checksum` 为空且 `Size > 0`：下载完成后实际字节数必须等于 `Size`。来自镜像 → 删除缓存文件与 `.part`，提示一行"镜像文件尺寸不符（期望 X，实际 Y），回退官方源"，继续走官方源；来自官方 → 删除缓存文件与 `.part`，返回错误，不进入解压，并提示一条出路：可手动下载安装包后用 `jvm install <distro@版本> <zip文件>` 本地安装（本地安装不核对尺寸）。
- 出路提示的理由（复核时补，2026-12-05）：没有校验和的包一旦元数据里的 `size` 过期，远程安装这一个版本会一直失败；现成的出路是本地包安装，但报错原文没提。提示只在官方源也没过闸门时出现，恰好一行。
- `Checksum` 非空：以校验和为准。尺寸不符但校验和通过时照常安装，提示一行"尺寸与元数据不符（期望 X，实际 Y），校验和一致"。
- 理由：foojay 的元数据会过期（M0 实测 17 条内联校验和过期；Adoptium 重传的 `8u342-b07.1` 与原包字节数不同）。有校验和可依时再拿 `size` 做硬闸门，等于让一个可能过期的字段把合法的包拦在外面。这一条与父任务 design §5.5 的字面表述不同，**提请评审确认**（见 Notes）。

**R3 `cacheHit`**

- `Checksum` 为空且 `Size > 0`：缓存文件的字节数必须等于 `Size`，否则视为未命中、重新下载。对没有校验和的包这是缓存路径上唯一的完整性闸门。
- 其余情况行为不变。

**R4 显示**

- `Size > 0` 时"大小约 X MB"直接取 `Size`，不再对官方直链发 HEAD；`Size <= 0` 时仍调 `remoteSizeMB`。少一次请求，也避免镜像可用时先去碰官方源。

**R5 与断点续传的关系**

- `.part` 不核对（它本来就是半截），续传完成、改名成最终文件之后才核对。核对失败时 `.part` 已不存在，删最终文件即可。

**R6 测试（httptest，沿用 `jdk_test.go` 现有的搭法）**

- 没有校验和、`Size > 0`：镜像回的字节少于或多于 `Size` → 删文件、回退官方、最终文件来自官方且尺寸正确；官方回错尺寸 → 返回错误，缓存文件与 `.part` 都不存在，没有进入解压；镜像与官方都回正确尺寸 → 用镜像，不请求官方。
- 有校验和、`Size > 0`：尺寸不符但校验和一致 → 安装成功并有提示；尺寸相符但校验和不符 → 走原来的校验失败路径（既有行为）。
- `Size <= 0`：不核对。
- `cacheHit`：无校验和、`Size > 0`、缓存文件尺寸不符 → 未命中；相符 → 命中；`Size <= 0` → 原行为。
- `Size > 0` 时服务器没有收到 HEAD 请求；`Size <= 0` 时收到。

**R7 文档**

- `AGENTS.md` 的 `internal/jdk/`、`internal/app/` 两条补上 `Size` 与尺寸核对的一句话。

## 约束

- 只动 `internal/app/asset.go`、`internal/jdk/`（及其测试）和 `AGENTS.md` 的对应条目。不改 `cmd`，不改 provider（M1 之前没有 provider 填 `Size`），不改 `DownloadFile` 的签名与默认行为。
- `Size <= 0` 时行为与现在逐字一致。
- 不引入新依赖；注释与文案用中文；错误用 `fmt.Errorf("...: %w", err)` 包裹。
- 与 M0 不重叠：M0 不动这两个位置。共享文档只有 `AGENTS.md`，改之前重新读最新内容，只追加自己的条目。

## Acceptance Criteria

- [x] AC1（R1）`app.Asset` 有 `Size int64`，注释写明 `<= 0` 表示未知；`go build ./...` 通过，现有 provider 一行未改。
- [x] AC2（R2）没有校验和的包：镜像尺寸不符回退官方、官方尺寸不符报错并清理文件且带一行本地安装的出路提示（官方通过时不出现），两条路径都有 httptest 用例。
- [x] AC3（R2）有校验和的包：尺寸不符但校验和一致时照常安装；校验和不符时仍是原来的失败路径。
- [x] AC4（R3）`cacheHit` 的三种情况各有断言。
- [x] AC5（R4）`Size > 0` 时不发 HEAD，`Size <= 0` 时照旧。
- [x] AC6 既有的 `internal/jdk`、`internal/app` 表测一行未改且全部通过（`Size <= 0` 时行为不变的证据）。
- [x] AC7 `make fmt`、`make vet`、`make test`、`make test-race` 通过。
- [x] AC8（R7）`AGENTS.md` 已同步。

## Out of Scope

- 让 provider 填 `Size`：M1。
- 镜像探测的"HEAD 加校验"（父任务 design §5.5）：那是选源之前对镜像的判断，属于 M2；本任务是下载之后对文件的判断。
- zip 结构校验的增强：现有 `readTopFolder` 与解压失败处理已覆盖，不动。
- 无校验和时的警告文案（D8）：M1。

## Notes

- **两处取舍已获用户确认（2026-12-05）**：R2（有校验和的包不以尺寸为硬闸门）与 R4（`Size` 已知时省掉 HEAD）按本 PRD 现稿执行。前者偏离父任务 design §5.5 的字面表述，理由见 R2；后者 design 没提，是顺手的收益。
- end-to-end 要等 M2：切换之前没有 provider 填 `Size`，新逻辑只能靠单测覆盖（父任务 `prd.md` 的子任务地图）。

## 验收记录（2026-12-05）

- 主会话独立验证：`make fmt` / `make vet` / `make test` / `make test-race` 的等价命令全过。
- trellis-check 全范围复核通过（只改了 4 处注释精度）。
- 复核后补：官方源没过尺寸核对时加一行本地安装的出路提示（R2），新增用例覆盖提示的出现与不出现。
- 既有不对称（非本任务引入）：有校验和的包从镜像下到坏文件不回退官方；记在 M1 `design.md` §11，留给 M2 评估。
