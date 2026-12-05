// Package checksum 负责从厂商官方来源取校验和: 解析三种格式的旁路文件 (Parse)、解析并查找两个官方索引
// (CorrettoIndex / KonaIndex)、带上限地取回旁路文件 (Fetch)。
//
// 本包与发行版元数据无关, 只收 URL、格式、文件名这类原始参数。哪个发行版走哪条来源链由 foojay 包的
// profile 声明, 两边在通用适配器里对接, 互不导入 (本包不导入 jvm/internal/provider/...)。
//
// 失败分三类, 调用方据此决定降级还是中止:
//   - 来源取不到 (ErrUnavailable): 网络错误、非 2xx 状态码, 没有拿到任何内容;
//   - 来源异常 (ErrBadSource): 拿到了响应但内容不对——超过读取上限、不是声明的格式、索引不是预期的结构。
//     说明上游或地址有问题, 不该静默降级到别的来源;
//   - 未命中: 索引里没有要找的条目, 表现为 Lookup 的 ok=false, 不是错误, 属于正常降级。
//
// 包内不做缓存、重试与降级。
package checksum

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrUnavailable 表示来源取不到: 网络错误或非 2xx 状态码, 没有拿到任何内容。
var ErrUnavailable = errors.New("校验和来源取不到")

// ErrBadSource 表示来源异常: 拿到了响应但内容不对 (超过读取上限、不是声明的格式、索引不是预期的结构)。
// 这类问题说明上游或地址有问题, 调用方不应静默降级到别的来源。
var ErrBadSource = errors.New("校验和来源异常")

// Format 是旁路文件的格式, 与 foojay 包的 checksumFormat 取值一致。
type Format string

const (
	// SHA256Sum 是 GNU coreutils 的 sha256sum 输出: 每行 "<hex>  <文件名>", 二进制模式写作 "<hex> *<文件名>"。
	SHA256Sum Format = "sha256sum"
	// BSDMD5 是 BSD md5 工具的输出: 每行 "MD5 (<文件名>) = <hex>"。
	BSDMD5 Format = "bsd-md5"
	// BareHex 是整个文件只有一个十六进制串 (Oracle 的 .sha256)。
	BareHex Format = "bare-hex"
)

// 两种摘要的十六进制长度。
const (
	sha256Len = 64
	md5Len    = 32
)

// snippetRunes 是错误信息里引用一段文本时最多保留的字符数: 取 80 是为了让一个完整的哈希 (64 位) 连同
// 多出来或少掉的几个字符都能显示全。
const snippetRunes = 80

// errEmpty 表示旁路文件没有任何内容。
var errEmpty = errors.New("内容为空")

// Parse 按格式解析旁路文件内容, 返回小写十六进制校验和。filename 是这份校验和所属的文件名, 可为空,
// 只在文件里有多条记录时用来定位。纯函数。
//
// 容错: UTF-8 BOM、CRLF 换行、首尾空白、十六进制大小写; sha256sum 的二进制模式标记 ("<hex> *<文件名>");
// 文件名可以含空格。文件里恰好一条记录时不要求文件名对得上: dragonwell 与一部分 temurin / semeru 包的
// 第二列是内部构建路径, microsoft 重发包的第二列是不带重发序号的 CDN 文件名, 都与发布的文件名不同。
// 多于一条时按文件名匹配 (记录里的名字等于 filename, 或去掉目录部分后相等), 匹配不到报错, 不取第一条。
// 每个非空行都必须是该格式的一条记录, 夹着认不出的行同样报错。
//
// 解析不了的错误可用 errors.Is(err, ErrBadSource) 识别, 信息里说明期望的格式与实际内容的现象
// (二进制内容不原样打印)。format 不是已知取值时返回的错误不带类别标记: 那是调用方的声明有误, 不是来源的问题。
func Parse(format Format, body, filename string) (string, error) {
	if !knownFormat(format) {
		return "", unknownFormatErr(format)
	}
	sum, err := parse(format, body, filename)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrBadSource, err)
	}
	return sum, nil
}

// parse 是 Parse 的实现: 返回的错误只描述原因, 由 Parse 加上类别 (Fetch 加上类别与 URL)。
func parse(format Format, body, filename string) (string, error) {
	var (
		recs []record
		err  error
	)
	switch format {
	case SHA256Sum:
		recs, err = sumRecords(body)
	case BSDMD5:
		recs, err = bsdRecords(body)
	default: // BareHex, 调用方已保证格式已知
		recs, err = bareRecords(body)
	}
	if err != nil {
		return "", err
	}
	return pick(recs, format, filename)
}

// knownFormat 报告 format 是否是三种旁路格式之一。
func knownFormat(format Format) bool {
	switch format {
	case SHA256Sum, BSDMD5, BareHex:
		return true
	}
	return false
}

