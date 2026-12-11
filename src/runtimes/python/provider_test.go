package python

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/runtime"
	"github.com/CodingWithCalvin/dtvem.cli/src/internal/testutil"
)

// TestMain keeps these tests away from the developer's own dtvem install.
//
// It lives here rather than in a file of its own, as in the other packages:
// one more file in this package makes goconst (golangci-lint v2.6.2) report
// the "python" and "pip" literals in provider.go.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunIsolated(m))
}

// TestPythonProviderContract runs the generic provider test harness
// This ensures the Python provider correctly implements the Provider interface
func TestPythonProviderContract(t *testing.T) {
	provider := NewProvider()

	harness := &runtime.ProviderTestHarness{
		Provider:            provider,
		T:                   t,
		ExpectedName:        "python",
		ExpectedDisplayName: "Python",
		SampleVersion:       "3.11.0", // Stable version
	}

	harness.RunAllTests()
}

// TestPythonProvider_SpecificBehavior tests Python-specific functionality
func TestPythonProvider_SpecificBehavior(t *testing.T) {
	provider := NewProvider()

	t.Run("Name is lowercase", func(t *testing.T) {
		if provider.Name() != "python" {
			t.Errorf("Name() = %q, want \"python\"", provider.Name())
		}
	})

	t.Run("DisplayName is Python", func(t *testing.T) {
		displayName := provider.DisplayName()
		if displayName != "Python" {
			t.Errorf("DisplayName() = %q, want \"Python\"", displayName)
		}
	})

	t.Run("GetManualPackageInstallCommand uses pip", func(t *testing.T) {
		cmd := provider.ManualPackageInstallCommand([]string{"requests", "flask"})
		if cmd == "" {
			t.Fatal("GetManualPackageInstallCommand() returned empty string")
		}

		// Should use pip install (not -g like npm)
		if cmd != "pip install requests flask" {
			t.Errorf("GetManualPackageInstallCommand() = %q, expected pip install format", cmd)
		}
	})

	t.Run("GetManualPackageInstallCommand empty packages", func(t *testing.T) {
		cmd := provider.ManualPackageInstallCommand([]string{})
		if cmd != "" {
			t.Errorf("GetManualPackageInstallCommand([]) = %q, want empty string", cmd)
		}
	})
}

// TestPythonProvider_InstallPath tests install path structure
func TestPythonProvider_InstallPath(t *testing.T) {
	provider := NewProvider()

	version := "3.11.0"
	path, err := provider.InstallPath(version)

	// May error if not installed, but if it returns a path, validate format
	if err == nil {
		if path == "" {
			t.Error("GetInstallPath() returned empty path without error")
		}

		// Should contain "python" and the version
		if !testutil.ContainsSubstring(path, "python") {
			t.Errorf("GetInstallPath() = %q does not contain 'python'", path)
		}
		if !testutil.ContainsSubstring(path, version) {
			t.Errorf("GetInstallPath() = %q does not contain version %q", path, version)
		}
	}
}

// TestPythonProvider_GetPipURL tests the version-specific pip URL selection
func TestPythonProvider_GetPipURL(t *testing.T) {
	provider := NewProvider()

	tests := []struct {
		name        string
		version     string
		expectedURL string
	}{
		{
			name:        "Python 3.12 uses default URL",
			version:     "3.12.0",
			expectedURL: "https://bootstrap.pypa.io/get-pip.py",
		},
		{
			name:        "Python 3.11 uses default URL",
			version:     "3.11.5",
			expectedURL: "https://bootstrap.pypa.io/get-pip.py",
		},
		{
			name:        "Python 3.10 uses default URL",
			version:     "3.10.0",
			expectedURL: "https://bootstrap.pypa.io/get-pip.py",
		},
		{
			name:        "Python 3.9 uses version-specific URL",
			version:     "3.9.18",
			expectedURL: "https://bootstrap.pypa.io/pip/3.9/get-pip.py",
		},
		{
			name:        "Python 3.8 uses version-specific URL",
			version:     "3.8.9",
			expectedURL: "https://bootstrap.pypa.io/pip/3.8/get-pip.py",
		},
		{
			name:        "Python 3.7 uses version-specific URL",
			version:     "3.7.12",
			expectedURL: "https://bootstrap.pypa.io/pip/3.7/get-pip.py",
		},
		{
			name:        "Python 3.6 uses version-specific URL",
			version:     "3.6.15",
			expectedURL: "https://bootstrap.pypa.io/pip/3.6/get-pip.py",
		},
		{
			name:        "Python 2.7 uses version-specific URL",
			version:     "2.7.18",
			expectedURL: "https://bootstrap.pypa.io/get-pip.py", // 2.x uses default (not 3.x)
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := provider.getPipURL(tt.version)
			if url != tt.expectedURL {
				t.Errorf("getPipURL(%q) = %q, want %q", tt.version, url, tt.expectedURL)
			}
		})
	}
}

