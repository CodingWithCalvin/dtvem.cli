package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
	"github.com/fatih/color"
)

// whichProvider is a Node.js provider whose installed versions are
// directories under a test dtvem root.
type whichProvider struct {
	root string
}

func (p whichProvider) Name() string        { return "node" }
func (p whichProvider) DisplayName() string { return "Node.js" }
func (p whichProvider) Shims() []string     { return []string{"node", "npm", "npx"} }
func (p whichProvider) IsInstalled(version string) (bool, error) {
	_, err := os.Stat(filepath.Join(p.root, "versions", "node", version))
	return err == nil, nil
}
func (p whichProvider) ExecutablePath(version string) (string, error) {
	exe := filepath.Join(p.root, "versions", "node", version, "node")
	if _, err := os.Stat(exe); err != nil {
		return "", fmt.Errorf("node executable not found at %s", exe)
	}
	return exe, nil
}
func (p whichProvider) ShouldReshimAfter(string, []string) bool { return false }
func (p whichProvider) GetEnvironment(string) (map[string]string, error) {
	return map[string]string{}, nil
}

// whichFixture is a dtvem root, with the shims named in shims, and a
// project directory, the working directory, whose .node-version asks for
// pinned. The global version is 20.11.0.
type whichFixture struct {
	root     string
	provider whichProvider
}

func newWhichFixture(t *testing.T, pinned string, shims ...string) *whichFixture {
	t.Helper()
	tmp := t.TempDir()
	f := &whichFixture{root: filepath.Join(tmp, "dtvem")}
	f.provider = whichProvider{root: f.root}

	t.Setenv("DTVEM_ROOT", f.root)
	config.ResetPathsCache()
	shim.ResetShimMapCache()
	t.Cleanup(func() {
		config.ResetPathsCache()
		shim.ResetShimMapCache()
	})

	for _, name := range shims {
		if goruntime.GOOS == constants.OSWindows {
			name += constants.ExtExe
		}
		writeFile(t, filepath.Join(f.root, "shims", name), "")
	}
	if err := config.SetGlobalVersion("node", "20.11.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}

	project := filepath.Join(tmp, "project")
	writeFile(t, filepath.Join(project, ".node-version"), pinned+"\n")
	originalDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error: %v", err)
	}
	if err := os.Chdir(project); err != nil {
		t.Fatalf("Chdir() error: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalDir) })
	return f
}

// install creates an installed version holding a node executable.
func (f *whichFixture) install(t *testing.T, versions ...string) {
	t.Helper()
	for _, v := range versions {
		writeFile(t, filepath.Join(f.root, "versions", "node", v, "node"), "")
	}
}

// show runs showWhich for command and returns what it printed.
func (f *whichFixture) show(t *testing.T, command string) string {
	t.Helper()
	var buf bytes.Buffer
	saved := color.Output
	color.Output = &buf
	defer func() { color.Output = saved }()
	showWhich(command, "node", f.provider)
	return buf.String()
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}
}

func assertOutput(t *testing.T, out string, wants []string, unwanted ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
	for _, bad := range unwanted {
		if strings.Contains(out, bad) {
			t.Errorf("output contains %q:\n%s", bad, out)
		}
	}
}

func TestShowWhich_PinnedVersionNotInstalled(t *testing.T) {
	// npm's shim-map entry lists only 20.11.0. `dtvem which` used to check
	// that list first and say npm was not available in 22.12.0, advising a
	// switch of the global version that the pin overrides.
	f := newWhichFixture(t, "22.12.0", "npm")
	f.install(t, "20.11.0")
	if err := shim.SaveShimMap(shim.ShimMap{"npm": {Runtime: "node", Versions: []string{"20.11.0"}}}); err != nil {
		t.Fatalf("SaveShimMap() error: %v", err)
	}

	out := f.show(t, "npm")

	assertOutput(t, out, []string{
		"Node.js 22.12.0 is not installed",
		"Set by: ",
		".node-version",
		"dtvem install node 22.12.0",
		"Or run it with your global version, Node.js 20.11.0: npm --dtvem-version-override",
	}, "is not available in", "Switch with")
}

func TestShowWhich_CommandNotInActiveVersion(t *testing.T) {
	f := newWhichFixture(t, "22.12.0", "tsc")
	f.install(t, "20.11.0", "22.12.0")
	if err := shim.SaveShimMap(shim.ShimMap{"tsc": {Runtime: "node", Versions: []string{"20.11.0"}}}); err != nil {
		t.Fatalf("SaveShimMap() error: %v", err)
	}

	out := f.show(t, "tsc")

	assertOutput(t, out, []string{
		"'tsc' is not available in Node.js 22.12.0",
		".node-version",
		"Available in: Node.js 20.11.0",
		"to a version that has it, such as 20.11.0",
		"tsc --dtvem-version-override",
	}, "dtvem global")
}

func TestShowWhich_UnsupportedVersionFile(t *testing.T) {
	f := newWhichFixture(t, "lts/*", "node")
	f.install(t, "20.11.0")

	out := f.show(t, "node")

	assertOutput(t, out, []string{
		`asks for "lts/*"`,
		"to an installed version, such as 20.11.0",
		"node --dtvem-version-override",
	})
}

func TestShowWhich_ShowsExecutableAndSource(t *testing.T) {
	f := newWhichFixture(t, "22.12.0", "node")
	f.install(t, "22.12.0")

	out := f.show(t, "node")

	assertOutput(t, out, []string{
		"Executable: " + filepath.Join(f.root, "versions", "node", "22.12.0", "node"),
		"Version:    22.12.0",
		"Set by:     ",
		".node-version",
	}, "not installed")
}
