package foojay

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// 客户端的表测: httptest 服务器回放 testdata/disco 的夹具 (见 fakenet_test.go 的 fakeNet),
// 全程离线。

// discoPath 是 Disco API 根地址的路径部分: httptest 服务器的地址拼上它就是 Client.Base。
const discoPath = "/disco/v3.0"

// manifestOf 返回 manifest 里某夹具文件的那一项。
func manifestOf(t *testing.T, file string) manifestEntry {
	t.Helper()
	entries, err := readManifest()
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, e := range entries {
		if e.File == file {
			return e
		}
	}
	t.Fatalf("夹具 %s 不在 %s 里", file, manifestFile)
	return manifestEntry{}
}

// eaVersionOf 返回 EA 列表夹具对应的大版本参数, 不是 EA 夹具时为空串。
func eaVersionOf(file string) string {
	if _, v, ok := strings.Cut(file, "-ea-v"); ok {
		return strings.TrimSuffix(v, ".json.gz")
	}
	return ""
}

// TestClientListFixtures 回放全部列表夹具 (20 个 (架构, 发行版) 组合, EA 每个探测过的大版本
// 一份): 请求地址与 manifest 记录的来源地址逐字相等 (路径加查询串, EA 带 version), 解码条数
// 等于 manifest 的 count, 空结果是非 nil 的空切片。
func TestClientListFixtures(t *testing.T) {
	net := newFakeNet(t)
	srv := httptest.NewServer(net)
	t.Cleanup(srv.Close)
	// 根地址是 Disco API 的根 (含 /disco/v3.0), 这里换成假服务器的; 带尾部斜杠也要拼出干净的地址。
	c := &Client{Base: srv.URL + discoPath + "/", HTTP: srv.Client()}
	host := strings.TrimPrefix(srv.URL, "http://")

	seen := 0
	for _, p := range profiles {
		for _, arch := range parityArches {
			for _, file := range listFixturesOf(t, p, arch) {
				e := manifestOf(t, file)
				u, err := url.Parse(e.URL)
				if err != nil {
					t.Fatalf("manifest 里 %s 的地址 %q: %v", file, e.URL, err)
				}
				version := eaVersionOf(file)
				before := len(net.requests())
				pkgs, err := c.List(p, arch, version)
				if err != nil {
					t.Errorf("%s: List(%s, %q): %v", file, arch, version, err)
					continue
				}
				// 期望值取 manifest 记录的来源地址 (路径加查询串), 不经 packagesURL 再算一遍。
				want := "GET " + host + " " + u.RequestURI()
				if got := net.requests(); len(got) != before+1 {
					t.Errorf("%s: List 应恰好发 1 个请求, 实际 %d 个: %v", file, len(got)-before, got[before:])
				} else if got[before] != want {
					t.Errorf("%s: 请求 = %q, want %q", file, got[before], want)
				}
				if len(pkgs) != e.Count {
					t.Errorf("%s: 解码出 %d 条, manifest 记录 %d 条", file, len(pkgs), e.Count)
				}
				if e.Count == 0 && pkgs == nil {
					t.Errorf("%s: 空结果应返回非 nil 的空切片", file)
				}
				seen++
			}
		}
	}
	if seen != 22 {
		t.Errorf("回放了 %d 份列表夹具, want 22", seen)
	}
	if got := net.countOf("/disco/v3.0/packages"); got != seen {
		t.Errorf("列表请求共 %d 次, want %d", got, seen)
	}
	// 请求头与 app.HTTPGetJSON 同款。
	if ua := net.firstHeader("User-Agent"); !strings.HasPrefix(ua, "jvm/") {
		t.Errorf("User-Agent = %q, 应以 jvm/ 开头", ua)
	}
	if accept := net.firstHeader("Accept"); accept != "application/json" {
		t.Errorf("Accept = %q, want application/json", accept)
	}
	net.assertRouted(t)
}

// TestClientByID 对两个架构夹具里的真实 id 取详情: 解码结果等于夹具记录的 body。
func TestClientByID(t *testing.T) {
	net := newFakeNet(t)
	srv := httptest.NewServer(net)
	t.Cleanup(srv.Close)
	c := &Client{Base: srv.URL + discoPath, HTTP: srv.Client()}

	for _, arch := range parityArches {
		for i, rec := range readIDRecords(t, arch) {
			if i >= 5 {
				break
			}
			d, err := c.ByID(rec.ID)
			if err != nil {
				t.Errorf("%s: ByID(%s): %v", arch, rec.ID, err)
				continue
			}
			want, err := decodeDetail(rec.Body)
			if err != nil {
				t.Fatalf("%s: %v", arch, err)
			}
			if d != want {
				t.Errorf("%s: ByID(%s) = %+v, want %+v", arch, rec.ID, d, want)
			}
		}
	}
	// 根地址: 未设置时是正式根地址, 带尾部斜杠时去掉。
	if got := (&Client{}).base(); got != discoBase {
		t.Errorf("零值客户端的根地址 = %q, want %q", got, discoBase)
	}
	if got := (&Client{Base: "http://x/"}).base(); got != "http://x" {
		t.Errorf("根地址尾部的斜杠应去掉, got %q", got)
	}
}

