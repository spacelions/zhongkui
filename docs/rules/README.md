# zhongkui rules

Rules say how code in this repository must be written. There are two kinds:

- **Hard rules** are checked by a program, with almost no false alarms. They live in `.golangci.yml`, or in custom analyzers under `analyzers/` when no existing linter fits. CI fails on any violation that is not in the baseline (see `docs/done.md`, "Baseline").
- **Soft rules** need judgment. They live in [soft.md](soft.md), and never fail CI on their own.

The files in `docs/rules/`, `.golangci.yml` and `analyzers/` are protected (see `docs/workflow/README.md`, "Protected files").

## Where rules come from

- New rules are learned from real problems, such as one that the maintainer's review comments or a refactoring review found. `zk rules` drafts rules from the maintainer's review comments and opens a rules pull request.
- Every rule learned from a problem must pass the four questions below. A boundary rule that `docs/architecture.md` requires for a new module follows that document instead.
- Rules for code, hard and soft, may change at any time, once the maintainer approves. A rule learned from a task is proposed as soon as the task is done. The workflow rules in `docs/workflow/` change only between milestones (see `docs/workflow/README.md`, "Changing these rules").
- Every rule records its source: the review comment or issue it came from, the document that set it, or the maintainer's standing rules, which were carried over from earlier projects and from the design discussion.
- A rules pull request that adds a hard rule includes that rule's baseline entries (see `docs/done.md`, "Baseline").

The four questions, in order:

1. **Which real problem does it come from?** The rule cites that problem and must catch it: a hard rule reports the problem when run on the code from when it happened, and a soft rule's bad example is that real code.
2. **Can a program check it reliably, with no judgment and almost no false alarms?** If so, it becomes a hard rule. If not, it is a soft rule.
3. **Would it flag correct code inside its stated scope, today or later?** If so, it needs case-by-case exceptions from the start, and is the wrong rule. A stated scope, such as "outside test files" or "except in the package that owns this system", is part of the rule, not an exception.
4. **Does a rule already written cover it?** Then nothing is added.

"No new rule" is a valid result. The review of a rules pull request checks all four questions (see `docs/workflow/5-pr-review.md`, "Which review a pull request gets").

golangci-lint runs with the `live` build tag, so it also checks the live end-to-end tests. It keeps every finding, even when one line has several, so the baseline counts are exact. Once the baseline exists (milestone M3), each finding is identified by its linter and sub-rule, such as `revive/file-length-limit`, `gosec/G204` or `depguard/judging-stays-pure`. The baseline counts findings per file and per such rule, so fixing one kind of finding never lets another kind slip through. Until then, there is no baseline: each finding is identified by its linter alone, and every finding fails.

Test code, `e2e/` and `internal/testutil` follow every rule, with three exceptions:

- gosec does not run there, because tests run fake binaries, use fake tokens and write temporary files on purpose.
- Test files are exempt from the size and complexity limits: file length, function length, gocyclo, nestif, dupl and goconst. Line length still applies.
- Some import rules apply only outside tests, as the table below says. This is because tests read files, use `internal/testutil`, start programs such as the `zk` they build, and run local HTTP servers, and because `internal/cli`'s tests build real flows.

Outside test code, `e2e/` and `internal/testutil`, gosec has three more exceptions, each for packages whose job needs it:

- G204 (running a program with arguments from variables) in `internal/claude`, `internal/agy`, `internal/git` and `internal/nix`.
- G304 and G703 (reading or writing a file at a path from a variable) in the flow and outside-world packages, which work with files at paths they are given.
- G301 and G306 (directory and file permissions) in `internal/setup`, which creates the workflow directory and writes the workflow files.

## Hard rules

