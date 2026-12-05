package checksum

// Parse 的表驱动测试。样本取自各 legacy 适配器的测试与 M0 夹具里的实测原文:
// semeru / dragonwell / microsoft / temurin 的 sha256sum 旁路、kona 的 BSD md5 旁路、Oracle 的裸 hex。
// 真实数据全是单行文件, 多行文件的"恰一条 / 按文件名命中 / 匹配不到"三种行为用合成样本覆盖。

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// 实测原文。
const (
	sumA = "ebea8e701ca80769e0575e0c72db4c5131b4afde3a33fcac3fe46cc96996c68e" // semeru 21.0.13.0 (夹具)
	sumB = "81f683cef58420eeb54c5cba24141753a58261f8c07399f9b0fd501789ea177e" // semeru 21.0.5+11 (legacy 测试)
	sumC = "9b6e4aa9a58d41d0e8b0ab699b0cfe11f5f1b264bb9042ea525cf4a35204925c" // dragonwell 21 线 (legacy 测试 realSidecar)
	md5A = "82a87aefb260ec0e672986bbc43abc08"                                 // kona 21.0.13.0.3 (legacy 测试)
	md5B = "2196083e32ab493c8035a13da2b50e82"                                 // kona 8.0.28 (legacy 测试)
	bare = "501da4f5610e64a8644df92773e1aba559d1c542a84aacea9b37d469aa9da8a7" // graalvm 23.0.2 (夹具)

	// semeruNew 是 semeru 新格式包的旁路 (夹具实测, CRLF 结尾)。
	semeruNew = sumA + "  ibm-semeru-open-jdk_x64_windows_21.0.13.0.zip\r\n"
	// semeruOld 是 semeru 旧格式包的旁路 (legacy 测试实测, 没有尾换行)。
	semeruOld = sumB + "  ibm-semeru-open-jdk_x64_windows_21.0.5_11_openj9-0.48.0.zip"
	// dragonwellReal 的第二列是内部构建路径, 与发布的资产名对不上 (legacy 测试实测原文)。
	dragonwellReal = sumC + "  target/windows/x64/dragonwell/OpenJDK21U-jdk_x64_windows_dragonwell_2026-09-01-07-46.zip\n"
	// microsoftRespin 是重发包的旁路 (夹具实测): 文件名是 microsoft-jdk-21.0.13.1-1-windows-x64.zip,
	// 第二列却是不带重发序号的 CDN 文件名, 也没有尾换行。
	microsoftRespin = "206e1fff36e6651cf3317901f185b66e755b4a4cbac916260b3595444deb5452  microsoft-jdk-21.0.13.1-windows-x64.zip"
	// temurinReal 是 temurin 8 线的旁路 (夹具实测)。
	temurinReal = "debea8cf24b93b6c34ec06bd4d85f4bc3b710d596419acbce25928e88e2805d0  OpenJDK8U-jdk_x64_windows_hotspot_8u352b08.zip\n"
	// konaReal / konaReal8 是 kona 的 BSD md5 旁路 (legacy 测试实测)。
	konaReal  = "MD5 (TencentKona-21.0.13.0.3.b1_jdk_windows-x86_64_signed.zip) = " + md5A + "\n"
	konaReal8 = "MD5 (TencentKona8.0.28.b1_jdk_windows-x86_64_8u512_signed.zip) = " + md5B + "\n"
	// konaAbsPath / konaDotPath 的文件名带目录前缀 (夹具实测: kona 的 .md5 是在 mac 上手工生成的)。
	konaAbsPath = "MD5 (/Users/wxiang/Downloads/8.0.22/TencentKona8.0.21.b1_jdk_windows-x86_64_8u442_signed.zip) = 85c65bab29ecd78065e1a63258c226ec\n"
	konaDotPath = "MD5 (./TencentKona8.0.23.b1_jdk_windows-x86_64_8u462_signed.zip) = 6198eaa8b20c35ddfee80515e09aae07\n"

	// htmlPage 是镜像站对不存在的路径回的 200 + text/html (父任务 design C9)。
	htmlPage = "<!DOCTYPE html>\n<html>\n<head><title>mirror</title></head>\n<body>404 Not Found</body>\n</html>\n"
)

