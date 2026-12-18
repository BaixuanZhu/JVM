---
title: 发行版
description: jvm 支持的 JDK 发行版、distro@version 语法与完整性校验说明。
---

jvm 用 `[distro@]version` 语法选择发行版，**省略前缀默认 Temurin**。版本元数据统一取自 [foojay Disco API](https://api.foojay.io/disco/v3.0/packages)，安装包与校验和仍来自各发行版官方来源。

| 发行版 | 前缀 | 下载通道 | Windows ARM64 | 完整性校验 |
|--------|------|----------|---------------|------------|
| Temurin (Adoptium) | `temurin`（可省略） | 清华镜像优先 → 官方 GitHub 资产回退 | ⚠️ 部分版本（当前如 21 / 23） | SHA256 |
| Amazon Corretto | `corretto` | 直连 CloudFront CDN | ❌ 官方未发布 | SHA256（历史版本无官方校验和，见下） |
| Microsoft Build of OpenJDK | `microsoft` | 直连 VisualStudio CDN（aka.ms 标签） | ✅ 11 / 16 / 17 / 21 / 25 | SHA256 |
| Azul Zulu | `zulu` | 直连 cdn.azul.com | ✅ 部分版本（16–19 / 21 / 25 / 27） | SHA256（少数老版本无官方校验和，见下） |
| BellSoft Liberica | `liberica` | 直连 download.bell-sw.com | ✅ 覆盖 13 个大版本 | SHA1（官方只提供 SHA1） |
| Oracle GraalVM | `graalvm` | 直连 Oracle 官方 CDN | ❌ 官方未发布 | SHA256 |
| Alibaba Dragonwell (Standard) | `dragonwell` | GitHub release 资产 | ❌ 官方未发布 | SHA256 |
| Tencent Kona | `kona` | GitHub release 资产 | ❌ 官方未发布 | SHA256（官方索引）／MD5（索引滞后期走 `.md5` 旁路） |
| IBM Semeru (OpenJ9) | `semeru` | GitHub release 资产 | ❌ 官方未发布 | SHA256 |
| Temurin EA | `temurin-ea` | 直连 GitHub release 资产 | ⚠️ 同 Temurin | SHA256 |

`jvm available` 列出当前架构下有包的**全部大版本**（LTS 与非 LTS 一视同仁），上表的 ARM64 覆盖随上游滚动，以实际查询结果为准。ARM64 设备上 jvm 默认下载 ARM64 (aarch64) 版 JDK；选择 Corretto / GraalVM / Dragonwell / Kona / Semeru 时会明确报错并建议改用 Temurin / Microsoft。也可在 `~/.jvm/config.toml` 用 `arch` 显式指定目标架构（见[配置页]({{ '/docs/config/' | relative_url }})）。

## 用法示例

```powershell
jvm install 21               # temurin（默认）
jvm install corretto@21      # corretto
jvm install microsoft@21     # microsoft
jvm install zulu@21          # zulu
jvm install liberica@21      # liberica
jvm install graalvm@21       # Oracle GraalVM
jvm install dragonwell@21    # Alibaba Dragonwell（Standard）
jvm install kona@21          # Tencent Kona
jvm install semeru@21        # IBM Semeru（OpenJ9 虚拟机）
jvm install temurin-ea@28    # temurin 28 早期访问版（GA 前预览）

jvm available corretto       # 查看 corretto 有哪些大版本
jvm use corretto@21          # 切换到 corretto 21
```

## 版本号写法

- **大版本**：`21` —— 自动取该大版本的最新版本（或最新已装 patch）
- **点分数字前缀**：`21.0`、`21.0.13` —— `install` / `use` / `exec` 在精确与宽松写法落空后按段边界取语义最新版本；`uninstall`、`update` 与本地 zip 安装仍要求大版本或精确版本号
- **关键字**：`lts`、`latest` —— 仅 `jvm install` 可用（如 `jvm install lts`、`jvm install corretto@lts`），基于 foojay `term_of_support` 选择版本并回显 `输入 → 最终版本（发行版）`；`use` / `exec` / `pin` 不接受关键字
- **精确版本**：完整版本号精确匹配。**格式因发行版而异**，用 `jvm available <发行版> -a` 查看；例如 Temurin 是 `21.0.12+8`，Corretto 是 `21.0.12.8.1`，Dragonwell 是 `21.0.13.1.14.2`，Kona 的重建包是 `17.0.4.b2`，Semeru 带 OpenJ9 版本尾巴（如 `21.0.5+11_openj9-0.48.0`）

2026-12 起，Dragonwell / Kona / Semeru 的版本名统一取自发行包文件名，与旧写法的差异（如 Kona `17.0.4.1` → `17.0.4.b2`）属于同一次调整：已安装的旧写法目录在 jvm 升级后首次运行时自动改名；`.jvmrc` 里留着旧写法会报错并提示新写法。

已安装的多个发行版互不干扰，`jvm use` 时带上前缀即可精确切换。

## 完整性校验

每个发行版下载后都按其**官方提供的哈希**强制校验，损坏 / 篡改即报错中止：

- Temurin / Temurin EA / Microsoft / GraalVM / Dragonwell / Semeru —— **SHA256**
- Corretto —— **SHA256**（取自官方校验和索引，只覆盖每个大版本的最新 patch）
- Kona —— **SHA256**（官方索引命中时）／**MD5**（索引滞后期的新版本走官方 `.md5` 旁路）
- Liberica —— **SHA1**（BellSoft 官方只发布 SHA1，jvm 按其原样校验）
- Zulu —— **SHA256**（foojay 元数据内联值）

校验和来源「取不到」（网络故障、非 2xx 响应）一律报错中止——取不到不等于没有。只有官方确实没提供校验和的包属于例外，涉及 **Corretto 的历史版本**（不是该大版本最新 patch 的，官方索引不收）与 **Zulu 的少量老版本**（JDK 9 全部、6–8 的部分版本等）：安装时明示「没有官方校验和，跳过完整性校验（只核对了尺寸与 zip 结构）」，以字节数与 zip 结构为护栏——防截断与损坏，防不了篡改。

本地 zip 安装（`jvm install <distro@版本> <zip>`）不访问网络，也不做远程校验——文件由你手动负责。

## 为什么选这些发行版？

十家都提供**纯 zip 分发包**，解压即用，无需跑 msi 安装器——这是 jvm 能免管理员权限的关键。覆盖了主流场景：默认首选 Temurin；需要 Amazon / 阿里 / 腾讯的长期支持选 Corretto / Dragonwell / Kona；需要 OpenJ9 虚拟机（低内存占用）选 Semeru；要 LTS 全架构选 Microsoft / Liberica；要最全版本覆盖（含最新非 LTS）选 Zulu；要 Graal 编译器与 Native Image 选 GraalVM；想尝鲜未 GA 的大版本用 Temurin EA。后续如有同样以 zip 分发的发行版，扩展仍然基于统一的 foojay 元数据层。
