package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseVersionSpec(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "exact version", content: "22.12.0", want: "22.12.0"},
		{name: "exact version with v prefix", content: "v22.12.0", want: "22.12.0"},
		{name: "major only", content: "22", want: "22"},
		{name: "major and minor", content: "22.12", want: "22.12"},
		{name: "partial with v prefix", content: "v22", want: "22"},
		{name: "trailing newline", content: "22.12.0\n", want: "22.12.0"},
		{name: "CRLF line endings", content: "22.12.0\r\n", want: "22.12.0"},
		{name: "surrounding whitespace", content: "  \t22.12.0  \n", want: "22.12.0"},
		{name: "leading blank lines", content: "\n\n  \n22\n", want: "22"},
		{name: "comment line before version", content: "# pinned for CI\n22.12.0\n", want: "22.12.0"},
		{name: "inline comment", content: "22 # current LTS\n", want: "22"},
		{name: "first version line wins", content: "22.12.0\n20.0.0\n", want: "22.12.0"},
		{name: "first word of the line wins", content: "22.12.0 20.0.0\n", want: "22.12.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseVersionSpec(".node-version", tt.content, versionFiles["node"])
			if err != nil {
				t.Fatalf("parseVersionSpec(%q) unexpected error: %v", tt.content, err)
			}
			if got != tt.want {
				t.Errorf("parseVersionSpec(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestParseVersionSpec_Unsupported(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantValue string
	}{
		{name: "empty file", content: "", wantValue: ""},
		{name: "whitespace only", content: "  \n\t\n", wantValue: ""},
		{name: "comment only", content: "# no version here\n", wantValue: ""},
		{name: "lts alias", content: "lts/*\n", wantValue: "lts/*"},
		{name: "named lts alias", content: "lts/jod", wantValue: "lts/jod"},
		{name: "node alias", content: "node", wantValue: "node"},
		{name: "wildcard minor", content: "22.x", wantValue: "22.x"},
		{name: "too many components", content: "22.12.0.1", wantValue: "22.12.0.1"},
		{name: "empty component", content: "22..1", wantValue: "22..1"},
		{name: "bare v", content: "v", wantValue: "v"},
		{name: "prerelease", content: "23.0.0-rc.1", wantValue: "23.0.0-rc.1"},
		{name: "another runtime's prefix", content: "python-22", wantValue: "python-22"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseVersionSpec(".nvmrc", tt.content, versionFiles["node"])

			var fileErr *VersionFileError
			if !errors.As(err, &fileErr) {
				t.Fatalf("parseVersionSpec(%q) error = %v, want *VersionFileError", tt.content, err)
			}
			if fileErr.Path != ".nvmrc" {
				t.Errorf("VersionFileError.Path = %q, want %q", fileErr.Path, ".nvmrc")
			}
			if fileErr.Value != tt.wantValue {
				t.Errorf("VersionFileError.Value = %q, want %q", fileErr.Value, tt.wantValue)
			}
		})
	}
}

func TestVersionFileError_Message(t *testing.T) {
	alias := (&VersionFileError{Path: ".nvmrc", Value: "lts/*"}).Error()
	if want := `.nvmrc asks for "lts/*": dtvem supports only version numbers (x, x.y or x.y.z)`; alias != want {
		t.Errorf("Error() = %q, want %q", alias, want)
	}

	empty := (&VersionFileError{Path: ".node-version"}).Error()
	if want := ".node-version does not contain a version"; empty != want {
		t.Errorf("Error() = %q, want %q", empty, want)
	}
}

