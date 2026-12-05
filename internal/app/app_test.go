package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseMajorVersion(t *testing.T) {
	tests := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"21", 21, false},
		{"17", 17, false},
		{"11", 11, false},
		{" 17 ", 17, false}, // 前后空格应被 trim
		{"1", 1, false},
		{"0", 0, true},       // 非正整数
		{"-1", 0, true},      // 负数
		{"abc", 0, true},     // 非数字
		{"", 0, true},        // 空
		{"21.0.12", 0, true}, // 非整数 (小数)
	}
	for _, tt := range tests {
		got, err := ParseMajorVersion(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("ParseMajorVersion(%q) 期望出错, 实际 err=nil got=%d", tt.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseMajorVersion(%q) 意料之外错误: %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseMajorVersion(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestUserAgent(t *testing.T) {
	ua := UserAgent()
	if !strings.Contains(ua, "jvm/") {
		t.Errorf("UserAgent() 不含 'jvm/': %q", ua)
	}
	if !strings.Contains(ua, Version) {
		t.Errorf("UserAgent() 不含 Version=%q: got %q", Version, ua)
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int // -1/0/1
	}{
		// 相等
		{"0.6.1", "0.6.1", 0},
		{"21.0.5+11", "21.0.5+11", 0},
		// 主版本号差异
		{"0.6.1", "0.7.0", -1},
		{"1.0.0", "0.9.9", 1},
		// 次版本号差异
		{"0.6.0", "0.6.1", -1},
		{"0.6.2", "0.6.1", 1},
		// 短版本补 0 比较: "1.0" == "1.0.0"
		{"1.0", "1.0.0", 0},
		{"1.0", "1.0.1", -1},
		// 含 build 号 (+N)
		{"21.0.5+11", "21.0.5+12", -1},
		// Microsoft 重发标签 (-N 序号): 比原包新, 且不影响与后续 patch 的比较
		{"21.0.13.1", "21.0.13.1-1", -1},
		{"21.0.13.1-1", "21.0.14", -1},
		// 非法段按 0
		{"1.x.0", "1.0.0", 0},

		// build 号只跟 build 号比, 不与多出来的版本段撞位 (曾经的缺陷: 21.0.13+9 被判为大于 21.0.13.1+2)
		{"21.0.13+9", "21.0.13.1+2", -1},
		{"21.0.13.1+2", "21.0.13+9", 1},
		{"21+35", "21.0.1+12", -1},
		{"17+35", "17.0.0.1", -1},
		{"25.0.4+1", "25.0.4.1", -1},
		{"25.0.5.1+1", "25.0.5+8", 1},
		// 版本段先于 build 号: patch 更大则 build 再小也更新
		{"21.0.13+9", "21.0.14+1", -1},
		// 补丁位位数不同的连续版本
		{"25.0.5", "25.0.5.0.3", -1},
		{"25.0.5.0.3", "25.0.5.1", -1},
		// JDK 8 的无点形式与带 build 的形式
		{"jdk8u514-b01", "jdk8u515-b08", -1},
		{"8u504+1", "8u504", 1},
		// "+" 之后的余段只在前两项相等时决胜, 同样补零
		{"21.0.5+11_openj9-0.48.0", "21.0.5+11_openj9-0.48.1", -1},
		{"21.0.5+11_openj9-0.48", "21.0.5+11_openj9-0.48.0", 0},
		// semeru 过渡期的 sub-build 是已知限制: "_openj9" 里的 9 被切段后排在 sub-build 之前,
		// 21.0.10+7 与 21.0.10+7.1 仍然排反 (与修复前、与 legacy semeru 一致; 两者都已被更新版本超越)
		{"21.0.10+7_openj9-0.57.0", "21.0.10+7.1_openj9-0.57.0", 1},
		// EA 版本: build 号取 "+" 之后的第一段数字, 其后的字母段不参与
		{"28+9-ea-beta", "28+26-ea-beta", -1},
		// 畸形输入不 panic, 按"切段后的数字"处理: "+" 后没有数字时 build 视为 0 (与缺省等价);
		// 第二个 "+" 只是分隔符, 其后的数字进余段
		{"", "", 0},
		{"", "1", -1},
		{"+", "", 0},
		{"1+", "1", 0},
		{"1+", "1+0", 0},
		{"a+b+c", "a+b+c", 0},
		{"1+2+3", "1+2+4", -1},
		{"1+2", "1+2+3", -1},
	}
	for _, tt := range tests {
		got := CompareVersions(tt.a, tt.b)
		// 归一化: 只关心符号
		sign := 0
		if got < 0 {
			sign = -1
		} else if got > 0 {
			sign = 1
		}
		if sign != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, sign, tt.want)
		}
	}
}

func TestLatestGitHubTag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "jvm/") {
			t.Errorf("请求未带正确 User-Agent: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": "v9.9.9"})
	}))
	defer srv.Close()

	tag, err := fetchTag(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("fetchTag 失败: %v", err)
	}
	if tag != "v9.9.9" {
		t.Errorf("got tag %q, want v9.9.9", tag)
	}
}

func TestLatestGitHubTag_NonOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	if _, err := fetchTag(context.Background(), srv.URL); err == nil {
		t.Error("期望 500 响应返回错误, 实际 err=nil")
	}
}
