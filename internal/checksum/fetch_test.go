package checksum

// Fetch 的表驱动测试, 全部离线 (httptest)。countTransport 统计客户端从响应体里实际读走的字节数,
// 用来断言"超大正文读到上限即停"。

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"jvm/internal/app"
)

// goodSum 是一份正常的 sha256sum 旁路文件。
const goodSum = sumA + "  x.zip\n"

// paddedBody 给出一份总长 n 字节 (n 不小于一条记录的长度)、内容是 goodSum 加尾随空行的正文: 空行不是记录,
// 解析结果不变, 用来试读取上限的边界。正文超过 net/http 服务器的缓冲, 以分块传输发出 (不声明长度)。
func paddedBody(n int) string {
	if n < len(goodSum) {
		panic("paddedBody: n 小于一条记录的长度")
	}
	return goodSum + strings.Repeat("\n", n-len(goodSum))
}

// bigBody 远超读取上限且含不可打印字节, 模拟被误传成校验和文件的 JDK 安装包 (kona 17.0.4 的 .md5)。
var bigBody = bytes.Repeat([]byte("PK\x03\x04\x00\x01"), 1<<18)

// countTransport 把响应体包一层计数器, read 是客户端从响应体里读走的总字节数。
type countTransport struct {
	base http.RoundTripper
	read atomic.Int64
}

func (c *countTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := c.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &countBody{ReadCloser: resp.Body, read: &c.read}
	return resp, nil
}

type countBody struct {
	io.ReadCloser
	read *atomic.Int64
}

func (b *countBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.read.Add(int64(n))
	return n, err
}

// rewriteTransport 把请求原样改发到 to (只换协议与主机), 让写死的官方地址也能离线测。
type rewriteTransport struct {
	base http.RoundTripper
	to   *url.URL
}

func (r rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u := *req.URL
	u.Scheme, u.Host = r.to.Scheme, r.to.Host
	clone.URL, clone.Host = &u, r.to.Host
	return r.base.RoundTrip(clone)
}

// newPlainServer 起一个不做任何检查的测试服务器, 测试结束后先断开客户端连接再关 (超大正文的用例里
// 处理器还在写, 客户端已经不读了)。
func newPlainServer(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
	})
	return srv
}

// newServer 在 newPlainServer 之上给每个请求核对带了 Range 头与 User-Agent, 返回的 countTransport 统计
// 客户端读走的字节数。
func newServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *countTransport) {
	t.Helper()
	srv := newPlainServer(t, func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.Header.Get("Range"), "bytes=0-"+strconv.Itoa(MaxSidecarBytes-1); got != want {
			t.Errorf("请求头 Range = %q, want %q", got, want)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("请求应带 User-Agent")
		}
		h(w, r)
	})
	return srv, &countTransport{base: http.DefaultTransport}
}

// serveRange 模拟遵守 Range 的服务器: 回 206 与 Content-Range, 正文只要请求的那一段 (夹具里 509 份
// 旁路都是这样取回来的)。请求的范围超出文件末尾时回实际有的那一段。
func serveRange(body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		first, last, _ := strings.Cut(strings.TrimPrefix(r.Header.Get("Range"), "bytes="), "-")
		start, _ := strconv.Atoi(first)
		end, _ := strconv.Atoi(last)
		if end >= len(body) {
			end = len(body) - 1
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(body)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(body[start : end+1])
	}
}

// serveChunked 模拟无视 Range 的服务器: 不声明长度, 分块把正文写完, 写不动 (客户端已断开) 就停。
func serveChunked(status int, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		for len(body) > 0 {
			n := min(len(body), 16<<10)
			if _, err := w.Write(body[:n]); err != nil {
				return
			}
			body = body[n:]
		}
	}
}

