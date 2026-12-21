# zhongkui architecture

## Principle: judging is separate from doing

The judging layer is zhongkui's referee. Every decision about whether something is right is pure logic there: it gets data and returns findings. It never touches the network, never starts a process and never reads the working tree; file contents and diffs are handed to it.

Code that talks to GitHub, Linear, `claude`, `agy`, git or Nix lives in the outside-world layer and makes no decisions. The flow layer sits between the two: it fetches data through the outside world, hands it to judging, and sends the result on.

The judging layer is a program applying rules, not a model. Where a model's judgment is needed, the acceptance agent gives it, through whichever agent the configuration picks for that role. The judging layer writes that agent's questions and checks that the code it quotes really exists.

Judging is kept pure for four reasons:

1. **The same data always gives the same verdict.** A check that fetched the changed files itself could answer differently between two runs, after a network hiccup or a new push. Handed the data, its verdict depends on that data alone, and the report can say exactly what was judged.
2. **It cannot read the wrong rules.** Rules always come from the base branch. A check that read `.zhongkui/config.toml` from disk could pick up the pull request's own edited copy, so a pull request could loosen the rules it is judged by.
3. **The same judging runs in three places:** `zk verify` locally, CI's parallel jobs, and CI's verdict job. Each gets its data differently, and judging does not need to know where it runs.
4. **It is easy to test.** Tests hand it data and read the findings. There are no fake servers or fake programs, and no code exists only to make tests possible.

### Example: checking protected paths in `zk verify`

```
zk verify              entry: takes the command
└─ internal/verify     flow: runs the steps in order
   ├─ internal/git     outside world: which files changed against the
   │                   base branch, and the base branch's .zhongkui/config.toml
   ├─ internal/config  judging: parses the configuration
   ├─ internal/check   judging: which changes touch protected files
   └─ internal/report  judging: writes the report for cli to print
```

In CI's verdict job, `internal/verdict` takes the place of `internal/verify`. It gets its data from the parallel jobs' results and the GitHub API, calls the same judging code, and posts the result through `internal/github`.

## Modules

| Layer | Directory | Responsibility |
| -- | -- | -- |
| Entry | `cmd/zk` | The `zk` binary, a single package with no subdirectories. Builds the outside-world clients and the flows, picks each role's agent from the configuration, hands the flows to `internal/cli`, and turns errors into exit codes. |
| Entry | `internal/cli` | Command definitions and flags; output for people, and `--json` where a program reads it. |
| Flow | `internal/verify` | `zk verify`: runs the hard checks locally, in git hooks and in CI's parallel jobs. Runs the declared commands through `internal/nix`, gets diffs through `internal/git`, hands golangci-lint's output to `internal/lang/golang` and everything else to `internal/check`. |
| Flow | `internal/verdict` | The CI verdict job: collects the parallel jobs' results, runs the checks that only need the diff, and posts the two check results and the verdict comment. |
| Flow | `internal/pick` | `zk pick` and `zk release`. |
| Flow | `internal/patrol` | `zk patrol`, one pull request at a time. |
| Flow | `internal/rules` | `zk rules`. |
| Flow | `internal/setup` | `zk init`: generates the CI workflows. It does not install git hooks: it tells the maintainer to call `zk verify` from the project's own pre-push hook. |
| Judging | `internal/check` | The hard checks: protected paths, scope, baseline, acceptance criteria versus end-to-end tests, and the rest. |
| Judging | `internal/lang/` | Language packs, one directory per language. The Go pack, `internal/lang/golang`, parses Go source handed to it with `go/parser`, never `go/packages` (which starts `go list`). It builds the function and type list, finds `//nolint`, generated-code markers and newly added skips, sleeps and retries, and normalizes golangci-lint output. |
| Judging | `internal/accept` | Builds the acceptance question list and verifies the code quoted in answers. |
| Judging | `internal/report` | The single finding format. Renders the verdict-first report, its JSON and zhongkui's comments, and parses them back, so `internal/patrol` reads earlier comments through it. Keeps output within GitHub's size limits. |
| Judging | `internal/config` | Parses and validates zk's files in `.zhongkui/`, the configuration and the baseline, from the bytes it is given; it never opens files. |
| Outside world | `internal/github` | GitHub over its HTTP API: pull requests, comments, check runs, workflow artifacts. Takes its token from `GITHUB_TOKEN`, or once from `gh auth token`; never runs other `gh` commands. In CI, the workflow mints a short-lived GitHub App token with `actions/create-github-app-token` and passes it in `GITHUB_TOKEN`, so zk never signs App JWTs or handles the App's private key. |
| Outside world | `internal/linear` | Linear: issues, acceptance criteria, history, comments, states. |
| Outside world | `internal/claude` | The only place that runs `claude`. Implements the agent contract. |
| Outside world | `internal/agy` | The only place that runs `agy`, Antigravity's command line for Gemini. Implements the agent contract. |
| Outside world | `internal/git` | Local git: worktrees, fetch, merge, diffs, file contents at a given commit. |
| Outside world | `internal/nix` | Runs the project's declared commands inside its Nix dev shell (`nix develop --no-update-lock-file -c`), and checks that nix can enter it. |
| Contract | `internal/agent` | The agent contract: the types and the one interface that `internal/claude` and `internal/agy` implement and that flows call. Nothing else. |
| Support | `internal/testutil` | Shared test helpers. |
| Support | `analyzers/` | Custom go/analysis checkers, built into one multichecker binary that `zk verify` runs through `internal/nix`. Its `main` sits under `analyzers/cmd/`. Protected. |
| Support | `e2e/` | End-to-end tests written with testscript (see "Tests"). |

