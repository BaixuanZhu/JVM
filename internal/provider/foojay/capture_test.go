//go:build parity

package foojay

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"jvm/internal/app"
	"jvm/internal/config"
	"jvm/internal/provider"

	// 空白导入 9 个 legacy 包完成注册 (与 main.go 相同), oracle 阶段经 provider.Get 取用。
	_ "jvm/internal/provider/corretto"
	_ "jvm/internal/provider/dragonwell"
	_ "jvm/internal/provider/graalvm"
	_ "jvm/internal/provider/kona"
	_ "jvm/internal/provider/liberica"
	_ "jvm/internal/provider/microsoft"
	_ "jvm/internal/provider/semeru"
	_ "jvm/internal/provider/temurin"
	_ "jvm/internal/provider/zulu"
)

// 本文件是现网采集 harness: 把 foojay 的真实响应录成离线夹具, 并用 legacy 适配器
// 现网跑出标准答案。必须同时带 parity 构建标签与 JVM_PARITY 环境变量才会发请求,
// 默认的 go test 与 CI 都不会执行。
//
//	JVM_PARITY=lists     go test -tags parity -run TestParityCapture -count=1 -timeout 30m -v ./internal/provider/foojay/
//	JVM_PARITY=ids       go test -tags parity -run TestParityCapture -count=1 -timeout 30m -v ./internal/provider/foojay/
//	JVM_PARITY=oracle    go test -tags parity -run TestParityCapture -count=1 -timeout 40m -v ./internal/provider/foojay/
//	JVM_PARITY=roundtrip go test -tags parity -run TestParityCapture -count=1 -timeout 60m -v ./internal/provider/foojay/
//
// 只调用 provider 方法, 不经过 cmd 层, 不碰注册表、PATH、shell profile 与 available-cache.json。
// GitHub 系三家受未认证限额约束 (每 IP 每小时 60 次); 本机若走多出口代理, 额度按出口节点
// 各算各的, 不得已时让 api.github.com 直连 (NO_PROXY=api.github.com) 用本机出口的额度。

// TestParityCapture 是现网采集的入口。JVM_PARITY 选择阶段, 不设置时直接跳过:
// 带 tag 也不会误发请求。JVM_PARITY_DISTROS 限定发行版子集 (逗号分隔),
// JVM_PARITY_ARCH 限定单个架构, 默认两个都跑。
func TestParityCapture(t *testing.T) {
	switch stage := os.Getenv("JVM_PARITY"); stage {
	case "":
		t.Skip("未设置 JVM_PARITY: 现网采集必须显式选择阶段")
	case "lists":
		captureLists(t)
	case "ids":
		captureIDs(t)
	case "oracle":
		captureOracle(t)
	case "roundtrip":
		captureRoundtrip(t)
	default:
		t.Fatalf("未知的 JVM_PARITY 阶段 %q", stage)
	}
}

// parityArchFilter 返回本次采集覆盖的架构。
func parityArchFilter(t *testing.T) []string {
	t.Helper()
	s := strings.TrimSpace(os.Getenv("JVM_PARITY_ARCH"))
	if s == "" {
		return parityArches
	}
	for _, a := range parityArches {
		if a == s {
			return []string{s}
		}
	}
	t.Fatalf("JVM_PARITY_ARCH=%q 无效 (可选 x64 / aarch64)", s)
	return nil
}

// parityDistroFilter 返回本次采集覆盖的发行版集合; 不设置时为全部。
func parityDistroFilter(t *testing.T) map[string]bool {
	t.Helper()
	s := strings.TrimSpace(os.Getenv("JVM_PARITY_DISTROS"))
	all := map[string]bool{}
	if s == "" {
		for _, p := range profiles {
			all[p.Name] = true
		}
		return all
	}
	for _, d := range strings.Split(s, ",") {
		d = strings.TrimSpace(d)
		if profileOf(d) == nil {
			t.Fatalf("JVM_PARITY_DISTROS 含未知发行版 %q", d)
		}
		all[d] = true
	}
	return all
}