// validSample 是一条应当解析成功的样本。
type validSample struct {
	name, body string
	filename   string // 传给 Parse 的文件名
	want       string
}

// errSample 是一条应当解析失败的样本。
type errSample struct {
	name, body, filename string
	wantErr              string // 错误信息应包含的片段
	notIn                string // 错误信息不应包含的内容 (二进制正文不原样打印)
}

// tolerance 是套在一段有效正文外面的容错形态, 每条有效样本都逐一套一遍。
var tolerance = []struct {
	name string
	wrap func(string) string
}{
	{"原样", func(b string) string { return b }},
	{"首尾空白", func(b string) string { return "\n \t" + b + " \r\n\t\n" }},
	{"UTF-8 BOM", func(b string) string { return "\ufeff" + b }},
	{"CRLF 换行", func(b string) string {
		return strings.ReplaceAll(strings.TrimRight(b, "\r\n"), "\n", "\r\n") + "\r\n"
	}},
	{"无尾换行", func(b string) string { return strings.TrimRight(b, "\r\n") }},
}

// runValid 对每条有效样本逐一套上容错形态, 断言 Parse 成功且值正确。single 为 true 表示样本都是单条记录,
// 额外用空文件名再解析一遍: 单条记录不靠文件名定位, 给不给都对。
func runValid(t *testing.T, format Format, samples []validSample, single bool) {
	t.Helper()
	for _, s := range samples {
		filenames := []string{s.filename}
		if single {
			filenames = append(filenames, "")
		}
		for _, tol := range tolerance {
			for _, filename := range filenames {
				t.Run(s.name+"/"+tol.name, func(t *testing.T) {
					got, err := Parse(format, tol.wrap(s.body), filename)
					if err != nil {
						t.Fatalf("Parse(%s, 文件名 %q) 出错: %v", format, filename, err)
					}
					if got != s.want {
						t.Errorf("Parse(%s, 文件名 %q) = %q, want %q", format, filename, got, s.want)
					}
				})
			}
		}
	}
}

// runErr 对每条失败样本断言: 报错, 类别是 ErrBadSource, 信息说明期望与现象。
func runErr(t *testing.T, format Format, samples []errSample) {
	t.Helper()
	for _, s := range samples {
		t.Run(s.name, func(t *testing.T) {
			got, err := Parse(format, s.body, s.filename)
			if err == nil {
				t.Fatalf("Parse(%s) = %q, 期望报错", format, got)
			}
			if !errors.Is(err, ErrBadSource) {
				t.Errorf("错误类别应为 ErrBadSource, 实际: %v", err)
			}
			if !strings.Contains(err.Error(), s.wantErr) {
				t.Errorf("错误信息应包含 %q, 实际: %v", s.wantErr, err)
			}
			if s.notIn != "" && strings.Contains(err.Error(), s.notIn) {
				t.Errorf("错误信息不该原样打印二进制正文 %q, 实际: %v", s.notIn, err)
			}
		})
	}
}

