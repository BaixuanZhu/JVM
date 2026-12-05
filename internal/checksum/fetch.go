package checksum

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"jvm/internal/app"
)

// MaxSidecarBytes 是旁路文件的读取上限。正常的校验和文件不到 1 KB; 设上限是因为 kona 的 17.0.4 把整个
// JDK 安装包传成了 .md5 文件, 不设上限会把它当文本整个读回来 (现有适配器要读到 60 秒超时才报错)。
const MaxSidecarBytes = 64 * 1024

// Fetch 取回旁路文件并解析, 返回小写十六进制校验和。format 与 filename 的含义同 Parse。client 为 nil 时
// 用 app.HTTPClient (60 秒超时)。
//
// 请求带 Range 头并限制读取字节数 (MaxSidecarBytes): 服务器无视 Range 回更大的正文时, 读到上限即停,
// 不会把整个安装包读回来。200 与 206 都算成功。
//
// 来源取不到 (网络错误、非 2xx) 报 ErrUnavailable; 超出上限、空正文、解析不了报 ErrBadSource, 错误信息
// 带 URL。format 不是已知取值时不发请求, 返回的错误不带类别标记 (调用方的声明有误)。不做缓存、重试与降级。
func Fetch(client *http.Client, url string, format Format, filename string) (string, error) {
	if !knownFormat(format) {
		return "", unknownFormatErr(format)
	}
	if client == nil {
		client = app.HTTPClient
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	req.Header.Set("User-Agent", app.UserAgent())
	req.Header.Set("Accept", "text/plain, */*")
	req.Header.Set("Range", "bytes=0-"+strconv.Itoa(MaxSidecarBytes-1))

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("%w: 获取 %s 失败: HTTP %d", ErrUnavailable, url, resp.StatusCode)
	}
	// 先看响应声明的大小, 能不读就不读; 服务器不声明时读到上限多一字节即可判定超限
	if size, ok := declaredSize(resp); ok && size > MaxSidecarBytes {
		return "", errTooLarge(url, size, true)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxSidecarBytes+1))
	if err != nil {
		return "", fmt.Errorf("%w: 读取 %s 失败: %w", ErrUnavailable, url, err)
	}
	switch {
	case len(body) > MaxSidecarBytes:
		return "", errTooLarge(url, 0, false)
	case len(body) == 0:
		return "", fmt.Errorf("%w: %s 返回空正文", ErrBadSource, url)
	}
	sum, err := parse(format, string(body), filename)
	if err != nil {
		return "", fmt.Errorf("%w: 解析 %s 失败: %w", ErrBadSource, url, err)
	}
	return sum, nil
}

// declaredSize 返回响应声明的完整长度: 206 取 Content-Range 里的总长 (服务器遵守 Range 时正文只是文件的
// 开头一段, 正文长度看不出文件有多大), 其余取 Content-Length。没有声明或无法解析时 ok 为 false。
func declaredSize(resp *http.Response) (int64, bool) {
	if resp.StatusCode == http.StatusPartialContent {
		_, total, found := strings.Cut(resp.Header.Get("Content-Range"), "/")
		if !found {
			return 0, false
		}
		n, err := strconv.ParseInt(strings.TrimSpace(total), 10, 64)
		return n, err == nil && n >= 0
	}
	if resp.ContentLength > 0 {
		return resp.ContentLength, true
	}
	return 0, false
}

// errTooLarge 是"超出读取上限"的错误: 能取到这么大的正文, 这个地址多半不是校验和文件。
// sizeKnown 时带上文件的总字节数。
func errTooLarge(url string, size int64, sizeKnown bool) error {
	what := fmt.Sprintf("%s 超过 %d 字节的读取上限", url, MaxSidecarBytes)
	if sizeKnown {
		what = fmt.Sprintf("%s 有 %d 字节, 超过 %d 字节的读取上限", url, size, MaxSidecarBytes)
	}
	return fmt.Errorf("%w: %s, 不是校验和文件 (地址可能误指向了 JDK 安装包)", ErrBadSource, what)
}
