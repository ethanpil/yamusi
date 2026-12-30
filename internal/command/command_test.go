package command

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

func TestProgramsDontSeeThePassword(t *testing.T) {
	for _, name := range []string{"YAMUSI_PASSWORD", "yamusi_other", "HTTPS_PROXY", "no_proxy"} {
		t.Setenv(name, "secret")
	}
	t.Setenv("KEPT", "yes")
	cmd := New(t.Context(), "program", "argument")
	if !slices.Contains(cmd.Env, "KEPT=yes") {
		t.Error("an unrelated variable is gone")
	}
	for _, variable := range cmd.Env {
		if strings.HasSuffix(variable, "=secret") {
			t.Errorf("the program gets %s", variable)
		}
	}
	if env := cleanEnvironment([]string{"YAMUSI_PASSWORD=secret"}); env == nil || len(env) != 0 {
		t.Errorf("got %#v, but nil would mean the whole environment", env)
	}
}

// Other packages may use os/exec, but not to make a command.
func TestNothingElseStartsPrograms(t *testing.T) {
	makers := map[string][]string{
		"os/exec": {"Command", "CommandContext", "Cmd"},
		"os":      {"StartProcess"},
		"syscall": {"StartProcess", "ForkExec", "Exec"},
	}
	checked := 0
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") ||
				path == filepath.Join(root, "internal", "command", "command.go") {
				return err
			}
			checked++
			files := token.NewFileSet()
			file, err := parser.ParseFile(files, path, nil, 0)
			if err != nil {
				return err
			}
			imported := map[string]string{} // Package paths by the name that the file uses.
			for _, spec := range file.Imports {
				pkg := strings.Trim(spec.Path.Value, `"`)
				name := pkg[strings.LastIndex(pkg, "/")+1:]
				if spec.Name != nil {
					name = spec.Name.Name
				}
				imported[name] = pkg
			}
			// *exec.Cmd is fine as a type, but not as a value that is filled in by hand.
			pointers := map[ast.Expr]bool{}
			ast.Inspect(file, func(node ast.Node) bool {
				if star, ok := node.(*ast.StarExpr); ok {
					pointers[star.X] = true
				}
				use, ok := node.(*ast.SelectorExpr)
				if !ok || pointers[use] {
					return true
				}
				if pkg, ok := use.X.(*ast.Ident); ok && slices.Contains(makers[imported[pkg.Name]], use.Sel.Name) {
					t.Errorf("%s: use command.New instead of %s.%s", files.Position(use.Pos()), pkg.Name, use.Sel.Name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 50 {
		t.Errorf("looked at only %d files", checked)
	}
}
