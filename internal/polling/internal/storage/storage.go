// Package storage keeps the record of each poll, in the rows linear and
// github of zk's table state, in reads and writes of the store that it is
// handed; the store runs the table's upgrades. It also reads what zk follows
// and when the background service started, as the store gives them. It is
// the one room behind the polling door that uses the store.
package storage

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// The rows of the table state that keep the record of the tracker's polls and
// of the forge's; the rows keep their names.
const (
	Tracker = "linear"
	Forge   = "github"
)

// Followed is one repository that zk follows with one project of the tracker,
// as a record keeps a copy of it.
type Followed struct {
	Repository string `json:"repository"`
	Project    string `json:"project"`
	Name       string `json:"name"`
}

// Poll is the record of the last poll of one outside service.
type Poll struct {
	// Service is when the background service that polled started.
	Service time.Time `json:"service"`
	// Following is what zk followed then.
	Following []Followed `json:"following"`
	// Asked is when the poll began, or zero when one is due, and Responded
	// when the outside service last responded.
	Asked     time.Time `json:"asked"`
	Responded time.Time `json:"answered"`
	// Failure is why it gave no response, or "", and Redirected whether that
	// is a redirect, which zk does not follow.
	Failure    string `json:"failure"`
	Redirected bool   `json:"redirected,omitempty"`
	// Until is when it may be asked again, when it said how long to wait.
	Until time.Time `json:"until"`
	// FollowedSince is the time from which zk writes down the changes of each
	// thing that it follows, by the thing's key.
	FollowedSince map[string]time.Time `json:"followedSince,omitempty"`
}

// Kept is what polling reads: what zk follows, when the background service
// started, and the record of the last poll of each service.
type Kept struct {
	// Following is all that zk follows, only to be compared and copied.
	Following []Followed
	// Projects are the followed projects of the tracker, each once, and
	// Repositories the followed repositories, each once whatever their case.
	Projects     []string
	Repositories []string
	// Started is when the background service that runs, or ran last,
	// started, or zero when none has.
	Started time.Time
	Tracker Poll
	Forge   Poll
}

// row is a row of the table state, with its JSON value read as text.
type row struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value string
}

// keptRow is a row of the table state that keeps a record.
type keptRow struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value encoded
}

// encoded is a record that the database takes as JSON text.
type encoded struct{ poll Poll }

// Value returns the text.
func (e encoded) Value() (driver.Value, error) {
	text, err := json.Marshal(e.poll)
	return string(text), err
}

// Read returns what s keeps of what zk follows and of the background
// service, then, in a second read, the record of each poll. A record that is
// not kept is a zero Poll.
func Read(ctx context.Context, s store.Store) (Kept, error) {
	state, err := store.ReadState(ctx, s)
	if err != nil {
		return Kept{}, err
	}
	k := Kept{
		Projects: state.Projects(), Repositories: state.Repositories(),
		Started: state.Service.Started,
	}
	for _, f := range state.Following {
		k.Following = append(k.Following, Followed(f))
	}
	err = s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []row
		err := tables.DB(tx).NewSelect().Model(&rows).
			Where("name IN (?)", bun.List([]string{Tracker, Forge})).Scan(ctx)
		for _, r := range rows {
			poll := &k.Tracker
			if r.Name == Forge {
				poll = &k.Forge
			}
			err = errors.Join(err, decoded(r.Value, poll))
		}
		return err
	})
	return k, err
}

// decoded decodes one stored JSON text into p.
func decoded(text string, p *Poll) error {
	if err := json.Unmarshal([]byte(text), p); err != nil {
		return fmt.Errorf("a stored JSON text: %w", err)
	}
	return nil
}

// Keep keeps p in s as the record of the service whose row is name.
func Keep(ctx context.Context, s store.Store, name string, p Poll) error {
	return s.Keep(ctx, tables.Does(tables.Queries().NewInsert().Replace().
		Model(&keptRow{Name: name, Value: encoded{p}})))
}
