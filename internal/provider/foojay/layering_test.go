//go:build !parity

package foojay

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// TestLayering 守住 design §1 的不变量里能在包内断言的部分:
//   - 规则层三个文件 (model.go / profiles.go / merge.go) 不导入 internal/provider、internal/checksum、net/http;
//   - 非测试文件里, 对 internal/provider 与 internal/checksum 的导入只出现在 adapter.go;
//   - 网络代码 (net/http) 只出现在 client.go;
//   - 没有 init 函数, 没有对 provider.Register 的调用 (注册属于 M2, legacy 适配器仍占着同名)。
//
// "go list -deps . 不含本包与 internal/checksum" 不在这里: 那是 main 的依赖图, 由全量验证的命令核对。
// 带 parity 标签的文件 (现网采集) 不在本断言之内, 所以本文件不参与带标签的编译。
func TestLayering(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读取包目录: %v", err)
	}
	ruleLayer := map[string]bool{"model.go": true, "profiles.go": true, "merge.go": true}
	seen := map[string]bool{}
	for _, f := range files {
		name := f.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		seen[name] = true
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			switch {
			case ruleLayer[name] && (strings.HasPrefix(path, "jvm/internal/provider") || path == "jvm/internal/checksum" || path == "net/http"):
				t.Errorf("规则层的 %s 导入了 %q: 规则层必须不过网、不导入 internal/provider 与 internal/checksum", name, path)
			case (strings.HasPrefix(path, "jvm/internal/provider") || path == "jvm/internal/checksum") && name != "adapter.go":
				t.Errorf("%s 导入了 %q: 这两个包只能由 adapter.go 导入", name, path)
			case path == "net/http" && name != "client.go":
				t.Errorf("%s 导入了 net/http: 网络代码只能出现在 client.go", name)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x.Name.Name == "init" && x.Recv == nil {
					t.Errorf("%s 里有 init 函数: 本包靠 NewAdapter 显式建实例, 不自注册", name)
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "provider" && sel.Sel.Name == "Register" {
						t.Errorf("%s 调用了 provider.Register: 注册属于 M2 (legacy 适配器仍占着同名)", name)
					}
				}
			}
			return true
		})
	}
	for _, name := range []string{"model.go", "profiles.go", "merge.go", "client.go", "adapter.go"} {
		if !seen[name] {
			t.Errorf("包目录里没有 %s", name)
		}
	}
}
