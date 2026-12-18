package main

import (
	"bytes"
	"encoding/json"
	"errors"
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
	"jvm/internal/config"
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

type failAllTransport struct{}

func (failAllTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	fmt.Fprintf(os.Stderr, "OFFLINE_VIOLATION: %s\n", req.URL.String())
	return nil, fmt.Errorf("严禁联网: %s", req.URL.String())
}

// TestHelperUpdateNoticeMain 是供包 main 端到端测试调起的子进程入口:
// 在独立进程内运行真实的 main(), 避免包级变量 (paths.Root 等) 串扰。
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
	if sep < 0 {
		t.Fatalf("缺少参数分隔符 --: %v", os.Args)
	}

	if os.Getenv("GO_WANT_UPDATE_CHECK_TTY") == "1" {
		stderrIsTerminal = func() bool { return true }
	}

	if os.Getenv("GO_WANT_ZERO_NETWORK") == "1" {
		app.HTTPClient = &http.Client{Transport: failAllTransport{}}
		app.Version = "0.18.0"
		os.Args = append([]string{"jvm"}, os.Args[sep+1:]...)
		main()
		os.Exit(0)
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
				if len(got.Checks) != 14 {
					t.Fatalf("doctor --json 检查项数量 = %d, want 14: %q", len(got.Checks), stdout)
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
				"GO_WANT_UPDATE_CHECK_TTY":     "1",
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

// TestCommandTableDrift 守卫权威命令表 app.Commands()、main.go 路由表与
// usageText() 帮助文本三者保持严格一致, 防止新增或修改命令时各处漂移。
func TestCommandTableDrift(t *testing.T) {
	cmds := app.Commands()
	handlers := commandHandlers()

	if len(cmds) != len(handlers) {
		t.Fatalf("命令表数量 (%d) 与路由表数量 (%d) 不一致", len(cmds), len(handlers))
	}
	for _, c := range cmds {
		if handlers[c.Name] == nil {
			t.Errorf("命令 %q 在 app.Commands() 中存在, 但 main.go commandHandlers() 缺失对应处理函数", c.Name)
		}
	}

	helpOut := usageText()
	for _, c := range cmds {
		if c.Hidden {
			continue
		}
		if !strings.Contains(helpOut, "  "+c.Name) {
			t.Errorf("帮助文本缺失命令 %q:\n%s", c.Name, helpOut)
		}
		if len(c.Aliases) > 0 {
			aliasForm := c.Name + ", " + strings.Join(c.Aliases, ", ")
			if !strings.Contains(helpOut, aliasForm) {
				t.Errorf("帮助文本应包含命令别名写法 %q:\n%s", aliasForm, helpOut)
			}
		}
		if !strings.Contains(helpOut, c.Summary) {
			t.Errorf("帮助文本缺失命令 %q 的摘要 %q", c.Name, c.Summary)
		}
	}
}

// TestUnknownCommand_CLI 端到端验证未知命令的 stderr did-you-mean 输出、
// 退出码 1 与不倒出整屏帮助; 并验证 help / 无参 / ls / remove 别名路由正常。
func TestUnknownCommand_CLI(t *testing.T) {
	runCLI := func(t *testing.T, args ...string) (code int, stdout, stderr string) {
		t.Helper()
		home := prepareIsolatedHome(t)
		// 把检查时间设在当下, 测试未知命令/帮助链路时不触发更新检查逻辑。
		fresh := fmt.Sprintf(`{"last":%q}`, time.Now().UTC().Format(time.RFC3339))
		if err := os.WriteFile(filepath.Join(home, "update-check.json"), []byte(fresh), 0o644); err != nil {
			t.Fatal(err)
		}

		cmdArgs := append([]string{"-test.run=^TestHelperUpdateNoticeMain$", "--"}, args...)
		cmd := exec.Command(os.Args[0], cmdArgs...)
		cmd.Env = withTestEnv(os.Environ(), map[string]string{
			"JVM_HOME":                     home,
			"JVM_NO_BOOTSTRAP":             "1",
			"JVM_ARCH":                     "x64",
			"GO_WANT_UPDATE_NOTICE_HELPER": "1",
		})
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		if err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("子进程异常错误: %v", err)
			}
			code = exitErr.ExitCode()
		}
		return code, outBuf.String(), errBuf.String()
	}

	t.Run("近似命令给出建议且不整屏帮助", func(t *testing.T) {
		cases := []struct {
			input   string
			suggest string
		}{
			{"instal", "jvm install"},
			{"unistall", "jvm uninstall"},
			{"lst", "jvm list"},
			{"updat", "jvm update"},
		}
		for _, tc := range cases {
			code, stdout, stderr := runCLI(t, tc.input)
			if code != 1 {
				t.Errorf("%q exit code = %d, want 1", tc.input, code)
			}
			if stdout != "" {
				t.Errorf("%q stdout 应为空, got %q", tc.input, stdout)
			}
			if !strings.Contains(stderr, "未知命令: "+tc.input) {
				t.Errorf("%q stderr 缺少未知命令首行: %q", tc.input, stderr)
			}
			if !strings.Contains(stderr, "你是不是想: "+tc.suggest) {
				t.Errorf("%q stderr 缺少建议 %q: %q", tc.input, tc.suggest, stderr)
			}
			if !strings.Contains(stderr, "运行 jvm help 查看全部命令") {
				t.Errorf("%q stderr 缺少 jvm help 引导: %q", tc.input, stderr)
			}
			if strings.Contains(stderr, "示例:") || strings.Contains(stderr, "用法:") {
				t.Errorf("%q 不应倒出整屏帮助: %q", tc.input, stderr)
			}
		}
	})

	t.Run("无近似命令省略建议行且不整屏帮助", func(t *testing.T) {
		for _, in := range []string{"zzzz", "which", "i"} {
			code, stdout, stderr := runCLI(t, in)
			if code != 1 {
				t.Errorf("%q exit code = %d, want 1", in, code)
			}
			if stdout != "" {
				t.Errorf("%q stdout 应为空, got %q", in, stdout)
			}
			if strings.Contains(stderr, "你是不是想") {
				t.Errorf("%q 不应给出误导建议: %q", in, stderr)
			}
			if !strings.Contains(stderr, "未知命令: "+in) || !strings.Contains(stderr, "运行 jvm help 查看全部命令") {
				t.Errorf("%q stderr 格式不符: %q", in, stderr)
			}
		}
	})

	t.Run("无参与 help 仍打印完整帮助含别名", func(t *testing.T) {
		for _, args := range [][]string{{}, {"help"}} {
			code, stdout, stderr := runCLI(t, args...)
			if code != 0 {
				t.Errorf("args=%v exit code = %d, want 0 (stderr=%q)", args, code, stderr)
			}
			if !strings.Contains(stdout, "list, ls") || !strings.Contains(stdout, "uninstall, rm, remove") {
				t.Errorf("args=%v 完整帮助应含 ls/rm/remove 别名:\n%s", args, stdout)
			}
			if !strings.Contains(stdout, "示例:") {
				t.Errorf("args=%v 完整帮助应含示例段落:\n%s", args, stdout)
			}
		}
	})

	t.Run("别名路由 ls 与 remove 可正常识别", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, "ls", "--json")
		if code != 0 || !strings.Contains(stdout, `"temurin-21.0.5+11"`) {
			t.Errorf("ls 别名路由失败: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		// remove 无参由 cmd.Uninstall 校验参数退出 1, 但绝不报 "未知命令"
		code, _, stderr = runCLI(t, "remove")
		if code != 1 || strings.Contains(stderr, "未知命令") {
			t.Errorf("remove 别名未被识别为 uninstall: code=%d stderr=%q", code, stderr)
		}
	})
}

// TestSubcommandHelp_CLI 验证所有子命令 -h/--help 与 jvm help <命令> 输出各自用法、
// 退出码 0、零网络 (连带绕过过期的更新检查), 且不破坏 -- 之后参数与既有标志。
func TestSubcommandHelp_CLI(t *testing.T) {
	runZeroNet := func(t *testing.T, expiredCheck bool, args ...string) (code int, stdout, stderr string) {
		t.Helper()
		home := prepareIsolatedHome(t)
		ts := time.Now().UTC().Format(time.RFC3339)
		if expiredCheck {
			ts = "2020-01-01T00:00:00Z"
		}
		if err := os.WriteFile(filepath.Join(home, "update-check.json"), []byte(fmt.Sprintf(`{"last":%q}`, ts)), 0o644); err != nil {
			t.Fatal(err)
		}

		cmdArgs := append([]string{"-test.run=^TestHelperUpdateNoticeMain$", "--"}, args...)
		cmd := exec.Command(os.Args[0], cmdArgs...)
		cmd.Env = withTestEnv(os.Environ(), map[string]string{
			"JVM_HOME":                     home,
			"JVM_NO_BOOTSTRAP":             "1",
			"JVM_ARCH":                     "x64",
			"GO_WANT_UPDATE_NOTICE_HELPER": "1",
			"GO_WANT_ZERO_NETWORK":         "1",
		})
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		err := cmd.Run()
		if err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("子进程异常错误: %v", err)
			}
			code = exitErr.ExitCode()
		}
		return code, outBuf.String(), errBuf.String()
	}

	t.Run("遍历全部子命令 -h / --help / help", func(t *testing.T) {
		for _, c := range app.Commands() {
			for _, args := range [][]string{
				{c.Name, "-h"},
				{c.Name, "--help"},
				{"help", c.Name},
			} {
				// 即便 update-check.json 已过期也绝不发更新检查请求
				code, stdout, stderr := runZeroNet(t, true, args...)
				if code != 0 {
					t.Errorf("args=%v exit=%d stderr=%q", args, code, stderr)
				}
				if stderr != "" {
					t.Errorf("args=%v 不应产生任何 stderr (含更新检查/联网错误), got %q", args, stderr)
				}
				if !strings.Contains(stdout, "jvm "+c.Name) || !strings.Contains(stdout, "用法:") {
					t.Errorf("args=%v stdout 未包含命令 %q 用法:\n%s", args, c.Name, stdout)
				}
			}
		}
	})

	t.Run("help 未知命令走建议路径退出 1", func(t *testing.T) {
		for _, args := range [][]string{{"help", "instal"}, {"instal", "--help"}} {
			code, stdout, stderr := runZeroNet(t, true, args...)
			if code != 1 || stdout != "" {
				t.Errorf("args=%v code=%d stdout=%q, want code=1 empty stdout", args, code, stdout)
			}
			if !strings.Contains(stderr, "你是不是想: jvm install") {
				t.Errorf("args=%v stderr 应含建议: %q", args, stderr)
			}
		}
	})

	t.Run("exec 的 -- 之后 --help 透传给子命令", func(t *testing.T) {
		code, stdout, stderr := runZeroNet(t, false, "exec", "21", "--", "cmd", "/c", "echo", "--help")
		if code != 0 {
			t.Fatalf("exec exit=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		if strings.TrimSpace(stdout) != "--help" {
			t.Errorf("exec 透传输出 = %q, want --help", stdout)
		}
	})

	t.Run("既有标志 doctor -j 与 use --auto 不受影响", func(t *testing.T) {
		code, stdout, stderr := runZeroNet(t, false, "doctor", "-j")
		if code != 0 || !strings.Contains(stdout, `"checks"`) || stderr != "" {
			t.Errorf("doctor -j 异常: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		code, stdout, stderr = runZeroNet(t, false, "use", "--auto")
		if code != 0 || stdout != "" || stderr != "" {
			t.Errorf("use --auto (无 rc 静默) 异常: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})

	t.Run("use --session 无集成环境给出 CMD 引导报错", func(t *testing.T) {
		code, _, stderr := runZeroNet(t, false, "use", "17", "--session")
		if code == 0 || !strings.Contains(stderr, "CMD 请用 jvm exec") {
			t.Errorf("应报错引导 jvm exec: code=%d stderr=%q", code, stderr)
		}
		code, _, stderr = runZeroNet(t, false, "use", "--reset")
		if code == 0 || !strings.Contains(stderr, "shell 集成") {
			t.Errorf("use --reset 无集成应报错: code=%d stderr=%q", code, stderr)
		}
	})

	t.Run("doctor --strict 存在问题时返回退出码 1 且 --json 输出纯净", func(t *testing.T) {
		code, stdout, stderr := runZeroNet(t, false, "doctor", "--strict")
		if code != 1 || stderr != "" || !strings.Contains(stdout, "发现") {
			t.Errorf("doctor --strict: code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		code, stdout, stderr = runZeroNet(t, false, "doctor", "--strict", "--json")
		if code != 1 || stderr != "" {
			t.Errorf("doctor --strict --json: code=%d stderr=%q stdout=%q", code, stderr, stdout)
		}
		var rep struct {
			OK     bool `json:"ok"`
			Checks []struct {
				Name string `json:"name"`
			} `json:"checks"`
		}
		if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
			t.Fatalf("stdout 非合法 JSON: %v\n%q", err, stdout)
		}
		if rep.OK || len(rep.Checks) == 0 {
			t.Errorf("rep 异常: %+v", rep)
		}
	})
}

func TestParseDoctorArgs(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantFix  bool
		wantYes  bool
		wantJSON bool
		wantStr  bool
		wantErr  bool
	}{
		{"无参", nil, false, false, false, false, false},
		{"strict", []string{"--strict"}, false, false, false, true, false},
		{"strict + json", []string{"--strict", "-j"}, false, false, true, true, false},
		{"strict + fix + yes", []string{"--fix", "-y", "--strict"}, true, true, false, true, false},
		{"fix 与 json 互斥", []string{"--fix", "--json"}, false, false, false, false, true},
		{"未知选项报错", []string{"--unknown"}, false, false, false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseDoctorArgs(tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("期望报错, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外报错: %v", err)
			}
			if got.Fix != tt.wantFix || got.AssumeYes != tt.wantYes || got.JSON != tt.wantJSON || got.Strict != tt.wantStr {
				t.Errorf("got %+v, want fix=%v yes=%v json=%v strict=%v",
					got, tt.wantFix, tt.wantYes, tt.wantJSON, tt.wantStr)
			}
		})
	}
}

func TestParseUseArgs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantArg     string
		wantAuto    bool
		wantSession bool
		wantReset   bool
		wantErr     bool
	}{
		{"无参读 rc", nil, "", false, false, false, false},
		{"单版本", []string{"21"}, "21", false, false, false, false},
		{"auto", []string{"--auto"}, "", true, false, false, false},
		{"session 后置", []string{"17", "--session"}, "17", false, true, false, false},
		{"session 前置", []string{"--session", "17"}, "17", false, true, false, false},
		{"session 缺版本交由下游报错", []string{"--session"}, "", false, true, false, false},
		{"reset", []string{"--reset"}, "", false, false, true, false},
		{"reset 带版本报错", []string{"--reset", "17"}, "", false, false, false, true},
		{"互斥报错", []string{"--session", "--reset"}, "", false, false, false, true},
		{"auto 与 session 互斥", []string{"--auto", "--session"}, "", false, false, false, true},
		{"未知选项", []string{"--foo"}, "", false, false, false, true},
		{"多位置参数", []string{"17", "21"}, "", false, false, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			arg, auto, session, reset, err := parseUseArgs(tt.args)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("期望报错, got (%q, %v, %v, %v)", arg, auto, session, reset)
				}
				return
			}
			if err != nil {
				t.Fatalf("意外报错: %v", err)
			}
			if arg != tt.wantArg || auto != tt.wantAuto || session != tt.wantSession || reset != tt.wantReset {
				t.Errorf("got (%q,%v,%v,%v), want (%q,%v,%v,%v)",
					arg, auto, session, reset, tt.wantArg, tt.wantAuto, tt.wantSession, tt.wantReset)
			}
		})
	}
}

