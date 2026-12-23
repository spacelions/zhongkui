# Soft rules

Each rule says where it applies and shows a good and a bad example. The acceptance review (see `docs/done.md`, "Ready for review") covers these rules, and a finding never fails CI on its own.

## Outside-world packages are named after their system

**Applies to:** packages under `internal/` that talk to an outside system.

Each outside system gets one package, named after that system. The name alone should say what the package talks to. The package only talks to its system; it makes no decisions.

- Good: `internal/nix` runs the declared commands inside the Nix dev shell.
- Bad: `internal/run`. The name does not say which system it talks to.
- Bad: `internal/github` decides whether a pull request is ready for review. That judgment belongs in the judging layer. The GitHub package only fetches and posts.

**Source:** `docs/architecture.md`, "Modules".

## No test seams

**Applies to:** all non-test code.

Do not add a package-level function variable or an interface if its only purpose is to let tests swap an implementation. To fake an external program, put a fake binary on `PATH`. To fake an HTTP API, use a local server. The helpers for both are in `internal/testutil`.

Good: the code runs the real `claude` command, and tests put a fake `claude` first on `PATH`.

```go
cmd := exec.CommandContext(ctx, "claude", args...)
```

Bad: a variable that exists so tests can replace how the command runs.

```go
var runCommand = exec.CommandContext
```

**Source:** `docs/architecture.md`, "Wiring" and "Tests".

## Judging code is handed its data

**Applies to:** `internal/check`, `internal/accept`, `internal/report`, `internal/config` and `internal/lang/`.

Judging functions take the data they judge, such as file contents, changed paths, parsed configuration or issue text, and return findings. They never take something that fetches data for them. depguard catches forbidden imports. This rule catches the rest: for example, a callback that reads files or calls an API, or a call that reads the working tree, such as `template.ParseFiles`, `filepath.Glob` or `filepath.WalkDir`.

Good: the caller collects the changed paths and hands them over, as the protected-files check does.

```go
func Protected(lists config.Protected, changed []string) []string
```

Bad: the function fetches the changed paths itself through a callback, so I/O hides inside judging.

```go
func Protected(
	lists config.Protected,
	listChanged func() ([]string, error),
) ([]string, error)
```

**Source:** `docs/architecture.md`, "Principle".

## A test fails when its behavior breaks

**Applies to:** all tests, especially the end-to-end tests that prove an acceptance criterion, and the code they test.

A test proves a behavior only if it fails when that behavior breaks. Where a criterion says exactly what the output is, compare the whole output. Make the cases that the code could mix up differ from each other. In the code under test, give each case its own branch and return, so coverage shows a case that no test reaches.

Good: the test compares the whole of stderr, so an extra line fails it.

```
exitcode 2 zk nosuch
cmp stderr want.txt
```

Bad: the test searches for one line, so it also passes when a usage dump is printed after that line.

```
exitcode 2 zk nosuch
stderr 'unknown command'
```

Good: `origin/main` has valid settings and `main` has broken ones, so `zk verify` fails if `--base` defaults to `main`.

Bad: `main` and `origin/main` point at the same commit, so a wrong default passes.

Good: each case returns on its own, so coverage shows a case that no test reaches.

```go
ok, err := repo.HasCommit(ctx, base)
if err != nil {
	return err
}
if !ok {
	return fmt.Errorf("base branch %s not found", base)
}
```

Bad: the `!ok` case sets `err` and falls through to the shared return. So a test of `!ok` alone covers every statement and hides that the `err != nil` case has no test.

```go
ok, err := repo.HasCommit(ctx, base)
if err == nil && !ok {
	err = fmt.Errorf("base branch %s not found", base)
}
if err != nil {
	return err
}
```

**Source:** `docs/done.md`, "Ready for review": the acceptance report asks whether the tests fully check each acceptance criterion.

## A fixed set of options is a named type

**Applies to:** all non-test code that chooses what to do by a value with a small fixed set of options.

The value has a named type with one constant for each option. A value that is none of them is an error, never a silent default.

Good: an unknown part is an error. The `switch` has no `default` case, so the `exhaustive` linter also reports a part that it forgets.

```go
switch part {
case PartAll:
	return cmds, nil
case PartBuild:
	return config.Commands{Build: cmds.Build}, nil
// and so on, one case for each part
}
return config.Commands{}, fmt.Errorf("unknown part %q", part)
```

