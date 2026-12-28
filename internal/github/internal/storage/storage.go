// Package storage keeps GitHub's answers, in GitHub's words: the table
// pull_requests and GitHub's rows of changes, through the store's answers and
// reads; the store runs the tables' upgrades.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
	"github.com/spacelions/zhongkui/internal/store"
)

// Keep returns the answers that keep these pull requests and the changes in
// them that the look that began at asked noticed. With an error, nothing of
// them is to be kept.
func Keep(
	pullRequests []client.PullRequest, changes []client.Change,
	asked time.Time,
) ([]store.Answer, error) {
	answers, err := keptPullRequests(pullRequests)
	return append(answers, store.ChangeAnswer(changeRows(changes, asked))), err
}

// changeRows returns the changes of pull requests as the store takes them.
func changeRows(
	changes []client.Change, noticed time.Time,
) []store.Change {
	rows := make([]store.Change, 0, len(changes))
	for _, c := range changes {
		rows = append(rows, store.Change{
			Service: store.GitHub, Item: c.Item, Kind: c.Kind,
			New: c.New, Text: c.Text, Who: c.Who,
			Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}

// EncodeMain returns each repository's main metadata that has a known SHA,
// as the look record keeps it.
func EncodeMain(
	main map[string]client.RepositoryMain,
) (map[string]json.RawMessage, error) {
	encoded := map[string]json.RawMessage{}
	var failed error
	for repo, m := range main {
		if m.SHA == "" {
			continue
		}
		raw, err := json.Marshal(m)
		encoded[repo], failed = raw, errors.Join(failed, err)
	}
	return encoded, failed
}

// Main returns the main metadata of repo that look keeps, and whether it
// keeps any.
func Main(
	look store.Look, repo string,
) (client.RepositoryMain, bool, error) {
	raw := look.Main[strings.ToLower(repo)]
	if len(raw) == 0 {
		return client.RepositoryMain{}, false, nil
	}
	var main client.RepositoryMain
	if err := json.Unmarshal(raw, &main); err != nil {
		return client.RepositoryMain{}, false, fmt.Errorf(
			"decoding stored main metadata for %s: %w", repo, err,
		)
	}
	return main, true, nil
}
