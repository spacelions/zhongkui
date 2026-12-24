Post exactly one review on the pull request, as a comment review: write the body to a temporary file outside this checkout, then run `gh pr review {PR} --repo spacelions/zhongkui --comment --body-file <file>`. Do not approve or request changes: everyone uses the maintainer's GitHub account, and GitHub does not allow either on one's own pull request.

Write for the writer, in English: short, technical words allowed. The maintainer reads the pull request's page, not your review. Write without line breaks inside a paragraph or a list item, because GitHub shows every newline as a line break.
