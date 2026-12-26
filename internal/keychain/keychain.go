// Package keychain keeps, reads and removes keys in the default keychain, the
// login keychain on macOS unless the user changed it, through macOS's own
// security command. It decides nothing.
//
// An entry is a generic password with the service name zk:<service>, such as
// zk:linear, and the account name zk, so that
// security find-generic-password -a zk -s zk:linear finds it from any shell.
// Key gives the key that zk uses: the one in the service's environment
// variable, which the caller hands it, before the kept one.
//
// security runs by name, from PATH. A key is written through security -i,
// which reads the command from standard input, so it is never on a command
// line, where other programs could see it. That line is split at spaces, its
// quotes and backslashes change words, it is cut at 4,095 characters, and it
// counts only with its newline; so Set takes a service and a key only when
// they reach security as they are. Nothing that security prints is repeated
// in an error: what it prints when it reads a key is the key.
package keychain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Linear is the service name of Linear's key.
const Linear = "linear"

const (
	// account is the account name of every entry.
	account = "zk"
	// prefix starts the service name of every entry.
	prefix = "zk:"
	// maxWord is the longest service or key that Set takes.
	maxWord = 1024
	// noEntry is security's exit code for a missing entry: the low byte of
	// errSecItemNotFound, -25300.
	noEntry = 44
)

// ErrNotFound means that the keychain holds no entry for the service.
var ErrNotFound = errors.New("the keychain holds no such entry")

var (
	errService = errors.New("security cannot take this service name")
	errKey     = errors.New("security cannot take this key: it must be " +
		"printable ASCII without spaces, quotes or backslashes, not start " +
		"with -, and be at most 1024 characters")
)

// Keychain is the default keychain.
type Keychain struct{}

// Set keeps key as the key of service, in place of any that is kept.
func (Keychain) Set(ctx context.Context, service, key string) error {
	if !isWord(service) {
		return errService
	}
	if !isWord(key) {
		return errKey
	}
	line := "add-generic-password -U -a " + account + " -s " + prefix +
		service + " -w " + key + "\n"
	_, err := run(ctx, line, "-i")
	return err
}

// Get returns the key of service.
func (Keychain) Get(ctx context.Context, service string) (string, error) {
	if service == "" {
		return "", errService
	}
	out, err := run(ctx, "",
		"find-generic-password", "-a", account, "-s", prefix+service, "-w")
	if err != nil {
		return "", missing(err)
	}
	key := strings.TrimSuffix(string(out), "\n")
	if key == "" {
		return "", errors.New("security printed no key")
	}
	return key, nil
}

// Key returns the key that zk uses for service: envKey, the value of its
// environment variable, when that is more than blanks, and otherwise the kept
// one. It also reports whether the key is envKey. The blanks around envKey are
// dropped, since HTTP drops those around a header's value: an answer that
// repeats the key holds it without them, and masking must look for that. The
// keychain is read only when envKey gives no key.
func (k Keychain) Key(
	ctx context.Context, service, envKey string,
) (string, bool, error) {
	if key := strings.TrimSpace(envKey); key != "" {
		return key, true, nil
	}
	key, err := k.Get(ctx, service)
	return key, false, err
}

// LinearKey returns the Linear key that zk uses, which Key chooses with
// envKey, the value of LINEAR_API_KEY. Its error says why there is none.
func (k Keychain) LinearKey(
	ctx context.Context, envKey string,
) (string, error) {
	return k.linearKey(ctx, envKey, "LINEAR_API_KEY is not set, and ")
}

// KeptLinearKey is LinearKey for zk's background service, which has no
// LINEAR_API_KEY: its error names the keychain alone.
func (k Keychain) KeptLinearKey(ctx context.Context) (string, error) {
	return k.linearKey(ctx, "", "")
}

// linearKey is LinearKey, whose error for a missing key says unset before what
// the keychain holds.
func (k Keychain) linearKey(
	ctx context.Context, envKey, unset string,
) (string, error) {
	key, _, err := k.Key(ctx, Linear, envKey)
	if errors.Is(err, ErrNotFound) {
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

// Delete removes the key of service.
func (Keychain) Delete(ctx context.Context, service string) error {
	if service == "" {
		return errService
	}
	_, err := run(ctx, "",
		"delete-generic-password", "-a", account, "-s", prefix+service)
	return missing(err)
}

// isWord reports whether s reaches security as it is in a line of security -i.
func isWord(s string) bool {
	if s == "" || len(s) > maxWord || s[0] == '-' {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r <= ' ' || r > '~' || strings.ContainsRune(`"'\`, r)
	})
}

// missing returns ErrNotFound in place of the error for security's exit code
// for a missing entry, and any other err as it is.
func missing(err error) error {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if ok && exit.ExitCode() == noEntry {
		return ErrNotFound
	}
	return err
}

// run runs security with args and stdin, and returns its standard output. Its
// standard error is dropped.
func run(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "security", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		// Canceled: security was killed, or never started.
		return nil, fmt.Errorf("security was interrupted: %w", ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("security failed: %w", err)
	}
	return stdout.Bytes(), nil
}