// httpGet 带 jvm 的 User-Agent 发一次 GET, 返回状态码与响应体 (非 200 也返回, 由调用方决定如何记录)。
func httpGet(u string) (int, []byte, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("User-Agent", app.UserAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := app.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

// loadManifestMap 读取现有 manifest (没有则从空开始), 采集阶段按文件名覆盖条目。
func loadManifestMap(t *testing.T) map[string]manifestEntry {
	t.Helper()
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	mans := map[string]manifestEntry{}
	for _, e := range entries {
		mans[e.File] = e
	}
	return mans
}

// writeManifest 按文件名排序写回 manifest.json (键序固定, 便于 diff)。
func writeManifest(t *testing.T, mans map[string]manifestEntry) {
	t.Helper()
	files := make([]string, 0, len(mans))
	for f := range mans {
		files = append(files, f)
	}
	sort.Strings(files)
	entries := make([]manifestEntry, 0, len(files))
	for _, f := range files {
		entries = append(entries, mans[f])
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(entries); err != nil {
		t.Fatalf("编码 %s: %v", manifestFile, err)
	}
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatalf("创建 %s: %v", fixtureDir, err)
	}
	if err := os.WriteFile(filepath.Join(fixtureDir, manifestFile), buf.Bytes(), 0o644); err != nil {
		t.Fatalf("写入 %s: %v", manifestFile, err)
	}
}

// writeGzip 把 data 原样 gzip 后写到 path。
func writeGzip(path string, data []byte) error {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// bodySnippet 取响应体的前 300 字节 (单行), 用于把非 200 的原因打进日志。
func bodySnippet(body []byte) string {
	s := strings.Join(strings.Fields(string(body)), " ")
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

// captureIDs 录制 /ids 夹具: 每个架构一份 NDJSON (ids-<arch>.jsonl.gz), 每行一个条目
// ({"id": …, "body": <原始响应>})。范围是 detailFull 里的发行版的全部合规条目, 加上其余发行版
// 每个大版本的最新包 (对拍 P2 / P5 要用到它们的直链与校验和)。
// 每条详情再连同它的校验和旁路文件一起录 (见 fetchChecksumFiles)。
func captureIDs(t *testing.T) {
	want := parityDistroFilter(t)
	mans := loadManifestMap(t)
	for _, arch := range parityArchFilter(t) {
		need := map[string]bool{}
		for _, p := range profiles {
			if !want[p.Name] {
				continue
			}
			for _, file := range listFixturesOf(t, p, arch) {
				pkgs := loadPackages(t, file)
				if detailFull[p.Name] {
					for _, pkg := range pkgs {
						if p.Accept(pkg) {
							need[pkg.ID] = true
						}
					}
					continue
				}
				entries, err := indexEntries(p, pkgs, nil)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				for _, rel := range majors(entries) {
					if e := latest(entries, rel.Major); e != nil {
						need[e.ID] = true
					}
				}
			}
		}
		ids := make([]string, 0, len(need))
		for id := range need {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		if len(ids) == 0 {
			t.Fatalf("%s: 没有需要录制的条目", arch)
		}
		recs := fetchDetails(t, ids)
		sidecars := fetchChecksumFiles(t, recs, idOwners(t, want, arch))
		var buf bytes.Buffer
		for _, rec := range recs {
			line, err := json.Marshal(rec)
			if err != nil {
				t.Fatalf("编码 ids 记录: %v", err)
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
		data := buf.Bytes()
		if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
			t.Fatalf("创建 %s: %v", fixtureDir, err)
		}
		if err := writeGzip(filepath.Join(fixtureDir, idsFixture(arch)), data); err != nil {
			t.Fatalf("写入 %s: %v", idsFixture(arch), err)
		}
		mans[idsFixture(arch)] = manifestEntry{
			File:       idsFixture(arch),
			URL:        discoBase + "/ids/{id}",
			CapturedAt: time.Now().Format(time.RFC3339),
			Status:     http.StatusOK,
			Bytes:      len(data),
			SHA256:     sha256Hex(data),
			Count:      len(recs),
		}
		t.Logf("%s: %d 条 /ids 详情 (其中 %d 条带回了校验和旁路文件), %d 字节 (未压缩)", idsFixture(arch), len(recs), sidecars, len(data))
	}
	writeManifest(t, mans)
}

// idOwners 按列表夹具建立 id → profile 的对应, 取旁路文件时据此知道该用哪条来源链。
func idOwners(t *testing.T, want map[string]bool, arch string) map[string]*profile {
	t.Helper()
	owners := map[string]*profile{}
	for _, p := range profiles {
		if !want[p.Name] {
			continue
		}
		for _, file := range listFixturesOf(t, p, arch) {
			for _, pkg := range loadPackages(t, file) {
				owners[pkg.ID] = p
			}
		}
	}
	return owners
}

// checksumFileLimit 是旁路文件的读取上限。
const checksumFileLimit = 64 * 1024

// fetchChecksumFiles 给每条详情取回它的校验和旁路文件, 内容记进记录的 ChecksumFile:
// 来源链里 Kind 为 uri 的用详情的 checksum_uri, 为 sidecar 的用直链加声明的后缀。
// 最多读 checksumFileLimit 字节——kona 的 TencentKona-17.0.4 把整个 JDK zip 传成了 .md5 文件,
// 不设上限会把上百 MB 当文本读进来 (现有适配器在这里读到超时); 超限的记为超限 (Status -1),
// 内容丢弃。HTTP 非 200 原样记状态码; 网络错误让测试失败。返回取回内容的条数。
func fetchChecksumFiles(t *testing.T, recs []idsRecord, owners map[string]*profile) int {
	t.Helper()
	type job struct {
		rec *idsRecord
		url string
	}
	var jobs []*job
	for i := range recs {
		if recs[i].Status != 0 {
			continue
		}
		d, err := decodeDetail(recs[i].Body)
		if err != nil {
			t.Fatalf("/ids/%s: %v", recs[i].ID, err)
		}
		p := owners[recs[i].ID]
		if p == nil {
			continue
		}
		u := ""
		for _, s := range p.Checksum {
			switch s.Kind {
			case checksumURI:
				u = d.ChecksumURI
			case checksumSidecar:
				u = ""
				if d.DirectDownloadURI != "" {
					u = d.DirectDownloadURI + s.Suffix
				}
			}
			if u != "" {
				break
			}
		}
		if u != "" {
			jobs = append(jobs, &job{rec: &recs[i], url: u})
		}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	errs := make([]error, len(jobs))
	for i, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, j *job) {
			defer wg.Done()
			defer func() { <-sem }()
			status, body, oversized, err := httpGetCapped(j.url, checksumFileLimit)
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", j.url, err)
				return
			}
			switch {
			case oversized:
				j.rec.ChecksumFileStatus = -1
			case status != http.StatusOK && status != http.StatusPartialContent:
				j.rec.ChecksumFileStatus = status
			default:
				j.rec.ChecksumFileStatus = status // 200, 或服务器响应 Range 时的 206
				j.rec.ChecksumFile = string(body)
			}
		}(i, j)
	}
	wg.Wait()
	n := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("取校验和旁路文件: %v", err)
		}
		if s := jobs[i].rec.ChecksumFileStatus; s == http.StatusOK || s == http.StatusPartialContent {
			n++
		}
	}
	return n
}

// httpGetCapped 取回一个文本小文件, 最多读 limit 字节; 响应体超出上限时 oversized 为 true,
// body 为空。请求带 Range, 让支持范围请求的服务器只传前一段。
func httpGetCapped(u string, limit int) (status int, body []byte, oversized bool, err error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return 0, nil, false, err
	}
	req.Header.Set("User-Agent", app.UserAgent())
	req.Header.Set("Accept", "text/plain, */*")
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", limit))
	resp, err := app.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return resp.StatusCode, nil, false, nil
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return 0, nil, false, err
	}
	if len(body) > limit {
		return resp.StatusCode, nil, true, nil
	}
	return resp.StatusCode, body, false, nil
}

