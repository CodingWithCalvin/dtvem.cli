package manifest

import (
	"os"
	"testing"

	"github.com/CodingWithCalvin/dtvem.cli/src/internal/testutil"
)

// TestMain keeps these tests away from the developer's own dtvem install.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunIsolated(m))
}
