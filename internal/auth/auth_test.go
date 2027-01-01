package auth

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// fakeStore is a stand-in for Store: it keeps keys by service name, notes
// each call, and gives err, when it is set, for every call.
type fakeStore struct {
	keys  map[string]string
	calls []string
	err   error
}

// newStore returns a fakeStore that keeps kept, a key by service name.
func newStore(kept map[string]string) *fakeStore {
	if kept == nil {
		kept = map[string]string{}
	}
	return &fakeStore{keys: kept}
}

func (s *fakeStore) Set(_ context.Context, service, key string) error {
	s.calls = append(s.calls, "set "+service)
	if s.err != nil {
		return s.err
	}
	s.keys[service] = key
	return nil
}

func (s *fakeStore) Get(_ context.Context, service string) (string, error) {
	s.calls = append(s.calls, "get "+service)
	if s.err != nil {
		return "", s.err
	}
	key, ok := s.keys[service]
	if !ok {
		return "", ErrNotKept
	}
	return key, nil
}

func (s *fakeStore) Delete(_ context.Context, service string) error {
	s.calls = append(s.calls, "delete "+service)
	if s.err != nil {
		return s.err
	}
	if _, ok := s.keys[service]; !ok {
		return ErrNotKept
	}
	delete(s.keys, service)
	return nil
}

// fakeUsers is a stand-in for Users: it answers name, refused and err to
// every question, and notes each key it is asked about.
type fakeUsers struct {
	name    string
	refused bool
	err     error
	asked   []string
}

func (u *fakeUsers) Of(_ context.Context, key string) (string, bool, error) {
	u.asked = append(u.asked, key)
	return u.name, u.refused, u.err
}

// errStore is what a failing store gives.
var errStore = errors.New("security failed: exit status 51")

// TestLogin checks that a key is kept only once Linear accepted it, that a
// refused key or any failure to ask leaves the kept one as it was, and the
// texts of its errors.
func TestLogin(t *testing.T) {
	ctx := t.Context()
	store := newStore(nil)
	users := &fakeUsers{name: "Ada"}
	name, err := New(store, users, "").Login(ctx, "new-key")
	if err != nil || name != "Ada" || store.keys[linear] != "new-key" ||
		!slices.Equal(users.asked, []string{"new-key"}) {
		t.Errorf("Login = %q, %v; kept %v, asked %v", name, err, store.keys,
			users.asked)
	}

	store = newStore(nil)
	users = &fakeUsers{}
	_, err = New(store, users, "").Login(ctx, "")
	if err == nil || err.Error() != "no key on standard input" ||
		len(users.asked) != 0 || len(store.calls) != 0 {
		t.Errorf("Login without a key: %v; asked %v, store %v", err,
			users.asked, store.calls)
	}

	// A refusal, and an error that comes with one, fail before the store.
	asking := errors.New("asking Linear whose key it is: status 500")
	for _, answer := range []*fakeUsers{
		{name: "Ada", refused: true},
		{name: "Ada", refused: true, err: asking},
		{name: "Ada", err: asking},
	} {
		old := newStore(map[string]string{linear: "old-key"})
		want := "the key was refused by Linear, so zk did not keep it"
		if answer.err != nil {
			want = answer.err.Error()
		}
		_, err := New(old, answer, "").Login(ctx, "new-key")
		if err == nil || err.Error() != want || len(old.calls) != 0 ||
			old.keys[linear] != "old-key" {
			t.Errorf("Login with %+v: %v, want %q; store %v, kept %v", answer,
				err, want, old.calls, old.keys)
		}
	}

	store = newStore(nil)
	store.err = errStore
	_, err = New(store, &fakeUsers{name: "Ada"}, "").Login(ctx, "new-key")
	want := "keeping the key in the keychain: " + errStore.Error()
	if !errors.Is(err, errStore) || err.Error() != want {
		t.Errorf("Login with a failing store: %v, want %q", err, want)
	}
}

// TestLoginWithBlanks checks that Login drops the blanks around the key it is
// given, so that Linear is asked about the bare key and the store keeps it,
// and that a key of blanks alone is no key.
func TestLoginWithBlanks(t *testing.T) {
	ctx := t.Context()
	store := newStore(nil)
	users := &fakeUsers{name: "Ada"}
	name, err := New(store, users, "").Login(ctx, "  new-key \t\n")
	if err != nil || name != "Ada" || store.keys[linear] != "new-key" ||
		!slices.Equal(users.asked, []string{"new-key"}) {
		t.Errorf("Login with blanks = %q, %v; kept %q, asked %q", name, err,
			store.keys, users.asked)
	}

	store = newStore(nil)
	users = &fakeUsers{name: "Ada"}
	_, err = New(store, users, "").Login(ctx, " \n")
	if err == nil || err.Error() != "no key on standard input" ||
		len(users.asked) != 0 || len(store.calls) != 0 {
		t.Errorf("Login with only blanks: %v; asked %q, store %v", err,
			users.asked, store.calls)
	}
}