// fetchDetails 逐个取 /ids/{id}, 返回按传入顺序排列的记录。8 个并发 (foojay 没有已知的
// 限额)。网络错误让测试失败——夹具不写残缺数据; HTTP 非 200 是确定性的观测结果
// (实测 zulu 有列表里在、详情端点却不认识的 id, 返回 400 "Package id not found"),
// 连同状态码一起录下来, 供离线规则避开这类条目。
func fetchDetails(t *testing.T, ids []string) []idsRecord {
	t.Helper()
	type slot struct {
		rec idsRecord
		err error
	}
	results := make([]slot, len(ids))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, id := range ids {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, id string) {
			defer wg.Done()
			defer func() { <-sem }()
			status, body, err := httpGet(discoBase + "/ids/" + id)
			switch {
			case err != nil:
				results[i].err = err
			case status != http.StatusOK:
				results[i].rec = idsRecord{ID: id, Body: json.RawMessage(body), Status: status}
			default:
				results[i].rec = idsRecord{ID: id, Body: json.RawMessage(body)}
			}
		}(i, id)
	}
	wg.Wait()
	recs := make([]idsRecord, 0, len(ids))
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("/ids/%s: %v", ids[i], r.err)
		}
		if bytes.ContainsAny(r.rec.Body, "\r\n") {
			// NDJSON 要求单行; 原样压缩空白, 内容不变。
			var compact bytes.Buffer
			if err := json.Compact(&compact, r.rec.Body); err != nil {
				t.Fatalf("/ids/%s: %v", ids[i], err)
			}
			r.rec.Body = compact.Bytes()
		}
		recs = append(recs, r.rec)
	}
	return recs
}

