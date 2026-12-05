# live 对拍报告: legacy 现网 × 新适配器现网

由 `TestParityLive` 联网算出 (`JVM_PARITY=live-resolve`), 生成于 2026-12-05 20:18, 用时约 1m0s。legacy 与新适配器在同一个进程里背靠背取数; 口径沿用离线对拍 (`TestParityOffline`) 的 P1–P3, 差异只允许带证据的白名单。各项数字怎么来的见文末「口径」。

- 本轮跑过的 (架构, 发行版): x64/temurin-ea、aarch64/temurin-ea。
- resolve 档: 不分片 (全部); 429 退避 0 次 (每次都全体 worker 一起等待); legacy 与新适配器用同一个镜像 `https://mirrors.tuna.tsinghua.edu.cn/Adoptium`。

## 结论

- 违规: **0** 处 (lists 档 0, resolve 档 0, 别名 0)。
- 尺寸不符: **0** 个——没有校验和的包, foojay 的 `size` 与直链实际字节数不一致; 有则要交用户决定处理办法(切换后这个版本会被尺寸闸门拦住)。
- 没有比完的 (架构, 发行版): 0 个; 两边都拒绝 (该架构下都没有包, 不算违规): 0 个。
- 白名单命中: 各大版本最新 0 处, 同名不同包 0 处, 并入别名 0 处 (条目与证据见各节)。

违规与没有比完的明细:

无。

## lists 档明细

每个 (架构, 发行版) 先调两边的 `Available`, 再对各自列出的每个大版本调 `LatestPatch` 与 `ListVersions`, 按 P1–P3 比较。

| 架构/发行版 | 状态 | 大版本 legacy → 新 | legacy 有、新没有 (违规) | 新结果多出 | 最新差异 (白名单内) | 名字: legacy / 改名 / 合并 / 丢失 / 新结果多出 |
| --- | --- | --- | --- | --- | --- | --- |
| x64/temurin-ea | 比较过 | 28 → 28 | 无 |  | 0 | 20 / 0 / 0 / 0 / 5 |
| aarch64/temurin-ea | 比较过 | 28 → 28 | 无 |  | 0 | 20 / 0 / 0 / 0 / 4 |

「大版本 legacy」只数 legacy 解析得出最新版的大版本; legacy 列出了却解析不出最新的、LTS 标记不同的大版本都只记录 (见下)。新结果多出的大版本是「有包就列」(决定 D9) 的结果, 不是丢失。

legacy 列出了大版本却解析不出最新版 (只记录):

- 无。

LTS 标记不同的大版本 (只记录; 新结果取该大版本最新包的 `term_of_support`):

- 无。

各大版本最新的差异 (一致的行不列):

| 架构/发行版 | 大版本 | legacy | 新结果 | 说明 |
| --- | --- | --- | --- | --- |
| (无) | | | | |

版本名: legacy 给出的每个名字都必须在新结果里。dragonwell、kona 的名字按列表字段改过写法, 按文件对回去; semeru 的同 zip 别名按带证据的合并表对回去 (都是用户决定 Q5, 包一个不少、一一对应)。


## resolve 档

对两边版本名单的并集里每个名字各调一次 `Resolve` (4 路并发), 比较: 直链的文件名 (microsoft 按 aka.ms 标签归一, 同一个文件的两套名字按校验和相等认)、校验和与算法、镜像直链, 以及版本名 (同一个输入两边返回的版本名必须相同, 目录名才不变)。判定按 design §10 的表。

| 架构/发行版 | 一致 | 白名单内不同包 | 违规 | 新增能力 | 新结果多出 | 两边都失败 | 仅新适配器失败 | 未完成 | 名字是纯大版本号 (不适用) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- ||
| x64/temurin-ea | 20 | 0 | 0 | 5 | 0 | 0 | 0 | 0 | 0 |
| aarch64/temurin-ea | 20 | 0 | 0 | 4 | 0 | 0 | 0 | 0 | 0 |