Each outside-world package is named after the one system it talks to, so the name says what it does.

## How modules may depend on each other

Dependencies only point down: entry, then flow, then judging and outside world. In addition:

- Flow packages never import each other. Something two commands need moves down into the judging or outside-world layer.
- Judging and outside-world packages never import each other. A flow package fetches data through the outside world and hands it to judging.
- Outside-world packages never import each other.
- Inside judging, `internal/report` and `internal/config` sit at the bottom. The language packs under `internal/lang/` may import them, and `internal/check` and `internal/accept` may import all three, but not each other. Only `internal/config` parses TOML.
- Outside tests, `internal/cli` reaches the outside world and judging only through flow packages.
- Outside tests, only outside-world packages and `internal/testutil` start processes or make HTTP calls.
- `internal/agent` imports only the standard library. Only flows, `internal/claude`, `internal/agy` and `cmd/zk` may import it.
- `analyzers/` imports only the standard library, `golang.org/x/tools` and its own packages, never `internal/`, so the base branch's analyzers keep working whatever a pull request changes in `internal/`. Nothing outside `analyzers/` imports it.
- Only `_test.go` files may import `internal/testutil`, and it imports no product package except `internal/report` and `internal/config`.
- Nothing outside `e2e/` imports a package in `e2e/`.
- Every Go package sits in a directory in the module table, or below one; `cmd/zk` alone has no subdirectories. depguard checks this both ways: code in any other directory may import nothing, and no package may import it. So a new module needs this document and the depguard settings changed first. A new directory inside a module, such as a language pack under `internal/lang/`, needs neither.
- No package imports a directory that `./...` skips (a name starting with `_` or `.`, or `testdata`), since no linter reads one.

The exact import rules live in `.golangci.yml`, in the depguard settings and revive's `imports-blocklist`, which the linter enforces.

Language packs sit under `internal/lang/`, one directory per language. There is no shared interface while Go is the only language. When a second language arrives, the functions that both packs provide become a small interface in `internal/lang`.

## Agents

zhongkui works with two agent vendors: Claude through `internal/claude`, and Gemini through `internal/agy`. Both run only on the maintainer's machine, never in CI.

- **One contract.** Both implement the interface in `internal/agent`, which has two methods: start an interactive session with a first task, and run a task once without interaction. Each call takes a request that carries the model, the optional effort level, the limits on what the agent may do and, for one-off runs, the JSON shape of the result. Reading `AGENTS.md` is not a method: both command-line tools already do it in the project directory. Flows depend only on this contract.
- **Roles are configured.** `.zhongkui/config.toml` names a vendor and a model for each role: coding, fixing, conflict resolution, acceptance and rules, plus an optional effort level, which both `claude` and `agy` accept as `--effort`. The default is Claude to write and Gemini to review, and any role can be switched. Claude models are named by alias, such as `opus`, so an upgrade needs no configuration change. `agy` has no aliases, so its model names change when Gemini's do.
- **The writer never reviews its own work.** The acceptance role's vendor must differ from the vendor of every role that changes code: coding, fixing and conflict resolution. `internal/config` rejects a configuration that breaks this, since otherwise one vendor could fix code and then accept its own fix. `agy` also runs Claude models, so `internal/config` also checks that every model a role names, the stronger fixing model included, belongs to its role's vendor. A fresh session of the same model brings a new view but the same blind spots.
- **No fallback across vendors.** When one vendor fails, the other does not step in, since that could break the rule above. The step is left undone and the next `zk patrol` tries again.
- **Adding a vendor** means one more outside-world package that implements the same contract.

