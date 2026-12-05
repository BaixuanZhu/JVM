package foojay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"jvm/internal/checksum"
)

// 测试用的假网络。适配器横跨 Disco API (列表、详情) 与各厂商的校验和旁路两类主机, 真实主机一个都
// 不能碰 (硬约束: 默认测试不联网), 所以请求在这里按地址分发:
//   - Disco API (/disco/v3.0/packages 与 /disco/v3.0/ids/{id}): 回放 testdata/disco 的夹具;
//   - 厂商的校验和旁路地址: 回夹具里录下的 checksum_file 原文与状态;
//   - 其余地址记为"未路由"并回 404, 用例结束时核对, 发了预期之外的请求会被发现。
//
// 它是 http.Handler: 客户端表测把它挂在 httptest 服务器上 (走真实 HTTP); 适配器表测经
// handlerTransport 把它直接挂到 http.Client 上 (厂商主机不必各起一个服务器)。两条路都经过
// 同一个 handle, 所以行为一致。fault 非 nil 时每个请求先交给它, 用来注入 503、400、断网这类故障。

// roundTripFunc 让匿名函数当 http.RoundTripper 用。
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// handlerTransport 把假网络当 http.RoundTripper 用: 请求不出进程, 故障里的传输错误原样交给客户端
// (http.Client 会包上请求地址)。
type handlerTransport struct{ net *fakeNet }

func (rt handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return rt.net.handle(req)
}

// fault 是注入的故障: 返回给客户端的应答、传输错误, 或 (nil, nil) 表示这个请求不注入。
type fault func(*http.Request) (*http.Response, error)

// respond 造一个回固定状态码与正文的故障。
func respond(status int, body string) fault {
	return func(*http.Request) (*http.Response, error) {
		return textResponse(status, body), nil
	}
}

// drop 模拟传输失败 (断网)。
func drop(*http.Request) (*http.Response, error) {
	return nil, errors.New("connection refused")
}

// only 让故障只对地址含 part 的请求生效。
func only(part string, f fault) fault {
	return func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.String(), part) {
			return nil, nil
		}
		return f(r)
	}
}

// textResponse 造一个 text/plain 应答。
func textResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"text/plain"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// sidecarAnswer 是一个校验和旁路地址在夹具里录下的应答。
type sidecarAnswer struct {
	status    int    // HTTP 状态码
	body      string // 录下的原文
	oversized bool   // 夹具记的是"超过读取上限" (kona 的 17.0.4 把 JDK zip 传成了 .md5): 回一个超限的正文
}

type fakeNet struct {
	lists    map[string][]byte        // "路径?查询串" → 列表夹具的响应体
	ids      map[string]idsRecord     // id → /ids 夹具的记录 (两个架构合并)
	extraIDs map[string]string        // id → 用例补的 /ids 响应体 (夹具只给一部分包录了详情)
	sidecars map[string]sidecarAnswer // 旁路地址 → 录下的原文与状态
	fault    fault

	mu       sync.Mutex
	log      []string    // 每个请求一行 "方法 主机 路径?查询串"
	unrouted []string    // 没有路由可匹配的请求
	headers  http.Header // 第一个请求的头
}