// TestStatus checks which key status asks Linear about, where it says that
// key comes from, and that any failure to ask is an error, not a refusal.
func TestStatus(t *testing.T) {
	ctx := t.Context()
	store := newStore(map[string]string{linear: "kept-key"})
	users := &fakeUsers{name: "Ada"}
	status, err := New(store, users, " env-key \n").Status(ctx)
	want := Status{Found: true, FromEnv: true, Name: "Ada"}
	if err != nil || status != want || len(store.calls) != 0 ||
		!slices.Equal(users.asked, []string{"env-key"}) {
		t.Errorf("Status with LINEAR_API_KEY = %+v, %v; store %v, asked %v",
			status, err, store.calls, users.asked)
	}

	users = &fakeUsers{name: "Ada"}
	status, err = New(store, users, " \t").Status(ctx)
	want = Status{Found: true, Name: "Ada"}
	if err != nil || status != want ||
		!slices.Equal(users.asked, []string{"kept-key"}) {
		t.Errorf("Status with a kept key = %+v, %v; asked %v", status, err,
			users.asked)
	}

	// A refused key has no name, whatever Users gives with the refusal.
	users = &fakeUsers{name: "Ada", refused: true}
	status, err = New(store, users, "").Status(ctx)
	if err != nil || status != (Status{Found: true, Refused: true}) {
		t.Errorf("Status of a refused key = %+v, %v", status, err)
	}

	asking := errors.New("asking Linear whose key it is: status 500")
	for _, answer := range []*fakeUsers{
		{err: asking}, {refused: true, err: asking},
	} {
		got, err := New(store, answer, "").Status(ctx)
		if !errors.Is(err, asking) || got != (Status{}) {
			t.Errorf("Status with %+v = %+v, %v", answer, got, err)
		}
	}

	users = &fakeUsers{name: "Ada"}
	status, err = New(newStore(nil), users, "").Status(ctx)
	if err != nil || status != (Status{}) || len(users.asked) != 0 {
		t.Errorf("Status without a key = %+v, %v; asked %v", status, err,
			users.asked)
	}

	users = &fakeUsers{name: "Ada"}
	blank := newStore(map[string]string{linear: " \t "})
	_, err = New(blank, users, "").Status(ctx)
	wantBlank := "reading the Linear key from the keychain: the kept key is " +
		"only blanks"
	if err == nil || err.Error() != wantBlank || len(users.asked) != 0 {
		t.Errorf("Status with a kept key of blanks: %v, want %q; asked %v",
			err, wantBlank, users.asked)
	}

	failing := newStore(nil)
	failing.err = errStore
	_, err = New(failing, users, "").Status(ctx)
	wantErr := "reading the Linear key from the keychain: " + errStore.Error()
	if !errors.Is(err, errStore) || err.Error() != wantErr {
		t.Errorf("Status with a failing store: %v, want %q", err, wantErr)
	}
}

// TestLogout checks that logout removes the kept key, and the texts of its
// errors.
func TestLogout(t *testing.T) {
	ctx := t.Context()
	store := newStore(map[string]string{linear: "kept-key"})
	keys := New(store, &fakeUsers{}, "env-key")
	if err := keys.Logout(ctx); err != nil || len(store.keys) != 0 {
		t.Errorf("Logout: %v; kept %v", err, store.keys)
	}
	err := keys.Logout(ctx)
	if err == nil || err.Error() != "the keychain holds no Linear key" {
		t.Errorf("Logout without a kept key: %v", err)
	}
	store.err = errStore
	err = keys.Logout(ctx)
	want := "removing the Linear key from the keychain: " + errStore.Error()
	if !errors.Is(err, errStore) || err.Error() != want {
		t.Errorf("Logout with a failing store: %v, want %q", err, want)
	}
}

// TestKey checks that the environment's key comes before the kept one, that
// both are used without their blanks, that a kept key of blanks alone is an
// error, and that the store is read only without an environment key.
func TestKey(t *testing.T) {
	ctx := t.Context()
	store := newStore(nil)
	keys := New(store, &fakeUsers{}, "")
	key, fromEnv, err := keys.key(ctx, " from-env \n")
	if err != nil || key != "from-env" || !fromEnv || len(store.calls) != 0 {
		t.Errorf("key with an environment key = %q, %v, %v; store %v", key,
			fromEnv, err, store.calls)
	}
	if _, _, err := keys.key(ctx, " "); !errors.Is(err, ErrNotKept) {
		t.Errorf("key without any: %v, want ErrNotKept", err)
	}
	store.keys[linear] = "kept-key"
	key, fromEnv, err = keys.key(ctx, "")
	if err != nil || key != "kept-key" || fromEnv {
		t.Errorf("key with a kept key = %q, %v, %v", key, fromEnv, err)
	}
	store.keys[linear] = " \tkept-key \t"
	key, fromEnv, err = keys.key(ctx, "")
	if err != nil || key != "kept-key" || fromEnv {
		t.Errorf("key with blanks around the kept key = %q, %v, %v", key,
			fromEnv, err)
	}
	store.keys[linear] = " \t "
	key, _, err = keys.key(ctx, "")
	if !errors.Is(err, errBlankKept) || key != "" {
		t.Errorf("key with a kept key of blanks = %q, %v, want errBlankKept",
			key, err)
	}
}

