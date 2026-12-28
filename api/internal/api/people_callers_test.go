package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestVisibleProjectsCallers: only the three list routes read the projects
// that nothing but their visibility opens. Every other use of a project list
// takes it as "projects this person has a role in", often with no further
// check (docs/spec-personal-spaces.md, "Who can do what").
func TestVisibleProjectsCallers(t *testing.T) {
	callers := map[string][]string{}
	for _, root := range []string{"..", "../../../mcp", "../../../demo", "../../../support"} {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && (sel.Sel.Name == "ListVisibleProjects" || sel.Sel.Name == "visibleProjects") {
						callers[sel.Sel.Name] = append(callers[sel.Sel.Name], fn.Name.Name)
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string][]string{
		"ListVisibleProjects": {"handleProjectList", "visibleProjects"},
		"visibleProjects":     {"handleMe", "handleOrgProjects"},
	} {
		slices.Sort(callers[name])
		if !slices.Equal(callers[name], want) {
			t.Errorf("%s is called by %v, want %v", name, callers[name], want)
		}
	}
}
