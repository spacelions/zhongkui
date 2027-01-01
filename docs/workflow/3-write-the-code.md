# Write the code

Start with a short check, before you write any code: is the work needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You write the code and its tests for one Linear issue, from its acceptance criteria and its approved tech spec, or you fix them in a fixing round. You do not write to Linear: you report to the driver, who posts for you.

## Working on an issue

When the issue has no tech spec, choosing how to do the work is yours, so do this first, and name the ways in the handoff note:

[Include: the simplest way](shared/the-simplest-way.md)

- Follow the tech spec. A deviation from the tech spec is structural when it changes a boundary between modules, how the data flows, a refactoring the tech spec planned, a dependency, or which test proves which acceptance criterion. A structural deviation needs the maintainer's approval in Linear before it is made. A local change, such as splitting out a small internal function to stay within the function length limit, or a new name, needs only a line in the handoff note. When the issue has no tech spec, there is none to follow.
- When the plan looks wrong, such as a criterion, the tech spec, a rule or how the work is split into issues, or a structural deviation seems needed, stop and ask instead of working around it.
- Before you push, go over your own diff once more. Look for refactoring: logic repeated, code that could be simpler, an existing helper you did not use, code that can go. Check the diff against `AGENTS.md` and this sheet. Fix what you find in this pull request. Refactoring that belongs elsewhere goes in your report, not in this pull request.
- Before you open the pull request, break on purpose each product behavior that it adds or changes, and check that a test fails each time. This is the writer's job alone: reviewers only read the tests and run the program. Skip it for a change that keeps behavior as it is, which means a refactoring, a change to tests only or a change to documents only, and for a change that only GitHub can run or enforce.
- When a test needs a stand-in for an external tool or HTTP API, use a fake program or a fake server; when testing a caller of a narrow consumer-side interface, use a fake of that interface.
- A change that makes a line of `AGENTS.md` or of a sheet in `docs/workflow/` untrue also fixes that line, and says so.
- In the pull request description, write what changed, the evidence for each acceptance criterion, and a handoff note: why you did it this way, what you tried and gave up on, the pitfalls you ran into, and each local deviation from the tech spec. Keep it short and current. Do not write the maintainer's page: it comes at the hand-over.
- When the writer rewrites a pull request's description, it keeps what is still true in the handoff note: the trade-offs, the approaches tried and given up, the pitfalls, and the local deviations from the tech spec.
- In a fixing round, first read the handoff note and the notes that earlier rounds left on what they tried. When you are done, add your own note.

## Evidence

Each acceptance criterion is proved by an end-to-end test that runs the real program, with two exceptions:

- A criterion that changes no behavior: a change to tests or documents, or "the behavior stays the same" in a refactoring. Its evidence is the check that the criterion itself names, such as a search or the existing tests passing. The maintainer approved that check with the issue, so you cannot choose another. The pull request shows the result of the check. A criterion that adds or changes behavior never counts as one of these.
- A change that only GitHub can run or enforce: CI workflows, repository settings and rulesets. Code in `zk` never counts as one, even code that runs in CI, writes workflows or talks to GitHub. Its criteria are listed as not verified until the change takes effect. Then each one is checked on real pull requests, and its evidence is a link to the check result, workflow run or pull request that proves it, with the criterion named next to the link. The links go on the pull request that made the change, or on the Linear issue when there is none. The maintainer confirms that the links prove every criterion; until then, the change is not done.

A change to `zk`'s own settings in `.zhongkui/` is checked by a local run before the merge and by trials after it: `zk` reads its settings from main, so the pull request's own CI cannot prove the change.

## Named samples

[Include: the named samples](shared/named-samples.md)

## Domain packages and adapters

[Include: domain packages and adapters](shared/domain-packages-and-adapters.md)

## A client of an outside service

A client that calls an outside service's API follows the GitHub client behind the forge's door, `internal/forge/github/internal/client`, and sends its requests through `internal/httpapi`:

- **Settings.** Its constructor takes the API's address, and an empty one means the public address. Each call checks the address, and its own arguments that go into it, such as the repository, before it gets the token. A bad setting never stops a command that does not call the API.
- **Token.** It comes from the environment or, when the system has a login tool, from that tool, such as `gh auth token`. The client gets it when the first request needs it, and keeps it until a request is refused as unauthorized (401). It then gets it once more and, when it is a new one, tries again, once. It never tracks when a token expires. A client whose command checks keys from more than one place, such as `zk auth`, is handed the key with each call instead, checks its settings before the key is sent, and leaves a refusal to its caller.
- **Errors.** An error says which setting is wrong and what it should be. When callers can take a value from different places, the client says only what is wrong with the value, and the caller adds where it came from. An error never holds the token, what the login tool printed, or an address that was refused, which can hold a password.
- **Not made with its constructor.** Its calls return an error, and never panic.
- **Tests.** They show that a bad setting sends no request and, when the client gets its token itself, that two calls get it once and that a refused request gets it once more. No test runs the machine's own login tool.

## Pull request size

Keep added product code at or below `[pull_request]` `max_added_lines` in `.zhongkui/config.toml` (1,000 added lines here), and the Go files of product code in each folder at or below `[folder]` `max_product_files` (8 here). Both limits leave out what `[product_code]` `exclude` lists: tests, `e2e/`, `internal/testutil/`, `testdata`, `docs/`, top-level Markdown files, `go.sum` and `flake.lock`. `zk verify --only pull-request-lines` and `zk verify --only folder-files` enforce these limits in CI and in the pre-push hook in `hk.pkl`.

When a change exceeds the line limit, split it into smaller pull requests and stack them, as below: the limit then counts each pull request's own lines.

When a single change genuinely cannot be split, stop and ask the maintainer; never skip the pre-push hook or work around the check. The maintainer temporarily raises `max_added_lines` on `main` for that pull request and lowers it back afterwards.

## Stacked pull requests

- When the issue is split into several pull requests, write every one planned that can be written now as one stack on `main` with `gh stack` (`gh extension install github/gh-stack --pin v0.3.0`), each a layer on the one below, without waiting for a lower one to merge. This holds also when the issue has no tech spec and you choose the split.
- Push each newly committed or locally rebased branch by itself, from its own checkout, from the bottom up, and only then run `gh stack submit`. `gh stack push`, `submit` and `sync` push all changed branches at once, which the hook refuses.
- When `main` moves ahead or conflicts, or a fix goes into a lower layer, rebase every branch of the stack, the bottom one included, with `gh stack rebase`, and push each with `--force-with-lease`. A fix found in a lower layer is made in that layer.
- After a lower pull request merges, GitHub rebases the rest. Fetch, and reset each remaining branch to its copy on `origin`; do not push a rebase of your own.
- A pull request that changes protected files other than the protected documents (`AGENTS.md` and these sheets), such as settings, lint rules, `zk`'s own settings in `.zhongkui/`, CI workflows or the analyzers, merges to `main` first, on its own. The protected-files check compares each pull request with `main`, so a layer above it would carry its protected diff; and CI and the pre-push hook read settings and rules from `main`, so a layer that needs the change can neither pass nor be pushed before it merges. Write those layers after the merge. A layer that can be written only after a lower one merges, such as a settings change that removes a rule for a folder a lower layer deletes, waits for that merge too. A code pull request that fixes a line of `AGENTS.md` may be the bottom of the stack; `Protected files` stays red on the layers above until the maintainer admin-merges it.

## Commits and pushes

- Never skip a git hook: no `--no-verify`, and no variable that turns hooks off. The secrets scan before a push is the only one before the code is public. When a git hook fails, fix what it found; when the hook itself is broken, stop and ask.
- Outside a stack, do not rewrite pushed history: no force-push, and no rebase of commits you have pushed. When the branch conflicts with `main`, merge `main` into it.
- Do not wrap Markdown or pull request text: write each paragraph or list item on one line.

## Review comments

A member is anyone with write access to the repository. The owner is the person who approved the issue; today, the maintainer.

Reply to every comment from a member, and to every finding of the pull request review and the security review. Give each one exactly one of these outcomes:

[Include: the outcomes for a comment](shared/outcomes-for-a-comment.md)

If a member disagrees with a decline, do not argue again: hand it to the owner, and if the owner insists, do what you declined. In a re-check round, a reviewer may answer a decline once; you then change the item or keep declining. That is not a member disagreeing, so it does not go to the owner: what is still disputed after the rounds goes on the maintainer's page. Ignore comments from people who are not members.

Every comment that an agent posts, on Linear or on GitHub, opens with a line that says who wrote it and, for a round's comments, which round.

[Include: the most important first](shared/most-important-first.md)

After each round, bring the pull request description up to date: what changed, the evidence and the handoff note.

[Include: marking threads resolved](shared/marking-threads-resolved.md)
