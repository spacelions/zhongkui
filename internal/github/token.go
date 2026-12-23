package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// noLogin starts every error that says why there is no token.
const noLogin = "no GitHub token: GITHUB_TOKEN is not set, and gh auth token"

// tokenSource gets the token once and keeps it. It is safe for concurrent
// use.
type tokenSource struct {
	mu    sync.Mutex
	token string
}

// get returns the kept token, and fetches it when there is none yet.
func (s *tokenSource) get(ctx context.Context, host string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" {
		return s.token, nil
	}
	token, err := fetchToken(ctx, host)
	if err != nil {
		return "", err
	}
	s.token = token
	return token, nil
}

// fetchToken returns the token in GITHUB_TOKEN, or else the one that gh
// holds for host, a host name that a request goes to. gh takes the host from
// GH_HOST. Without it, gh picks its only login, whichever server that is,
// and one server's token would go to another.
func fetchToken(ctx context.Context, host string) (string, error) {
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		return token, nil
	}
	// GitHub's public API has a host of its own; gh knows it as github.com.
	if host == "api.github.com" {
		host = "github.com"
	}
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	// The last value of a variable wins, over one that the user has set too.
	cmd.Env = append(os.Environ(), "GH_HOST="+host)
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
	token := strings.TrimSpace(stdout.String())
	if token == "" {
		return "", errors.New(noLogin + " printed nothing")
	}
	return token, nil
}