func TestParseVersionSpec_Python(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "exact version", content: "3.12.4\n", want: "3.12.4"},
		{name: "partial version", content: "3.12", want: "3.12"},
		{name: "python- prefix", content: "python-3.12.4", want: "3.12.4"},
		{name: "comment and blank lines", content: "# pinned by uv\n\n3.12.4\n", want: "3.12.4"},
		{name: "first of several versions", content: "3.12.4\n3.11.9\n", want: "3.12.4"},
		{name: "CRLF line endings", content: "3.12.4\r\n", want: "3.12.4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseVersionSpec(".python-version", tt.content, versionFiles["python"])
			if err != nil {
				t.Fatalf("parseVersionSpec(%q) unexpected error: %v", tt.content, err)
			}
			if got != tt.want {
				t.Errorf("parseVersionSpec(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestParseVersionSpec_PythonUnsupported(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantValue string
	}{
		{name: "system", content: "system\n", wantValue: "system"},
		{name: "pyenv-virtualenv pointer", content: "3.10/envs/venv", wantValue: "3.10/envs/venv"},
		{name: "virtualenv name", content: "my-venv", wantValue: "my-venv"},
		{name: "uv implementation request", content: "pypy", wantValue: "pypy"},
		{name: "uv implementation@version request", content: "cpython@3.12", wantValue: "cpython@3.12"},
		{name: "v prefix is not Python's", content: "v3.12.4", wantValue: "v3.12.4"},
		{name: "empty file", content: "\n", wantValue: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseVersionSpec(".python-version", tt.content, versionFiles["python"])

			var fileErr *VersionFileError
			if !errors.As(err, &fileErr) {
				t.Fatalf("parseVersionSpec(%q) error = %v, want *VersionFileError", tt.content, err)
			}
			if fileErr.Value != tt.wantValue {
				t.Errorf("VersionFileError.Value = %q, want %q", fileErr.Value, tt.wantValue)
			}
		})
	}
}

