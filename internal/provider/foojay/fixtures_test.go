package foojay

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 夹具 (testdata/disco) 与 legacy 标准答案 (testdata/oracle) 的装载辅助。离线对拍
// (parity_test.go) 读; 夹具是 2026-12-05 之前由现网采集写下的冻结快照 (采集工具已随 legacy 删除), 这里读的是它写下的格式
// 就是这里读的格式。
//
// 夹具是 foojay 的原始响应体 (gzip 压缩), 不解析、不重排; manifest.json 记录每个
// 文件的来源 URL、采集时间、未压缩字节数、sha256 与条数, 装载时逐项核对, 被改动过
// 的夹具在这里就会被发现。可读性由 manifest 与对拍报告补。
//
// 标准答案是 legacy 适配器在现网的返回值 (明文 JSON, 键排序、两空格缩进, 便于人工审阅
// 与 diff), 只存 provider 的返回, 不含任何本机状态。

const (
	fixtureDir   = "testdata/disco"
	oracleDir    = "testdata/oracle"
	manifestFile = "manifest.json"

	// fixtureBudget 是夹具 gzip 后的总量上限 (PRD 约束 300 KB)。
	fixtureBudget = 300 * 1024
)

// parityArches 是采集与对拍覆盖的两个架构 (app.NormArch 的规范值)。
var parityArches = []string{"x64", "aarch64"}

// detailFull 是 /ids 夹具录下全部合规条目详情的发行版 (其余只录每个大版本的最新包):
//   - zulu: 同一个 Java 版本常有多个包 (Azul 的重建包、同一文件的两套名字), 其中一部分条目缺
//     build 号、缺校验和, 只有全量详情才分得清哪条能用;
//   - temurin / temurin-ea: 默认发行版, 全量详情让校验和的对拍 (P5) 覆盖到每一个版本名,
//     重发包例外表 (temurinRespins) 也靠录下来的直链 tag 核对;
//   - dragonwell / semeru / kona: 校验和都在旁路文件里, 全量详情连带旁路内容让 P5 覆盖到每一个
//     版本名。版本名本身不依赖这些详情 (名字只由列表项推出, 见 TestNamesNeedNoDetails)。
var detailFull = map[string]bool{
	"zulu": true, "temurin": true, "temurin-ea": true,
	"dragonwell": true, "semeru": true, "kona": true,
}

// 夹具与标准答案的文件名约定。
func gaFixture(distro, arch string) string {
	return distro + "-" + arch + "-ga.json.gz"
}

func eaFixture(distro, arch string, major int) string {
	return distro + "-" + arch + "-ea-v" + strconv.Itoa(major) + ".json.gz"
}

func idsFixture(arch string) string { return "ids-" + arch + ".jsonl.gz" }

func oraclePath(arch, distro string) string {
	return filepath.Join(oracleDir, arch, distro+".json")
}

// manifestEntry 是 manifest.json 的一项, 对应一个夹具文件。
type manifestEntry struct {
	File       string `json:"file"`        // 相对 fixtureDir
	URL        string `json:"url"`         // 来源地址; ids 文件是端点模板
	CapturedAt string `json:"captured_at"` // RFC 3339
	Status     int    `json:"status"`      // HTTP 状态码
	Bytes      int    `json:"bytes"`       // 未压缩内容的字节数
	SHA256     string `json:"sha256"`      // 未压缩内容的摘要
	Count      int    `json:"count"`       // result 的长度; ids 文件是行数
}

// idsRecord 是 ids-<arch>.jsonl.gz 的一行: /ids 的原始响应体 (body, 原样嵌入) 加上
// 它对应的 id。Detail 本身不含 id, 不带上就无法与列表项关联。Status 是 /ids 的 HTTP 状态码,
// 200 不写; 非 200 时 body 是错误响应 (如 400 "Package id not found": 列表里有这个条目,
// 详情端点却不认识它), 这类 id 没有可用的 Detail。
// ChecksumFile 是这个包的校验和旁路文件的内容 (按 profile 来源链里第一个取得到的旁路:
// checksum_uri, 或直链加后缀), 有了它离线对拍才能核对"旁路里的校验和 = legacy 的校验和"。
// ChecksumFileStatus 是取旁路的结果: 200 / 206 取到内容 (请求带 Range, 支持的服务器回 206);
// -1 文件超过读取上限 (kona 的 17.0.4 把 JDK zip 传成了 .md5); 其余非 0 是 HTTP 状态码;
// 0 表示这个包没有旁路可取。
type idsRecord struct {
	ID                 string          `json:"id"`
	Body               json.RawMessage `json:"body"`
	Status             int             `json:"status,omitempty"`
	ChecksumFile       string          `json:"checksum_file,omitempty"`
	ChecksumFileStatus int             `json:"checksum_file_status,omitempty"`
}

