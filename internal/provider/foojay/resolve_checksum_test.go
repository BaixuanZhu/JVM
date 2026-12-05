package foojay

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"jvm/internal/checksum"
)

// 校验和来源链的表测 (AC4): 四种来源各自的命中与未命中, P1 的三类错误各自的去向。直接调
// resolveChecksum, 取数能力全部用假实现 (spyDeps), 不经 HTTP; 经适配器与 HTTP 的那条路在
// adapter_resolve_test.go。

// 表测用的校验和: 前三个是实测值 (kona 21.0.11 / kona 8.0.26 的官方索引条目、corretto 21.0.13.1.2 的
// 官方索引条目), 最后一个是空内容的 md5。
const (
	sumA   = "ca272ae1c7361c6a996264bc7c1c1080a719c8c062662fc6bd45c50cb4044309"
	sumB   = "37d3a7bee43435ebe034a7d38813c35fd38f64979aa82f5c053872d9beb056dd"
	sumC   = "e91d8d38fe7af1e13ddde5c65d6c0cdd62d68fe091e9003464f5b45c422fb683"
	sumMD5 = "d41d8cd98f00b204e9800998ecf8427e"
)

// unavailable 造一个"来源取不到"的失败 (P1 的第一类: 网络、非 2xx)。
func unavailable(what string) error {
	return fmt.Errorf("%w: 获取 %s 失败: HTTP 404", checksum.ErrUnavailable, what)
}

// badSource 造一个"来源异常"的失败 (P1 的第二类: 超上限、解析不了)。
func badSource(what string) error {
	return fmt.Errorf("%w: 解析 %s 失败: 不是 sha256sum 格式", checksum.ErrBadSource, what)
}

// spyDeps 是记下每次调用的假取数能力: 各函数字段为 nil 时按"取不到"应答。
type spyDeps struct {
	fetch    func(url string, format checksumFormat, filename string) (string, error)
	corretto func(arch string, major int) (string, string, bool, error)
	kona     func(version, filename string) (string, bool, error)

	fetchCalls    []string // "地址|格式|文件名"
	correttoCalls []string // "架构|大版本"
	konaCalls     []string // "版本|文件名"
}

func (s *spyDeps) deps() checksumDeps {
	return checksumDeps{
		fetch: func(u string, format checksumFormat, filename string) (string, error) {
			s.fetchCalls = append(s.fetchCalls, u+"|"+string(format)+"|"+filename)
			if s.fetch != nil {
				return s.fetch(u, format, filename)
			}
			return "", unavailable(u)
		},
		corretto: func(arch string, major int) (string, string, bool, error) {
			s.correttoCalls = append(s.correttoCalls, fmt.Sprintf("%s|%d", arch, major))
			if s.corretto != nil {
				return s.corretto(arch, major)
			}
			return "", "", false, nil
		},
		kona: func(version, filename string) (string, bool, error) {
			s.konaCalls = append(s.konaCalls, version+"|"+filename)
			if s.kona != nil {
				return s.kona(version, filename)
			}
			return "", false, nil
		},
	}
}

// mkEntry 造一个来源链求值用的 entry (名字、文件名、大版本)。
func mkEntry(name, filename string, major int) entry {
	return entry{Package: Package{ID: "id-" + name, Filename: filename, MajorVersion: major}, Name: name, Major: major}
}