func TestShouldRunUpdateCheck(t *testing.T) {
	on := config.Config{UpdateCheck: true}
	off := config.Config{UpdateCheck: false}
	tests := []struct {
		name      string
		cfg       config.Config
		args      []string
		stderrTTY bool
		want      bool
	}{
		{"开启且 TTY + list", on, []string{"list"}, true, true},
		{"开启且 TTY + use 21", on, []string{"use", "21"}, true, true},
		{"关闭配置跳过", off, []string{"list"}, true, false},
		{"非 TTY 跳过", on, []string{"list"}, false, false},
		{"无参用法跳过", on, nil, true, false},
		{"version 与短旗跳过", on, []string{"-v"}, true, false},
		{"help 跳过", on, []string{"help"}, true, false},
		{"home 跳过", on, []string{"home", "21"}, true, false},
		{"exec 跳过", on, []string{"exec", "--", "java"}, true, false},
		{"init 跳过", on, []string{"init", "powershell"}, true, false},
		{"completion 跳过", on, []string{"completion", "bash"}, true, false},
		{"use --auto 跳过", on, []string{"use", "--auto"}, true, false},
		{"未知命令跳过", on, []string{"notacmd"}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldRunUpdateCheck(tt.cfg, tt.args, tt.stderrTTY); got != tt.want {
				t.Errorf("shouldRunUpdateCheck(%+v, %v, %v) = %v, want %v",
					tt.cfg, tt.args, tt.stderrTTY, got, tt.want)
			}
		})
	}
}