func TestParseVersionSpec_Ruby(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    string
	}{
		{name: "exact version", content: "3.3.6\n", want: "3.3.6"},
		{name: "ruby- prefix", content: "ruby-3.3.6", want: "3.3.6"},
		{name: "partial version", content: "3.3", want: "3.3"},
		{name: "preview", content: "4.0.0-preview2", want: "4.0.0-preview2"},
		{name: "release candidate with ruby- prefix", content: "ruby-3.4.0-rc1", want: "3.4.0-rc1"},
		{name: "comment and blank lines", content: "# CI pin\n\n3.3.6\n", want: "3.3.6"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseVersionSpec(".ruby-version", tt.content, versionFiles["ruby"])
			if err != nil {
				t.Fatalf("parseVersionSpec(%q) unexpected error: %v", tt.content, err)
			}
			if got != tt.want {
				t.Errorf("parseVersionSpec(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestParseVersionSpec_RubyUnsupported(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "JRuby", content: "jruby-9.4.5.0"},
		{name: "TruffleRuby", content: "truffleruby-24.1.0"},
		{name: "engine-only ruby", content: "ruby"},
		{name: "engine-only truffleruby", content: "truffleruby"},
		{name: "system", content: "system"},
		{name: "partial pre-release", content: "4.0-preview2"},
		{name: "unknown pre-release tag", content: "3.4.0-beta1"},
		{name: "pre-release without a number", content: "3.4.0-preview"},
		{name: "old patch level", content: "2.0.0-p648"},
		{name: "v prefix is not Ruby's", content: "v3.3.6"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseVersionSpec(".ruby-version", tt.content, versionFiles["ruby"])

			var fileErr *VersionFileError
			if !errors.As(err, &fileErr) {
				t.Fatalf("parseVersionSpec(%q) error = %v, want *VersionFileError", tt.content, err)
			}
			if fileErr.Value != tt.content {
				t.Errorf("VersionFileError.Value = %q, want %q", fileErr.Value, tt.content)
			}
		})
	}
}

func TestParseVersionSpec_PrereleasesAreRubyOnly(t *testing.T) {
	for _, runtimeName := range []string{"node", "python"} {
		_, err := parseVersionSpec("version-file", "4.0.0-preview2", versionFiles[runtimeName])

		var fileErr *VersionFileError
		if !errors.As(err, &fileErr) {
			t.Errorf("parseVersionSpec(%s rules, pre-release) error = %v, want *VersionFileError", runtimeName, err)
		}
	}
}

func TestParseToolVersion(t *testing.T) {
	tests := []struct {
		name        string
		runtimeName string
		content     string
		want        string
	}{
		{name: "asdf nodejs", runtimeName: "node", content: "nodejs 22.12.0\n", want: "22.12.0"},
		{name: "mise node", runtimeName: "node", content: "node 22\n", want: "22"},
		{name: "node v prefix", runtimeName: "node", content: "nodejs v22.12.0", want: "22.12.0"},
		{name: "python among other tools", runtimeName: "python", content: "golang 1.22.0\npython 3.12.4\nruby 3.3.6\n", want: "3.12.4"},
		{name: "first of several versions", runtimeName: "python", content: "python 3.12.4 3.11.9 system\n", want: "3.12.4"},
		{name: "ruby with inline comment", runtimeName: "ruby", content: "ruby 3.3.6 # This is a comment\n", want: "3.3.6"},
		{name: "ruby preview", runtimeName: "ruby", content: "ruby 4.0.0-preview2", want: "4.0.0-preview2"},
		{name: "tabs, CRLF and comment lines", runtimeName: "node", content: "# tools\r\n\r\nnodejs\t\t22.12.0\r\n", want: "22.12.0"},
		{name: "first line for the runtime wins", runtimeName: "node", content: "nodejs 22.12.0\nnode 20.0.0\n", want: "22.12.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found, err := parseToolVersion(".tool-versions", tt.content, versionFiles[tt.runtimeName])
			if err != nil {
				t.Fatalf("parseToolVersion(%q) unexpected error: %v", tt.content, err)
			}
			if !found {
				t.Fatalf("parseToolVersion(%q) found = false, want true", tt.content)
			}
			if got != tt.want {
				t.Errorf("parseToolVersion(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestParseToolVersion_NoLineForRuntime(t *testing.T) {
	tests := []struct {
		name        string
		runtimeName string
		content     string
	}{
		{name: "empty file", runtimeName: "node", content: ""},
		{name: "only other tools", runtimeName: "node", content: "golang 1.22.0\nterraform 1.7.0\n"},
		{name: "other dtvem runtimes only", runtimeName: "python", content: "nodejs 22.12.0\nruby 3.3.6\n"},
		{name: "commented-out line", runtimeName: "ruby", content: "# ruby 3.3.6\n"},
		{name: "tool name is case-sensitive", runtimeName: "python", content: "Python 3.12.4\n"},
		{name: "tool name must match exactly", runtimeName: "node", content: "nodejs-lts 22.12.0\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found, err := parseToolVersion(".tool-versions", tt.content, versionFiles[tt.runtimeName])
			if err != nil || found || got != "" {
				t.Errorf("parseToolVersion(%q) = (%q, %v, %v), want (\"\", false, nil)", tt.content, got, found, err)
			}
		})
	}
}

func TestParseToolVersion_Unsupported(t *testing.T) {
	tests := []struct {
		name        string
		runtimeName string
		content     string
		wantTool    string
		wantValue   string
	}{
		{name: "system", runtimeName: "python", content: "python system\n", wantTool: "python", wantValue: "system"},
		{name: "ref", runtimeName: "ruby", content: "ruby ref:v3_3_6\n", wantTool: "ruby", wantValue: "ref:v3_3_6"},
		{name: "path", runtimeName: "node", content: "nodejs path:/opt/node\n", wantTool: "nodejs", wantValue: "path:/opt/node"},
		{name: "alias", runtimeName: "node", content: "node lts\n", wantTool: "node", wantValue: "lts"},
		{name: "runtime rules apply", runtimeName: "python", content: "python 3.13.0-rc1\n", wantTool: "python", wantValue: "3.13.0-rc1"},
		{name: "no version", runtimeName: "ruby", content: "ruby\n", wantTool: "ruby", wantValue: ""},
		{name: "unsupported first version is not skipped", runtimeName: "python", content: "python system 3.12.4\n", wantTool: "python", wantValue: "system"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, found, err := parseToolVersion(".tool-versions", tt.content, versionFiles[tt.runtimeName])

			var fileErr *VersionFileError
			if !errors.As(err, &fileErr) {
				t.Fatalf("parseToolVersion(%q) error = %v, want *VersionFileError", tt.content, err)
			}
			if !found {
				t.Error("parseToolVersion() found = false, want true for a line that names the runtime")
			}
			if fileErr.Tool != tt.wantTool || fileErr.Value != tt.wantValue {
				t.Errorf("VersionFileError{Tool: %q, Value: %q}, want {Tool: %q, Value: %q}", fileErr.Tool, fileErr.Value, tt.wantTool, tt.wantValue)
			}
		})
	}
}

func TestVersionFileError_ToolMessage(t *testing.T) {
	unsupported := (&VersionFileError{Path: ".tool-versions", Tool: "python", Value: "system"}).Error()
	if want := `.tool-versions asks for python "system": dtvem supports only version numbers (x, x.y or x.y.z)`; unsupported != want {
		t.Errorf("Error() = %q, want %q", unsupported, want)
	}

	missing := (&VersionFileError{Path: ".tool-versions", Tool: "ruby"}).Error()
	if want := ".tool-versions lists ruby without a version"; missing != want {
		t.Errorf("Error() = %q, want %q", missing, want)
	}
}

// versionFixture is a dtvem root and a project directory to resolve from.
type versionFixture struct {
	t       *testing.T
	root    string // DTVEM_ROOT
	project string // a directory outside the dtvem root
}

// newVersionFixture points DTVEM_ROOT at a fresh directory and creates an
// empty project directory beside it. The working directory is restored when
// the test ends.
func newVersionFixture(t *testing.T) *versionFixture {
	t.Helper()

	tmp := t.TempDir()
	f := &versionFixture{
		t:       t,
		root:    filepath.Join(tmp, "dtvem"),
		project: filepath.Join(tmp, "project"),
	}
	if err := os.MkdirAll(f.project, 0755); err != nil {
		t.Fatalf("Failed to create project directory: %v", err)
	}

	t.Setenv("DTVEM_ROOT", f.root)
	ResetPathsCache()
	t.Cleanup(ResetPathsCache)

	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Failed to get working directory: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalDir) })

	return f
}

