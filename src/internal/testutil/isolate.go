package testutil

import (
	"fmt"
	"os"
	"testing"
)

// RunIsolated runs the tests in m with a fresh, empty home directory and
// returns their exit code. It is meant to be a package's whole TestMain:
//
//	func TestMain(m *testing.M) {
//		os.Exit(testutil.RunIsolated(m))
//	}
//
// dtvem finds its root in DTVEM_ROOT, then XDG_DATA_HOME, then the home
// directory (config.DefaultPaths, path.ShimsDir). RunIsolated unsets the
// first two and points HOME and USERPROFILE at a temporary directory, so no
// test reads or writes the developer's own dtvem install, whether it sets
// only HOME or sets nothing at all. Tests can still set any of these
// variables with t.Setenv.
func RunIsolated(m *testing.M) int {
	home, err := os.MkdirTemp("", "dtvem-test-home-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "testutil: cannot create a temporary home directory: %v\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(home) }()

	if err := isolateEnv(home); err != nil {
		fmt.Fprintf(os.Stderr, "testutil: cannot isolate the environment: %v\n", err)
		return 1
	}
	return m.Run()
}

// isolateEnv clears the variables that name a dtvem root and makes home the
// home directory on every platform.
func isolateEnv(home string) error {
	for _, name := range []string{"DTVEM_ROOT", "XDG_DATA_HOME"} {
		if err := os.Unsetenv(name); err != nil {
			return err
		}
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if err := os.Setenv(name, home); err != nil {
			return err
		}
	}
	return nil
}
