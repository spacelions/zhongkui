// Package auth is the flow behind zk auth: it keeps the key for Linear, the
// only service, says whether Linear accepts the key that zk would use, and
// removes the kept one.
//
// zk uses the key in LINEAR_API_KEY, which cmd/zk reads, when it is more
// than blanks, and otherwise the one in the keychain. A key is kept only
// after Linear accepted it and the keychain took it, so a refused one leaves
// the kept one as it was. No error holds a key.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
)

// service names Linear's key in the keychain.
const service = "linear"

// Flow runs zk auth. Use New; the zero value can ask Linear nothing.
type Flow struct {
	keychain keychain.Keychain
	linear   linear.Client
	// envKey is the value of LINEAR_API_KEY without the blanks around it.
	envKey string
}

// New returns a flow that keeps keys in kc and asks client about them. envKey
// is the value of LINEAR_API_KEY. New trims it, since HTTP drops the blanks
// around a header's value: an answer that repeats the key holds it without
// them, and masking must look for that.
func New(kc keychain.Keychain, client linear.Client, envKey string) Flow {
	return Flow{
		keychain: kc, linear: client, envKey: strings.TrimSpace(envKey),
	}
}

// Status is what zk auth status reports.
type Status struct {
	// Found is whether there is a key. The fields below say nothing without
	// one.
	Found bool
	// FromEnv is whether the key is the one in LINEAR_API_KEY, rather than the
	// one in the keychain.
	FromEnv bool
	// Refused is whether Linear refused the key.
	Refused bool
	// Name is the name of the user the key belongs to, when Linear accepted
	// it.
	Name string
}

// Login keeps key in the keychain once Linear accepted it, and returns the
// name of its user.
func (f Flow) Login(ctx context.Context, key string) (string, error) {
	if key == "" {
		return "", errors.New("no key on standard input")
	}
	user, err := f.linear.Viewer(ctx, key)
	if errors.Is(err, linear.ErrRefused) {
		return "", errors.New(
			"the key was refused by Linear, so zk did not keep it",
		)
	}
	if err != nil {
		return "", err
	}
	if err := f.keychain.Set(ctx, service, key); err != nil {
		return "", fmt.Errorf("keeping the key in the keychain: %w", err)
	}
	return user.Name, nil
}

// Status asks Linear about the key that zk would use. It reads the keychain
// only when LINEAR_API_KEY is empty or only blanks.
func (f Flow) Status(ctx context.Context) (Status, error) {
	status := Status{Found: true, FromEnv: f.envKey != ""}
	key := f.envKey
	if !status.FromEnv {
		kept, err := f.keychain.Get(ctx, service)
		if errors.Is(err, keychain.ErrNotFound) {
			return Status{}, nil
		}
		if err != nil {
			return Status{}, fmt.Errorf(
				"reading the Linear key from the keychain: %w", err,
			)
		}
		key = kept
	}
	user, err := f.linear.Viewer(ctx, key)
	if errors.Is(err, linear.ErrRefused) {
		status.Refused = true
		return status, nil
	}
	if err != nil {
		return Status{}, err
	}
	status.Name = user.Name
	return status, nil
}

// Logout removes the key from the keychain.
func (f Flow) Logout(ctx context.Context) error {
	err := f.keychain.Delete(ctx, service)
	if errors.Is(err, keychain.ErrNotFound) {
		return errors.New("the keychain holds no Linear key")
	}
	if err != nil {
		return fmt.Errorf("removing the Linear key from the keychain: %w", err)
	}
	return nil
}