// write creates a file under the project directory.
func (f *versionFixture) write(rel, content string) string {
	f.t.Helper()
	path := filepath.Join(f.project, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		f.t.Fatalf("Failed to create directory for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		f.t.Fatalf("Failed to write %s: %v", rel, err)
	}
	return path
}

// install creates empty installed-version directories for a runtime.
func (f *versionFixture) install(runtimeName string, versions ...string) {
	f.t.Helper()
	for _, v := range versions {
		if err := os.MkdirAll(filepath.Join(f.root, "versions", runtimeName, v), 0755); err != nil {
			f.t.Fatalf("Failed to create installed version %s: %v", v, err)
		}
	}
}

// chdir changes into a directory under the project, creating it if needed.
func (f *versionFixture) chdir(rel string) {
	f.t.Helper()
	dir := filepath.Join(f.project, rel)
	if err := os.MkdirAll(dir, 0755); err != nil {
		f.t.Fatalf("Failed to create %s: %v", rel, err)
	}
	if err := os.Chdir(dir); err != nil {
		f.t.Fatalf("Failed to change directory: %v", err)
	}
}

// assertResolution checks a Resolution against the expected version and
// source file, comparing paths with symlinks resolved (macOS reports
// /var/... temp directories as /private/var/...).
func assertResolution(t *testing.T, got Resolution, wantVersion, wantSource string) {
	t.Helper()
	if got.Version != wantVersion {
		t.Errorf("Version = %q, want %q", got.Version, wantVersion)
	}
	gotSource, err := filepath.EvalSymlinks(got.Source)
	if err != nil {
		t.Fatalf("Source %q does not exist: %v", got.Source, err)
	}
	wantSource, err = filepath.EvalSymlinks(wantSource)
	if err != nil {
		t.Fatalf("expected source %q does not exist: %v", wantSource, err)
	}
	if gotSource != wantSource {
		t.Errorf("Source = %q, want %q", gotSource, wantSource)
	}
}

func TestResolve_NodeVersionFile(t *testing.T) {
	f := newVersionFixture(t)
	source := f.write(".node-version", "22.12.0\n")
	f.chdir(".")

	res, err := Resolve("node")
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	assertResolution(t, res, "22.12.0", source)
}

func TestResolve_NvmrcFile(t *testing.T) {
	f := newVersionFixture(t)
	source := f.write(".nvmrc", "v20.11.1\n")
	f.chdir(".")

	res, err := Resolve("node")
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	assertResolution(t, res, "20.11.1", source)
}

func TestResolve_SubdirectoryInheritsVersionFile(t *testing.T) {
	f := newVersionFixture(t)
	source := f.write(".node-version", "22.12.0")
	f.chdir(filepath.Join("packages", "app", "src"))

	res, err := Resolve("node")
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	assertResolution(t, res, "22.12.0", source)
}

func TestResolve_PrecedenceWithinDirectory(t *testing.T) {
	t.Run("runtimes.json before .node-version", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(filepath.Join(".dtvem", "runtimes.json"), `{"node": "20.0.0"}`)
		f.write(".node-version", "22.12.0")
		f.write(".nvmrc", "18.0.0")
		f.chdir(".")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "20.0.0", source)
	})

	t.Run(".node-version before .nvmrc", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(".node-version", "22.12.0")
		f.write(".nvmrc", "18.0.0")
		f.chdir(".")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "22.12.0", source)
	})

	t.Run("runtimes.json without node falls through to .node-version", func(t *testing.T) {
		f := newVersionFixture(t)
		f.write(filepath.Join(".dtvem", "runtimes.json"), `{"python": "3.12.0"}`)
		source := f.write(".node-version", "22.12.0")
		f.chdir(".")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "22.12.0", source)
	})
}

