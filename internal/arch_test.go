package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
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

// TestExternalDependencies restricts dependencies to the Windows system API
// package and, in the installer only, a TOML parser.
func TestExternalDependencies(t *testing.T) {
	goMod, err := os.ReadFile(filepath.Join("..", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(goMod), "\n") {
		trimmed := strings.TrimSpace(line)
		allowed := trimmed == "require golang.org/x/sys v0.35.0" || trimmed == "require github.com/BurntSushi/toml v1.6.0"
		if strings.HasPrefix(trimmed, "require ") && !allowed || trimmed == "require (" {
			t.Fatalf("go.mod contains external require directive: %q", trimmed)
		}
	}

	const project = "hypercompact/"
	for _, root := range []string{"../cmd", "../internal", "../skills"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".go" {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				dep, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				firstSeg, _, _ := strings.Cut(dep, "/")
				if strings.Contains(firstSeg, ".") && !strings.HasPrefix(dep, project) && dep != "golang.org/x/sys/windows" &&
					!(dep == "github.com/BurntSushi/toml" && strings.HasPrefix(filepath.ToSlash(path), "../internal/adapters/installer/")) {
					t.Errorf("%s imports external package %q", path, dep)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