// oracleFile 是 testdata/oracle/<arch>/<distro>.json: 一个 legacy 适配器在一个架构下的
// 全部标准答案。
type oracleFile struct {
	Arch        string                   `json:"arch"`
	Distro      string                   `json:"distro"`
	CapturedAt  string                   `json:"captured_at"` // 基础部分的采集时间 (RFC 3339)
	Stable      bool                     `json:"stable"`      // 本次基础采集与上一次逐项一致; 首次采集为 false
	Releases    []oracleRelease          `json:"releases"`    // Available 的结果
	ReleasesErr string                   `json:"releases_err"`
	Majors      map[string]*oracleMajor  `json:"majors"`                // 键是大版本号
	Roundtrip   map[string]oracleResolve `json:"roundtrip"`             // legacy 回环, 键是版本名
	RoundtripAt string                   `json:"roundtrip_captured_at"` // 回环部分的采集时间; 没做回环时为空
}

// oracleMajor 是 legacy 对一个大版本的三个查询结果。错误原样记录: 预期内的错误
// (如 temurin 在 aarch64 下某个大版本没有包) 也是标准答案的一部分。
type oracleMajor struct {
	PatchName   string        `json:"patch_name"` // LatestPatch 返回的 ReleaseName
	PatchErr    string        `json:"patch_err"`
	Latest      oracleAsset   `json:"latest"` // Resolve(<纯大版本>) 的结果, 带直链与校验和
	LatestErr   string        `json:"latest_err"`
	Versions    []oracleAsset `json:"versions"` // ListVersions; 轻量查询不填直链
	VersionsErr string        `json:"versions_err"`
}

// oracleAsset 是 app.Asset 在标准答案里的投影。File 是 path.Base(ZipURL);
// 轻量查询 (dragonwell、kona、semeru 的 ListVersions) 不填直链, File 为空是正常的。
type oracleAsset struct {
	Name      string `json:"name"` // ReleaseName
	Semver    string `json:"semver"`
	File      string `json:"file"`
	URL       string `json:"url"`
	MirrorURL string `json:"mirror_url"`
	Checksum  string `json:"checksum"`
	Algo      string `json:"algo"`
}

// oracleResolve 是一次 legacy Resolve 的结果: Asset 与错误二者必有其一。
type oracleResolve struct {
	Asset *oracleAsset `json:"asset"`
	Err   string       `json:"err"`
}

func gunzip(data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(zr)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// readManifest 读取 manifest.json; 文件不存在时返回空 (采集阶段从空开始累积)。
func readManifest() ([]manifestEntry, error) {
	raw, err := os.ReadFile(filepath.Join(fixtureDir, manifestFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var entries []manifestEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", manifestFile, err)
	}
	return entries, nil
}

// loadFixture 读取并解压一份夹具, 先核对 manifest 里的字节数与 sha256。
func loadFixture(t *testing.T, file string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixtureDir, file))
	if err != nil {
		t.Fatalf("读取夹具 %s: %v", file, err)
	}
	data, err := gunzip(raw)
	if err != nil {
		t.Fatalf("解压夹具 %s: %v", file, err)
	}
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, e := range entries {
		if e.File != file {
			continue
		}
		if e.Bytes != len(data) || e.SHA256 != sha256Hex(data) {
			t.Fatalf("夹具 %s 与 manifest 不符: 实际 %d 字节 / sha256 %s, manifest 记录 %d 字节 / %s",
				file, len(data), sha256Hex(data), e.Bytes, e.SHA256)
		}
		return data
	}
	t.Fatalf("夹具 %s 不在 %s 里", file, manifestFile)
	return nil
}

// loadPackages 读取一份 GA / EA 列表夹具并解码, 条数必须与 manifest 一致。
func loadPackages(t *testing.T, file string) []Package {
	t.Helper()
	pkgs, err := decodePackages(loadFixture(t, file))
	if err != nil {
		t.Fatalf("夹具 %s: %v", file, err)
	}
	if want := manifestCount(t, file); want != len(pkgs) {
		t.Fatalf("夹具 %s 解码出 %d 条, manifest 记录 %d 条", file, len(pkgs), want)
	}
	return pkgs
}

// loadIDs 读取某架构的 /ids 夹具, 返回 id → Detail。详情端点不认识的 id 不在结果里,
// 见 loadIDFailures。
func loadIDs(t *testing.T, arch string) map[string]Detail {
	t.Helper()
	details, _ := readIDs(t, arch)
	return details
}

// loadIDFailures 返回某架构下 /ids 取不到详情的 id → HTTP 状态码 (列表里有、详情端点不认识)。
func loadIDFailures(t *testing.T, arch string) map[string]int {
	t.Helper()
	_, failed := readIDs(t, arch)
	return failed
}

