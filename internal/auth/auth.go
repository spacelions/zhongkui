// Package auth is zk's keys: which key zk uses for Linear, the only service,
// keeping a key only after Linear accepted it, whether Linear accepts the key
// that zk would use, and removing the kept one. zk auth runs it, zk dashboard
// gets Linear's key from it, and so does zk's background service.
//
// zk uses the key in LINEAR_API_KEY, which cmd/zk reads, when it is more than
// blanks, and otherwise the kept one; the background service, which has no
// LINEAR_API_KEY, uses only the kept one. A key is kept without the blanks
// around it, and only after Linear accepted it and the store took it, so a
// refused one leaves the kept one as it was. A kept key is used without the
// blanks around it too, since another program may have kept it with them, and
// one of blanks alone is an error. No error that auth makes holds a
// key; an error from Users passes through as it is, so it holds none only
// because the tracker's lookup keeps the key out of its errors.
//
// A kept key is identified by its service's name, such as linear. Package
// internal/auth/keychain keeps keys in the macOS keychain and keeps these
// guarantees, proved by its tests through a stand-in for security:
//
//   - a key is kept in the entry zk:<service>, with the account zk;
//   - keeping a key replaces the one that was kept;
//   - a key never goes on a command line;
//   - nothing that security prints ends up in an error;
//   - reading or removing a key that is not kept gives ErrNotKept.
//
// auth declares the Store and Users it needs, and cmd/zk/main.go hands it
// internal/auth/keychain and the tracker's piece that asks Linear whose a key
// is.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// linear is the service name of Linear's key.
const linear = "linear"

// ErrNotKept means that no key is kept for the service.
var ErrNotKept = errors.New("no key is kept for the service")

// errBlankKept means that the kept key is only blanks.
var errBlankKept = errors.New("the kept key is only blanks")

// Store keeps keys by service name.
type Store interface {
	// Set keeps key as the key of service, in place of any that is kept.
	Set(ctx context.Context, service, key string) error
	// Get returns the key of service, or ErrNotKept when none is kept.
	Get(ctx context.Context, service string) (string, error)
	// Delete removes the key of service, or gives ErrNotKept when none is
	// kept.
	Delete(ctx context.Context, service string) error
}

// Users asks Linear whose a key is.
type Users interface {
	// Of returns the name of the user that key belongs to, and whether Linear
	// refused the key. A refused key gives no error.
	Of(ctx context.Context, key string) (name string, refused bool, err error)
}

// Keys is zk's keys. Use New; the zero value can do nothing.
type Keys struct {
	store Store
	users Users
	// envKey is the value of LINEAR_API_KEY.
	envKey string
}

// New returns zk's keys, kept in store, with users to ask Linear whose a key
// is. envKey is the value of LINEAR_API_KEY.
func New(store Store, users Users, envKey string) Keys {
	return Keys{store: store, users: users, envKey: envKey}
}

// Status is what zk auth status reports. Its zero value means that there is
// no key.
type Status struct {
	// Found is whether there is a key. The fields below say nothing without
	// one.
	Found bool
	// FromEnv is whether the key is the one in LINEAR_API_KEY, rather than the
	// kept one.
	FromEnv bool
	// Refused is whether Linear refused the key.
	Refused bool
	// Name is the name of the user the key belongs to, when Linear accepted
	// it.
	Name string
}

// Login keeps key once Linear accepted it, and returns the name of its user.
// It drops the blanks around key first, as key does for LINEAR_API_KEY, so
// that Linear is asked about, and the store keeps, the key without them.
func (k Keys) Login(ctx context.Context, key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", errors.New("no key on standard input")
	}
	name, refused, err := k.users.Of(ctx, key)
	if err != nil {
		return "", err
	}
	if refused {
		return "", errors.New(
			"the key was refused by Linear, so zk did not keep it",
		)
	}
	if err := k.store.Set(ctx, linear, key); err != nil {
		return "", fmt.Errorf("keeping the key in the keychain: %w", err)
	}
	return name, nil
}

// Status asks Linear about the key that zk would use. It reads the store only
// when LINEAR_API_KEY is empty or only blanks.
func (k Keys) Status(ctx context.Context) (Status, error) {
	key, fromEnv, err := k.key(ctx, k.envKey)
	if errors.Is(err, ErrNotKept) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, fmt.Errorf(
			"reading the Linear key from the keychain: %w", err,
		)
	}
	status := Status{Found: true, FromEnv: fromEnv}
	name, refused, err := k.users.Of(ctx, key)
	if err != nil {
		return Status{}, err
	}
	if refused {
		status.Refused = true
		return status, nil
	}
	status.Name = name
	return status, nil
}

// Logout removes the kept key.
func (k Keys) Logout(ctx context.Context) error {
	err := k.store.Delete(ctx, linear)
	if errors.Is(err, ErrNotKept) {
		return errors.New("the keychain holds no Linear key")
	}
	if err != nil {
		return fmt.Errorf("removing the Linear key from the keychain: %w", err)
	}
	return nil
}

// LinearKey returns the Linear key that zk's commands use: the one in
// LINEAR_API_KEY before the kept one. Its error says why there is none.
func (k Keys) LinearKey(ctx context.Context) (string, error) {
	return k.linearKey(ctx, k.envKey, "LINEAR_API_KEY is not set, and ")
}

// KeptLinearKey is LinearKey for zk's background service, which has no
// LINEAR_API_KEY: it returns the kept key only, and its error names the
// keychain alone.
func (k Keys) KeptLinearKey(ctx context.Context) (string, error) {
	return k.linearKey(ctx, "", "")
}

// linearKey returns the key that key chooses with envKey. Its error for a
// missing key says unset before what the keychain holds.
func (k Keys) linearKey(
	ctx context.Context, envKey, unset string,
) (string, error) {
	key, _, err := k.key(ctx, envKey)
	if errors.Is(err, ErrNotKept) {
		return "", errors.New("no Linear key: " + unset +
			"the keychain holds none; see zk auth login --help")
	}
	if err != nil {
		return "", fmt.Errorf(
			"reading the Linear key from the keychain: %w", err,
		)
	}
	return key, nil
}

// key returns the Linear key that zk uses: envKey, the value of
// LINEAR_API_KEY, when that is more than blanks, and otherwise the kept one.
// It also reports whether the key is envKey. The blanks around either key are
// dropped, since HTTP drops those around a header's value: an answer that
// repeats the key holds it without them, and masking must look for that. A
// kept key of blanks alone gives errBlankKept. The store is read only when
// envKey gives no key.
func (k Keys) key(ctx context.Context, envKey string) (string, bool, error) {
	if key := strings.TrimSpace(envKey); key != "" {
		return key, true, nil
	}
	key, err := k.store.Get(ctx, linear)
	if err != nil {
		return "", false, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", false, errBlankKept
	}
	return key, false, nil
}
