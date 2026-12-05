//go:build !parity

package foojay

// 本包默认的测试 (不带 parity 标签) 必须全程离线: 默认的 go test ./... 不得发任何请求。列表、详情与
// 校验和旁路一律回放 testdata/disco 的夹具, HTTP 客户端一律挂假 RoundTripper 或指向 httptest 服务器。
// TestMain 把 http.DefaultTransport 换成只放行回环地址的版本, 让这条约束由测试自己把守: 哪个用例漏了
// 改发到真实主机 (比如忘了给 http.Client 挂假 transport, 落到了 app.HTTPClient), 请求会在这里被拦下
// 并让测试失败, 而不是悄悄访问一次真实主机。
//
// 护栏的覆盖范围: Transport 为 nil 的 http.Client (含 http.DefaultClient 与 app.HTTPClient)。自带
// Transport 的客户端不经过它, 由各用例自己保证挂的是假 transport。带 parity 标签时本文件不参与编译:
// 那是现网采集与 live 对拍, 本来就要联网。

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
)

// loopbackOnly 只放行发往回环地址 (httptest 服务器) 的请求。
type loopbackOnly struct {
	http.RoundTripper
}

func (l loopbackOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if ip := net.ParseIP(req.URL.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("测试试图访问真实主机 %s: 本包的测试必须离线 (取数请回放夹具)", req.URL.Host)
	}
	return l.RoundTripper.RoundTrip(req)
}

// CloseIdleConnections 转发内层 transport 的同名方法: httptest.Server.Close 会经这个可选接口关掉
// 空闲连接, 包装之后不转发, 客户端的连接会留到超时。
func (l loopbackOnly) CloseIdleConnections() {
	if c, ok := l.RoundTripper.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func TestMain(m *testing.M) {
	http.DefaultTransport = loopbackOnly{RoundTripper: http.DefaultTransport}
	os.Exit(m.Run())
}

// TestOfflineGuard 校验护栏本身: 发往真实主机的请求在触达内层 transport 之前就被拦下 (否则下面
// 那条"忘了挂假 transport"的用例等于真的去联网了), 回环地址照常放行。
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
	for _, url := range []string{"https://api.foojay.io/disco/v3.0/packages", "https://github.com/x", "http://localhost/x"} {
		if err := do(url); err == nil || !strings.Contains(err.Error(), "测试试图访问真实主机") {
			t.Errorf("发往 %s 的请求应被离线护栏拦下, 实际: %v", url, err)
		}
	}
	if reached != 0 {
		t.Errorf("发往真实主机的请求触达了内层 transport %d 次", reached)
	}
	if err := do("http://127.0.0.1:1/x"); err != nil {
		t.Errorf("回环地址应放行到内层 transport, 实际: %v", err)
	}
	if reached != 1 {
		t.Errorf("回环请求应触达内层 transport 1 次, 实际 %d 次", reached)
	}
}
