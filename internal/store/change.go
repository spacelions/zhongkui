package store

import (
	"strings"
	"time"

	"github.com/uptrace/bun"
)

// The most that a change keeps of a long text.
const (
	linesKept = 2
	runesKept = 200
)

// Change is one change of something at an outside service, to keep. Nothing
// changes or deletes it later.
type Change struct {
	// Service is the outside service, Linear or GitHub, as the rows of the
	// table state name it. It is not the type Service, which is zk's own.
	Service string
	// Item is that service's own key of what changed.
	Item string
	// Kind is what changed, and Old and New from what to what.
	Kind, Old, New string
	// Text is the whole of a long text that belongs to New, or "". Its first
	// lines are kept after New.
	Text string
	// Who made the change, or "" when the service names nobody.
	Who string
	// ThroughProgram is whether the service says that it came through one.
	ThroughProgram bool
	// Happened is when, or zero when the service gives no time, and Noticed
	// when the look began that noticed it.
	Happened, Noticed time.Time
	Link              string
}

// changeRow is a row of the table changes, but for its id, which the database
// counts up.
type changeRow struct {
	bun.BaseModel `bun:"table:changes"`

	Service        string
	Item           string
	Kind           string
	OldValue       string
	NewValue       string
	Who            string
	ThroughProgram int
	Happened       string
	Noticed        string
	Link           string
}

// ChangeAnswer is what an answer changed. NUL bytes are left out of the values,
// the name and the link, which hold text by others: the database refuses them,
// and every look would fail. In Item they stay refused: without them it could
// name something else.
func ChangeAnswer(changes []Change) Answer {
	statements := make([]statement, 0, len(changes))
	for _, c := range changes {
		row := changeRow{
			Service: c.Service, Item: c.Item, Kind: c.Kind,
			OldValue: noNUL(c.Old), NewValue: noNUL(value(c.New, c.Text)),
			Who:      noNUL(c.Who),
			Happened: stamp(c.Happened), Noticed: stamp(c.Noticed),
			Link: noNUL(c.Link),
		}
		if c.ThroughProgram {
			row.ThroughProgram = 1
		}
		statements = append(statements,
			does(queries.NewInsert().Model(&row)))
	}
	return Answer{statements}
}

// value returns what is kept of a new value and the long text that belongs to
// it: with both, the value, a colon and the text's first lines.
func value(short, long string) string {
	lines := firstLines(long)
	if short == "" || lines == "" {
		return short + lines
	}
	return short + ": " + lines
}

// firstLines returns the first two lines of text that have something in them,
// 200 characters at most.
func firstLines(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
		if len(lines) == linesKept {
			break
		}
	}
	runes := []rune(strings.Join(lines, "\n"))
	return string(runes[:min(len(runes), runesKept)])
}

// noNUL returns text without its NUL bytes.
func noNUL(text string) string {
	return strings.ReplaceAll(text, "\x00", "")
}

// stamp returns t as RFC 3339 text in UTC, or "" for the zero time.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
