# M1 live 对拍报告（2026-12-05，主会话联网实跑）

本文件是人写的结论与归因；逐项明细见同目录四份由测试导出的报告（见文末）。规则：legacy 与新适配器在同一个进程里背靠背跑，比现网的返回值；违规或没比完都会让测试失败。

## 结论

- lists 档与 resolve 档都跑完：10 张 profile × 2 个架构（x64 / aarch64），**违规 0，未完成 0**。
- 两边解析出的包不同只有 zulu 的 8 处（x64 5、aarch64 3），全部落在 M0 的「同名不同包」白名单里并核实了证据：zulu 的重建包，legacy 经 Azul Metadata API 取较新的重建（如 `zulu17.64.17`），foojay 列的是较早的重建（`zulu17.64.15`）。
- 没有校验和的包 175 个（corretto 162、zulu 13，都在 x64），元数据尺寸与直链 HEAD 的 `Content-Length` **全部一致**，没有需要用户决定的情况。
- 「两边都失败」7 处，行为一致：
  - kona `17.0.4`：`.md5` 旁路其实是整个 JDK zip。legacy 读到 60 秒超时才报错，新适配器按读取上限立即报「旁路文件内容异常，不降级」。
  - semeru 短形 `11.0.24+8` / `17.0.12+7` / `21.0.4+7`（各从两个名字来，记 6 条）：各自匹配到两个 OpenJ9 版本，两边都报「匹配到多个版本，请输入完整版本号」。

## 怎么跑的

命令（都要带 `-run TestParityLive`，否则 `TestParityCapture` 会按「未知的 JVM_PARITY 阶段」失败）：

```
JVM_PARITY=live         go test -tags parity -run TestParityLive -count=1 -timeout 40m  -v ./internal/provider/foojay/
JVM_PARITY=live-resolve go test -tags parity -run TestParityLive -count=1 -timeout 120m -v ./internal/provider/foojay/
```

- 按 `JVM_PARITY_DISTROS` 分四轮跑 resolve 档（它先跑一遍 lists 档，所以 lists 档的结果也在同一份报告里）：`temurin,microsoft,zulu,liberica,graalvm,corretto`（420 秒）、`dragonwell,kona`（200 秒）、`semeru`（242 秒）、`temurin-ea`（45 秒）。lists 档另单独跑过一遍，结论相同。
- GitHub 系三家走直连（`NO_PROXY=api.github.com`）：代理出口节点的未认证额度被共用者用光（0/60），直连是满的。
- semeru 的 legacy 一侧每解析一个名字就把同一大版本的 release 列表重取一遍，一轮要 200 多次 GitHub 调用。测试进程给 `api.github.com` 的重复 GET 挂了记忆（`memoGitHubTransport`，只记 200 响应），一轮降到 13 次，不必分片、不必跨小时窗口。
- 跑完的默认 `go test ./...` 全过，`testdata/` 没有变化，不写注册表、不碰 PATH。

## lists 档（`Available` / `ListVersions` / `LatestPatch`）

x64：

| 发行版 | 大版本 legacy → 新 | 名字 legacy / 丢失 / 新结果多出 | 最新差异（白名单内） | 违规 |
| --- | --- | --- | --- | --- |
| temurin | 14 → 14 | 111 / 0 / 18 | 0 | 0 |
| corretto | 7 → 17 | 7 / 0 / 170 | 0 | 0 |
| microsoft | 4 → 5 | 4 / 0 / 80 | 0 | 0 |
| zulu | 4 → 22 | 85 / 0 / 212 | 0 | 0 |
| liberica | 4 → 19 | 109 / 0 / 89 | 4 | 0 |
| graalvm | 2 → 7 | 2 / 0 / 40 | 1 | 0 |
| dragonwell | 5 → 5 | 74 / 0 / 0（改名 55） | 0 | 0 |
| kona | 5 → 5 | 87 / 0 / 1（改名 3） | 0 | 0 |
| semeru | 6 → 14 | 114 / 0 / 17（合并 1） | 0 | 0 |
| temurin-ea | 28 → 28 | 20 / 0 / 5 | 0 | 0 |

