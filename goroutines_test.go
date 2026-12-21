package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// endsTest are the testing.TB methods that end the test with runtime.Goexit:
// called on a goroutine other than the test's, they end only that goroutine
// (the testing package's FailNow contract).
var endsTest = []string{"Fatal", "Fatalf", "FailNow", "Skip", "Skipf", "SkipNow"}

// No test in the checkout ends the test from a goroutine other than the test's: a
// goroutine reports what went wrong (t.Error, or an error sent back) and
// leaves stopping the test to the test's goroutine.
// The check reads the source: every function a goroutine runs (go, a Go
// method such as sync.WaitGroup.Go, an http.HandlerFunc, time.AfterFunc)
// may not call Fatal, Fatalf, FailNow or a Skip, directly or through a test
// helper of its package or of the test-support packages that does. Helpers
// are matched by name, so a helper that may end the test needs a try
// variant that returns its error.
func TestNoTestEndsFromAnotherGoroutine(t *testing.T) {
	fset := token.NewFileSet()
	type file struct {
		dir string
		ast *ast.File
	}
	var files []file
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != "." && (strings.HasPrefix(name, ".") || slices.Contains([]string{"page", "app", "web", "dist", "node_modules"}, name)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		files = append(files, file{filepath.Dir(path), f})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// the helpers by name: a package's test files', and the test-support
	// packages' for every package
	support := map[string]bool{filepath.Join("internal", "gittest"): true, filepath.Join("internal", "logtest"): true}
	helpers := map[string]map[string][]*ast.BlockStmt{}
	for _, f := range files {
		name := fset.Position(f.ast.Pos()).Filename
		if !strings.HasSuffix(name, "_test.go") && !support[f.dir] {
			continue
		}
		scope := f.dir
		if support[f.dir] {
			scope = ""
		}
		for _, decl := range f.ast.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
				if helpers[scope] == nil {
					helpers[scope] = map[string][]*ast.BlockStmt{}
				}
				helpers[scope][fn.Name.Name] = append(helpers[scope][fn.Name.Name], fn.Body)
			}
		}
	}
	calls := func(n ast.Node, each func(name string, call *ast.CallExpr)) {
		ast.Inspect(n, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				each(fun.Name, call)
			case *ast.SelectorExpr:
				// log.Fatal ends the process, not the test
				if x, ok := fun.X.(*ast.Ident); !ok || x.Name != "log" {
					each(fun.Sel.Name, call)
				}
			}
			return true
		})
	}
	// ends holds, by scope, the helpers that may end the test
	ends := map[string]map[string]bool{}
	ending := func(scope, name string) bool {
		return slices.Contains(endsTest, name) || ends[scope][name] || ends[""][name]
	}
	for changed := true; changed; {
		changed = false
		for scope, byName := range helpers {
			for name, bodies := range byName {
				if ends[scope][name] {
					continue
				}
				for _, body := range bodies {
					found := false
					calls(body, func(callee string, _ *ast.CallExpr) { found = found || ending(scope, callee) })
					if found {
						if ends[scope] == nil {
							ends[scope] = map[string]bool{}
						}
						ends[scope][name], changed = true, true
						break
					}
				}
			}
		}
	}

	for _, f := range files {
		if !strings.HasSuffix(fset.Position(f.ast.Pos()).Filename, "_test.go") {
			continue
		}
		check := func(at token.Pos, how string, n ast.Node) {
			calls(n, func(callee string, call *ast.CallExpr) {
				if ending(f.dir, callee) {
					t.Errorf("%s: %s calls %s at %s, which may end the test off the test's goroutine",
						fset.Position(at), how, callee, fset.Position(call.Pos()))
				}
			})
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.GoStmt:
				check(n.Pos(), "a go statement", n.Call)
			case *ast.CallExpr:
				var name string
				switch fun := n.Fun.(type) {
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				case *ast.Ident:
					name = fun.Name
				}
				if name == "Go" || name == "HandlerFunc" || name == "AfterFunc" {
					for _, arg := range n.Args {
						if lit, ok := arg.(*ast.FuncLit); ok {
							check(n.Pos(), "a function run by "+name, lit.Body)
						}
					}
				}
			}
			return true
		})
	}
}
