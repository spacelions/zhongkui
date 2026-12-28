# AGENTS.md

## What it is for

1. For every pull request, its own or someone else's, `zk` answers two questions: does it work, and does it stay within what was asked and keep module ownership and boundaries intact? Never a free-form "take a look at this" opinion.
2. First it is for one person working alone in a company's project, then for that person reviewing other people's pull requests. Other teams come later. Today it checks only itself, a command-line program in Go.
3. Its background service runs only on the maintainer's own machine: it listens to Linear and GitHub, remembers what it heard and what it did in a local store, and wakes AI only when judgment is needed. It does not deploy, act as a hosted service, or decide what is worth doing, and it never starts work on an issue the maintainer did not ask for. No agent starts, stops or replaces it without the maintainer's yes: to try `zk dashboard`, put the fake `launchctl` of the end-to-end tests first on `PATH`, and set `HOME` to a temporary folder, so that neither the real agent file nor the real database is touched.

## Who decides

4. The maintainer acts at five points only: approving an issue, approving a tech spec, answering a question, merging, and confirming evidence that only GitHub can show after a merge.
5. An AI never merges, never approves in the maintainer's name, and never changes approved acceptance criteria.
6. Before any plan or code, check that the work is needed and can succeed as asked: look at the code, the permissions, and what external services allow. Stop and ask only when the work fails this check, or would break something the maintainer decided. Do that at once, with a recommendation. Decide everything else yourself, and say what you decided.
7. Write only what is needed now, nothing for later.
8. Rules change only with the maintainer's yes.

## What makes a result trustworthy

9. A change cannot replace its own judge: `zk` and its rules come from main, and no option or environment variable gets around them. Protected files change only when the task says so.
10. Never delete or weaken a test, or silence a warning, to turn a check green. If you cannot find the cause, stop and ask.
11. Whatever was not verified is written down, and never counts as passed.
12. The evidence is a test that runs the real program. What someone clicks or types through, such as a web page or an interactive terminal screen, also gets a short walk-through video for the maintainer; a command that only prints text gets none.
13. One company's AI writes, and another company's AI reviews. When one is down, the other does not step in, unless the maintainer says so.
14. The part that judges sees only what it is handed. It never goes online, reads the database, or opens files itself, so the same input always gets the same verdict.
15. What `zk` can only suspect, it points out to the maintainer; it never fails a check over it.
16. Every check runs in Nix, the same on the maintainer's machine and in CI.

## Security

17. AI runs only on the maintainer's own machine. CI holds no AI account.
18. The zhongkui App's key is used only in the step that never runs a pull request's code, and `zk` never sees it. Steps that do run that code cannot post results.
19. We guard against AI mistakes, AI cheating, leaked secrets, and dependencies with known holes. We do not guard against someone with write access who means harm, and we accept that a pull request can tamper with its own caches. The sensitive areas are keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands. When unsure, treat a change as sensitive.

## How to write

20. Everything a person reads is in plain words. Linear and GitHub are in English only.
21. Linear holds what, why and how. GitHub holds code, checks and reviews.
22. Nothing may depend on a feature that only one AI vendor has.
23. New code follows the named samples. Their list stays with this line: a new check, a new command, a new call to an outside service, and reading another tool's output.
    - A new check: the protected-files check, `internal/check/protected.go`, `internal/report/protected.go` and `e2e/testdata/protected_*.txtar`.
    - A new command: `zk verify`, `internal/cli/verify.go` and `internal/verify`.
    - A new call to an outside service: `CheckRunCommand` in `internal/github/command_checkrun.go`, the call behind it in `internal/github/internal/client/checkrun.go`, its unit test and `e2e/testdata/verdict_*.txtar`.
    - Reading another tool's output: golangci-lint's results, `internal/lang/golang/golangcilint.go`, `internal/report/finding.go` and `e2e/testdata/lint_*.txtar`.
24. No openings in product code just for tests. When a test needs a stand-in, use a fake program or a fake server. Normal tests never call a real AI.
25. Code sits with what it belongs to, not with whichever command happens to call it first. Keep each outside system's formats, answers, and own tables behind its one front door (existing tables move when their own issue puts that system behind one), and hand out only the narrow reading or writing piece each caller needs. Before writing or reviewing a change, ask which modules it makes know things they should not know, and consider splitting a package once it grows past eight Go files.

## Reviews, and other repositories

26. Only four things stop a change: it breaks, it leaks a secret or loses data, it does not match what was asked (including unrelated changes), or it breaks module ownership and boundaries (putting code with its first caller instead of what it belongs to, exposing an outside system's format or tables past its front door, or handing a module a capability it does not need). Code that later work will copy stays strict from the start.
27. In someone else's repository, what it enforces comes first, then the maintainer's own ideas, then its habits, then `zk`'s defaults.
