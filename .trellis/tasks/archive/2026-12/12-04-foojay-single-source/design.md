# 下载源层重构设计方案 v2：foojay 单一元数据源

| 项目 | 内容 |
| --- | --- |
| 状态 | 已定稿（2026-12-04 用户确认 D1–D10，进入 Trellis 规划）。本文同时保存在父任务 `.trellis/tasks/archive/2026-12/12-04-foojay-single-source/design.md`，两份内容一致。2026-12-05 按 M0 对拍的实测结论修订：改动汇总在 §10，正文里被实测推翻的句子已就地更正 |
| 日期 | 2026-12-04 |
| 取代 | v1《下载源层重构方案：foojay Disco API + 双层镜像架构》 |
| 影响范围 | `internal/provider/*`（9 个适配器包删除，新增 `provider/foojay`）、`internal/checksum`（新包）、`internal/jdk`（镜像探测与尺寸核对）、`internal/app`（`CompareVersions` 修复）、`internal/junction`（`semverLess` 改为委托）、`scripts/integration-test.sh`、文档 |

## 1. 结论

1. v1 的四条前提被 12-04 线上实测证伪（§2），v2 据此重写。
2. 不保留 legacy 可行：10 个发行版（含 `temurin-ea`）在 foojay 都有完整数据。发行版差异从"9 套 HTTP 适配器"收敛为 10 张 profile，每张只是几个纯函数。
3. 校验和全部回到厂商官方源。只有 **Corretto 的历史版本**（不是该大版本最新 patch 的那些）在 foojay、CDN、官方仓库里都没有校验值。这一类容忍无校验：默认"警告并继续"，不加开关，并加尺寸护栏（D8）。
4. 目录命名不变：现有安装目录、`.jvmrc`、缓存 zip 全部兼容，不做迁移。
5. foojay 成为单点。缓解手段是不信任它的 `latest` 与版本字段（客户端自己过滤、命名、排序），加上现有 10 分钟缓存与 CI 金丝雀。
6. `app.CompareVersions` 有一个现存 bug（§9.1），新设计的"最新版"计算依赖它。修复随本次重构的版本一起发布，不单独出补丁版（D10），落在 M0 作为排序基础。
7. 大版本列表"有包就列"：LTS 与 STS 一视同仁，不看维护状态、不设下限，每行显示客户端算出的最新 patch（D9）。

## 2. 实测结论（2026-12-04）

原始数字见附录 A。

| # | 结论 | 对方案的影响 |
| --- | --- | --- |
| C1 | foojay 收录 31 个发行版，本项目 9 个 distro id 全在列。EA 走 `release_status=ea`，Temurin EA 数据完整（28 线 25 个构建），内联 checksum 抽测与 Adoptium 相等（M0 全量核对后发现对被重传的构建不成立，见 C16） | 10 个发行版全部可迁，EA 不必砍 |
| C2 | `/ids/{id}` 的 `checksum`：temurin、zulu、graalvm（gds 托管）给 sha256，liberica 给 sha1；microsoft、semeru、kona、graalvm（archive 托管）为空但有 `checksum_uri`；**corretto、dragonwell 连 `checksum_uri` 都空** | 校验和按发行版定来源（§5.4） |
| C3 | `java_version` / `distribution_version` 不能当命名键：microsoft 重发包与原包同为 `21.0.13.1`；temurin 8 是 `8.0.514+1`；semeru 丢 OpenJ9 段；kona 多出 `+1`；dragonwell、corretto 8 与现命名不一致；semeru 8 线被截断成 `8.0.51` | 命名改从 filename 派生（只有 build 号在个别发行版取自 `java_version`，§5.2）；不读直链里的 tag——2026-12-05 决定（Q5）：为取名逐包调 `/ids` 不值得 |
| C4 | `packages?version=21` 是字面量匹配，只回 `21+35`；不带 `version` 才是全量列表（每发行版 43–520 KB、1.7–4.0 s） | 全量列表加客户端归并，是所有命令的数据源 |
| C5 | `latest=available` 不可信：dragonwell 8/11/21 回 Extended，microsoft 11/17 的 x64 回未重发包，semeru 8 回 `8.0.482.1`（IBM 已发 `8.0.512.0`）。`latest_build_available` 同样不可靠 | "最新"在客户端算 |
| C6 | `major_versions?maintained=true` 是全局列表（7/8/11/17/21/25/27，20 KB），没有发行版维度；不带过滤时也不含 EA-only 大版本（28 不在列） | 初版据此取 maintained ∩ 有包；定稿改为有包就列（D9），GA 侧不再请求这个端点 |
| C7 | 结果里混着不该装的变体：zulu / liberica / corretto 的 fx 包，dragonwell 的 Extended / Experimental / jmods / `-fix`，graalvm 的创新线 `25i6`，semeru 的 OpenJ9 milestone | 每张 profile 需要一个 Accept 过滤 |
| C8 | 延迟（本机，每次新建连接）：foojay 单次约 1.25 s，全量列表 1.7–4.0 s，`/ids` 约 1.25 s；清华 HEAD 0.13 s | install 路径是列表加 `/ids` 两跳 |
| C9 | 国内 Adoptium 镜像只有清华一家（每个大版本/架构目录只留最新 patch，没有 26 线）。华为云镜像站与 corretto.aws 对不存在的路径返回 `200 + text/html` | 镜像探测不能只看状态码 |
| C10 | corretto 历史版本直链可下载（21.0.2、21.0.9 HEAD 200），v1 与代码注释里的"历史 403"已过期。但 CDN 无旁路文件，`corretto-downloads` 仓库只有"最新"索引，GitHub release 无资产 | Corretto 历史版本是唯一无校验源的一类 |
| C11 | dragonwell 的 `direct_download_uri + ".sha256.txt"` 五条线全部返回官方 SHA256；foojay 里 Standard 风味五个大版本齐全 | dragonwell 校验和有解 |
| C12 | 按 §5 的 profile 规则对拍 46 个（发行版, 大版本）组合，41 个与厂商官方"最新"一致；5 个不一致全是 liberica，且新规则选出的包发布时间更晚（§9.2） | 规则可用；liberica 的差异是现有适配器的问题 |
| C13 | `packages` 列表项没有 `direct_download_uri`、`checksum`、`checksum_uri`。这三个字段只在 `/ids/{id}` 里，返回单元素数组，共 7 个链接类字段。列表项有 `filename`、`size`、`major_version`、`term_of_support`（取值 `lts` / `sts` / `mts`）；`id` 是 32 位十六进制字符串 | 需要直链或校验和的路径每包多一次 `/ids`；版本名一律从列表项（以 `filename` 为主）推出，不调 `/ids`（原稿写"只有 dragonwell 例外"，已按 Q5 取消，§5.2） |
| C14 | 用现有二进制实跑 10 个 provider 的 `available --refresh`（x64 与 aarch64）得到基线：zulu、liberica、microsoft 各 4 行且写死 LTS 线，semeru 6 行，corretto 7 行，graalvm 2 行，dragonwell、kona 各 5 行；temurin 14 行，其中 ARM64 下 12 行"最新版本"是 N/A | 这是 M0 对拍的标准答案来源；"有包就列"之后的变化见 §5.10 |
| C15 | 列表里混着 latest 别名：corretto 有 13 条 `amazon-corretto-{N}-x64-windows-jdk.zip`，版本段只有一个大版本号，内容是该版本某个过期补丁的快照（别名 21 的大小等于 `21.0.9.10.1`，别名 8 等于 `8.472.08.1`）。其余发行版里形如 `graalvm-jdk-21`、`zulu14.27.1-ca-jdk14`、`bellsoft-jdk12` 的是真实的 GA 首发构建，不是别名 | Accept 不能只匹配前后缀，要能识别并拒绝别名；录制夹具里的每个条目都必须归入"接受"或某个已知拒绝原因（§5.2） |
| C16 | **foojay 的内联 `checksum` 是索引时的快照，厂商重传包后不更新**（M0，2026-12-05）：temurin `17.0.19+10`、temurin-ea `28+11` 到 `28+19` 的大部分构建，两个架构共 17 条的内联值与 Adoptium 的 `.sha256.txt` 旁路不同，旁路与 Adoptium API 一致。只有内联值的 zulu、liberica 核对 149 条全部与厂商 API 一致 | temurin、temurin-ea 的来源链改成旁路优先（§5.4）；有旁路的发行版不能拿内联值当真值 |
| C17 | **zulu 的 `java_version` 有损，同名多包有三类**（M0）：`java_version` 压掉版本段末尾的零（`17+35` 对 `17.0.0+35`）、丢掉四段式的第四段（`21.0.13+1` 对 `21.0.13.0.3+1`）、46 个纯 JDK 条目没有 build 号。同一个版本名下的多个包分三类：同一个文件的两套名字、同一 OpenJDK 版本的两次构建（只有一次带校验和）、同一个 build 打包两次。另有 17 个版本名（x64）完全没有校验和，Azul CDN 上也没有旁路 | zulu 的名字改成"文件名里的 Java 版本 + build 号"（§5.2）；同名去重先留带校验和的（§5.3）；无校验和的 17 个按 D3 警告并继续，不补 Azul Metadata API（Q3，2026-12-05 决定） |
| C18 | **`javafx_bundled=false` 会静默丢包**（M0）：foojay 把 liberica 早期还没有 `-full` 后缀时的 16 个单包（其中 15 个是 legacy 能装的版本）和 corretto 8 线的 2 个包标成 `javafx_bundled=true`。实测带该参数 liberica x64 回 183 条，不带是 379 条 | 列表请求不带这个参数，变体过滤全部在 `Classify` 里按文件名做（§5.1） |
| C19 | **其余在 M0 录下来的上游事实**：microsoft 的 filename 与直链是 aka.ms 标签（重发包带序号），不是 CDN 文件名，终址与 legacy 的 ZipURL 逐字相同；Adoptium 重发包沿用原文件名（`jdk-17.0.9+9.1`），8u302 / 8u342 在 foojay 里各有原包与 `.1` 重传包两条同名条目；`architecture` 字段在同一发行版内混用 `x64` 与 `amd64`；`latest_build_available` 指向过期的构建（semeru 8） | microsoft 的 `ZipURL` 迁移后变成 aka.ms 链接；temurin 加重发包例外表；规则不读 `architecture` 与 `latest_build_available` |

