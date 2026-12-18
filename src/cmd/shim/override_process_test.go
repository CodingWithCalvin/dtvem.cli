package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
)

// pinnedFixture is a dtvem root with Node.js 20.11.0 installed and set as
// the global version, a shims directory, and a project whose .node-version
// asks for 22.12.0, which is not installed. The installed executables are
// copies of the test binary that act as the real ones.
type pinnedFixture struct {
	root    string
	shims   string
	project string
	binDir  string // the installed version's executables
}

func newPinnedFixture(t *testing.T) *pinnedFixture {
	t.Helper()
	f := &pinnedFixture{root: useTestRoot(t)}
	tmp := t.TempDir()

	f.binDir = filepath.Join(f.root, "versions", "node", "20.11.0")
	if runtime.GOOS != constants.OSWindows {
		f.binDir = filepath.Join(f.binDir, "bin")
	}
	installTestBinary(t, f.binDir, "node")
	if err := config.SetGlobalVersion("node", "20.11.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}

	f.shims = filepath.Join(tmp, "shims")
	installTestBinary(t, f.shims, "node")

	f.project = filepath.Join(tmp, "project")
	if err := os.MkdirAll(f.project, 0755); err != nil {
		t.Fatalf("Failed to create project: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.project, ".node-version"), []byte("22.12.0\n"), 0644); err != nil {
		t.Fatalf("Failed to write .node-version: %v", err)
	}
	return f
}

// addCommand installs a secondary executable such as npm into the
// installed version and the shims directory, and records in the shim-map
// cache that only the installed version provides it.
func (f *pinnedFixture) addCommand(t *testing.T, name string) {
	t.Helper()
	installTestBinary(t, f.binDir, name)
	installTestBinary(t, f.shims, name)
	if err := shim.SaveShimMap(shim.ShimMap{name: {Runtime: "node", Versions: []string{"20.11.0"}}}); err != nil {
		t.Fatalf("SaveShimMap() error: %v", err)
	}
}

// run runs the shim for name in the project directory with args. The
// installed version's copy of name acts as the real executable.
func (f *pinnedFixture) run(t *testing.T, name string, args []string, extraEnv ...string) (string, int) {
	t.Helper()
	exe := name
	if runtime.GOOS == constants.OSWindows {
		exe += constants.ExtExe
	}
	env := append([]string{
		"DTVEM_ROOT=" + f.root,
		envFakeRealExe + "=" + filepath.Join(f.binDir, exe),
	}, extraEnv...)
	out, code := runShimCommand(t, filepath.Join(f.shims, exe), f.project, args, []string{f.shims}, env...)
	assertNoRunawayChain(t, out, code)
	return out, code
}

func assertContains(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestShim_PinnedVersionNotInstalled(t *testing.T) {
	f := newPinnedFixture(t)

	out, code := f.run(t, "node", []string{"app.js"})

	if code != 1 {
		t.Errorf("exit code = %d, want 1; output:\n%s", code, out)
	}
	assertContains(t, out,
		"Node.js 22.12.0 is not installed",
		"Set by: ",
		".node-version",
		"dtvem install node 22.12.0",
		"to an installed version, such as 20.11.0",
		"run it with your global version, Node.js 20.11.0: node app.js --dtvem-version-override",
	)
	if strings.Contains(out, fakeRealReached) {
		t.Errorf("an executable ran although the pinned version is not installed:\n%s", out)
	}
}

func TestShim_PinnedVersionNotInstalled_SecondaryCommand(t *testing.T) {
	// npm's shim-map entry lists only 20.11.0. The shim used to check that
	// list first and report "'npm' is not available in Node.js 22.12.0",
	// with advice to switch the global version, which the pin overrides.
	f := newPinnedFixture(t)
	f.addCommand(t, "npm")

	out, code := f.run(t, "npm", []string{"run", "start"})

	if code != 1 {
		t.Errorf("exit code = %d, want 1; output:\n%s", code, out)
	}
	assertContains(t, out,
		"Node.js 22.12.0 is not installed",
		".node-version",
		"npm run start --dtvem-version-override",
	)
	if strings.Contains(out, "is not available in") {
		t.Errorf("a missing version was reported as a missing command:\n%s", out)
	}
}

func TestShim_GlobalOverrideRunsGlobalVersion(t *testing.T) {
	f := newPinnedFixture(t)

	out, code := f.run(t, "node", []string{"--dtvem-version-override", "app.js"})

	if code != 0 {
		t.Errorf("exit code = %d, want 0; output:\n%s", code, out)
	}
	assertContains(t, out, fakeRealReached, fakeRealArgsPrefix+`["app.js"]`)
}

func TestShim_VersionOverrideRunsThatVersion(t *testing.T) {
	f := newPinnedFixture(t)
	f.addCommand(t, "npm")

	out, code := f.run(t, "npm", []string{"run", "start", "--dtvem-version=20"})

	if code != 0 {
		t.Errorf("exit code = %d, want 0; output:\n%s", code, out)
	}
	assertContains(t, out, fakeRealReached, fakeRealArgsPrefix+`["run" "start"]`)
}

func TestShim_OverrideReachesChildProcesses(t *testing.T) {
	// The real executable starts `node` again through PATH, as `npm run
	// start` does. That child gets no flag, so it must find the
	// installed version ahead of the shims instead of resolving the
	// project's pin and failing.
	f := newPinnedFixture(t)

	out, code := f.run(t, "node", []string{"--dtvem-version-override"}, envSpawnAgain+"=1")

	if code != 0 {
		t.Errorf("exit code = %d, want 0; output:\n%s", code, out)
	}
	if got := strings.Count(out, fakeRealReached); got != 2 {
		t.Errorf("real executable reached %d times, want 2; output:\n%s", got, out)
	}
}

func TestShim_VersionOverrideNotInstalled(t *testing.T) {
	f := newPinnedFixture(t)

	out, code := f.run(t, "node", []string{"--dtvem-version=18", "app.js"})

	if code != 1 {
		t.Errorf("exit code = %d, want 1; output:\n%s", code, out)
	}
	assertContains(t, out,
		"Node.js 18 is not installed",
		"Set by: --dtvem-version",
		"dtvem install node 18",
		"Or pass an installed version instead: node app.js --dtvem-version=20.11.0",
	)
}

func TestShim_UnknownDtvemFlag(t *testing.T) {
	f := newPinnedFixture(t)

	out, code := f.run(t, "node", []string{"--dtvem-version-overide"})

	if code != 1 {
		t.Errorf("exit code = %d, want 1; output:\n%s", code, out)
	}
	assertContains(t, out, "unknown dtvem flag --dtvem-version-overide")
}