// unknownFormatErr 是 format 取值不在三种之列时的错误。调用方的声明有误, 不是来源的问题, 所以不带类别标记。
func unknownFormatErr(format Format) error {
	return fmt.Errorf("未知的校验和文件格式 %q", format)
}

// record 是旁路文件里的一条有效记录: 校验和 (小写十六进制) 与它所属的文件名 (没有则为空)。
type record struct {
	sum, name string
}

// line 是旁路文件里的一条非空行, n 是它在原文中的行号 (从 1 起), 供错误信息定位。
type line struct {
	n    int
	text string
}

// splitLines 去掉 UTF-8 BOM 后按换行切开, 丢掉空行, 其余每行去掉首尾空白 (CRLF 的 \r 一并去掉)。
func splitLines(body string) []line {
	var out []line
	for i, text := range strings.Split(strings.TrimLeft(body, "\ufeff"), "\n") {
		if text = strings.TrimSpace(text); text != "" {
			out = append(out, line{n: i + 1, text: text})
		}
	}
	return out
}

// cutToken 把一行切成第一个字段与其余部分: 校验和在前, 文件名在后 (文件名里的空格保留)。没有空白分隔时
// 按 "*" 切, 兼容 coreutils 旧版二进制模式的写法 "<hex>*<文件名>"。
func cutToken(text string) (token, rest string) {
	if i := strings.IndexAny(text, " \t"); i >= 0 {
		return text[:i], strings.TrimSpace(text[i+1:])
	}
	if i := strings.IndexByte(text, '*'); i >= 0 {
		return text[:i], strings.TrimSpace(text[i+1:])
	}
	return text, ""
}

// sumRecords 解析 sha256sum 文件的全部记录: 每个非空行都是 "<hex>  <文件名>" 或 "<hex> *<文件名>"。
func sumRecords(body string) ([]record, error) {
	ls := splitLines(body)
	if len(ls) == 0 {
		return nil, errEmpty
	}
	recs := make([]record, 0, len(ls))
	for _, l := range ls {
		sum, name := cutToken(l.text)
		if err := hexErr(sum, sha256Len); err != nil {
			return nil, badFormat(SHA256Sum, body, fmt.Sprintf("第 %d 行%s", l.n, err))
		}
		recs = append(recs, record{sum: strings.ToLower(sum), name: strings.TrimPrefix(name, "*")})
	}
	return recs, nil
}

// bsdRe 匹配一行 BSD md5 记录 "MD5 (<文件名>) = <hex>"。文件名贪婪匹配到最右一个 ") = ", 含空格或括号也认。
var bsdRe = regexp.MustCompile(`(?i)^MD5\s*\((.*)\)\s*=\s*(\S*)$`)

// bsdRecords 解析 BSD md5 文件的全部记录: 每个非空行都是 "MD5 (<文件名>) = <hex>"。
func bsdRecords(body string) ([]record, error) {
	ls := splitLines(body)
	if len(ls) == 0 {
		return nil, errEmpty
	}
	recs := make([]record, 0, len(ls))
	for _, l := range ls {
		m := bsdRe.FindStringSubmatch(l.text)
		if m == nil {
			return nil, badFormat(BSDMD5, body, fmt.Sprintf("第 %d 行实际是 %s", l.n, snippet(l.text)))
		}
		if err := hexErr(m[2], md5Len); err != nil {
			return nil, badFormat(BSDMD5, body, fmt.Sprintf("第 %d 行%s", l.n, err))
		}
		recs = append(recs, record{sum: strings.ToLower(m[2]), name: strings.TrimSpace(m[1])})
	}
	return recs, nil
}

// bareRecords 解析裸 hex 文件: 整个文件只有一个 64 位十六进制串。另外认 "<hex> <文件名>" 的单行写法, 与现有
// graalvm 适配器一样取首个空白分隔的 token (文件名可以含空格), Oracle 将来改成 sha256sum 格式时不必改来源声明。
func bareRecords(body string) ([]record, error) {
	ls := splitLines(body)
	if len(ls) == 0 {
		return nil, errEmpty
	}
	if len(ls) > 1 {
		return nil, badFormat(BareHex, body, fmt.Sprintf("实际有 %d 行", len(ls)))
	}
	sum, rest := cutToken(ls[0].text)
	if err := hexErr(sum, sha256Len); err != nil {
		return nil, badFormat(BareHex, body, fmt.Sprintf("第 1 行%s", err))
	}
	return []record{{sum: strings.ToLower(sum), name: strings.TrimPrefix(rest, "*")}}, nil
}