## 3. 目标与非目标

**目标**

- G1：10 个发行版收敛为 1 个通用适配器加 10 张 profile，legacy 适配器全部删除。
- G2：校验和按发行版取厂商官方源；无源的一类明示并加护栏，默认警告并继续。
- G3：国内用户装 Temurin 优先镜像，镜像不可用自动回退，全程无感（保持现状）。
- G4：新增发行版的成本是加一张 profile（纯函数加表测），不写 HTTP 代码。
- G5：迁移零丢失。现有能查到、能安装的大版本与版本名一个不少，目录名逐字不变，由对拍门禁机械保证（§6）。

**非目标**

- N1：镜像规则表、模板引擎、健康度、内嵌快照、`metadata.json`。候选链实际只有清华一条，等出现第二条规则再做。
- N2：接入新发行版。
- N3：JRE、JavaFX 捆绑包、其他 libc 与架构。
- N4：对 foojay 数据错误做本地纠错。能做的是不被它带偏（§5.3），发现后报告上游。

## 4. 架构

```
cmd/ (install/available/outdated/update ...)
   │  只依赖 provider.Provider 接口，不改动
   ▼
internal/provider/foojay/        唯一的 Provider 实现
   ├── client.go                 Disco API 客户端：List(distro, arch, status, extra) / ByID(id)
   ├── provider.go               通用适配器：按 profile 参数化，实现 Provider 接口
   ├── profiles.go               10 张 profile：Classify / ReleaseName / OrderKey / Checksum / Mirror
   └── parity_*_test.go          对拍：离线对拍（常驻）+ 现网采集（build tag parity，M0–M1 临时）
internal/checksum/               校验和取数与解析（纯函数解析器：sha256sum 双列 / BSD md5 / 裸 hex / 两个 JSON 索引）
internal/jdk/                    下载层：契约不变，新增 Asset.Size 核对与镜像探测校验
internal/app/                    CompareVersions：版本段与 +build 分开比较，全仓唯一比较器
internal/junction/               semverLess 改为委托 app.CompareVersions，删掉重复的比较逻辑
internal/provider/foojay/testdata/   录制的 foojay 响应（夹具）与 legacy 标准答案（oracle）
```

要点：

- **Provider 接口与 `app.Asset` 契约不变**。`ZipURL` 仍是官方直链，`MirrorURL` 仍是镜像直链，`Checksum` / `ChecksumAlgo` / `ReleaseName` 语义照旧，`jdk.Install` 的"镜像优先、失败回退"不动。`Asset` 新增可选字段 `Size`。
- **发行版知识不消失，只是换了形态**。v0.16.1 的 8 系版本名、v0.18.1 的 Microsoft 重发标签、semeru 的三代 tag、kona 的 `.bN`、dragonwell 的资产命名，这些教训从"9 个包的 HTTP 解析代码"变成 profile 里的命名函数与注释，每条仍然有表测。
- **删除**：`internal/provider/{temurin,corretto,microsoft,zulu,liberica,graalvm,dragonwell,kona,semeru}` 及其测试；`Configurable` 与 `ConfigureAll` 保留（foojay 适配器消费 arch 与 mirror）。

## 5. 详细设计

### 5.1 Disco API 用法

响应统一是 `{"result": [...], "message": "..."}` 包装。

| 用途 | 请求 | 说明 |
| --- | --- | --- |
| 全量列表 | `GET /packages?distro={d}&architecture={a}&operating_system=windows&archive_type=zip&package_type=jdk&release_status={ga\|ea}` | 不带 `version`，也不带 `javafx_bundled`（C18）。每发行版一次，大版本、最新 patch、历史列表都从这一份归并 |
| 详情 | `GET /ids/{id}` | 返回 `direct_download_uri`、`checksum`、`checksum_type`、`checksum_uri`。install 必调，遇到同名多包时每个同名条目都要调。取名不用它（Q5，2026-12-05 决定） |
| EA 按大版本列 | 全量列表参数加 `version={major}` | EA 包的 `distribution_version` 就是该大版本号本身（如 `28`），字面量匹配恰好可用（25 条、20 KB）。不带 `version` 的 EA 全量有 1879 条、1.5 MB，不要拉 |

两条硬约束（2026-12-04 实测）：

- **列表项没有直链和校验和**。`direct_download_uri`、`checksum`、`checksum_type`、`checksum_uri` 只在 `/ids/{id}` 里，所以 install 路径必然是"列表加 `/ids`"两跳。`available -a` / `--major` 只用到版本名，一律从列表项推出，不调 `/ids`（`cmd` 只消费 `ListVersions` 每条的 `ReleaseName`）。
- **`/major_versions` 不再使用**。GA 大版本有包就列（D9）。EA 大版本靠探测发现：对"GA 最大大版本 +1、+2"各请求一次 `release_status=ea&version={major}`，有包即算。依据是 JDK 大版本连续，同一时刻至多两个未 GA 的大版本有 EA 构建（2026-12-04 实测 28 有 25 条、29 为 0 条）。

**不使用的字段**：`java_version`（zulu 只从中取 build 号，并与文件名的版本段交叉核对，见 §5.2）、`javafx_bundled`（C18）、`distribution_version`（不读）、`latest_build_available`、`latest=available` 参数。原因见 C3、C5、C17、C18。

接口参数的全表与逐个实测的结论见 M0 `research/baseline-2026-12-04.md` §1.5（2026-12-05 对照 `/parameters` 与 OpenAPI）：`checksum_type`、`directly_downloadable`、`version_by_definition` 实测无效或不可信；另有 v4.0，列表项直接带 `direct_download_uri` 但没有校验和，装包仍要调 `/ids`，所以不换。

### 5.2 profile

