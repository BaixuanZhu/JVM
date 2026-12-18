# 文档补强：全局切换说明 / FAQ / 演示 GIF

## Goal

把审查中暴露的「用户不知道」补成文档：`use` 与自动切换是全局的；常见问题（杀软 / 代理 / IDE / CMD）；一个直观的演示动图。

## Background

- README「工作原理」只说「切换版本就是把 `current` 重新指向另一个版本目录，所以新开的终端直接使用新版本」，没说**已经在跑的其他终端与 IDE 也会被切走**；自动切换一节同样没提。
- README 第 9 行留着 `<!-- 待补：jvm use 21 之后 java -version 变化的 GIF -->`。
- 没有 FAQ。
- CMD：`use` 的输出已经有「未集成或老终端: 新开一个窗口即可」，只缺文档里的集中说明，**不改代码**。

## Requirements

1. **全局切换说明**（`README.md` / `README.en.md` 的「工作原理」，`docs/commands*.md` 的「cd 自动切换」与 `use` 相关处）：
   - 明示 `jvm use` 与 cd 自动切换改的是全局 `current`，会影响所有终端和已启动 IDE 的后续子进程；
   - 给三种应对：`jvm exec <版本> -- <命令>`（一次性、不影响他人）；`autoswitch = false` / `JVM_AUTOSWITCH=0`；（`session-use` 落地后）`use --session`。
2. **FAQ**（`docs/faq.zh-CN.md` + `docs/faq.md`，README 链接过去；避免 README 变长）：
   - IDE（IntelliJ / VS Code / Eclipse）里怎么指向 `~/.jvm/current`，或用 `jvm home` 取路径；
   - 杀软 / Defender 拦截 junction 或 `jvm.exe` 怎么办；
   - 公司代理：`HTTPS_PROXY` 是否生效（实施时先在代码里确认 `app` 的 HTTP 客户端是否读环境代理，**如实写**，不能凭印象）；
   - 镜像：默认 Temurin 走清华 TUNA、怎么关（`mirror = "none"`）；默认就是走清华镜像（2026-12-18 用户决定保持），镜像不可用时会自动回退官方源，如实写明即可；
   - CMD 为什么不会即时生效；
   - 「装好了但 `java -version` 还是旧的」排查步骤（`jvm doctor` / PATH 顺序 / 重开终端）；
   - 多个 JDK 同时存在时怎么看当前用的是哪个（`jvm current` / `jvm home`）。
3. **演示 GIF**：录制 `jvm install 21` → `jvm use 21` → `java -version` 的前后变化（≤ 10 秒、≤ 1 MB），放 `docs/assets/`，在 README 中替换注释。需要录屏素材：由用户提供，或实施阶段用终端录制工具（如 VHS / ScreenToGif）生成，工具选择在实施时与用户确认；不能满足时保留注释并在任务里记明。
4. 中英两份 README 与 commands 文档保持一致（项目现状是双语）。

## Acceptance Criteria

- [ ] README 中英与 `docs/commands*.md` 均含全局切换说明与三种应对，措辞一致。
- [ ] FAQ 中英各一份，每条都有可复制命令；代理一条经代码核实。
- [ ] GIF 已替换注释，或在本任务 notes 里记录阻塞原因。
- [ ] 所有文档内链接可达（相对路径检查）；CHANGELOG 不必记（纯文档）。

## Out of Scope

- 代码改动（CMD 提示、代理支持等若发现缺口，另开任务）。

## Notes

- **代理核实**：`internal/app/app.go` 的 `HTTPClient` 与 `DownloadClient` 未自定义 `Transport`，复用 `http.DefaultTransport`（即 `http.ProxyFromEnvironment`），实际支持 `HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY` 环境变量，不读 Windows 系统代理设置，已在 FAQ 中如实写明。
- **演示 GIF 阻塞原因**：本机未安装 VHS / asciinema / ScreenToGif 等终端录屏工具且无现成录屏素材（且约定不在本机下载安装 JDK），故暂保留 README 原注释待后续补录；`session-use` 落地后还需回来在全局切换说明里补充 `jvm use --session` 选项。
