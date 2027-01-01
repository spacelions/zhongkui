package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
)

func opened(t *testing.T, statements ...string) (store.Store, string) {
	t.Helper()
	home := t.TempDir()
	s := store.New(home)
	if err := s.Open(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	db := database(t, home)
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	return s, home
}

func database(t *testing.T, home string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func mustRepo(t *testing.T, raw string) sharedkernel.Repository {
	t.Helper()
	repo, err := follow.ParseRepository(raw)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func mustProject(t *testing.T, id, name string) follow.Project {
	t.Helper()
	p, err := follow.NewProject(id, name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustFollowed(
	t *testing.T, raw string, projects ...follow.Project,
) follow.Followed {
	t.Helper()
	item, err := follow.NewFollowed(mustRepo(t, raw), projects)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func flatten(list follow.List) []string {
	var out []string
	for _, item := range list.All() {
		repo := item.Repository().String()
		for _, p := range item.Projects() {
			out = append(out, repo+"|"+p.ID()+"|"+p.Name())
		}
	}
	return out
}

func TestEmptyAndDomainOrdering(t *testing.T) {
	s, _ := opened(t)
	st := New(s)
	if got, err := st.Load(t.Context()); !got.Empty() || err != nil {
		t.Errorf("empty table: got %+v, %v", got, err)
	}
	s, _ = opened(t, `insert into following values
		('o/s', 'q', 'two'), ('o/r', 'q', 'two'), ('a/b', 'p', 'one'),
		('o/r', 'p', 'one')`)
	got, err := New(s).Load(t.Context())
	want := []string{
		"a/b|p|one",
		"o/r|p|one",
		"o/r|q|two",
		"o/s|q|two",
	}
	if err != nil || !slices.Equal(flatten(got), want) {
		t.Errorf("Load() = %v, %v; want %v", flatten(got), err, want)
	}
}

func TestSaveAndDeleteCaseInsensitively(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t)
	st := New(s)
	p1 := mustProject(t, "p", "one")
	p2 := mustProject(t, "q", "two")
	p3 := mustProject(t, "r", "three")

	if err := st.Save(ctx, mustFollowed(t, "a/b", p1)); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, mustFollowed(t, "o/r", p1, p2)); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, mustFollowed(t, "O/R", p3)); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(ctx)
	want := []string{"a/b|p|one", "O/R|r|three"}
	if err != nil || !slices.Equal(flatten(got), want) {
		t.Errorf("after save: %v, %v; want %v", flatten(got), err, want)
	}
	if err := st.Delete(ctx, mustRepo(t, "o/r")); err != nil {
		t.Fatal(err)
	}
	got, err = st.Load(ctx)
	if err != nil || !slices.Equal(flatten(got), want[:1]) {
		t.Errorf("after delete: %v, %v; want %v", flatten(got), err, want[:1])
	}
}

func TestSaveAndDeleteExplicitCollateNoCase(t *testing.T) {
	ctx := t.Context()
	// Verify SQL itself specifies COLLATE NOCASE even without DDL collation.
	s, _ := opened(t,
		`drop table following`,
		`create table following (
			repository text not null,
			project text not null,
			name text not null,
			primary key (repository, project)
		) strict`)
	st := New(s)
	p1 := mustProject(t, "p", "one")
	p2 := mustProject(t, "q", "two")
	if err := st.Save(ctx, mustFollowed(t, "o/r", p1)); err != nil {
		t.Fatal(err)
	}
	if err := st.Save(ctx, mustFollowed(t, "O/R", p2)); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(ctx)
	if err != nil || !slices.Equal(flatten(got), []string{"O/R|q|two"}) {
		t.Errorf("after binary-table save: %v, %v", flatten(got), err)
	}
	if err := st.Delete(ctx, mustRepo(t, "o/r")); err != nil {
		t.Fatal(err)
	}
	got, err = st.Load(ctx)
	if err != nil || !got.Empty() {
		t.Errorf("after binary-table delete: %v, %v", flatten(got), err)
	}
}

// TestProjectIDsKeepTheirCase checks that projects whose IDs differ only in
// letter case are saved and loaded as two projects of one repository.
func TestProjectIDsKeepTheirCase(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t)
	st := New(s)
	item := mustFollowed(t, "o/r",
		mustProject(t, "p1", "one"), mustProject(t, "P1", "two"))
	if err := st.Save(ctx, item); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(ctx)
	want := []string{"o/r|p1|one", "o/r|P1|two"}
	if err != nil || !slices.Equal(flatten(got), want) {
		t.Errorf("Load() = %v, %v; want %v", flatten(got), err, want)
	}
}

func TestSaveAllOrNothing(t *testing.T) {
	ctx := t.Context()
	s, _ := opened(t,
		`insert into following values ('o/r', 'p', 'one')`,
		`create trigger refuse_second before insert on following
			when new.project = 'q'
			begin select raise(abort, 'refused'); end`)
	st := New(s)
	item := mustFollowed(t, "o/r",
		mustProject(t, "p2", "alpha"),
		mustProject(t, "q", "beta"),
	)
	if err := st.Save(ctx, item); err == nil {
		t.Error("expected trigger rollback failure")
	}
	got, err := st.Load(ctx)
	want := []string{"o/r|p|one"}
	if err != nil || !slices.Equal(flatten(got), want) {
		t.Errorf("after failed save: %v, %v; want %v", flatten(got), err, want)
	}
}

func TestValidationAndDatabaseFailures(t *testing.T) {
	s, _ := opened(t, `drop table following`)
	st := New(s)
	if got, err := st.Load(t.Context()); !got.Empty() || err == nil {
		t.Errorf("load without table: %+v, %v", got, err)
	}
	var zeroItem follow.Followed
	if err := st.Save(t.Context(), zeroItem); !errors.Is(
		err, follow.ErrFollowed,
	) {
		t.Errorf("save zero entry = %v; want ErrFollowed", err)
	}
	var zeroRepo sharedkernel.Repository
	if err := st.Delete(t.Context(), zeroRepo); !errors.Is(
		err, follow.ErrNoRepository,
	) || !errors.Is(err, sharedkernel.ErrRepository) {
		t.Errorf("delete zero repo = %v; want ErrNoRepository, ErrRepository",
			err)
	}

	intact, _ := opened(t, `insert into following values ('o/r', 'p', 'one')`)
	intactStore := New(intact)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := intactStore.Load(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Load err = %v; want context.Canceled", err)
	}
	if err := intactStore.Save(
		canceled, mustFollowed(t, "o/r", mustProject(t, "q", "two")),
	); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Save err = %v; want context.Canceled", err)
	}
	if err := intactStore.Delete(
		canceled, mustRepo(t, "o/r"),
	); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled Delete err = %v; want context.Canceled", err)
	}
	got, err := intactStore.Load(t.Context())
	if err != nil || !slices.Equal(flatten(got), []string{"o/r|p|one"}) {
		t.Errorf("row after canceled ops = %v, %v; want [o/r|p|one]",
			flatten(got), err)
	}
}