违规: legacy 能解析而新适配器解析不了, 或两边解析出的不是同一个包: 无。

白名单内的不同包 (zulu 的重建包; 证据已核实: legacy 选的那个包在 foojay 里没有校验和): 无。

一致, 但有要留意的差别 (校验和算法不同、不可比; 一边有校验和另一边没有): 无。

### 两边都失败 (只记录)

无。

### 新增能力: legacy 解析不了, 新适配器解析得出 (只记录)

- **x64/temurin-ea** (5 个): 28+2-ea-beta、28+3-ea-beta、28+4-ea-beta、28+5-ea-beta、28+6-ea-beta
- **aarch64/temurin-ea** (4 个): 28+2-ea-beta、28+3-ea-beta、28+4-ea-beta、28+5-ea-beta

### 没有比完的工作项 (未完成)

无。

## 尺寸核对

新适配器解析出、最终没有校验和且 `Size` 已知的包, 各对直链发一次 HEAD (跟随重定向), 比较 `Content-Length` 与 `Size`。这不是 legacy 与新适配器的对拍 (legacy 没有 `Size`), 是给 P2 的尺寸闸门验底。

| 架构/发行版 | 核对 (直链去重) | 一致 | 不一致 | 取不到 |
| --- | --- | --- | --- | --- |
| x64/temurin-ea | 0 | 0 | 0 | 0 |
| aarch64/temurin-ea | 0 | 0 | 0 | 0 |

不一致的包 (有则要停下交用户决定处理办法):

无。

取不到的 (HEAD 没成功, 或响应没有 Content-Length; 没法下结论):

无。

## 别名与短形

两边各按 profile 声明的宽松写法再调一次 `Resolve`: temurin / temurin-ea 的 `jdk-` 前缀, semeru 省略 `_openj9-` 尾巴的短形 (legacy 接受过的输入, 用户的 .jvmrc 里可能写着)。legacy 能解析而新适配器解析不了是违规; 新适配器解析出来的必须是规则层名字对应的那个包。semeru 的 legacy 一侧只对它自己列出的名字调(每个名字一次 GitHub API 调用); 没有声明宽松写法的发行版不跑这一项。

| 架构/发行版 | 一致 | 白名单内不同包 | 违规 | 新增能力 | 新结果多出 | 两边都失败 | 仅新适配器失败 | 未完成 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- ||
| x64/temurin-ea | 20 | 0 | 0 | 5 | 0 | 0 | 0 | 0 |
| aarch64/temurin-ea | 20 | 0 | 0 | 4 | 0 | 0 | 0 | 0 |