// TestLinearKey checks that zk's commands use LINEAR_API_KEY before the kept
// key, and the texts of its errors.
func TestLinearKey(t *testing.T) {
	ctx := t.Context()
	store := newStore(map[string]string{linear: "kept-key"})
	key, err := New(store, &fakeUsers{}, " env-key ").LinearKey(ctx)
	if err != nil || key != "env-key" || len(store.calls) != 0 {
		t.Errorf("LinearKey with LINEAR_API_KEY = %q, %v; store %v", key, err,
			store.calls)
	}
	key, err = New(store, &fakeUsers{}, "").LinearKey(ctx)
	if err != nil || key != "kept-key" {
		t.Errorf("LinearKey with a kept key = %q, %v", key, err)
	}
	_, err = New(newStore(nil), &fakeUsers{}, " ").LinearKey(ctx)
	want := "no Linear key: LINEAR_API_KEY is not set, and the keychain " +
		"holds none; see zk auth login --help"
	if err == nil || err.Error() != want {
		t.Errorf("LinearKey without a key: %v, want %q", err, want)
	}
	store.err = errStore
	_, err = New(store, &fakeUsers{}, "").LinearKey(ctx)
	want = "reading the Linear key from the keychain: " + errStore.Error()
	if !errors.Is(err, errStore) || err.Error() != want {
		t.Errorf("LinearKey with a failing store: %v, want %q", err, want)
	}
}

// TestKeptLinearKey checks that the background service uses only the kept
// key, even when LINEAR_API_KEY is set, and the texts of its errors.
func TestKeptLinearKey(t *testing.T) {
	ctx := t.Context()
	store := newStore(map[string]string{linear: "kept-key"})
	key, err := New(store, &fakeUsers{}, "env-key").KeptLinearKey(ctx)
	if err != nil || key != "kept-key" ||
		!slices.Equal(store.calls, []string{"get linear"}) {
		t.Errorf("KeptLinearKey = %q, %v; store %v", key, err, store.calls)
	}
	_, err = New(newStore(nil), &fakeUsers{}, "env-key").KeptLinearKey(ctx)
	want := "no Linear key: the keychain holds none; see zk auth login --help"
	if err == nil || err.Error() != want {
		t.Errorf("KeptLinearKey without a kept key: %v, want %q", err, want)
	}
	store.err = errStore
	_, err = New(store, &fakeUsers{}, "").KeptLinearKey(ctx)
	want = "reading the Linear key from the keychain: " + errStore.Error()
	if !errors.Is(err, errStore) || err.Error() != want {
		t.Errorf("KeptLinearKey with a failing store: %v, want %q", err, want)
	}
}

// TestNoErrorHoldsTheKey checks that no error that auth makes holds the key
// it was given, from standard input, LINEAR_API_KEY or the store.
func TestNoErrorHoldsTheKey(t *testing.T) {
	const secret = "lin_api_secret"
	ctx := t.Context()
	failing := func(kept map[string]string) *fakeStore {
		store := newStore(kept)
		store.err = errStore
		return store
	}
	kept := map[string]string{linear: secret}
	refused := &fakeUsers{refused: true}
	for name, run := range map[string]func() error{
		"Login refused": func() error {
			_, err := New(newStore(nil), refused, "").Login(ctx, secret)
			return err
		},
		"Login failing store": func() error {
			_, err := New(failing(nil), &fakeUsers{}, "").Login(ctx, secret)
			return err
		},
		"Status failing store": func() error {
			_, err := New(failing(kept), &fakeUsers{}, "").Status(ctx)
			return err
		},
		"Logout failing store": func() error {
			return New(failing(kept), &fakeUsers{}, secret).Logout(ctx)
		},
		"Logout without a kept key": func() error {
			return New(newStore(nil), &fakeUsers{}, secret).Logout(ctx)
		},
		"LinearKey failing store": func() error {
			_, err := New(failing(kept), &fakeUsers{}, "").LinearKey(ctx)
			return err
		},
		"KeptLinearKey without a kept key": func() error {
			_, err := New(newStore(nil), &fakeUsers{}, secret).
				KeptLinearKey(ctx)
			return err
		},
		"KeptLinearKey failing store": func() error {
			_, err := New(failing(kept), &fakeUsers{}, secret).
				KeptLinearKey(ctx)
			return err
		},
	} {
		err := run()
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
