# Write a tech spec

Start with a short check, before you plan anything: is this issue needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You write the tech spec of an approved Linear issue: how you, the agent that will write the code, will do the work, before any code is written. You change no file in the repository. You do not write to Linear: you report to the driver, who posts for you.

## What and how

The issue says what to do, and the tech spec says how. The issue says only whether the work is worth doing, the behavior seen from outside, the acceptance criteria, what it does not do, the areas it affects in words the maintainer understands, such as "CI" or "the `zk verify` command", the risk and the dependencies. It names no code files, functions or data structures, and no options of the tools that code or workflows call. The tech spec does not change the acceptance criteria, does not reopen whether to do the work, and adds no behavior that the criteria do not ask for. What can be seen from outside is what: the `zk` commands and options that people type, the output and exit codes, CI's check results, and what the maintainer has to do. What can be seen only by reading the code or a workflow is how, such as the options of a `git fetch` in CI. Two kinds of thing still count as what: a security or trust requirement that must hold, such as a read-only token for the jobs that run pull request code; and, when the deliverable is itself a set of files, the names of those files. Crossing the line is must change: how in an issue is moved to the tech spec or deleted, and a change to the what in a tech spec goes to the maintainer.

## Where code goes

Every Go package sits in one layer, and imports only point down: entry, then flow, then judging and the outside world.

- **Entry:** `cmd/zk` builds the clients and the flows, and turns errors into exit codes. `internal/cli` holds the commands, the flags and the output for people, and reaches judging and the outside world only through a flow.
- **Flow:** one package per command, such as `internal/verify` and `internal/verdict`. Flows never import each other: code that two commands both need moves down a layer.
- **Judging:** `internal/check`, `internal/report`, `internal/config` and `internal/lang/<language>`. It decides from what it is handed, and never imports the outside world.
- **Outside world:** one package per outside system, named after it, such as `internal/git`, `internal/github` and `internal/nix`. These never import each other or judging.
- **Support:** `internal/testutil` for shared test helpers, and `e2e/` for the end-to-end tests.

A new directory fails lint until `.golangci.yml` registers it in its layer. That file is protected, so a new directory is named in the tech spec, or asked about first when there is none.

## The tech spec

The tech spec is the section "Tech spec" in the issue's description, folded below the page. When the tech spec's page first replaces the issue's page, the issue's page moves, unchanged, into the folded details as "Approved issue", so the maintainer's earlier decisions stay in the description. Adding or changing the tech spec, the page, the "Latest" line or the "Approved issue" section does not count as changing the acceptance criteria. You change only those four, and never the acceptance criteria.

The tech spec covers:

1. how the related code works today;
2. the new approach, and how its parts fit together;
3. the design judgments below;
4. the approaches considered and not chosen, and why;
5. the risk: whether the approach touches a sensitive area, and, when it does, whether the design has a security hole within what line 22 of `AGENTS.md` guards against. The sensitive areas are keys and tokens, permissions, CI workflows, input from outside, network requests, deciding which files are protected, new dependencies, and running outside commands. When unsure, treat a change as sensitive.

The design judgments answer five questions, in one or two lines each, with the reason:

1. Refactor first? Can the change go on top of the code as it is, or does something need tidying first, including a file or function that would pass its length or complexity limit?
2. What can be reused, should anything become shared code, and where does the code go? Name the existing functions, types and test helpers it uses, and any new dependency and why it cannot be avoided.
3. Does existing behavior change, and who is affected, such as a command's options or output, the configuration, or a check's name?
4. On an error, does it block or let through? A check must block.
5. Which tests prove each acceptance criterion?

For an issue that changes no code, an item that does not apply says "Not applicable" and why. Your doubts go on the page under "Decisions for the maintainer" as open questions, each with a recommendation; the reviewer gives its view on each.

## The page

What the maintainer approves, an issue, a tech spec or a pull request, is one short page at the top of the issue's or the pull request's description. The maintainer judges the work from this page alone, without reading the code or the comments. It is in plain English and has four parts:

- **Worth doing** on an issue's page: first a clear yes or no, then the problem the work solves, what happens without it, and whether something that exists already covers it. **Problem** on a tech spec's or a pull request's page: what is wrong or missing.
- **Consensus**: what the writer and the reviewer agreed: what will and will not be done, the important choices and why. A choice that overturns or changes an earlier decision of the maintainer is always said here.
- **Cost and risk**: what it costs, and what could go wrong, with how likely and how bad, in plain words.
- **Decisions for the maintainer**: each point that only the maintainer can decide, including anything the writer and the reviewer still disagree on, each with a recommendation; or "None".

A "Latest" line above the page says where the work is, what the maintainer has to do now, and how many review rounds there were with how many must-change items each. Below the page, folded away, come the details for agents. After every discussion, such as each review round or each answer from the maintainer, the writer rewrites the page and the "Latest" line so that they are current. Each thing is said once.

A tech spec's page is about the tech spec, so the maintainer can see exactly what will be touched. Its Consensus opens with the five design judgments, one or two lines each, and then lists, in a list or a table, the files that will change: for each file, what changes, why, and what it achieves, such as which acceptance criterion it meets. After it come one short line on how the work is checked, the order of the changes when it matters, and the approaches not chosen, each with its reason. The page also says what the review changed, whether the work touches a sensitive area, and whether the acceptance criteria changed since the latest pick: if the maintainer changed them, which ones, each with a link to the maintainer's comment.