// readIDs 读取并解码某架构的 /ids 夹具, 行数 (成功与失败都算) 必须与 manifest 一致。
func readIDs(t *testing.T, arch string) (map[string]Detail, map[string]int) {
	t.Helper()
	data := loadFixture(t, idsFixture(arch))
	details := map[string]Detail{}
	failed := map[string]int{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec idsRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("ids 夹具 %s 有一行不是 idsRecord: %v", idsFixture(arch), err)
		}
		if _, dup := details[rec.ID]; dup {
			t.Fatalf("ids 夹具 %s 里 id %s 重复", idsFixture(arch), rec.ID)
		}
		if rec.Status != 0 {
			failed[rec.ID] = rec.Status
			continue
		}
		d, err := decodeDetail(rec.Body)
		if err != nil {
			t.Fatalf("ids 夹具 %s 的 id %s: %v", idsFixture(arch), rec.ID, err)
		}
		if s := rec.ChecksumFileStatus; s == http.StatusOK || s == http.StatusPartialContent {
			d.ChecksumFile = rec.ChecksumFile
		}
		details[rec.ID] = d
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("读取 ids 夹具 %s: %v", idsFixture(arch), err)
	}
	if want := manifestCount(t, idsFixture(arch)); want != len(details)+len(failed) {
		t.Fatalf("ids 夹具 %s 解码出 %d 条, manifest 记录 %d 条", idsFixture(arch), len(details)+len(failed), want)
	}
	return details, failed
}

// manifestCount 返回 manifest 为某夹具记录的条数。
func manifestCount(t *testing.T, file string) int {
	t.Helper()
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, e := range entries {
		if e.File == file {
			return e.Count
		}
	}
	t.Fatalf("夹具 %s 不在 %s 里", file, manifestFile)
	return 0
}

// oracleRelease 是 app.Release 在标准答案里的投影 (小写键, 便于阅读)。
type oracleRelease struct {
	Major int  `json:"major"`
	LTS   bool `json:"lts"`
}

// loadOracle 读取一个 (架构, 发行版) 的标准答案。
func loadOracle(t *testing.T, arch, distro string) *oracleFile {
	t.Helper()
	raw, err := os.ReadFile(oraclePath(arch, distro))
	if err != nil {
		t.Fatalf("读取标准答案: %v", err)
	}
	var of oracleFile
	if err := json.Unmarshal(raw, &of); err != nil {
		t.Fatalf("解析 %s: %v", oraclePath(arch, distro), err)
	}
	if of.Arch != arch || of.Distro != distro {
		t.Fatalf("%s 的内容是 %s/%s", oraclePath(arch, distro), of.Arch, of.Distro)
	}
	if of.Majors == nil {
		t.Fatalf("%s 没有 majors", oraclePath(arch, distro))
	}
	return &of
}

// TestFixturesIntact 守住"夹具就是录下来的真实响应": 每份夹具与 manifest 逐项相符、
// 可被解码、条数一致, 预期的夹具齐全, 目录里没有 manifest 之外的文件, 总量在预算内。
func TestFixturesIntact(t *testing.T) {
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("%s/%s 不存在或为空: 夹具未录制 (夹具是 2026-12-04/05 的冻结快照)", fixtureDir, manifestFile)
	}
	listed := map[string]bool{}
	var totalIDs, totalBytes int64
	for _, e := range entries {
		if listed[e.File] {
			t.Errorf("manifest 里 %s 出现多次", e.File)
		}
		listed[e.File] = true
		info, err := os.Stat(filepath.Join(fixtureDir, e.File))
		if err != nil {
			t.Errorf("夹具 %s: %v", e.File, err)
			continue
		}
		totalBytes += info.Size()
		if strings.HasSuffix(e.File, ".jsonl.gz") {
			arch := strings.TrimSuffix(strings.TrimPrefix(e.File, "ids-"), ".jsonl.gz")
			totalIDs += int64(len(loadIDs(t, arch)))
			continue
		}
		loadPackages(t, e.File)
	}
	if totalBytes > fixtureBudget {
		t.Errorf("夹具 gzip 后共 %d 字节, 超过预算 %d 字节", totalBytes, int64(fixtureBudget))
	}
	if totalIDs < 180 {
		t.Errorf("/ids 详情共 %d 条, 少于 180 条", totalIDs)
	}

	// 预期的夹具齐全: 每个 GA 发行版每个架构一份列表, 每个架构一份 ids 与至少一份 EA 列表。
	for _, arch := range parityArches {
		for _, p := range profiles {
			switch p.ReleaseStatus {
			case "ga":
				if !listed[gaFixture(p.Name, arch)] {
					t.Errorf("缺少夹具 %s", gaFixture(p.Name, arch))
				}
			case "ea":
				n := 0
				for f := range listed {
					if strings.HasPrefix(f, p.Name+"-"+arch+"-ea-v") {
						n++
					}
				}
				if n < 2 {
					t.Errorf("%s 在 %s 下的 EA 列表夹具只有 %d 份, 至少要 2 份 (当前 EA 大版本与探测用的下一个)", p.Name, arch, n)
				}
			}
		}
		if !listed[idsFixture(arch)] {
			t.Errorf("缺少夹具 %s", idsFixture(arch))
		}
	}

	// 目录里不应有 manifest 之外的文件。
	err = filepath.WalkDir(fixtureDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(fixtureDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel != manifestFile && !listed[rel] {
			t.Errorf("%s 不在 manifest 里", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 %s: %v", fixtureDir, err)
	}
}
