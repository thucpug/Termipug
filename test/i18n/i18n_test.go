package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	vietnamese = regexp.MustCompile(`[ăâđêôơưàáảãạằắẳẵặầấẩẫậèéẻẽẹềếểễệìíỉĩịòóỏõọồốổỗộờớởỡợùúủũụừứửữựỳýỷỹỵ]`)
	verb       = regexp.MustCompile(`%(?:\[\d+\])?[-+# 0]*\d*(?:\.\d+)?([a-zA-Z%])`)
)

// TestEverythingIsTranslated reads the source of the app: every Vietnamese
// string must go through T or Error, and must be in en with the same verbs.
func TestEverythingIsTranslated(t *testing.T) {
	root := filepath.Join("..", "..")
	used := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); n == "frontend" || n == "build" || n == "docs" || n == ".git" || n == ".claude" || n == "i18n" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		wrapped := map[ast.Node]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok && len(c.Args) > 0 {
				if s, ok := c.Fun.(*ast.SelectorExpr); ok {
					if p, ok := s.X.(*ast.Ident); ok && p.Name == "i18n" && (s.Sel.Name == "T" || s.Sel.Name == "Error") {
						wrapped[c.Args[0]] = true
						if _, ok := c.Args[0].(*ast.BasicLit); !ok {
							t.Errorf("%s: i18n.%s needs a plain string, so that this test can see it", fset.Position(c.Pos()), s.Sel.Name)
						}
					}
				}
			}
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			switch {
			case wrapped[lit]:
				used[text] = true
				if e, ok := en[text]; !ok {
					t.Errorf("%s: no English for %q", fset.Position(lit.Pos()), text)
				} else if verbs(e) != verbs(text) {
					t.Errorf("%s: %q and %q take different arguments", fset.Position(lit.Pos()), text, e)
				} else if vietnamese.MatchString(strings.ToLower(e)) {
					t.Errorf("%s: %q is not English", fset.Position(lit.Pos()), e)
				}
			case vietnamese.MatchString(strings.ToLower(text)):
				t.Errorf("%s: %q is not wrapped in i18n.T or i18n.Error", fset.Position(lit.Pos()), text)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for k := range en {
		if !used[k] {
			t.Errorf("en has %q, which the code does not use", k)
		}
	}
}

func verbs(s string) string {
	count := map[string]int{}
	for _, m := range verb.FindAllStringSubmatch(s, -1) {
		count[m[1]]++
	}
	out := ""
	for _, v := range []string{"s", "d", "v", "q", "w", "t", "f", "x"} {
		out += v + strconv.Itoa(count[v]) + " "
	}
	return out
}

func TestSwitching(t *testing.T) {
	defer Set(Vietnamese)
	en["Xin chào %s"] = "Hello %s"
	defer delete(en, "Xin chào %s")
	err := Error("Xin chào %s", "pug")
	if err.Error() != "Xin chào pug" {
		t.Fatal(err)
	}
	Set(English)
	if err.Error() != "Hello pug" || T("Chưa dịch") != "Chưa dịch" {
		t.Fatal(err, T("Chưa dịch"))
	}
}
