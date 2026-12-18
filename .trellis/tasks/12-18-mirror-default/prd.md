# Temurin 默认镜像策略评估

## Goal

评估「Temurin 默认走清华 TUNA 镜像」对非中国大陆用户的影响，给出决策（保持 / 改默认值 / 只补文档），再按决策实施。**本任务先评估后决策，决策前不改代码。**

## Background

- `internal/config/config.go`：`Mirror` 默认 `https://mirrors.tuna.tsinghua.edu.cn/Adoptium`，只有 Temurin 走镜像；其余发行版直连官方源。
- 已有防护（0.19.0）：下载前对镜像上的安装包做一次 HEAD 探测（状态码 / 文件类型 / 大小），探测不通直接走官方源；镜像下来的文件校验不过自动改从官方源重下。所以**镜像不可用时已能回退**，真正的问题只剩「可达但慢」与「镜像同步滞后」。
- 配置 `mirror = "none"` 与 `JVM_MIRROR` 已能关闭镜像。
- 作者与主要用户在中国大陆，默认值是有意的。

## 评估项（交付一份决策记录 `research/decision.md`）

1. 海外网络下 TUNA 的下载速度 vs 官方源（`github.com` release / adoptium.net），用多个地区的数据点（可请有海外环境的用户补测；本机不下 JDK，测量用 HEAD / 小范围 `Range` 请求，不拉整包）。
2. 镜像同步滞后的发生频率：`available` 的最新版本来自 foojay，镜像可能还没同步最新 patch → 探测 404 → 回退官方源，用户看到的是多一次 HEAD 与一行提示。核对回退提示文案是否让人困惑。
3. 候选方案：
   - A. 保持默认，只在 README / FAQ 写清楚怎么关（成本最低）。
   - B. 按系统区域 / 时区判断默认值（非 `zh-CN` 且时区非 `Asia/Shanghai` 等默认 `none`）。隐式行为，难解释、难测试。
   - C. 首次安装时探测两边谁快并写入配置。多一次网络开销，写配置有副作用。
   - D. 默认 `none`，国内用户自行开镜像（破坏性变更，需 CHANGELOG 醒目说明）。
4. 推荐方案与理由；若选 B/C/D，另写实现 PRD 更新到本文件。

## Acceptance Criteria

- [ ] `research/decision.md` 存在，含数据、四个方案的取舍与最终决定，并经用户确认。
- [ ] 若决定 A：README 与 `docs/commands*.md` 补镜像说明，纳入 `docs-faq` 的 FAQ（本任务只提供文案）。
- [ ] 若决定 B/C/D：本 PRD 补全 Requirements / Acceptance 后再开工；这时才可能需要 `design.md`。

## Out of Scope

- 为其他发行版增加镜像；自建镜像。