func TestResolve_NearestDirectoryWins(t *testing.T) {
	t.Run("version file in child over runtimes.json in parent", func(t *testing.T) {
		f := newVersionFixture(t)
		f.write(filepath.Join(".dtvem", "runtimes.json"), `{"node": "20.0.0"}`)
		source := f.write(filepath.Join("app", ".node-version"), "22.12.0")
		f.chdir("app")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "22.12.0", source)
	})

	t.Run("runtimes.json in child over version file in parent", func(t *testing.T) {
		f := newVersionFixture(t)
		f.write(".nvmrc", "22.12.0")
		source := f.write(filepath.Join("app", ".dtvem", "runtimes.json"), `{"node": "20.0.0"}`)
		f.chdir("app")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "20.0.0", source)
	})
}

func TestResolve_PartialVersion(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want string
	}{
		{name: "major picks highest installed", spec: "22", want: "22.12.0"},
		{name: "major.minor picks highest patch", spec: "22.9", want: "22.9.1"},
		{name: "v prefix", spec: "v20", want: "20.18.0"},
		{name: "numeric not lexical match", spec: "2", want: "2"},
		{name: "no installed match stays partial", spec: "21", want: "21"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newVersionFixture(t)
			f.install("node", "22.1.0", "22.9.0", "22.9.1", "22.12.0", "20.18.0", "220.0.0")
			source := f.write(".node-version", tt.spec)
			f.chdir(".")

			res, err := Resolve("node")
			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			assertResolution(t, res, tt.want, source)
		})
	}
}

func TestResolve_ExactVersionNotInstalled(t *testing.T) {
	f := newVersionFixture(t)
	f.install("node", "22.12.0")
	source := f.write(".node-version", "22.0.0")
	f.chdir(".")

	res, err := Resolve("node")
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	assertResolution(t, res, "22.0.0", source)
}

func TestResolve_UnsupportedVersionFileDoesNotFallBack(t *testing.T) {
	f := newVersionFixture(t)
	if err := SetGlobalVersion("node", "22.12.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}
	// A valid pin further up must not be used either.
	f.write(".node-version", "20.0.0")
	f.write(filepath.Join("app", ".nvmrc"), "lts/*\n")
	f.chdir("app")

	_, err := Resolve("node")

	var fileErr *VersionFileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("Resolve() error = %v, want *VersionFileError", err)
	}
	if fileErr.Value != "lts/*" {
		t.Errorf("VersionFileError.Value = %q, want %q", fileErr.Value, "lts/*")
	}
	if filepath.Base(fileErr.Path) != ".nvmrc" {
		t.Errorf("VersionFileError.Path = %q, want an .nvmrc path", fileErr.Path)
	}
	if errors.Is(err, ErrNoVersion) {
		t.Error("Resolve() error should not wrap ErrNoVersion for an unsupported version file")
	}
}

