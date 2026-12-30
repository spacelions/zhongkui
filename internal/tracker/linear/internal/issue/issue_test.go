package issue

import (
	"testing"

	"github.com/spacelions/zhongkui/internal/tracker/linear/internal/response"
)

// TestSince checks that an issue without a status history has the zero time.
func TestSince(t *testing.T) {
	if since := Since(response.LinearIssue{}); !since.IsZero() {
		t.Error(since)
	}
}

// TestAuthor checks that a comment's author is its user, else its bot, else
// the external user who wrote it, and "" when Linear names nobody.
func TestAuthor(t *testing.T) {
	for want, c := range map[string]response.LinearComment{
		"Ada": {
			User:         response.LinearNamed{Name: "Ada"},
			BotActor:     response.LinearNamed{Name: "bot"},
			ExternalUser: response.LinearNamed{Name: "Eve"},
		},
		"bot": {
			BotActor:     response.LinearNamed{Name: "bot"},
			ExternalUser: response.LinearNamed{Name: "Eve"},
		},
		"Eve": {ExternalUser: response.LinearNamed{Name: "Eve"}},
		"":    {},
	} {
		if author := Author(c); author != want {
			t.Errorf("got %q, want %q", author, want)
		}
	}
}