// captureLists 录制列表夹具: 每个 GA 发行版每个架构一份全量列表, EA 发行版按探测到
// 的大版本各一份 (当前有包的大版本与下一个, 后者录下来是为了给探测逻辑做离线测试)。
func captureLists(t *testing.T) {
	want := parityDistroFilter(t)
	arches := parityArchFilter(t)
	mans := loadManifestMap(t)
	captured := map[string][]Package{} // 本次采到的 GA 列表, 供推导 EA 探测范围

	for _, arch := range arches {
		for _, p := range profiles {
			if want[p.Name] && p.ReleaseStatus == "ga" {
				if pkgs, ok := captureList(t, mans, p, arch, ""); ok {
					captured[gaFixture(p.Name, arch)] = pkgs
				}
			}
		}
	}

	// EA 的探测范围以 x64 的 temurin 列表为准: EA 大版本与架构无关, x64 的 GA 列表最全。
	// 本次没采到 (发行版子集不含 temurin) 就从已有夹具里取。
	var maxGA int
	for _, p := range profiles {
		if p.ReleaseStatus != "ea" || !want[p.Name] {
			continue
		}
		if maxGA == 0 {
			pkgs, ok := captured[gaFixture("temurin", "x64")]
			if !ok {
				pkgs = loadPackages(t, gaFixture("temurin", "x64"))
			}
			for _, pkg := range pkgs {
				if pkg.MajorVersion > maxGA {
					maxGA = pkg.MajorVersion
				}
			}
			if maxGA == 0 {
				t.Fatalf("%s 里没有条目, 无法推导 EA 探测范围", gaFixture("temurin", "x64"))
			}
		}
		for _, arch := range arches {
			for _, m := range eaProbeMajors(maxGA) {
				captureList(t, mans, p, arch, strconv.Itoa(m))
			}
		}
	}
	writeManifest(t, mans)
}

// captureList 录制一份列表: GET → 解码计数 → 写 gzip → 记 manifest。失败只记错误,
// 不中断其余发行版 (未完成的不会留下文件)。
func captureList(t *testing.T, mans map[string]manifestEntry, p *profile, arch, version string) ([]Package, bool) {
	t.Helper()
	u := p.listURL(arch, version)
	file := gaFixture(p.Name, arch)
	if version != "" {
		m, err := strconv.Atoi(version)
		if err != nil {
			t.Fatalf("EA 大版本 %q: %v", version, err)
		}
		file = eaFixture(p.Name, arch, m)
	}
	status, body, err := httpGet(u)
	if err != nil {
		t.Errorf("%s: GET 失败: %v", file, err)
		return nil, false
	}
	if status != http.StatusOK {
		t.Errorf("%s: HTTP %d: %s", file, status, bodySnippet(body))
		return nil, false
	}
	pkgs, err := decodePackages(body)
	if err != nil {
		t.Errorf("%s: %v", file, err)
		return nil, false
	}
	if err := os.MkdirAll(fixtureDir, 0o755); err != nil {
		t.Fatalf("创建 %s: %v", fixtureDir, err)
	}
	if err := writeGzip(filepath.Join(fixtureDir, file), body); err != nil {
		t.Errorf("写入 %s: %v", file, err)
		return nil, false
	}
	mans[file] = manifestEntry{
		File:       file,
		URL:        u,
		CapturedAt: time.Now().Format(time.RFC3339),
		Status:     status,
		Bytes:      len(body),
		SHA256:     sha256Hex(body),
		Count:      len(pkgs),
	}
	t.Logf("%s: %d 条, %d 字节", file, len(pkgs), len(body))
	return pkgs, true
}

// captureOracle 采集 legacy 标准答案的基础部分: 每个架构、每个发行版的 Available, 以及
// 它列出的每个大版本的 LatestPatch / ListVersions / Resolve(<纯大版本>)。
//
// 按 (架构, 发行版) 分文件, 成功一个写一个。GitHub 系三家 (semeru、dragonwell、kona)
// 排在 profiles 末尾且串行, 不给 GitHub 并发请求; 出现疑似瞬时失败 (限额、超时) 的
// 发行版本轮不落盘, 等额度重置后用 JVM_PARITY_DISTROS 补采, 避免拿残缺数据当标准答案。
// 回环 (需要规则层算出新列表多出的名字) 是后续的 roundtrip 阶段, 合并进同一份文件。
func captureOracle(t *testing.T) {
	want := parityDistroFilter(t)
	mirror := config.Load().Mirror // 与用户实际配置一致; 只读
	var unfinished []string
	for _, arch := range parityArchFilter(t) {
		provider.ConfigureAll(arch, mirror)
		for _, p := range profiles {
			if !want[p.Name] {
				continue
			}
			if err := captureOracleBase(t, p.Name, arch); err != nil {
				t.Errorf("%s/%s 未完成: %v", arch, p.Name, err)
				unfinished = append(unfinished, arch+"/"+p.Name)
			}
		}
	}
	if len(unfinished) > 0 {
		t.Fatalf("以下 (架构, 发行版) 未完成且没有落盘, 等额度重置后用 JVM_PARITY_DISTROS 补采: %s",
			strings.Join(unfinished, ", "))
	}
}