```go
// profile 是单个发行版在 foojay 上的全部差异。
type profile struct {
    Name, DisplayName string
    Distribution      string                       // foojay 的 distro 参数; 与 Name 只在 EA 上不同 (EA 包挂在 temurin 名下)
    ReleaseStatus     string                       // "ga" / "ea"
    ExtraQuery        string                       // 如 "&javafx_bundled=false" (实际没有 profile 用它, 见 C18)
    Classify          func(Package) string         // 归类：空串表示接受，否则返回拒绝原因
    Rejects           []string                     // 已知的拒绝原因；Accept = Classify 结果为空串
    Prepare           func([]Package) error        // 归类之后、命名之前的整批预处理 (zulu 借 build 号); nil 表示不需要
    ReleaseName       func(Package) (string, error) // 目录命名，只读列表项自己的字段 (Q5)；推不出时返回错误，不猜
    OrderKey          func(name string) string     // 排序前的归一化，默认原样
    Prefer            func(a, b *entry) *entry     // 同名去重的偏好；nil 表示交给默认规则 (§5.3)
    Checksum          []checksumSource            // 校验和来源链，纯数据声明；取数与解析在 internal/checksum
    TolerateMissingChecksum bool                  // 来源链全部落空时警告并继续 (D8), 默认报错中止
    Mirror            *mirrorRule                  // 可选镜像规则
}
```

十张 profile 的内容。`{arch}` 指 foojay 请求里的架构参数（`x64` / `aarch64`）：

| 发行版 | 额外参数 | Accept：保留什么 | ReleaseName 怎么来 | 排序特例 | 校验和来源 |
| --- | --- | --- | --- | --- | --- |
| temurin | — | `OpenJDK{N}[U]-jdk_{arch}_windows_hotspot_{v}.zip`。GA 首发包的文件名有的没有 `U`（`OpenJDK17-jdk_…_17_35.zip`），有的有（`OpenJDK21U-jdk_…_21_35.zip`） | `v=8u514b01` 得 **`jdk8u514-b01`**（`jdk` 前缀保留）；否则最后一个 `_` 换成 `+`：`21.0.13.1_2` 得 `21.0.13.1+2`，`17_35` 得 `17+35`。重发包查例外表（`17.0.9+9.1`，C19） | — | Adoptium 的 `.sha256.txt` 旁路（`checksum_uri`）优先，foojay 值兜底；sha256（C16） |
| temurin-ea | `release_status=ea` | `OpenJDK{N}[U]-jdk_{arch}_windows_hotspot_{N}_{B}-ea.zip` | `{N}+{B}-ea-beta` | — | 同 temurin：旁路优先，foojay 值兜底；sha256 |
| zulu | — | 文件名含 `-jdk`，不含 `fx`、`crac`；没有 `-jdk` 段的早期命名拒绝 | 文件名里的 Java 版本 + build 号，如 `21.0.13.0.3+1`、`17.0.0+35`、`8.0.514+1`。build 号取 `java_version`，缺的向同一 Java 版本的兄弟条目借（C17） | — | foojay 值，sha256；17 个老版本没有任何校验和，警告并继续（不补 Azul Metadata API，Q3 已决定） |
| liberica | — | 文件名不以 `-full.zip` 结尾；`1.8.0` 这种早期记法拒绝 | `bellsoft-jdk{v}-windows-{a}.zip` 里的 `v`。x64 的文件名里架构写作 `amd64`。早期单包的文件名不带 build 号（`bellsoft-jdk11.0.5-…`），build 号取 `java_version` 里的（C18） | — | foojay 值，sha1 |
| microsoft | — | `microsoft-jdk-{label}-windows-{arch}.zip` | `label`，重发标签 `21.0.13.1-1` 原样保留 | `17.35.1` 视为 `17.0.0` | `checksum_uri`，即 aka.ms 的 `.sha256sum.txt` |
| corretto | — | `amazon-corretto-{v}-` 加三种后缀之一：`windows-{arch}-jdk.zip`、`{arch}-windows-jdk.zip`、`windows-{arch}.zip`，且**版本段必须带点**。借此拒绝 13 条 latest 别名（`amazon-corretto-{大版本号}-x64-windows-jdk.zip`，内容是过期快照，C15） | `v`，如 `21.0.13.1.2`、`8.514.01.1` | — | 官方 `indexmap_with_checksum.json`，只覆盖每大版本最新 patch |
| graalvm | — | `graalvm-jdk-{v}_windows-x64_bin.zip`，`v` 只含数字和点，创新线 `25i6-` 自然不匹配 | `v`，如 `25.0.5.1`、`25.0.5.0.3` | 同名去重：archive 与 gds 各挂一份的（`25.0.1`–`25.0.4`、`24.0.2`）取 `download.oracle.com` 那条，与现状的直链一致 | gds 托管的有 foojay 值；archive 托管的只有 `checksum_uri`（Oracle `.sha256` 裸 hex）。重名文件两种来源已逐一验证相等 |
| dragonwell | — | 只认 `Alibaba_Dragonwell_Standard_{v}_x64_windows.zip`；排除 Extended、Experimental、jmods、`-fix`，以及无风味前缀的早期条目（`Alibaba_Dragonwell_8.11.12_…`，tag 形如 `dragonwell-8.11.12_jdk8u332-ga`，与现状一致地不列） | 文件名里的版本段，原样：`21.0.13.1.14.2`、`8.31.30`、`17.0.4.0.4+8`。不读 release tag（Q5） | — | `direct_download_uri + ".sha256.txt"` |
| kona | — | `TencentKona-?{v}.bN_jdk_windows-x86_64(_8uNNN)?_signed.zip`；排除 fiber、vector | 文件名里的版本：`21.0.13.1`。build 后缀 `.b1` 不进名字，其余 build 保留（`17.0.4.b2`）。不读 release tag（Q5） | — | 官方 SHA256 索引 `kona-v1.json` 命中用之；否则 `checksum_uri`，`.md5` |
| semeru | — | `ibm-semeru-open-jdk_x64_windows_{v}.zip`；排除 `-mN`、`rc`、x86-32、jre、msi、debugimage、testimage | 按文件名：新式原样 `21.0.13.0`（过渡期的 6 条查封闭表 `semeruTransitional`，沿用 tag 的写法）；旧式 `{v}_{B}_openj9-{x}` 得 `{v}+{B}_openj9-{x}`；8 线 `8u482b08_…` 得 `8u482-b08_…`。同一个 zip 的两个 tag 合成一个名字（Q5） | 旧式 8 线归一为 `8.0.482+8…` | `checksum_uri`（GitHub `.sha256.txt`）；与别的 tag 重复挂载的条目两个字段都空，旁路是直链加 `.sha256.txt` |

几处说明：

- **zulu 的名字是"文件名里的 Java 版本 + build 号"**（M0 修订，原稿是直接用 `java_version`）。它的文件名不带 build 号，build 号只能从 `java_version` 取；但 `java_version` 本身有损（C17），直接拿它当名字会把同一个 Java 版本拆成两个名字、丢掉四段式的第四段。现在的规则与现有适配器从 Azul API 拼出的结果逐字一致，对拍零缺失。
- **dragonwell、kona 的名字来自文件名，写法与 legacy 不同（Q5，2026-12-05 决定）**。legacy 按 GitHub release tag 起名（`21.0.13.1.14+2`、`17.0.4.1`），tag 只在 `/ids` 的直链里；为换一种写法给全部条目各调一次 `/ids` 不值得。这是 D1 的唯一例外：dragonwell 55 个版本名换成点分写法，kona 3 个重建包变成 `17.0.4.b2` 这种，semeru 少一个同 zip 的别名。包一个不少，对拍按文件一一对应（§10.4）。
- **temurin 8 线的名字带 `jdk` 前缀**：`jdk8u514-b01`。Adoptium 的 release_name 就是 `jdk8u514-b01`，没有 `jdk-` 可剥，现有目录是 `temurin-jdk8u514-b01`。v2 初稿误写成 `8u514-b01`，2026-12-04 定稿时更正。这类错误正是 M0 对拍要机械拦截的。
- **Accept 的形态是"归类"，不是布尔**。每个 profile 把列表项分成"接受"或某个已知的拒绝原因（javafx、crac、Extended、创新线、milestone、别名……）。运行时落入未知形态的条目直接丢弃，不猜；但录制夹具上的测试要求每个条目都能归类，出现未归类的就失败。这样上游改命名会在重录夹具时暴露，而不是让用户的 `jvm install 21` 整体报错。
- **解析失败一律报错，不猜**。通过归类的条目如果推不出名字，就是上游命名变了，报错并提示升级 jvm，与 Microsoft 重发包那次的事后约定一致。
- **精确版本匹配**：拿用户输入与列表里各包的 ReleaseName 比对，命中后只对那一个条目调 `/ids`。
- **校验和的声明与取数分属两处**。来源链是 `profiles.go` 里的纯数据（`[]checksumSource`，顺序按发行版定：temurin、temurin-ea 旁路优先，其余先 foojay 的值，再厂商旁路或索引）；`internal/checksum` 只收 URL、格式、算法这类原始参数，两边互不导入，在通用适配器里对接。这样 `internal/checksum` 可以作为一个独立任务与 M0 并行（父任务 `prd.md` 的"执行顺序与并行"）。