| Rule | Checked by | Source |
| -- | -- | -- |
| Non-test files have at most 300 lines | revive `file-length-limit` | The maintainer's standing rules |
| Non-test functions have at most 80 lines, comments included, and at most 60 statements | `funlen` | The maintainer's standing rules |
| Function and method declarations have at most 6 named parameters | revive `argument-limit` | The maintainer's standing rules |
| Go lines have at most 80 characters, counting a tab as one | `lll` | The maintainer's standing rules |
| Code is formatted with gofumpt, a stricter gofmt | golangci-lint formatters | The maintainer's standing rules |
| Packages and exported names have doc comments | revive `package-comments` and `exported` | The maintainer's standing rules |
| Imports follow the layers in the architecture | `depguard` | `docs/architecture.md` |
| Every Go package sits in a directory in the architecture's module table, or below one. `cmd/zk` has no subdirectories. Code in any other directory may import nothing, and no package may import it | `depguard` | `docs/architecture.md` |
| No package imports a directory that `./...` skips: one whose name starts with `_` or `.`, or is `testdata` | revive `imports-blocklist` | `docs/architecture.md` |
| Non-test judging code imports only the standard library and other judging packages. `internal/config` may also import the TOML parser | `depguard` | `docs/architecture.md` |
| No package except `internal/config` imports the TOML parser | `depguard` | `docs/architecture.md` |
| Judging code never imports `os` or `io/ioutil` (except in tests), `os/exec`, `os/user`, `os/signal`, `plugin`, packages for system calls or networking, `go/build`, `go/importer` or `go/packages` | `depguard` | `docs/architecture.md` |
| Outside tests, `internal/cli` reaches the outside world and judging only through flow packages. `cmd/zk` builds the clients and flows and hands them to `internal/cli` | `depguard` | `docs/architecture.md` |
| Outside tests, only the outside-world packages and `internal/testutil` import `os/exec`, `golang.org/x/sys/execabs` or `net/http` | `depguard` | `docs/architecture.md` |
| Only test files and `internal/testutil` itself import `internal/testutil`. `internal/testutil` imports no product package except `internal/report` and `internal/config` | `depguard` | `docs/architecture.md` |
| `internal/agent` holds only the agent contract and imports only the standard library and its own packages. Only flows, `internal/claude`, `internal/agy`, `cmd/zk` and `internal/agent` itself import it | `depguard` | `docs/architecture.md` |
| `analyzers/` imports only the standard library, `golang.org/x/tools` and its own packages. Nothing outside `analyzers/` imports it | `depguard` | `docs/architecture.md` |
| Nothing outside `e2e/` imports a package in `e2e/` | `depguard` | `docs/architecture.md` |
| A `context.Context` parameter comes first. In test helpers, it comes after `*testing.T`, `*testing.B`, `*testing.F` or `testing.TB` | revive `context-as-argument` | `docs/architecture.md` |
| `fmt.Errorf` wraps errors with `%w` | `errorlint`, which also requires `errors.Is` and `errors.As` for comparisons | `docs/architecture.md` |
| Every `//nolint` names its linter and gives a reason | `nolintlint` | `docs/workflow/6-handoff.md` |
| golangci-lint's own filters skip only files with Go's official generated-code header. They never skip a file just because it says "do not edit" | `linters.exclusions.generated` and `formatters.exclusions.generated` set to `strict` | `docs/workflow/6-handoff.md` |
| Style, complexity, testing, correctness, security, performance and modern-Go checks | the other linters enabled in `.golangci.yml` | The maintainer's standing rules |

The import rules check imports, not calls. In judging code, the soft rule "Judging code is handed its data" catches a call that reads files through a package the import rules allow. Elsewhere, the import rules do not catch calls such as `os.StartProcess`; review does.

Tools skip checks on a generated file, and each tool has its own rule for what counts as generated:

- golangci-lint uses Go's rule: a `// Code generated ... DO NOT EDIT.` header before the package clause, even an indented one.
- revive and staticcheck look for a `// Code generated ... DO NOT EDIT.` marker line anywhere in the file, even inside a string, in the golangci-lint version that the flake pins. staticcheck also accepts cgo's old `// Created by cgo - DO NOT EDIT`.

The configuration cannot turn off the rules of revive and staticcheck. The linter unused also has its own rule, but the configuration turns it off, so unused follows golangci-lint's rule. Every marker contains `DO NOT EDIT`, so instead zk highlights for the maintainer every new or changed Go file that contains that text (see `docs/workflow/6-handoff.md`, "Highlighted, not failed").

One forbidden import can match more than one rule, and each match is reported. The counts stay the same from run to run, so the baseline still works.

## Soft rules

See [soft.md](soft.md).