// captureOracleBase 采集并写入一个 (架构, 发行版) 的基础部分。
//
// 上游 (如 Azul 的接口) 挂在 CDN 后面, 各边缘节点缓存的新鲜度不同, legacy 的返回会随
// 命中的节点变化 (实测 zulu 的 LatestPatch 两次采集相差一个版本)。所以每次采集都与上一次
// 落盘的基础部分逐项比对, 结果记进 Stable: 标准答案要连续两次采集一致才算数。基础部分
// 变了, 上次的回环结果随之作废; 没变则原样带走。
func captureOracleBase(t *testing.T, distro, arch string) error {
	of, transient, err := queryOracleBase(distro, arch)
	if err != nil {
		return err
	}
	if len(transient) > 0 {
		return fmt.Errorf("疑似瞬时失败: %s", strings.Join(transient, "; "))
	}

	target := oraclePath(arch, distro)
	prev, err := readOracleFile(target)
	if err != nil {
		return err
	}
	if prev != nil {
		ds := diffOracleBase(prev, of)
		of.Stable = len(ds) == 0
		if of.Stable {
			of.Roundtrip, of.RoundtripAt = prev.Roundtrip, prev.RoundtripAt
			t.Logf("%s/%s: 与上次采集 (%s) 一致", arch, distro, prev.CapturedAt)
		} else {
			t.Logf("%s/%s: 与上次采集 (%s) 不一致, 共 %d 处; 上次的 %d 条回环作废:",
				arch, distro, prev.CapturedAt, len(ds), len(prev.Roundtrip))
			for _, d := range ds {
				t.Logf("    %s", d)
			}
		}
	}
	if err := writeOracle(of); err != nil {
		return err
	}
	n := 0
	for _, om := range of.Majors {
		n += len(om.Versions)
	}
	t.Logf("%s/%s: %d 个大版本, %d 条版本名, stable=%v, 已写入 %s",
		arch, distro, len(of.Majors), n, of.Stable, target)
	return nil
}

// queryOracleBase 对一个 (架构, 发行版) 跑一遍基础查询, 返回结果与疑似瞬时失败的列表。
func queryOracleBase(distro, arch string) (*oracleFile, []string, error) {
	p, err := provider.Get(distro)
	if err != nil {
		return nil, nil, err
	}
	of := &oracleFile{
		Arch:       arch,
		Distro:     distro,
		CapturedAt: time.Now().Format(time.RFC3339),
		Releases:   []oracleRelease{},
		Majors:     map[string]*oracleMajor{},
		Roundtrip:  map[string]oracleResolve{},
	}
	var transient []string
	noteErr := func(what string, err error) string {
		if err == nil {
			return ""
		}
		if isTransientError(err.Error()) {
			transient = append(transient, what+": "+err.Error())
		}
		return err.Error()
	}

	rels, err := p.Available()
	if err != nil {
		of.ReleasesErr = noteErr("Available", err)
	}
	for _, r := range rels {
		of.Releases = append(of.Releases, oracleRelease{Major: r.Major, LTS: r.LTS})
	}
	for _, r := range of.Releases {
		om := &oracleMajor{Versions: []oracleAsset{}}
		key := strconv.Itoa(r.Major)
		if a, err := p.LatestPatch(r.Major); err != nil {
			om.PatchErr = noteErr("LatestPatch("+key+")", err)
		} else if a != nil {
			om.PatchName = a.ReleaseName
		}
		if a, err := p.Resolve(app.VersionSpec{Distro: distro, Version: key}); err != nil {
			om.LatestErr = noteErr("Resolve("+key+")", err)
		} else if a != nil {
			om.Latest = oracleAssetOf(a)
		}
		if list, err := p.ListVersions(r.Major); err != nil {
			om.VersionsErr = noteErr("ListVersions("+key+")", err)
		} else {
			for _, a := range list {
				om.Versions = append(om.Versions, oracleAssetOf(a))
			}
		}
		of.Majors[key] = om
	}
	return of, transient, nil
}

