package testutil_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestFakeGitHubRefusesAnUnknownOrigin checks that the fake GitHub refuses a
// pull request whose origin it does not know, so that a mistyped one in a
// test of pull requests from forks fails at once instead of testing a pull
// request from the same repository.
func TestFakeGitHubRefusesAnUnknownOrigin(t *testing.T) {
	fake := testutil.NewFakeGitHub()
	defer func() {
		got := recover()
		if got == nil {
			t.Fatal(`Put took origin "forked"; want a panic`)
		}
		if !strings.Contains(fmt.Sprint(got), `"forked"`) {
			t.Errorf("Put panicked with %v; want it to name the origin", got)
		}
	}()
	fake.Put("o/r", testutil.GitHubPullRequest{Number: 1, Origin: "forked"})
}