### 5.3 排序与去重（"最新"在客户端算）

- 通用规则：点分版本段与 `+build` 分开比较，先逐段比版本段（短的补零），再比 build。GA 首发的 `N+B` 归一为 `N.0.0+B`。这条规则落在 `app.CompareVersions` 里，`junction.semverLess` 改为委托它，不新增局部比较器。
- 发行版特例只做归一化，不写比较逻辑：microsoft 的 `17.35.1`（JDK 17 GA 首发的历史记法）视为 `17.0.0`；semeru 旧式 8 线 `8uNNN-bNN_…` 归一为 `8.0.NNN+NN_…`，否则会排在新式 `8.0.512.0` 之上。
- 这两处归一化只作用于远端"最新"的计算。本地已装目录之间的选择（`junction.semverLess`，决定 `jvm use <大版本>` 选哪个目录）用通用规则，不带发行版特例，与现状一致。
- 去重：同一文件名、同一 tag 的条目只留一条（dragonwell、temurin 有重复条目）；ReleaseName 相同时，profile 的 `Prefer` 钩子优先（graalvm 25.0.4 在 archive 与 gds 各挂一份，取 archive；temurin 取 release tag 与名字相符的那条），否则留 foojay 给了内联校验和的，再比文件名自然序（`zulu8.44.0.11` 大于 `zulu8.44.0.9`）。"先留带校验和的"是 M0 对拍后定的：zulu 同名多包里没有校验和的那条，要么是同一 Java 版本的另一次构建，要么是同一文件的另一个名字（C17）。**`Resolve` 遇到同名多包时必须把每个同名条目的 `/ids` 都取回来再选**，没有详情时会退到文件名自然序。
- 对拍结果见 C12。原型用这套规则算出的 46 个"最新"里，除 liberica 外全部等于厂商官方值。

### 5.4 校验和

来源链按 profile 定义，顺序是"foojay 有值用 foojay，否则取厂商旁路或索引"：

| 来源 | 适用 | 算法 | 取数方式 |
| --- | --- | --- | --- |
| foojay `/ids` 值 | zulu、liberica、graalvm（gds 托管） | sha256 / sha1 | 无额外请求。M0 全量核对：内联值 149 条与厂商 API 逐字相等。temurin、temurin-ea 的内联值有 17 条过期（C16），不走这一行，直接走旁路 |
| `checksum_uri` | temurin、temurin-ea（**优先**，C16）、microsoft、semeru、kona、graalvm（archive 托管） | sha256 / md5 | 多一次 GET。三种格式：sha256sum 双列、BSD md5、裸 hex |
| 同名旁路 | dragonwell | sha256 | `direct_download_uri + ".sha256.txt"`，五条线已验证 |
| 静态索引 | corretto（最新 patch）、kona | sha256 | `raw.githubusercontent.com/corretto/corretto-downloads` 的 `indexmap_with_checksum.json`；`tencent.github.io/konajdk` 的 `kona-v1.json`（滞后 1–2 个季度，所以 kona 保留 md5 兜底） |
| 无 | corretto 历史版本 | — | 见下 |

关于 Corretto 历史版本（D8）：

- 范围只有这一类：`corretto@<版本>` 且该版本不是所在大版本的最新 patch。
- 行为：照常安装，打印一行警告"该版本没有官方校验和，跳过完整性校验"。这是默认行为，不加开关。
- 护栏：下载后核对文件尺寸等于 foojay 给的 `size`，再做 zip 结构校验。这两道只能防截断与损坏，防不了篡改，文案里不说满。
- AGENTS.md 的 Security considerations 把它写成一条明确的窄例外，替换掉现在"校验旁路缺失时报错中止"的绝对表述。

`ChecksumAlgo` 取值不变（sha256 / sha1 / md5），`jdk.fileHash` 不改。

关于 zulu 的 17 个无校验和版本（M0 实测补充，C17）：机制与 Corretto 历史版本相同（profile 上 `TolerateMissingChecksum`，警告并继续，加尺寸护栏），范围是 x64 的 10、12、13、14、6.0.49、6.0.53、7.0.51、7.0.65、7.0.76、7.0.80、7.0.85、8.0.40、8.0.60、9.0.0、9.0.1、9.0.4、9.0.7。其中 9.0.0、9.0.1、9.0.4 三个现有适配器能校验（走 Azul Metadata API），迁移后变成无校验，是校验强度上的退步；其余 14 个现有适配器本来就装不了（10、12、13、14 是按名字装不到的 GA 首发包）。**已决定（2026-12-05，附录 B 的 Q3）**：接受现状，不给 zulu 补 Azul Metadata API 作为第二个校验和来源（"不要平白增加复杂度"）。规则层的"警告并继续"声明是定稿。

### 5.5 镜像（最小改动）

- 契约不动：`ZipURL` 官方、`MirrorURL` 镜像，`jdk.Install` 的"镜像优先、失败回退"照旧。
- 镜像规则写在 profile 旁边的内置表里，目前一条：temurin，`{mirror}/{major}/jdk/{arch}/windows/{filename}`。`filename` 取 foojay 的 `filename` 字段，不从版本号推导。
- 探测改为"HEAD 加校验"：状态码 2xx、`Content-Type` 不是 `text/html`、有 `Content-Length` 时等于 `size`，三者都满足才用镜像。清华每个大版本只留最新 patch，所以请求的不是该大版本最新包时直接跳过探测。
- `Asset` 新增 `Size int64`（foojay 的 `size` 字段，0 表示未知）。下载完成后尺寸不符视为该源失败：来自镜像则删文件回退官方，来自官方则删文件报错。
- 不做：规则表外置、模板引擎、健康度降权、doctor 镜像状态页。`doctor` 可选加一项"元数据源可达性"（P2）。

### 5.6 缓存

- `~/.jvm/available-cache.json` 的契约不变：条目级 10 分钟 TTL，`patchOf` 仍是 LatestPatch 的唯一入口，`--refresh` 照旧。新适配器的 `LatestPatch` / `ListVersions` 从列表归并而来，上层无感。
- 进程内按（distro, arch, status）记忆列表，同一条命令内不重复拉取。
- 列表本身不落盘。需要时再加，届时并入同一个文件，不另开 `metadata.json`。
- 可选增强（P1）：foojay 不可达时，`available` / `outdated` 允许使用已过期的缓存条目并标注"数据可能过期"。没有 legacy 之后这是唯一的降级手段，属于对 query-cache 契约的有意修改，需要同步 `.trellis/spec/backend/query-cache.md`。
- 可选增强（P1）：dragonwell 的"id 到名字"映射长期缓存（§5.2）。**已不适用（2026-12-05，Q5）**：版本名只由列表项推出，不再有按 id 取名字的请求。

### 5.7 大版本展示（D9：有包就列）