// readOracleFile 读取一份标准答案; 文件不存在时返回 (nil, nil)。
func readOracleFile(path string) (*oracleFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var of oracleFile
	if err := json.Unmarshal(raw, &of); err != nil {
		return nil, fmt.Errorf("解析 %s: %w", path, err)
	}
	return &of, nil
}

// diffOracleBase 逐项比较两次基础采集, 返回每处差异的描述 (空表示一致)。
func diffOracleBase(a, b *oracleFile) []string {
	var ds []string
	if a.ReleasesErr != b.ReleasesErr {
		ds = append(ds, fmt.Sprintf("releases_err: %q → %q", a.ReleasesErr, b.ReleasesErr))
	}
	if rs := releasesString(a.Releases); rs != releasesString(b.Releases) {
		ds = append(ds, fmt.Sprintf("releases: %s → %s", rs, releasesString(b.Releases)))
	}
	keys := map[string]bool{}
	for k := range a.Majors {
		keys[k] = true
	}
	for k := range b.Majors {
		keys[k] = true
	}
	ordered := make([]string, 0, len(keys))
	for k := range keys {
		ordered = append(ordered, k)
	}
	sort.Slice(ordered, func(i, j int) bool {
		xi, _ := strconv.Atoi(ordered[i])
		xj, _ := strconv.Atoi(ordered[j])
		return xi < xj
	})
	for _, k := range ordered {
		am, bm := a.Majors[k], b.Majors[k]
		switch {
		case am == nil:
			ds = append(ds, fmt.Sprintf("majors[%s]: 新增", k))
			continue
		case bm == nil:
			ds = append(ds, fmt.Sprintf("majors[%s]: 消失", k))
			continue
		}
		if am.PatchName != bm.PatchName {
			ds = append(ds, fmt.Sprintf("majors[%s].patch_name: %q → %q", k, am.PatchName, bm.PatchName))
		}
		if am.PatchErr != bm.PatchErr {
			ds = append(ds, fmt.Sprintf("majors[%s].patch_err: %q → %q", k, am.PatchErr, bm.PatchErr))
		}
		if am.Latest != bm.Latest {
			ds = append(ds, fmt.Sprintf("majors[%s].latest: %q (%s) → %q (%s)",
				k, am.Latest.Name, am.Latest.File, bm.Latest.Name, bm.Latest.File))
		}
		if am.LatestErr != bm.LatestErr {
			ds = append(ds, fmt.Sprintf("majors[%s].latest_err: %q → %q", k, am.LatestErr, bm.LatestErr))
		}
		// 空列表不区分 nil 与 [] (旧文件里记的可能是 null)。
		if len(am.Versions) != len(bm.Versions) || !reflect.DeepEqual(am.Versions, bm.Versions) {
			ds = append(ds, fmt.Sprintf("majors[%s].versions: %d 条 → %d 条", k, len(am.Versions), len(bm.Versions)))
		}
		if am.VersionsErr != bm.VersionsErr {
			ds = append(ds, fmt.Sprintf("majors[%s].versions_err: %q → %q", k, am.VersionsErr, bm.VersionsErr))
		}
	}
	return ds
}

// releasesString 把大版本列表压成一行, 供差异日志使用 (LTS 带 *号)。
func releasesString(rs []oracleRelease) string {
	parts := make([]string, 0, len(rs))
	for _, r := range rs {
		s := strconv.Itoa(r.Major)
		if r.LTS {
			s += "*"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, ",")
}

// oracleAssetOf 把 app.Asset 投影成标准答案里的形态。File 取直链的文件名。
func oracleAssetOf(a *app.Asset) oracleAsset {
	file := ""
	if a.ZipURL != "" {
		file = path.Base(a.ZipURL)
	}
	return oracleAsset{
		Name:      a.ReleaseName,
		Semver:    a.Semver,
		File:      file,
		URL:       a.ZipURL,
		MirrorURL: a.MirrorURL,
		Checksum:  a.Checksum,
		Algo:      a.ChecksumAlgo,
	}
}

// writeOracle 写入一份标准答案 (键排序、两空格缩进)。
func writeOracle(of *oracleFile) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(of); err != nil {
		return fmt.Errorf("编码标准答案: %w", err)
	}
	target := oraclePath(of.Arch, of.Distro)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return os.WriteFile(target, buf.Bytes(), 0o644)
}

