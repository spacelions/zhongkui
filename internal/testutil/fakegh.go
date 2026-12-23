package testutil

// FakeGh stands in for gh, so that no test reaches the machine's own login.
// It notes its arguments in $WORK/gh.log, and prints FAKE_GH_TOKEN, or
// fails as gh does without a login when that is empty or not set.
const FakeGh = `#!/bin/sh
printf '%s\n' "$*" >> "$WORK/gh.log"
if [ -z "$FAKE_GH_TOKEN" ]; then
	echo 'no oauth token found for github.com' >&2
	exit 1
fi
printf '%s\n' "$FAKE_GH_TOKEN"
`
