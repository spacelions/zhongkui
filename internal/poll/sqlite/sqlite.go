// Package sqlite implements package poll's persistence guarantees in the
// "linear" and "github" rows of zk's table state through internal/store.
// Stored JSON keeps the exact field names (service, following, asked,
// answered, failure, redirected with omitempty, until, and followedSince with
// omitempty), and those of each following entry (repository, project and
// name). Unreadable stored JSON fails closed naming the failing row
// (poll record "<name>": a stored JSON text). Only cmd/zk/main.go wires this
// store into callers.
package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/store/tables"
)

// Rows of table state holding the tracker's and the forge's poll records.
const (
	trackerRow = "linear"
	forgeRow   = "github"
)

// Store persists tracker and forge poll records in the linear and github rows
// of table state via Load, SaveTracker, and SaveForge. Use New; the zero value
// can do nothing.
type Store struct{ store store.Store }

// New returns a Store backed by s.
func New(s store.Store) Store {
	return Store{store: s}
}

type entryJSON struct {
	Repository string `json:"repository"`
	Project    string `json:"project"`
	Name       string `json:"name"`
}

type recordJSON struct {
	Started       time.Time            `json:"service"`
	Following     []entryJSON          `json:"following"`
	Asked         time.Time            `json:"asked"`
	Responded     time.Time            `json:"answered"`
	Failure       string               `json:"failure"`
	Redirected    bool                 `json:"redirected,omitempty"`
	Until         time.Time            `json:"until"`
	FollowedSince map[string]time.Time `json:"followedSince,omitempty"`
}

type row struct {
	bun.BaseModel `bun:"table:state"`

	Name  string `bun:",pk"`
	Value string
}

// Load reads the background service's start time and then both poll records
// from table state. A missing poll row loads as a zero Record; unreadable JSON
// fails closed.
func (s Store) Load(ctx context.Context) (poll.Records, error) {
	state, err := store.ReadState(ctx, s.store)
	if err != nil {
		return poll.Records{}, err
	}
	out := poll.Records{Started: state.Service.Started}
	err = s.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var rows []row
		readErr := tables.DB(tx).NewSelect().Model(&rows).
			Where("name IN (?)", bun.List([]string{trackerRow, forgeRow})).
			Scan(ctx)
		for _, r := range rows {
			dst := &out.Tracker
			if r.Name == forgeRow {
				dst = &out.Forge
			}
			readErr = errors.Join(readErr, decodeRecord(r.Name, r.Value, dst))
		}
		return readErr
	})
	if err != nil {
		return poll.Records{}, err
	}
	return out, nil
}

// SaveTracker persists r in the linear row of table state.
func (s Store) SaveTracker(ctx context.Context, r poll.Record) error {
	return s.save(ctx, trackerRow, r)
}

// SaveForge persists r in the github row of table state.
func (s Store) SaveForge(ctx context.Context, r poll.Record) error {
	return s.save(ctx, forgeRow, r)
}

func (s Store) save(ctx context.Context, name string, r poll.Record) error {
	if r.IsZero() {
		return fmt.Errorf("%w: empty record", poll.ErrRecord)
	}
	text, err := json.Marshal(toRecordJSON(r))
	if err != nil {
		return err
	}
	return s.store.Keep(ctx, tables.Does(tables.Queries().NewInsert().
		Replace().Model(&row{
		Name:  name,
		Value: string(text),
	})))
}

func decodeRecord(name, text string, dst *poll.Record) error {
	var j recordJSON
	if err := json.Unmarshal([]byte(text), &j); err != nil {
		return fmt.Errorf("poll record %q: a stored JSON text: %w", name, err)
	}
	*dst = fromRecordJSON(j)
	return nil
}

func toRecordJSON(r poll.Record) recordJSON {
	var following []entryJSON
	if r.Following != nil {
		following = make([]entryJSON, len(r.Following))
		for i, e := range r.Following {
			following[i] = entryJSON{
				Repository: e.Repository,
				Project:    e.Project,
				Name:       e.Name,
			}
		}
	}
	return recordJSON{
		Started:       r.Started,
		Following:     following,
		Asked:         r.Asked,
		Responded:     r.Responded,
		Failure:       r.Failure,
		Redirected:    r.Redirected,
		Until:         r.Until,
		FollowedSince: r.FollowedSince,
	}
}

func fromRecordJSON(j recordJSON) poll.Record {
	var following []poll.Entry
	if j.Following != nil {
		following = make([]poll.Entry, len(j.Following))
		for i, e := range j.Following {
			following[i] = poll.Entry{
				Repository: e.Repository,
				Project:    e.Project,
				Name:       e.Name,
			}
		}
	}
	return poll.Record{
		Started:       j.Started,
		Following:     following,
		Asked:         j.Asked,
		Responded:     j.Responded,
		Failure:       j.Failure,
		Redirected:    j.Redirected,
		Until:         j.Until,
		FollowedSince: j.FollowedSince,
	}
}