// TestPythonProvider_Shims tests the shim configuration
func TestPythonProvider_Shims(t *testing.T) {
	provider := NewProvider()

	shims := provider.Shims()

	t.Run("includes python shim", func(t *testing.T) {
		found := false
		for _, s := range shims {
			if s == "python" {
				found = true
				break
			}
		}
		if !found {
			t.Error("Shims() should include 'python'")
		}
	})

	t.Run("includes pip shim", func(t *testing.T) {
		found := false
		for _, s := range shims {
			if s == "pip" {
				found = true
				break
			}
		}
		if !found {
			t.Error("Shims() should include 'pip'")
		}
	})

	t.Run("includes pip3 shim", func(t *testing.T) {
		found := false
		for _, s := range shims {
			if s == "pip3" {
				found = true
				break
			}
		}
		if !found {
			t.Error("Shims() should include 'pip3'")
		}
	})
}

// TestFindBundledPipWheel exercises the glob-based discovery used by
// materializePipScripts. The wheel filename varies across Python versions
// (pip-25.3-py3-none-any.whl on 3.14, pip-24.x on older), so the test
// confirms the helper finds whatever pip-*.whl is present and surfaces a
// clear error when the bundled directory is empty or absent.
func TestFindBundledPipWheel(t *testing.T) {
	t.Run("finds wheel when present", func(t *testing.T) {
		bundledDir := t.TempDir()
		wheelPath := filepath.Join(bundledDir, "pip-25.3-py3-none-any.whl")
		if err := os.WriteFile(wheelPath, []byte("PK\x03\x04"), 0644); err != nil {
			t.Fatalf("write wheel: %v", err)
		}

		got, err := findBundledPipWheel(bundledDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != wheelPath {
			t.Errorf("got %q, want %q", got, wheelPath)
		}
	})

	t.Run("errors when bundled dir empty", func(t *testing.T) {
		bundledDir := t.TempDir()
		_, err := findBundledPipWheel(bundledDir)
		if err == nil {
			t.Error("expected error for empty bundled dir, got nil")
		}
	})

	t.Run("errors when bundled dir missing", func(t *testing.T) {
		_, err := findBundledPipWheel(filepath.Join(t.TempDir(), "does-not-exist"))
		if err == nil {
			t.Error("expected error for missing bundled dir, got nil")
		}
	})

	t.Run("ignores non-pip wheels", func(t *testing.T) {
		bundledDir := t.TempDir()
		// ensurepip historically also bundled setuptools alongside pip
		// (removed in Python 3.12). The glob targets pip specifically
		// so a stray non-pip wheel must not be selected.
		other := filepath.Join(bundledDir, "setuptools-65.5.0-py3-none-any.whl")
		if err := os.WriteFile(other, []byte("PK\x03\x04"), 0644); err != nil {
			t.Fatalf("write decoy: %v", err)
		}

		_, err := findBundledPipWheel(bundledDir)
		if err == nil {
			t.Error("expected error when only non-pip wheel is present")
		}
	})
}