- x64/temurin-ea [alias] "jdk-28+2-ea-beta" (名字 "28+2-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+2-ea-beta" (windows/x64)
- x64/temurin-ea [alias] "jdk-28+3-ea-beta" (名字 "28+3-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+3-ea-beta" (windows/x64)
- x64/temurin-ea [alias] "jdk-28+4-ea-beta" (名字 "28+4-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+4-ea-beta" (windows/x64)
- x64/temurin-ea [alias] "jdk-28+5-ea-beta" (名字 "28+5-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+5-ea-beta" (windows/x64)
- x64/temurin-ea [alias] "jdk-28+6-ea-beta" (名字 "28+6-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+6-ea-beta" (windows/x64)
- aarch64/temurin-ea [alias] "jdk-28+2-ea-beta" (名字 "28+2-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+2-ea-beta" (windows/aarch64)
- aarch64/temurin-ea [alias] "jdk-28+3-ea-beta" (名字 "28+3-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+3-ea-beta" (windows/aarch64)
- aarch64/temurin-ea [alias] "jdk-28+4-ea-beta" (名字 "28+4-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+4-ea-beta" (windows/aarch64)
- aarch64/temurin-ea [alias] "jdk-28+5-ea-beta" (名字 "28+5-ea-beta") → 新增能力: legacy 解析不了: 没有找到 temurin-ea 的 EA 版本 "jdk-28+5-ea-beta" (windows/aarch64)

## 白名单 (直接复用离线对拍的表)

「本轮命中」是这一轮 live 对拍里落到该条目上的次数; 本轮没有跑的发行版自然是 0。

| 类别 | 发行版 | 架构 | 键 | legacy | 新规则 | 本轮命中 | 证据 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 各大版本最新 | liberica | 全部 | 大版本 11 | 11.0.33.0.3+7 | 11.0.33.1+5 | 0 | BellSoft API 上这条线有两个条目同标 latestInFeatureVersion=true: 一个是 psu (10 月计划内安全更新, 版本形如 21.0.13.0.3), 一个是 cspu (计划外关键补丁, 版本形如 21.0.13.1, 按定义在 psu 之后发布)。现有适配器取了 psu 那条; 21 线的 GitHub 发布时间已核对 (21.0.13.1+5 为 2026-11-18, 21.0.13.0.3+5 为 2026-10-26, 父任务 design §9.2) |
| 各大版本最新 | liberica | 全部 | 大版本 17 | 17.0.21.0.3+5 | 17.0.21.1+5 | 0 | BellSoft API 上这条线有两个条目同标 latestInFeatureVersion=true: 一个是 psu (10 月计划内安全更新, 版本形如 21.0.13.0.3), 一个是 cspu (计划外关键补丁, 版本形如 21.0.13.1, 按定义在 psu 之后发布)。现有适配器取了 psu 那条; 21 线的 GitHub 发布时间已核对 (21.0.13.1+5 为 2026-11-18, 21.0.13.0.3+5 为 2026-10-26, 父任务 design §9.2) |
| 各大版本最新 | liberica | 全部 | 大版本 21 | 21.0.13.0.3+5 | 21.0.13.1+5 | 0 | BellSoft API 上这条线有两个条目同标 latestInFeatureVersion=true: 一个是 psu (10 月计划内安全更新, 版本形如 21.0.13.0.3), 一个是 cspu (计划外关键补丁, 版本形如 21.0.13.1, 按定义在 psu 之后发布)。现有适配器取了 psu 那条; 21 线的 GitHub 发布时间已核对 (21.0.13.1+5 为 2026-11-18, 21.0.13.0.3+5 为 2026-10-26, 父任务 design §9.2) |
| 各大版本最新 | liberica | 全部 | 大版本 25 | 25.0.5.0.3+5 | 25.0.5.1+5 | 0 | BellSoft API 上这条线有两个条目同标 latestInFeatureVersion=true: 一个是 psu (10 月计划内安全更新, 版本形如 21.0.13.0.3), 一个是 cspu (计划外关键补丁, 版本形如 21.0.13.1, 按定义在 psu 之后发布)。现有适配器取了 psu 那条; 21 线的 GitHub 发布时间已核对 (21.0.13.1+5 为 2026-11-18, 21.0.13.0.3+5 为 2026-10-26, 父任务 design §9.2) |
| 各大版本最新 | graalvm | x64 | 大版本 25 | 25.0.4 | 25.0.5.1 | 0 | 25.0.5.1 托管在 gds.oracle.com, 现有适配器只在 download.oracle.com 的 archive 上顺序探测三段式版本号 (父任务 design §9.3) |
| 同名不同包 | zulu | x64 | 版本 8.0.482+8 | zulu8.92.0.21-ca-jdk8.0.482-win_x64.zip | zulu8.92.0.19-ca-jdk8.0.482-win_x64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | x64 | 版本 11.0.30+7 | zulu11.86.21-ca-jdk11.0.30-win_x64.zip | zulu11.86.19-ca-jdk11.0.30-win_x64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | x64 | 版本 17.0.18+8 | zulu17.64.17-ca-jdk17.0.18-win_x64.zip | zulu17.64.15-ca-jdk17.0.18-win_x64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | x64 | 版本 21.0.10+7 | zulu21.48.17-ca-jdk21.0.10-win_x64.zip | zulu21.48.15-ca-jdk21.0.10-win_x64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | x64 | 版本 25.0.2+10 | zulu25.32.21-ca-jdk25.0.2-win_x64.zip | zulu25.32.17-ca-jdk25.0.2-win_x64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | aarch64 | 版本 17.0.18+8 | zulu17.64.17-ca-jdk17.0.18-win_aarch64.zip | zulu17.64.15-ca-jdk17.0.18-win_aarch64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | aarch64 | 版本 21.0.10+7 | zulu21.48.17-ca-jdk21.0.10-win_aarch64.zip | zulu21.48.15-ca-jdk21.0.10-win_aarch64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 同名不同包 | zulu | aarch64 | 版本 25.0.2+10 | zulu25.32.21-ca-jdk25.0.2-win_aarch64.zip | zulu25.32.17-ca-jdk25.0.2-win_aarch64.zip | 0 | Azul 对同一个 OpenJDK 版本发过两次包 (Zulu 版本号不同, 是两次独立的构建)。legacy 从 Azul API 取到的是其中一次; 那个包在 foojay 列表里没有 build 号、没有内联校验和, 也没有 checksum_uri, Azul CDN 上没有旁路文件, foojay 里拿得到的只有另一次构建的官方 sha256。新规则优先留带校验和的条目, 所以装到的是同一个 Java 版本的另一次构建 |
| 并入别名 | semeru | 全部 | 8u352-b08-openj9-0.35.0 | (并入) | 8u352-b08_openj9-0.35.0 | 0 | GitHub tag jdk8u352-b08-openj9-0.35.0 (连字符) 与 jdk8u352-b08_openj9-0.35.0 (下划线) 挂的是同一个资产; legacy 按 tag 起名, 列成两个版本 |

## 429 退避记录

无。

## 口径: 每个数字怎么来的

- **违规 (lists 档)**: 与离线对拍同一个 `parityResult.violations()` 汇总的三类——P1: legacy 解析得出最新版的大版本, 新结果里没有; P2: 各大版本最新与 legacy 不同且不在白名单里, 或新结果比 legacy 更旧; P3: legacy 给出的版本名新结果里没有 (改名、合并之外)。外加 `Available` 一边报错而另一边成功。两边都报「暂未提供 Windows 构建」是两边都拒绝, 不算。
- **一致 / 白名单内不同包 / 违规 (resolve 档)**: 两边都解析成功时, 文件名相等 (或按 aka.ms 标签归一后相等、或校验和相等)、校验和 (算法相同时) 与镜像直链相等、同一个输入返回的版本名相同, 才是一致; 文件不同只有在 `fileWhitelist` 里 (并核实证据) 才算白名单内不同包; 其余任一处不同都是违规。
- **违规 (resolve 档) 还包括**: legacy 解析成功而新适配器失败。**新增能力**: legacy 解析不了而新适配器成功。**两边都失败**: 只记录 (如 kona 的 17.0.4, 两边都取不到校验和)。
- **新结果多出**: 只在新结果里有的名字, 且该发行版的名字是文件名的函数 (dragonwell、kona、semeru)——legacy 的名字是同一批文件的另一种写法, 解析不了是已知的, 没有调 legacy。其余发行版新结果多出的名字两边都调了, 按上面的规则判定 (多数是 legacy 列表不展示、但按名字能装的版本, 落在「一致」)。
- **未完成**: 限额 (legacy 的 GitHub 未认证限额 60 次/时/IP)、重试后仍像瞬时失败、或该组合因此停下而没跑的工作项。未完成的组合让测试失败, 但不算违规。
- **尺寸不符**: 没有校验和、`Size` 已知的包, HEAD 的 `Content-Length` 与 `Size` 不相等的个数。
- **别名**: 按 profile 的宽松写法 (`looseSpec`) 另调一次 `Resolve` 的比较, 判定规则同 resolve 档。