// newFakeNet 按夹具建好全部路由。旁路地址与采集时同一个算法: 按这个包所属 profile 的来源链,
// 取第一个取得到地址的旁路来源 (checksum_uri, 或直链加后缀), 见 capture_test.go 的 fetchChecksumFiles。
func newFakeNet(t *testing.T) *fakeNet {
	t.Helper()
	net := &fakeNet{
		lists:    map[string][]byte{},
		ids:      map[string]idsRecord{},
		extraIDs: map[string]string{},
		sidecars: map[string]sidecarAnswer{},
	}
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.File, ".jsonl.gz") {
			arch := strings.TrimSuffix(strings.TrimPrefix(e.File, "ids-"), ".jsonl.gz")
			for _, rec := range readIDRecords(t, arch) {
				if _, dup := net.ids[rec.ID]; dup {
					t.Fatalf("id %s 在两个架构的 /ids 夹具里都有", rec.ID)
				}
				net.ids[rec.ID] = rec
			}
			continue
		}
		u, err := url.Parse(e.URL)
		if err != nil {
			t.Fatalf("manifest 里 %s 的地址 %q: %v", e.File, e.URL, err)
		}
		net.lists[u.RequestURI()] = loadFixture(t, e.File)
	}

	// id → 所属的 profile, 取旁路时据此知道该用哪条来源链。
	owners := map[string]*profile{}
	for _, p := range profiles {
		for _, arch := range parityArches {
			for _, file := range listFixturesOf(t, p, arch) {
				for _, pkg := range loadPackages(t, file) {
					owners[pkg.ID] = p
				}
			}
		}
	}
	for id, rec := range net.ids {
		if rec.Status != 0 || rec.ChecksumFileStatus == 0 {
			continue
		}
		d, err := decodeDetail(rec.Body)
		if err != nil {
			t.Fatalf("/ids/%s: %v", id, err)
		}
		p := owners[id]
		if p == nil {
			t.Fatalf("/ids 夹具里的 %s 不在任何列表夹具里, 没法判断它属于哪个发行版", id)
		}
		u := sidecarAddress(p, d)
		if u == "" {
			t.Fatalf("夹具给 %s 录了旁路文件, 按 %s 的来源链却算不出地址", id, p.Name)
		}
		switch s := rec.ChecksumFileStatus; {
		case s == -1:
			net.sidecars[u] = sidecarAnswer{status: http.StatusOK, oversized: true}
		case s == http.StatusOK || s == http.StatusPartialContent:
			net.sidecars[u] = sidecarAnswer{status: http.StatusOK, body: rec.ChecksumFile}
		default:
			net.sidecars[u] = sidecarAnswer{status: s}
		}
	}
	return net
}

// sidecarAddress 返回详情按 profile 来源链第一个取得到地址的旁路来源的地址, 没有返回空串。
func sidecarAddress(p *profile, d Detail) string {
	for _, s := range p.Checksum {
		var u string
		switch s.Kind {
		case checksumURI:
			u = d.ChecksumURI
		case checksumSidecar:
			if d.DirectDownloadURI != "" {
				u = d.DirectDownloadURI + s.Suffix
			}
		}
		if u != "" {
			return u
		}
	}
	return ""
}

// readIDRecords 读取某架构 /ids 夹具的原始记录 (含失败 id 的错误响应与旁路原文)。
func readIDRecords(t *testing.T, arch string) []idsRecord {
	t.Helper()
	var recs []idsRecord
	sc := bufio.NewScanner(bytes.NewReader(loadFixture(t, idsFixture(arch))))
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
		recs = append(recs, rec)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("读取 ids 夹具 %s: %v", idsFixture(arch), err)
	}
	return recs
}