## Change types and reference implementations

Most changes are one of these types. Each type gets one reference implementation, built with the first real feature of that type and listed here once it lands. New code of that type follows its reference.

| Change type | Touches | Reference |
| -- | -- | -- |
| A new hard check | `internal/check`, its report in `internal/report`, an offline end-to-end test | the protected-files check: `internal/check/protected.go`, `internal/report/protected.go` and `e2e/testdata/protected_*.txtar` |
| A new command or flag | `internal/cli`, one flow package, and the wiring in `cmd/zk` | `zk verify`: `internal/cli/verify.go` and `internal/verify` |
| A new call to an outside system | one method in the matching outside-world package, tested against a local fake server | not yet |
| A new language-pack capability | `internal/lang/golang` | reading golangci-lint's results: `internal/lang/golang/golangcilint.go`, the finding format in `internal/report/finding.go` and `e2e/testdata/lint_*.txtar` |
| A new custom analyzer | `analyzers/`, with analysistest good and bad examples | not yet |
| A new agent capability | the contract in `internal/agent`, and both `internal/claude` and `internal/agy` | not yet |

## Foundational conventions

**Command line.** Commands and flags use cobra. Commands return errors, and `cmd/zk` turns them into the exit codes below.

**Configuration.** Project settings live in `.zhongkui/config.toml` and the baseline in `.zhongkui/baseline.toml`. `internal/config` parses both with `github.com/pelletier/go-toml/v2`. Verification always reads the base branch's copies, handed to the parser as file content. Two rules keep them strict:

- Decode with `DisallowUnknownFields`, so a misspelled key is an error instead of being silently ignored.
- Environment variables and flags never override verification settings, so no run can loosen the project's rules.

Secrets never go in `.zhongkui/`: they come from the environment or from logins the user already has, such as `gh`, `claude` and `agy`.

**Output and logging.** Standard output carries the command's result, for people or as JSON. Logs go to standard error through `log/slog`; `--verbose` adds debug detail.

**Errors.** Wrap errors with context using `fmt.Errorf("...: %w", err)`. Exit codes:

- `0`: done, and every check passed;
- `1`: done, and at least one check failed;
- `2`: could not finish, for example bad input, a missing tool or an API error.

`zk verdict` is an exception: it reports through the check results it posts to GitHub, not through its exit code. It exits `0` once it has posted them, whatever they say, and `2`, as usual, when it cannot finish. What blocks the merge is a check result that fails (or is missing when `zk verdict` cannot finish), because the default branch's ruleset requires the check results from the zhongkui GitHub App. CI's verdict job is triggered by `workflow_run` and runs on the default branch, so GitHub shows the job's own status on the default branch's latest commit, not on the pull request: exiting `1` would mark that commit as failing and block nothing.

**Context.** Any function that does I/O takes a `context.Context` as its first parameter; in test helpers it comes right after `*testing.T`.

**Package comments.** Each package's doc comment says what the package does and how, in more detail than the module table above, which aims for one line per module. The comment changes with the code, in the same pull request. When a package is written, its comment takes over the details this document gives about it, and the maintainer trims them from this document in the next documentation pull request.

**Wiring.** Outside-world clients that call an HTTP API take its base URL in their constructor. Flow packages take concrete outside-world clients as constructor arguments, and take agents through the `internal/agent` interface, which has two real implementations. There are no interfaces that exist only so tests can swap in mocks.

**Tests.**

- Unit tests sit next to the code they test.
- External programs such as `claude` and `agy` are faked by putting a fake binary on `PATH`. Flow tests use the real `internal/claude` and `internal/agy` against those fakes, never a hand-written stand-in for the `internal/agent` interface, so the code that runs the real tools is tested too. HTTP APIs are faked in unit and integration tests by pointing the real clients at local servers; until the test GitHub organization in `docs/verification.md` exists, offline end-to-end tests fake GitHub the same way. Both helpers live in `internal/testutil`, so there are no other test-only packages.
- End-to-end tests run the compiled `zk` in a temporary directory. `docs/verification.md`, "Evidence", says which kinds there are and what each may reach.
