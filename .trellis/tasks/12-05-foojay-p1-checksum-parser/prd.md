# P1 校验和解析：旁路格式纯函数解析器与官方索引查找

## Goal

新增 `internal/checksum` 包，把"从厂商官方来源取校验和"做成与发行版元数据无关的三类能力：三种旁路文件格式的解析、两个官方索引的解析与查找、带上限的旁路文件取数。M1 的通用适配器拿 profile 声明的来源链（`internal/provider/foojay/profiles.go` 的 `[]checksumSource`）逐节调用这里。包只收 URL、格式、文件名这类原始参数，不导入 foojay 包；M1 对接之前也不被任何非测试代码导入。

这是 D3（"无校验和的版本容忍并尽量补"）里"尽量补"的那一半。M0 的对拍确认 temurin、microsoft、semeru、dragonwell、kona、graalvm 六个发行版的校验和都靠旁路文件或官方索引，迁移后校验强度不下降，取决于这一层做得对不对。

## Background

- **来源链与格式已在 foojay 包里声明**（纯数据，M0）：`checksumKind`（`inline` / `uri` / `sidecar` / `index`）、`checksumFormat`（`sha256sum` / `bsd-md5` / `bare-hex`）、`indexName`（`corretto-indexmap` / `kona-v1`）。P1 实现后三种取数方式：`uri` 与 `sidecar` 用三种格式解析旁路文件，`index` 用两个官方索引。`inline` 不需要取数。
- **legacy 里的现有实现是行为基准**，M2 随 legacy 删除：microsoft（`.sha256sum.txt` 解析）、graalvm（`fetchSHA256`，裸 hex）、dragonwell（`fetchSHA256`，第二列是内部构建路径）、semeru（`parseSidecarSum`）、kona（`parseMD5Sidecar`、`matchIndexChecksum`）、corretto（`indexMap`、`jdkEntry`）。M0 的离线对拍已证明它们给出的值与厂商一致（旁路 327 条逐条相等）。索引的测试样本从它们的测试文件里原样搬（`kona_test.go` 的 `realIndexFixture` 含三个陷阱样本）。
- **M0 的夹具里有真实样本**：`internal/provider/foojay/testdata/disco/ids-<arch>.jsonl.gz` 每行的 `checksum_file` 是旁路文件的原文，共 509 份——sha256sum 416 份（temurin、temurin-ea、microsoft、semeru、dragonwell）、BSD md5 87 份（kona）、裸 hex 6 份（graalvm）。`testdata/oracle/<arch>/<distro>.json` 是 legacy 实际给出的校验和，可作对照。
- **M0 发现的四个坑**：
  1. kona `17.0.4` 的 `.md5` 旁路文件其实是整个 JDK zip（夹具里那条记录的 `checksum_file_status` 是 -1，超过 64 KB 上限）。legacy 用 `app.HTTPGetText` 整体读回，60 秒超时才报错。
  2. 服务器对带 Range 的请求回 206，要按成功处理（夹具里 509 份全是 206）。
  3. 有的镜像对不存在的路径回 `200 + text/html`（父任务 design C9）：解析不了的正文必须报错，不能被当成"没有校验和"。
  4. foojay 的内联校验和会过期（父任务 design C16）：有旁路的发行版以旁路为准。来源链的顺序是 M1 适配器的事，P1 只需把"取不到"和"取到了但解析不了"分成不同的错误，让上层能决定降级还是中止。

## Requirements

**R1 旁路文件解析（纯函数）**

- 三种格式，与 foojay 包的 `checksumFormat` 一一对应：`sha256sum`（`<hex>  <文件名>`）、`bsd-md5`（`MD5 (<文件名>) = <hex>`）、`bare-hex`（整个文件只有 hex）。
- 返回小写十六进制。校验字母表与长度：sha256 必须是 64 位，md5 必须是 32 位；不对就报错。
- 容错：首尾空白、UTF-8 BOM、CRLF 换行、hex 大小写、sha256sum 的二进制模式标记（`<hex> *<文件名>`）、文件名含空格。
- 多行文件：恰好一行有效记录时不要求文件名匹配（dragonwell 的第二列是内部构建路径，与发布文件名对不上）；多于一行时按调用方给的文件名匹配，匹配不到报错，不取第一行。
- 错误信息说明期望的格式与实际内容的现象（"不是 sha256sum 格式"、"长度 62 不是 64"），二进制正文不原样打印。

**R2 旁路文件取数**