// handle 是分发主体: 记下请求, 注入的故障优先, 然后按地址回放夹具。
func (n *fakeNet) handle(r *http.Request) (*http.Response, error) {
	n.mu.Lock()
	n.log = append(n.log, r.Method+" "+r.Host+" "+r.URL.RequestURI())
	if n.headers == nil {
		n.headers = r.Header.Clone()
	}
	fault := n.fault
	n.mu.Unlock()

	if fault != nil {
		if resp, err := fault(r); resp != nil || err != nil {
			return resp, err
		}
	}
	_, id, isID := strings.Cut(r.URL.Path, "/disco/v3.0/ids/")
	switch {
	case isID:
		if rec, ok := n.ids[id]; ok {
			// 夹具里的记录带着采集时的 HTTP 状态 (200 不写), 原样回放。
			return textResponse(statusOrOK(rec.Status), string(rec.Body)), nil
		}
		if body, ok := n.extraIDs[id]; ok {
			return textResponse(http.StatusOK, body), nil
		}
		// 其余 id: foojay 对不认识的包 id 回 400 (M0 观察到过: 列表里有, 详情端点却不认识)。
		return textResponse(http.StatusBadRequest, `{"result":[],"message":"Package id not found"}`), nil
	case r.URL.Path == "/disco/v3.0/packages":
		body, ok := n.lists[r.URL.RequestURI()]
		if !ok {
			// 夹具之外的列表请求 (探测到没有包的大版本是正常的): 照 foojay 对"没有包"的应答回空结果,
			// 同时记为未路由——用例结束时核对, 发了预期之外的列表地址会被发现。
			n.recordUnrouted(r)
			return textResponse(http.StatusOK, `{"result":[],"message":"No package(s) found"}`), nil
		}
		return textResponse(http.StatusOK, string(body)), nil
	default:
		a, ok := n.sidecars[r.URL.String()]
		if !ok {
			n.recordUnrouted(r)
			return textResponse(http.StatusNotFound, "not found"), nil
		}
		if a.oversized {
			// 录的是"超过读取上限": 回一个比 internal/checksum 的上限还大的正文。
			return textResponse(a.status, strings.Repeat("PK", checksum.MaxSidecarBytes)), nil
		}
		return textResponse(a.status, a.body), nil
	}
}

// statusOrOK 把"没记状态码" (0) 当作 200。
func statusOrOK(status int) int {
	if status == 0 {
		return http.StatusOK
	}
	return status
}

func (n *fakeNet) recordUnrouted(r *http.Request) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.unrouted = append(n.unrouted, r.Method+" "+r.URL.String())
}

// ServeHTTP 实现 http.Handler。传输失败 (故障返回 error) 直接掐断连接, 客户端看到 EOF。
func (n *fakeNet) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	resp, err := n.handle(r)
	if err != nil {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, herr := hj.Hijack(); herr == nil {
				_ = conn.Close()
				return
			}
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		w.Header()[k] = vs
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// client 返回挂在本假网络上的 HTTP 客户端: 请求不出进程。
func (n *fakeNet) client() *http.Client { return &http.Client{Transport: handlerTransport{net: n}} }

// setFault 换掉注入的故障 (nil 表示不注入)。
func (n *fakeNet) setFault(f fault) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fault = f
}

// addDetail 给一个夹具里没录详情的包补上 /ids 的应答 (夹具只给一部分发行版录了全量详情)。
func (n *fakeNet) addDetail(id string, d Detail) {
	body, _ := json.Marshal(discoResponse{Result: mustJSON([]Detail{d})})
	n.extraIDs[id] = string(body)
}

// addSidecar 给一个夹具里没有的校验和旁路地址补上应答 (用例自己造的包用)。
func (n *fakeNet) addSidecar(u string, body string) {
	n.sidecars[u] = sidecarAnswer{status: http.StatusOK, body: body}
}

// mustJSON 编码 v; 测试辅助, 失败时得到 nil (json.Marshal 对这里用到的类型不会失败)。
func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// requests 返回到目前为止收到的请求, 每个一行 "方法 主机 路径?查询串"。
func (n *fakeNet) requests() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.log...)
}

// countOf 返回地址包含 substr 的请求数。
func (n *fakeNet) countOf(substr string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	count := 0
	for _, line := range n.log {
		if strings.Contains(line, substr) {
			count++
		}
	}
	return count
}

// firstHeader 返回第一个请求的某个头, 没有收到请求或没有这个头时为空。
func (n *fakeNet) firstHeader(name string) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.headers.Get(name)
}

// assertRouted 断言没有发出夹具之外地址的请求: 每个请求都被路由到了, 否则说明实现请求了
// 预期之外的地址 (或地址拼错了)。
func (n *fakeNet) assertRouted(t *testing.T) {
	t.Helper()
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.unrouted) != 0 {
		t.Errorf("有 %d 个请求在夹具里找不到路由: %s", len(n.unrouted), strings.Join(n.unrouted, " | "))
	}
}
