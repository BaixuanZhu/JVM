package checksum

// 夹具回归: 直接读 foojay 包的 M0 夹具与 legacy 标准答案 (只读文件, 不导入 foojay 包), 把全部旁路原文逐份
// 过一遍解析器, 并与 legacy 实际给出的校验和对照。全程离线。
//
// 夹具在 internal/provider/foojay/testdata/ 下:
//   - disco/ids-<arch>.jsonl.gz: 每行一个 /ids 响应, checksum_file 是旁路文件原文, checksum_file_status 为
//     200 / 206 表示取到了内容, -1 表示超过 64 KB 上限 (kona 的 17.0.4 把 JDK 安装包传成了 .md5);
//   - disco/<distro>-<arch>-ga.json.gz 等: packages 列表, 用来把 /ids 的 id 对到发行版;
//   - oracle/<arch>/<distro>.json: legacy 适配器在现网的返回值 (标准答案)。

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// 夹具与标准答案的目录 (相对本包目录 internal/checksum, 上一级是 internal/; 采集与格式见 foojay 包的
// fixtures_test.go)。
const (
	discoDir  = "../provider/foojay/testdata/disco"
	oracleDir = "../provider/foojay/testdata/oracle"
)

// ---- 来源链声明 ----

// sidecarSource 是来源链上的一个旁路来源: uri 取 /ids 的 checksum_uri, sidecar 取直链加后缀。
type sidecarSource struct {
	kind   string
	format Format
	suffix string
	algo   string
}

// sidecarChains 镜像 foojay 包 profiles.go 里各 profile 的 Checksum 声明中的旁路来源 (不能导入那个包, 只能
// 抄一份; 那边改了声明, 这里要跟着改)。内联值与官方索引没有旁路文件, 不在此列; 链的先后顺序照抄, 采集夹具
// 时也是按它取第一个有地址的旁路来源 (capture_test.go 的 fetchChecksumFiles)。
var sidecarChains = map[string][]sidecarSource{
	"temurin":    {{"uri", SHA256Sum, "", "sha256"}},
	"temurin-ea": {{"uri", SHA256Sum, "", "sha256"}},
	"microsoft":  {{"uri", SHA256Sum, "", "sha256"}},
	"semeru":     {{"uri", SHA256Sum, "", "sha256"}, {"sidecar", SHA256Sum, ".sha256.txt", "sha256"}},
	"dragonwell": {{"sidecar", SHA256Sum, ".sha256.txt", "sha256"}},
	"kona":       {{"uri", BSDMD5, "", "md5"}},
	"graalvm":    {{"uri", BareHex, "", "sha256"}},
}

// sidecarOf 按发行版的来源链找出这个包的旁路来源与地址: 第一个取得到地址的旁路来源。
func sidecarOf(distro string, d idsDetail) (sidecarSource, string, bool) {
	for _, s := range sidecarChains[distro] {
		u := ""
		switch s.kind {
		case "uri":
			u = d.ChecksumURI
		case "sidecar":
			if d.DirectDownloadURI != "" {
				u = d.DirectDownloadURI + s.suffix
			}
		}
		if u != "" {
			return s, u, true
		}
	}
	return sidecarSource{}, "", false
}

// ---- 夹具装载 ----

// idsRecord 是 ids-<arch>.jsonl.gz 的一行 (字段同 foojay 包夹具的 idsRecord)。
type idsRecord struct {
	ID                 string          `json:"id"`
	Body               json.RawMessage `json:"body"`
	ChecksumFile       string          `json:"checksum_file"`
	ChecksumFileStatus int             `json:"checksum_file_status"`
}

// idsDetail 是 /ids 响应里 result[0] 的链接类字段。
type idsDetail struct {
	Filename          string `json:"filename"`
	DirectDownloadURI string `json:"direct_download_uri"`
	ChecksumURI       string `json:"checksum_uri"`
}

// gunzipFile 读一个 gzip 文件并解压 (夹具解压后最大 0.5 MB)。
func gunzipFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("解压 %s: %v", path, err)
	}
	defer zr.Close()
	data, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("解压 %s: %v", path, err)
	}
	return data
}

// loadIDs 读某架构的 /ids 夹具, 只保留取过旁路文件的记录: 取到了内容 (200 / 206)、超限 (-1) 或别的状态码。
// 没有旁路可取的 (status 0) 不在返回里。
func loadIDs(t *testing.T, arch string) []idsRecord {
	t.Helper()
	data := gunzipFile(t, filepath.Join(discoDir, "ids-"+arch+".jsonl.gz"))
	var recs []idsRecord
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var rec idsRecord
		if err := dec.Decode(&rec); err != nil {
			t.Fatalf("ids 夹具 (%s) 有一行不是 idsRecord: %v", arch, err)
		}
		if rec.ChecksumFileStatus != 0 {
			recs = append(recs, rec)
		}
	}
	return recs
}