func TestUpdateCheckOptOut_CLI(t *testing.T) {
	runOptOut := func(t *testing.T, configToml string, env map[string]string, args ...string) (code int, stdout, stderr string) {
		t.Helper()
		home := prepareIsolatedHome(t)
		if configToml != "" {
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(configToml), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		tsPath := filepath.Join(home, "update-check.json")
		beforeBytes, err := os.ReadFile(tsPath)
		if err != nil {
			t.Fatal(err)
		}

		merged := map[string]string{
			"JVM_HOME":                     home,
			"JVM_NO_BOOTSTRAP":             "1",
			"JVM_ARCH":                     "x64",
			"GO_WANT_UPDATE_NOTICE_HELPER": "1",
			"GO_WANT_ZERO_NETWORK":         "1",
		}
		for k, v := range env {
			merged[k] = v
		}
		cmdArgs := append([]string{"-test.run=^TestHelperUpdateNoticeMain$", "--"}, args...)
		cmd := exec.Command(os.Args[0], cmdArgs...)
		cmd.Env = withTestEnv(os.Environ(), merged)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("子进程错误: %v", err)
			}
			code = ee.ExitCode()
		}
		afterBytes, err := os.ReadFile(tsPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(afterBytes) != string(beforeBytes) {
			t.Errorf("跳过更新检查时不应修改 update-check.json: before=%q after=%q", beforeBytes, afterBytes)
		}
		return code, outBuf.String(), errBuf.String()
	}

	t.Run("config.toml update_check=false 完全跳过", func(t *testing.T) {
		code, _, stderr := runOptOut(t, "update_check = false\n", map[string]string{
			"GO_WANT_UPDATE_CHECK_TTY": "1",
		}, "list", "--json")
		if code != 0 || stderr != "" {
			t.Errorf("关闭后应静默退出 0: code=%d stderr=%q", code, stderr)
		}
	})

	t.Run("JVM_NO_UPDATE_CHECK 环境变量完全跳过", func(t *testing.T) {
		for _, val := range []string{"1", "true"} {
			code, _, stderr := runOptOut(t, "", map[string]string{
				"GO_WANT_UPDATE_CHECK_TTY": "1",
				"JVM_NO_UPDATE_CHECK":      val,
			}, "list", "--json")
			if code != 0 || stderr != "" {
				t.Errorf("JVM_NO_UPDATE_CHECK=%q 应静默退出 0, code=%d stderr=%q", val, code, stderr)
			}
		}
	})

	t.Run("stderr 非交互终端自动跳过", func(t *testing.T) {
		code, _, stderr := runOptOut(t, "", nil, "list", "--json")
		if code != 0 || stderr != "" {
			t.Errorf("非终端 stderr 应跳过更新检查: code=%d stderr=%q", code, stderr)
		}
	})

	t.Run("高频与轻量命令跳过更新检查", func(t *testing.T) {
		cases := [][]string{
			{},
			{"version"},
			{"-v"},
			{"help"},
			{"home"},
			{"exec", "--", "cmd.exe", "/c", "echo", "ok"},
			{"init", "bash"},
			{"completion", "bash"},
			{"use", "--auto"},
		}
		for _, args := range cases {
			code, _, stderr := runOptOut(t, "", map[string]string{
				"GO_WANT_UPDATE_CHECK_TTY": "1",
			}, args...)
			if code != 0 || strings.Contains(stderr, "OFFLINE_VIOLATION") || strings.Contains(stderr, "有新版本") {
				t.Errorf("args=%v 不应触发更新检查: code=%d stderr=%q", args, code, stderr)
			}
		}
	})
}

