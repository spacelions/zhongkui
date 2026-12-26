package cli

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/spacelions/zhongkui/internal/dashboard"
)

// shortNames returns the names without the owner, in small letters, that
// several of the followed repositories have.
func shortNames(following []dashboard.Followed) map[string]bool {
	owners := map[string]string{}
	shared := map[string]bool{}
	for _, f := range following {
		long := strings.ToLower(f.Repository)
		_, short, _ := strings.Cut(long, "/")
		if other, ok := owners[short]; ok && other != long {
			shared[short] = true
		}
		owners[short] = long
	}
	return shared
}

// pullRequestID returns the ID that people use for p: repository#number, with
// the owner when shared has the repository's name.
func pullRequestID(p dashboard.PullRequest, shared map[string]bool) string {
	name := p.Repository.NameWithOwner
	_, short, _ := strings.Cut(name, "/")
	if !shared[strings.ToLower(short)] {
		name = short
	}
	return line(name) + "#" + strconv.Itoa(p.Number)
}

// pullRequestRow is the line of p in the list, its cells parted by tabs.
func pullRequestRow(p dashboard.PullRequest, shared map[string]bool) string {
	status := "Open"
	if p.IsDraft {
		status = "Draft"
	}
	return strings.Join([]string{
		pullRequestID(p, shared), author(p.Author.Login), status,
		at(p.UpdatedAt), line(p.Title),
	}, "\t")
}

// author returns login as one line, or says that the account is gone.
func author(login string) string {
	return cmp.Or(line(login), "a deleted account")
}