// TestAdapterChecksumChain 把 design §4 的表逐条落成用例。
func TestAdapterChecksumChain(t *testing.T) {
	const cdn = "https://cdn.example/"
	zulu := mkEntry("17.0.18+8", "zulu17.64.15-ca-jdk17.0.18-win_x64.zip", 17)
	liberica := mkEntry("17.0.21.1+5", "bellsoft-jdk17.0.21.1+5-windows-amd64.zip", 17)
	microsoft := mkEntry("21.0.13.1-1", "microsoft-jdk-21.0.13.1-1-windows-x64.zip", 21)
	semeru := mkEntry("21.0.10.1", "ibm-semeru-open-jdk_x64_windows_21.0.10.1.zip", 21)
	dragonwell := mkEntry("21.0.13.1.14.2", "Alibaba_Dragonwell_Standard_21.0.13.1.14.2_x64_windows.zip", 21)
	kona := mkEntry("17.0.4.b2", "TencentKona-17.0.4.b2_jdk_windows-x86_64_signed.zip", 17)
	corretto := mkEntry("21.0.13.1.2", "amazon-corretto-21.0.13.1.2-windows-x64-jdk.zip", 21)
	sumURI, semeruZip, dragonwellZip, konaMD5 := cdn+"x.sha256sum.txt", cdn+"semeru.zip", cdn+"dragonwell.zip", cdn+"TencentKona-17.0.4.md5"

	// tolerant2 是"声明了容忍、来源链有两节"的 profile (形如 corretto 之外又多一节旁路), 用来区分
	// 「未命中」与「取不到」: 索引取不到时试旁路, 旁路也没取到才轮到"容忍适不适用"。
	tolerant2 := &profile{Name: "x", TolerateMissingChecksum: true, Checksum: []checksumSource{
		{Kind: checksumIndex, Index: indexCorretto, Algo: "sha256"}, {Kind: checksumURI, Format: formatSHA256Sum, Algo: "sha256"},
	}}

	cases := []struct {
		name        string
		p           *profile
		e           entry
		d           Detail
		deps        *spyDeps
		wantAlgo    string
		wantSum     string
		wantSource  string
		wantMissing bool
		wantErrs    []error // 用 errors.Is 逐个核对
		wantMsg     string  // 应出现在错误里的片段
	}{
		{"容忍的 profile: 索引取不到, 试下一节旁路命中", tolerant2, corretto, Detail{ChecksumURI: sumURI},
			&spyDeps{corretto: func(string, int) (string, string, bool, error) { return "", "", false, unavailable("索引") },
				fetch: func(string, checksumFormat, string) (string, error) { return sumA, nil }},
			"sha256", sumA, "uri", false, nil, ""},
		{"容忍的 profile: 索引未命中, 旁路取不到: 容忍不适用, 报错", tolerant2, corretto, Detail{ChecksumURI: sumURI},
			&spyDeps{},
			"", "", "", false, []error{errNoChecksum}, "有来源取不到, 不能当作「没有校验和」放行: index: 官方索引里没有 windows/x64 的 jdk 21 条目; uri: 旁路文件 " + sumURI + " 取不到: "},
		{"容忍的 profile: 索引取不到, 旁路缺失: 容忍不适用, 报错", tolerant2, corretto, Detail{},
			&spyDeps{corretto: func(string, int) (string, string, bool, error) { return "", "", false, unavailable("索引") }},
			"", "", "", false, []error{errNoChecksum}, "有来源取不到"},
		{"容忍的 profile: 索引未命中, 旁路也缺失: 每一节都明确未命中, 容忍", tolerant2, corretto, Detail{}, &spyDeps{},
			"", "", "", true, nil, ""},

		// ---- inline ----
		{"内联命中: 值转小写, 算法取 profile 的声明", profileOf("zulu"), zulu,
			Detail{Checksum: strings.ToUpper(sumA), ChecksumType: "sha256"}, &spyDeps{},
			"sha256", sumA, "inline", false, nil, ""},
		{"内联算法大小写不敏感, 没写类型也接受", profileOf("zulu"), zulu,
			Detail{Checksum: sumA, ChecksumType: "SHA256"}, &spyDeps{},
			"sha256", sumA, "inline", false, nil, ""},
		{"内联缺失: zulu 容忍, missing", profileOf("zulu"), zulu, Detail{}, &spyDeps{},
			"", "", "", true, nil, ""},
		{"内联缺失: liberica 不容忍, 报错并列出试过的来源", profileOf("liberica"), liberica, Detail{}, &spyDeps{},
			"", "", "", false, []error{errNoChecksum}, "拿不到 liberica 17.0.21.1+5 的校验和: 来源链上都没有 (inline: foojay 没给内联校验和)"},
		{"内联算法与声明不符: 来源异常, 立即报错", profileOf("liberica"), liberica,
			Detail{Checksum: sumA, ChecksumType: "sha256"}, &spyDeps{},
			"", "", "", false, []error{errChecksumSource, errInlineChecksumAlgo}, "foojay 给的内联校验和算法是 sha256, profile 声明的是 sha1"},

		// ---- uri ----
		{"uri 命中: 地址取 checksum_uri, 文件名取列表项", profileOf("microsoft"), microsoft,
			Detail{ChecksumURI: sumURI}, &spyDeps{fetch: func(string, checksumFormat, string) (string, error) { return sumA, nil }},
			"sha256", sumA, "uri", false, nil, ""},
		{"uri 缺失: 算落空, 不取数", profileOf("microsoft"), microsoft, Detail{}, &spyDeps{},
			"", "", "", false, []error{errNoChecksum}, "(uri: checksum_uri 缺失)"},
		{"uri 取不到 (404): 落空并记进最终错误", profileOf("microsoft"), microsoft,
			Detail{ChecksumURI: sumURI}, &spyDeps{},
			"", "", "", false, []error{errNoChecksum}, "uri: 旁路文件 " + sumURI + " 取不到: "},
		{"uri 取不到后试下一节: sidecar 命中", profileOf("semeru"), semeru,
			Detail{ChecksumURI: sumURI, DirectDownloadURI: semeruZip},
			&spyDeps{fetch: func(u string, _ checksumFormat, _ string) (string, error) {
				if u == sumURI {
					return "", unavailable(u)
				}
				return sumB, nil
			}},
			"sha256", sumB, "sidecar", false, nil, ""},
		{"旁路内容异常: 立即报错, 不再试后面的节", profileOf("semeru"), semeru,
			Detail{ChecksumURI: sumURI, DirectDownloadURI: semeruZip},
			&spyDeps{fetch: func(u string, _ checksumFormat, _ string) (string, error) { return "", badSource(u) }},
			"", "", "", false, []error{errChecksumSource, checksum.ErrBadSource}, "旁路文件内容异常, 不降级到别的来源 (uri: " + sumURI + ")"},
		{"不带类别的错误 (格式声明不合法): 同样立即报错", profileOf("semeru"), semeru,
			Detail{ChecksumURI: sumURI, DirectDownloadURI: semeruZip},
			&spyDeps{fetch: func(string, checksumFormat, string) (string, error) {
				return "", errors.New(`未知的校验和文件格式 "foo"`)
			}},
			"", "", "", false, []error{errChecksumSource}, "旁路文件取数出错, 不降级到别的来源 (uri: " + sumURI + "): 未知的校验和文件格式 \"foo\""},

		// ---- sidecar ----
		{"sidecar 命中: 地址是直链加后缀", profileOf("dragonwell"), dragonwell,
			Detail{DirectDownloadURI: dragonwellZip},
			&spyDeps{fetch: func(string, checksumFormat, string) (string, error) { return sumA, nil }},
			"sha256", sumA, "sidecar", false, nil, ""},
		{"sidecar 直链缺失: 算落空", profileOf("dragonwell"), dragonwell, Detail{}, &spyDeps{},
			"", "", "", false, []error{errNoChecksum}, "(sidecar: 直链缺失, 拼不出旁路地址)"},

		// ---- index: corretto ----
		{"corretto 索引命中: 按架构与大版本查, 资源文件名相符", profileOf("corretto"), corretto,
			Detail{}, &spyDeps{corretto: func(string, int) (string, string, bool, error) { return sumC, corretto.Filename, true, nil }},
			"sha256", sumC, "index", false, nil, ""},
		{"corretto 索引里没有: 每一节都明确未命中, 容忍, missing", profileOf("corretto"), corretto, Detail{}, &spyDeps{},
			"", "", "", true, nil, ""},
		{"corretto 索引的资源是别的包 (历史版本): 算未命中, 容忍", profileOf("corretto"), corretto,
			Detail{}, &spyDeps{corretto: func(string, int) (string, string, bool, error) {
				return sumC, "amazon-corretto-21.0.14.1.1-windows-x64-jdk.zip", true, nil
			}},
			"", "", "", true, nil, ""},
		{"corretto 索引取不到: 容忍不适用, 报错并列出取不到的来源", profileOf("corretto"), corretto, Detail{}, &spyDeps{corretto: func(string, int) (string, string, bool, error) {
			return "", "", false, unavailable("索引")
		}},
			"", "", "", false, []error{errNoChecksum},
			"拿不到 corretto 21.0.13.1.2 的校验和: 来源链上都没有 (有来源取不到, 不能当作「没有校验和」放行: index: Corretto 官方索引 windows/x64 的 jdk 21 取不到: "},
		{"corretto 索引条目坏了: 来源异常, 立即报错", profileOf("corretto"), corretto, Detail{}, &spyDeps{corretto: func(string, int) (string, string, bool, error) {
			return "", "", false, badSource("索引条目")
		}},
			"", "", "", false, []error{errChecksumSource, checksum.ErrBadSource}, "Corretto 官方索引内容异常, 不降级到别的来源"},

		// ---- index: kona ----
		{"kona 索引命中: 版本去掉 .bN, 文件名取列表项", profileOf("kona"), kona,
			Detail{}, &spyDeps{kona: func(string, string) (string, bool, error) { return sumA, true, nil }},
			"sha256", sumA, "index", false, nil, ""},
		{"kona 索引里没有: 走 .md5 旁路", profileOf("kona"), kona,
			Detail{ChecksumURI: konaMD5}, &spyDeps{fetch: func(string, checksumFormat, string) (string, error) { return sumMD5, nil }},
			"md5", sumMD5, "uri", false, nil, ""},
		{"kona 索引取不到: 同样走 .md5 旁路", profileOf("kona"), kona,
			Detail{ChecksumURI: konaMD5}, &spyDeps{kona: func(string, string) (string, bool, error) { return "", false, unavailable("索引") }, fetch: func(string, checksumFormat, string) (string, error) {
				return sumMD5, nil
			}},
			"md5", sumMD5, "uri", false, nil, ""},
		{"kona 的 17.0.4: 索引没有, .md5 是整个 JDK (超上限): 立即报错, 不装", profileOf("kona"), kona,
			Detail{ChecksumURI: konaMD5}, &spyDeps{fetch: func(u string, _ checksumFormat, _ string) (string, error) {
				return "", fmt.Errorf("%w: %s 有 206332688 字节, 超过 %d 字节的读取上限", checksum.ErrBadSource, u, checksum.MaxSidecarBytes)
			}},
			"", "", "", false, []error{errChecksumSource, checksum.ErrBadSource}, "旁路文件内容异常"},

		// ---- 声明本身不合法 ----
		{"声明了不认识的来源种类: 立即报错", &profile{Name: "x", Checksum: []checksumSource{{Kind: "telepathy", Algo: "sha256"}}}, corretto, Detail{}, &spyDeps{},
			"", "", "", false, []error{errChecksumSource}, `profile 声明了不认识的校验和来源 (种类 "telepathy"`},
		{"声明了不认识的索引: 立即报错", &profile{Name: "x", Checksum: []checksumSource{{Kind: checksumIndex, Index: "nope", Algo: "sha256"}}}, corretto, Detail{}, &spyDeps{},
			"", "", "", false, []error{errChecksumSource}, `索引 "nope"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := tc.deps.deps()
			algo, sum, source, missing, err := resolveChecksum(tc.p, &tc.e, tc.d, "x64", deps)
			switch {
			case tc.wantErrs != nil:
				if err == nil {
					t.Fatalf("应报错, 实际 algo=%q sum=%q source=%q missing=%v", algo, sum, source, missing)
				}
				for _, want := range tc.wantErrs {
					if !errors.Is(err, want) {
						t.Errorf("错误 %v 应满足 errors.Is(…, %v)", err, want)
					}
				}
				if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
					t.Errorf("错误应含 %q, 实际: %v", tc.wantMsg, err)
				}
			case tc.wantMissing:
				if err != nil || !missing || sum != "" {
					t.Errorf("应 missing, 实际 algo=%q sum=%q source=%q missing=%v err=%v", algo, sum, source, missing, err)
				}
			default:
				if err != nil || missing {
					t.Fatalf("应取到, 实际 missing=%v err=%v", missing, err)
				}
				if algo != tc.wantAlgo || sum != tc.wantSum || source != tc.wantSource {
					t.Errorf("= (%q, %q, %q), want (%q, %q, %q)", algo, sum, source, tc.wantAlgo, tc.wantSum, tc.wantSource)
				}
			}
		})
	}

	// 取数参数逐项核对 (上面只看了结果)。
	t.Run("取数参数", func(t *testing.T) {
		s := &spyDeps{fetch: func(string, checksumFormat, string) (string, error) { return sumA, nil }}
		_, _, _, _, _ = resolveChecksum(profileOf("microsoft"), &microsoft, Detail{ChecksumURI: sumURI}, "x64", s.deps())
		if want := []string{sumURI + "|sha256sum|" + microsoft.Filename}; !slicesEqual(s.fetchCalls, want) {
			t.Errorf("uri 的取数参数 = %v, want %v", s.fetchCalls, want)
		}
		s = &spyDeps{fetch: func(string, checksumFormat, string) (string, error) { return sumA, nil }}
		_, _, _, _, _ = resolveChecksum(profileOf("dragonwell"), &dragonwell, Detail{DirectDownloadURI: dragonwellZip}, "x64", s.deps())
		if want := []string{dragonwellZip + ".sha256.txt|sha256sum|" + dragonwell.Filename}; !slicesEqual(s.fetchCalls, want) {
			t.Errorf("sidecar 的取数参数 = %v, want %v", s.fetchCalls, want)
		}
		s = &spyDeps{corretto: func(string, int) (string, string, bool, error) { return sumC, corretto.Filename, true, nil }}
		_, _, _, _, _ = resolveChecksum(profileOf("corretto"), &corretto, Detail{}, "aarch64", s.deps())
		if want := []string{"aarch64|21"}; !slicesEqual(s.correttoCalls, want) {
			t.Errorf("corretto 索引的查找键 = %v, want %v", s.correttoCalls, want)
		}
		s = &spyDeps{kona: func(string, string) (string, bool, error) { return sumA, true, nil }}
		_, _, _, _, _ = resolveChecksum(profileOf("kona"), &kona, Detail{}, "x64", s.deps())
		if want := []string{"17.0.4|" + kona.Filename}; !slicesEqual(s.konaCalls, want) {
			t.Errorf("kona 索引的查找键 = %v, want %v (版本去掉 .bN)", s.konaCalls, want)
		}
		// b1 的重建包名字不带后缀, 版本键原样。
		s = &spyDeps{kona: func(string, string) (string, bool, error) { return sumA, true, nil }}
		b1 := mkEntry("21.0.13.1", "TencentKona-21.0.13.1.b1_jdk_windows-x86_64_signed.zip", 21)
		_, _, _, _, _ = resolveChecksum(profileOf("kona"), &b1, Detail{}, "x64", s.deps())
		if want := []string{"21.0.13.1|" + b1.Filename}; !slicesEqual(s.konaCalls, want) {
			t.Errorf("kona 索引的查找键 = %v, want %v", s.konaCalls, want)
		}
		// 来源异常之后没有再取后面的节。
		s = &spyDeps{corretto: func(string, int) (string, string, bool, error) { return "", "", false, badSource("索引条目") }}
		_, _, _, _, _ = resolveChecksum(&profile{Name: "x", Checksum: []checksumSource{
			{Kind: checksumIndex, Index: indexCorretto, Algo: "sha256"}, {Kind: checksumURI, Format: formatSHA256Sum, Algo: "sha256"},
		}}, &corretto, Detail{ChecksumURI: sumURI}, "x64", s.deps())
		if len(s.fetchCalls) != 0 {
			t.Errorf("索引条目坏了之后不该再取旁路, 实际取了 %v", s.fetchCalls)
		}
	})
}

// slicesEqual 报告两个字符串切片逐项相等。
func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestAdapterFormatConstants 守住"直接转型"的前提: 来源链把 profile 的 checksumFormat 转成
// internal/checksum 的 Format, 两边常量必须逐字相同。
func TestAdapterFormatConstants(t *testing.T) {
	if checksum.Format(formatSHA256Sum) != checksum.SHA256Sum || checksum.Format(formatBSDMD5) != checksum.BSDMD5 || checksum.Format(formatBareHex) != checksum.BareHex {
		t.Errorf("checksumFormat 与 checksum.Format 的常量不一致: %q / %q / %q", formatSHA256Sum, formatBSDMD5, formatBareHex)
	}
}