func TestParseSHA256Sum(t *testing.T) {
	runValid(t, SHA256Sum, []validSample{
		{"semeru 新格式实测 (CRLF)", semeruNew, "ibm-semeru-open-jdk_x64_windows_21.0.13.0.zip", sumA},
		{"semeru 旧格式实测 (无尾换行)", semeruOld, "ibm-semeru-open-jdk_x64_windows_21.0.5_11_openj9-0.48.0.zip", sumB},
		// 第二列与文件名对不上也接受: 恰一条记录不要求文件名匹配
		{"dragonwell 实测: 第二列是内部构建路径", dragonwellReal, "Alibaba_Dragonwell_Standard_21.0.12.0.12.8_x64_windows.zip", sumC},
		{"microsoft 重发包实测: 第二列是不带序号的 CDN 文件名", microsoftRespin, "microsoft-jdk-21.0.13.1-1-windows-x64.zip", "206e1fff36e6651cf3317901f185b66e755b4a4cbac916260b3595444deb5452"},
		{"temurin 实测", temurinReal, "OpenJDK8U-jdk_x64_windows_hotspot_8u352b08.zip", "debea8cf24b93b6c34ec06bd4d85f4bc3b710d596419acbce25928e88e2805d0"},
		{"大写 hex 归一为小写", strings.ToUpper(sumA) + "  x.zip", "x.zip", sumA},
		{"二进制模式标记: <hex> *<文件名>", sumA + " *x.zip", "x.zip", sumA},
		{"二进制模式标记 (coreutils 旧版): <hex>*<文件名>", sumA + "*x.zip", "x.zip", sumA},
		{"制表符分隔", sumA + "\tx.zip", "x.zip", sumA},
		{"文件名含空格", sumA + "  My JDK (x64).zip", "My JDK (x64).zip", sumA},
		{"只有校验和没有文件名", sumA, "", sumA},
	}, true)

	runErr(t, SHA256Sum, []errSample{
		{"长度 62 不是 64", sumA[:62] + "  x.zip", "x.zip", "长度 62 不是 64", ""},
		{"长度 66 不是 64", sumA + "ab" + "  x.zip", "x.zip", "长度 66 不是 64", ""},
		{"字母表不对 (含 g-z)", strings.Replace(sumA, "e", "g", 1) + "  x.zip", "x.zip", `"` + strings.Replace(sumA, "e", "g", 1) + `" 不是十六进制`, ""},
		{"字母表不对 (md5 长度)", md5A + "  x.zip", "x.zip", "长度 32 不是 64", ""},
		{"只有文件名没有校验和", "  x.zip", "x.zip", `"x.zip" 不是十六进制`, ""},
		{"空内容", "", "", "内容为空", ""},
		{"只有空白", " \r\n\t\n", "", "内容为空", ""},
		{"HTML 错误页不是 sha256sum", htmlPage, "x.zip", `不是 sha256sum 格式 (期望 "<hex>  <文件名>")`, ""},
		{"HTML 错误页点明是 HTML", htmlPage, "x.zip", "HTML 页面", ""},
		{"二进制正文不原样打印", "PK\x03\x04\x00\x00\x08\x00", "x.zip", "二进制内容", "PK"},
		{"UTF-8 控制字符视为二进制", "\x00\x01\x02", "", "二进制内容", "\x00"},
		{"不可见字符 (双向控制符) 视为二进制", "\u202e" + sumA + "  x.zip", "x.zip", "二进制内容", "\u202e"},
		{"认不出的内容过长: 引用时截断", strings.Repeat("g", 100) + "  x.zip", "x.zip", `"` + strings.Repeat("g", 80) + `…" 不是十六进制`, strings.Repeat("g", 81)},
	})
}