Bad: the parts are plain strings, and a name that `pick` does not know runs every command. The protected-files check is skipped, so the result looks complete but is not ([the code](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/verify/verify.go#L103-L115)).

```go
func pick(cmds config.Commands, part string) config.Commands {
	switch part {
	case "build":
		return config.Commands{Build: cmds.Build}
	// one case each for "lint", "test" and "security"
	}
	return cmds
}
```

**Source:** SPA-209.

## A zero value never panics

**Applies to:** exported types with methods, outside test code, `e2e/` and `internal/testutil`.

Any package can write `T{}`, even when all of T's fields are unexported. So either the zero value works as it is, or the methods return an error when the value was not made through its constructor.

Good: `nix.Shell{}` works as it is. A client that needs its constructor says so:

```go
func (c *Client) post(ctx context.Context, path string, body []byte) error {
	if c.http == nil {
		return errors.New("the GitHub client was not made with New")
	}
	// then the request
}
```

Bad: only `New` sets `http`, so the first request of a `Client{}` panics ([the type](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/github/github.go#L40-L50), [the request](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/github/github.go#L75)).

```go
type Client struct {
	baseURL string
	http    *http.Client
}

resp, err := c.http.Do(req)
```

**Source:** SPA-212.

## The logger is passed down

**Applies to:** all non-test code except `cmd/zk`.

The one logger, whose level `--verbose` controls, is passed down explicitly, so flows and outside-world clients can log. Nothing takes a logger from a global, such as `slog.Default`, `slog.Info` or a package-level variable.

Good: the flow gets the logger from whoever builds it.

```go
func New(repo git.Repo, shell nix.Shell, logger *slog.Logger) Flow
```

Bad: the logger is made, writes one line and is thrown away, so no flow or client can log, and `--verbose` shows nothing of what they do ([the code](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/cli/cli.go#L82-L86)).

```go
PersistentPreRun: func(cmd *cobra.Command, _ []string) {
	logger := newLogger(opts.Stderr, verbose)
	logger.Debug("zk started",
		"version", opts.Version, "command", cmd.CommandPath())
},
```

**Source:** SPA-213.

## Child processes get a clean environment and stop as a group

**Applies to:** all non-test code that starts another program.

- A child process that runs for a given directory does not inherit the variables that point git at one repository, such as `GIT_DIR`, `GIT_WORK_TREE` and `GIT_INDEX_FILE`. A git hook exports some of them, and git would then read that repository instead of the one in the directory.
- A non-interactive child process, whose output is piped, runs in its own process group, and on cancel or timeout the whole group is stopped. Otherwise a process that the child started can keep the pipe open, and `zk` hangs.
- An interactive session, such as `claude` in the terminal, stays in the terminal's process group: outside it, the session could not read what the maintainer types.

Good: the environment is cleaned, canceling the context stops the whole group, and `WaitDelay` ends the wait when `nix` has exited but a process it started still holds the pipe.

```go
cmd := exec.CommandContext(ctx, "nix", args...)
cmd.Dir = dir
cmd.Env = withoutRepoVars(os.Environ())
cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
cmd.Cancel = func() error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
cmd.WaitDelay = 5 * time.Second
```

Bad: git inherits `GIT_DIR`, so `zk` can silently judge the wrong repository ([the code](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/git/git.go#L193-L195)).

```go
cmd := exec.CommandContext(ctx, "git", args...)
cmd.Dir = r.Dir
cmd.Env = append(os.Environ(), "LC_ALL=C")
```

Bad: canceling the context kills only `nix` itself, so a test that loops forever inside it keeps `zk` waiting ([the code](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/nix/nix.go#L140-L144)).

```go
cmd := exec.CommandContext(ctx, "nix", args...)
cmd.Dir = dir
cmd.Stdout = stdout
cmd.Stderr = stderr
err := cmd.Run()
```

**Source:** SPA-211 and SPA-216.

## Machine-readable output goes to a file

**Applies to:** all non-test code that reads a tool's machine-readable output, when something else can also write to the tool's standard output: a wrapper, such as the Nix dev shell, or what the project configures the tool to print.

When the tool can write its machine-readable output to a file, `zk` asks it to, and does not read it from standard output.

Good: golangci-lint writes its results to a temporary file.

```go
"--output.json.path=" + resultsPath,
```

Bad: golangci-lint writes its results to standard output, so a dev shell that prints a welcome line makes `zk` fail with "cannot read golangci-lint's results" ([the code](https://github.com/spacelions/zhongkui/blob/04d1ede3f4dc35420cf701cfd4031d9e9afefce0/internal/lang/golang/golangcilint.go#L55-L61)).

```go
"--output.json.path=stdout",
```

**Source:** SPA-217.