// semeruRoundtrip 是 semeru 里值得花 GitHub API 额度做回环的名字: 过渡期的六个 (名字查封闭
// 对照表 semeruTransitional, 用 legacy 的精确解析结果做证据)。semeru 的精确 Resolve 没有缓存,
// 每个名字一次 API 调用, 所以不做全量。
var semeruRoundtrip = map[string]bool{
	"8u482-b08.1_openj9-0.57.0": true,
	"11.0.30+7.1_openj9-0.57.0": true,
	"17.0.18+8.1_openj9-0.57.0": true,
	"21.0.10+7.1_openj9-0.57.0": true,
	"25.0.2+10.1_openj9-0.57.0": true,
	"26+35_openj9-0.58.0":       true,
}

// captureRoundtrip 做 legacy 回环: 把新列表里的名字交给 legacy 的 Resolve, 记录它返回的
// 文件与校验和。这是对拍 P6 的依据, 也是"同名多包 legacy 选哪个"的定型证据。
//
// 回环范围按成本定 (见 roundtripNames): 版本名按列表字段改写过的发行版 (dragonwell、kona) 不再
// 回环, 只保留已有的记录; semeru 只做 semeruRoundtrip 里的几个; 其余发行版做新列表里 legacy
// 没列出的名字 (legacy 列出的名字由基础部分的 versions 对照)。
// 结果合并进已有的标准答案; 基础部分尚未稳定 (Stable 为 false) 的发行版不做回环。
// 已有记录的名字跳过, 所以中断后可以直接重跑补齐。
func captureRoundtrip(t *testing.T) {
	want := parityDistroFilter(t)
	mirror := config.Load().Mirror
	var unfinished []string
	for _, arch := range parityArchFilter(t) {
		provider.ConfigureAll(arch, mirror)
		for _, p := range profiles {
			if !want[p.Name] {
				continue
			}
			key := arch + "/" + p.Name
			target := oraclePath(arch, p.Name)
			of, err := readOracleFile(target)
			if err != nil {
				t.Errorf("%s: %v", key, err)
				unfinished = append(unfinished, key)
				continue
			}
			if of == nil {
				t.Errorf("%s: 没有标准答案, 先跑 oracle 阶段", key)
				unfinished = append(unfinished, key)
				continue
			}
			if !of.Stable {
				t.Errorf("%s: 基础部分尚未稳定 (连续两次采集不一致), 不做回环; 重跑 oracle 阶段", key)
				unfinished = append(unfinished, key)
				continue
			}
			wanted, names, err := roundtripNames(t, p, arch, of)
			if err != nil {
				t.Errorf("%s: %v", key, err)
				unfinished = append(unfinished, key)
				continue
			}
			legacy, err := provider.Get(p.Name)
			if err != nil {
				t.Errorf("%s: %v", key, err)
				continue
			}
			var quotaHit []string
			persistent := 0
			done := 0
			for _, name := range names {
				a, err := resolveWithRetry(legacy, app.VersionSpec{Distro: p.Name, Version: name})
				rec := oracleResolve{}
				if err != nil {
					rec.Err = err.Error()
					if isQuotaError(rec.Err) {
						quotaHit = append(quotaHit, name+": "+rec.Err)
					} else if isTransientError(rec.Err) {
						persistent++ // 重试三次仍然超时: 确定性失败, 原样记录
					}
				} else if a != nil {
					asset := oracleAssetOf(a)
					rec.Asset = &asset
				}
				of.Roundtrip[name] = rec
				done++
			}
			if len(quotaHit) > 0 {
				t.Errorf("%s 未完成 (GitHub 限额, 本轮回环不落盘): %s", key, strings.Join(quotaHit, "; "))
				unfinished = append(unfinished, key)
				continue
			}
			// 规则层改名后, 旧名字的回环记录不再对应新结果里的任何条目, 清掉。
			pruned := 0
			for name := range of.Roundtrip {
				if !wanted[name] {
					delete(of.Roundtrip, name)
					pruned++
				}
			}
			of.RoundtripAt = time.Now().Format(time.RFC3339)
			if err := writeOracle(of); err != nil {
				t.Errorf("%s: %v", key, err)
				unfinished = append(unfinished, key)
				continue
			}
			ok := 0
			for _, rec := range of.Roundtrip {
				if rec.Err == "" {
					ok++
				}
			}
			t.Logf("%s: 本次回环 %d 个名字, 清掉 %d 个旧名字, 累计 %d 个 (legacy 解析成功 %d 个)", key, done, pruned, len(of.Roundtrip), ok)
		}
	}
	if len(unfinished) > 0 {
		t.Fatalf("以下 (架构, 发行版) 的回环未完成: %s", strings.Join(unfinished, ", "))
	}
}

