package foojay

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"jvm/internal/app"
)

// Client 是 Disco API 的最小客户端: 只负责发请求与解码, 不缓存、不重试。零值可用
// (根地址与 HTTP 客户端都取默认)。本包的网络代码只在这个文件里。
type Client struct {
	Base string       // 根地址, 默认 discoBase; 测试换成 httptest 的地址
	HTTP *http.Client // 为 nil 时用 app.HTTPClient
}

// statusError 是 foojay 回了非 200: 带状态码与请求地址, 调用方按状态码细分 (如 /ids 的 400)。
type statusError struct {
	code int
	url  string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("foojay 返回 %d (%s)", e.code, e.url)
}

// base 返回去掉尾部斜杠的根地址, 未设置时是 discoBase。
func (c *Client) base() string {
	if c.Base == "" {
		return discoBase
	}
	return strings.TrimRight(c.Base, "/")
}

// List 拉某 profile 在某架构下的列表。version 非空时带上 (EA 按大版本列)。
// 空结果返回空切片, 不算错误。失败的错误都带请求地址, 文案见 get 与 parseFailure。
func (c *Client) List(p *profile, arch, version string) ([]Package, error) {
	u := packagesURL(c.base(), p, arch, version)
	body, err := c.get(u)
	if err != nil {
		return nil, err
	}
	pkgs, err := decodePackages(body)
	if err != nil {
		return nil, parseFailure(u, err)
	}
	if pkgs == nil {
		pkgs = []Package{}
	}
	return pkgs, nil
}

// ByID 取 /ids/{id} 的详情 (直链与校验和)。列表里有、详情端点却不认识的 id foojay 回 400
// (M0 观察到过, 偶发), 这时单独写明是哪个包 id。
func (c *Client) ByID(id string) (Detail, error) {
	u := c.base() + "/ids/" + url.PathEscape(id)
	body, err := c.get(u)
	if err != nil {
		var se *statusError
		if errors.As(err, &se) && se.code == http.StatusBadRequest {
			return Detail{}, fmt.Errorf("foojay 不认识包 id %s: %w", id, err)
		}
		return Detail{}, err
	}
	d, err := decodeDetail(body)
	if err != nil {
		return Detail{}, parseFailure(u, err)
	}
	return d, nil
}

// get 发 GET 并返回 200 响应的正文。失败只有两种文案, 都带请求地址, 让用户看得出是 foojay
// 不可达还是这个请求本身有问题: 传输失败 (含构造请求、读正文) 与非 200。
func (c *Client) get(u string) ([]byte, error) {
	client := c.HTTP
	if client == nil {
		client = app.HTTPClient
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("查询 foojay 失败 (%s): %w", u, err)
	}
	req.Header.Set("User-Agent", app.UserAgent())
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("查询 foojay 失败 (%s): %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &statusError{code: resp.StatusCode, url: u}
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("查询 foojay 失败 (%s): %w", u, err)
	}
	return body, nil
}

// parseFailure 给解码错误带上请求地址: 正文不是预期的结构时, 先知道是哪个地址回的。
func parseFailure(u string, err error) error {
	return fmt.Errorf("解析 foojay 响应失败 (%s): %w", u, err)
}