// detailOf 取一条 /ids 记录的详情。
func detailOf(t *testing.T, rec idsRecord) idsDetail {
	t.Helper()
	var body struct {
		Result []idsDetail `json:"result"`
	}
	if err := json.Unmarshal(rec.Body, &body); err != nil || len(body.Result) != 1 {
		t.Fatalf("/ids/%s 的响应不是恰好一个结果: %v", rec.ID, err)
	}
	return body.Result[0]
}

var listFixtureRe = regexp.MustCompile(`^([a-z0-9-]+)-(x64|aarch64)-(?:ga|ea-v[0-9]+)\.json\.gz$`)

// loadOwners 读全部 packages 列表夹具, 返回 id → 发行版名 (与标准答案的文件名一致: temurin / temurin-ea / ...)。
func loadOwners(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(discoDir)
	if err != nil {
		t.Fatalf("读取夹具目录 %s: %v", discoDir, err)
	}
	owners := map[string]string{}
	for _, e := range entries {
		m := listFixtureRe.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		var list struct {
			Result []struct {
				ID string `json:"id"`
			} `json:"result"`
		}
		if err := json.Unmarshal(gunzipFile(t, filepath.Join(discoDir, e.Name())), &list); err != nil {
			t.Fatalf("解析列表夹具 %s: %v", e.Name(), err)
		}
		for _, p := range list.Result {
			if prev, dup := owners[p.ID]; dup && prev != m[1] {
				t.Fatalf("id %s 同时出现在 %s 与 %s 的列表夹具里", p.ID, prev, m[1])
			}
			owners[p.ID] = m[1]
		}
	}
	if len(owners) == 0 {
		t.Fatalf("%s 下没有找到 packages 列表夹具", discoDir)
	}
	return owners
}

// ---- 标准答案 ----

// oracleAsset 是 legacy 对某个版本给出的包 (标准答案里的投影, 字段同 foojay 包的 oracleAsset)。
type oracleAsset struct {
	Name     string `json:"name"` // ReleaseName
	File     string `json:"file"` // path.Base(ZipURL)
	URL      string `json:"url"`
	Checksum string `json:"checksum"`
	Algo     string `json:"algo"` // 空串等价于 sha256
}

// oracleFile 是一个 (架构, 发行版) 的标准答案 (只声明这里用到的字段)。
type oracleFile struct {
	Arch   string `json:"arch"`
	Distro string `json:"distro"`
	Majors map[string]*struct {
		Latest   oracleAsset   `json:"latest"`
		Versions []oracleAsset `json:"versions"`
	} `json:"majors"`
	Roundtrip map[string]struct {
		Asset *oracleAsset `json:"asset"`
	} `json:"roundtrip"`
}

// loadOracle 读一个 (架构, 发行版) 的标准答案里带校验和与直链的条目: 各大版本最新、版本列表、回环解析。
func loadOracle(t *testing.T, arch, distro string) []oracleAsset {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(oracleDir, arch, distro+".json"))
	if err != nil {
		t.Fatalf("读取标准答案: %v", err)
	}
	var of oracleFile
	if err := json.Unmarshal(raw, &of); err != nil {
		t.Fatalf("解析标准答案 %s/%s: %v", arch, distro, err)
	}
	if of.Arch != arch || of.Distro != distro {
		t.Fatalf("标准答案 %s/%s 的内容是 %s/%s", arch, distro, of.Arch, of.Distro)
	}
	var assets []oracleAsset
	add := func(a oracleAsset) {
		if a.Checksum != "" && a.URL != "" {
			assets = append(assets, a)
		}
	}
	for _, om := range of.Majors {
		add(om.Latest)
		for _, v := range om.Versions {
			add(v)
		}
	}
	for _, rec := range of.Roundtrip {
		if rec.Asset != nil {
			add(*rec.Asset)
		}
	}
	return assets
}

// microsoftLabelRe 从 foojay 的文件名里取 aka.ms 的版本标签。microsoft 的文件名与直链是 aka.ms 标签
// (重发包带序号, 如 21.0.13.1-1), legacy 的直链是 301 之后的 CDN 终址, 两边按直链对不上, 只能按标签对。
var microsoftLabelRe = regexp.MustCompile(`^microsoft-jdk-(.+)-windows-(x64|aarch64)\.zip$`)

// oracleMatches 在标准答案里找与这个包对应的条目: 直链逐字相等; microsoft 按 aka.ms 标签。
// 只按直链 (包) 对, 不按文件名: temurin 的 8u302 / 8u342 各有原包与 .1 重传包两条记录, 文件名相同、校验和不同。
func oracleMatches(assets []oracleAsset, distro string, d idsDetail) []oracleAsset {
	var hits []oracleAsset
	for _, a := range assets {
		if a.URL == d.DirectDownloadURI {
			hits = append(hits, a)
			continue
		}
		if m := microsoftLabelRe.FindStringSubmatch(d.Filename); distro == "microsoft" && m != nil && a.Name == m[1] {
			hits = append(hits, a)
		}
	}
	return hits
}

