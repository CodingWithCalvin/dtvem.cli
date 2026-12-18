package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/config"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/constants"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/shim"
)

func TestParseOverride(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantArgs []string
		want     override
	}{
		{name: "no flags", args: []string{"run", "start"}, wantArgs: []string{"run", "start"}},
		{name: "no arguments", args: nil, wantArgs: []string{}},
		{name: "global override at the end", args: []string{"run", "start", "--dtvem-version-override"}, wantArgs: []string{"run", "start"}, want: override{global: true}},
		{name: "global override first", args: []string{"--dtvem-version-override", "app.js"}, wantArgs: []string{"app.js"}, want: override{global: true}},
		{name: "version with equals", args: []string{"--dtvem-version=20.11.0", "--version"}, wantArgs: []string{"--version"}, want: override{version: "20.11.0"}},
		{name: "version as next argument", args: []string{"test", "--dtvem-version", "20", "--watch"}, wantArgs: []string{"test", "--watch"}, want: override{version: "20"}},
		{name: "after a double dash", args: []string{"run", "start", "--", "--port", "3000", "--dtvem-version-override"}, wantArgs: []string{"run", "start", "--", "--port", "3000"}, want: override{global: true}},
		{name: "other double-dash flags are kept", args: []string{"--dtvem", "--dtvem_version", "-dtvem-version"}, wantArgs: []string{"--dtvem", "--dtvem_version", "-dtvem-version"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotArgs, got, err := parseOverride(tt.args)
			if err != nil {
				t.Fatalf("parseOverride() error: %v", err)
			}
			if !slices.Equal(gotArgs, tt.wantArgs) {
				t.Errorf("args = %q, want %q", gotArgs, tt.wantArgs)
			}
			if got != tt.want {
				t.Errorf("override = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseOverride_Errors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "version flag without a value", args: []string{"--dtvem-version"}, want: "needs a version"},
		{name: "version flag with an empty value", args: []string{"--dtvem-version=", "app.js"}, want: "needs a version"},
		{name: "both flags", args: []string{"--dtvem-version-override", "--dtvem-version=20"}, want: "not both"},
		{name: "mistyped flag", args: []string{"--dtvem-version-overide"}, want: "unknown dtvem flag --dtvem-version-overide"},
		{name: "global flag with a value", args: []string{"--dtvem-version-override=true"}, want: "unknown dtvem flag"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := parseOverride(tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("parseOverride() error = %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestOverride_Active(t *testing.T) {
	if (override{}).active() {
		t.Error("empty override is active")
	}
	if !(override{global: true}).active() || !(override{version: "20"}).active() {
		t.Error("override with a flag is not active")
	}
}

// useTestRoot points DTVEM_ROOT at a fresh directory for the test and
// returns it.
func useTestRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "dtvem")
	t.Setenv("DTVEM_ROOT", root)
	config.ResetPathsCache()
	shim.ResetShimMapCache()
	t.Cleanup(func() {
		config.ResetPathsCache()
		shim.ResetShimMapCache()
	})
	return root
}

// installVersions creates empty installed-version directories.
func installVersions(t *testing.T, root, runtimeName string, versions ...string) {
	t.Helper()
	for _, v := range versions {
		if err := os.MkdirAll(filepath.Join(root, "versions", runtimeName, v), 0755); err != nil {
			t.Fatalf("Failed to create installed version %s: %v", v, err)
		}
	}
}

func TestResolveOverride_Global(t *testing.T) {
	useTestRoot(t)
	if err := config.SetGlobalVersion("node", "20.11.0"); err != nil {
		t.Fatalf("SetGlobalVersion() error: %v", err)
	}

	res, err := resolveOverride("node", "Node.js", override{global: true})
	if err != nil {
		t.Fatalf("resolveOverride() error: %v", err)
	}
	if res.Version != "20.11.0" || res.Source != config.GlobalConfigPath() {
		t.Errorf("resolveOverride() = %+v, want 20.11.0 from the global config", res)
	}
}

func TestResolveOverride_NoGlobalVersion(t *testing.T) {
	useTestRoot(t)

	if _, err := resolveOverride("node", "Node.js", override{global: true}); err == nil {
		t.Error("resolveOverride() succeeded with no global version set")
	}
}

func TestResolveOverride_Version(t *testing.T) {
	root := useTestRoot(t)
	installVersions(t, root, "node", "20.9.0", "20.11.0", "22.12.0")

	tests := []struct {
		raw  string
		want string
	}{
		{raw: "22.12.0", want: "22.12.0"},
		{raw: "v20.9.0", want: "20.9.0"},
		{raw: "20", want: "20.11.0"},
		{raw: "18", want: "18"},
	}
	for _, tt := range tests {
		res, err := resolveOverride("node", "Node.js", override{version: tt.raw})
		if err != nil {
			t.Fatalf("resolveOverride(%q) error: %v", tt.raw, err)
		}
		if res.Version != tt.want || res.Source != versionFlag {
			t.Errorf("resolveOverride(%q) = %+v, want %s from %s", tt.raw, res, tt.want, versionFlag)
		}
	}
}

func TestResolveOverride_UnsupportedVersion(t *testing.T) {
	useTestRoot(t)

	if _, err := resolveOverride("node", "Node.js", override{version: "lts/*"}); err == nil {
		t.Error("resolveOverride() accepted lts/*")
	}
}

func TestSwitchHints(t *testing.T) {
	useTestRoot(t)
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
			source:     versionFlag,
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
	useTestRoot(t)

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
		if got := commandLine("npm", tt.args); got != tt.want {
			t.Errorf("commandLine(%q) = %s, want %s", tt.args, got, tt.want)
		}
	}
}

func TestPrependPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	dirs := []string{"a", "b"}

	t.Run("prepends to PATH", func(t *testing.T) {
		got := prependPath([]string{"HOME=h", "PATH=x" + sep + "y"}, dirs, constants.OSLinux)
		want := []string{"HOME=h", "PATH=a" + sep + "b" + sep + "x" + sep + "y"}
		if !slices.Equal(got, want) {
			t.Errorf("prependPath() = %q, want %q", got, want)
		}
	})

	t.Run("Windows matches the name in any case", func(t *testing.T) {
		got := prependPath([]string{"Path=x", "=C:=C:\\"}, dirs, constants.OSWindows)
		want := []string{"Path=a" + sep + "b" + sep + "x", "=C:=C:\\"}
		if !slices.Equal(got, want) {
			t.Errorf("prependPath() = %q, want %q", got, want)
		}
	})

	t.Run("Unix names are case-sensitive", func(t *testing.T) {
		got := prependPath([]string{"Path=x"}, dirs, constants.OSDarwin)
		want := []string{"Path=x", "PATH=a" + sep + "b"}
		if !slices.Equal(got, want) {
			t.Errorf("prependPath() = %q, want %q", got, want)
		}
	})

	t.Run("empty PATH", func(t *testing.T) {
		got := prependPath([]string{"PATH="}, dirs, constants.OSLinux)
		want := []string{"PATH=a" + sep + "b"}
		if !slices.Equal(got, want) {
			t.Errorf("prependPath() = %q, want %q", got, want)
		}
	})

	t.Run("no dirs leaves env alone", func(t *testing.T) {
		env := []string{"PATH=x"}
		if got := prependPath(env, nil, runtime.GOOS); !slices.Equal(got, env) {
			t.Errorf("prependPath() = %q, want %q", got, env)
		}
	})
}
