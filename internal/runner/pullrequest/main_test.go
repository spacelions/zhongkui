package pullrequest

import (
	"os"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestMain puts the fake security, gh, launchctl and agy first on PATH and
// unsets WORK before any test runs, so that a test that forgets to serve a
// fake GitHub cannot run the machine's own programs, and the fake gh notes
// its calls only in each test's own directory.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}
