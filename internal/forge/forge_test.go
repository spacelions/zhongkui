package forge_test

import (
	"testing"

	"github.com/spacelions/zhongkui/internal/forge"
)

func TestPullRequestKeyAndMainBranches(t *testing.T) {
	if got := forge.PullRequestKey("Org/Repo", 42); got != "org/repo#42" {
		t.Errorf("PullRequestKey = %q, want %q", got, "org/repo#42")
	}
	pr := forge.PullRequest{Repository: "Org/Sub/Repo", Number: 7}
	if got := pr.Key(); got != "org/sub/repo#7" {
		t.Errorf("PullRequest.Key = %q, want %q", got, "org/sub/repo#7")
	}
	branches := forge.MainBranches{
		"org/repo": {SHA: "abc", Settings: forge.SettingsPresent},
	}
	if got := branches.Of("ORG/REPO"); got.SHA != "abc" ||
		got.Settings != forge.SettingsPresent {
		t.Errorf("MainBranches.Of = %+v", got)
	}
	if got := branches.Of("missing/repo"); got != (forge.MainBranch{}) {
		t.Errorf("MainBranches.Of(missing) = %+v, want zero", got)
	}
	if forge.ErrRepository == nil || forge.ErrRepository.Error() == "" {
		t.Error("ErrRepository must be non-nil with text")
	}
}
