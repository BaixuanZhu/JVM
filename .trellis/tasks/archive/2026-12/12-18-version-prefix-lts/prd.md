# 版本前缀匹配与 lts / latest 关键字

## Goal

让用户不必记住 `21.0.13.1+2` 这类完整版本号：`jvm install 21.0` 取 21.0.x 里最新的一个；`jvm install lts` / `jvm install latest` 取最新 LTS / 最新 GA 大版本。

## Background

实测（2026-12-18）：

- `jvm install 21.0` → 「没有找到 temurin 的 21.0 版本 (最新是 21.0.13.1+2, 用 jvm install temurin@21 装最新)」
- `jvm install lts` / `latest` → 「无效的版本号: lts (请输入大版本号, 例如 21、17、11)」

**这是对一条已写进代码的既定设计的反转**。`junction.ResolveVersion` 的注释写明「不接受半截版本号（如 25.0.4）：不同发行版版本号格式不一，半截形式语义模糊……两种形式，清晰可预测」；`cmd/rc.go` 注释也写 `.jvmrc` 与命令行参数「保持严格语义（半截版本号报错）」；`docs/commands.zh-CN.md` 说 `.jvmrc` 里半截版本号走严格匹配。`app.IsPureMajor` 是 Resolve 路由的唯一「取该大版本最新」形态（`.trellis/spec/backend/version-parsing.md` 的 Contract）。所以实施前**必须先由用户拍板**，见下方「待决策」。

## 决策记录

- **2026-12-18 用户选定方案 B**：`install` / `use` / `exec` 接受点分数字前缀，`pin` 原样写入，`uninstall` 永不接受前缀。
- **2026-12-18 用户确认保留 `lts` / `latest`**，范围按推荐：只用于 `install`（`use` / `exec` / `pin` 拒绝并提示）；LTS 以 foojay 的 `term_of_support` 为准，与 `available` 的 LTS 列同源。下文第 2、3 项即为定稿，无待决项。

## 待决策（已全部回答，保留原文供查）

1. ~~要不要放宽「半截版本号」？~~ **已选 B**。三档原文保留供查：
   - **A（最小）**：不放宽匹配规则，只改进未命中时的报错：把「最新是 X」改为列出该前缀下的候选 2–3 个并给出可直接复制的命令。零设计风险。
   - **B（推荐）**：`install` / `use` / `exec` 接受「点分数字前缀」（`21.0`、`21.0.13`），按段边界匹配，取匹配集合里语义最新的；`pin` 原样写入；**`uninstall` 永不接受前缀**（破坏性操作必须精确，或用既有的 `--all`）。
   - **C**：B 再加 `.jvmrc` 的前缀也变为合法（B 里 `use` 无参读 `.jvmrc` 时本来就走同一个解析函数，所以 B 与 C 的差别只在文档承诺与回归测试）。
2. **`lts` / `latest` 关键字**：只用于 `install`（需要远程大版本列表，`available` 已有 LTS 标记），`use` / `exec` / `pin` 拒绝并给出提示（离线时没有 LTS 清单，写进 `.jvmrc` 也不可复现）。是否接受这个范围？
3. **发行版内 LTS 的定义**：Disco 的 `term_of_support` 为 `lts` 视为 LTS（与 `available` 表格的 LTS 列同源）；microsoft / graalvm 本身只有 LTS 线，`latest` 取其最大大版本。

## Requirements（以推荐方案 B + 关键字只限 install 为准）

1. **前缀匹配规则**（`install`，远程列表）：输入形如 `^\d+(\.\d+)*$` 且不是纯大版本、且与该大版本列表里的版本名**精确匹配落空**之后，按**段边界**取前缀匹配的全部版本，选语义最新者（`app.CompareVersions`）：`21.0` 命中 `21.0.1`、`21.0.13+9`、`21.0.13.1+2`，**不**命中 `21.01` / `21.00`；`21.0.1` 不命中 `21.0.13+9`。
2. **精确优先**：任何能精确匹配的输入，行为与今天完全一致（含 `jdk-` 前缀别名、semeru 短形）。前缀匹配只在精确匹配与既有宽松写法都落空之后才登场。
3. `use` / `exec`（本地已装集合）使用同一套匹配语义（共享一个纯函数，不在 `junction` 与 provider 两处各写一份）。
4. `pin` 原样写入前缀；`.jvmrc` 读取后与命令行同一规则解析。
5. `jvm install lts`：取该发行版最新的 LTS 大版本的最新 patch；`jvm install latest`：取最大的 GA 大版本。可带发行版：`jvm install corretto@lts`。`temurin-ea@latest` 无意义，报明确错误。
6. 命中前缀 / 关键字时，**回显解析结果**：`21.0 → 21.0.13.1+2（temurin）`，让用户知道装了什么。
7. 前缀匹配到的版本集合为空时，错误文案沿用既有「没有找到…（最新是…）」。
8. `uninstall`、`update`（只收大版本）、`installFromZip`（版本串原样用作目录名）不接受前缀 / 关键字，行为不变；传入时报与今天一致的错误。
9. `jvm install lts` 对已安装的同版本不重复下载（沿用既有 already-installed 判定）。

## Acceptance Criteria

- [ ] 表驱动单测覆盖版本形态注册表（`version-parsing.md` 的各发行版形态）：Temurin `21.0.13+9` / `21.0.13.1+2` / `jdk8u512-b09`、Corretto `21.0.12.8.1`、Zulu `21.0.13.0.3+1`、Semeru `21.0.13.0` / `21.0.5+11_openj9-0.48.0`、Dragonwell、Kona `17.0.4.b2`、Microsoft `21.0.13.1-1`：前缀 / 精确 / 段边界 / 不匹配各一例；`8` 线的 dot-less 形态不被前缀误吞。
- [ ] 离线对拍（`TestParityOffline` 同类夹具）：`Resolve("21.0")` 在夹具上取到预期版本，不新增网络请求（`ListVersions` 同一份列表，不调 `/ids` 超过选中候选）。
- [ ] `lts` / `latest` 在 x64 与 ARM64（ARM64 没有包的大版本不参与）下取值正确；`available` 的 LTS 标记与 `lts` 解析同一数据源。
- [ ] `uninstall 21.0` 仍报错；`update 21.0` 仍报错；`.jvmrc` 写 `lts` 给出明确错误。
- [ ] `scripts/integration-test.sh` 新增用例（CI 跑）：`install temurin@21.0` 之类的真实解析 + 回显，再 `use 21.0`、`exec 21.0 --`。**不在本机下 JDK 包验证。**
- [ ] 更新 `.trellis/spec/backend/version-parsing.md`（Contract 里加「前缀匹配」一节与「不接受前缀的命令」清单）、AGENTS.md 的 `ResolveVersion` / adapter 描述、`docs/commands*.md`、CHANGELOG。

## Out of Scope

- dot-less 形态（`8u512`、`jdk8u512-b09`）的前缀；正则 / 通配符（`21.*`）；语义范围（`>=17`）。
- `use lts` / `use latest`（需要离线 LTS 清单）。
