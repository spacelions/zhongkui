package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// NewForService is New for zk's background service, which takes its token from
// gh's own login alone: it reads no token from the environment, gh gets none
// from there either, and the error for a missing token names gh auth token
// alone.
func NewForService(baseURL string) Client {
	client := New(baseURL)
	client.token.service = true
	return client
}

// tokenSource gets the token and keeps it until it is refused. It is safe for
// concurrent use.
type tokenSource struct {
	mu    sync.Mutex
	token string
	// service is set for the client of NewForService.
	service bool
}

// get returns the kept token, and fetches it when there is none yet.
func (s *tokenSource) get(ctx context.Context, host string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keptOrFetched(ctx, host)
}

// renew forgets refused, a token that the server refused, and returns the one
// to use now. When another call has already kept a newer token, that is the
// one, so calls refused at the same moment fetch once between them.
func (s *tokenSource) renew(
	ctx context.Context, host, refused string,
) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == refused {
		s.token = ""
	}
	return s.keptOrFetched(ctx, host)
}

// keptOrFetched is get for a caller that holds mu.
func (s *tokenSource) keptOrFetched(
	ctx context.Context, host string,
) (string, error) {
	if s.token != "" {
		return s.token, nil
	}
	token, err := fetchToken(ctx, host, s.service)
	if err != nil {
		return "", err
	}
	s.token = token
	return token, nil
}

// holdsToken reports whether variable, a name=value pair of the environment,
// is one that gh takes a token from.
func holdsToken(variable string) bool {
	name, _, _ := strings.Cut(variable, "=")
	switch name {
	case "GITHUB_TOKEN", "GH_TOKEN",
		"GITHUB_ENTERPRISE_TOKEN", "GH_ENTERPRISE_TOKEN":
		return true
	}
	return false
}

// fetchToken returns the token in GITHUB_TOKEN, or else the one that gh
// holds for host, a host name that a request goes to. gh takes the host from
// GH_HOST. Without it, gh picks its only login, whichever server that is,
// and one server's token would go to another. Blanks around the variable's
// value are dropped: HTTP drops those at the end, so a response that repeats
// the token without them would not be masked. The error for no token names
// GITHUB_TOKEN. For the service's client no variable is read, and gh is run
// without those that hold a token.
func fetchToken(
	ctx context.Context, host string, service bool,
) (string, error) {
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token != "" && !service {
		return token, nil
	}
	// GitHub's public API has a host of its own; gh knows it as github.com.
	if host == "api.github.com" {
		host = "github.com"
	}
	// noLogin starts every error that says why gh gave no token.
	noLogin := "no GitHub token: GITHUB_TOKEN is not set, and gh auth token"
	env := os.Environ()
	if service {
		noLogin = "no GitHub token: gh auth token"
		env = slices.DeleteFunc(env, holdsToken)
	}
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	// The last value of a variable wins, over one that the user has set too.
	env = append(env, "GH_HOST="+host)
	cmd.Env = env
	// What gh prints on stderr is dropped, and its stdout is only ever the
	// token: neither is repeated in an error.
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		// Canceled: gh was killed, or never started.
		return "", fmt.Errorf("gh auth token was interrupted: %w", ctx.Err())
	}
	if err != nil {
		return "", fmt.Errorf("%s failed: %w", noLogin, err)
	}
	token = strings.TrimSpace(stdout.String())
	if token == "" {
		return "", errors.New(noLogin + " printed nothing")
	}
	return token, nil
}
