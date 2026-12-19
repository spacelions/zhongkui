# zhongkui architecture

## Principle: judging is separate from doing

Every decision about whether something is right is pure logic: it gets data
and returns findings. It never touches the network and never starts a process.
Code that talks to GitHub, Linear, `claude` or git lives in a thin outer layer
and makes no decisions.

So the judging code is tested without fake servers, and no code exists only to
make tests possible.

## Modules

| Layer | Directory | Responsibility |
| -- | -- | -- |
| Entry | `cmd/zk` | The `zk` binary. Wires the commands together. |
| Entry | `internal/cli` | Command definitions and flags; output for people, and `--json` where a program reads it. |
| Flow | `internal/pick` | `zk pick` and `zk release`. |
| Flow | `internal/patrol` | `zk patrol`, one pull request at a time. |
| Flow | `internal/verdict` | The CI verdict job: collects job results, posts the two check results and the verdict comment. |
| Flow | `internal/rules` | `zk rules`. |
| Flow | `internal/setup` | `zk init`: generates the CI workflows and installs the git hooks. |
| Judging | `internal/check` | The hard checks: protected paths, scope, baseline, acceptance criteria versus end-to-end tests, and the rest. |
| Judging | `internal/lang/golang` | The Go language pack: reads Go code, builds the function and type list, finds `//nolint` and newly added skips, sleeps and retries, and normalizes golangci-lint output. |
| Judging | `internal/accept` | Builds the acceptance question list and verifies the code quoted in answers. |
| Judging | `internal/report` | The single finding format; the verdict-first report and its JSON; size limits for GitHub. |
| Judging | `internal/config` | Reads and validates `zhongkui.toml`. |
| Outside world | `internal/github` | GitHub: pull requests, comments, check runs, workflow artifacts. |
| Outside world | `internal/linear` | Linear: issues, acceptance criteria, history, comments, states. |
| Outside world | `internal/claude` | The only place that runs `claude`. |
| Outside world | `internal/git` | Local git: worktrees, fetch, merge, diffs. |
| Outside world | `internal/nix` | Runs the project's declared commands inside its Nix dev shell (`nix develop -c`), and checks that the flake and its lock file are there. |
| Support | `internal/testutil` | Shared test helpers. |
| Support | `analyzers/` | Custom go/analysis checkers. Protected. |
| Support | `e2e/` | End-to-end tests, written with testscript. |

Each outside-world package is named after the one system it talks to, so the
name says what it does.

## How modules may depend on each other

Dependencies only point down: entry, then flow, then judging and outside
world. Packages in the flow layer never import each other, and neither do
packages in the outside-world layer. Something two commands need moves down
into the judging or outside-world layer.

The exact allowed imports live in the depguard settings in `.golangci.yml`,
which the linter enforces. This document does not repeat them.

Language packs sit under `internal/lang/`, one directory per language. There
is no shared interface while Go is the only language. When a second language
arrives, the functions that both packs provide become a small interface in
`internal/lang`.

## Change types and reference implementations

Most changes are one of these types. Each type gets one reference
implementation during the skeleton phase, listed here once it lands. New code
of that type follows its reference.

| Change type | Touches | Reference |
| -- | -- | -- |
| A new hard check | `internal/check`, a finding kind in `internal/report`, an end-to-end test | not yet |
| A new command or flag | `internal/cli` and one flow package | not yet |
| A new call to an outside system | one method in the matching outside-world package, tested against a local fake server | not yet |
| A new language-pack capability | `internal/lang/golang` | not yet |
| A new custom analyzer | `analyzers/`, with analysistest good and bad examples | not yet |

## Foundational conventions

**Command line.** Commands and flags use cobra.

**Configuration.** Project settings live in `zhongkui.toml` at the repository
root and are read with viper. Verification always reads the base branch's
copy, handed to viper as file content. Two rules keep it strict:

- Decode with `UnmarshalExact`, so a misspelled key is an error instead of
  being silently ignored.
- Environment variables and flags never override verification settings, so
  no run can loosen the project's rules.

Secrets never go in that file: they come from the environment or from logins
the user already has, such as `gh` and `claude`.

**Output and logging.** Standard output carries the command's result, for
people or as JSON. Logs go to standard error through `log/slog`; `--verbose`
adds debug detail.

**Errors.** Wrap errors with context using `fmt.Errorf("...: %w", err)`.
Exit codes:

- `0`: done, and every check passed;
- `1`: done, and at least one check failed;
- `2`: could not finish, for example bad input, a missing tool or an API
  error.

**Context.** Any function that does I/O takes a `context.Context` as its
first parameter.

**Tests.**

- Unit tests sit next to the code they test. End-to-end tests live in `e2e/`.
- There are no test seams: no function variables or interfaces that exist
  only for tests.
- External programs such as `claude` are faked by putting a fake binary on
  `PATH`. HTTP APIs are faked with local servers. Both helpers live in
  `internal/testutil`, so there are no test-only packages.
- End-to-end tests run against a real test GitHub organization and a real test
  Linear workspace. Each run uses names with a random prefix and cleans up
  after itself.