- `*http.Client` 由调用方传入，便于 httptest 表测。
- 请求带 `Range: bytes=0-<上限-1>` 头，并限制读取字节数；上限是包内常量（64 KB 足够）。服务器无视 Range 回更大的正文时，读到上限即停止并报"超出上限"，不把整个 JDK 读回来。
- 200 与 206 都按成功；非 2xx、超出上限、空正文、解析失败分别报错，错误信息带 URL 与原因。
- 包内不做缓存、重试、降级：都是 M1 适配器按来源链处理的事。

**R3 Corretto 官方索引**

- 地址 `https://raw.githubusercontent.com/corretto/corretto-downloads/main/latest_links/indexmap_with_checksum.json`，结构 `windows.{架构}.jdk.{大版本}.zip` → `{checksum, checksum_sha256, resource}`。
- 按（架构, 大版本）查找，返回 SHA256 与资源文件名（从 `resource` 路径取）。架构名用索引里的键原样匹配（`x64` / `aarch64`）。
- 索引只覆盖每个大版本的最新 patch。比对资源文件名与 foojay 的 filename 是否一致，由 M1 适配器做；P1 必须把文件名一起返回。
- 索引里没有的条目（大版本缺失、架构缺失）返回"未命中"，不是错误。
- 条目给了 `checksum_sha256` 却不是 64 位 hex、或缺 `resource`：报 `ErrBadSource`。这是来源异常，不是"没有校验和"，不能被当成未命中后降级成无校验安装（复核时补，2026-12-05；现网样本里没有这种条目）。

**R4 Kona 官方索引**

- 地址 `https://tencent.github.io/konajdk/releases/kona-v1.json`，结构是大版本字符串 → `[{version, files: [{os, filename, checksum}]}]`。
- 按（版本, 文件名）查找 SHA256，与 legacy 的 `matchIndexChecksum` 同口径：文件名精确相等，不看 `os`；checksum 不是 64 位 hex 的条目视为未命中。
- 索引滞后一两个季度，未命中是常态，M1 会走 `.md5` 旁路。

**R5 索引取数**

- 两个索引都是一次拉取的小 JSON，用 `app.HTTPGetJSON` 同款的客户端约定（60 秒超时）；解析失败报错，不返回半截索引。

**R6 测试（全部离线，默认 `go test ./...` 不发请求）**

- 表测：三种格式的正常样本与 R1 列的全部容错、错误样本；两个索引的解析与查找（命中、未命中、架构缺失、大版本缺失、checksum 形态异常），样本用 legacy 测试里的实测原文。
- 取数表测（httptest）：200、206、404、500、服务器无视 Range 回超大正文、HTML 错误页、空正文；断言请求带了 Range 头。
- 夹具回归：读 M0 夹具里全部 509 份旁路原文（只读文件，不导入 foojay 包），逐份解析；oracle 里对同一文件给了同算法校验和的，必须逐条相等。kona 那条超限记录按"超出上限"的错误路径覆盖。

**R7 文档**：`AGENTS.md` 的架构一节加 `internal/checksum/` 一条（职责、不导入 foojay、M1 对接）。

### 对外契约（建议命名，评审时可改）

```go
package checksum

// Format 是旁路文件的格式, 与 foojay 包的 checksumFormat 取值一致。
type Format string

const (
	SHA256Sum Format = "sha256sum"
	BSDMD5    Format = "bsd-md5"
	BareHex   Format = "bare-hex"
)

// Parse 按格式解析旁路文件内容, 返回小写 hex。filename 可为空; 多行文件靠它定位。
func Parse(format Format, body, filename string) (string, error)

// Fetch 下载旁路文件并解析。读取有上限, 防止把误指的 JDK zip 整个读回来。
func Fetch(client *http.Client, url string, format Format, filename string) (string, error)

// ParseCorrettoIndex 解析 corretto 的 indexmap_with_checksum.json。
func ParseCorrettoIndex(body []byte) (*CorrettoIndex, error)

// Lookup 按 (架构, 大版本) 取该大版本最新 patch 的 SHA256 与资源文件名。
// 未命中时 ok 为 false 且不报错; 条目给了校验和却是坏的时报 ErrBadSource。
func (idx *CorrettoIndex) Lookup(arch string, major int) (CorrettoEntry, bool, error)

// ParseKonaIndex 解析 kona-v1.json。
func ParseKonaIndex(body []byte) (*KonaIndex, error)

// Lookup 按 (版本, 文件名) 取 SHA256。
func (idx *KonaIndex) Lookup(version, filename string) (string, bool)
```

