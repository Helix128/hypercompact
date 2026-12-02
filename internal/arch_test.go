package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInwardDependencies(t *testing.T) {
	const project = "hypercompact/"
	for _, layer := range []string{"domain", "application"} {
		err := filepath.WalkDir(layer, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				dependency, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				switch dependency {
				case "os", "os/exec", "syscall", "net/http":
					t.Errorf("%s imports infrastructure package %q", path, dependency)
				}
				if strings.HasPrefix(dependency, project) &&
					!strings.HasPrefix(dependency, project+"internal/domain/") &&
					!(layer == "application" && strings.HasPrefix(dependency, project+"internal/application/")) {
					t.Errorf("%s imports outer layer %q", path, dependency)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