// pick 从记录里定出要用的校验和: 恰好一条时直接用它, 不要求文件名对得上; 多条时按文件名匹配。
func pick(recs []record, format Format, filename string) (string, error) {
	if len(recs) == 1 {
		return recs[0].sum, nil
	}
	where := fmt.Sprintf("%s 文件里有 %d 条记录 (%s)", format, len(recs), joinNames(recs))
	if filename == "" {
		return "", fmt.Errorf("%s, 但没有给出文件名, 无法确定取哪一条", where)
	}
	var hits []record
	for _, r := range recs {
		// 记录里的名字可以带目录 (BSD md5 的输出常是 "./x.zip" 或绝对路径), 去掉目录后相等也算
		if r.name == filename || path.Base(r.name) == filename {
			hits = append(hits, r)
		}
	}
	switch {
	case len(hits) == 0:
		return "", fmt.Errorf("%s, 没有 %q", where, filename)
	case len(hits) > 1:
		for _, h := range hits[1:] {
			if h.sum != hits[0].sum {
				return "", fmt.Errorf("%q 在 %s 文件里出现 %d 次, 校验和不一致", filename, format, len(hits))
			}
		}
	}
	return hits[0].sum, nil
}

// joinNames 列出记录里的文件名, 最多 4 个, 供错误信息说明文件里都有什么。文件名来自远端正文, 经 printable
// 处理: 二进制内容只报字节数, 过长的截断, 不让一条错误信息带出成片的正文。
func joinNames(recs []record) string {
	const show = 4
	names := make([]string, 0, min(show, len(recs)))
	for _, r := range recs[:min(show, len(recs))] {
		name, _ := printable(r.name)
		if name == "" {
			name = "(无文件名)"
		}
		names = append(names, name)
	}
	if len(recs) > show {
		return fmt.Sprintf("%s 等共 %d 条", strings.Join(names, ", "), len(recs))
	}
	return strings.Join(names, ", ")
}

// badFormat 组装"不是某种格式"的错误: 期望的格式, 加上实际内容的现象。
func badFormat(format Format, body, what string) error {
	return fmt.Errorf("不是 %s 格式 (期望 %s): %s%s", format, expectOf(format), what, htmlHint(body))
}

// expectOf 是各格式在错误信息里的期望写法。
func expectOf(format Format) string {
	switch format {
	case SHA256Sum:
		return `"<hex>  <文件名>"`
	case BSDMD5:
		return `"MD5 (<文件名>) = <hex>"`
	case BareHex:
		return "整个文件只有一个 <hex>"
	}
	return string(format)
}

// htmlHint 在正文看起来是 HTML 页面时补一句提示: 镜像站对不存在的路径常回 200 + text/html。
func htmlHint(body string) string {
	b := strings.ToLower(strings.TrimSpace(strings.TrimLeft(body, "\ufeff")))
	if strings.HasPrefix(b, "<!doctype html") || strings.HasPrefix(b, "<html") {
		return " (内容是 HTML 页面, 这个地址大概不是校验和文件)"
	}
	return ""
}

// hexErr 在 sum 不是 n 位十六进制时返回以"的校验和"开头的原因子句, 调用方在前面接"第 N 行"。
func hexErr(sum string, n int) error {
	switch {
	case sum == "":
		return errors.New("的校验和缺失")
	case !isText(sum):
		return errors.New("的校验和不是文本 (二进制内容)")
	case !isHex(sum):
		return fmt.Errorf("的校验和 %s 不是十六进制", snippet(sum))
	case len(sum) != n:
		return fmt.Errorf("的校验和长度 %d 不是 %d", len(sum), n)
	}
	return nil
}

// isHex 报告 s 非空且只含十六进制字符 (大小写都算)。
func isHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// isText 报告 s 是否可以安全地放进错误信息: 合法 UTF-8, 且只含可打印字符与制表符。控制字符、零宽与双向
// 控制符这类不可见字符都不算文本——终端会原样解释它们, 不能让远端正文借错误信息往终端里塞东西。
func isText(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) && r != '\t' {
			return false
		}
	}
	return true
}

// printable 给出一段来自远端正文的文本在错误信息里的写法: 截到前 snippetRunes 个字符, 被截断时末尾加省略号。
// 不是文本 (见 isText) 时不原样打印, 只报字节数, ok 为 false。
func printable(s string) (text string, ok bool) {
	if !isText(s) {
		return fmt.Sprintf("二进制内容 (%d 字节)", len(s)), false
	}
	if r := []rune(s); len(r) > snippetRunes {
		return string(r[:snippetRunes]) + "…", true
	}
	return s, true
}

// snippet 给出一段文本在错误信息里的写法: 同 printable, 能打印时加引号 (转义掉引号与反斜杠)。
func snippet(s string) string {
	text, ok := printable(s)
	if !ok {
		return text
	}
	return strconv.Quote(text)
}