错误分三类，供 M1 决定降级还是中止：**来源取不到**（网络、非 2xx）、**来源异常**（超出上限、解析不了——说明上游或地址有问题，不该静默降级）、**未命中**（索引里没有，正常降级）。

## 约束

- 不导入 `jvm/internal/provider/...`（含 foojay），避免与 M1 之后的 `foojay → checksum` 依赖成环；允许导入 `jvm/internal/app`。
- 不改 legacy provider（它们的解析代码在 M2 随包删除），不改 `cmd`，不改 `internal/jdk`。
- 不引入新依赖；注释与文案用中文；导出符号有文档注释；错误用 `fmt.Errorf("...: %w", err)` 包裹。
- M1 之前没有任何非测试代码导入本包：`go list -deps .` 的结果里不含 `jvm/internal/checksum`。

## Acceptance Criteria

- [x] AC1（R1）三种格式各有表测：正常样本；首尾空白 / BOM / CRLF / 大小写 / `*` 标记 / 含空格文件名各至少一例；长度或字母表不对各至少一例；多行文件在"恰一行""按文件名命中""匹配不到"三种情况下的行为各有断言。
- [x] AC2（R2）取数表测覆盖 200、206、404、500、无视 Range 的超大正文、HTML 错误页、空正文；断言请求带 Range 头，超大正文在达到上限时停止读取。
- [x] AC3（R3、R4、R5）两个索引的解析与查找表测用的是 legacy 测试里的实测原文（kona 含三个陷阱样本）；未命中与错误是两种返回；corretto 的坏条目（校验和非空但畸形、缺 resource）报 `ErrBadSource`。
- [x] AC4（R6）夹具回归：509 份旁路原文全部解析成功，与 oracle 的同算法校验和逐条相等；kona 的超限记录走错误路径。
- [x] AC5 `internal/checksum` 的非测试代码不导入 `jvm/internal/provider/...`；`go list -deps .` 不含 `jvm/internal/checksum`。
- [x] AC6 `make vet`、`make test`、`make test-race` 通过；`go test ./...` 全程不联网。
- [x] AC7（R7）`AGENTS.md` 已加 `internal/checksum/` 条目。

## Out of Scope

- 来源链的编排（inline → uri → sidecar → index 的顺序、何时降级）：M1 的通用适配器。
- "警告并继续"的判定与文案（D3、D8）：M1。
- zulu 的第二个校验和来源（Azul Metadata API，父任务 design 的 Q3）：**已决定不做**（2026-12-05，用户原话"不要平白增加复杂度"），不进本任务。
- 删除 legacy 里的解析代码：M2。
- 校验和的计算与比对（`internal/jdk` 的 `fileHash`）：不动。

## Notes

- 父任务 design §5.2："校验和的声明与取数分属两处……`internal/checksum` 只收 URL、格式、算法这类原始参数，两边互不导入，在通用适配器里对接。"AC5 是这条约定的落地。
- 与 M0 的文件不重叠（M0 不动 `internal/checksum/`）。共享文档只有 `AGENTS.md`，改之前重新读最新内容，只追加自己的条目。
- M0 的 `parity_test.go` 里有一个最小解析器 `parseChecksumFile`（只供离线对拍）。本任务落地后，两者是同一批夹具上的两份实现；要不要让对拍改用新包，留给 M1 评估，本任务不改 `parity_test.go`。

## 验收记录（2026-12-05）

- 主会话独立验证：`gofmt -l .` 为空；`go vet ./...`、`go test ./...`、`go test -race ./...` 全过；`go list -deps .` 不含 foojay 与 checksum，checksum 包（含测试）不依赖 provider。
- trellis-check 全范围复核（有保留通过）：修了 kona 重复键（改为该键未命中）、裸 hex 兼容写法、护栏的连接关闭转发等；保留项「corretto 坏条目算未命中」已由主会话收紧为 `Lookup` 报 `ErrBadSource`（只拒这一个版本）。
- 已知限制：离线护栏只拦走默认 transport 的客户端，自带 transport 的不经过它（有绊线测试 `TestNoUnguardedTransport`）；`fixture_test.go` 的 `sidecarChains` 是 `profiles.go` 的手抄副本，由 M1 加断言对齐。
- 实现子代理调试时误发过一次真实请求（`GET github.com/x.md5`，404），已删调试文件并加离线护栏；复核时实测护栏挂上后测试二进制零外连。