aarch64：temurin 2 → 2（名字 11 / 0 / 0）、microsoft 4 → 5（4 / 0 / 79）、zulu 3 → 7（44 / 0 / 16）、liberica 4 → 15（95 / 0 / 32，最新差异 4，白名单内）；corretto / graalvm / dragonwell / kona / semeru 两边都是「暂未提供 Windows ARM64 构建」。

## resolve 档（逐个版本名比文件、校验和、镜像直链）

x64：

| 发行版 | 一致 | 白名单内不同包 | 违规 | 仅新适配器解析成功 | 两边都失败 | 别名 |
| --- | --- | --- | --- | --- | --- | --- |
| temurin | 129 | 0 | 0 | 0 | 0 | `jdk-` 前缀一致 104 |
| corretto | 15 | 0 | 0 | 162 | 0 | — |
| microsoft | 82 | 0 | 0 | 2 | 0 | — |
| zulu | 181 | 5 | 0 | 107 | 0 | — |
| liberica | 197 | 0 | 0 | 0 | 0 | — |
| graalvm | 16 | 0 | 0 | 21 | 0 | — |
| dragonwell | 74 | 0 | 0 | 0 | 0 | — |
| kona | 86 | 0 | 0 | 0 | 1（`17.0.4`） | — |
| semeru | 87 | 0 | 0 | 0 | 0 | 短形一致 57；两边都失败 6；新结果多出 29；仅新适配器失败 8 |
| temurin-ea | 20 | 0 | 0 | 5 | 0 | `jdk-` 前缀一致 20 |

aarch64：temurin 11 / 0 / 0、microsoft 81 / 0 / 0、zulu 43 / 3 / 0、liberica 127 / 0 / 0、temurin-ea 20 / 0 / 0（别名一致 20），违规都是 0。

## 允许的差异与归因

| 差异 | 数量 | 归因（都是 M0 已确立的类别） |
| --- | --- | --- |
| 新结果多出大版本与历史版本 | 如 corretto +8 个大版本、+170 个名字 | legacy 只列每个大版本的最新 patch 或只列 LTS；foojay 列全量。切换后的用户可见变化，CHANGELOG 在 M2 记 |
| zulu 两边包不同 | 8 | 重建包：Azul Metadata API 有较新的重建，foojay 没有。M0 白名单「同名不同包」，证据是 foojay 列表里确有 legacy 那个文件的条目 |
| dragonwell 55 个、kona 3 个名字写法不同 | 58 | dragonwell 用文件名里的点分写法（`21.0.13.1.14.2`），kona 的重建包是 `17.0.4.b2`；按文件一一对应（Q5） |
| semeru 同一个 zip 的两个 tag 合成一个名字 | 1 | M0 的合并表（带证据） |
| 「最新版本」不同 | liberica 4、graalvm 1 | legacy 只列 LTS / CPU LTS 线，新结果在这些线上取到的最新与 legacy 一致，多出的线是新增 |
| LTS 标记不同 | 只记录 | EA 的 LTS 取 `term_of_support`；与离线对拍的 P1 一致，不计违规 |

## 已知没覆盖到的

- 只比 `Resolve` 当场返回的字段，不下载 zip（下载、尺寸闸门、解压由 M2 之后的集成测试覆盖）。
- legacy 的 `ListVersions` 不做逐名字的文件与校验和比较，由离线对拍的 P4 / P5 在夹具上守、live 的 resolve 档替代。
- microsoft 的 aka.ms 短链、graalvm 的 HEAD 探测跟着两边的 `Resolve` 走，不单独验。
- 尺寸核对只对 HEAD 返回 200 且带 `Content-Length` 的下结论；本次 175 个都取到了，没有「取不到」。

## 测试文件在首次真跑时的修正

见 `live-parity-report-manual.md`。

## 导出的明细

- `live-parity-resolve-main6.md`：temurin / corretto / microsoft / zulu / liberica / graalvm
- `live-parity-resolve-dragonwell-kona.md`：dragonwell / kona
- `live-parity-resolve-semeru.md`：semeru
- `live-parity-resolve-temurin-ea.md`：temurin-ea