func TestResolve_EmptyVersionFile(t *testing.T) {
	f := newVersionFixture(t)
	f.write(".node-version", "\n")
	f.chdir(".")

	_, err := Resolve("node")

	var fileErr *VersionFileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("Resolve() error = %v, want *VersionFileError", err)
	}
	if fileErr.Value != "" {
		t.Errorf("VersionFileError.Value = %q, want empty", fileErr.Value)
	}
}

func TestResolve_GlobalFallback(t *testing.T) {
	f := newVersionFixture(t)
	if err := SetGlobalVersion("node", "22.12.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}
	f.chdir(".")

	res, err := Resolve("node")
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	assertResolution(t, res, "22.12.0", GlobalConfigPath())
}

func TestResolve_NoVersion(t *testing.T) {
	f := newVersionFixture(t)
	f.chdir(".")

	_, err := Resolve("node")
	if !errors.Is(err, ErrNoVersion) {
		t.Errorf("Resolve() error = %v, want ErrNoVersion", err)
	}
}

func TestResolve_VersionFilesAreRuntimeSpecific(t *testing.T) {
	f := newVersionFixture(t)
	f.write(".node-version", "22.12.0")
	f.write(".nvmrc", "lts/*")
	f.write(".python-version", "system")
	f.chdir(".")

	if _, err := Resolve("ruby"); !errors.Is(err, ErrNoVersion) {
		t.Errorf("Resolve(\"ruby\") error = %v, want ErrNoVersion", err)
	}

	res, err := Resolve("node")
	if err != nil {
		t.Fatalf("Resolve(\"node\") error: %v", err)
	}
	if res.Version != "22.12.0" {
		t.Errorf("Resolve(\"node\") = %q, want %q", res.Version, "22.12.0")
	}

	var fileErr *VersionFileError
	if _, err := Resolve("python"); !errors.As(err, &fileErr) || filepath.Base(fileErr.Path) != ".python-version" {
		t.Errorf("Resolve(\"python\") error = %v, want a *VersionFileError for .python-version", err)
	}
}

func TestResolve_PythonVersionFile(t *testing.T) {
	f := newVersionFixture(t)
	f.install("python", "3.11.9", "3.12.4", "3.12.12", "3.13.1")
	source := f.write(".python-version", "3.12\n")
	f.chdir(filepath.Join("src", "pkg"))

	res, err := Resolve("python")
	if err != nil {
		t.Fatalf("Resolve() error: %v", err)
	}
	assertResolution(t, res, "3.12.12", source)
}

func TestResolve_RubyVersionFile(t *testing.T) {
	tests := []struct {
		name string
		spec string
		want string
	}{
		{name: "exact", spec: "3.3.9", want: "3.3.9"},
		{name: "ruby- prefix", spec: "ruby-3.3.9", want: "3.3.9"},
		{name: "partial picks highest installed", spec: "3.4", want: "3.4.7"},
		{name: "partial picks release over its preview", spec: "4.0", want: "4.0.0"},
		{name: "major picks release over its preview", spec: "4", want: "4.0.0"},
		{name: "partial with only a preview installed", spec: "3.5", want: "3.5.0-preview1"},
		{name: "exact preview", spec: "4.0.0-preview2", want: "4.0.0-preview2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newVersionFixture(t)
			f.install("ruby", "3.3.9", "3.4.1", "3.4.7", "3.5.0-preview1", "4.0.0-preview2", "4.0.0")
			source := f.write(".ruby-version", tt.spec+"\n")
			f.chdir("lib")

			res, err := Resolve("ruby")
			if err != nil {
				t.Fatalf("Resolve() error: %v", err)
			}
			assertResolution(t, res, tt.want, source)
		})
	}
}

func TestResolve_RubyPrecedence(t *testing.T) {
	t.Run("runtimes.json before .ruby-version", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(filepath.Join(".dtvem", "runtimes.json"), `{"ruby": "3.3.9"}`)
		f.write(".ruby-version", "3.4.7")
		f.chdir(".")

		res, err := Resolve("ruby")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "3.3.9", source)
	})

	t.Run("unsupported .ruby-version does not fall back to the global version", func(t *testing.T) {
		f := newVersionFixture(t)
		if err := SetGlobalVersion("ruby", "3.4.7"); err != nil {
			t.Fatalf("SetGlobalVersion() error: %v", err)
		}
		f.write(".ruby-version", "jruby-9.4.5.0")
		f.chdir(".")

		var fileErr *VersionFileError
		if _, err := Resolve("ruby"); !errors.As(err, &fileErr) {
			t.Errorf("Resolve() error = %v, want *VersionFileError", err)
		}
	})
}

