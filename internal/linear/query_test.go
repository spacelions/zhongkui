package linear

import (
	"testing"
	"time"
)

// TestAddedAgain checks that an issue stored under a project that is added
// again, and has had no look since, is not compared with that old row.
func TestAddedAgain(t *testing.T) {
	// Stored under p, which is followed again, and found in q.
	api, client := fake(t)
	api.Respond(200, `{"data":{"list":{"pageInfo":{},"nodes":[`+
		`{"id":"a","title":"new","project":{"id":"q","name":"two"}}]}}}`)
	api.On("history(", 200, `{"data":{"list":{"pageInfo":{},"nodes":[`+
		`{"id":"a","history":{"nodes":[]}}]}}}`)
	answer, err := client.Query(t.Context(), "key", Look{
		Projects: []string{"p", "q"},
		From:     map[string]time.Time{"q": {}},
		Stored: func([]string) ([]Issue, error) {
			return []Issue{
				{ID: "a", Title: "old", Project: Project{ID: "p"}},
			}, nil
		},
	})
	if err != nil || len(answer.Issues) != 1 || len(answer.Changes) != 0 {
		t.Error(answer, err)
	}
}