// algoLen 是各算法的十六进制长度。
func algoLen(algo string) int {
	if algo == "md5" {
		return md5Len
	}
	return sha256Len
}

// TestFixtureSidecars 把夹具里全部旁路原文逐份解析, 与 legacy 标准答案对照, 并让 kona 的超限记录走错误路径。
func TestFixtureSidecars(t *testing.T) {
	// 2026-12-05 录制的夹具里取到内容的旁路共 509 份; 与 oracle 同算法可比的 328 份。取下限防的是"一份都没读到"
	// 的空转通过, 夹具重录后数字变了改这里即可。
	const (
		minParsed   = 509
		minCompared = 300
	)

	owners := loadOwners(t)
	type tally struct {
		parsed, compared, diffAlgo, noOracle int
	}
	tallies := map[string]*tally{} // "架构/发行版"
	byFormat := map[Format]int{}
	oracles := map[string][]oracleAsset{}
	oracleOf := func(arch, distro string) []oracleAsset {
		if _, ok := oracles[arch+"/"+distro]; !ok {
			oracles[arch+"/"+distro] = loadOracle(t, arch, distro)
		}
		return oracles[arch+"/"+distro]
	}

	var (
		total        tally
		oversized    int
		konaOversize int
		otherStatus  int // 取过旁路、但状态码既不是 200 / 206 也不在夹具里记成超限的记录
	)
	note := func(key string) *tally {
		if tallies[key] == nil {
			tallies[key] = &tally{}
		}
		return tallies[key]
	}
	checkHex := func(arch, distro string, rec idsRecord, src sidecarSource, sum string) {
		if n := algoLen(src.algo); len(sum) != n || !isHex(sum) || sum != strings.ToLower(sum) {
			t.Errorf("%s/%s %s: 解析出 %q, 不是 %d 位小写十六进制 (%s)", arch, distro, rec.ID, sum, n, src.format)
		}
	}

	for _, arch := range []string{"x64", "aarch64"} {
		for _, rec := range loadIDs(t, arch) {
			d := detailOf(t, rec)
			distro := owners[rec.ID]
			if distro == "" {
				t.Fatalf("%s: /ids/%s (%s) 的 id 不在任何列表夹具里", arch, rec.ID, d.Filename)
			}
			key := arch + "/" + distro
			src, sidecarURL, ok := sidecarOf(distro, d)
			if !ok {
				t.Fatalf("%s %s: 录了旁路, 但 %s 的来源链里没有取得到地址的旁路来源 (sidecarChains 与 profiles.go 不一致?)",
					key, d.Filename, distro)
			}

			switch rec.ChecksumFileStatus {
			case -1:
				// 超限: 夹具没留内容, 用它的真实地址与格式走一遍 Fetch (见 checkOversized)
				oversized++
				if distro == "kona" {
					// kona 的 17.0.4: .md5 其实是整个 JDK 安装包
					konaOversize++
					if src.format != BSDMD5 || !strings.HasSuffix(d.ChecksumURI, ".md5") {
						t.Errorf("kona %s 的旁路 = (%s 格式, %s), want (bsd-md5, …%s.md5)", d.Filename, src.format, d.ChecksumURI, d.Filename)
					}
				}
				checkOversized(t, d.ChecksumURI, src.format, d.Filename)

			case http.StatusOK, http.StatusPartialContent:
				sum, err := Parse(src.format, rec.ChecksumFile, d.Filename)
				if err != nil {
					t.Errorf("%s %s: 解析旁路 %s 失败: %v", key, d.Filename, sidecarURL, err)
					continue
				}
				checkHex(arch, distro, rec, src, sum)
				byFormat[src.format]++
				note(key).parsed++
				total.parsed++

				// 与 legacy 对照: 同一个包、同一个算法的条目, 校验和必须逐条相等
				matches := oracleMatches(oracleOf(arch, distro), distro, d)
				var sameAlgo []oracleAsset
				for _, a := range matches {
					if algo := a.Algo; (algo == "" && src.algo == "sha256") || strings.EqualFold(algo, src.algo) {
						sameAlgo = append(sameAlgo, a)
					}
				}
				switch {
				case len(matches) == 0:
					note(key).noOracle++
					total.noOracle++
				case len(sameAlgo) == 0:
					note(key).diffAlgo++
					total.diffAlgo++ // kona: legacy 用官方索引的 sha256, 夹具里录的是 .md5 旁路
				default:
					note(key).compared++
					total.compared++
					for _, a := range sameAlgo {
						if !strings.EqualFold(a.Checksum, sum) {
							t.Errorf("%s %s (%s) 的校验和与 legacy 不一致: 旁路解析得 %s, legacy 给的是 %s (%s)",
								key, a.Name, d.Filename, sum, a.Checksum, sidecarURL)
						}
					}
				}
			default:
				// 别的状态码 (比如旁路漏挂时的 404): 夹具没留内容, 无从解析。计个数并记进日志, 不让它
				// 悄悄消失——否则各项加起来对不上取过旁路的记录数, 少验了几份也没人发现。
				otherStatus++
				t.Logf("%s %s: 夹具里旁路 %s 的状态码是 %d, 没有内容可解析, 未核对", key, d.Filename, sidecarURL, rec.ChecksumFileStatus)
			}
		}
	}

	keys := make([]string, 0, len(tallies))
	for k := range tallies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s := tallies[k]
		t.Logf("%-20s 解析 %3d 份: 与 oracle 相等 %3d / 算法不同不可比 %2d / oracle 没有这个包 %3d", k, s.parsed, s.compared, s.diffAlgo, s.noOracle)
	}
	t.Logf("共解析 %d 份 (sha256sum %d, bsd-md5 %d, bare-hex %d); 与 oracle 同算法逐条相等 %d 份, 算法不同不可比 %d 份, oracle 没有这个包 %d 份; 超限记录 %d 条 (kona %d); 别的状态码未核对 %d 条",
		total.parsed, byFormat[SHA256Sum], byFormat[BSDMD5], byFormat[BareHex], total.compared, total.diffAlgo, total.noOracle, oversized, konaOversize, otherStatus)

	if total.parsed < minParsed {
		t.Errorf("只解析了 %d 份旁路, 少于预期的 %d 份 (夹具没读全?)", total.parsed, minParsed)
	}
	if total.compared < minCompared {
		t.Errorf("只有 %d 份旁路与 oracle 同算法可比, 少于预期的 %d 份", total.compared, minCompared)
	}
	// 三种格式都要有真实样本; 每个 (架构, 发行版) 都要有与 oracle 对照上的条目
	for format, min := range map[Format]int{SHA256Sum: 400, BSDMD5: 80, BareHex: 1} {
		if byFormat[format] < min {
			t.Errorf("%s 格式的真实样本只有 %d 份, 少于 %d 份", format, byFormat[format], min)
		}
	}
	for _, k := range keys {
		if tallies[k].compared == 0 {
			t.Errorf("%s 的旁路一份都没与 oracle 对照上", k)
		}
	}
	// kona 的 17.0.4: .md5 其实是整个 JDK 安装包, 夹具里录为超限
	if konaOversize == 0 {
		t.Errorf("夹具里没有 kona 的超限记录, 「超出上限」的错误路径没有被真实样本覆盖")
	}
}