func TestCurrentShort_CLI(t *testing.T) {
	runCur := func(t *testing.T, home, sessionHome string, args ...string) (code int, stdout, stderr string) {
		t.Helper()
		cmdArgs := append([]string{"-test.run=^TestHelperUpdateNoticeMain$", "--"}, args...)
		cmd := exec.Command(os.Args[0], cmdArgs...)
		cmd.Env = withTestEnv(os.Environ(), map[string]string{
			"JVM_HOME":                     home,
			"JVM_NO_BOOTSTRAP":             "1",
			"JVM_ARCH":                     "x64",
			"JVM_SESSION_HOME":             sessionHome,
			"GO_WANT_UPDATE_NOTICE_HELPER": "1",
			"GO_WANT_ZERO_NETWORK":         "1",
		})
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		if err := cmd.Run(); err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				t.Fatalf("子进程错误: %v", err)
			}
			code = ee.ExitCode()
		}
		return code, outBuf.String(), errBuf.String()
	}

	t.Run("未选版本退出 1 且提示走 stderr", func(t *testing.T) {
		emptyHome := t.TempDir()
		code, stdout, stderr := runCur(t, emptyHome, "", "current", "--short")
		if code != 1 || stdout != "" || !strings.Contains(stderr, "当前没有选中任何版本") {
			t.Errorf("got code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})

	t.Run("已选版本与会话覆盖单行输出且不启动 java", func(t *testing.T) {
		home := prepareIsolatedHome(t)
		code, stdout, stderr := runCur(t, home, "", "current", "--short")
		if code != 0 || stdout != "temurin-21.0.5+11\r\n" && stdout != "temurin-21.0.5+11\n" || stderr != "" {
			t.Errorf("全局 quick: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		sessDir := filepath.Join(home, "versions", "corretto-17.0.14.7.1")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr = runCur(t, home, sessDir, "current", "-s")
		if code != 0 || strings.TrimSpace(stdout) != "corretto-17.0.14.7.1" || stderr != "" {
			t.Errorf("会话 quick: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})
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
