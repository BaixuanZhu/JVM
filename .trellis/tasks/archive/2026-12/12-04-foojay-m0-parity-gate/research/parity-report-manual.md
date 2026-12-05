
导出命令 (路径相对于包目录, `go test` 在包目录下运行; 手写部分单独放在 `parity-report-manual.md`, 导出时接在报告末尾):

```
JVM_PARITY_REPORT=../../../.trellis/tasks/archive/2026-12/12-04-foojay-m0-parity-gate/research/parity-report.md \
JVM_PARITY_REPORT_MANUAL=../../../.trellis/tasks/archive/2026-12/12-04-foojay-m0-parity-gate/research/parity-report-manual.md \
go test -run TestParityOffline -count=1 ./internal/provider/foojay/
```

### 人工核对 (AC7): legacy 没覆盖的线

PRD AC7 要求对 legacy 没覆盖的 7 条线各查一次厂商官方来源。2026-12-05 12:20–12:40 逐个查过, 全部一致:

| 线 | 新规则的最新 | 厂商官方来源 | 官方最新 | 结论 |
| --- | --- | --- | --- | --- |
| zulu 8 (x64) | 8.0.514+1 | Azul Metadata API (`latest=true`) | zulu8.98.0.201-ca-jdk8.0.514, java_version 8.0.514+1 | 一致 |
| zulu 27 (x64) | 27.0.1.1+4 | 同上 | zulu27.30.201-ca-jdk27.0.1.1 (27.0.1.1+4)。API 另列出 27.0.1.1.1 的 CRAC 变体, 不是纯 JDK | 一致 |
| zulu 27 (aarch64) | 27.0.1.1+4 | 同上 (`arch=arm64`) | zulu27.30.201-ca-jdk27.0.1.1-win_aarch64 | 一致 |
| semeru 27 (x64) | 27.0.1.0 | GitHub `ibmruntimes/semeru27-binaries` 的 `releases/latest` | tag `jdk-27.0.1.0` (2026-10-29 发布, 非 prerelease) | 一致 |
| liberica 8 (x64) | 8u514+5 | BellSoft API 的 `latestInFeatureVersion` 条目 | 8u514+5 (cspu); sha1 与 foojay 内联值相同 | 一致 |
| liberica 26 (x64、aarch64) | 26.0.2.1+1 | 同上 | 26.0.2.1+1 (cspu; 另有 26.0.2+13 的 psu 条目); sha1 相同 | 一致 |
| liberica 27 (x64、aarch64) | 27.0.1.1+5 | 同上 | 27.0.1.1+5 (cspu; 另有 27.0.1.0.3+5 的 psu 条目); sha1 相同 | 一致 |
| liberica 8 (aarch64) | 没有包 | BellSoft API 对 windows/arm 没有 JDK 8 | — | 一致 |
| graalvm 17 (x64) | 17.0.12 | Oracle archive 逐个 HEAD | 17.0.12 的包与 `.sha256` 都是 200; 17.0.13 到 17.0.22 的 `.sha256` 全是 404; `.sha256` 的值与夹具里录的相同 | 一致 |

liberica 26 / 27 这两条顺带印证了 liberica 白名单的归因: BellSoft 每条线上都是 cspu 条目比 psu 新, 新规则取的正是 cspu。

### 归因记录: 第一轮对拍的差异是怎么处理的

第一轮对拍 (`go test -run TestParityOffline`) 报出 5 类、80 多处差异。逐类查原始数据后的处理:

| 差异 | 归因 | 处理 |
| --- | --- | --- |
| zulu 丢失 6 个版本名 (x64) / 5 个 (aarch64), 另有一批文件名对不上 | **规则错**。foojay 的 `java_version` 会压掉版本段末尾的零 (`17+35` 对 `17.0.0+35`)、丢掉四段式的第四段 (`21.0.13+1` 对 `21.0.13.0.3+1`), 另有 46 个纯 JDK 条目干脆没有 build 号。原先"名字取 java_version"把同一个 Java 版本拆成了两个名字 | 改规则: 名字 = 文件名里的 Java 版本 + build 号, 缺 build 号的向同一版本的兄弟条目借 (`prepareZulu`) |
| zulu 同名多包选的包与 legacy 不同 | foojay 列表里同一个版本名下的多个包有三类: 同一个文件的两套名字 (Azul 目录名与历史文件名)、同一 OpenJDK 版本的两次构建、同一个 build 的两次打包 | 默认规则"先留带校验和的"已覆盖; 另加 `preferZulu` 处理两边都没有校验和的同文件条目 (取目录名, 与 legacy 一致) |
| zulu 8 个版本名 legacy 装的是另一次构建 | foojay 没给 legacy 选的那次构建校验和 (也没有 `checksum_uri`, Azul CDN 没有旁路) | 进 `fileWhitelist`, 命中时测试核实"那个包确实没有校验和" |
| temurin 丢失 `17.0.9+9.1` | Adoptium 2023-10 重发过 Windows 包, 沿用原文件名, 只有直链 tag 看得出重发; 原包 `17.0.9+9` 在 Adoptium API 里已是 404 | 例外表 `temurinRespins`; 另加 `TestTemurinTagNames` 用录下来的 tag 逐条核对命名, 由此又发现 8u302 / 8u342 两个重传的条目 (tag 多 `.1`, 字节数不同) |
| temurin `jdk8u342-b07` 的校验和与 legacy 不同 | foojay 列表里同名两个条目 (原包与 `.1` 重传包), 默认规则按直链字典序选了重传包 | 加 `preferTemurin`: tag 与名字逐字相符的那条优先, 与 legacy 一致 |
| temurin / temurin-ea 共 17 个版本的校验和与 legacy 不同 | **foojay 的内联校验和过期**。逐个取 Adoptium 的 `.sha256.txt` 旁路核对: 旁路 = legacy (Adoptium API), 是 Adoptium 重传过包、foojay 的索引没更新 | temurin / temurin-ea 的来源链改成旁路优先、内联兜底; 夹具加录旁路文件内容, 对拍按来源链核对 |
| microsoft 8 个版本名文件名不同 | foojay 的 filename 与直链是 aka.ms 标签 (重发包带序号), legacy 的 ZipURL 是重定向后的 CDN 文件名; 实测 aka.ms 标签的终址与 legacy 标准答案逐字相同 | 对拍口径加"已知等价形态"归一 (`fileEquivalence`), 不是规则问题 |
| liberica 11 的"最新"与 legacy 不同 | 与 17 / 21 / 25 同一回事 (psu 对 cspu) | 补进白名单; 证据换成 BellSoft API 的 `updateType` |
| graalvm / zulu 的 `21`、`25`、`10`、`12`、`13`、`14` 回环不一致 | 版本名本身就是纯大版本号 (GA 首发构建), 两边的 `Resolve` 对它都是"该大版本最新", 不是精确匹配 | 对拍口径: 这类名字不做回环 |

对拍口径本身的三处修正 (都不是放行): "同名同包"以 legacy **精确解析**选的包为准, 光看"新规则的文件在 legacy 的文件集合里"不够 (legacy 的列表会把同名多包都列出来); 文件名不同但校验和相等算同一个包; 白名单条目本次没命中即失败 (差异没了, 表要清理)。

### 顺带发现的 legacy 问题 (不在本任务修, 迁移后自然消失)

- zulu 的 `ListVersions` 每个大版本缺最新的几条 (Azul 的列表端点不回), 且只列写死的 LTS 线 (11 / 17 / 21 / 25); JDK 6 / 7 与 8.0.40、8.0.60、9.0.7 这 10 个老版本的精确解析全部失败 (新结果里都有)。
- temurin 的 `ListVersions` 每个大版本只回最新 20 条 (8 / 11 / 17 线实际各有 25 / 27 / 26 个版本名; 8 线的 27 个条目里有 2 个是重传的同名条目)。
- temurin-ea 的精确解析对最早的 5 个构建 (28+2 到 28+6) 失败。
- kona 的 `17.0.4`: release 里的 `.md5` 旁路文件其实是整个 JDK zip, legacy 读到 60 秒超时才报错。
- graalvm 25 线停在 `25.0.4`; liberica 11 / 17 / 21 / 25 的"最新"落后一个安全更新; corretto、microsoft、graalvm 只支持每个大版本的最新版。

### foojay 数据的已知问题 (规则层要防的)