func TestSQLSpecialCharactersInProjectAndName(t *testing.T) {
	const odd = `'?0 ?'); drop table issues; --`
	s, _ := opened(t)
	st := New(s)
	project := mustProject(t, "p"+odd, odd)
	if err := st.Save(t.Context(), mustFollowed(t, "o/r", project)); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(t.Context())
	want := []string{"o/r|" + project.ID() + "|" + project.Name()}
	if err != nil || !slices.Equal(flatten(got), want) {
		t.Errorf("Load() = %v, %v; want %v", flatten(got), err, want)
	}
}

func TestLoadRefusesCorruptRows(t *testing.T) {
	// The STRICT primary key rejects NULL on insert, so "" covers empty values.
	for _, bad := range []string{
		"",
		"bad name",
		"./..",
		"o /r",
		"o/r\nforged\x1b[2J\x00",
	} {
		t.Run(fmt.Sprintf("repo_%q", bad), func(t *testing.T) {
			s, home := opened(t,
				`insert into following values ('a/b', 'p1', 'ok')`)
			if _, err := database(t, home).ExecContext(t.Context(),
				`insert into following values (?, 'p2', 'bad')`, bad,
			); err != nil {
				t.Fatal(err)
			}
			got, err := New(s).Load(t.Context())
			wantQuoted := fmt.Sprintf("%q", bad)
			if !got.Empty() || err == nil ||
				!errors.Is(err, sharedkernel.ErrRepository) ||
				!strings.Contains(err.Error(), wantQuoted) {
				t.Errorf("Load() = %+v, %v; want wrapped error naming %s",
					got, err, wantQuoted)
			}
		})
	}

	for name, tc := range map[string]struct {
		stmts       []string
		wantErr     error
		wantContain string
	}{
		"blank_project_id": {
			[]string{`insert into following values ('o/r', '  ', 'one')`},
			follow.ErrProject, `followed repository "o/r", project "  "`,
		},
		"blank_project_name": {
			[]string{`insert into following values ('o/r', 'p1', '  ')`},
			follow.ErrProject, `followed repository "o/r", project "p1"`,
		},
		"case_conflict": {
			[]string{`insert into following values ('o/r', 'p1', 'one'), ('O/R', 'p2', 'two')`},
			follow.ErrFollowed, `"O/R"`,
		},
		// Only a table without the primary key can hold a project twice.
		"duplicate_project": {
			[]string{
				`drop table following`,
				`create table following (
					repository text not null,
					project text not null,
					name text not null
				) strict`,
				`insert into following values ('o/r', 'p1', 'one'), ('o/r', 'p1', 'two')`,
			},
			follow.ErrFollowed, `followed repository "o/r": `,
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := opened(t, tc.stmts...)
			got, err := New(s).Load(t.Context())
			if !got.Empty() || !errors.Is(err, tc.wantErr) ||
				!strings.Contains(err.Error(), tc.wantContain) {
				t.Errorf("Load() = %+v, %v; want %v containing %s",
					got, err, tc.wantErr, tc.wantContain)
			}
		})
	}
}
