//go:build !parity

package foojay

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jvm/internal/app"
	"jvm/internal/provider"
)

// TestLayering 守住 design §1 的不变量里能在包内断言的部分:
//   - 规则层三个文件 (model.go / profiles.go / merge.go) 不导入 internal/provider、internal/checksum、net/http;
//   - 非测试文件里, 对 internal/provider 与 internal/checksum 的导入只出现在 adapter.go 与 register.go;
//   - 网络代码 (net/http) 只出现在 client.go;
//   - init 函数与对 provider.Register 的调用只出现在 register.go (注册是它的全部职责: 只建实例, 不发请求)。
//
// "go list -deps . 不含本包与 internal/checksum" 已不成立 (切换之后 main 依赖本包), 那是 main 的依赖图,
// 由全量验证的命令核对。带 parity 标签的文件不在本断言之内, 所以本文件不参与带标签的编译。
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
			case (strings.HasPrefix(path, "jvm/internal/provider") || path == "jvm/internal/checksum") && name != "adapter.go" && name != "register.go":
				t.Errorf("%s 导入了 %q: 这两个包只能由 adapter.go 与 register.go 导入", name, path)
			case path == "net/http" && name != "client.go":
				t.Errorf("%s 导入了 net/http: 网络代码只能出现在 client.go", name)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				if x.Name.Name == "init" && x.Recv == nil && name != "register.go" {
					t.Errorf("%s 里有 init 函数: 注册 (以及它需要的 init) 只属于 register.go", name)
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
					if id, ok := sel.X.(*ast.Ident); ok && id.Name == "provider" && sel.Sel.Name == "Register" && name != "register.go" {
						t.Errorf("%s 调用了 provider.Register: 注册只属于 register.go", name)
					}
				}
			}
			return true
		})
	}
	for _, name := range []string{"model.go", "profiles.go", "merge.go", "client.go", "adapter.go", "register.go"} {
		if !seen[name] {
			t.Errorf("包目录里没有 %s", name)
		}
	}
}

// TestRegisteredNames 守住注册表里的发行版名: 每张 profile 一个, 与切换之前一致 (目录前缀与 distro@ 语法不变)。
// 包的 init 已经注册过, 这里只核对。
func TestRegisteredNames(t *testing.T) {
	var want []string
	for _, p := range profiles {
		want = append(want, p.Name)
	}
	got := []string{}
	for _, p := range provider.All() {
		got = append(got, p.Name())
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("注册表里的发行版 = %v, want %v", got, want)
	}
	if _, err := provider.Get(app.DefaultDistro); err != nil {
		t.Fatalf("默认发行版 %s 应已注册: %v", app.DefaultDistro, err)
	}
}