- **内联校验和会过期** (17 个条目): 厂商重传包后 foojay 不更新。有旁路的发行版必须旁路优先; 只有内联值的发行版 (zulu、liberica) 本次核对的 149 条全部与厂商 API 一致。
- `architecture` 字段在同一发行版内混用 `x64` 与 `amd64`, 不能拿来写规则。
- zulu 的 `java_version` 不可靠 (见上表); 同一个文件会有两个条目 (两套名字); 同一版本名的重建包只有一个带校验和; JDK 14 及更早的 17 个版本名完全没有校验和。
- 若干 GA 首发构建的名字是纯大版本号 (zulu 的 `10`、`12`、`13`、`14`; graalvm 的 `21` 到 `25`)。`install zulu@12` 两边都解析到"该大版本最新", 这些首发包只能在版本列表里看到, 按名字装不到; 显示上会有点怪, 不影响正确性。graalvm 的 `25` 与 `25.0.0`、zulu 的 `10` 与 `10.0.0` 还是同一个文件的两个条目。
- 列表项没有直链与校验和, 都要再调 `/ids`; 偶发 `/ids` 对列表里存在的 id 返回 400 `Package id not found` (观察到一次, 几分钟后不再复现)。
- `latest_build_available` 标记不可靠 (semeru 8 指向 `8u482-b08.1`, 实际最新是 `8.0.512.0`)。
- microsoft 的 filename 是 aka.ms 标签, 不是 CDN 上的文件名。

### 版本名的口径调整 (2026-12-05, 已决定)

版本名只由列表项自己的字段 (文件名、`java_version`) 推出, 不再为了沿用 release tag 里的写法逐包调 `/ids`。这是「目录命名不变」(D1) 的唯一例外, 涉及的包一个不少、与新结果一一对应 (P3):

| 发行版 | 变化 | 数量 | 例 |
| --- | --- | --- | --- |
| dragonwell | `+build` 写法改成文件名里的点分写法; 11 线的老名字补上 build 段 | 55 | `21.0.13.1.14+2` → `21.0.13.1.14.2`, `11.0.32.28` → `11.0.32.28.9` |
| kona | 重建包的 `.1` 后缀改成文件名里的 `.bN` | 3 | `17.0.4.1` → `17.0.4.b2`; `8.0.11` 在列表里只有 b2 一个包 (没有 b1), 所以这个名字不再存在, 改叫 `8.0.11.b2`。kona 新结果多出的那一个名字是 `21.0.0` (legacy 既不列, 也解析不了), 与改名无关 |
| semeru | 同一个 zip 挂在两个 tag 下, legacy 列成两个版本, 现在合成一个 | 1 | `8u352-b08-openj9-0.35.0` 并入 `8u352-b08_openj9-0.35.0` |

semeru 过渡期的 6 个条目 (文件名写作 `21.0.10.1`, tag 是 `21.0.10+7.1`) 用封闭对照表沿用 legacy 的名字, 不发请求。

对拍口径随之调整: dragonwell、kona 不要求名字逐字一致, 改为「legacy 的每个名字按它对应的文件, 在新结果里找得到唯一的新名字」; 找不到、或两个版本并成一个, 都是违规。

### 决定记录（M0 提出的三个待决项，2026-12-05 均已由用户决定）

M0 没有遗留的待决项。三个事项的决定与依据:

- **zulu 的校验和来源（Q3）: 不补 Azul Metadata API, 接受现状。** 用户原话「不要平白增加复杂度」。涉及的事实:
  - zulu 的老版本没有校验和（x64, 17 个版本名: 10、12、13、14、6.0.49、6.0.53、7.0.51、7.0.65、7.0.76、7.0.80、7.0.85、8.0.40、8.0.60、9.0.0、9.0.1、9.0.4、9.0.7）, 按 D3 走「警告并继续」。其中 `10`、`12`、`13`、`14` 是按名字装不到的 GA 首发包（见上）; 9.0.0、9.0.1、9.0.4 这 3 个 legacy 能校验而新规则不能, 是校验强度上的退步; 其余 10 个 legacy 本来就解析不了, 算新增能力。
  - zulu 的重建包: 8 个版本名（x64: 8.0.482+8、11.0.30+7、17.0.18+8、21.0.10+7、25.0.2+10;aarch64: 17.0.18+8、21.0.10+7、25.0.2+10）legacy 装的是 Azul 较新的那次构建, foojay 没给它的校验和; 新规则取带官方 sha256 的另一次构建（同一个 Java 版本）。
  - 评估过补 Azul 来源的代价（半天到一天、安装时多 2 次请求、zulu 成为单一数据源的唯一例外）, 且补完 JDK 6 / 7 与 9.0.7 仍然没有校验和, 所以没有采用。
- **temurin 8u302 / 8u342 的重传包（Q4）**: 保持与 legacy 一致取原包; `.1` 是 Adoptium 后来重传的构建（8u342 的字节数不同）。
- **版本名的来源（Q5）**: 只用列表返回的字段, 不为取名调 `/ids`（见上一节）。