func TestResolve_ToolVersions(t *testing.T) {
	f := newVersionFixture(t)
	f.install("node", "22.1.0", "22.12.0")
	f.install("ruby", "3.3.9")
	source := f.write(".tool-versions", "nodejs 22\npython 3.12.4\nruby ruby-3.3.9\ngolang 1.22.0\n")
	f.chdir(filepath.Join("packages", "app"))

	tests := []struct {
		runtimeName string
		want        string
	}{
		{runtimeName: "node", want: "22.12.0"},
		{runtimeName: "python", want: "3.12.4"},
		{runtimeName: "ruby", want: "3.3.9"},
	}
	for _, tt := range tests {
		t.Run(tt.runtimeName, func(t *testing.T) {
			res, err := Resolve(tt.runtimeName)
			if err != nil {
				t.Fatalf("Resolve(%q) error: %v", tt.runtimeName, err)
			}
			assertResolution(t, res, tt.want, source)
		})
	}
}

func TestResolve_ToolVersionsPrecedence(t *testing.T) {
	t.Run("runtimes.json before .tool-versions", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(filepath.Join(".dtvem", "runtimes.json"), `{"node": "20.0.0"}`)
		f.write(".tool-versions", "nodejs 22.12.0\n")
		f.chdir(".")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "20.0.0", source)
	})

	t.Run(".tool-versions before the runtime's own files", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(".tool-versions", "nodejs 22.12.0\n")
		f.write(".node-version", "20.0.0")
		f.write(".nvmrc", "18.0.0")
		f.chdir(".")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "22.12.0", source)
	})

	t.Run("no line for the runtime falls through to its own file", func(t *testing.T) {
		f := newVersionFixture(t)
		f.write(".tool-versions", "ruby 3.3.9\n")
		source := f.write(".python-version", "3.12.4")
		f.chdir(".")

		res, err := Resolve("python")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "3.12.4", source)
	})

	t.Run("no line for the runtime does not hide a parent's pin", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(".tool-versions", "nodejs 22.12.0\n")
		f.write(filepath.Join("ruby-app", ".tool-versions"), "ruby 3.3.9\n")
		f.chdir("ruby-app")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "22.12.0", source)
	})

	t.Run("nearer runtime file over parent .tool-versions", func(t *testing.T) {
		f := newVersionFixture(t)
		f.write(".tool-versions", "nodejs 22.12.0\n")
		source := f.write(filepath.Join("legacy", ".nvmrc"), "18.20.0")
		f.chdir("legacy")

		res, err := Resolve("node")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "18.20.0", source)
	})
}

func TestResolve_ToolVersionsUnsupportedDoesNotFallBack(t *testing.T) {
	f := newVersionFixture(t)
	if err := SetGlobalVersion("python", "3.12.4"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}
	f.write(".tool-versions", "python 3.7.2 2.7.15 system\nnodejs path:/opt/node\n")
	// A valid .python-version in the same directory ranks below .tool-versions.
	f.write(".python-version", "3.12.4")
	f.chdir(".")

	if res, err := Resolve("python"); err != nil || res.Version != "3.7.2" {
		t.Errorf("Resolve(\"python\") = (%q, %v), want 3.7.2 from the first version on the line", res.Version, err)
	}

	var fileErr *VersionFileError
	if _, err := Resolve("node"); !errors.As(err, &fileErr) || fileErr.Tool != "nodejs" {
		t.Errorf("Resolve(\"node\") error = %v, want a *VersionFileError for the nodejs line", err)
	}
}