- `Available()` = 该架构的列表经 Accept 过滤后**有包**的全部大版本。LTS 与 STS 一视同仁，不看维护状态，不设下限。每行"最新版本"是客户端按 §5.3 算出的该大版本最新 patch。
- LTS 标记取 `term_of_support == "lts"`（另两个取值是 `sts`、`mts`），同一大版本内取最新那个包的值。
- 2026-12-04 按严格 Accept 规则实测（x64）：temurin 8 / 11 / 16–27；zulu 6–27；semeru 8 / 11 / 16–27；corretto 8 / 11 / 15–27；liberica 8 / 11–27；graalvm 17 / 20–25；microsoft 11 / 16 / 17 / 21 / 25；dragonwell、kona 各 8 / 11 / 17 / 21 / 25。
- ARM64 只列该架构有包的大版本：temurin 21 / 23；microsoft 11 / 16 / 17 / 21 / 25；zulu 16–19 / 21 / 25 / 27；liberica 11 / 16–27。现状里 temurin、zulu 那些"最新版本 = N/A"的行不再出现。
- 各架构无包时报"该发行版没有 Windows ARM64 构建，可改用 temurin 或 microsoft"，与现在的文案一致。

### 5.8 EA（temurin-ea）

- 列表：`release_status=ea` 加 `version={major}`，按大版本拉；大版本的发现见 §5.1。
- 展示的大版本：EA 有包、且 GA 列表里没有的大版本（当前是 28，最新构建 `28+26-ea-beta`）。GA 之后自动消失，不再写死。
- 无镜像（清华不同步 EA），直连 GitHub，与现状一致。

### 5.9 配置

- `mirror` 仍是字符串、仍是清华根地址，`JVM_MIRROR` 不变。v1 的 `[mirror] strategy` 不做。
- 新增一个关闭值（暂定 `mirror = "none"`），表示不走镜像直连官方。空串仍表示"未设置，用默认"。

### 5.10 用户可见变化

现状一列是 2026-12-04 用现有二进制实跑的结果（C14）。

| 命令 | 现状 | 迁移后 |
| --- | --- | --- |
| `available`（temurin，x64） | 8 / 11 / 16–27，共 14 行 | 不变 |
| `available temurin`（ARM64） | 14 行，其中 12 行最新版本是 N/A | 只列有包的 21 / 23 |
| `available zulu` | 11 / 17 / 21 / 25 | 6–27，共 22 行（ARM64：16–19 / 21 / 25 / 27） |
| `available liberica` | 11 / 17 / 21 / 25 | 8 / 11–27，共 18 行（ARM64：11 / 16–27） |
| `available semeru` | 8 / 11 / 17 / 21 / 25 / 26 | 8 / 11 / 16–27，共 14 行 |
| `available corretto` | 8 / 11 / 17 / 21 / 25 / 26 / 27 | 8 / 11 / 15–27，共 15 行 |
| `available microsoft` | 11 / 17 / 21 / 25 | 增加 16 |
| `available graalvm` | 21 / 25 | 17 / 20–25，共 7 行；25 线最新从 `25.0.4` 变为 `25.0.5.1` |
| `available dragonwell` / `kona` | 8 / 11 / 17 / 21 / 25 | 不变 |
| `available dragonwell`（最新版本列）、`dragonwell -a` / `--major`、`install dragonwell@…` | 版本名 `21.0.13.1.14+2`、`11.0.32.28` | 版本名换成文件名里的点分写法 `21.0.13.1.14.2`、`11.0.32.28.9`（Q5）；老写法不再匹配 |
| `install kona@…` | 重建包叫 `17.0.4.1`、`11.0.16.1`；`8.0.11` 是 b2 那个包 | 重建包叫 `17.0.4.b2`、`11.0.16.b2`、`8.0.11.b2`；`8.0.11` 这个写法不再匹配（foojay 列表里 8.0.11 只有 b2 那个包，没有 b1）（Q5） |
| `install semeru@8u352-b08-openj9-0.35.0` | 能装（与 `8u352-b08_openj9-0.35.0` 是同一个 zip） | 这个别名不再单列，用 `8u352-b08_openj9-0.35.0`（Q5） |
| `available liberica` 的最新版本 | 21 线 `21.0.13.0.3+5` | 21 线 `21.0.13.1+5`（§9.2） |
| `available -a` / `--major` | microsoft / corretto / graalvm 每个大版本只有最新一条 | 完整历史 |
| `install corretto@<历史版本>` | 装不了 | 可用，无校验和，带警告 |
| `outdated` / `update` | 10 月 CPU 版本被误判为已是最新 | 正确提示 11 月补丁（§9.1） |
| `available liberica -a` / `--major`、`available semeru -a` / `--major` | GA 首发包（`17+35`）排在列表顶部，`11.0.33+11` 排在 `11.0.33.1+5` 之前 | 列表顺序纠正（§9.1 的修复，随本版本发布；表格的「最新版本」列不变） |
| 其余命令 | | 不变 |

## 6. 测试与质量

| 类型 | 内容 |
| --- | --- |
| 对拍门禁（M0 建，M0 与 M1 各过一次） | 两步。**现网采集**：用现有 legacy 适配器跑 `Available` / `LatestPatch` / `ListVersions` / `Resolve`，结果存成标准答案；同时录制 foojay 的列表与 `/ids` 响应。**离线对拍**：profile 纯规则层在录制数据上重算，与标准答案比。M1 交付后再跑一次"legacy 现网对新适配器现网"。验收：legacy 有最新版本的大版本零丢失；版本名零缺失、同名同包；"最新"的差异全部归因（liberica、graalvm 25 属 legacy 缺陷，其余必须解释）；对拍报告落在 M0 任务目录 |
| 单测 | 每张 profile 的 Classify / ReleaseName / OrderKey 用录制的真实响应做表测，夹具里的每个条目都要能归入"接受"或已知拒绝原因；`checksum` 解析器三种格式；排序与去重；`CompareVersions` 补 `21.0.13+9` 对 `21.0.13.1+2`、`21+35` 对 `21.0.1+12`、semeru `_openj9` 尾巴等用例；`junction.semverLess` 委托后的回归用例 |
| 集成 | `scripts/integration-test.sh` 现有全发行版用例保留，按 §5.10 更新断言；新增"corretto 历史版本安装 + 警告文案"用例 |
| CI 金丝雀（每周） | 没有 legacy 之后唯一的滞后检测：脚本对 temurin（Adoptium API）、microsoft（aka.ms 重定向）、zulu（Azul API）三家比较 `jvm available <distro> --json` 的最新 patch 与厂商官方值，不一致标红 |
| 镜像健康（每周） | 对清华当前各文件的 HEAD 探测，镜像改版当天发现 |

## 7. 里程碑

| 里程碑 | 内容 | 验收 | 粗估 |
| --- | --- | --- | --- |
| M0 对拍门禁 | `CompareVersions` 修复与 `junction.semverLess` 委托；录制 foojay 响应为夹具；采集 legacy 标准答案；profile 纯规则层（模型、10 张 profile、列表归并）；对拍 harness | §6 对拍门禁的离线部分通过；CLI 行为除 §9.1 的修复外不变 | 2–3 天 |
| M1 基建 | disco 客户端（列表与 `/ids`）、通用适配器实现 Provider 接口（暂不进全局注册表），在适配器里对接并行任务 P1 的校验和取数与 P2 的 `Asset.Size` | 单测全绿；live 对拍通过（legacy 现网对新适配器现网） | 2–3 天 |
| M2 切换 | 注册 foojay provider，删除 9 个 legacy 包与现网采集，镜像探测校验，集成脚本更新 | 集成全绿，`go vet` / `go test` / `-race` 通过 | 2–3 天 |
| M3 收尾 | AGENTS.md（架构、安全、网络白名单）、README、`.trellis/spec/backend/version-parsing.md`、CHANGELOG 定稿；CI 金丝雀已作为并行任务 P3 在 M1 期间完成 | 评审通过 | 1–2 天 |

合计 7–11 天（v1 是 14–19 天，且不含删除 legacy）。P1、P2、P3 与主线并行，不另占时间。

### 7.1 执行顺序与并行

完整的子任务地图与并行依据在父任务 `prd.md`，这里只列结论：

- 验收门禁串行：M0 → M1 → M2 → M3。
- `internal/checksum` 包（P1）与 `Asset.Size` 加下载后的尺寸核对（P2）不依赖 M0 的任何产出，也不与 M0 改同一批文件，作为两个轻量任务与 M0 同时做。
- CI 金丝雀与镜像健康（P3）不依赖任何代码，在 M1 期间做。
- M0 内部的步骤顺序、GitHub 额度带来的等待、可同时进行的环节，见 M0 `implement.md` 的"顺序与并行"。