func TestParseSHA256SumMultiLine(t *testing.T) {
	const (
		lineA = sumA + "  a.zip\n"
		lineB = sumB + "  b.zip\n"
		lineC = sumC + "  ./c.zip\n"
	)
	runValid(t, SHA256Sum, []validSample{
		{"恰一条记录, 夹着空行", "\n\n" + lineA + "\n  \n", "对不上的文件名", sumA},
		{"多于一条: 按文件名命中第二条", lineA + lineB, "b.zip", sumB},
		{"多于一条: 记录里的名字带目录前缀, 去掉目录后命中", lineA + lineC, "c.zip", sumC},
		{"多于一条: 文件名含空格", lineA + sumB + "  My JDK (x64).zip\n", "My JDK (x64).zip", sumB},
		{"多于一条: 同名同值重复", lineA + sumA + "  a.zip\n", "a.zip", sumA},
		{"多于一条: 二进制模式标记下按文件名命中", lineA + sumB + " *b.zip\n", "b.zip", sumB},
	}, false)
	runErr(t, SHA256Sum, []errSample{
		{"多于一条: 匹配不到, 不取第一条", lineA + lineB, "c.zip", `有 2 条记录 (a.zip, b.zip), 没有 "c.zip"`, ""},
		{"多于一条: 不会把要找的文件名去掉目录再匹配", lineA + sumC + "  d.zip\n", "./d.zip", `没有 "./d.zip"`, ""},
		{"多于一条: 没给文件名, 无法确定取哪一条", lineA + lineB, "", "但没有给出文件名, 无法确定取哪一条", ""},
		{"多于一条: 同名不同值", lineA + lineB[:len(lineB)-len("b.zip\n")] + "a.zip\n", "a.zip", `"a.zip" 在 sha256sum 文件里出现 2 次, 校验和不一致`, ""},
		{"多于一条: 夹着认不出的行", lineA + "# 下面的记录有问题\n" + lineB, "b.zip", "第 2 行", ""},
		{"多于一条: 记录名单最多列 4 个", lineA + lineB + lineC + sumC + "  d.zip\n" + sumB + " e.zip\n", "f.zip", "等共 5 条", ""},

		// 恰一条有效记录、旁边还有认不出的内容: 报错, 不能把认不出的行当噪声丢掉后按"恰一条"取值
		{"恰一条有效记录 + 一行认不出的内容: 报错 (文件名对得上也不取)", lineA + "junk\n", "a.zip", "第 2 行", ""},
		{"恰一条有效记录 + 一行认不出的内容: 认不出的行在前", "junk\n" + lineA, "a.zip", "第 1 行", ""},

		// 错误信息里列举的文件名来自远端正文, 同样不原样打印、不无界
		{"记录里的文件名是二进制: 不原样打印", lineA + sumB + "  \x00\x01\x02.zip\n", "c.zip",
			fmt.Sprintf(`有 2 条记录 (a.zip, 二进制内容 (%d 字节)), 没有 "c.zip"`, len("\x00\x01\x02.zip")), "\x00"},
		{"记录里的文件名含不可见字符: 按二进制内容处理", lineA + sumB + "  \u202eevil.zip\n", "c.zip",
			fmt.Sprintf("(a.zip, 二进制内容 (%d 字节))", len("\u202eevil.zip")), "\u202e"},
		{"记录里的文件名过长: 截断", lineA + sumB + "  " + strings.Repeat("x", 200) + "\n", "c.zip",
			"(a.zip, " + strings.Repeat("x", 80) + `…), 没有 "c.zip"`, strings.Repeat("x", 81)},
	})
}

