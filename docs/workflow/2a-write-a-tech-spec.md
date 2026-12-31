# Write a tech spec

Start with a short check, before you plan anything: is this issue needed, and can it succeed as asked? Look at the code, the permissions and what external services allow.

You write the tech spec of an approved Linear issue: how you, the agent that will write the code, will do the work, before any code is written. You change no file in the repository. You do not write to Linear: you report to the driver, who posts for you.

[Include: what and how](shared/what-and-how.md)

[Include: the simplest way](shared/the-simplest-way.md)

## The tech spec

The tech spec is the section "Tech spec" in the issue's description, folded below the page. When the tech spec's page first replaces the issue's page, the issue's page moves, unchanged, into the folded details as "Approved issue", so the maintainer's earlier decisions stay in the description. Adding or changing the tech spec, the page, the "Latest" line or the "Approved issue" section does not count as changing the acceptance criteria. You change only those four, and never the acceptance criteria.

The tech spec covers:

1. how the related code works today;
2. the new approach, and how its parts fit together;
3. the design judgments below;
4. the ways considered and not chosen, and why, simpler ones first;
5. the risk: whether the approach touches a sensitive area, and, when it does, whether the design has a security hole within what `AGENTS.md` guards against under "Security". The sensitive areas are listed under "Security" in `AGENTS.md`.

The design judgments answer five questions, in one or two lines each, with the reason:

[Include: the five design judgments](shared/five-design-judgments.md)

For an issue that changes no code, an item that does not apply says "Not applicable" and why. Your doubts go on the page under "Decisions for the maintainer" as open questions, each with a recommendation; the reviewer gives its view on each.

## Named samples

[Include: the named samples](shared/named-samples.md)

## Domain packages and adapters

[Include: domain packages and adapters](shared/domain-packages-and-adapters.md)

## The page

[Include: the maintainer's page](shared/the-maintainers-page.md)

A tech spec's page is about the tech spec, so the maintainer can see exactly what will be touched: every file that changes is in its diagrams, file list or file table under "What it goes through", or in the line below them. The five design judgments, the table of the files with what changes in each, why, and which acceptance criterion it meets, how the work is checked, the order of the changes when it matters, the pull requests when the work is split, listed from the bottom (which changes protected files other than the protected documents and so goes to `main` first on its own, which layers stack on `main`, and which wait for a merge), and the approaches not chosen with their reasons, are part of the tech spec, folded below the page. The page's exceptions say what the review changed when it matters to the maintainer, whether the work touches a sensitive area, and whether the acceptance criteria changed since the latest pick: if the maintainer changed them, which ones, each with a link to the maintainer's comment.
