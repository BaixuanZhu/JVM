package checksum

// 本包的测试必须全程离线: 默认的 go test ./... 不得发任何请求, 取数一律走 httptest, 旁路原文一律读夹具。
// TestMain 把 http.DefaultTransport 换成只放行回环地址的版本, 让这条约束由测试自己把守——哪个用例漏了
// 改发到测试服务器 (忘了换 app.HTTPClient, 或客户端没挂 rewriteTransport), 请求会在这里被拦下并让测试
// 失败, 而不是悄悄访问一次真实主机。
//
// 护栏的覆盖范围: Transport 为 nil 的 http.Client (含 http.DefaultClient 与 app.HTTPClient)、包在
// http.DefaultTransport 外面的包装 (countTransport / rewriteTransport), 以及这些客户端发出的重定向
// (http.Client 逐跳经 transport 发请求)。不覆盖自带 Transport 的客户端, 由 TestNoUnguardedTransport 守。
// 护栏只存在于本包的测试二进制里: go test 给每个包单独编译一个测试程序, 别的包的测试不受影响。

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"jvm/internal/app"
)

// loopbackOnly 只放行发往回环地址的请求。
type loopbackOnly struct {
	http.RoundTripper
}

func (l loopbackOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if ip := net.ParseIP(req.URL.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("测试试图访问真实主机 %s: 本包的测试必须离线 (取数请走 httptest)", req.URL.Host)
	}
	return l.RoundTripper.RoundTrip(req)
}

// CloseIdleConnections 转发内层 transport 的同名方法。httptest.Server.Close 会顺手经
// http.DefaultTransport.(closeIdleTransport) 关掉客户端的空闲连接, 包装之后不转发, 这个类型断言就不成立了。
func (l loopbackOnly) CloseIdleConnections() {
	if c, ok := l.RoundTripper.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

// roundTripFunc 让匿名函数当 http.RoundTripper 用。
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestMain(m *testing.M) {
	http.DefaultTransport = loopbackOnly{RoundTripper: http.DefaultTransport}
	os.Exit(m.Run())
}

// TestOfflineGuard 校验护栏: 发往真实主机的请求在触达内层 transport 之前就被拦下, 回环地址照常放行。
func TestOfflineGuard(t *testing.T) {
	reached := 0
	guard := loopbackOnly{RoundTripper: roundTripFunc(func(*http.Request) (*http.Response, error) {
		reached++
		return &http.Response{StatusCode: http.StatusOK}, nil
	})}
	do := func(url string) error {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			t.Fatalf("构造请求 %s: %v", url, err)
		}
		_, err = guard.RoundTrip(req)
		return err
	}

	// 主机名一律不放行 (localhost 也拦: 解析结果交给内层之前无从确认), IP 字面量只放行回环地址
	for _, url := range []string{"https://github.com/x", "http://example.invalid/x", "http://192.0.2.1/x", "http://localhost/x"} {
		if err := do(url); err == nil || !strings.Contains(err.Error(), "测试试图访问真实主机") {
			t.Errorf("发往 %s 的请求应被离线护栏拦下, 实际: %v", url, err)
		}
	}
	if reached != 0 {
		t.Errorf("发往真实主机的请求触达了内层 transport %d 次", reached)
	}
	for _, url := range []string{"http://127.0.0.1:1/x", "http://[::1]:1/x"} {
		if err := do(url); err != nil {
			t.Errorf("发往回环地址 %s 的请求应放行, 实际: %v", url, err)
		}
	}
	if reached != 2 {
		t.Errorf("放行的请求数 = %d, want 2", reached)
	}
}

// TestOfflineGuardIsWired 校验护栏确实挂在了默认 transport 上: 不带客户端的 Fetch (走 app.HTTPClient, 默认
// transport)、http.DefaultClient 与 app.HTTPClient 发往真实域名时, 在建立连接之前就报"来源取不到"。
// 先断言结构再发请求: 护栏要是没挂上, 下面这次 Fetch 会真的出去 (本机配了代理时请求先发给代理)。目标用
// RFC 6761 的保留域名 .invalid: 就算护栏失效, 也没有哪个主机会应答它。
func TestOfflineGuardIsWired(t *testing.T) {
	if _, ok := http.DefaultTransport.(loopbackOnly); !ok {
		t.Fatal("http.DefaultTransport 不是 loopbackOnly: TestMain 没有挂上离线护栏")
	}
	// 包装不能弄丢 CloseIdleConnections: httptest.Server.Close 靠它关掉客户端的空闲连接
	if _, ok := http.DefaultTransport.(interface{ CloseIdleConnections() }); !ok {
		t.Error("护栏没有转发 CloseIdleConnections: httptest.Server.Close 关不掉空闲连接了")
	}
	for _, client := range []*http.Client{nil, http.DefaultClient, app.HTTPClient} {
		_, err := Fetch(client, "https://example.invalid/x.zip.sha256sum.txt", SHA256Sum, "")
		if err == nil {
			t.Fatal("Fetch 应当被离线护栏拦下")
		}
		if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "测试试图访问真实主机") {
			t.Errorf("离线护栏应在建立连接前拦下请求 (ErrUnavailable), 实际: %v", err)
		}
	}
}

// TestOfflineGuardCoversRedirects 校验重定向也过护栏: http.Client 逐跳经 transport 发请求, 测试服务器把请求
// 302 到真实域名时, 第二跳在建立连接之前被拦下。
func TestOfflineGuardCoversRedirects(t *testing.T) {
	srv := newPlainServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://github.com/x.zip.sha256sum.txt", http.StatusFound)
	})
	_, err := Fetch(http.DefaultClient, srv.URL+"/x.zip.sha256sum.txt", SHA256Sum, "")
	if !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "测试试图访问真实主机") {
		t.Errorf("重定向到真实主机的请求应被离线护栏拦下 (ErrUnavailable), 实际: %v", err)
	}
}

// TestNoUnguardedTransport 守住护栏的盲区。护栏挂在 http.DefaultTransport 上, 自带 Transport 的客户端
// (直接构造 *http.Transport 的那种, 比如 TLS 测试服务器的 Client()) 不经过它。本包的测试客户端一律是
// http.DefaultTransport 外面的包装, 这里断言没有例外; 以后真要用别的 transport, 先让它经过 loopbackOnly,
// 再相应调整这条用例。
func TestNoUnguardedTransport(t *testing.T) {
	re := regexp.MustCompile(`http\.Transport\s*\{`) // 直接构造 *http.Transport 的写法
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("当前目录下没有测试文件: go test 的工作目录应当是包目录")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("读取 %s: %v", f, err)
		}
		if loc := re.FindStringIndex(string(src)); loc != nil {
			t.Errorf("%s:%d 直接构造了 http.Transport: 自带 Transport 的客户端不经过离线护栏, 请把它接到 http.DefaultTransport (护栏) 外面",
				f, 1+strings.Count(string(src[:loc[0]]), "\n"))
		}
	}
}