func TestParseBSDMD5(t *testing.T) {
	runValid(t, BSDMD5, []validSample{
		{"kona 21 线实测", konaReal, "TencentKona-21.0.13.0.3.b1_jdk_windows-x86_64_signed.zip", md5A},
		{"kona 8 线实测", konaReal8, "TencentKona8.0.28.b1_jdk_windows-x86_64_8u512_signed.zip", md5B},
		{"kona 实测: 文件名带绝对路径", konaAbsPath, "TencentKona8.0.21.b1_jdk_windows-x86_64_8u442_signed.zip", "85c65bab29ecd78065e1a63258c226ec"},
		{"kona 实测: 文件名带 ./ 前缀", konaDotPath, "TencentKona8.0.23.b1_jdk_windows-x86_64_8u462_signed.zip", "6198eaa8b20c35ddfee80515e09aae07"},
		{"大写 hex 归一为小写", "MD5 (x.zip) = " + strings.ToUpper(md5A), "x.zip", md5A},
		{"关键字小写", "md5 (x.zip) = " + md5A, "x.zip", md5A},
		{"等号两侧没有空格", "MD5 (x.zip)=" + md5A, "x.zip", md5A},
		{"文件名含空格与括号", "MD5 (My JDK (x64).zip) = " + md5A, "My JDK (x64).zip", md5A},
		{"文件名以 * 开头 (BSD 格式没有二进制模式标记, * 是文件名的一部分)", "MD5 (*x.zip) = " + md5A, "*x.zip", md5A},
	}, true)

	runErr(t, BSDMD5, []errSample{
		{"裸 hex 不是 BSD 格式", md5A + "  x.zip", "x.zip", `不是 bsd-md5 格式 (期望 "MD5 (<文件名>) = <hex>")`, ""},
		{"空内容", "", "", "内容为空", ""},
		{"垃圾内容", "not a checksum file", "", "不是 bsd-md5 格式", ""},
		{"等号后不是 32 位 hex", "MD5 (x.zip) = zzzz", "x.zip", `"zzzz" 不是十六进制`, ""},
		{"长度 31 不是 32", "MD5 (x.zip) = " + md5A[:31], "x.zip", "长度 31 不是 32", ""},
		{"长度 33 不是 32", "MD5 (x.zip) = " + md5A + "a", "x.zip", "长度 33 不是 32", ""},
		{"sha256 的长度不是 32", "MD5 (x.zip) = " + sumA, "x.zip", "长度 64 不是 32", ""},
		{"等号后没有校验和", "MD5 (x.zip) =", "x.zip", "校验和缺失", ""},
		{"校验和后面还有别的内容", "MD5 (x.zip) = " + md5A + " extra", "x.zip", "第 1 行实际是", ""},
		{"HTML 错误页点明是 HTML", htmlPage, "x.zip", "HTML 页面", ""},
	})
}

func TestParseBSDMD5MultiLine(t *testing.T) {
	const (
		lineA = "MD5 (a.zip) = " + md5A + "\n"
		lineB = "MD5 (./b.zip) = " + md5B + "\n"
	)
	runValid(t, BSDMD5, []validSample{
		{"恰一条记录, 文件名对不上也接受", "\n" + lineA + "\n", "对不上的文件名", md5A},
		{"多于一条: 按文件名命中第二条 (记录里的名字带目录)", lineA + lineB, "b.zip", md5B},
		{"多于一条: 文件名以 * 开头, 按字面匹配", lineA + "MD5 (*b.zip) = " + md5B + "\n", "*b.zip", md5B},
		{"多于一条: 同名同值重复", lineA + lineA, "a.zip", md5A},
	}, false)
	runErr(t, BSDMD5, []errSample{
		{"多于一条: 匹配不到, 不取第一条", lineA + lineB, "c.zip", `有 2 条记录 (a.zip, ./b.zip), 没有 "c.zip"`, ""},
		{"多于一条: 没给文件名, 无法确定取哪一条", lineA + lineB, "", "但没有给出文件名, 无法确定取哪一条", ""},
		{"多于一条: 同名不同值", lineA + "MD5 (a.zip) = " + md5B + "\n", "a.zip", `"a.zip" 在 bsd-md5 文件里出现 2 次, 校验和不一致`, ""},
		// 恰一条有效记录、旁边还有认不出的内容: 报错, 不能把认不出的行当噪声丢掉后按"恰一条"取值
		{"恰一条有效记录 + 一行认不出的内容: 报错 (文件名对得上也不取)", lineA + "junk\n", "a.zip", "第 2 行实际是", ""},
		{"恰一条有效记录 + 一行别的格式的记录 (md5sum 写法)", lineA + md5A + "  a.zip\n", "a.zip", "第 2 行实际是", ""},
	})
}