## 8. 风险与对策

| 风险 | 概率 | 对策 |
| --- | --- | --- |
| foojay 宕机或国内访问劣化 | 中 | 单点，接受。10 分钟缓存；过期缓存降级（P1）；错误文案点明是元数据源不可达 |
| foojay 数据错误（版本字段、latest 标记） | 高（已有多例，C3、C5、C17–C19） | 不依赖这些字段；profile 解析失败即报错不猜；CI 金丝雀 |
| foojay 内联校验和过期 | 确定（已见 17 条，C16） | 有旁路的发行版旁路优先；P1 的解析器以 legacy 标准答案为对照做全量核对；CI 金丝雀 |
| foojay 新补丁收录滞后 | 中 | 本地无解，金丝雀发现后报告上游；`outdated` 文案注明数据来自 foojay |
| 上游改文件名或 tag 格式 | 中 | 落入未知形态的条目运行时丢弃、重录夹具时测试暴露（§5.2）；通过归类但推不出名字的条目报错不猜 |
| dragonwell 命名依赖 GitHub 直链里的 tag，且每包一次 `/ids` | 中 | 失配即报错；M0 夹具覆盖五个大版本的全部合规包；id 到名字的映射长期缓存（M1 评估）。**已不适用（2026-12-05，Q5）**：版本名只由列表项推出，不读 tag，不为取名调 `/ids` |
| Corretto 历史版本无校验 | 确定 | 窄例外写进安全约定；尺寸与 zip 结构护栏；安装时明示 |
| foojay 请求限额未知 | 未知 | 全量 `available` 一次 10 个列表请求，`/ids` 仅 install 与表格的"最新"行使用（dragonwell 的展示自 Q5 起不再需要）；M0 观察响应头与限流表现 |
| 大版本列表变长，出现 JDK 6 / 7 这类很旧的大版本（zulu 22 行、semeru 14 行） | 确定（D9 的直接结果） | CHANGELOG 的"变更"段写明"有包就列"；README 说明 LTS 列怎么辨认 |
| §9.1 的修复随本版本发布，发版前 `outdated` / `update` 推不动 11 月补丁 | 确定（用户接受，D10） | 修复排在 M0 最先合入 main；期间若因别的原因出补丁版，会自然带上 |

## 9. 顺带发现的现存问题

与本次重构无关，但都是这轮对拍暴露出来的。§9.1 随本次重构的版本修复（D10）；§9.2、§9.3 不改 legacy 代码，迁移后由新规则自然修正。

### 9.1 `CompareVersions` 把 `+build` 与版本段混比（随本次重构版本修复）

`app.CompareVersions` 按非数字字符切段后逐段比较，于是 `21.0.13+9`（切段 `21,0,13,9`）被判定大于 `21.0.13.1+2`（切段 `21,0,13,1,2`）。影响 `outdated`、`update`（`cmd/outdated.go:85`、`cmd/update.go:146`、`cmd/update.go:233`），`junction.semverLess` 是同款逻辑。

现状是：装着 10 月 CPU 版本（Temurin 与 Zulu 的 `11.0.33+10`、`17.0.21+9`、`21.0.13+9`、`25.0.5+8`、`26.0.2+10`）的用户，`jvm outdated` 报"均为最新 patch"，`jvm update` 报"已是最新 patch (21.0.13+9, 比远端 21.0.13.1+2 新)"，11 月的补丁推不下去。同组内并存两个版本时，`jvm use 21` 也会选中 `21.0.13+9`（这一条是读代码的推断，没有实跑验证）。2026-12-04 实跑 `available` 的"已装"列显示，本机装的正是 `21.0.13+9`、`17.0.21+9`、`25.0.5+8` 这几个 10 月 CPU 版本。

修法就是 §5.3 的通用规则。corretto、microsoft、kona 的版本名里没有 `+build`，dragonwell 的版本名没有撞位的形态，这四家不受影响（用新旧两种规则对标准答案的版本列表排序，结果相同）。liberica 与 semeru 受同一处修复影响的是版本列表（`available -a` / `--major`）的顺序：GA 首发的 `17+35`、`25+36_openj9-0.55.0` 此前排在列表顶部，`11.0.33+11` 排在 `11.0.33.1+5` 之前，修复后各归其位（共 12 个（架构, 大版本）组，见 M0 `design.md` §11.6）；它们的 `LatestPatch` 不走排序，所以这两家提供给 `outdated` / `update` 与 `available` 表格的"最新版本"不变（`outdated` / `update` 本身因这次修复而变化的部分见上）。（2026-12-05 M0 评审更正：原稿写的是"semeru 不受影响"。）

### 9.2 liberica 适配器的"最新"落后一个安全更新

BellSoft API 对 21 线有两个条目同时标了 `latestInFeatureVersion`，现有适配器取第一个，得到 `21.0.13.0.3+5`（GitHub 发布于 10-26）。更新的 `21.0.13.1+5` 发布于 11-18，`updateType` 是 `cspu`。foojay 给的也是后者。11 / 17 / 25 / 26 线形态相同，发布时间未逐一核实。迁移后由 §5.3 的排序自然修正。

### 9.3 graalvm 25 线的最新版停在 `25.0.4`

现有适配器只在 `download.oracle.com/graalvm/{major}/archive/` 上顺序 HEAD 三段式版本号。`25.0.4` 是 200，`25.0.5`、`25.0.5.1` 是 404，而 CPU 线最新 `25.0.5.1` 实际托管在 gds.oracle.com（foojay 的直链，HEAD 200）。迁移后由 foojay 列表修正。

### 9.4 M0 对拍新发现的 legacy 问题（不改 legacy，迁移后自然消失）

- **temurin 的版本列表每个大版本只回最新 20 条**。8 / 11 / 17 线实际各有 25 / 27 / 26 个版本名。
- **zulu 的版本列表只列写死的 LTS 线**（11 / 17 / 21 / 25），且每个大版本缺最新的几条（Azul 的列表端点不回）；JDK 6 / 7 与 8.0.40、8.0.60、9.0.7 等 10 个老版本按名字装不了。
- **temurin-ea 最早的 5 个构建**（`28+2` 到 `28+6`）按名字解析失败。
- **kona `17.0.4` 装不了**：release 里的 `.md5` 旁路文件其实是整个 JDK zip，现有适配器读到 60 秒超时才报错。
- microsoft、corretto、graalvm 的版本列表只回每个大版本最新一条；liberica 能按名字装、但列表只列 4 条 LTS 线。合计 430 个版本"能装但不展示"，迁移后会出现在 `available -a` / `--major` 里。

## 10. M0 实测后的修订（2026-12-05）

M0（对拍门禁）已按 2026-12-04 的设计实现并跑通：规则层在录制的真实响应上与 legacy 标准答案离线对拍，20 个（架构, 发行版）组合零违规。对拍过程推翻了本文的几处设计，正文已就地更正，这里汇总。原始材料在 M0 任务目录 `.trellis/tasks/archive/2026-12/12-04-foojay-m0-parity-gate/`：对拍报告与逐类归因是 `research/parity-report.md`（含手写的"人工核对与未决项"），设计与实际的逐项对照是该目录 `design.md` 的 §11。

### 10.1 对拍结果

| 口径 | 结果 |
| --- | --- |
| 大版本 | legacy 能解析出最新版的 66 个（架构, 发行版, 大版本）组合一个不少；新结果多出 68 个大版本（D9）；LTS 标记在 legacy 覆盖的大版本上零差异 |
| 各大版本最新 | 9 处不同，全部在白名单内：liberica 11 / 17 / 21 / 25 × 2 架构（§9.2）、graalvm 25（§9.3） |
| 版本名 | legacy 版本列表给出的 787 个一个不少（其中 58 个按列表字段改了名、1 个并入同 zip 的别名，Q5）；legacy 能按名字装、但列表不展示的 430 个也都在；新结果另有 333 个名字。合计 1549 个 |
| 同名同包 | 1207 个一致（1194 个文件名相等、8 个 aka.ms 标签名归一后相等、5 个校验和相等）；另 8 个 zulu 版本名与 legacy 是不同的构建，在白名单内（Q3） |
| 校验和 | 离线可比的 476 条全部相等（内联 149、旁路 327） |
| 行为不变 | `CompareVersions` 修复前后，20 份 `available --refresh` 输出逐字一致 |

