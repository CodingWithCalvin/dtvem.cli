package testutil

import (
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// srcImportPrefix is the import path of the src directory, which this
// test's paths are relative to.
const srcImportPrefix = "github.com/CodingWithCalvin/dtvem.cli/src/"

// rootPackages find the dtvem root from the environment.
var rootPackages = map[string]bool{"internal/config": true, "internal/path": true}

// sourcePackage is what the guard needs to know about one package under src.
type sourcePackage struct {
	imports     []string // packages under src its non-test files import
	testImports []string // packages under src its test files import
	hasTests    bool
	isolated    bool // a test file calls RunIsolated
}

func TestRunIsolated_IsolatesEnvironment(t *testing.T) {
	for _, name := range []string{"DTVEM_ROOT", "XDG_DATA_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(name, "set-by-the-developer")
	}
	home := t.TempDir()

	if err := isolateEnv(home); err != nil {
		t.Fatalf("isolateEnv() error = %v", err)
	}

	for _, name := range []string{"DTVEM_ROOT", "XDG_DATA_HOME"} {
		if value, set := os.LookupEnv(name); set {
			t.Errorf("%s = %q, want it unset", name, value)
		}
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if got := os.Getenv(name); got != home {
			t.Errorf("%s = %q, want %q", name, got, home)
		}
	}
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Errorf("os.UserHomeDir() = %q, %v; want %q", got, err, home)
	}
}

// TestRunIsolated_UsedByEveryPackageThatFindsTheRoot fails for a package
// whose tests can reach internal/config or internal/path, and so the dtvem
// root, without a TestMain that calls RunIsolated.
func TestRunIsolated_UsedByEveryPackageThatFindsTheRoot(t *testing.T) {
	src, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := loadSourcePackages(src)
	if err != nil {
		t.Fatalf("reading packages under %s: %v", src, err)
	}
	if pkgs["internal/config"] == nil {
		t.Fatalf("found no internal/config package under %s", src)
	}

	dirs := make([]string, 0, len(pkgs))
	for dir := range pkgs {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		pkg := pkgs[dir]
		if pkg.hasTests && !pkg.isolated && reachesRoot(pkgs, dir) {
			t.Errorf("src/%s: its tests can reach the dtvem root, but no TestMain calls testutil.RunIsolated", dir)
		}
	}
}

// loadSourcePackages reads the imports of every Go file under src, whatever
// its build constraints, keyed by package directory relative to src.
func loadSourcePackages(src string) (map[string]*sourcePackage, error) {
	pkgs := map[string]*sourcePackage{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}

		rel, err := filepath.Rel(src, filepath.Dir(p))
		if err != nil {
			return err
		}
		dir := filepath.ToSlash(rel)
		pkg := pkgs[dir]
		if pkg == nil {
			pkg = &sourcePackage{}
			pkgs[dir] = pkg
		}

		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, p, data, parser.ImportsOnly)
		if err != nil {
			return err
		}
		isTest := strings.HasSuffix(p, "_test.go")
		for _, spec := range f.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			inSrc, ok := strings.CutPrefix(imp, srcImportPrefix)
			if !ok {
				continue
			}
			if isTest {
				pkg.testImports = append(pkg.testImports, inSrc)
			} else {
				pkg.imports = append(pkg.imports, inSrc)
			}
		}
		if isTest {
			pkg.hasTests = true
			pkg.isolated = pkg.isolated || bytes.Contains(data, []byte("testutil.RunIsolated("))
		}
		return nil
	})
	return pkgs, err
}

// reachesRoot reports whether the tests of the package in dir can reach one
// of rootPackages: the package itself, what its test files import, and
// everything those import in turn.
func reachesRoot(pkgs map[string]*sourcePackage, dir string) bool {
	queue := append([]string{dir}, pkgs[dir].testImports...)
	seen := map[string]bool{}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if seen[next] {
			continue
		}
		seen[next] = true
		if rootPackages[next] {
			return true
		}
		if pkg := pkgs[next]; pkg != nil {
			queue = append(queue, pkg.imports...)
		}
	}
	return false
}