func TestParseBareHex(t *testing.T) {
	runValid(t, BareHex, []validSample{
		{"graalvm 实测 (无尾换行)", bare, "graalvm-jdk-23.0.2_windows-x64_bin.zip", bare},
		{"大写 hex 归一为小写", strings.ToUpper(bare), "", bare},
		{"兼容 <hex> <文件名> 的单行写法 (legacy graalvm 解析器的既有容错)", bare + "  graalvm-jdk-23.0.2_windows-x64_bin.zip", "", bare},
		{"兼容 <hex> <文件名> 的单行写法: 文件名含空格", bare + "  My JDK (x64).zip", "My JDK (x64).zip", bare},
		{"兼容制表符分隔的文件名", bare + "\tgraalvm-jdk-23.0.2_windows-x64_bin.zip", "", bare},
		{"兼容二进制模式标记 <hex> *<文件名>", bare + " *x.zip", "", bare},
		{"兼容二进制模式标记 <hex>*<文件名>", bare + "*x.zip", "", bare},
	}, true)

	runErr(t, BareHex, []errSample{
		{"长度 62 不是 64", bare[:62], "", "长度 62 不是 64", ""},
		{"长度 66 不是 64", bare + "ab", "", "长度 66 不是 64", ""},
		{"字母表不对", "not-a-hash", "", `"not-a-hash" 不是十六进制`, ""},
		{"过短", "abcd", "", "长度 4 不是 64", ""},
		{"空内容", "", "", "内容为空", ""},
		{"只有空白", "   ", "", "内容为空", ""},
		{"两行 hex", bare + "\n" + sumA + "\n", "", "实际有 2 行", ""},
		{"恰一条有效记录 + 一行认不出的内容: 不当成单条记录", bare + "\nSHA256 (x.zip) = " + sumB + "\n", "x.zip", "实际有 2 行", ""},
		{"md5 长度", md5A, "", "长度 32 不是 64", ""},
		{"HTML 错误页点明是 HTML", htmlPage, "", "HTML 页面", ""},
		{"二进制正文不原样打印", "PK\x03\x04\x00\x00\x08\x00\x00", "", "二进制内容", "PK"},
	})
}

// TestParseUnknownFormat 校验格式取值不在三种之列时不带来源类别: 那是调用方的声明有误。
func TestParseUnknownFormat(t *testing.T) {
	for _, format := range []Format{"", "md5sum", "sha256"} {
		got, err := Parse(format, sumA, "")
		if err == nil {
			t.Fatalf("Parse(%q) = %q, 期望报错", format, got)
		}
		if !strings.Contains(err.Error(), "未知的校验和文件格式") {
			t.Errorf("Parse(%q) 的错误 = %v, 应说明格式未知", format, err)
		}
		if errors.Is(err, ErrBadSource) || errors.Is(err, ErrUnavailable) {
			t.Errorf("Parse(%q) 的错误 %v 不该带来源类别 (不是来源的问题)", format, err)
		}
	}
}

// TestParseErrorMessages 抽查几条完整的错误信息: 说明期望的格式与实际现象。
func TestParseErrorMessages(t *testing.T) {
	tests := []struct {
		format  Format
		body    string
		wantSub []string
	}{
		{SHA256Sum, sumA[:62] + "  x.zip", []string{`不是 sha256sum 格式`, `"<hex>  <文件名>"`, "第 1 行的校验和长度 62 不是 64"}},
		{BSDMD5, md5A + "  x.zip", []string{"不是 bsd-md5 格式", `"MD5 (<文件名>) = <hex>"`, `第 1 行实际是 "`}},
		{BareHex, "abcd", []string{"不是 bare-hex 格式", "整个文件只有一个 <hex>", "长度 4 不是 64"}},
		{SHA256Sum, htmlPage, []string{"HTML 页面", "这个地址大概不是校验和文件"}},
		{SHA256Sum, "PK\x03\x04", []string{"二进制内容"}},
	}
	for _, tt := range tests {
		_, err := Parse(tt.format, tt.body, "x.zip")
		if err == nil {
			t.Fatalf("Parse(%s) 期望报错", tt.format)
		}
		t.Logf("Parse(%s) 的错误: %v", tt.format, err)
		for _, want := range tt.wantSub {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Parse(%s) 的错误 = %v, 应包含 %q", tt.format, err, want)
			}
		}
	}
}