// roundtripNames 选出需要回环的名字: 返回全部应当有回环记录的名字 (wanted) 与其中还没有记录的
// (names, 按大版本、版本降序)。范围是 legacy 的版本列表没有列出的名字。
func roundtripNames(t *testing.T, p *profile, arch string, of *oracleFile) (map[string]bool, []string, error) {
	var pkgs []Package
	for _, file := range listFixturesOf(t, p, arch) {
		pkgs = append(pkgs, loadPackages(t, file)...)
	}
	entries, err := indexEntries(p, pkgs, loadIDs(t, arch))
	if err != nil {
		return nil, nil, err
	}
	legacyListed := map[string]bool{}
	multiFile := map[string]bool{} // legacy 的列表里同一个名字挂了多个文件 (zulu 的重建包): 要知道 legacy 精确解析时选哪个
	filesOf := map[string]map[string]bool{}
	for _, om := range of.Majors {
		if om.Latest.Name != "" {
			legacyListed[om.Latest.Name] = true
		}
		for _, v := range om.Versions {
			legacyListed[v.Name] = true
			if v.File != "" {
				if filesOf[v.Name] == nil {
					filesOf[v.Name] = map[string]bool{}
				}
				filesOf[v.Name][v.File] = true
				multiFile[v.Name] = len(filesOf[v.Name]) > 1
			}
		}
	}
	wanted := map[string]bool{}
	var names []string
	for _, rel := range majors(entries) {
		for _, e := range versions(entries, rel.Major) {
			roundtrip := false
			switch {
			case renamedDistros[p.Name]:
				// 版本名已按列表字段改写 (见 renamedDistros), legacy 解析不了新名字, 不补采。
			case p.Name == "semeru":
				roundtrip = semeruRoundtrip[e.Name] // 精确 Resolve 没有缓存, 只做值得花额度的几个
			default:
				roundtrip = !legacyListed[e.Name] || multiFile[e.Name]
			}
			if roundtrip {
				wanted[e.Name] = true
				if _, done := of.Roundtrip[e.Name]; !done {
					names = append(names, e.Name)
				}
			}
		}
	}
	if renamedDistros[p.Name] {
		// 这些发行版已有的回环记录 (legacy 名字 → 文件) 是对拍里把 legacy 的旧名字与新名字
		// 对回去的唯一依据 (它们的版本列表只有名字、没有文件), 一律保留, 不随新名字集合清理。
		for name := range of.Roundtrip {
			if legacyListed[name] {
				wanted[name] = true
			}
		}
	}
	return wanted, names, nil
}

// resolveWithRetry 调 legacy 的 Resolve。错误像网络瞬时失败 (超时、断开) 时最多再试两次;
// 三次都失败就按确定性失败原样返回——那本身就是 legacy 的行为 (实测 kona@17.0.4: 上游把
// 整个 zip 挂成了 .md5 旁路, legacy 读到 60 秒超时)。限额类错误不重试, 交给调用方处理。
func resolveWithRetry(p provider.Provider, spec app.VersionSpec) (*app.Asset, error) {
	const attempts = 3
	for i := 1; ; i++ {
		a, err := p.Resolve(spec)
		if err == nil || i >= attempts || !isTransientError(err.Error()) {
			return a, err
		}
		time.Sleep(3 * time.Second)
	}
}

// isQuotaError 判断一条 legacy 错误是否是 GitHub 未认证限额。限额说明这一轮的采集条件
// 不成立, 该发行版本轮绝不落盘。
func isQuotaError(msg string) bool {
	lower := strings.ToLower(msg)
	for _, pat := range []string{"api 返回 403", "api 返回 429", "rate limit", "abuse detection"} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

// isTransientError 判断一条 legacy 错误是否像"采集条件不成立"的失败: GitHub 限额, 或网络
// 超时与断开。其余错误 (某个大版本没有包的 404、无包发行版的守卫报错、版本不存在、
// 旁路文件本身有问题) 是 legacy 的真实行为, 原样记录进标准答案。
func isTransientError(msg string) bool {
	if msg == "" {
		return false
	}
	if isQuotaError(msg) {
		return true
	}
	lower := strings.ToLower(msg)
	for _, pat := range []string{
		"超时", "timeout", "deadline exceeded", "unexpected eof", "connection reset",
		"no such host", "dial tcp", "tls handshake",
	} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}