legacy 没覆盖的 7 条线（zulu 8 / 27、semeru 27、liberica 8 / 26 / 27、graalvm 17）对厂商官方来源逐个核对，全部一致。

### 10.2 对本文的修订

| 位置 | 原稿 | 修订 |
| --- | --- | --- |
| §2 | — | 新增实测结论 C16–C19 |
| §5.1 | 列表带 `javafx_bundled=false`；zulu 例外地使用 `java_version` | 都不带、都不用（C17、C18） |
| §5.2 | profile 五个字段；zulu 用 `java_version` 命名；只有 dragonwell 以 tag 为准 | 加 `Distribution` / `Prepare` / `Prefer` / `TolerateMissingChecksum`；zulu 用"文件名版本 + build 号"；dragonwell、semeru、kona 一度改成以 tag 为准，最终按 Q5 回到只由列表项推出 |
| §5.3 | 同名多包留文件名字典序最大者 | `Prefer` → 内联校验和非空 → 文件名自然序；`Resolve` 要取回全部同名条目的详情 |
| §5.4 | "foojay 有值用 foojay" | temurin、temurin-ea 旁路优先（C16）；zulu 另有一类无校验和的版本（Q3） |
| §9 | — | 新增 §9.4 |
| §7 | M0 粗估 2–3 天 | 2026-12-05 一天内完成实现、三轮规则修正与基线复核 |

### 10.3 留给 M1 的约束

1. 列表请求不带 `javafx_bundled=false`。
2. `Resolve` 遇到同名多包时，把每个同名条目的 `/ids` 都取回来再选。
3. 所有发行版的 `ListVersions` 都不调 `/ids`（Q5）；`/ids` 只在 `Resolve` 与安装路径上取直链与校验和。
4. microsoft 的 `Asset.ZipURL` 变成 aka.ms 链接（下载多一次重定向）；集成脚本与断言里若有 CDN 文件名，要跟着改。
5. live 对拍的校验和比较仍按来源链取值；temurin、temurin-ea 的真值取旁路，不取内联值。
6. `available -a` / `--major` 的行数会变多（430 + 333 个版本名，§5.10 的"完整历史"），集成脚本的行数断言按新数据更新。
7. foojay 不可达时 `available` 的失败行只显示 N/A、退出码 0，与 legacy 现在的静默失败相同；错误文案在 M1 一并设计。

### 10.4 用户决定的事项（Q3–Q5，均已于 2026-12-05 决定）

| # | 事项 | 决定前的现状 | 结论 |
| --- | --- | --- | --- |
| Q3 | zulu 的校验和来源 | 17 个版本名无校验和，按"警告并继续"；8 个版本名装的是同一 Java 版本较早的那次构建（foojay 只给它校验和） | **已决定（2026-12-05）：不补 Azul Metadata API**，接受现状。代价评估留作记录，见本节末尾 |
| Q4 | temurin 8u302 / 8u342 | 与 legacy 一致，取原包 | **已决定（2026-12-05）：保持取原包**，不改 |
| Q5 | 版本名的来源 | `available dragonwell` / `-a` / `--major` 要 83 次 `/ids` 才能沿用 legacy 的写法。本机实测：16 路并发约 7.6 秒、8 路约 19 秒 | **已决定（2026-12-05）：版本名只用列表返回的字段**，不为取名调 `/ids`。这是 D1 的唯一例外，结果见下 |

Q5 决定后的结果（2026-12-05，`TestParityOffline` 按文件逐个核实，包一个不少）：

| 发行版 | legacy 的写法（按 release tag） | 现在的写法（按列表里的文件名） | 数量 |
| --- | --- | --- | --- |
| dragonwell | `21.0.13.1.14+2`；11 线老版本没有 build 段：`11.0.32.28` | `21.0.13.1.14.2`；`11.0.32.28.9` | 55 个改名，19 个不变（8 线的三段式、文件名里就带 `+` 的 `17.0.4.0.4+8` 等） |
| kona | 重建包带 `.1` 后缀：`17.0.4.1`、`11.0.16.1`；`8.0.11` 指 b2 | `17.0.4.b2`、`11.0.16.b2`、`8.0.11.b2` | 3 个改名；`8.0.11` 这个名字不再存在（foojay 列表里 8.0.11 只有 b2 那个包，没有 b1），kona 新结果多出的是 `21.0.0` |
| semeru | 同一个 zip 的两个 tag 列成两个版本 | 只有 `8u352-b08_openj9-0.35.0` | `8u352-b08-openj9-0.35.0` 不再单列 |

semeru 过渡期的 6 个条目（文件名 `21.0.10.1`，tag `21.0.10+7.1_openj9-0.57.0`）由封闭表 `semeruTransitional` 沿用 legacy 的写法，不发请求。

为什么当初想取 tag：列表里的点分版本与 tag 有四种关系（按包计：三段式 21 个、六段式 40 个能直接换算，两种五段式共 22 个要往不同方向换算），要逐包准确只能读 `/ids` 里的直链。决定之后这四种都按文件名原样出名字，不再换算。

留给 M2 的事：

- **已装目录**：`dragonwell-21.0.13.1.14+2` 要改成 `dragonwell-21.0.13.1.14.2`（`+` 换 `.`）；11 线的老目录（`dragonwell-11.0.32.28`）要补 build 段，老名字本身推不出 `9`，得查列表按前缀唯一匹配。kona 的 `kona-17.0.4.1`、`kona-11.0.16.1`、`kona-8.0.11`（b2）改成 `.b2` 写法；semeru 的 `semeru-8u352-b08-openj9-0.35.0` 改成下划线写法。匹配不上的一律不猜，留给用户重装，`doctor` 给提示。
- **`.jvmrc` 里的老写法**：解析不到时的报错要提示新写法。
- **CHANGELOG**：记入"变更"，写明三种发行版的新老写法对照。

Q3 的代价（2026-12-05 评估；用户决定不补之后留作记录）：

- **能补多少**：Azul Metadata API 对 JDK 6 / 7 返回 0 个包，也没有 9.0.7，所以补了之后仍有 8 个版本名没有校验和。能补上的是 8.0.40、8.0.60、9.0.0、9.0.1、9.0.4，加上 10 / 12 / 13 / 14 的首发包（这几个按名字本来就装不到），以及 8 个重建包里较新那次构建的校验和。
- **重建包是什么**：以 `21.0.10+7` 为例，`zulu21.48.15` 构建于 2026-01-08，`zulu21.48.17` 构建于 2026-01-26（legacy 装的是后者）。现行规则装的是较早的那次构建，有官方 sha256；两次构建是同一个 OpenJDK 版本。
- **代码**：`internal/checksum` 多一个 Azul 来源（列表端点按大版本加架构查、按直链匹配，详情端点取 `sha256_hash`；约百行加表测，legacy 的 zulu 适配器里有现成实现），M1 把 zulu 的来源链接上并把同名去重改回"取较新的构建"，合计约半天到一天。
- **运行时**：只影响 foojay 没给校验和的 zulu 版本，多 2 次请求（本机实测约 3.6 秒）。
- **架构**：zulu 的安装路径重新依赖 `api.azul.com`，成为"单一元数据源"唯一的例外。

## 附录 A：实测记录摘要（2026-12-04）