// checkOversized 让一条超限记录走 Fetch 的错误路径: 用它的真实地址与格式, 服务器无视 Range 回一个安装包大小的
// 正文, 应在读取上限处停下并报 ErrBadSource (legacy 的适配器在这里要把整个 JDK 读回来, 60 秒超时才报错)。
func checkOversized(t *testing.T, sidecarURL string, format Format, filename string) {
	t.Helper()
	if sidecarURL == "" {
		t.Fatal("超限记录没有旁路地址")
	}
	srv, _ := newServer(t, serveChunked(http.StatusOK, bigBody))
	to, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	// 请求地址保持记录里的真实地址 (改发到测试服务器), 错误信息里看到的就是真实的 URL
	count := &countTransport{base: rewriteTransport{base: http.DefaultTransport, to: to}}
	client := &http.Client{Transport: count}

	got, err := Fetch(client, sidecarURL, format, filename)
	if err == nil {
		t.Fatalf("Fetch(%s) = %q, 超过读取上限应当报错", sidecarURL, got)
	}
	if !errors.Is(err, ErrBadSource) {
		t.Errorf("Fetch(%s) 的错误类别应为 ErrBadSource, 实际: %v", sidecarURL, err)
	}
	for _, want := range []string{sidecarURL, "读取上限"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Fetch(%s) 的错误信息应包含 %q, 实际: %v", sidecarURL, want, err)
		}
	}
	if read := count.read.Load(); read != MaxSidecarBytes+1 {
		t.Errorf("Fetch(%s) 从响应体读了 %d 字节, 应在读到 %d 字节 (上限 + 1) 时停下", sidecarURL, read, MaxSidecarBytes+1)
	}
	if count.read.Load() >= int64(len(bigBody)) {
		t.Errorf("Fetch(%s) 把 %d 字节的正文整个读了回来", sidecarURL, len(bigBody))
	}
}
