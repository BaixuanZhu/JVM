package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jvm/internal/app"
	"jvm/internal/junction"
)

// githubRewriteTransport 把发往 api.github.com 的请求重定向到本地测试服务器,
// 拒绝其他主机以确保离线单测绝不触网。
type githubRewriteTransport struct {
	base http.RoundTripper
	to   *url.URL
}

func (rt githubRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.EqualFold(req.URL.Host, "api.github.com") {
		return nil, fmt.Errorf("离线测试拦截非预期请求: %s", req.URL.String())
	}
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = rt.to.Scheme
	cloned.URL.Host = rt.to.Host
	return rt.base.RoundTrip(cloned)
}

// TestHelperUpdateNoticeMain 是供 TestUpdateNotice_DoesNotPolluteStdout 调起的
// 子进程入口: 在独立进程内运行真实的 main(), 避免包级变量 (paths.Root 等) 串扰。
func TestHelperUpdateNoticeMain(t *testing.T) {
	if os.Getenv("GO_WANT_UPDATE_NOTICE_HELPER") != "1" {
		return
	}

	sep := -1
	for i, a := range os.Args {
		if a == "--" {
			sep = i
			break
		}
	}
	if sep < 0 || sep+1 >= len(os.Args) {
		t.Fatalf("缺少待执行命令参数: %v", os.Args)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v99.9.9"}`))
	}))
	to, err := url.Parse(srv.URL)
	if err != nil {
		srv.Close()
		t.Fatalf("解析 httptest URL 失败: %v", err)
	}

	app.HTTPClient = &http.Client{
		Transport: githubRewriteTransport{base: http.DefaultTransport, to: to},
	}
	app.Version = "0.18.0"
	os.Args = append([]string{"jvm"}, os.Args[sep+1:]...)

	main()
	srv.Close()
	// 提前退出以免 go test 在 main() 之后向 stdout 追加 "PASS"。
	os.Exit(0)
}

// TestUpdateNotice_DoesNotPolluteStdout 验证在更新检查触发并输出新版本提示时,
// list/outdated/available/doctor 的 --json 与 jvm home 的 stdout 均不受提示行污染。
func TestUpdateNotice_DoesNotPolluteStdout(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		checkOut func(t *testing.T, home string, stdout []byte)
	}{
		{
			name: "list --json",
			args: []string{"list", "--json"},
			checkOut: func(t *testing.T, _ string, stdout []byte) {
				var got struct {
					Installed []struct {
						Dir string `json:"dir"`
					} `json:"installed"`
				}
				if err := json.Unmarshal(stdout, &got); err != nil {
					t.Fatalf("list --json stdout 不是合法 JSON: %v\nstdout=%q", err, stdout)
				}
				if len(got.Installed) != 1 || got.Installed[0].Dir != "temurin-21.0.5+11" {
					t.Fatalf("list --json 解析结果异常: %+v", got)
				}
			},
		},
		{
			name: "outdated --json",
			args: []string{"outdated", "--json"},
			checkOut: func(t *testing.T, _ string, stdout []byte) {
				var got struct {
					Groups []struct {
						Distro string `json:"distro"`
						Major  int    `json:"major"`
					} `json:"groups"`
				}
				if err := json.Unmarshal(stdout, &got); err != nil {
					t.Fatalf("outdated --json stdout 不是合法 JSON: %v\nstdout=%q", err, stdout)
				}
				if len(got.Groups) != 1 || got.Groups[0].Distro != "temurin" || got.Groups[0].Major != 21 {
					t.Fatalf("outdated --json 解析结果异常: %+v", got)
				}
			},
		},
		{
			name: "available temurin --json",
			args: []string{"available", "temurin", "--json"},
			checkOut: func(t *testing.T, _ string, stdout []byte) {
				var got struct {
					Distro string `json:"distro"`
					Rows   []struct {
						Major int `json:"major"`
					} `json:"rows"`
				}
				if err := json.Unmarshal(stdout, &got); err != nil {
					t.Fatalf("available --json stdout 不是合法 JSON: %v\nstdout=%q", err, stdout)
				}
				if got.Distro != "temurin" || len(got.Rows) != 1 || got.Rows[0].Major != 21 {
					t.Fatalf("available --json 解析结果异常: %+v", got)
				}
			},
		},
		{
			name: "doctor --json",
			args: []string{"doctor", "--json"},
			checkOut: func(t *testing.T, _ string, stdout []byte) {
				var got struct {
					Checks []struct {
						Name string `json:"name"`
					} `json:"checks"`
				}
				if err := json.Unmarshal(stdout, &got); err != nil {
					t.Fatalf("doctor --json stdout 不是合法 JSON: %v\nstdout=%q", err, stdout)
				}
				if len(got.Checks) == 0 {
					t.Fatalf("doctor --json 未返回任何检查项: %q", stdout)
				}
			},
		},
		{
			name: "home",
			args: []string{"home"},
			checkOut: func(t *testing.T, home string, stdout []byte) {
				want := filepath.Join(home, "current")
				if got := strings.TrimSpace(string(stdout)); got != want {
					t.Fatalf("home stdout = %q, want %q", got, want)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := prepareIsolatedHome(t)

			cmdArgs := append([]string{"-test.run=^TestHelperUpdateNoticeMain$", "--"}, tc.args...)
			cmd := exec.Command(os.Args[0], cmdArgs...)
			cmd.Env = withTestEnv(os.Environ(), map[string]string{
				"JVM_HOME":                     home,
				"JVM_NO_BOOTSTRAP":             "1",
				"JVM_ARCH":                     "x64",
				"GO_WANT_UPDATE_NOTICE_HELPER": "1",
			})

			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("子进程退出失败: %v\nstdout=%q\nstderr=%q", err, stdout.String(), stderr.String())
			}

			if !strings.Contains(stderr.String(), "jvm 有新版本 v99.9.9 (当前 0.18.0), 运行 jvm upgrade 升级") {
				t.Errorf("stderr 应包含更新提示, got %q", stderr.String())
			}
			if strings.Contains(stdout.String(), "jvm 有新版本") {
				t.Errorf("stdout 不应包含更新提示, got %q", stdout.String())
			}
			tc.checkOut(t, home, stdout.Bytes())
		})
	}
}

// prepareIsolatedHome 构建隔离的临时 JVM_HOME: 含过期的 update-check.json、
// 一个已装版本目录与 current junction、以及未过期的 available-cache.json。
func prepareIsolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()

	verDir := filepath.Join(home, "versions", "temurin-21.0.5+11")
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	currentLink := filepath.Join(home, "current")
	if err := junction.Create(currentLink, verDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = junction.Remove(currentLink) })

	if err := os.WriteFile(filepath.Join(home, "update-check.json"), []byte(`{"last":"2020-01-01T00:00:00Z"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	cacheJSON := fmt.Sprintf(`{
  "arch": "x64",
  "tables": {
    "temurin": {
      "saved_at": %q,
      "rows": [{"major": 21, "lts": true}]
    }
  },
  "patches": {
    "temurin@21": {
      "saved_at": %q,
      "latest": "21.0.5+11"
    }
  },
  "groups": {}
}`, nowStr, nowStr)
	if err := os.WriteFile(filepath.Join(home, "available-cache.json"), []byte(cacheJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	return home
}

func withTestEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		k, _, _ := strings.Cut(entry, "=")
		skip := false
		for ok := range overrides {
			if strings.EqualFold(k, ok) {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, entry)
		}
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}