- 全量列表（windows / x64 / jdk / zip / ga）：temurin 131 条 107 KB 2.0 s；corretto 190 条 171 KB 1.7 s；microsoft 84 条 68 KB 1.8 s；zulu 605 条 523 KB 1.9 s（`javafx_bundled=false` 后 421 条）；liberica 379 条 319 KB 1.9 s（`javafx_bundled=false` 后 183 条 154 KB）；graalvm 53 条 43 KB 2.2 s；dragonwell 193 条 160 KB 2.4 s；kona 88 条 72 KB 3.5 s；semeru 133 条 110 KB 4.0 s。
- 延迟：foojay `packages` 中位 1.26 s、`/ids` 中位 1.24 s（各 12 次，每次新建连接）；Adoptium 一跳 1.46 s；清华 HEAD 0.13 s；aka.ms 0.27 s。
- 列表项与详情的结构：列表项 26 个字段，含 `id`（32 位十六进制字符串）、`filename`、`size`、`major_version`、`term_of_support`、`java_version`（字符串，如 `21.0.13.1+2`）、`distribution_version`，不含直链与校验和。`/ids/{id}` 的 `result` 是单元素数组，只有 `filename`、`direct_download_uri`、`download_site_uri`、`signature_uri`、`checksum_uri`、`checksum`、`checksum_type` 七个字段。
- 严格 Accept 规则下的包数（x64）：temurin 131、corretto 175（188 条里拒绝 13 条 latest 别名）、microsoft 84、zulu 360（421 条里剔掉 fx / crac）、liberica 183、graalvm 47（53 条里剔掉 6 条创新线）、dragonwell 83（193 条里只留 Standard 的 zip）、kona 88、semeru 132（剔掉 1 条 `-m2` milestone）。
- corretto 的 latest 别名：13 条 `amazon-corretto-{8,11,15–25}-x64-windows-jdk.zip`，后缀 `x64-windows-jdk.zip` 只有别名在用；175 条版本化条目用的是 `windows-x64-jdk.zip`（173 条）与 `windows-x64.zip`（2 条）。别名与某个过期版本化条目的 `size` 相同的有 11 条（如别名 21 对 `21.0.9.10.1`），23、24 两条没有对应。
- 空结果的形状：`{"result": [], "message": "No package(s) found"}`。
- Windows ARM64（aarch64）有包的：temurin 11 条（21、23）、microsoft 83 条（11 / 16 / 17 / 21 / 25）、zulu 66 条（16–19、21、25、27）、liberica 127 条（11、16–27）；corretto、graalvm、dragonwell、kona、semeru 为 0 条，与现有守卫一致。
- graalvm 的 Windows x64 包不止 17 / 21 / 25：`download.oracle.com/graalvm/{20,22,24}/archive/` 下的 `graalvm-jdk-20.0.1`、`20.0.2`、`22.0.1`、`22.0.2`、`24.0.1`、`24.0.2` HEAD 均返回 `200 + application/zip`。25 线在 archive 与 gds.oracle.com 各挂一份的有 `25.0.1`–`25.0.4`，24 线有 `24.0.2`。
- 校验和现状（`/ids`）：有值的是 temurin、zulu（sha256，与 Adoptium / Azul API 相等）、liberica（sha1）、temurin-ea（sha256，与 Adoptium 相等）、graalvm 里 gds 托管的 18 条。`checksum_uri` 可取的是 microsoft（aka.ms，sha256sum 双列）、semeru（GitHub，双列）、kona（`.md5`，BSD 格式）、graalvm 里 archive 托管的 35 条（Oracle `.sha256`，裸 hex；`checksum_type` 虽写 sha256，`checksum` 字段是空的）。两者皆无的是 corretto、dragonwell。
- graalvm 重名文件：`24.0.2`、`25.0.1`–`25.0.4` 共 5 个在 archive 与 gds 各挂一份，两边 `size` 相等，gds 的内联 sha256 与 archive 的 `.sha256` 旁路逐个相等。
- corretto：CDN 上试了 8 种旁路后缀，6 种返回 `200 + text/html`（假命中），另 2 种 404；`corretto-downloads` 仓库共 9 个路径，带校验和的只有 `latest_links/indexmap_with_checksum.json`；`corretto/corretto-21` 的 release 资产数为 0。
- dragonwell：`direct_download_uri + ".sha256.txt"` 在 8 / 11 / 17 / 21 / 25 五条线均返回 200 的双列 sha256sum。
- kona 官方索引 `kona-v1.json`：21 线最新收录到 `21.0.11`，没有 `21.0.13.1`。
- liberica：GitHub `21.0.13.1+5` 发布于 2026-11-18T14:16Z，`21.0.13.0.3+5` 发布于 2026-10-26T10:26Z；两者在 BellSoft CDN 上字节数不同（218,925,978 对 218,979,630）。
- EA：`release_status=ea&version=26` / `27` / `28` 各有 24 / 30 / 25 条（已 GA 大版本的 EA 归档仍在），`version=29` 为 0 条；`major_versions` 不带过滤共 22 个大版本（6–27），不含 28。
- 清华镜像：8 / 11 / 17 / 21 / 25 的 x64 目录与 21 的 aarch64 目录各只有 1 个 zip，Content-Length 与 foojay 的 `size` 相等（未下载比对 sha256）；26 目录 404。
- 对拍：46 个（发行版, 大版本）组合，41 个等于厂商官方最新，5 个 liberica 组合新规则选出的版本更新（§9.2）。
- legacy 基线（`dist/amd64/jvm.exe available <distro> --refresh`）：x64 下 temurin 14 行（8 / 11 / 16–27）、corretto 7 行（8 / 11 / 17 / 21 / 25 / 26 / 27）、microsoft 4 行、zulu 4 行、liberica 4 行、graalvm 2 行、dragonwell 5 行、kona 5 行、semeru 6 行（8 / 11 / 17 / 21 / 25 / 26）、temurin-ea 1 行（28，最新 `28+26-ea-beta`）。aarch64 下 temurin 列出同样 14 行但只有 21 / 23 有最新版本，zulu 的 11 线为 N/A。已装目录：`temurin-17.0.21+9`、`temurin-21.0.13+9`、`temurin-25.0.5+8`、`temurin-jdk8u514-b01`。

## 附录 B：决策与待定

| # | 事项 | 结论 |
| --- | --- | --- |
| D1 | 目录命名 | **基本不变**。每发行版一个纯函数，输入是列表项（`filename`、`java_version`）；v1 的"随 java_version"撤回。唯一例外是 dragonwell / kona / semeru 的写法随列表字段（Q5，2026-12-05） |
| D2 | legacy 适配器 | **全部删除**（2026-12-04 决定，避免双路径的复杂度）。删除前跑对拍门禁 |
| D3 | 无校验和的版本 | **容忍并尽量补**。除 Corretto 历史版本外全部找到了官方来源。（M0 补充：zulu 另有 17 个版本名确实无源，Q3 已决定不补） |
| D4 | EA | 并入迁移，走 `release_status=ea` |
| D5 | 镜像 | 最小改动，不做规则表、健康度、快照 |
| D6 | 缓存 | 沿用 `available-cache.json`；过期缓存降级为可选增强 |
| D7 | 大版本展示 | 初版为 maintained ∩ 有包、下限 8。**已被 D9 取代** |
| D8 | Corretto 历史版本 | **默认"警告并继续"，不加开关**（2026-12-04 决定） |
| D9 | 大版本展示 | **有包就列**：LTS 与 STS 一视同仁，不看维护状态、不设下限，每行显示最新 patch（2026-12-04 决定）。JDK 6 / 7 照列（2026-12-04 晚确认） |
| D10 | `CompareVersions` 修复 | **随本次重构的版本发布**，不单独出补丁版（2026-12-04 决定） |
| Q2 | 关闭镜像的配置值 | 暂定 `mirror = "none"`，未提异议即采用；M1 或 M2 规划时落定 |
| Q3 | zulu 的校验和来源 | **不补 Azul Metadata API，接受现状**（2026-12-05 决定："不要平白增加复杂度"）：17 个版本名在 foojay 与 Azul CDN 上都没有校验和（3 个是相对 legacy 的校验强度退步），按"警告并继续"；另 8 个版本名因"先留带校验和的"装的是同一 Java 版本较早的那次构建（带官方 sha256）。评估记录见 §10.4 |
| Q4 | temurin 8u302 / 8u342 取原包还是 `.1` 重传包 | **保持取原包**（2026-12-05 决定）：与 legacy 一致，不改 |
| Q5 | 版本名的来源 | **只用列表返回的字段**（2026-12-05 决定）：不为取名调 `/ids`。dragonwell 55 个、kona 3 个版本名换了写法，semeru 少一个同 zip 的别名；D1 的唯一例外。明细与留给 M2 的事见 §10.4 |
