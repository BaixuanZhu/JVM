package checksum

// 错误链的检查: 包装错误时类别 (哨兵) 与底层原因都留在链上——调用方既能用 errors.Is 认出"取不到 / 异常",
// 也能用 errors.As 拿到底层错误 (JSON 的语法错误、连接错误)。

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestErrorsKeepClassAndCause(t *testing.T) {
	t.Run("索引的 JSON 语法错误", func(t *testing.T) {
		var syntaxErr *json.SyntaxError
		if _, err := ParseCorrettoIndex([]byte("not json")); !errors.Is(err, ErrBadSource) || !errors.As(err, &syntaxErr) {
			t.Errorf("ParseCorrettoIndex 的错误 = %v, 应同时带 ErrBadSource 与 *json.SyntaxError", err)
		}
		if _, err := ParseKonaIndex([]byte("not json")); !errors.Is(err, ErrBadSource) || !errors.As(err, &syntaxErr) {
			t.Errorf("ParseKonaIndex 的错误 = %v, 应同时带 ErrBadSource 与 *json.SyntaxError", err)
		}
	})
	t.Run("索引的字段类型不对", func(t *testing.T) {
		var typeErr *json.UnmarshalTypeError
		if _, err := ParseCorrettoIndex([]byte(`{"windows": []}`)); !errors.Is(err, ErrBadSource) || !errors.As(err, &typeErr) {
			t.Errorf("ParseCorrettoIndex 的错误 = %v, 应同时带 ErrBadSource 与 *json.UnmarshalTypeError", err)
		}
		if _, err := ParseKonaIndex([]byte(`{"21": "x"}`)); !errors.Is(err, ErrBadSource) || !errors.As(err, &typeErr) {
			t.Errorf("ParseKonaIndex 的错误 = %v, 应同时带 ErrBadSource 与 *json.UnmarshalTypeError", err)
		}
	})
	t.Run("旁路取数的连接错误", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		target := srv.URL + "/x.zip.sha256sum.txt"
		srv.Close() // 关掉服务器: 连接被拒
		var opErr *net.OpError
		if _, err := Fetch(http.DefaultClient, target, SHA256Sum, ""); !errors.Is(err, ErrUnavailable) || !errors.As(err, &opErr) {
			t.Errorf("Fetch 的错误 = %v, 应同时带 ErrUnavailable 与 *net.OpError", err)
		}
	})
	t.Run("两个类别互不混淆", func(t *testing.T) {
		if errors.Is(ErrUnavailable, ErrBadSource) || errors.Is(ErrBadSource, ErrUnavailable) {
			t.Error("ErrUnavailable 与 ErrBadSource 应是两个独立的哨兵")
		}
	})
}
