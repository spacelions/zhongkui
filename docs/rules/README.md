# zhongkui rules

Rules say how code in this repository must be written. There are two kinds:

- **Hard rules** are checked by a program with almost no false alarms. They live in `.golangci.yml`, or in custom analyzers under `analyzers/` when no existing linter fits. CI fails on any violation that is not in the baseline.
- **Soft rules** need judgment. They live in [soft.md](soft.md), each with where it applies and a good and a bad example. The acceptance review covers them; they never fail CI on their own.

These files, `.golangci.yml` and `analyzers/` are protected: changing them needs the maintainer's admin merge.

## Where rules come from

- New rules come from the maintainer's review comments. `zk rules` drafts them and opens a rules pull request.
- A rule becomes a hard rule whenever a program can check it reliably; otherwise it is a soft rule.
- Every rule records its source: the review comment it came from, the document that set it, or the maintainer's standing rules, which were carried over from earlier projects and the design discussion.
- A rules pull request that adds a hard rule includes that rule's baseline entries (see `docs/verification.md`).

golangci-lint runs with the `live` build tag, so the live end-to-end tests are checked too, and it keeps every issue on a line, so baseline counts are exact. Once the baseline exists (milestone M3), each finding is identified by linter and sub-rule, such as `revive/file-length-limit`, `gosec/G204` or `depguard/judging-stays-pure`, and the baseline counts per file and per such rule, so fixing one kind of finding never lets another kind slip through. Until then there is no baseline, each finding is identified by the linter alone, and every finding fails.

Test code, `e2e/` and `internal/testutil` follow every rule, with three exceptions:

- gosec does not run there: tests run fake binaries, use fake tokens and write temporary files on purpose.
- Test files are exempt from the size and complexity limits: file length, function length, gocyclo, nestif, dupl and goconst. Line length still applies.
- Some import rules apply outside tests only, as the table below says: tests read files, use `internal/testutil`, start programs such as the `zk` they build, and run local HTTP servers, and `internal/cli`'s tests build real flows.

## Hard rules

| Rule | Checked by | Source |
| -- | -- | -- |
| Non-test files have at most 300 lines | revive `file-length-limit` | The maintainer's standing rules |
| Non-test functions have at most 80 lines, comments included, and 60 statements | `funlen` | The maintainer's standing rules |
| Function and method declarations have at most 6 named parameters | revive `argument-limit` | The maintainer's standing rules |
| Go lines have at most 80 characters, counting a tab as one | `lll` | The maintainer's standing rules |
| Code is formatted with gofumpt, a stricter gofmt | golangci-lint formatters | The maintainer's standing rules |
| Packages and exported names have doc comments | revive `package-comments` and `exported` | The maintainer's standing rules |
| Imports follow the layers in the architecture | `depguard` | `docs/architecture.md` |
| Every Go package sits in a directory in the architecture's module table, or below one, and `cmd/zk` has no subdirectories: code anywhere else may import nothing, and no package may import it | `depguard` | `docs/architecture.md` |
| No package imports a directory that `./...` skips: a name starting with `_` or `.`, or `testdata` | revive `imports-blocklist` | `docs/architecture.md` |
| Non-test judging code imports only the standard library and other judging packages; `internal/config` may also import the TOML parser | `depguard` | `docs/architecture.md` |
| No package but `internal/config` imports the TOML parser | `depguard` | `docs/architecture.md` |
| Judging code never imports `os` (tests excepted), `os/exec`, `os/user`, `os/signal`, system calls, networking, `go/build`, `go/importer` or `go/packages` | `depguard` | `docs/architecture.md` |
| Outside tests, `internal/cli` reaches the outside world and judging only through flow packages; `cmd/zk` builds the clients and flows and hands them to it | `depguard` | `docs/architecture.md` |
| Outside tests, only the outside-world packages and `internal/testutil` import `os/exec`, `golang.org/x/sys/execabs` or `net/http` | `depguard` | `docs/architecture.md` |
| Only test files and `internal/testutil` itself import `internal/testutil`, and `internal/testutil` imports no product package except `internal/report` and `internal/config` | `depguard` | `docs/architecture.md` |
| `internal/agent` holds only the agent contract and imports only the standard library; only flows, `internal/claude`, `internal/agy`, `cmd/zk` and `internal/agent` itself import it | `depguard` | `docs/architecture.md` |
| `analyzers/` imports only the standard library, `golang.org/x/tools` and its own packages, and nothing outside `analyzers/` imports it | `depguard` | `docs/architecture.md` |
| Nothing outside `e2e/` imports a package in `e2e/` | `depguard` | `docs/architecture.md` |
| A `context.Context` parameter comes first, after `*testing.T` and its relatives in test helpers | revive `context-as-argument` | `docs/architecture.md` |
| `fmt.Errorf` wraps errors with `%w` | `errorlint`, which also requires `errors.Is` and `errors.As` for comparisons | `docs/architecture.md` |
| Every `//nolint` names its linter and gives a reason | `nolintlint` | `docs/verification.md` |
| golangci-lint's own filters skip only files with Go's official generated-code header, never files that merely say "do not edit" | `linters.exclusions.generated` and `formatters.exclusions.generated` set to `strict` | `docs/verification.md` |
| Style, complexity, testing, correctness, security, performance and modern-Go checks | the other linters enabled in `.golangci.yml` | The maintainer's standing rules |

Imports are checked, calls are not. In judging code, a call that reads files through a permitted package is caught by the soft rule "Judging code is handed its data". Elsewhere, calls such as `os.StartProcess` are not checked at all; review catches them.

Tools treat a file as generated, and skip checks on it, by rules of their own: golangci-lint by Go's rule for a `// Code generated ... DO NOT EDIT.` header before the package clause, even an indented one, and revive and staticcheck for a marker line anywhere, even inside a string, including cgo's old `// Created by cgo - DO NOT EDIT`. The configuration cannot turn off those two; unused's own rule is turned off, so it follows golangci-lint's. Every marker contains `DO NOT EDIT`, so every Go file containing that text is highlighted for the maintainer instead (see `docs/verification.md`).

One forbidden import can match more than one rule, and each match is reported. The counts stay the same from run to run, so the baseline still works.

## Soft rules

See [soft.md](soft.md).
