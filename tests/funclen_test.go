package tests

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFunctionLengths(t *testing.T) {
	// Each existing exception must shrink along with its function.
	limits := map[string]int{
		"internal/api/stream.go *Server.readClient":   63,
		"internal/browse/login.go *Service.typeLogin": 61,
		"internal/browser/hold.go *tab.wantsHold":     62,
		"internal/chats/manager.go *Manager.spawnFor": 56,
		"internal/cli/cli.go Main":                    56,
		"internal/cli/schedules.go addSchedule":       59,
		"internal/daemon/tools.go *tools.ServeHTTP":   69,
		"internal/replica/http.go *Node.Handler":      69,
		"internal/replica/node.go *Node.List":         56,
		"internal/replica/sync.go *Sync.round":        56,
		"internal/tui/keys.go *Model.globalKey":       59,
		"internal/tui/keys.go *Model.submit":          56,
		"internal/tui/keys.go *Model.localCommand":    57,
		"internal/tui/stream.go *Model.onEvent":       58,
		"internal/tui/update.go *Model.update":        66,
		"internal/tui/update.go *Model.open":          59,
	}
	if err := checkLengths(os.DirFS(".."), limits); err != nil {
		t.Fatal(err)
	}
}

func checkLengths(tree fs.FS, limits map[string]int) error {
	var problems []error
	err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor" || d.Name() == "node_modules") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := fs.ReadFile(tree, path)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil || ast.IsGenerated(file) {
			return err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			lines := fset.PositionFor(fn.End(), false).Line - fset.PositionFor(fn.Pos(), false).Line + 1
			if lines > 55 {
				problems = append(problems, checkException(path, fn, lines, limits))
			}
		}
		return nil
	})
	for name := range limits {
		problems = append(problems, fmt.Errorf("remove unused length exception for %s", name))
	}
	return errors.Join(append(problems, err)...)
}

func checkException(path string, fn *ast.FuncDecl, lines int, limits map[string]int) error {
	name := fn.Name.Name
	if fn.Recv != nil {
		name = types.ExprString(fn.Recv.List[0].Type) + "." + name
	}
	key := path + " " + name
	limit := limits[key]
	delete(limits, key)
	switch {
	case limit == lines:
		return nil
	case limit == 0:
		limit = 55
	case lines < limit:
		return fmt.Errorf("%s: lower exception to %d lines", key, lines)
	}
	return fmt.Errorf("%s: %d lines exceeds limit of %d", key, lines, limit)
}

func TestFunctionLengthLimit(t *testing.T) {
	for _, tc := range []struct {
		lines, exception int
		wantFailure      bool
	}{
		{55, 0, false},
		{56, 0, true},
		{56, 56, false},
		{57, 56, true},
		{56, 57, true}, // Lower the exception.
		{55, 56, true}, // Remove the obsolete exception.
	} {
		src := "package example\nfunc long() {\n" + strings.Repeat("work()\n", tc.lines-2) + "}\n"
		files := fstest.MapFS{"example.go": {Data: []byte(src)}}
		limits := map[string]int{}
		if tc.exception > 0 {
			limits["example.go long"] = tc.exception
		}
		if failed := checkLengths(files, limits) != nil; failed != tc.wantFailure {
			t.Errorf("%d lines with exception %d: failed = %t", tc.lines, tc.exception, failed)
		}
	}
}
