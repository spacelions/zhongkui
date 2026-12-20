# Soft rules

Each rule says where it applies and shows a good and a bad example. The acceptance review's structure questions cover these rules, and a finding never fails CI on its own.

## Outside-world packages are named after their system

**Applies to:** packages under `internal/` that talk to an outside system.

One package per outside system, named after that system. The name alone should say what the package talks to. The package only talks; it makes no decisions.

- Good: `internal/nix` runs the declared commands inside the Nix dev shell.
- Bad: `internal/run`. The name does not say which system it talks to.
- Bad: `internal/github` deciding whether a pull request is ready for review. That judgment belongs in the judging layer, and the GitHub package only fetches and posts.

**Source:** `docs/architecture.md`, "Modules".

## No test seams

**Applies to:** all non-test code.

Do not add package-level function variables, or interfaces, whose only purpose is letting tests swap an implementation. Fake external programs with a binary on `PATH`, and HTTP APIs with local servers; both helpers are in `internal/testutil`.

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

Judging functions take the data they judge, such as file contents, changed paths, parsed configuration or issue text, and return findings. They never take something that fetches data for them. depguard catches forbidden imports; this rule catches the rest, such as a callback that reads files or calls an API, or a call that reads the working tree, such as `template.ParseFiles`, `filepath.Glob` or `filepath.WalkDir`.

Good: the caller collects the changed paths and hands them over, as the protected-files check does.

```go
func Protected(lists config.Protected, changed []string) []string
```

Bad: the function fetches the changed paths itself through a callback, so I/O hides inside judging.

```go
func Protected(
	lists config.Protected,
	listChanged func() ([]string, error),
) []string
```

**Source:** `docs/architecture.md`, "Principle".

## A test fails when its behavior breaks

**Applies to:** all tests, above all the end-to-end tests that prove an acceptance criterion.

A test proves a behavior only if it fails when that behavior breaks. Compare the whole output where a criterion fixes it, make the cases that code could mix up differ, and give each case its own check so coverage shows the one no test reaches. Before opening the pull request, break each behavior on purpose and watch a test fail.

Good: the whole of stderr is compared, so an extra line fails the test.

```
exitcode 2 zk nosuch
cmp stderr want.txt
```

Bad: one line is searched for, so a usage dump printed after it passes too.

```
exitcode 2 zk nosuch
stderr 'unknown command'
```

Good: `main` and `origin/main` point at different commits, so the test shows which one `--base` defaults to. Bad: both point at the same commit, so a wrong default passes.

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

Bad: two cases share one return, so a test of either one covers both.

```go
ok, err := repo.HasCommit(ctx, base)
if err == nil && !ok {
	err = fmt.Errorf("base branch %s not found", base)
}
if err != nil {
	return err
}
```

**Source:** `docs/verification.md`, "Ready for review": the acceptance report asks whether the tests fully check each acceptance criterion.