// TestClientErrors 覆盖失败路径与各自的文案: 非 200 (404 / 500) 是「foojay 返回 <状态码> (<地址>)」,
// 传输失败是「查询 foojay 失败 (<地址>): <底层错误>」, 正文不是预期结构时带上地址, /ids 的 400 点名
// 包 id。
func TestClientErrors(t *testing.T) {
	net := newFakeNet(t)
	srv := httptest.NewServer(net)
	t.Cleanup(srv.Close)
	root := srv.URL + discoPath
	c := &Client{Base: root, HTTP: srv.Client()}
	p := profileOf("temurin")
	listURL := packagesURL(root, p, "x64", "")
	id := "0123456789abcdef0123456789abcdef"
	idURL := root + "/ids/" + id

	cases := []struct {
		name  string
		fault fault
		call  func() error
		want  []string // 都应出现在错误里
	}{
		{"列表 404", respond(http.StatusNotFound, `{"result":[],"message":"No package(s) found"}`),
			func() error { _, err := c.List(p, "x64", ""); return err },
			[]string{"foojay 返回 404 (" + listURL + ")"}},
		{"列表 500", respond(http.StatusInternalServerError, ""),
			func() error { _, err := c.List(p, "x64", ""); return err },
			[]string{"foojay 返回 500 (" + listURL + ")"}},
		{"列表是畸形 JSON", respond(http.StatusOK, "<html>502 Bad Gateway</html>"),
			func() error { _, err := c.List(p, "x64", ""); return err },
			[]string{"解析 foojay 响应失败 (" + listURL + ")", "解析 packages 响应"}},
		{"/ids 400", respond(http.StatusBadRequest, `{"result":[],"message":"Package id not found"}`),
			func() error { _, err := c.ByID(id); return err },
			[]string{"foojay 不认识包 id " + id, "foojay 返回 400 (" + idURL + ")"}},
		{"/ids 500", respond(http.StatusInternalServerError, ""),
			func() error { _, err := c.ByID(id); return err },
			[]string{"foojay 返回 500 (" + idURL + ")"}},
		{"/ids 的 result 为空", respond(http.StatusOK, `{"result":[],"message":"No package(s) found"}`),
			func() error { _, err := c.ByID(id); return err },
			[]string{"解析 foojay 响应失败 (" + idURL + ")", "result 应恰好 1 个元素, 实际 0"}},
		{"/ids 的 result 有两个元素", respond(http.StatusOK, `{"result":[{"filename":"a.zip"},{"filename":"b.zip"}],"message":""}`),
			func() error { _, err := c.ByID(id); return err },
			[]string{"解析 foojay 响应失败 (" + idURL + ")", "result 应恰好 1 个元素, 实际 2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			net.setFault(tc.fault)
			t.Cleanup(func() { net.setFault(nil) })
			err := tc.call()
			if err == nil {
				t.Fatalf("应报错")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("错误应含 %q, 实际: %v", want, err)
				}
			}
		})
	}
	net.assertRouted(t)

	// 传输失败 (断网、DNS 解析失败、超时): 底层错误原样带出。两种来法: 传输层直接报错, 与服务器
	// 中途掐断连接 (真实 HTTP 下的 EOF)。
	dead := &Client{Base: root, HTTP: &http.Client{Transport: roundTripFunc(drop)}}
	if _, err := dead.List(p, "x64", ""); err == nil || !strings.Contains(err.Error(), "查询 foojay 失败 ("+listURL+"): ") || !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("列表传输失败应带地址与底层错误, 实际: %v", err)
	}
	if _, err := dead.ByID(id); err == nil || !strings.Contains(err.Error(), "查询 foojay 失败 ("+idURL+"): ") {
		t.Errorf("/ids 传输失败应带地址, 实际: %v", err)
	}
	net.setFault(only("/packages?", drop))
	if _, err := c.List(p, "x64", ""); err == nil || !strings.HasPrefix(err.Error(), "查询 foojay 失败 ("+listURL+"): ") {
		t.Errorf("服务器掐断连接时应报传输失败并带地址, 实际: %v", err)
	}
	net.setFault(nil)

	// 夹具里没有的 id (假网络照 foojay 的做法回 400): 详情取不到, 错误点名 id。
	unknown := "ffffffffffffffffffffffffffffffff"
	if _, err := c.ByID(unknown); err == nil || !strings.HasPrefix(err.Error(), "foojay 不认识包 id "+unknown+": ") {
		t.Errorf("未知 id 应点名包 id, 实际: %v", err)
	}
	// 只回 200: 204 (没有正文) 同样算失败, 不会被当成空结果。
	net.setFault(respond(http.StatusNoContent, ""))
	if _, err := c.List(p, "x64", ""); err == nil || !strings.Contains(err.Error(), "foojay 返回 204 ("+listURL+")") {
		t.Errorf("204 应按非 200 报错, 实际: %v", err)
	}
}