func TestResolve_PythonPrecedence(t *testing.T) {
	t.Run("runtimes.json before .python-version", func(t *testing.T) {
		f := newVersionFixture(t)
		source := f.write(filepath.Join(".dtvem", "runtimes.json"), `{"python": "3.11.9"}`)
		f.write(".python-version", "3.12.4")
		f.chdir(".")

		res, err := Resolve("python")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "3.11.9", source)
	})

	t.Run("nearer .python-version over parent runtimes.json", func(t *testing.T) {
		f := newVersionFixture(t)
		f.write(filepath.Join(".dtvem", "runtimes.json"), `{"python": "3.11.9"}`)
		source := f.write(filepath.Join("app", ".python-version"), "python-3.12.4")
		f.chdir("app")

		res, err := Resolve("python")
		if err != nil {
			t.Fatalf("Resolve() error: %v", err)
		}
		assertResolution(t, res, "3.12.4", source)
	})
}

func TestResolveVersion_UsesVersionFiles(t *testing.T) {
	f := newVersionFixture(t)
	f.install("node", "22.12.0")
	f.write(".nvmrc", "22")
	f.chdir(".")

	got, err := ResolveVersion("node")
	if err != nil {
		t.Fatalf("ResolveVersion() error: %v", err)
	}
	if got != "22.12.0" {
		t.Errorf("ResolveVersion() = %q, want %q", got, "22.12.0")
	}
}

func TestLocalVersion_UsesVersionFiles(t *testing.T) {
	f := newVersionFixture(t)
	if err := SetGlobalVersion("node", "20.0.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}
	f.write(".node-version", "22.12.0")
	f.chdir(".")

	got, err := LocalVersion("node")
	if err != nil {
		t.Fatalf("LocalVersion() error: %v", err)
	}
	if got != "22.12.0" {
		t.Errorf("LocalVersion() = %q, want %q", got, "22.12.0")
	}
}

func TestLocalVersion_IgnoresGlobal(t *testing.T) {
	f := newVersionFixture(t)
	if err := SetGlobalVersion("node", "20.0.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}
	f.chdir(".")

	if got, err := LocalVersion("node"); err == nil {
		t.Errorf("LocalVersion() = %q, want an error when only a global version is set", got)
	}
}

func TestInstalledVersions_HighestFirst(t *testing.T) {
	f := newVersionFixture(t)
	f.install("node", "9.11.2", "20.11.0", "22.1.0", "18.19.0", "22.12.0")

	got := InstalledVersions("node")

	want := []string{"22.12.0", "22.1.0", "20.11.0", "18.19.0", "9.11.2"}
	if !slices.Equal(got, want) {
		t.Errorf("InstalledVersions() = %v, want %v", got, want)
	}
}

func TestInstalledVersions_NoneInstalled(t *testing.T) {
	newVersionFixture(t)

	if got := InstalledVersions("node"); got != nil {
		t.Errorf("InstalledVersions() = %v, want nil", got)
	}
}

func TestResolveSpec(t *testing.T) {
	tests := []struct {
		name    string
		runtime string
		raw     string
		want    string
	}{
		{name: "exact version", runtime: "node", raw: "20.11.0", want: "20.11.0"},
		{name: "exact version not installed", runtime: "node", raw: "23.0.0", want: "23.0.0"},
		{name: "runtime prefix is dropped", runtime: "node", raw: "v20.11.0", want: "20.11.0"},
		{name: "partial picks highest installed", runtime: "node", raw: "22", want: "22.12.0"},
		{name: "partial with no installed match stays partial", runtime: "node", raw: "21", want: "21"},
		{name: "ruby pre-release", runtime: "ruby", raw: "4.0.0-preview2", want: "4.0.0-preview2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newVersionFixture(t)
			f.install("node", "20.11.0", "22.1.0", "22.12.0")

			got, err := ResolveSpec(tt.runtime, "--flag", tt.raw)
			if err != nil {
				t.Fatalf("ResolveSpec() error: %v", err)
			}
			if got != tt.want {
				t.Errorf("ResolveSpec() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveSpec_Unsupported(t *testing.T) {
	newVersionFixture(t)

	_, err := ResolveSpec("node", "--dtvem-version", "lts/*")

	var fileErr *VersionFileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("ResolveSpec() error = %v, want *VersionFileError", err)
	}
	if fileErr.Path != "--dtvem-version" || fileErr.Value != "lts/*" {
		t.Errorf("VersionFileError = %+v, want Path --dtvem-version and Value lts/*", fileErr)
	}
}
