package shim

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/fatih/color"
)

// useAdviceRoot points DTVEM_ROOT at a fresh directory for the test and
// returns it.
func useAdviceRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "dtvem")
	t.Setenv("DTVEM_ROOT", root)
	config.ResetPathsCache()
	ResetShimMapCache()
	t.Cleanup(func() {
		config.ResetPathsCache()
		ResetShimMapCache()
	})
	return root
}

// captureUI returns what fn prints through the ui package.
func captureUI(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	saved := color.Output
	color.Output = &buf
	t.Cleanup(func() { color.Output = saved })
	fn()
	return buf.String()
}

func TestSwitchHints(t *testing.T) {
	useAdviceRoot(t)
	nodeVersion := filepath.Join("proj", ".node-version")
	pyvenv := filepath.Join("proj", ".venv", "pyvenv.cfg")
	installed := []string{"22.12.0", "20.11.0", "18.19.0"}

	tests := []struct {
		name       string
		source     string
		candidates []string
		global     string
		want       []string
	}{
		{
			name:       "version file with the global version installed",
			source:     nodeVersion,
			candidates: installed,
			global:     "20.11.0",
			want: []string{
				"change " + nodeVersion + " to an installed version, such as 20.11.0",
				"run it with your global version, Node.js 20.11.0: npm run start --dtvem-version-override",
			},
		},
		{
			name:       "version file with no global version",
			source:     nodeVersion,
			candidates: installed,
			want: []string{
				"change " + nodeVersion + " to an installed version, such as 22.12.0",
				"run it with Node.js 22.12.0: npm run start --dtvem-version=22.12.0",
			},
		},
		{
			name:       "version file with the global version not installed",
			source:     nodeVersion,
			candidates: installed,
			global:     "23.0.0",
			want: []string{
				"change " + nodeVersion + " to an installed version, such as 22.12.0",
				"run it with Node.js 22.12.0: npm run start --dtvem-version=22.12.0",
			},
		},
		{
			name:       "virtual environment",
			source:     pyvenv,
			candidates: installed,
			global:     "20.11.0",
			want: []string{
				"recreate " + filepath.Dir(pyvenv) + " with an installed version, such as Node.js 20.11.0",
				"run it with your global version, Node.js 20.11.0: npm run start --dtvem-version-override",
			},
		},
		{
			name:       "global config",
			source:     config.GlobalConfigPath(),
			candidates: installed,
			global:     "23.0.0",
			want:       []string{"switch the global version to an installed version: dtvem global node 22.12.0"},
		},
		{
			name:       "version flag",
			source:     VersionFlag,
			candidates: installed,
			global:     "20.11.0",
			want:       []string{"pass an installed version instead: npm run start --dtvem-version=20.11.0"},
		},
		{
			name:   "nothing installed",
			source: nodeVersion,
			global: "20.11.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := config.Resolution{Version: "23.0.0", Source: tt.source}
			got := switchHints("npm run start", "node", "Node.js", res, tt.candidates, tt.global, "an installed version")
			if !slices.Equal(got, tt.want) {
				t.Errorf("switchHints() =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

func TestSourceLabel(t *testing.T) {
	useAdviceRoot(t)

	if got := sourceLabel(config.GlobalConfigPath()); !strings.HasSuffix(got, "(the global version)") {
		t.Errorf("sourceLabel(global config) = %q, want it marked as the global version", got)
	}
	file := filepath.Join("proj", ".nvmrc")
	if got := sourceLabel(file); got != file {
		t.Errorf("sourceLabel(%q) = %q, want it unchanged", file, got)
	}
}

func TestCommandLine(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{args: nil, want: "npm"},
		{args: []string{"run", "start"}, want: "npm run start"},
		{args: []string{"run", "my script"}, want: `npm run "my script"`},
		{args: []string{""}, want: `npm ""`},
		{args: []string{`say "hi"`}, want: `npm "say \"hi\""`},
	}
	for _, tt := range tests {
		if got := CommandLine("npm", tt.args); got != tt.want {
			t.Errorf("CommandLine(%q) = %s, want %s", tt.args, got, tt.want)
		}
	}
}

func TestReportNotInstalled(t *testing.T) {
	root := useAdviceRoot(t)
	if err := os.MkdirAll(filepath.Join(root, "versions", "node", "20.11.0"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := config.SetGlobalVersion("node", "20.11.0"); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join("proj", ".node-version")

	out := captureUI(t, func() {
		ReportNotInstalled("npm test", "node", "Node.js", config.Resolution{Version: "22.12.0", Source: source})
	})

	for _, want := range []string{
		"Node.js 22.12.0 is not installed",
		"Set by: " + source,
		"To install it, run: dtvem install node 22.12.0",
		"Or change " + source + " to an installed version, such as 20.11.0",
		"Or run it with your global version, Node.js 20.11.0: npm test --dtvem-version-override",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}

func TestReportNotAvailable_SortsVersionsAndUsesSource(t *testing.T) {
	useAdviceRoot(t)
	source := filepath.Join("proj", ".nvmrc")

	out := captureUI(t, func() {
		ReportNotAvailable("tsc", "tsc", "node", "Node.js", config.Resolution{Version: "22.12.0", Source: source}, []string{"18.19.0", "20.11.0"})
	})

	for _, want := range []string{
		"'tsc' is not available in Node.js 22.12.0",
		"Set by: " + source,
		"Available in: Node.js 20.11.0, Node.js 18.19.0",
		"Or change " + source + " to a version that has it, such as 20.11.0",
		"Or run it with Node.js 20.11.0: tsc --dtvem-version=20.11.0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "dtvem global") {
		t.Errorf("advised switching the global version while a project file pins the version:\n%s", out)
	}
}

func TestReportResolveError_VersionFile(t *testing.T) {
	root := useAdviceRoot(t)
	if err := os.MkdirAll(filepath.Join(root, "versions", "node", "20.11.0"), 0755); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join("proj", ".nvmrc")
	err := &config.VersionFileError{Path: source, Value: "lts/*"}

	out := captureUI(t, func() { ReportResolveError("node", "node", "Node.js", err) })

	// With nothing before them, the first hint is a sentence of its own.
	for _, want := range []string{
		err.Error(),
		"Change " + source + " to an installed version, such as 20.11.0",
		"Or run it with Node.js 20.11.0: node --dtvem-version=20.11.0",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output does not contain %q:\n%s", want, out)
		}
	}
}