func TestFetch(t *testing.T) {
	tests := []struct {
		name       string
		handler    http.HandlerFunc
		filename   string
		want       string
		wantErr    error    // 期望的错误类别 (哨兵); nil 表示应当成功
		wantSub    []string // 错误信息应包含的片段
		notIn      string   // 错误信息不应包含的内容
		wantRead   int64    // 客户端应从响应体准确读走的字节数; 0 表示不关心 (只要求不超过上限 + 1)
		wantNoRead bool     // 期望客户端一个字节都没读 (看响应头就判定超限)
	}{
		{
			name:    "200",
			handler: func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, goodSum) },
			want:    sumA,
		},
		{
			name:    "206: 服务器遵守 Range",
			handler: serveRange([]byte(goodSum)),
			want:    sumA,
		},
		{
			name: "206 且 Content-Range 的总长超过上限: 不读正文",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/197268123", MaxSidecarBytes-1))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(bigBody[:MaxSidecarBytes])
			},
			wantErr:    ErrBadSource,
			wantSub:    []string{"197268123", "读取上限"},
			wantNoRead: true,
		},
		{
			name: "206 但没有 Content-Range: 声明的大小用不上, 读正文 (受上限约束) 后解析",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, goodSum)
			},
			want: sumA,
		},
		{
			name: "206 且 Content-Range 的总长未知 (*): 按实读字节数判断",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/*", MaxSidecarBytes-1))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = io.WriteString(w, goodSum)
			},
			want: sumA,
		},
		{
			name:     "正文恰好等于上限: 不算超限",
			handler:  func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, paddedBody(MaxSidecarBytes)) },
			want:     sumA,
			wantRead: MaxSidecarBytes,
		},
		{
			name:     "正文比上限多一个字节: 超限",
			handler:  func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, paddedBody(MaxSidecarBytes+1)) },
			wantErr:  ErrBadSource,
			wantSub:  []string{"读取上限"},
			wantRead: MaxSidecarBytes + 1,
		},
		{
			// 归"来源取不到"与"非 2xx 一律取不到"的口径一致: 这个状态码多半是空文件 (对 0 字节的资源任何范围都
			// 不满足), 调用方按取不到处理——换下一个来源, 或者 (它是最后一节时) 报错, 两条路都不会跳过校验。
			name: "416 (Range 不满足): 非 2xx, 归来源取不到",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Range", "bytes */0")
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			},
			wantErr: ErrUnavailable,
			wantSub: []string{"416"},
		},
		{
			name: "302 重定向: 由 http.Client 跟到新地址, 最终 200 即成功 (每一跳都带 Range 头)",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/x.zip.sha256sum.txt" {
					http.Redirect(w, r, "/elsewhere.sum", http.StatusFound)
					return
				}
				_, _ = io.WriteString(w, goodSum)
			},
			want: sumA,
		},
		{
			name: "重定向后的最终地址是 404: 来源取不到, 信息里带的是原地址",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/x.zip.sha256sum.txt" {
					http.Redirect(w, r, "/missing.sum", http.StatusFound)
					return
				}
				http.Error(w, "404 page not found", http.StatusNotFound)
			},
			wantErr: ErrUnavailable,
			wantSub: []string{"404"},
		},
		{
			name: "404",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "404 page not found", http.StatusNotFound)
			},
			wantErr: ErrUnavailable,
			wantSub: []string{"404"},
		},
		{
			name: "500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "internal error", http.StatusInternalServerError)
			},
			wantErr: ErrUnavailable,
			wantSub: []string{"500"},
		},
		{
			name:     "服务器无视 Range 回超大正文 (不声明长度): 读到上限即停",
			handler:  serveChunked(http.StatusOK, bigBody),
			wantErr:  ErrBadSource,
			wantSub:  []string{"读取上限"},
			notIn:    "PK",
			wantRead: MaxSidecarBytes + 1,
		},
		{
			name: "服务器无视 Range 回超大正文 (声明 Content-Length): 不读正文",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(bigBody)))
				serveChunked(http.StatusOK, bigBody)(w, r)
			},
			wantErr:    ErrBadSource,
			wantSub:    []string{strconv.Itoa(len(bigBody)), "读取上限"},
			wantNoRead: true,
		},
		{
			name: "HTML 错误页 (镜像站对不存在的路径回 200 + text/html)",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(w, htmlPage)
			},
			wantErr: ErrBadSource,
			wantSub: []string{"HTML 页面", "不是 sha256sum 格式"},
		},
		{
			name:    "空正文",
			handler: func(w http.ResponseWriter, r *http.Request) {},
			wantErr: ErrBadSource,
			wantSub: []string{"空正文"},
		},
		{
			name:    "204 也是空正文",
			handler: func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) },
			wantErr: ErrBadSource,
			wantSub: []string{"空正文"},
		},
		{
			name:    "二进制正文不原样打印",
			handler: func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(bigBody[:4096]) },
			wantErr: ErrBadSource,
			wantSub: []string{"二进制内容"},
			notIn:   "PK",
		},
		{
			name:     "多行文件经 HTTP 按文件名命中",
			handler:  func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, goodSum+sumB+"  b.zip\n") },
			filename: "b.zip",
			want:     sumB,
		},
		{
			name:     "多行文件经 HTTP 匹配不到",
			handler:  func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, goodSum+sumB+"  b.zip\n") },
			filename: "c.zip",
			wantErr:  ErrBadSource,
			wantSub:  []string{`没有 "c.zip"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, ct := newServer(t, tt.handler)
			target := srv.URL + "/x.zip.sha256.txt"
			got, err := Fetch(&http.Client{Transport: ct}, target, SHA256Sum, tt.filename)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("Fetch 出错: %v", err)
				}
				if got != tt.want {
					t.Errorf("Fetch = %q, want %q", got, tt.want)
				}
			} else {
				if err == nil {
					t.Fatalf("Fetch = %q, 期望报错", got)
				}
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("错误类别应为 %v, 实际: %v", tt.wantErr, err)
				}
				if !strings.Contains(err.Error(), target) {
					t.Errorf("错误信息应带 URL %s, 实际: %v", target, err)
				}
				for _, sub := range tt.wantSub {
					if !strings.Contains(err.Error(), sub) {
						t.Errorf("错误信息应包含 %q, 实际: %v", sub, err)
					}
				}
				if tt.notIn != "" && strings.Contains(err.Error(), tt.notIn) {
					t.Errorf("错误信息不该原样打印二进制正文 %q, 实际: %v", tt.notIn, err)
				}
			}
			if read := ct.read.Load(); read > MaxSidecarBytes+1 {
				t.Errorf("客户端从响应体读了 %d 字节, 超过上限 + 1 (%d)", read, MaxSidecarBytes+1)
			}
			if tt.wantRead > 0 && ct.read.Load() != tt.wantRead {
				t.Errorf("客户端从响应体读了 %d 字节, want %d", ct.read.Load(), tt.wantRead)
			}
			if tt.wantNoRead && ct.read.Load() != 0 {
				t.Errorf("应在读正文之前就判定超限, 实际读了 %d 字节", ct.read.Load())
			}
		})
	}
}

// TestFetchTransportError 校验连接层面的失败是"来源取不到", 信息里带 URL。
func TestFetchTransportError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	target := srv.URL + "/x.zip.sha256sum.txt"
	srv.Close() // 关掉服务器: 连接被拒

	got, err := Fetch(http.DefaultClient, target, SHA256Sum, "")
	if err == nil {
		t.Fatalf("Fetch = %q, 期望报错", got)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("错误类别应为 ErrUnavailable, 实际: %v", err)
	}
	if !strings.Contains(err.Error(), target) {
		t.Errorf("错误信息应带 URL %s, 实际: %v", target, err)
	}
}

// TestFetchReadError 校验正文读到一半断了是"来源取不到"而不是来源异常: 响应头是好的, 只是内容没有拿全,
// 这不代表来源的内容有问题, 调用方可以重试或换来源。
func TestFetchReadError(t *testing.T) {
	srv, ct := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, goodSum)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler) // 声明了 1000 字节却只发了这些就断开: 客户端读到 unexpected EOF
	})
	target := srv.URL + "/x.zip.sha256sum.txt"
	got, err := Fetch(&http.Client{Transport: ct}, target, SHA256Sum, "")
	if err == nil {
		t.Fatalf("Fetch = %q, 期望报错 (正文没有拿全, 不能拿半截内容去解析)", got)
	}
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrBadSource) {
		t.Errorf("错误类别应为 ErrUnavailable, 实际: %v", err)
	}
	for _, want := range []string{"读取", target} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误信息应包含 %q, 实际: %v", want, err)
		}
	}
}

// TestFetchBadURL 校验非法 URL (上游给的地址有问题) 也归为"来源取不到", 不 panic。
func TestFetchBadURL(t *testing.T) {
	got, err := Fetch(http.DefaultClient, "http://[::1", SHA256Sum, "")
	if err == nil {
		t.Fatalf("Fetch = %q, 期望报错", got)
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Errorf("错误类别应为 ErrUnavailable, 实际: %v", err)
	}
}

// swapHTTPClient 把 app.HTTPClient 临时指到测试服务器, 测试结束后恢复。app.HTTPClient 是包级变量,
// 本包的测试不并发, 换掉是安全的。
func swapHTTPClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	to, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	orig := app.HTTPClient
	app.HTTPClient = &http.Client{Transport: rewriteTransport{base: http.DefaultTransport, to: to}}
	t.Cleanup(func() { app.HTTPClient = orig })
}

// TestFetchNilClient 校验 client 为 nil 时走 app.HTTPClient (与 app.HTTPGetJSON 同一个 60 秒超时的客户端)。
func TestFetchNilClient(t *testing.T) {
	srv, _ := newServer(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, goodSum) })
	swapHTTPClient(t, srv)
	got, err := Fetch(nil, "https://example.invalid/x.zip.sha256sum.txt", SHA256Sum, "")
	if err != nil {
		t.Fatalf("Fetch(nil, ...) 出错: %v", err)
	}
	if got != sumA {
		t.Errorf("Fetch(nil, ...) = %q, want %q", got, sumA)
	}
}

// TestFetchUnknownFormatMakesNoRequest 校验格式未知时不发请求: 那是调用方的声明有误, 错误不带来源类别。
func TestFetchUnknownFormatMakesNoRequest(t *testing.T) {
	var hits atomic.Int64
	srv, _ := newServer(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, goodSum)
	})
	swapHTTPClient(t, srv)
	got, err := Fetch(nil, srv.URL+"/x.zip.sha256sum.txt", "md5sum", "")
	if err == nil {
		t.Fatalf("Fetch = %q, 期望报错", got)
	}
	if !strings.Contains(err.Error(), "未知的校验和文件格式") {
		t.Errorf("错误应说明格式未知, 实际: %v", err)
	}
	if errors.Is(err, ErrBadSource) || errors.Is(err, ErrUnavailable) {
		t.Errorf("错误 %v 不该带来源类别 (不是来源的问题)", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("格式未知时不该发请求, 实际发了 %d 次", n)
	}
}
